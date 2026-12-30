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

	"github.com/JRpersonal/streborn/internal/boxwrites"
)

// defaultStartVolumePath is the NAND file holding the level. Absent or empty
// means off, which is the default.
const defaultStartVolumePath = "/mnt/nv/streborn/start-volume"

// startVolumeApplyDelay is how long after STR's own resume push the level is
// set (applyStartVolume).
//
// Not before: the firmware settles its own volume as the source comes up, and
// a value written into that window is overwritten by the box itself. This is
// the same lesson the fleet tests learned the hard way, where a volume set
// before play simply did not stick. The power-on watch does not wait like
// this: it writes at once and puts the level back if the speaker overwrites
// it (applyStartVolumeAtPowerOn).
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

// startVolumeLevel is the level a power-on sets, capped at the volume
// ceiling, where it comes from, and whether there is one to set at all: the
// configured start volume, else the level an STR update handed over for the
// next power-on (updatelevel.go). The start volume wins: it is the owner's
// own choice of the level the speaker starts at.
func (s *Server) startVolumeLevel() (vol int, from string, ok bool) {
	if s.boxHost == "" && s.setVolumeFn == nil {
		return 0, "", false
	}
	if v, set := s.startVolume(); set {
		// A start level above the ceiling starts at the ceiling instead.
		return s.capVolume(v), startLevelFromStartVolume, true
	}
	if v, held := s.updateLevelHeld(); held {
		return s.capVolume(v), startLevelFromUpdate, true
	}
	return 0, "", false
}

// powerOnLevelSet reports whether a power-on has a level to set at all: a
// start volume, or a level an update handed over.
func (s *Server) powerOnLevelSet() bool {
	if _, ok := s.startVolume(); ok {
		return true
	}
	_, held := s.updateLevelHeld()
	return held
}

// claimStartVolume takes this power-on's one start level; false when it was
// set moments ago. STR's resume and the power-on watch below can both notice
// the same start.
func (s *Server) claimStartVolume(reason string) bool {
	s.startVolumeMu.Lock()
	if !s.startVolumeAt.IsZero() && time.Since(s.startVolumeAt) < startVolumeOnce {
		since := time.Since(s.startVolumeAt)
		s.startVolumeMu.Unlock()
		// Logged: a skipped start level used to leave no trace, and a speaker
		// that came back loud read as a bug with no cause in the bundle.
		s.logger.Info("start volume: set moments ago for this power-on, not setting it again",
			"sinceMs", since.Milliseconds(), "reason", reason)
		return false
	}
	s.startVolumeAt = time.Now()
	s.startVolumeMu.Unlock()
	return true
}

// writeStartVolume writes the start level into the speaker.
func (s *Server) writeStartVolume(ctx context.Context, vol int) error {
	set := s.setVolumeFn
	if set == nil {
		set = func(ctx context.Context, v int) error { return levelsClient(s.boxHost).SetVolume(ctx, v) }
	}
	s.noteOwnVolumeWrite(vol)
	if err := set(ctx, vol); err != nil {
		return err
	}
	// The start level is the listener's own: no station has a share in it
	// (stationvolume.go).
	s.stationVolumeListenerLevelSet("the start volume set the level")
	return nil
}

// applyStartVolume sets the configured level shortly after an automatic resume
// has started playing. A no-op when the feature is off, which is the default.
//
// Called only from the wake/resume paths. It must never run on a play the user
// started, because then it would fight their own volume knob.
func (s *Server) applyStartVolume(reason string) {
	vol, from, ok := s.startVolumeLevel()
	if !ok || !s.claimStartVolume(reason) {
		return
	}
	go func() {
		time.Sleep(startVolumeApplyDelay)
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		if err := s.writeStartVolume(ctx, vol); err != nil {
			s.logger.Warn("start volume: could not set the level", "err", err, "vol", vol, "from", from, "reason", reason)
			return
		}
		s.dropUpdateLevel("set at this power-on")
		s.logger.Info("start volume: set the speaker to its start level", "vol", vol, "from", from, "reason", reason)
	}()
}

