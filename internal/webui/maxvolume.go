// maxvolume.go: a ceiling the speaker's volume never stays above.
//
// Asked for by a parent on 2026-11-01: a SoundTouch in a child's room that
// should not be turned up to party level. Built the same way as the start
// volume (startvolume.go): one NAND file per speaker, off by default, set from
// the app with a marker on the volume bar.
//
// Two layers, because no single one sees every way the volume goes up:
//
//   - Every volume STR itself writes for a person (the app and phone sliders,
//     the start volume, an alarm, an announcement, the Spotify app) is capped
//     BEFORE it reaches the speaker, so those never get loud even for a moment.
//   - Everything else (the speaker's own keys, the IR remote, the Bose app,
//     another program on the Bose API) is caught afterwards: the speaker
//     reports every change as a volumeUpdated frame, and a level above the
//     ceiling is turned straight back down. Those can be loud for the fraction
//     of a second the round trip takes; nothing on the agent side can stop a
//     key press inside the firmware before it acts.
//
// While a wake of STR's own holds the speaker muted, the second layer keeps it
// muted instead of writing the ceiling: the ceiling is a level too, and it made
// the speaker audible in the middle of a quiet wake for its group.
//
// A STOCK speaker (or one whose agent is down) has no ceiling at all. The
// limit lives with the agent, which is also why it is per speaker.

package webui

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

// defaultMaxVolumePath is the NAND file holding the ceiling. Absent, empty or
// 0 means off, which is the default.
const defaultMaxVolumePath = "/mnt/nv/streborn/max-volume"

// maxVolumeRecheck is how long after turning the speaker down the agent looks
// again. A held volume key keeps raising the level while the first write is
// on its way, and the frames for those steps arrive while the write is still
// in flight, so one write is not always the last word.
const maxVolumeRecheck = 400 * time.Millisecond

// maxVolumeRounds bounds the turn-down loop for one burst. A key held for a
// long time starts a new burst when the frames resume, so this only stops a
// speaker that refuses the write from being hammered.
const maxVolumeRounds = 5

