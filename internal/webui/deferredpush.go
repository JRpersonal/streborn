package webui

// The deferred resume's own push, watched until it has settled (#487).
//
// The push is two calls, SetAVTransportURI and Play, and each can take a second
// or more on a speaker that has just come up. Measured on an ST10 (2027-01-01):
// switched on and, 1.5 s later, off again. The last check in front of the push
// had passed, the speaker went to standby while the push was under way, and
// Play switched it back on. The standby edge was explained as the firmware's
// answer to STR's own push, because the key frame that belongs to it came
// 2.5 s after the edge.
//
// So for this one push, which nobody is waiting for:
//   - a standby edge while it is under way ends it: no Play, or a Stop when
//     Play was already on its way, and an empty transport. Whether it was a key
//     or the firmware cannot be known yet, and silence is the smaller mistake
//     than a speaker that turns itself on;
//   - a key frame close to that edge, before or after it, says it was the user:
//     the speaker is put back to standby if it is on;
//   - an edge without a key never switches the speaker off.
//
// A play the user starts meanwhile ends the watch. How standby edges around any
// other push are read (HandleEnterStandby, #197, #419) is not touched.

import (
	"context"
	"sync"
	"time"
)

const (
	// deferredSwitchOnKeyLag is how long after the wake a key frame may still
	// be the key that switched the speaker on (0.25 s measured).
	deferredSwitchOnKeyLag = time.Second
	// deferredKeyRepeat is how far apart two frames are two presses.
	deferredKeyRepeat = 500 * time.Millisecond
	// deferredLateKey is how long after the standby edge the key frame that
	// belongs to it may arrive (2.5 s measured).
	deferredLateKey = 4 * time.Second
	// deferredKeySettle lets a preset key, whose frame looks the same, name
	// itself as a play before the speaker is switched off.
	deferredKeySettle = 300 * time.Millisecond
	// deferredOffRecheck is how long after the switch-off a speaker that
	// comes back on is still answering the push.
	deferredOffRecheck = 4 * time.Second
)

// deferredPushWatch is the push of one deferred resume. Zero value: none.
type deferredPushWatch struct {
	mu sync.Mutex
	// wokeAt is the switch-on the resume acts on, begin the last look at the
	// speaker before the push, returned when the speaker had answered it.
	wokeAt, begin, returned time.Time
	// edge is the last standby edge since begin, key the last key frame that
	// is not the switch-on's own.
	edge, key time.Time
	// offAt is when the edge was recognised as the user's, lookedAt when the
	// speaker was asked whether it is off since. A wake edge before that look
	// needs nothing: the look sees the speaker on.
	offAt, lookedAt time.Time
	// again: a speaker that came back on after that was switched off once more.
	again bool
}

func (w *deferredPushWatch) start(wokeAt time.Time) (begin time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.wokeAt, w.begin, w.returned = wokeAt, time.Now(), time.Time{}
	w.edge, w.key, w.offAt, w.again = time.Time{}, time.Time{}, time.Time{}, false
	w.lookedAt = time.Time{}
	return w.begin
}

func (w *deferredPushWatch) stop() {
	w.mu.Lock()
	w.begin = time.Time{}
	w.mu.Unlock()
}

func (w *deferredPushWatch) done() {
	w.mu.Lock()
	w.returned = time.Now()
	w.mu.Unlock()
}

// wentOff reports a standby edge since the push began.
func (w *deferredPushWatch) wentOff() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return !w.begin.IsZero() && !w.edge.IsZero()
}

// userOffLocked reports, once, that the edge and a key belong together.
func (w *deferredPushWatch) userOffLocked() bool {
	if w.edge.IsZero() || w.key.IsZero() || !w.offAt.IsZero() ||
		w.key.Sub(w.edge) > deferredLateKey || w.edge.Sub(w.key) > powerKeyAdjacencyWindow {
		return false
	}
	w.offAt = time.Now()
	return true
}

// userPlayedSincePush reports a play the user started since begin.
func (s *Server) userPlayedSincePush(begin time.Time) bool {
	return s.standbyStop.userPlayedAfter(begin) || s.requestedPlaySince(begin) || s.ownWakeForPlay() != ""
}

