package webui

// An update that is short of memory: restart first, and start over once.
//
// The update waits in memory (18 MB) while it is copied to the flash, and a
// speaker that has been playing has less to spare than one that has just
// started: stopping the music does not bring the Bose software's memory back.
// So when the update would leave less than updateRoomyRAM, the speaker
// restarts BEFORE it downloads anything and carries on by itself afterwards.
//
// The second half covers an update the speaker did not survive all the same.
//
// Two SoundTouch 20 updated from the phone while they played restarted in the
// middle of writing the new version and came back on the old one (#1798,
// #2821). The first one took the same update without trouble when its owner
// started it again with the speaker in standby. Right after the restart the
// speaker is in exactly that state, with the most free memory it ever has, so
// it starts the update over by itself, once. This is still the update the
// owner asked for: the marker of that update is what starts it, a second
// restart on the old version ends it, and so does an hour having passed.

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"github.com/JRpersonal/streborn/internal/clocksync"
)

var (
	// updateAgainSettle is how long the restarted speaker is left alone first,
	// while the Bose software starts and Wi-Fi and the clock come up.
	updateAgainSettle = time.Minute
	// updateAgainProbeEvery and updateAgainWaitFor bound the wait for the
	// network after that.
	updateAgainProbeEvery = 15 * time.Second
	updateAgainWaitFor    = 5 * time.Minute
	// updateRoomyRAM is the memory that has to be left with the whole update
	// in memory for it to start without a restart. Measured on the copy to the
	// flash (2026-12-27): 18.1 to 24.2 MB left took 4.3 to 4.7 s, 17.2 MB
	// took 9.3 s, and with 16.2 MB the speaker restarted in the middle.
	updateRoomyRAM int64 = 19 << 20
	// updateAgainMaxAge is how old the update may be. A speaker unplugged in
	// the middle of one and switched on days later does not start updating.
	updateAgainMaxAge = time.Hour
	// updateAgainNow is the wall clock the age is judged by.
	updateAgainNow = time.Now
)

// restartForMemory restarts the speaker when the update, waiting in memory with
// staged bytes (fewer than its size when it is packed), would leave it short.
// The restart ends this process, so when it
// returns the update goes on without one. The marker p makes the speaker carry
// on after the restart. A coprocessor Wi-Fi speaker is never restarted for
// this: it may stay dark until it is unplugged (otarestart.go). Neither is one
// whose agent exists only in memory (ota_rescue.go): this update is what puts
// it on the storage.
func (s *Server) restartForMemory(p selfUpdatePending, size, staged int64) {
	fx := s.otaFx()
	planned := p
	memKB := fx.memAvailableKB()
	if memKB < 0 || memKB*1024-staged >= updateRoomyRAM {
		return
	}
	if fx.nandHasRoom(filepath.Dir(agentBinNANDPath), size) {
		return // the update goes straight to the flash
	}
	if why := rebootUnsafe(s.otaSt(), fx); why != "" {
		s.logger.Warn("self-update: short of memory, but this speaker is not restarted for it", "memAvailableKB", memKB, "why", why)
		return
	}
	if mode := fx.wlanMode(); mode == otaRestartOnlyWLANMode {
		s.logger.Info("self-update: short of memory, but this speaker is not restarted for it", "memAvailableKB", memKB, "wlanMode", mode)
		return
	}
	planned.Planned = true
	planned.Resume = s.planUpdateResume(s.hushForUpload("agent-update"))
	// Without the restart the update itself finds the speaker already quiet and
	// takes what played from here (installAgentUpload).
	s.resumeBeforeRestart.Store(planned.Resume)
	if err := writeJSONFile(selfUpdatePendingPath, planned); err != nil {
		s.logger.Warn("self-update: could not prepare the restart, updating without it", "err", err)
		return
	}
	// This restart must not switch the music on (resume_standby.go).
	if err := os.WriteFile(otaRebootMarkerPath, []byte(time.Now().UTC().Format(time.RFC3339)+"\n"), 0o644); err != nil {
		s.logger.Warn("could not write OTA-reboot marker; the power-on resume may fire", "err", err)
	}
	s.logger.Info("self-update: short of memory for this update, restarting the speaker first", "memAvailableKB", memKB, "bytes", staged)
	s.selfUpd.set("rebooting", "")
	fx.sleep(4 * time.Second) // lets the phone read "rebooting" and the marker reach the flash
	err := fx.reboot()
	if err == nil {
		// Accepted is not restarted (settleOTAHandOver waits the same way).
		fx.sleep(otaRebootGrace)
	}
	s.logger.Warn("self-update: the speaker did not restart, updating without it", "err", err)
	_ = os.Remove(otaRebootMarkerPath)
	if err := writeJSONFile(selfUpdatePendingPath, p); err != nil {
		s.logger.Warn("self-update: could not take the planned restart back out of the marker", "err", err)
	}
	s.selfUpd.set("downloading", "agent")
}

