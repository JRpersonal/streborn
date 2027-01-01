package webui

// The deferred resume (#487): a stream the firmware dropped while the speaker
// went off comes back when the user switches the speaker on, and only then.
//
// A standby exit alone does not say that. A key tapped in the app or on the
// phone page, an alarm, a group form and a Spotify hand-over take the speaker
// out of standby too, and there the user asked for something else, or for the
// same station by another route. Measured on an ST10 (2027-01-01): a radio
// key started from the app woke the speaker and started its station natively
// (LOCAL_INTERNET_RADIO). The deferred resume had passed its "newer play?"
// check at the start of the wake, when the recall had recorded nothing yet,
// waited behind the recall for the command lock, and then pushed the same
// station over UPnP on top of it, 0.3 s after it had started. The firmware
// dropped both and stayed silent until the drop recovery 13 s later.
//
// So the resume asks three times: on entry, whose wake this is; under the
// command lock, where a recall that held it has recorded its play; and once
// more right before the push, after the speaker was read.

import (
	"context"
	"time"

	"github.com/JRpersonal/streborn/internal/boxwrites"
)

// deferredResume is a stream the firmware dropped while the box was (or went)
// off. STR refuses to power a speaker on by itself, so the recovery waits here
// until the user switches the box on and the gabbo standby-exit arrives.
type deferredResume struct {
	boxURL, title, art, mime string
	capturedTS               time.Time
	// gen is the recall generation of the dropped play. It also moves for a
	// play that leaves no record (a Pandora key), which capturedTS misses.
	gen uint64
	// droppedAt is when the firmware dropped the stream: a play asked for
	// before that is the dropped one, not a newer one.
	droppedAt time.Time
	armedAt   time.Time
}

const (
	// deferredResumeTTL bounds how long a deferred resume stays armed. Long
	// enough to cover "switched off in the evening, on again next morning"
	// without resurrecting a stream from days ago.
	deferredResumeTTL = 18 * time.Hour
	// deferredResumeAskLead is how long before the standby exit a play may
	// have been asked for and still be the reason for it: a wake takes up to
	// about 8.5 s, plus the checks in front of it. Older than that, a play
	// that came to nothing must not cost the user the station at the next
	// switch-on.
	deferredResumeAskLead = 15 * time.Second
	// deferredResumeReadBudget bounds the one look at the speaker. It is spent
	// holding the command lock, so a play the user starts meanwhile waits.
	deferredResumeReadBudget = 2 * time.Second
)

// armDeferredResume stores the resume of the dropped play lp, which held the
// recall generation gen, for the next user wake. A newer arm replaces an older
// one: the most recent interrupted stream is what the user expects back.
func (s *Server) armDeferredResume(lp lastPlayInfo, gen uint64, droppedAt time.Time) {
	s.deferredMu.Lock()
	s.deferred = &deferredResume{boxURL: lp.boxURL, title: lp.title, art: lp.art, mime: lp.mime,
		capturedTS: lp.ts, gen: gen, droppedAt: droppedAt, armedAt: time.Now()}
	s.deferredMu.Unlock()
}

