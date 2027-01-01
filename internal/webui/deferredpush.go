package webui

// The deferred resume's own push (#487).
//
// The push is two calls, SetAVTransportURI and Play, and each can take a second
// or more on a speaker that has just come up. Measured on an ST10 (2027-01-01):
// switched on and, 1.5 s later, off again. The last check in front of the push
// had passed, the speaker went to standby while the push was under way, and it
// came back on with the station. The key frame that belongs to that standby
// came 2.5 s after it.
//
// So a standby during this one push, which nobody is waiting for, ends it: no
// Play, or a Stop when Play was already on its way, and an empty transport.
//
// That is not always enough: the same speaker came back on by the URI alone.
// So it is put back to standby once the late key frame has had its time, but
// only when everything says so (putBackToStandby). Whatever is open, the
// speaker stays on and silent: that is the smaller mistake than one that goes
// off under somebody's hand.
//
// A second key since the switch-on, or a standby that was no short flap, ends
// the resume. A flap without a key gets the station back once.
//
// A push the speaker accepted is not yet a station that plays: one in its wake
// answered both calls and never fetched the stream. So it is looked at once,
// some seconds later, and the push repeated once (checkDeferredTaken).

import (
	"context"
	"errors"
	"time"

	"github.com/JRpersonal/streborn/internal/boxwrites"
	"github.com/JRpersonal/streborn/internal/upnp"
)

const (
	// deferredSwitchOnKeyLag is how far from the wake the frame of the key
	// that switched the speaker on may arrive (0.65 s before the syslog's
	// wake and 0.25 s after the bus's measured).
	deferredSwitchOnKeyLag = time.Second
	// deferredKeyRepeat is how far apart two frames are two presses.
	deferredKeyRepeat = 500 * time.Millisecond
	// deferredFlap is the longest standby that still is the firmware's own
	// flap (170 ms measured); the switched off speakers took 2.2 and 2.5 s.
	deferredFlap = time.Second
)

// deferredTiming is the clock of the deferred push, a test seam.
type deferredTiming struct {
	// lateKey is how long after the standby the key frame that belongs to it
	// may arrive (2.5 s measured), settle the least time after the push was
	// silenced before anything is decided.
	lateKey, settle time.Duration
	// taken is when the speaker is asked whether it plays what it was handed.
	taken time.Duration
}

var productionDeferredTiming = deferredTiming{lateKey: 4 * time.Second, settle: time.Second, taken: 5 * time.Second}

func (s *Server) deferredClock() deferredTiming {
	if s.deferredTimes != nil {
		return *s.deferredTimes
	}
	return productionDeferredTiming
}

// SetFramesWaitingFn wires boxws.Client.FramesWaiting: whether a frame that
// arrived by then is still to be handled.
func (s *Server) SetFramesWaitingFn(fn func(until time.Time) bool) { s.framesWaitingFn = fn }

// pushDeferredLocked hands the dropped stream to the speaker. readAt is when the
// last look at the speaker began, second that this is the repeated push. The
// caller holds boxCmdMu.
func (s *Server) pushDeferredLocked(d *deferredResume, wake deferredWake, readAt time.Time, second bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	// Ledger: the one autonomous UPnP push the agent performs (all other
	// pushes are user actions). Source is by definition just-out-of-standby.
	boxwrites.Note("upnp-resume", "standby-exit")
	uriSent := false
	ctx = upnp.WithPlayGate(ctx, func(sent bool) bool {
		uriSent = uriSent || sent
		return s.mayPlayDeferred(wake, readAt, sent)
	})
	folder, err := s.resumePushLocked(ctx, "deferred resume", true, d.boxURL, d.title, d.art, d.mime, d.capturedTS)
	// A key on the speaker does not wait for the command lock. What it started
	// is not this push's to stop.
	if s.newerPlaySince(readAt) {
		s.logger.Info("deferred resume: a newer play started while the stream was being handed over, leaving it alone")
		return
	}
	if withheld := errors.Is(err, upnp.ErrPlayWithheld); withheld || s.wentOffSince(readAt) || s.deferredDropsNow() != wake.drops {
		s.haltDeferredPushLocked(d, wake, readAt, uriSent, !withheld)
		return
	}
	if err != nil {
		s.logger.Warn("deferred resume: re-push failed", "err", err, "url", d.boxURL)
		return
	}
	s.logger.Info("deferred resume: handed the stream the firmware had dropped to the speaker, on the user's own wake (#487)",
		"url", d.boxURL, "title", d.title, "secondTry", second)
	time.AfterFunc(s.deferredClock().taken, func() { s.checkDeferredTaken(d, wake, readAt, folder || second, second) })
}

