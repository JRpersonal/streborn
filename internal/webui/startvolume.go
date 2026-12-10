// startvolume.go: a fixed level the speaker returns to when it starts playing
// after a rest.
//
// Asked for by a Portable and ST20 owner on 2026-09-26. His speakers do not
// keep their level over a power cycle, so every morning starts at whatever the
// firmware happened to keep. Mine do keep it, which is why I first told him it
// was not a problem; he was right and I was wrong.
//
// Deliberately narrow. It applies when the speaker starts playing after it was
// switched on, and nowhere else: a volume the user set while the music plays
// is theirs and must never be overwritten. Off by default, because a speaker
// that quietly changes its own volume is worse than one that forgets.
//
// "Starts playing after it was switched on" covers both ways that happens:
// STR's own resume, and the speaker resuming its last station by itself. The
// Portable does the latter on a power-on with the remote, so STR's resume
// never ran there and the start level was never set (mail 2026-10-06).

package webui

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// defaultStartVolumePath is the NAND file holding the level. Absent or empty
// means off, which is the default.
const defaultStartVolumePath = "/mnt/nv/streborn/start-volume"

// startVolumeApplyDelay is how long after playback starts the level is set.
//
// Not before: the firmware settles its own volume as the source comes up, and
// a value written into that window is overwritten by the box itself. This is
// the same lesson the fleet tests learned the hard way, where a volume set
// before play simply did not stick.
const startVolumeApplyDelay = 1200 * time.Millisecond

