package main

import (
	"runtime"
	"sync"
)

// --- "Your system was updated, and now no speaker answers" ---
//
// #2671: after the update to macOS 27.3 the app found none of the speakers it
// had found the day before. The update had reset the Local Network permission,
// so macOS silently kept ST Reborn off the local network, and nothing on
// screen said so. One reply with the System Settings path fixed it. Windows
// can do the same after a feature update (a network profile flipped to
// Public, firewall rules rewritten).
//
// So the app remembers the system version it last reached a speaker on, in
// ui-prefs.json. When the version changed since then, the app knew speakers
// before, and a start then reaches none of them, the frontend
// (osupdatebanner.js) shows what to switch back on for this system. The
// stored version moves on only once a speaker answers again or the user
// dismisses the hint, so the hint returns on the next start until it works.
// A first install, or a machine that never found a speaker, records the
// version and shows nothing.

const prefOSVersion = "osVersion"

// currentOSVersionFn is a seam for tests (osversion_*.go per platform).
var currentOSVersionFn = currentOSVersion

// knownSpeakerCountFn counts the speakers known-speakers.json remembers from
// earlier starts (discovery_coldstart.go). A seam for tests.
var knownSpeakerCountFn = func() int {
	path, err := knownSpeakersPath()
	if err != nil {
		return 0
	}
	return len(loadKnownSpeakersFrom(path))
}

// OSUpdateHint is what the frontend needs to decide on the banner.
type OSUpdateHint struct {
	// Pending is true when the system was updated since a speaker last
	// answered and speakers were known before. The banner shows only if the
	// first searches after the start then reach no speaker.
	Pending bool `json:"pending"`
	// Platform is runtime.GOOS: "darwin", "windows" or "linux"; it picks the
	// advice.
	Platform string `json:"platform"`
	Previous string `json:"previous,omitempty"`
	Current  string `json:"current,omitempty"`
}

type osUpdateHintState struct {
	once sync.Once
	mu   sync.Mutex
	hint OSUpdateHint
}

// osUpdateDecision is the whole rule. pending: the hint may be shown.
// record: store current now, because there is nothing to warn about.
func osUpdateDecision(stored, current string, knownSpeakers int) (pending, record bool) {
	switch {
	case current == "":
		// The version could not be read: neither warn nor overwrite.
		return false, false
	case stored == "":
		// First start with this feature, or a first install.
		return false, true
	case stored == current:
		return false, false
	case knownSpeakers == 0:
		// Updated, but there was never a speaker to lose.
		return false, true
	default:
		return true, false
	}
}

// GetOSUpdateHint reports whether the system was updated since a speaker last
// answered. Worked out once per start.
func (a *App) GetOSUpdateHint() OSUpdateHint {
	st := &a.osHint
	st.once.Do(func() {
		current := currentOSVersionFn()
		uiPrefsMu.Lock()
		stored, _ := readUIPrefs()[prefOSVersion].(string)
		uiPrefsMu.Unlock()
		known := knownSpeakerCountFn()
		pending, record := osUpdateDecision(stored, current, known)
		if record {
			uiPrefsMu.Lock()
			err := setUIPrefLocked(prefOSVersion, current)
			uiPrefsMu.Unlock()
			if err != nil && a.logger != nil {
				a.logger.Warn("os update hint: could not store the system version", "err", err)
			}
		}
		if pending && a.logger != nil {
			a.logger.Info("os update hint: the system was updated since a speaker last answered",
				"previous", stored, "current", current, "knownSpeakers", known)
		}
		st.mu.Lock()
		st.hint = OSUpdateHint{Pending: pending, Platform: runtime.GOOS, Previous: stored, Current: current}
		st.mu.Unlock()
	})
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.hint
}

// ResolveOSUpdateHint ends a pending hint: a speaker answered again
// (reason "reached") or the user closed the banner ("dismissed"). The current
// system version becomes the stored one. A no-op when nothing is pending.
func (a *App) ResolveOSUpdateHint(reason string) {
	a.GetOSUpdateHint()
	st := &a.osHint
	st.mu.Lock()
	if !st.hint.Pending {
		st.mu.Unlock()
		return
	}
	st.hint.Pending = false
	current := st.hint.Current
	st.mu.Unlock()
	uiPrefsMu.Lock()
	err := setUIPrefLocked(prefOSVersion, current)
	uiPrefsMu.Unlock()
	if a.logger == nil {
		return
	}
	if err != nil {
		a.logger.Warn("os update hint: could not store the system version", "err", err)
		return
	}
	a.logger.Info("os update hint: resolved", "reason", reason, "current", current)
}