// deferredPushOutdated says what ended the push's claim on the speaker since
// readAt, "" for nothing.
func (s *Server) deferredPushOutdated(wake deferredWake, readAt time.Time) string {
	switch {
	case s.newerPlaySince(readAt):
		return "a newer play was started"
	case s.wentOffSince(readAt):
		return "the speaker went to standby"
	case s.deferredDropsNow() != wake.drops || s.userStoppedRecently() || s.standbyStoppedRecently():
		return "it was stopped or switched off"
	case s.secondKeySince(wake.at):
		return "a key was pressed"
	}
	return ""
}

// checkDeferredTaken looks once whether the speaker plays what it was handed,
// and hands it over once more when it never took it. last: no more tries.
func (s *Server) checkDeferredTaken(d *deferredResume, wake deferredWake, readAt time.Time, last, second bool) {
	np, err := s.readBoxNowWithin(deferredResumeReadBudget)
	if err != nil {
		s.logger.Info("deferred resume: the speaker did not say whether it plays the stream", "err", err)
		return
	}
	if np.Source == "UPNP" && np.IsBusy() {
		s.logger.Info("deferred resume: restored the stream the firmware had dropped, the speaker plays it", "url", d.boxURL, "secondTry", second)
		return
	}
	idle := np.Source == "INVALID_SOURCE" || np.Source == "UPNP"
	why := s.deferredPushOutdated(wake, readAt)
	if why == "" && idle && s.streamActivityFn != nil {
		// Taken and lost again: the drop recovery's business.
		if fetch, _ := s.streamActivityFn(); fetch.After(readAt) {
			why = "it had taken the stream and dropped it"
		}
	}
	if why != "" || !idle || last {
		s.logger.Info("deferred resume: the speaker does not play the stream it was handed", "source", np.Source, "playStatus", np.Status(), "because", why, "secondTry", second)
		return
	}
	s.boxCmdMu.Lock()
	defer s.boxCmdMu.Unlock()
	if why := s.deferredPushOutdated(wake, readAt); why != "" || s.boxInZone() {
		s.logger.Info("deferred resume: not handing the stream over again", "because", why)
		return
	}
	againAt := time.Now()
	if taken, unsure := s.speakerTakenSinceWake(d.boxURL); taken != "" || unsure != "" || s.deferredPushOutdated(wake, readAt) != "" {
		s.logger.Info("deferred resume: not handing the stream over again", "because", taken+unsure)
		return
	}
	s.logger.Info("deferred resume: the speaker answered the push but never took the stream, handing it over once more", "source", np.Source)
	s.pushDeferredLocked(d, wake, againAt, true)
}

// newerPlaySince reports a play the user or an own wake of STR's started.
func (s *Server) newerPlaySince(t time.Time) bool {
	return s.standbyStop.userPlayedAfter(t) || s.requestedPlaySince(t) || s.ownWakeForPlay() != ""
}

// noteDeferredStandby is the bus reporting the speaker in standby.
func (s *Server) noteDeferredStandby() {
	s.deferredMu.Lock()
	s.deferredEnteredAt = time.Now()
	s.deferredMu.Unlock()
}

// wentOffSince reports a standby at or after t.
func (s *Server) wentOffSince(t time.Time) bool {
	s.deferredMu.Lock()
	defer s.deferredMu.Unlock()
	return !s.deferredEnteredAt.Before(t)
}

// mayPlayDeferred is the gate of the push. since is when the last look at the
// speaker in front of it began.
func (s *Server) mayPlayDeferred(wake deferredWake, since time.Time, uriSent bool) bool {
	// The bus can be behind, so the speaker is asked as well before Play. It
	// answered as switched on right before the push, so no answer now is the
	// push keeping it busy; going off meanwhile still shows on the bus.
	if uriSent {
		if np, err := s.readBoxNowWithin(time.Second); err == nil && np.Source == "STANDBY" && !s.wentOffSince(since) {
			s.noteDeferredStandby()
		}
	}
	return !s.newerPlaySince(since) && !s.wentOffSince(since) && s.deferredDropsNow() == wake.drops
}

// haltDeferredPushLocked silences a push the speaker went off or was stopped
// under. What becomes of the speaker and of the resume is decided when a late
// key frame has had its time. The caller holds boxCmdMu.
func (s *Server) haltDeferredPushLocked(d *deferredResume, wake deferredWake, readAt time.Time, uriSent, playSent bool) {
	// A station, an input or a stream of somebody else's is not ours to stop.
	if why, _ := s.speakerTakenSinceWake(d.boxURL); why != "" {
		s.logger.Info("deferred resume: the speaker was given something else during the push, leaving it alone", "why", why)
		return
	}
	// Until it is decided, no other recovery starts the stream again.
	s.NoteUserStop()
	s.standbyStop.noteStop()
	if s.queue != nil && s.queue.isActive() {
		s.stopQueueForStandby("the speaker went off while the folder was being resumed")
	}
	if uriSent {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := s.renderer.Stop(ctx); err != nil {
			s.logger.Debug("deferred resume: transport stop returned (expected if already off)", "err", err)
		}
		if err := s.renderer.ClearURI(ctx); err != nil {
			s.logger.Debug("deferred resume: transport clear returned (expected if already off)", "err", err)
		}
	}
	kept := s.keepDeferredUndecided(d, wake)
	s.logger.Info("deferred resume: the speaker went off or was stopped during the push, silenced it", "uriSent", uriSent, "playSent", playSent, "undecided", kept)
	if !kept {
		s.noteStandbyStop()
	}
	if !s.wentOffSince(readAt) {
		return
	}
	s.deferredMu.Lock()
	entered := s.deferredEnteredAt
	s.deferredMu.Unlock()
	clock := s.deferredClock()
	time.AfterFunc(max(clock.settle, clock.lateKey-time.Since(entered)), func() { s.decideDeferred(d, wake, readAt) })
}