// deferredPushStandby takes a standby edge and reports whether it falls into
// the deferred resume's push or its settling. Called on the gabbo read loop.
func (s *Server) deferredPushStandby() bool {
	w := &s.deferredPush
	w.mu.Lock()
	begin, now := w.begin, time.Now()
	if begin.IsZero() || (!w.returned.IsZero() && now.Sub(w.returned) > ownPushFlipWindow) {
		w.mu.Unlock()
		return false
	}
	w.mu.Unlock()
	if s.userPlayedSincePush(begin) {
		w.stop()
		return false
	}
	w.mu.Lock()
	w.edge = now
	off := w.userOffLocked()
	w.mu.Unlock()
	if off {
		go s.finishDeferredSwitchOff(begin)
	}
	return true
}

// NoteUserActivity takes a key frame, at the time it arrived: the read loop can
// be seconds behind. Keys STR pressed itself do not come here. Must not block.
func (s *Server) NoteUserActivity(at time.Time) {
	s.deferredKeys.note(at)
	s.dropDeferredOnSecondKey(at)
	w := &s.deferredPush
	w.mu.Lock()
	begin := w.begin
	if begin.IsZero() || at.Sub(w.wokeAt) < deferredSwitchOnKeyLag {
		w.mu.Unlock()
		return
	}
	w.key = at
	off := w.userOffLocked()
	w.mu.Unlock()
	if off {
		go s.finishDeferredSwitchOff(begin)
	}
}

// deferredPushWakeEdge is the speaker leaving standby: right after it was
// recognised as switched off, that is the push still taking effect.
func (s *Server) deferredPushWakeEdge() {
	w := &s.deferredPush
	w.mu.Lock()
	begin := w.begin
	back := !begin.IsZero() && !w.again && !w.lookedAt.IsZero() && time.Since(w.lookedAt) <= deferredOffRecheck
	if back {
		w.again = true
	}
	w.mu.Unlock()
	if back {
		go s.finishDeferredSwitchOff(begin)
	}
}

// mayPlayDeferred is asked between SetAVTransportURI and Play.
func (s *Server) mayPlayDeferred(wake deferredWake, begin time.Time) bool {
	// The read loop can be behind, so the speaker is asked as well. It
	// answered as switched on right before the push, so no answer now is the
	// push keeping it busy; going off meanwhile still shows on the bus.
	if np, err := s.readBoxNowWithin(time.Second); err == nil && np.Source == "STANDBY" {
		s.deferredPushStandby()
		return false
	}
	return !s.userPlayedSincePush(begin) && !s.deferredPush.wentOff() && s.deferredDropsNow() == wake.drops
}

// haltDeferredPushLocked silences a push the speaker was switched off or
// stopped under, and keeps the other recoveries from starting it again. The
// resume is not kept: what STR just sent may itself wake the speaker, and that
// wake would play it. The caller holds boxCmdMu.
func (s *Server) haltDeferredPushLocked() {
	s.noteStandbyStop()
	if s.queue != nil && s.queue.isActive() {
		s.stopQueueForStandby("the speaker went off while the folder was being resumed")
	}
	s.emptyTransportLocked()
}

func (s *Server) emptyTransportLocked() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.renderer.Stop(ctx); err != nil {
		s.logger.Debug("deferred resume: transport stop returned (expected if already off)", "err", err)
	}
	if err := s.renderer.ClearURI(ctx); err != nil {
		s.logger.Debug("deferred resume: transport clear returned (expected if already off)", "err", err)
	}
}

// finishDeferredSwitchOff carries out the switch-off the push ran into.
func (s *Server) finishDeferredSwitchOff(begin time.Time) {
	time.Sleep(deferredKeySettle)
	// Behind the push itself, and behind a play that is starting.
	s.boxCmdMu.Lock()
	defer s.boxCmdMu.Unlock()
	if s.userPlayedSincePush(begin) {
		s.deferredPush.stop()
		s.logger.Info("deferred resume: a newer play came after the switch-off, leaving the speaker on")
		return
	}
	s.haltDeferredPushLocked()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	s.deferredPush.mu.Lock()
	s.deferredPush.lookedAt = time.Now()
	s.deferredPush.mu.Unlock()
	// Read first: on some chassis the request itself wakes a sleeping speaker.
	if src := s.sleepReadSource(ctx, s.boxHost); src == "STANDBY" || src == "" {
		s.logger.Info("deferred resume: switched off with a key during the resume, the speaker is off", "source", src)
		return
	}
	undo := s.standbyStop.noteSwitchedOff(time.Now())
	if err := s.sleepStandby(ctx, s.boxHost); err != nil {
		undo()
		s.logger.Warn("deferred resume: switched off with a key during the resume, but the speaker could not be put back to standby", "err", err)
		return
	}
	s.logger.Info("deferred resume: switched off with a key during the resume, put the speaker back to standby")
}
