// idleguard.go: stops STR from re-arming the Spotify engine for a speaker that
// never takes the audio (#1065).
//
// Three paths keep go-librespot playing with no box attached, on purpose: a
// recall mark (SetRecalling) and a re-point (armRepoint) arm engineHotUntil so
// the drain does not pause the engine while the box flaps its source, and the
// auto-switch (maybeActivate) pushes the stream URI to the box whenever the
// engine reports playback. On a wedged speaker (transport accepts the URI but
// never fetches the stream, field bundle v1.0.12 ST10) the three fed each
// other: every track the engine finished produced a "playing" event, that
// fired the auto-switch, the recall retries re-armed the hot window, and the
// engine never paused. Spotify then refused the audio keys and rate-limited
// the account (429 for over ten minutes).
//
// The guard counts those activations since the box last RECEIVED audio. The
// first two pass unchanged, which covers every legitimate flow seen in the
// field (a recall plus the hardware verify re-point; an app tap plus one
// retry). From the third on, the engine is no longer kept hot and the
// auto-switch stands down, with one WARN per trip.
//
// It resets when audio actually reaches a box (forward, first audio page of an
// attachment), NOT on a bare attach: in #1065 the speaker attached and
// detached with forwardedKB=0, and resetting on those would have kept the
// storm alive. It also resets after idleGuardQuiet without any activation, so
// a listener who fixes the speaker (or simply tries again later) is not locked
// out until the next successful play.
//
// A play started in the Spotify app (appPlayIntent) wipes the count before it
// is counted itself, at most once per appPlayRetryGap. Without that, the guard
// could not tell a person pressing play from the engine's own track-end
// "playing": a refused attempt re-stamps the quiet timer, so every press kept
// it closed and the speaker stayed silent until two minutes passed with nobody
// touching anything (#2614: a podcast that never decoded and a standby bounce
// used up the two attempts, then five presses in 35 s did nothing). The storm
// the guard exists for never looks like that: its "playing" events come from
// an engine that kept playing, or from STR's own resume and play commands.

package spotify

import (
	"encoding/json"
	"time"
)

const (
	// idleGuardMax is how many activations without delivered audio are
	// allowed to keep the engine hot / switch the box over.
	idleGuardMax = 2
	// idleGuardCoalesce merges activations that belong to one user action:
	// an app recall calls SetRecalling from the web UI and again from Play,
	// a hardware press from the gabbo handler and again from Play.
	idleGuardCoalesce = 3 * time.Second
	// idleGuardQuiet resets the count after this long without any activation.
	idleGuardQuiet = 2 * time.Minute
	// appPlayRetryGap is how often a play started in the Spotify app may wipe
	// the count: often enough that a listener pressing play again half a
	// minute later gets a fresh try, rarely enough that nothing feeding the
	// engine "playing" events can turn it into a storm.
	appPlayRetryGap = 30 * time.Second
)

