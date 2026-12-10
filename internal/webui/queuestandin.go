package webui

// A folder key the speaker switched itself on for.
//
// A folder (queue) preset is registered on the speaker as a native station,
// /stream/<slot> on STR's stream proxy, that only stands in for the folder:
// STR's folder start stops it and hands the folder's first song over through
// UPnP. A press of the key on a speaker in standby, on the speaker itself or
// through its own key API (/api/box/presets/recall), makes the FIRMWARE select
// that station first: the speaker switches itself on at its own level and
// fetches the station before STR has done anything. By the time the folder
// start reads the speaker it is awake, so the muted wake for a new play
// (newplaywake.go, #2420) never runs. Live on a Portable (2026-12-10): woken at
// its own level 30 with a start volume of 5, the stand-in played about a
// second of the folder's first song at 30, the start volume came 3.5 s after
// the press, and the UPnP hand-over 0.3 s after that.
//
// Two layers, the same two the muted wake uses:
//
//  1. The stand-in is silent (streamproxy/queuestandin.go). From the moment a
//     folder start is armed for a slot until its first song was handed over,
//     the slot's own station is served silent MP3 frames instead of the
//     folder's first song. This alone keeps the song from being heard early.
//  2. The level. A folder key whose selection switched the speaker on is
//     muted at once and its level put back after the hand-over, exactly as
//     the muted wake's restore does: the start volume when one is set, else
//     the level from before standby. Without this the first song itself
//     started at the speaker's own power-on level whenever the hand-over beat
//     the start volume's power-on watch (it polls once a second and waits
//     1.2 s after the speaker plays), which the live run missed by 0.3 s.
//
// Radio and Spotify keys take neither: the silence is only ever armed by a
// folder start, and the mute only by the folder key's press.

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/JRpersonal/streborn/internal/streamproxy"
)

// queueStandInMaxHold bounds the stand-in silence when nothing ends it: a
// wake (about 8.5 s at most) plus the hand-over with its one retry.
const queueStandInMaxHold = 20 * time.Second

// hushQueueStandIn arms the stand-in silence for slot: a folder start for it
// is in flight. It replaces any earlier one.
func (s *Server) hushQueueStandIn(slot int) {
	if slot <= 0 {
		return
	}
	done := make(chan struct{})
	s.queueMu.Lock()
	s.releaseQueueStandInLocked()
	s.queueStandInSlot, s.queueStandInDone = slot, done
	s.queueStandInTimer = time.AfterFunc(queueStandInMaxHold, func() {
		s.queueMu.Lock()
		mine := s.queueStandInDone == done
		if mine {
			s.releaseQueueStandInLocked()
		}
		s.queueMu.Unlock()
		if mine {
			s.standInLogger().Warn("queue: the folder key's own station was silenced for too long, serving it again", "slot", slot)
		}
	})
	s.queueMu.Unlock()
}

// releaseQueueStandIn ends the stand-in silence, if one is armed. why names
// the reason for the log.
func (s *Server) releaseQueueStandIn(why string) {
	s.queueMu.Lock()
	slot := s.queueStandInSlot
	armed := s.releaseQueueStandInLocked()
	s.queueMu.Unlock()
	if armed {
		s.standInLogger().Info("queue: the folder key's own station is served again", "slot", slot, "why", why)
	}
}

// standInLogger is s.logger, or the default logger for a Server built without
// one: the stand-in is armed by every folder start, also in a bare test
// server, and its bound fires on a timer long after.
func (s *Server) standInLogger() *slog.Logger {
	if s.logger != nil {
		return s.logger
	}
	return slog.Default()
}

// releaseQueueStandInLocked ends the stand-in silence and reports whether one
// was armed. The caller holds queueMu.
func (s *Server) releaseQueueStandInLocked() bool {
	if s.queueStandInDone == nil {
		return false
	}
	if s.queueStandInTimer != nil {
		s.queueStandInTimer.Stop()
		s.queueStandInTimer = nil
	}
	close(s.queueStandInDone)
	s.queueStandInDone = nil
	s.queueStandInSlot = 0
	return true
}

// QueueStandInSilence is the stream proxy's question for a fetch of a folder
// key's own station: is a folder start for slot in flight? It returns the
// channel that closes when the start's first song was handed over (or the
// start ended otherwise), nil when no start for slot is in flight.
func (s *Server) QueueStandInSilence(slot int) <-chan struct{} {
	s.queueMu.Lock()
	defer s.queueMu.Unlock()
	if s.queueStandInDone == nil || s.queueStandInSlot != slot {
		return nil
	}
	return s.queueStandInDone
}