// applyStartVolumeAtPowerOn sets the start level the moment the speaker is
// known to play after a power-on, without the settle delay of
// applyStartVolume. trigger names what noticed it: the box ws edge
// (startVolumeOnWakeEdge) or the power-on watch.
//
// That delay cost every power-on seconds at the old level: a Portable switched
// on with a preset key played its station at its own 30 for about three
// seconds before the start volume 5 came (live 2026-12-10: 0.9 s, 1.9 s and
// 3.0 s at 30, 4.0 s at 5). Written at once instead, the firmware still sets
// levels of its own while the source comes up: the level it woke at, and on a
// preset key the level stored with that preset (live 2026-12-10, start volume
// 3 written 188 ms after the edge, then 30 from about two seconds after the
// key until the speaker was switched off). So the write opens a settle window
// (settleStartVolume) in which any level that is not STR's own and not a
// change a person was seen making gets the start level again, at most three
// times. A person's change STR can see (its volume API, a volume key the key
// trace names) ends it at once; after the window, any change is a person's.
func (s *Server) applyStartVolumeAtPowerOn(wokeAt time.Time, trigger string) {
	vol, from, ok := s.startVolumeLevel()
	if !ok || !s.claimStartVolume("power-on") {
		return
	}
	s.writeStartVolumeAtPowerOn(vol, from, wokeAt, trigger)
}

// writeStartVolumeAtPowerOn is the write of applyStartVolumeAtPowerOn, for a
// caller that has claimed this power-on's start level already.
func (s *Server) writeStartVolumeAtPowerOn(vol int, from string, wokeAt time.Time, trigger string) {
	firmware := s.levelBeforeStartVolume()
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	if err := s.writeStartVolume(ctx, vol); err != nil {
		s.logger.Warn("start volume: could not set the level", "err", err, "vol", vol, "from", from, "reason", "power-on",
			"trigger", trigger)
		return
	}
	s.dropUpdateLevel("set at this power-on")
	times := s.startVolumeTimes()
	window := max(s.newPlayRestoreTimes().echo, times.settleMax)
	gen := s.newPlayLevel.armEcho(vol, firmware, window, times.settleMax)
	s.logger.Info("start volume: set the speaker to its start level at the power-on", "vol", vol, "from", from,
		"speakerLevel", firmware, "sinceWakeMs", time.Since(wokeAt).Milliseconds(), "reason", "power-on",
		"trigger", trigger)
	go s.settleStartVolume(gen, vol)
}

// levelBeforeStartVolume is the level the speaker woke at: the one its own
// restore would put back over the start level. The newest level a volume frame
// reported comes first, because it costs nothing, while a speaker still coming
// up can take a while to answer a read. A read is the fallback when no frame
// has said.
func (s *Server) levelBeforeStartVolume() int {
	s.boxMute.mu.Lock()
	known, level := s.boxMute.levelKnown, s.boxMute.level
	s.boxMute.mu.Unlock()
	if known && level > 0 {
		return level
	}
	if s.ownVolumeFn == nil && s.boxHost == "" {
		return 0
	}
	ctx, cancel := quietWakeStepCtx()
	defer cancel()
	if v, err := s.ownVolume(ctx); err == nil {
		return v.Actual
	}
	return 0
}

// startVolumeClaimed reports whether this power-on's start level was taken
// already (claimStartVolume).
func (s *Server) startVolumeClaimed() bool {
	at := s.startVolumeSetAt()
	return !at.IsZero() && time.Since(at) < startVolumeOnce
}