// startUpdateAgain starts the update p over in the background and reports
// whether it did. It does so once per update, and only when the speaker came
// back on the very version the update started from. msg is what the first
// attempt ended with, for the card when this one cannot start.
func (s *Server) startUpdateAgain(p selfUpdatePending, now, msg string) bool {
	if p.Retried || now != p.From || p.At.IsZero() {
		return false
	}
	p.Retried = true
	// Written before anything else: a restart from here on must not find a
	// marker that allows yet another attempt.
	if err := writeJSONFile(selfUpdatePendingPath, p); err != nil {
		s.logger.Warn("self-update: could not mark the second attempt, not starting it", "err", err)
		return false
	}
	if !s.selfUpd.claim() {
		return false
	}
	s.resumeBeforeRestart.Store(p.Resume)
	s.selfUpd.set("downloading", "agent") // the phone keeps following it
	s.logger.Info("self-update: starting the update over once", "version", p.Version, "waitSec", int(updateAgainSettle/time.Second))
	go s.updateAgain(p, msg)
	return true
}

func (s *Server) updateAgain(p selfUpdatePending, msg string) {
	defer s.selfUpd.release()
	if s.waitToUpdateAgain(p.At) {
		s.installLatest(&p)
		s.selfUpd.mu.Lock()
		state, failed := s.selfUpd.state, s.selfUpd.err
		s.selfUpd.mu.Unlock()
		if state != "failed" {
			return // the speaker restarts now; resumeSelfUpdate finishes it
		}
		msg = failed
	}
	s.resumeBeforeRestart.Store(nil)
	s.updateCameBackOld(p, msg)
}

// waitToUpdateAgain waits until the speaker has settled and reaches the
// release host. False when it does not in time, or when the update is too old.
// The speaker has no clock of its own and starts in 2015, and the network can be
// there before the clock is set, so the age waits for a clock that makes sense.
func (s *Server) waitToUpdateAgain(started time.Time) bool {
	ctx := context.Background()
	sleepCtx(ctx, updateAgainSettle)
	until := time.Now().Add(updateAgainWaitFor)
	for !fleetReleaseReachable(ctx) {
		if time.Now().After(until) {
			s.logger.Warn("self-update: no network for the second attempt, leaving it")
			return false
		}
		sleepCtx(ctx, updateAgainProbeEvery)
	}
	for clocksync.Implausible(updateAgainNow()) {
		if time.Now().After(until) {
			s.logger.Warn("self-update: the clock was not set in time for the second attempt, leaving it")
			return false
		}
		sleepCtx(ctx, updateAgainProbeEvery)
	}
	if age := updateAgainNow().Sub(started); age < 0 || age > updateAgainMaxAge {
		s.logger.Info("self-update: the interrupted update is too old to start over", "ageMin", int(age/time.Minute))
		return false
	}
	return true
}