// folderKeySelfWakeWindow is how close to the speaker leaving standby a
// folder key's selection has to be for the selection to be what switched the
// speaker on. The two gabbo frames arrive milliseconds apart (live: source
// edge 05.559, selection 05.564); the window covers a frame order that comes
// the other way round and a slow read loop.
const (
	folderKeySelfWakeBefore = 2 * time.Second
	folderKeySelfWakeAfter  = 5 * time.Second
)

// leftStandbyAt is when the gabbo source edge last showed the speaker leaving
// standby, zero when it never did.
func (s *Server) leftStandbyAt() time.Time {
	f := &s.groupFollow
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.leftStandbyAt
}

// speakerSwitchedOnForKey reports whether the speaker, awake now (before),
// left standby by itself for the key selection at.
func (s *Server) speakerSwitchedOnForKey(before nowPlayingSnapshot, at time.Time) bool {
	if s.boxHost == "" || before.Source == "" || before.Source == "STANDBY" {
		return false
	}
	left := s.leftStandbyAt()
	if left.IsZero() {
		return false
	}
	d := at.Sub(left)
	return d >= -folderKeySelfWakeBefore && d <= folderKeySelfWakeAfter
}

// ensureBoxReadyForNewPlayFolderKey is ensureBoxReadyForNewPlay for a folder
// key's press. A speaker in standby takes the muted wake; a speaker the key's
// own selection switched on is muted where it stands (muteSelfWokenFolderKey);
// any other speaker is left as it is. playSent is the same contract.
func (s *Server) ensureBoxReadyForNewPlayFolderKey(ctx context.Context, press SlotPress, target streamproxy.NewPlayTarget) (playSent func(delivered bool)) {
	if s.boxHost == "" {
		s.ensureBoxReady(ctx)
		return func(bool) {}
	}
	var before nowPlayingSnapshot
	if np, err := s.readBoxNowWithin(quietWakeStepBudget); err == nil {
		before = snapshotOf(np)
	}
	// The awake speaker's share of the new-play preparation (a native Spotify
	// paused, a gate left waiting released) applies here too; for a speaker
	// in standby this is the whole muted wake.
	sent := s.ensureBoxReadyForNewPlay(ctx, before, target)
	if before.Source == "STANDBY" || !s.speakerSwitchedOnForKey(before, press.At) {
		return sent
	}
	if why := s.ownWakeForPlay(); why != "" {
		// STR is already holding the level for a wake of its own; that wake
		// puts it back.
		return sent
	}
	mute := s.muteSelfWokenFolderKey(ctx, before)
	return func(delivered bool) {
		sent(delivered)
		mute(delivered)
	}
}

// muteSelfWokenFolderKey mutes a speaker the folder key's own selection
// switched on, until the folder's first song was handed over. The level then
// comes back the way it does after a muted wake for a new play
// (restoreAfterNewPlay): the start volume when one is set, else the level
// from before standby. A failed start puts the level back too, and a mute
// that could not be written leaves the level alone.
func (s *Server) muteSelfWokenFolderKey(ctx context.Context, before nowPlayingSnapshot) (playSent func(delivered bool)) {
	ctx = context.WithoutCancel(ctx)
	in := s.wakeLevelInputsNow(ctx)
	in.forPlay = true
	stepCtx, cancel := quietWakeStepCtx()
	defer cancel()
	speakerLevel := 0
	if v, err := s.ownVolume(stepCtx); err == nil {
		speakerLevel = v.Actual
	}
	s.newPlayLevel.arm()
	if speakerLevel > 0 {
		// The level the speaker came up at by itself: its power-on level,
		// which the restore and its echo watch know it by.
		s.newPlayLevel.mu.Lock()
		if s.newPlayLevel.powerOn == 0 {
			s.newPlayLevel.powerOn = speakerLevel
		}
		s.newPlayLevel.mu.Unlock()
	}
	if err := s.setOwnLevel(stepCtx, 0); err != nil {
		s.newPlayLevel.stopMuting()
		s.newPlayLevel.episodeDone()
		s.logger.Warn("wake: could not mute the speaker the folder key switched on, its level stays as it is",
			"speakerLevel", speakerLevel, "err", err)
		return func(bool) {}
	}
	restoreTo, restoreFrom := s.wakeRestoreTarget(in, s.newPlayLevel.powerOnLevel())
	s.logger.Info("wake: the speaker switched itself on for the folder key, muted until the folder's first song plays",
		"speakerLevel", speakerLevel, "restoreTo", restoreTo, "from", restoreFrom,
		"source", before.Source, "item", before.ItemName)
	var once sync.Once
	return func(delivered bool) {
		once.Do(func() {
			s.newPlayLevel.stopMuting()
			if !delivered {
				s.logger.Warn("wake: the folder after the speaker switched itself on was not started, putting the level back",
					"restoreTo", restoreTo, "from", restoreFrom)
			}
			go s.restoreAfterNewPlay(in, before)
		})
	}
}