// startVolumeOnWakeEdge is the box ws edge out of standby
// (NoteBoxSourceChanged), the first sign of a power-on. On the Portable it
// came 1.3 s before the firmware's own power event in the syslog, with the
// preset key's station already playing, and the power-on watch that only the
// later report started wrote the start level 2.1 s after this edge (live
// retest 2026-12-10: edge 26.565, standby exit 27.004, syslog wake 27.839,
// write 28.657). For a source the firmware brings back playing by itself, the
// start level is written right here, and the later power-on report finds this
// power-on's start level taken (applyStartVolumeAfterPowerOn).
//
// Any other source is left to the power-on watch, which asks the speaker
// first: STR's own UPNP, which a sleeping speaker can report while answering
// STR's transport commands (phantomwake.go), and Bluetooth or AUX, which may
// stay silent. The edge then only makes a running watch look at once.
//
// Called on the gabbo read loop: the write runs in its own goroutine.
func (s *Server) startVolumeOnWakeEdge(to string) {
	now := time.Now()
	s.startVolumeMu.Lock()
	s.startVolumeEdgeAt = now
	s.startVolumeEdgeTo = to
	s.startVolumeMu.Unlock()
	if !s.powerOnLevelSet() {
		return
	}
	if isConsoleInputSource(to) {
		s.logger.Info("start volume: the television switched the speaker on, the level set with the TV or its remote stays",
			"source", to)
		return
	}
	if !startVolumeEdgePlays(to) {
		return
	}
	// STR's own preset write is answered by the firmware with a source frame,
	// also by a speaker in standby: a CineMate 120 asleep reported STANDBY ->
	// LOCAL_INTERNET_RADIO while STR wrote its presets back, the start level
	// went into the sleeping console, and the phantom-wake check then found
	// the speaker had never left standby. The next TV power-on came up at the
	// start level instead of the level set with the TV (#2591, 2026-12-19).
	// The power-on watch, which asks the speaker first, still covers a real
	// power-on in that moment.
	if s.ownPresetWriteRecent() {
		s.logger.Info("start volume: the source frame answers STR's own preset write, not a power-on; left to the power-on watch",
			"source", to)
		return
	}
	if why := s.ownWakeForPlay(); why != "" {
		s.logger.Info("start volume: STR woke the speaker for a play, the wake sets the level itself", "wake", why)
		s.dropUpdateLevel("STR woke the speaker for a play, that wake sets the level")
		return
	}
	vol, from, ok := s.startVolumeLevel()
	if !ok || !s.claimStartVolume("power-on") {
		return
	}
	go s.writeStartVolumeAtPowerOn(vol, from, now, "box ws edge")
}

// startVolumeOwnWriteWindow is how long after one of STR's own preset writes a
// wake edge is taken for the firmware's answer to it: the window the native
// drop watchdog and the track screen use for the same frames.
const startVolumeOwnWriteWindow = 15 * time.Second

// ownPresetWriteRecent reports whether STR wrote a preset key on the speaker
// within startVolumeOwnWriteWindow.
func (s *Server) ownPresetWriteRecent() bool {
	if s.ownPresetWriteFn != nil {
		return s.ownPresetWriteFn()
	}
	return boxwrites.PresetWrittenWithin(startVolumeOwnWriteWindow)
}

// startVolumeEdgePlays reports whether a speaker that left standby for source
// plays by itself: the firmware's own resume, a preset key's station.
func startVolumeEdgePlays(source string) bool {
	switch source {
	case "", "STANDBY", "INVALID_SOURCE", "UPNP", "BLUETOOTH", "AUX", "PRODUCT", "NOTIFICATION":
		return false
	}
	return true
}

// startVolumeWokeAt is when the speaker left standby for a power-on whose
// watch starts now: the box ws edge when it came moments before, else now.
func (s *Server) startVolumeWokeAt(now time.Time, within time.Duration) time.Time {
	s.startVolumeMu.Lock()
	edge := s.startVolumeEdgeAt
	s.startVolumeMu.Unlock()
	if !edge.IsZero() && !edge.After(now) && now.Sub(edge) < within {
		return edge
	}
	return now
}

