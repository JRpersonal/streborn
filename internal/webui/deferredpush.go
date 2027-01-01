package webui

// The deferred resume's own push (#487).
//
// A push switches a speaker on that is going to standby: measured on an ST10
// (2027-01-01), switched on and 1.5 s later off again, SetAVTransportURI alone
// brought it back after 0.7 to 2.5 s. So nothing is pushed until the speaker has
// been on and left alone for a while (waitDeferredQuiet).
//
// What is left is a switch-off at the very moment of the push. Then no Play is
// sent, or a Stop, and the transport emptied. A speaker the push woke stays on
// and silent: whether the user switched it off, or off and on again, cannot be
// told (an ST10 sent two key frames for three keys), and one that goes off
// under somebody's hand is the bigger mistake.
//
// A push the speaker accepted is not yet a station that plays: one in its wake
// answered both calls and never fetched the stream. So it is looked at once,
// some seconds later, and the push repeated once (checkDeferredTaken).

import (
	"context"
	"errors"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
	"github.com/JRpersonal/streborn/internal/boxwrites"
	"github.com/JRpersonal/streborn/internal/upnp"
)

// deferredTiming is the clock of the deferred push, a test seam.
type deferredTiming struct {
	// hold is how long the speaker has to be on without a key or a source
	// change before anything is pushed to it.
	hold time.Duration
	// taken is when the speaker is asked whether it plays what it was handed.
	taken time.Duration
}

var productionDeferredTiming = deferredTiming{hold: 3 * time.Second, taken: 5 * time.Second}

func (s *Server) deferredClock() deferredTiming {
	if s.deferredTimes != nil {
		return *s.deferredTimes
	}
	return productionDeferredTiming
}

// pushDeferredLocked hands the dropped stream to the speaker. readAt is when the
// last look at the speaker began, second that this is the repeated push. The
// caller holds boxCmdMu.
func (s *Server) pushDeferredLocked(d *deferredResume, wake deferredWake, readAt time.Time, second bool) {
	// Ledger: the one autonomous UPnP push the agent performs (all other
	// pushes are user actions). Source is by definition just-out-of-standby.
	boxwrites.Note("upnp-resume", "standby-exit")
	folder, over, err := s.pushResumeGatedLocked("deferred resume", d, wake, readAt)
	if over {
		return
	}
	if err != nil {
		s.logger.Warn("deferred resume: re-push failed", "err", err, "url", d.boxURL)
		return
	}
	s.logger.Info("deferred resume: handed the stream the firmware had dropped to the speaker, on the user's own wake (#487)",
		"url", d.boxURL, "title", d.title, "secondTry", second)
	time.AfterFunc(s.deferredClock().taken, func() { s.checkDeferredTaken(d, wake, readAt, folder || second) })
}

// pushResumeGatedLocked pushes d for a resume nobody waits for, and sends nothing
// more once the speaker goes off or something newer starts: then it is over.
// The caller holds boxCmdMu.
func (s *Server) pushResumeGatedLocked(label string, d *deferredResume, wake deferredWake, readAt time.Time) (folder, over bool, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	uriSent := false
	ctx = upnp.WithPlayGate(ctx, func(sent bool) bool {
		uriSent = uriSent || sent
		return s.mayPlayDeferred(wake, readAt, sent)
	})
	folder, err = s.resumePushLocked(ctx, label, true, d.boxURL, d.title, d.art, d.mime, d.capturedTS)
	// A key on the speaker does not wait for the command lock. What it started
	// is not this push's to stop.
	if s.newerPlaySince(readAt) {
		s.logger.Info(label + ": a newer play started while the stream was being handed over, leaving it alone")
		return folder, true, err
	}
	if withheld := errors.Is(err, upnp.ErrPlayWithheld); withheld || s.wentOffSince(readAt) || s.deferredDropsNow() != wake.drops {
		s.haltDeferredPushLocked(label, d, wake, readAt, uriSent, !withheld)
		return folder, true, err
	}
	return folder, false, err
}

// deferredPushOutdated says what ended the push's claim on the speaker since
// readAt, "" for nothing.
func (s *Server) deferredPushOutdated(d *deferredResume, wake deferredWake, readAt time.Time) string {
	switch {
	case s.newerPlaySince(readAt) || s.play.gen() != wake.gen || resumeIsStale(d.boxURL, d.capturedTS, s.play.current()):
		return "a newer play was started"
	case s.wentOffSince(readAt):
		return "the speaker went to standby"
	case s.deferredDropsNow() != wake.drops || s.userStoppedRecently() || s.standbyStoppedRecently():
		return "it was stopped or switched off"
	case s.userActivityFn != nil && s.userActivityFn().After(readAt):
		return "a key was pressed"
	}
	if s.fetchedSince(readAt) {
		// Taken and lost again is the drop recovery's business.
		return "it has fetched the stream"
	}
	return ""
}

