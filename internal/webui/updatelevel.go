package webui

import (
	"context"
	"net/http"
)

// updatelevel.go: the level a speaker had before an STR update restarted it.
//
// An update reboots the speaker, and the firmware comes back at the level it
// stored itself, not at the one it played at. A level set over the network
// (the app's slider, a group main speaker passing its volume on) is often not
// the stored one: in the 2026-12-12 fleet roll an ST10 left at 0 came back at
// 10, and on 2026-11-23 a Portable left at 5 came back at 30. The desktop app
// reads the level before the upload and, once the speaker is confirmed on the
// new build, hands it back here (PUT /api/box/volume with afterUpdate).
//
// Written into an awake speaker, the level holds. Written into a speaker in
// standby, it is accepted and then replaced by the firmware's own power-on
// level when the speaker is switched on (setVolumeOnFirstLife has the
// measurement). So for a speaker in standby the level is also held here and
// set at the next power-on, by the same power-on write the start volume uses
// (startvolume.go): the box ws edge, the power-on watch, STR's own power-on
// resume, with its settle window against the firmware putting its own level
// back. Nothing parallel to that machinery, only a second source for its
// level:
//
//   - A configured start volume wins. It is the owner's own choice of the
//     level the speaker starts at, and the app does not hand a level over
//     for such a speaker at all.
//   - A wake of STR's own for a play or a group sets the level itself
//     (wakelevel.go); the level written here is its remembered level as
//     well (noteLevelWritten), so the held one is dropped there.
//   - A level set through STR's volume API since is newer and wins; the
//     held one is dropped.
//   - It is used once: the first power-on sets it, and a speaker that was on
//     and is switched off again has had its power-on.
//
// The level lives in memory only. It is handed over after the update's own
// restart, and a restart after that brings the speaker back at the level it
// stored, which is then the level it went into standby with.

// Where a power-on's level comes from, for the log.
const (
	startLevelFromStartVolume = "start volume"
	startLevelFromUpdate      = "the level before the STR update"
)

// holdUpdateLevel keeps vol for the next power-on.
func (s *Server) holdUpdateLevel(vol int) {
	s.startVolumeMu.Lock()
	s.updateLevel, s.updateLevelSet = vol, true
	s.startVolumeMu.Unlock()
}

// updateLevelHeld returns the level held for the next power-on.
func (s *Server) updateLevelHeld() (int, bool) {
	s.startVolumeMu.Lock()
	defer s.startVolumeMu.Unlock()
	return s.updateLevel, s.updateLevelSet
}

// dropUpdateLevel forgets the held level; why goes into the log line, which
// is written only when there was one.
func (s *Server) dropUpdateLevel(why string) {
	s.startVolumeMu.Lock()
	vol, was := s.updateLevel, s.updateLevelSet
	s.updateLevel, s.updateLevelSet = 0, false
	s.startVolumeMu.Unlock()
	if was {
		s.logger.Info("update level: the level from before the update is no longer held for the next power-on",
			"vol", vol, "why", why)
	}
}

// putBackUpdateLevel is PUT /api/box/volume with afterUpdate: the desktop app
// putting back the level the speaker had before an STR update restarted it.
// vol is capped at the ceiling already. It is no person's level change: no
// station correction, no end of a restore's watch. The reply says whether
// the level is held for the next power-on, which the app writes into its
// update journal.
func (s *Server) putBackUpdateLevel(ctx context.Context, w http.ResponseWriter, r *http.Request, vol int) {
	s.noteOwnVolumeWrite(vol)
	if err := s.writeOwnLevel(ctx, vol); err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	// STR's own wakes put this level back (a 0 is never one, wakelevel.go).
	s.noteLevelWritten(vol)
	// An unreadable play state counts as standby: holding the level costs
	// nothing on a speaker that turns out to be on.
	standby, _ := s.boxPlayState()
	if standby {
		s.holdUpdateLevel(vol)
	}
	_, startSet := s.startVolume()
	s.logger.Info("update level: put back the level the speaker had before the STR update",
		"vol", vol, "standby", standby, "heldForPowerOn", standby, "startVolumeWins", standby && startSet,
		"remote", r.RemoteAddr)
	writeJSON(w, http.StatusOK, map[string]any{"value": vol, "heldForPowerOn": standby})
}