// RunDeferredResume replays a stream armed by armDeferredResume, if any. Wired
// to the gabbo standby-exit (the box just left STANDBY), so the music the
// firmware dropped comes back on the user's own action instead of STR waking
// the speaker. A wake STR made itself leaves the resume armed. All the usual
// guards still apply: a deliberate stop, a zone, a newer play, an opt-out or an
// expired arm cancel it.
func (s *Server) RunDeferredResume() {
	wokeAt := time.Now()
	// the speaker was switched on: its start level applies once it plays,
	// also when it resumes its station by itself and nothing below runs
	s.applyStartVolumeAfterPowerOn()
	if s.wokenForClip() {
		s.logger.Debug("deferred resume: STR woke this speaker for a clip, keeping the resume for the user's own wake")
		return
	}
	s.deferredMu.Lock()
	d := s.deferred
	if d == nil {
		s.deferredMu.Unlock()
		return
	}
	// A play, an alarm or a group woke the speaker, nobody switched it on.
	// Kept, not dropped: if that play comes to nothing, the next switch-on
	// still brings the station back; if it plays, the resume is stale.
	if why := s.ownWakeForPlay(); why != "" {
		s.deferredMu.Unlock()
		s.logger.Info("deferred resume: STR woke this speaker itself, keeping the resume for the user's own switch-on", "wake", why)
		return
	}
	s.deferred = nil
	s.deferredMu.Unlock()
	if time.Since(d.armedAt) > deferredResumeTTL {
		s.logger.Info("deferred resume: too old, dropping", "ageMin", int(time.Since(d.armedAt).Minutes()))
		return
	}
	if !spontaneousResumeEnabled() || s.autoResumeBlocked() {
		s.logger.Info("deferred resume: auto-resume disabled or blocked, standing down")
		return
	}
	if s.resumeSuppressedPostOTA() {
		s.logger.Info("deferred resume: box was just rebooted for an agent update, not resuming (post-OTA suppression)")
		return
	}
	if s.deferredResumeOvertaken(d, wokeAt) {
		return
	}
	if s.boxInZone() {
		s.logger.Info("deferred resume: a zone is in play, standing down")
		return
	}
	waited := !s.boxCmdMu.TryLock()
	if waited {
		s.boxCmdMu.Lock()
	}
	defer s.boxCmdMu.Unlock()
	// A recall that held the lock has recorded its play by now.
	if s.deferredResumeOvertaken(d, wokeAt) {
		return
	}
	if waited && s.boxInZone() {
		s.logger.Info("deferred resume: a zone formed while the resume waited, standing down")
		return
	}
	if why := s.speakerTakenSinceWake(d.boxURL); why != "" {
		s.logger.Info("deferred resume: the speaker was given something else to play, standing down", "why", why)
		return
	}
	// The reads above take a moment, and a key on the speaker does not wait
	// for the command lock.
	if s.deferredResumeOvertaken(d, wokeAt) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	// Ledger: the one autonomous UPnP push the agent performs (all other
	// pushes are user actions). Source is by definition just-out-of-standby.
	boxwrites.Note("upnp-resume", "standby-exit")
	_, err := s.resumePushLocked(ctx, "deferred resume", true, d.boxURL, d.title, d.art, d.mime, d.capturedTS)
	if err != nil {
		s.logger.Warn("deferred resume: re-push failed", "err", err, "url", d.boxURL)
		return
	}
	s.logger.Info("deferred resume: restored the stream the firmware had dropped, on the user's own wake (#487)",
		"url", d.boxURL, "title", d.title)
}

// deferredResumeOvertaken reports, and logs, whether something newer than the
// dropped stream decides what this speaker does after the wake at wokeAt: a
// stop, a wake of STR's own, a play on record, or one that was only asked for
// so far. It reads STR's own state and never the speaker.
//
// A user play counts here although the firmware's own resume of a preset
// station is announced with the same frame as a key: that frame means the
// speaker, or the key handler, is starting a station, and a push on top of it
// is the very collision this guard exists for.
func (s *Server) deferredResumeOvertaken(d *deferredResume, wokeAt time.Time) bool {
	asked := wokeAt.Add(-deferredResumeAskLead)
	if asked.Before(d.droppedAt) {
		asked = d.droppedAt
	}
	var why string
	switch {
	case s.userStoppedRecently() || s.standbyStoppedRecently():
		why = "a deliberate stop"
	case s.ownWakeForPlay() != "":
		why = "STR woke the speaker for something else"
	case s.play.gen() != d.gen || resumeIsStale(d.boxURL, d.capturedTS, s.play.current()):
		why = "a newer play started"
	case s.requestedPlaySince(asked) || s.standbyStop.userPlayedAfter(asked):
		why = "a newer play was asked for"
	default:
		return false
	}
	s.logger.Info("deferred resume: overtaken, standing down", "by", why, "sinceWakeMs", time.Since(wokeAt).Milliseconds())
	return true
}

// speakerTakenSinceWake says what the speaker is on when that is not the
// dropped stream's to replace, "" when the resume may push.
//
// The dropped stream was a UPnP one, and the firmware cannot start such a
// stream by itself: a speaker that was merely switched on shows UPNP or
// INVALID_SOURCE. An input, Bluetooth or a station on the native radio source
// was therefore chosen (the speaker may not have announced the key yet), and a
// UPnP stream other than ours that is running belongs to whoever sent it. A
// speaker that does not answer is no evidence and does not cancel the resume.
func (s *Server) speakerTakenSinceWake(boxURL string) string {
	np, err := s.readBoxNowWithin(deferredResumeReadBudget)
	if err != nil {
		return ""
	}
	if np.Source == "LOCAL_INTERNET_RADIO" || !resumeSafeSource(np.Source) {
		return "source " + np.Source
	}
	if loc := np.Location(); loc != "" && np.IsBusy() && !sameStream(loc, boxURL) {
		return "another stream is playing"
	}
	return ""
}