// maxVolume returns the configured ceiling and whether it is set at all.
func (s *Server) maxVolume() (int, bool) {
	path := s.maxVolumePath
	if path == "" {
		path = defaultMaxVolumePath
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	v, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || v < 1 || v > 100 {
		// 0 is the honest way to store "off", and anything out of range is a
		// damaged file rather than an instruction.
		return 0, false
	}
	return v, true
}

// capVolume returns v, or the ceiling when v is above it. Used on every level
// STR writes for a person, so the speaker never goes up first and comes back
// down a moment later.
func (s *Server) capVolume(v int) int {
	if limit, ok := s.maxVolume(); ok && v > limit {
		return limit
	}
	return v
}

// MaxVolume is capVolume's ceiling for other packages (the Spotify engine
// caps the Spotify app's slider with it). ok=false means no ceiling.
func (s *Server) MaxVolume() (int, bool) { return s.maxVolume() }

// enforceMaxVolume turns the speaker back down when it reported a level above
// the ceiling. Called for every volumeUpdated frame; never blocks.
//
// One turn-down at a time: a held key emits a burst of frames, and starting a
// write for each one would queue a dozen identical writes behind the speaker's
// command lock. Frames that arrive while a write is in flight only update the
// latest level, which the running loop reads when it looks again.
func (s *Server) enforceMaxVolume(level int) {
	limit, ok := s.maxVolume()
	if !ok || level < 0 {
		return
	}
	s.maxVolumeMu.Lock()
	s.maxVolumeLast = level
	if level <= limit || s.maxVolumeBusy || (s.boxHost == "" && s.ownLevelSetFn == nil) {
		s.maxVolumeMu.Unlock()
		return
	}
	s.maxVolumeBusy = true
	s.maxVolumeMu.Unlock()
	go s.turnDownToMax(level, limit)
}

func (s *Server) turnDownToMax(level, limit int) {
	defer func() {
		s.maxVolumeMu.Lock()
		s.maxVolumeBusy = false
		s.maxVolumeMu.Unlock()
	}()
	recheck := s.maxVolumeRecheck
	if recheck == 0 {
		recheck = maxVolumeRecheck
	}
	for round := 0; round < maxVolumeRounds; round++ {
		to, done, err := s.turnDownOnce(limit)
		if done {
			return
		}
		if err != nil {
			s.logger.Warn("max volume: could not turn the speaker back down", "err", err, "level", level, "max", limit)
			return
		}
		if round == 0 {
			s.logger.Info("max volume: turned the speaker back down", "from", level, "to", to)
		}
		time.Sleep(recheck)
		s.maxVolumeMu.Lock()
		last := s.maxVolumeLast
		s.maxVolumeMu.Unlock()
		if last <= limit {
			return
		}
		level = last
	}
	s.logger.Warn("max volume: the speaker kept going above the ceiling", "level", level, "max", limit, "rounds", maxVolumeRounds)
}

// turnLock is a mutex held across a write to the speaker. A channel rather than
// a sync.Mutex so a fake-time test (testing/synctest) can wait on it.
type turnLock struct {
	once sync.Once
	ch   chan struct{}
}

func (l *turnLock) lock() {
	l.once.Do(func() { l.ch = make(chan struct{}, 1) })
	l.ch <- struct{}{}
}

func (l *turnLock) unlock() { <-l.ch }

// turnDownOnce is one write of the turn-down loop. It shares wokenLevelTurn with
// the restore of a muted wake, so the two never write over each other: done is
// true when the restore brought the level under the ceiling meanwhile.
//
// The frame that started the loop can be older than STR's last write: a member
// restored to 3 was turned "down" to its ceiling 5 for a level 10 it had left
// seconds before (2026-12-31). So with a recent write the level is read first,
// and a speaker that is under the ceiling is left alone.
func (s *Server) turnDownOnce(limit int) (to int, done bool, err error) {
	s.wokenLevelTurn.lock()
	defer s.wokenLevelTurn.unlock()
	s.maxVolumeMu.Lock()
	last := s.maxVolumeLast
	s.maxVolumeMu.Unlock()
	if last <= limit {
		return 0, true, nil
	}
	to, wanted := limit, false
	if s.groupWake.mustStayMuted() {
		to, wanted = s.heldTurnDownLevel(limit)
	}
	// A client's level is written without a look: the speaker answers slowly
	// while it joins its group, and plays too loud meanwhile.
	if own, recent := s.lastOwnWrite(); recent && to > 0 && !wanted && (s.boxHost != "" || s.ownVolumeFn != nil) {
		readCtx, readCancel := quietWakeStepCtx()
		v, rerr := s.ownVolume(readCtx)
		readCancel()
		switch {
		case rerr != nil:
			// Unknown: the ceiling is never the one to raise a level.
			if own > 0 {
				to = min(to, own)
			}
		case v.Actual <= limit && s.settledUnderCeiling(last, v.Actual):
			s.logger.Info("max volume: the level above the ceiling was already gone, leaving the speaker",
				"reported", last, "level", v.Actual, "max", limit)
			return 0, true, nil
		}
		// A person turned it down while it was read.
		s.maxVolumeMu.Lock()
		newest := s.maxVolumeLast
		s.maxVolumeMu.Unlock()
		if newest <= limit {
			return 0, true, nil
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return to, false, s.setOwnLevel(ctx, to)
}

// settledUnderCeiling notes the level just read, unless a newer frame than the
// one the turn-down acted on (seen) came while it was read.
func (s *Server) settledUnderCeiling(seen, level int) bool {
	s.maxVolumeMu.Lock()
	defer s.maxVolumeMu.Unlock()
	if s.maxVolumeLast != seen {
		return false
	}
	s.maxVolumeLast = level
	return true
}

// heldTurnDownLevel is where a level above the ceiling goes while a wake holds
// the speaker: back to the level a client set meanwhile, to the ceiling when a
// person turned it up, and back to the mute when nobody did. wanted: it is the
// level a client asked for last.
func (s *Server) heldTurnDownLevel(limit int) (to int, wanted bool) {
	since := s.groupWake.heldSince()
	if v, ok := s.newPlayLevel.clientLevelSince(since); ok {
		return min(v, limit), true
	}
	if s.newPlayLevel.userChangedSince(since) || s.groupWake.levelAskedFor() {
		return limit, false
	}
	return 0, false
}

// noteLevelUnderCeiling tells the turn-down loop the level STR just wrote,
// ahead of the speaker's own frame for it.
func (s *Server) noteLevelUnderCeiling(level int) {
	s.maxVolumeMu.Lock()
	s.maxVolumeLast = level
	s.maxVolumeMu.Unlock()
}

// handleMaxVolume reads or sets the per-box ceiling.
//
// GET  -> {supported: true, volume: N}  (0 = off)
// POST {"volume": N}                     (0 or absent = off, 1..100 = ceiling)
//
// Setting a ceiling below the current level turns the speaker down at once,
// so the setting does what it says the moment it is saved.
func (s *Server) handleMaxVolume(w http.ResponseWriter, r *http.Request) {
	if !isLocalRequest(r) {
		refuseLANOnly(w, r, "only allowed from LAN")
		return
	}
	path := s.maxVolumePath
	if path == "" {
		path = defaultMaxVolumePath
	}
	switch r.Method {
	case http.MethodGet:
		vol, ok := s.maxVolume()
		if !ok {
			vol = 0
		}
		writeJSON(w, http.StatusOK, map[string]any{"supported": true, "volume": vol})
	case http.MethodPost:
		var body struct {
			Volume int `json:"volume"`
		}
		if !decodeJSONRequest(w, r, 4096, &body) {
			return
		}
		if body.Volume < 0 || body.Volume > 100 {
			http.Error(w, "volume must be 0 (off) or 1..100", http.StatusBadRequest)
			return
		}
		if err := persistFlagFile(path, strconv.Itoa(body.Volume)); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		_ = exec.Command("sync").Run()
		s.logger.Info("max volume set", "vol", body.Volume)
		if body.Volume > 0 {
			go s.applyMaxVolumeNow()
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "volume": body.Volume})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// applyMaxVolumeNow reads the speaker's level once and turns it down when a
// freshly saved ceiling is below it. The frames only report changes, so a
// speaker already too loud would otherwise stay that way until somebody
// touched the volume.
func (s *Server) applyMaxVolumeNow() {
	if s.boxHost == "" && s.announceVolumeFn == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	level := s.readVolume(ctx)
	if level < 0 {
		s.logger.Warn("max volume: could not read the speaker's level")
		return
	}
	s.enforceMaxVolume(level)
}