// fetchedSince reports that the speaker fetched a stream from STR after t.
func (s *Server) fetchedSince(t time.Time) bool {
	if s.streamActivityFn == nil {
		return false
	}
	fetch, _ := s.streamActivityFn()
	return fetch.After(t)
}

// checkDeferredTaken looks once whether the speaker plays what it was handed,
// and hands it over once more when it never took it. last: no more tries.
func (s *Server) checkDeferredTaken(d *deferredResume, wake deferredWake, readAt time.Time, last bool) {
	np, err := s.readBoxNowWithin(deferredResumeReadBudget)
	if err != nil {
		s.logger.Info("deferred resume: the speaker did not say whether it plays the stream", "err", err)
		return
	}
	if np.Source == "UPNP" && np.IsBusy() {
		s.logger.Info("deferred resume: restored the stream the firmware had dropped, the speaker plays it", "url", d.boxURL)
		return
	}
	why := "that was the last try"
	if !last {
		why = s.deferredPushOutdated(d, wake, readAt)
	}
	if why != "" || !deferredIdle(np) {
		s.logger.Info("deferred resume: the speaker does not play the stream it was handed", "source", np.Source, "playStatus", np.Status(), "because", why)
		return
	}
	s.boxCmdMu.Lock()
	defer s.boxCmdMu.Unlock()
	zone := s.boxInZone()
	// A slow start can have come through while this waited, and the repeat
	// would double it: the last look, and in doubt no repeat.
	againAt := time.Now()
	np, err = s.readBoxNowWithin(deferredResumeReadBudget)
	if why := s.deferredPushOutdated(d, wake, readAt); why != "" || zone || err != nil || !deferredIdle(np) {
		s.logger.Info("deferred resume: not handing the stream over again", "because", why, "zone", zone, "err", err)
		return
	}
	s.logger.Info("deferred resume: the speaker answered the push but never took the stream, handing it over once more", "source", np.Source)
	s.pushDeferredLocked(d, wake, againAt, true)
}

// deferredIdle reports a speaker that is on and stands still.
func deferredIdle(np *boxapi.NowPlaying) bool {
	return np.Source == "INVALID_SOURCE" || np.Source == "UPNP" && np.Status() == "STOP_STATE"
}

// newerPlaySince reports a play the user or an own wake of STR's started.
func (s *Server) newerPlaySince(t time.Time) bool {
	return s.standbyStop.userPlayedAfter(t) || s.requestedPlaySince(t) || s.ownWakeForPlay() != ""
}

// noteDeferredSource is the bus reporting a source change.
func (s *Server) noteDeferredSource(to string) {
	s.deferredMu.Lock()
	s.deferredStirredAt = time.Now()
	if to == "STANDBY" {
		s.deferredEnteredAt = s.deferredStirredAt
	}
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
			s.noteDeferredSource("STANDBY")
		}
	}
	return !s.newerPlaySince(since) && !s.wentOffSince(since) && s.deferredDropsNow() == wake.drops
}

// haltDeferredPushLocked silences a push the speaker went off or was stopped
// under. The caller holds boxCmdMu.
func (s *Server) haltDeferredPushLocked(label string, d *deferredResume, wake deferredWake, readAt time.Time, uriSent, playSent bool) {
	endFolder := func() {
		if s.queue != nil && s.queue.isActive() {
			s.stopQueueForStandby("the speaker went off while the folder was being resumed")
		}
	}
	if !uriSent {
		endFolder()
		// Nothing reached the speaker. Without a key, the next switch-on
		// brings the station.
		s.keepDeferredResume(d, wake.drops)
		s.logger.Info(label + ": the speaker went off or was stopped right before the push, nothing sent")
		return
	}
	// A station, an input or a stream of somebody else's is not ours to stop.
	// The read takes a moment, and a key does not wait for it.
	why, _ := s.speakerTakenSinceWake(d.boxURL, time.Time{})
	if why == "" && s.newerPlaySince(readAt) {
		why = "a newer play was started"
	}
	if why != "" {
		s.logger.Info(label+": the speaker was given something else during the push, leaving it alone", "why", why)
		return
	}
	// No other recovery starts the stream again.
	s.noteStandbyStop()
	endFolder()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.renderer.Stop(ctx); err != nil {
		s.logger.Debug(label+": transport stop returned (expected if already off)", "err", err)
	}
	if err := s.renderer.ClearURI(ctx); err != nil {
		s.logger.Debug(label+": transport clear returned (expected if already off)", "err", err)
	}
	s.logger.Info(label+": the speaker went off or was stopped during the push, silenced it", "playSent", playSent, "wentOff", s.wentOffSince(readAt))
}