// startVolumeWatchPlayState is boxPlayState for the power-on watch: one read
// and no retry wait, because the watch looks again anyway and every wait is
// time at the old level. An unreadable speaker counts as not playing yet.
func (s *Server) startVolumeWatchPlayState() (standby, busy bool) {
	if s.playStateDetailFn != nil || s.playStateFn != nil || s.boxHost == "" {
		return s.boxPlayState()
	}
	np, err := s.readBoxNowWithin(2 * time.Second)
	if err != nil {
		return true, false
	}
	return np.IsStandby(), np.IsBusy()
}

// settleStartVolume ends the settle window of the power-on write of vol (watch
// generation gen) once the speaker has settled: settleMin after the write and
// the speaker in PLAY_STATE for settlePlaying, at the latest settleMax after
// the write. Until then the volume frames decide (NoteBoxVolumeLevel, echoOf).
// At the end the level is read once and set again when the speaker moved it
// without a frame saying so; then the window closes.
func (s *Server) settleStartVolume(gen uint64, vol int) {
	t := s.startVolumeTimes()
	start := time.Now()
	var playingSince time.Time
	for {
		if !s.newPlayLevel.echoActive(gen) {
			return // a person's change, a standby or a newer restore ended it
		}
		now := time.Now()
		if s.startVolumePlaying() {
			if playingSince.IsZero() {
				playingSince = now
			}
		} else {
			playingSince = time.Time{}
		}
		el := now.Sub(start)
		if el >= t.settleMax || (el >= t.settleMin && !playingSince.IsZero() && now.Sub(playingSince) >= t.settlePlaying) {
			break
		}
		time.Sleep(t.settlePoll)
	}
	if s.ownVolumeFn != nil || s.boxHost != "" {
		ctx, cancel := quietWakeStepCtx()
		v, err := s.ownVolume(ctx)
		cancel()
		if err == nil {
			if again, to := s.newPlayLevel.echoOf(v.Actual, s.ownVolumeWritePending(v.Actual)); again {
				s.restoreOverEcho(v.Actual, to)
			}
		}
	}
	s.newPlayLevel.endEchoSettle(gen)
	s.logger.Info("start volume: the speaker settled after the power-on, a level change is a person's from here",
		"vol", vol, "afterMs", time.Since(start).Milliseconds())
}