// secondKeySince also counts a key only the speaker's log named.
func (s *Server) secondKeySince(wokeAt time.Time) bool {
	return s.userActivityFn != nil && s.userActivityFn().Sub(wokeAt) >= deferredSwitchOnKeyLag || s.deferredKeys.othersSince(wokeAt) > 0
}

// keepDeferredUndecided keeps d until decideDeferred, unless it is known already
// that the user ended it. A speaker that never sent a key frame cannot tell, and
// counts as switched off, and so does one that flaps again.
func (s *Server) keepDeferredUndecided(d *deferredResume, wake deferredWake) bool {
	if d.flapped || s.userActivityFn == nil || s.userActivityFn().IsZero() {
		return false
	}
	s.deferredMu.Lock()
	defer s.deferredMu.Unlock()
	if s.deferred != nil || s.deferredDrops != wake.drops {
		return false
	}
	d.undecided, d.unpushedAt, d.wokeAt = true, time.Now(), wake.at
	s.deferred = d
	return true
}

// decideDeferred ends the wait for a late key frame.
func (s *Server) decideDeferred(d *deferredResume, wake deferredWake, readAt time.Time) {
	second := s.secondKeySince(wake.at)
	s.deferredMu.Lock()
	kept := s.deferred == d && d.undecided
	if kept {
		d.undecided, d.flapped, d.unpushedAt = false, true, time.Time{}
	}
	out := s.deferredLeftAt.Sub(s.deferredEnteredAt)
	s.deferredMu.Unlock()
	flap := out >= 0 && out <= deferredFlap
	if second || !flap {
		if kept {
			s.dropDeferredResume("the speaker was switched off during the push")
		}
		if second {
			s.putBackToStandby(wake, readAt, out)
		}
		return
	}
	if !kept {
		return
	}
	s.logger.Info("deferred resume: the standby during the push was a short flap without a key, running the kept resume again", "flapMs", out.Milliseconds())
	s.ClearUserStop()
	s.standbyStop.forgetStop()
	s.RunDeferredResume()
}

// putBackToStandby switches a speaker off again that the user switched off
// during the push and the push switched on. A key frame does not say which key
// it was, so all of this has to hold: it was out of standby again after longer
// than a flap (out), exactly one key came since the switch-on and the speaker's
// log does not know it as another than POWER, no frame waits that could say
// more, nothing was asked for since, and the speaker is on nothing but the
// push's leftovers, in no group.
func (s *Server) putBackToStandby(wake deferredWake, readAt time.Time, out time.Duration) {
	s.boxCmdMu.Lock()
	defer s.boxCmdMu.Unlock()
	key := ""
	if s.keySinceFn != nil {
		key, _ = s.keySinceFn(readAt)
	}
	keys := s.deferredKeys.othersSince(wake.at)
	why := ""
	switch {
	case out <= deferredFlap:
		why = "it did not come back on, or so soon that the standby can be the firmware's own"
	case keys > 1 || keys == 0 && key != "POWER":
		why = "not exactly one key since the switch-on"
	case key != "" && key != "POWER":
		why = "the key was not the power key"
	case s.framesWaitingFn != nil && s.framesWaitingFn(time.Now()):
		why = "the speaker has reported more that is not read yet"
	case s.boxInZone():
		why = "it is in a group"
	}
	if why != "" {
		s.logger.Info("deferred resume: switched off during the push, left as it is", "because", why, "keys", keys)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	np, err := s.readBoxNowWithin(deferredResumeReadBudget)
	if err != nil || np.Source != "UPNP" && np.Source != "INVALID_SOURCE" ||
		s.deferredKeys.othersSince(wake.at) != keys || s.newerPlaySince(readAt) {
		s.logger.Info("deferred resume: switched off during the push, left as it is", "because", "it is off, on something else or in use", "err", err)
		return
	}
	s.noteStandbyStop()
	undo := s.standbyStop.noteSwitchedOff(time.Now())
	if err := s.sleepStandby(ctx, s.boxHost); err != nil {
		undo()
		s.logger.Warn("deferred resume: switched off during the push, but the speaker could not be put back to standby", "err", err)
		return
	}
	s.logger.Info("deferred resume: switched off during the push and woken by it, put the speaker back to standby", "standbyMs", out.Milliseconds())
}