// appPlayIntent reports whether an engine "playing" or "active" event is
// somebody starting playback in the Spotify app. An "active" event is the app
// selecting this speaker; a "playing" event counts when the engine had stopped
// before it (paused, stopped, inactive) or says it resumes. Both are excluded
// inside ownEngineCmdIntentWindow of a play, resume or skip STR itself sent,
// because those echo as the very same events. A track the engine moves to at
// the end of the last one is "playing" from an engine that never stopped, so it
// never counts. Call before engineStartAllowed, which marks the engine active.
func (m *Manager) appPlayIntent(evType string, data json.RawMessage) bool {
	var p struct {
		Resume bool `json:"resume"`
	}
	if len(data) > 0 {
		_ = json.Unmarshal(data, &p)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.lastOwnStartCmd.IsZero() && time.Since(m.lastOwnStartCmd) < ownEngineCmdIntentWindow {
		return false
	}
	switch evType {
	case "active":
		return true
	case "playing":
		return p.Resume || !m.engineActive
	}
	return false
}

// forgiveForAppPlayLocked wipes the guard's count for a play started in the
// Spotify app, at most once per appPlayRetryGap, and returns how many attempts
// it wiped (0: nothing to wipe, or the last wipe is too recent). Caller holds
// m.mu.
func (m *Manager) forgiveForAppPlayLocked(now time.Time) (had int) {
	if m.idleActivations == 0 {
		return 0
	}
	if !m.appPlayForgivenAt.IsZero() {
		if since := now.Sub(m.appPlayForgivenAt); since >= 0 && since < appPlayRetryGap {
			return 0
		}
	}
	had = m.idleActivations
	m.idleActivations, m.idleActivationAt, m.idleGuardWarned = 0, time.Time{}, false
	m.appPlayForgivenAt = now
	return had
}

// admitActivationLocked counts one activation at now and reports whether it may
// arm the engine. warn is true exactly once per trip, for the caller to log
// after releasing mu. Caller holds m.mu.
func (m *Manager) admitActivationLocked(now time.Time) (ok, warn bool) {
	if !m.idleActivationAt.IsZero() {
		since := now.Sub(m.idleActivationAt)
		if since > idleGuardQuiet {
			m.idleActivations, m.idleGuardWarned = 0, false
		} else if since >= 0 && since < idleGuardCoalesce && m.idleActivations > 0 {
			// Same user action as the last counted activation: same verdict.
			return m.idleActivations <= idleGuardMax, false
		}
	}
	// A refused attempt also stamps the time, so a storm that keeps knocking
	// keeps the guard closed instead of waiting out idleGuardQuiet.
	m.idleActivationAt = now
	m.idleActivations++
	if m.idleActivations <= idleGuardMax {
		return true, false
	}
	if !m.idleGuardWarned {
		m.idleGuardWarned = true
		return false, true
	}
	return false, false
}

// noteAudioDeliveredLocked resets the guard: a box has just received audio.
// It reports whether the guard had tripped, so the caller can say it lifted.
// Caller holds m.mu.
func (m *Manager) noteAudioDeliveredLocked() (wasTripped bool) {
	wasTripped = m.idleActivations > idleGuardMax
	m.idleActivations, m.idleActivationAt, m.idleGuardWarned = 0, time.Time{}, false
	return wasTripped
}

// forgiveRefusedRecall takes back what a recall counted against the speaker
// when Spotify refused it the audio key. The guard measures whether the SPEAKER
// takes audio, and a refused recall never offered it any, so its marks say
// nothing about the speaker. Counted, they closed the guard on the next
// legitimate press: one refused key for a lapsed Free account marks twice (the
// web UI, then Play after the account switch, more than idleGuardCoalesce
// apart), so the Premium key pressed after it was the third attempt, lost its
// keep-alive, and the engine paused while the speaker reconnected; the key
// went red after 30 s with nothing played (#1947, v1.8.2 bundle). No storm can
// grow out of this: a refused account produces no playback, the engine backs
// off by itself (keydenied.go) and the recall never re-plays into a denial.
func (m *Manager) forgiveRefusedRecall() {
	m.mu.Lock()
	had := m.idleActivations
	m.idleActivations, m.idleActivationAt, m.idleGuardWarned = 0, time.Time{}, false
	m.mu.Unlock()
	if had > 0 {
		m.logger.Info("spotify: Spotify refused this recall, so its attempts no longer count against the speaker", "attempts", had)
	}
}

// warnIdleGuard is the one line per trip. It names the counts so a bundle shows
// how far the loop got before the guard closed it.
//
// It is also the engine's verdict that the speaker refuses the stream, which
// the agent counts toward the speaker's restart hint (SetOnSpeakerRefusing).
// Some callers hold m.mu here, so the hook runs in its own goroutine.
func (m *Manager) warnIdleGuard(what string) {
	m.logger.Warn("spotify: the speaker has not taken any audio after repeated attempts, so STR stops keeping the Spotify engine playing and stops switching the speaker over until it does (or two quiet minutes pass)",
		"blocked", what, "attempts", idleGuardMax+1)
	if fn := m.onSpeakerRefusing.Load(); fn != nil {
		go m.reportSpeakerRefusing(*fn)
	}
}

// SetOnSpeakerRefusing registers the hook told when the no-audio guard closes:
// the speaker was switched to the Spotify stream repeatedly and never took any
// audio (#2451, webui.NoteSpeakerRefusedStream). nil unregisters it.
func (m *Manager) SetOnSpeakerRefusing(fn func()) {
	if fn == nil {
		m.onSpeakerRefusing.Store(nil)
		return
	}
	m.onSpeakerRefusing.Store(&fn)
}

// reportSpeakerRefusing tells the hook, unless the silence has a cause that is
// not the speaker: Spotify refusing the account's audio keys, or the speaker
// being a group member the firmware will not point at the stream. A restart
// cures neither, and both already have a notice of their own.
func (m *Manager) reportSpeakerRefusing(fn func()) {
	if m.AudioKeyRefused() || m.GroupedRefusal() {
		return
	}
	fn()
}