// startVolumePlaying reports whether the speaker plays (PLAY_STATE, not
// buffering), for the settle window. An unreadable speaker does not.
func (s *Server) startVolumePlaying() bool {
	if s.playStateDetailFn != nil {
		standby, busy, buffering := s.playStateDetailFn()
		return !standby && busy && !buffering
	}
	if s.playStateFn != nil {
		standby, busy := s.playStateFn()
		return !standby && busy
	}
	if s.boxHost == "" {
		return false
	}
	np, err := s.readBoxNowWithin(2 * time.Second)
	if err != nil {
		return false
	}
	return !np.IsStandby() && np.PlayStatus == "PLAY_STATE"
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
// play, how often it looks, and the settle window after its write
// (settleStartVolume). The tests install a faster copy on the Server instead
// of mutating package state, so they can run in parallel.
type startVolumeTiming struct {
	watchFor  time.Duration
	watchPoll time.Duration
	// The settle window: at least settleMin, until the speaker has played
	// for settlePlaying, at most settleMax; looked at every settlePoll.
	settleMin     time.Duration
	settlePlaying time.Duration
	settleMax     time.Duration
	settlePoll    time.Duration
}

// productionStartVolumeTiming holds the real values; the tests shrink copies.
// The poll is short because every look it saves is time at the old level; a
// gabbo source edge makes the watch look at once anyway (kickStartVolumeWatch).
// The preset key's own level came about two seconds after the key.
var productionStartVolumeTiming = startVolumeTiming{
	watchFor:      15 * time.Second,
	watchPoll:     300 * time.Millisecond,
	settleMin:     4 * time.Second,
	settlePlaying: 1500 * time.Millisecond,
	settleMax:     15 * time.Second,
	settlePoll:    300 * time.Millisecond,
}

// startVolumeTimes is the power-on watch clock: the production values unless a
// test installed a faster one.
func (s *Server) startVolumeTimes() *startVolumeTiming {
	if s.startVolumeTiming != nil {
		return s.startVolumeTiming
	}
	return &productionStartVolumeTiming
}

// beginStartVolumeWatch registers a power-on watch and returns the channel the
// source edges nudge it on; false when one already runs, which then covers
// this power-on too.
func (s *Server) beginStartVolumeWatch() (<-chan struct{}, bool) {
	s.startVolumeMu.Lock()
	defer s.startVolumeMu.Unlock()
	if s.startVolumeWatching {
		return nil, false
	}
	s.startVolumeWatching = true
	s.startVolumeKick = make(chan struct{}, 1)
	return s.startVolumeKick, true
}

func (s *Server) endStartVolumeWatch() {
	s.startVolumeMu.Lock()
	s.startVolumeWatching = false
	s.startVolumeKick = nil
	s.startVolumeMu.Unlock()
}

// kickStartVolumeWatch makes a running power-on watch look at the speaker now
// instead of at its next poll. Called on the gabbo read loop: it never blocks.
func (s *Server) kickStartVolumeWatch() {
	s.startVolumeMu.Lock()
	defer s.startVolumeMu.Unlock()
	if s.startVolumeKick == nil {
		return
	}
	select {
	case s.startVolumeKick <- struct{}{}:
	default:
	}
}

// applyStartVolumeAfterPowerOn watches the first seconds after the speaker
// was switched on and sets the start level once it plays. A speaker that
// stays silent gets nothing. It looks the moment the power-on is reported,
// again on every gabbo source edge and otherwise every watchPoll, and writes
// at once (applyStartVolumeAtPowerOn).
//
// "Switched on" here means by the user: the power key, the remote, a preset
// key, the app's power button. A standby exit that is STR's own wake for a
// play the user just started (a preset, a station, a Spotify hand-over, a
// group join) is left to that wake, which sets the level itself once: the
// start volume for a play (wakeRestoreTarget, #2181), the level from before
// standby for a group join. Writing the start level on top of the wake's own
// restore made the level jump a second later: an ST10 woken for a preset
// picked in the app came back at 12 and then jumped to 71 (#1774). An alarm
// that woke the speaker keeps the alarm's own level.
func (s *Server) applyStartVolumeAfterPowerOn() {
	if !s.powerOnLevelSet() {
		return
	}
	if s.startVolumeClaimed() {
		// The box ws edge of this power-on set it already.
		s.logger.Info("start volume: already set for this power-on, the power-on report leaves it")
		return
	}
	if why := s.ownWakeForPlay(); why != "" {
		s.logger.Info("start volume: STR woke the speaker for a play, the wake sets the level itself", "wake", why)
		s.dropUpdateLevel("STR woke the speaker for a play, that wake sets the level")
		return
	}
	if s.startVolumeConsoleWake(time.Now(), false) {
		return
	}
	kick, ok := s.beginStartVolumeWatch()
	if !ok {
		s.logger.Debug("start volume: a power-on watch already runs")
		return
	}
	times := s.startVolumeTimes()
	wokeAt := s.startVolumeWokeAt(time.Now(), times.watchFor)
	go func() {
		defer s.endStartVolumeWatch()
		deadline := time.Now().Add(times.watchFor)
		for {
			if s.startVolumeClaimed() {
				return // the box ws edge or STR's resume took it meanwhile
			}
			standby, busy := s.startVolumeWatchPlayState()
			// Looked at after the play state, not before: a play started
			// while the watch runs can still have taken the standby wake (the
			// speaker answered STANDBY to it while already coming up), and
			// such a wake is armed before the speaker plays for it.
			if why := s.ownWakeForPlay(); why != "" {
				s.logger.Info("start volume: STR woke the speaker for a play, the wake sets the level itself", "wake", why)
				s.dropUpdateLevel("STR woke the speaker for a play, that wake sets the level")
				return
			}
			if busy && !standby {
				if s.startVolumeConsoleWake(time.Now(), true) {
					return
				}
				s.applyStartVolumeAtPowerOn(wokeAt, "power-on watch")
				return
			}
			if !time.Now().Before(deadline) {
				break
			}
			select {
			case <-kick:
			case <-time.After(times.watchPoll):
			}
		}
		s.logger.Info("start volume: the speaker did not start playing after the power-on, nothing to set")
	}()
}

// startVolumeConsoleWake reports whether this power-on is a home theater
// console woken into its own input (LOCAL, PRODUCT): the television switched it
// on. Such a power-on gets no start level, and so no settle window that puts
// the level back either. On a CineMate every TV power-on was set to the start
// volume (32 to 16, 25 to 16, ...), and for about ten seconds after it a level
// set with the TV or the Bose remote, which STR cannot see on that chassis, was
// put back three times (#2591, 2026-12-16 19:41 and 19:42). The level of the
// TV belongs to the TV; STR's own sources keep their start level.
//
// The box ws edge out of standby says it at no cost. Without one (the socket
// between its recycles) and only when read is set, the speaker is asked once,
// right before the level would be written.
func (s *Server) startVolumeConsoleWake(now time.Time, read bool) bool {
	within := s.startVolumeTimes().watchFor
	s.startVolumeMu.Lock()
	edgeAt, edgeTo := s.startVolumeEdgeAt, s.startVolumeEdgeTo
	s.startVolumeMu.Unlock()
	if !edgeAt.IsZero() && !edgeAt.After(now) && now.Sub(edgeAt) < within {
		// The edge logged it already (startVolumeOnWakeEdge).
		return isConsoleInputSource(edgeTo)
	}
	if !read || (s.boxNowReadFn == nil && s.boxHost == "") {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	np, err := s.readBoxNowCached(ctx)
	cancel()
	if err != nil || np == nil || !isConsoleInputSource(np.Source) {
		return false
	}
	s.logger.Info("start volume: the television switched the speaker on, the level set with the TV or its remote stays",
		"source", np.Source)
	return true
}

// alarmLeavesLevel reports whether why (ownWakeForPlay) is an alarm that has no
// level of its own.
func (s *Server) alarmLeavesLevel(why string) bool {
	s.ring.mu.Lock()
	defer s.ring.mu.Unlock()
	return why == wakeByAlarm && s.ring.alarm.Volume <= 0
}

// wakeByAlarm is ownWakeForPlay's answer for an alarm.
const wakeByAlarm = "alarm"

// ownWakeForPlay names the wake when the speaker is coming out of standby
// because STR woke it for something the user started, "" when it is not:
//
//   - a muted wake for a new play (newplaywake.go) whose level restore has not
//     finished: a preset, a station, a library item picked in the app;
//   - the settling window of a quiet wake for a group join or a silent wake
//     for a play (a Spotify hand-over), which both stamp groupWake's episode,
//     unless the speaker was switched off during that wake's mute: the next
//     power-on is a person's then, or an announcement's;
//   - an alarm that started moments ago: it wakes the speaker at its own
//     level (wakeForAlarm), and the start level must not land on top of it.
func (s *Server) ownWakeForPlay() string {
	if s.newPlayLevel.inEpisode() {
		return "new play"
	}
	if s.groupWake.episodeActive() && (!s.groupWake.switchedOffInEpisode() || s.wokenForClip()) {
		return "group or silent wake"
	}
	s.ring.mu.Lock()
	alarm := s.ring.active && time.Since(s.ring.since) < stationVolumeAlarmStart
	s.ring.mu.Unlock()
	if alarm {
		return wakeByAlarm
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