// startVolume returns the configured level and whether it is set at all.
func (s *Server) startVolume() (int, bool) {
	path := s.startVolumePath
	if path == "" {
		path = defaultStartVolumePath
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

// applyStartVolume sets the configured level shortly after an automatic resume
// has started playing. A no-op when the feature is off, which is the default.
//
// Called only from the wake/resume paths. It must never run on a play the user
// started, because then it would fight their own volume knob.
func (s *Server) applyStartVolume(reason string) {
	vol, ok := s.startVolume()
	if !ok || (s.boxHost == "" && s.setVolumeFn == nil) {
		return
	}
	// A start level above the ceiling starts at the ceiling instead.
	vol = s.capVolume(vol)
	// once per power-on: STR's resume and the power-on watch below can both
	// notice the same start
	s.startVolumeMu.Lock()
	if !s.startVolumeAt.IsZero() && time.Since(s.startVolumeAt) < startVolumeOnce {
		since := time.Since(s.startVolumeAt)
		s.startVolumeMu.Unlock()
		// Logged: a skipped start level used to leave no trace, and a speaker
		// that came back loud read as a bug with no cause in the bundle.
		s.logger.Info("start volume: set moments ago for this power-on, not setting it again",
			"sinceMs", since.Milliseconds(), "reason", reason)
		return
	}
	s.startVolumeAt = time.Now()
	s.startVolumeMu.Unlock()
	go func() {
		time.Sleep(startVolumeApplyDelay)
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		set := s.setVolumeFn
		if set == nil {
			set = func(ctx context.Context, v int) error { return levelsClient(s.boxHost).SetVolume(ctx, v) }
		}
		s.noteOwnVolumeWrite(vol)
		if err := set(ctx, vol); err != nil {
			s.logger.Warn("start volume: could not set the level", "err", err, "vol", vol, "reason", reason)
			return
		}
		// The start level is the listener's own: no station has a share in
		// it (stationvolume.go).
		s.stationVolumeListenerLevelSet("the start volume set the level")
		s.logger.Info("start volume: set the speaker to its start level", "vol", vol, "reason", reason)
	}()
}

// startVolumeOnce is how long after one start level another is not applied:
// one power-on, one level.
const startVolumeOnce = 30 * time.Second

// forgetStartVolumeOnStandby ends the once-per-power-on window when the speaker
// goes to standby. Without it, switching the speaker off and on again within
// startVolumeOnce skipped the start level of the second power-on, and the
// speaker played at its own power-on level (30 on a Portable) instead of the
// start volume (live on Jens' Portable, 2026-12-10: on at 04:19:39 got 5, off
// at 04:19:52, on at 04:19:57 stayed at 30).
func (s *Server) forgetStartVolumeOnStandby() {
	s.startVolumeMu.Lock()
	s.startVolumeAt = time.Time{}
	s.startVolumeMu.Unlock()
}

// startVolumeTiming is how long the power-on watch waits for the speaker to
// play, and how often it looks. The tests install a faster copy on the Server
// instead of mutating package state, so they can run in parallel.
type startVolumeTiming struct {
	watchFor  time.Duration
	watchPoll time.Duration
}

// productionStartVolumeTiming holds the real values; the tests shrink copies.
var productionStartVolumeTiming = startVolumeTiming{
	watchFor:  15 * time.Second,
	watchPoll: time.Second,
}

// startVolumeTimes is the power-on watch clock: the production values unless a
// test installed a faster one.
func (s *Server) startVolumeTimes() *startVolumeTiming {
	if s.startVolumeTiming != nil {
		return s.startVolumeTiming
	}
	return &productionStartVolumeTiming
}

// applyStartVolumeAfterPowerOn watches the first seconds after the speaker
// was switched on and sets the start level once it plays. A speaker that
// stays silent gets nothing.
//
// "Switched on" here means by the user: the power key, the remote, the app's
// power button. A standby exit that is STR's own wake for a play the user just
// started (a preset, a station, a Spotify hand-over, a group join) is left to
// that wake, which sets the level itself once: the start volume for a play
// (wakeRestoreTarget, #2181), the level from before standby for a group join.
// Writing the start level on top of the wake's own restore made the level
// jump a second later: an ST10 woken for a preset picked in the app came back
// at 12 and then jumped to 71 (#1774).
func (s *Server) applyStartVolumeAfterPowerOn() {
	if _, ok := s.startVolume(); !ok {
		return
	}
	if why := s.ownWakeForPlay(); why != "" {
		s.logger.Info("start volume: STR woke the speaker for a play, the wake sets the level itself", "wake", why)
		return
	}
	go func() {
		times := s.startVolumeTimes()
		deadline := time.Now().Add(times.watchFor)
		for time.Now().Before(deadline) {
			time.Sleep(times.watchPoll)
			// A play started while the watch runs can still have taken the
			// standby wake (the speaker answered STANDBY to it while already
			// coming up), so look again before each decision.
			if why := s.ownWakeForPlay(); why != "" {
				s.logger.Info("start volume: STR woke the speaker for a play, the wake sets the level itself", "wake", why)
				return
			}
			if standby, busy := s.boxPlayState(); busy && !standby {
				s.applyStartVolume("power-on")
				return
			}
		}
		s.logger.Info("start volume: the speaker did not start playing after the power-on, nothing to set")
	}()
}

// ownWakeForPlay names the wake when the speaker is coming out of standby
// because STR woke it for something the user started, "" when it is not:
//
//   - a muted wake for a new play (newplaywake.go) whose level restore has not
//     finished: a preset, a station, a library item picked in the app;
//   - the settling window of a quiet wake for a group join or a silent wake
//     for a play (a Spotify hand-over), which both stamp groupWake's episode.
func (s *Server) ownWakeForPlay() string {
	if s.newPlayLevel.inEpisode() {
		return "new play"
	}
	if s.groupWake.episodeActive() {
		return "group or silent wake"
	}
	return ""
}

// handleStartVolume reads or sets the per-box start level.
//
// GET  -> {supported: true, volume: N}  (0 = off)
// POST {"volume": N}                     (0 or absent = off, 1..100 = level)
func (s *Server) handleStartVolume(w http.ResponseWriter, r *http.Request) {
	if !isLocalRequest(r) {
		refuseLANOnly(w, r, "only allowed from LAN")
		return
	}
	path := s.startVolumePath
	if path == "" {
		path = defaultStartVolumePath
	}
	switch r.Method {
	case http.MethodGet:
		vol, ok := s.startVolume()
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
		prev, _ := s.startVolume()
		if err := persistFlagFile(path, strconv.Itoa(body.Volume)); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		_ = exec.Command("sync").Run()
		// Who set it, from what. A start level of 100 nobody remembered
		// setting woke a speaker at full volume every morning (#2070), and
		// the bundle could not say whether the desktop app or a thumb on the
		// phone page's slider had written it. The user agent tells the two
		// apart (the phone page reports a mobile browser).
		s.logger.Info("start volume set", "vol", body.Volume, "was", prev,
			"remote", r.RemoteAddr, "ua", r.UserAgent())
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "volume": body.Volume})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}
