package webui

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
	"github.com/JRpersonal/streborn/internal/boxcli"
	"github.com/JRpersonal/streborn/internal/streamproxy"
)

// ensureBoxReadyForNewPlay is ensureBoxReady for a play that starts something
// NEW on the speaker: a station, a preset key, a library file or folder.
//
// The firmware's power-on resumes the speaker's own last station at its own
// level, and the play STR is about to send only takes over a second or two
// later. With the plain wake that second was audible: a SoundTouch 10 woken
// for a station picked under Recently played played its previous station
// first (#1557, 13:53:12.3 power toggle, the old station back on the held
// stream connection at 12.7, the new one only at 14.4).
//
// Two layers, because the first live test of a mute alone lost the race (ST10
// 2026-10-27: source left STANDBY at 10.08, the firmware's own level 10 held
// until about 10.8, audio from 10.92):
//
//  1. The stream proxy gate (streamproxy/newplaygate.go). The station the
//     speaker resumes is fetched from STR's own proxy, so while the new play
//     is being started every fetch that is not the new play's target gets
//     silence, and the connection held from before standby is closed at once.
//     This is what keeps the old station inaudible; it does not depend on any
//     timing.
//  2. The level. It goes to 0 on the first gabbo frame that shows the speaker
//     left standby (NoteBoxSourceChanged), with the polling watcher as the
//     backstop, and a level the firmware sets on top of that while the play
//     is still being started is muted again (NoteBoxVolumeLevel). It comes
//     back, to the level the speaker had before standby, once the speaker has
//     moved on from what it resumed. This covers a resumed source the proxy
//     does not serve.
//
// before is the speaker's state read just before the wake. Only a speaker that
// SAYS it is in standby gets any of this; an unreadable state takes the plain
// wake it always took, and an awake speaker is not touched at all, not even
// read again (the plain wake's first read would have returned at once anyway),
// so an ordinary play on a playing speaker costs exactly what it did before.
//
// target is what the new play makes the speaker fetch from the proxy; empty
// when the play does not go through the proxy (a library file the speaker
// fetches from the media server itself).
//
// playSent must be called exactly once, after the play was handed to the
// speaker, with whether it was delivered. It never blocks.
func (s *Server) ensureBoxReadyForNewPlay(ctx context.Context, before nowPlayingSnapshot, target streamproxy.NewPlayTarget) (playSent func(delivered bool)) {
	noop := func(bool) {}
	if s.boxHost == "" || before.Source == "" {
		s.ensureBoxReady(ctx)
		return noop
	}
	if before.Source != "STANDBY" {
		// The speaker's own Bose Spotify is paused before STR takes the
		// speaker from it, or its app grabs the speaker straight back
		// (nativespotifyguard.go).
		s.pauseNativeSpotifyFirst(ctx, before)
		// A gate an earlier play left waiting for its fetch must not silence
		// this one; one whose play is still being started (a recall going on
		// into a folder) stays (ReleaseSentNewPlayGate).
		if g := s.newPlayGate(); g != nil {
			g.ReleaseSentNewPlayGate("another play on the awake speaker")
		}
		s.refreshPairingInBackground()
		return noop
	}
	ctx = context.WithoutCancel(ctx)
	var gen uint64
	gate := s.newPlayGate()
	if gate != nil {
		gen = gate.ArmNewPlayGate(target, newPlayGateMaxHold)
	}
	in := s.wakeLevelInputsNow(ctx)
	in.forPlay = true
	s.newPlayLevel.arm()
	// Same budget as ensureBoxReady, so a play out of standby takes no longer
	// than it did. The polling watcher is the backstop for a gabbo frame that
	// does not come; it shares the wake's deadline and stops with it.
	wakeCtx, wakeCancel := context.WithTimeout(ctx, 8*time.Second)
	muteDone := s.setVolumeOnFirstLife(wakeCtx, 0)
	err := s.wakeForNewPlay(wakeCtx)
	wakeCancel()
	<-muteDone
	if err != nil {
		s.logger.Warn("Box could not be woken from STANDBY", "err", err)
	} else {
		// The watcher may have raced the firmware's own level restore.
		stepCtx, stepCancel := quietWakeStepCtx()
		_ = s.setOwnLevel(stepCtx, 0)
		stepCancel()
	}
	s.refreshPairingInBackground()
	readCtx, readCancel := quietWakeStepCtx()
	resumed := s.quietWakeNowPlaying(readCtx, s.boxHost)
	readCancel()
	restoreTo, restoreFrom := s.wakeRestoreTarget(in, s.newPlayLevel.powerOnLevel())
	s.logger.Info("wake: muted the speaker's own resume for a new play", "restoreTo", restoreTo,
		"from", restoreFrom, "resumedSource", resumed.Source, "resumedItem", resumed.ItemName)
	var once sync.Once
	return func(delivered bool) {
		once.Do(func() {
			s.newPlayLevel.stopMuting()
			if !delivered {
				// The level still comes back below: a failed play never
				// leaves the speaker muted.
				s.logger.Warn("wake: the play after a muted wake was not delivered, putting the level back",
					"restoreTo", restoreTo, "from", restoreFrom)
			}
			if gate != nil {
				switch {
				case !delivered:
					// A failed play falls back to what the speaker did before:
					// nothing is left silent behind it.
					gate.ReleaseNewPlayGate(gen, "the new play failed")
				case target.Empty():
					gate.ReleaseNewPlayGate(gen, "the new play does not go through the proxy")
				default:
					gate.NewPlaySent(gen, newPlayGateFetchGrace)
				}
			}
			go s.restoreAfterNewPlay(in, resumed)
		})
	}
}

// ensureBoxReadyForNewPlayRead is ensureBoxReadyForNewPlay for a caller that
// has not read the speaker's state yet.
func (s *Server) ensureBoxReadyForNewPlayRead(ctx context.Context, target streamproxy.NewPlayTarget) (playSent func(delivered bool)) {
	if s.boxHost == "" {
		s.ensureBoxReady(ctx)
		return func(bool) {}
	}
	var before nowPlayingSnapshot
	if np, err := s.readBoxNowWithin(quietWakeStepBudget); err == nil {
		before = snapshotOf(np)
	}
	return s.ensureBoxReadyForNewPlay(ctx, before, target)
}

const (
	// newPlayGateMaxHold bounds how long the proxy gate stays closed when
	// nothing opens it: the wake (up to about 8.5 s) plus the push.
	newPlayGateMaxHold = 15 * time.Second
	// newPlayGateFetchGrace is how long after the play was handed over its
	// own fetch may take to arrive before the gate opens anyway.
	newPlayGateFetchGrace = 5 * time.Second
)

// newPlayGater is the stream proxy's new-play gate; a seam for the tests.
type newPlayGater interface {
	ArmNewPlayGate(target streamproxy.NewPlayTarget, maxHold time.Duration) uint64
	AddNewPlayTarget(url string)
	NewPlaySent(gen uint64, grace time.Duration)
	ReleaseNewPlayGate(gen uint64, why string)
	ReleaseSentNewPlayGate(why string)
}

func (s *Server) newPlayGate() newPlayGater {
	if s.newPlayGateFn != nil {
		return s.newPlayGateFn
	}
	if s.streamProxy == nil {
		return nil
	}
	return s.streamProxy
}

// newPlayLevelState follows the speaker's level around a muted wake for a new
// play, driven by gabbo frames.
type newPlayLevelState struct {
	mu sync.Mutex
	// muting: from the arm until the play was handed over. The first frame
	// that shows the speaker out of standby mutes it, and a level the
	// firmware raises meanwhile is muted again (at most newPlayMaxRemutes).
	muting  bool
	remutes int
	// episodes counts muted wakes whose restore has not finished; while one
	// runs, the frames of STR's own writes are not taken for the user's level.
	episodes int
	// powerOn is the first non-zero level a frame reported while muting: the
	// firmware's own power-on level, which the restore falls back to when the
	// level from before standby is not known (wakelevel.go).
	powerOn int
	// last is the newest non-zero level a frame reported outside such an
	// episode and outside STR's other muted wakes (rememberedAwakeLevel).
	last   int
	lastAt time.Time
	// fading counts sleep timer fade-outs in progress (sleepfade.go). The
	// levels a fade steps through are STR's, not the user's: they must not
	// become the level a later wake puts back, a station's volume offset or
	// a step the members of a permanent group follow.
	fading int
	// The watch after the restore. Some speakers put their own power-on
	// level back once the new station really starts, after STR's restore:
	// a SoundTouch 20 (sm2) woke at 60, STR restored the start volume 30 at
	// 22:53:42.9 while the station still buffered, and the speaker played at
	// 60 again moments later (#2181, bundle of 2026-12-01). For a short while
	// after the restore, a frame that jumps straight from the restored level
	// to that power-on level is the speaker's echo, not a person: a volume
	// key moves in steps and never makes that jump in one frame.
	echoUntil    time.Time
	echoRestored int
	echoFirmware int
	echoPrev     int
	echoFixes    int
	// echoSeen: a frame showed the restored level. Until then a 0 is the
	// frame of a mute from before the restore, still queued behind it.
	echoSeen bool
	// echoSettleUntil is the start of that watch in which ANY level that is
	// not STR's own write counts as the speaker's, unless a person was seen
	// changing the volume (userAt): a speaker switched on with a preset key
	// put that preset's own stored level (30) over the start volume 3 about
	// two seconds after the key, and the watch, which knew only the level it
	// woke at (5), took the 30 for a person's and left it (live on a
	// Portable, 2026-12-10). echoArmedAt and echoGen tell one watch from the
	// next.
	echoSettleUntil time.Time
	echoArmedAt     time.Time
	echoGen         uint64
	// echoOff: the speaker went to standby since that watch began, so nothing
	// is written to it any more.
	echoOff bool
	// restore is the last write of a restore, until its frame came.
	restore restoreWrite
	// userAt is when a person was last seen changing this speaker's volume:
	// a write through STR's volume API (the app's slider, the phone page) or
	// a volume key the key trace named (noteUserVolumeAction).
	userAt time.Time
	// The last level a client wrote through STR's volume API while a muted
	// wake for a new play had not put its level back yet, and who wrote it
	// (noteClientVolumeWrite). The restore names it when it leaves a level
	// it found: a bundle then says whether a client or something STR never
	// sees (a volume key, an app on the speaker's own API) changed it.
	clientLevel int
	clientBy    string
	// The last level a client wrote through STR's volume API, wake or not,
	// and when (clientLevelSince).
	writtenLevel int
	writtenAt    time.Time
	// clientLogAt is when a client volume write was last logged at Info.
	clientLogAt time.Time
}

const newPlayMaxRemutes = 3

// newPlayMaxEchoFixes bounds how often the watch after a restore puts the
// level back (armEcho).
const newPlayMaxEchoFixes = 3

// armEcho starts the watch after a restore to restored and returns its
// generation. firmware is the level the speaker woke at on its own: for
// window, a jump straight back to it is undone. For the first settle of the
// window, any level that is not STR's own is undone, unless a person was seen
// changing the volume (echoOf). Without either there is nothing to watch for.
func (l *newPlayLevelState) armEcho(restored, firmware int, window, settle time.Duration) uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.echoGen++
	l.echoOff = false
	if window <= 0 || (settle <= 0 && (firmware <= 0 || firmware == restored)) {
		l.echoUntil, l.echoSettleUntil = time.Time{}, time.Time{}
		return l.echoGen
	}
	now := time.Now()
	l.echoUntil = now.Add(window)
	l.echoSettleUntil = time.Time{}
	if settle > 0 {
		l.echoSettleUntil = now.Add(settle)
	}
	l.echoArmedAt = now
	l.echoRestored, l.echoFirmware, l.echoPrev, l.echoFixes = restored, firmware, restored, 0
	l.echoSeen = false
	return l.echoGen
}

// echoOf reports whether a volume level is the speaker putting a level of its
// own over the restore, and the level to set again when it is. own says the
// level is one STR itself wrote. In the settle part of the watch that is any
// other level, while no person was seen changing the volume; after it, only a
// jump straight back to the level the speaker woke at, and only one too wide
// for a volume key (keyFrameSteps). Any other change of
// the level ends the watch: from then on it is a person's.
func (l *newPlayLevelState) echoOf(level int, own bool) (bool, int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.echoUntil.IsZero() {
		return false, 0
	}
	now := time.Now()
	if now.After(l.echoUntil) || l.userAt.After(l.echoArmedAt) {
		l.echoUntil, l.echoSettleUntil = time.Time{}, time.Time{}
		return false, 0
	}
	if level == 0 && !l.echoSeen {
		return false, 0
	}
	prev := l.echoPrev
	l.echoPrev = level
	switch {
	case level == l.echoRestored:
		l.echoSeen = true
		return false, 0
	case own || level == 0:
		// STR's own write (a mute, a group's level, a station's offset):
		// the level is STR's business from here, not this watch's.
	case l.echoFixes >= newPlayMaxEchoFixes:
	case now.Before(l.echoSettleUntil),
		level == l.echoFirmware && prev == l.echoRestored && max(level-prev, prev-level) > keyFrameSteps:
		l.echoFixes++
		l.echoPrev = l.echoRestored
		return true, l.echoRestored
	}
	l.echoUntil, l.echoSettleUntil = time.Time{}, time.Time{}
	return false, 0
}

// restoreWrite is a write that put a level back. A person can turn the speaker
// down while it is on its way (a joining SoundTouch 10 takes up to 2 s for it),
// and then it lands on top of the lower level. The frames come in the order the
// speaker changed its level, so a lower level that is reported ahead of the
// write's own frame is one the write replaced. Which frame of vol is the
// write's own is not known: a key on its way down steps through vol as well.
// But only the write brings the level from a lower one back up to it.
type restoreWrite struct {
	at       time.Time // zero: none, or it is settled
	vol      int
	firmware int  // the level the speaker sets of its own, nobody's wish
	settle   bool // the speaker may set any level now: only a seen person counts
	lower    int  // the last level somebody set below vol, 0 when none
}

// noteRestoreWrite is called right before a restore writes vol.
func (l *newPlayLevelState) noteRestoreWrite(vol, firmware int, settle bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.restore = restoreWrite{at: time.Now(), vol: vol, firmware: firmware, settle: settle}
}

// endRestoreWatch: what the frames show from here on is not about that write.
func (l *newPlayLevelState) endRestoreWatch() {
	l.mu.Lock()
	l.restore = restoreWrite{}
	l.mu.Unlock()
}

// noteKeyUp: a volume up key the trace named takes back the lower level from
// before it.
func (l *newPlayLevelState) noteKeyUp() {
	l.mu.Lock()
	l.restore.lower = 0
	l.mu.Unlock()
}

// restoreAt is when the write restoreHit follows was made.
func (l *newPlayLevelState) restoreAt() time.Time {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.restore.at
}

// restoreHit follows the frames for restoreWrite and reports the lower level
// the write replaced, once its own frame is there. A 0 never counts: it is
// STR's own mute. Nor does a late frame of a write from before this one
// (wroteBefore).
func (l *newPlayLevelState) restoreHit(level int, late bool) (lower int, hit bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	r := &l.restore
	// A named key was pressed since, so a level STR wrote before is the key's.
	keyed := l.userAt.After(r.at) && l.userAt.After(l.writtenAt)
	switch {
	case r.at.IsZero():
		return 0, false
	case time.Since(r.at) >= lateFrameWindow:
		*r = restoreWrite{}
		return 0, false
	case level == r.vol:
		if lower = r.lower; lower > 0 {
			*r = restoreWrite{}
		}
		return lower, lower > 0
	case level == 0 || level == r.firmware:
	case late && !keyed:
	case level > r.vol:
		r.lower = 0
	case !r.settle || l.userAt.After(r.at):
		r.lower = level
	}
	return 0, false
}

// echoAge is how long ago the watch after the restore began.
func (l *newPlayLevelState) echoAge() time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	return time.Since(l.echoArmedAt)
}

// watchedFirmware is the level of its own the last watch was armed for.
func (l *newPlayLevelState) watchedFirmware() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.echoFirmware
}

// watching reports whether the watch after a restore runs.
func (l *newPlayLevelState) watching() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return time.Now().Before(l.echoUntil)
}

// echoWatch reports whether a person changed the volume since the watch began,
// whether the speaker was switched off since, and whether its settle part still
// runs.
func (l *newPlayLevelState) echoWatch() (person, off, settling bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.userAt.After(l.echoArmedAt), l.echoOff, time.Now().Before(l.echoSettleUntil)
}

// echoActive reports whether the watch of generation gen still runs.
func (l *newPlayLevelState) echoActive(gen uint64) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.echoGen == gen && !l.echoUntil.IsZero() && time.Now().Before(l.echoUntil) &&
		!l.userAt.After(l.echoArmedAt)
}

// endEchoSettle ends the settle part of the watch of generation gen: from
// now on only a jump back to the level the speaker woke at is undone.
func (l *newPlayLevelState) endEchoSettle(gen uint64) {
	l.mu.Lock()
	if l.echoGen == gen {
		l.echoSettleUntil = time.Time{}
	}
	l.mu.Unlock()
}

// endEcho ends the watch: the speaker went to standby.
func (l *newPlayLevelState) endEcho() {
	l.mu.Lock()
	l.echoOff = true
	l.restore = restoreWrite{} // a write could wake it
	l.echoUntil, l.echoSettleUntil = time.Time{}, time.Time{}
	l.mu.Unlock()
}

// noteUserVolumeAction records a person changing this speaker's volume in a
// way STR can see: through STR's volume API or with a volume key the key
// trace named. A watch after a restore leaves the level alone from then on.
func (l *newPlayLevelState) noteUserVolumeAction() {
	l.mu.Lock()
	l.userAt = time.Now()
	l.mu.Unlock()
}

// userChangedSince reports whether a person was seen changing this speaker's
// volume after t (noteUserVolumeAction, noteClientVolumeWrite). A zero t
// counts every change ever seen, so an unknown start errs on the person's side.
func (l *newPlayLevelState) userChangedSince(t time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return !l.userAt.IsZero() && !l.userAt.Before(t)
}

// noteClientLevel records a level a client writes through STR.
func (l *newPlayLevelState) noteClientLevel(level int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.clientWroteLocked(level, time.Now())
}

// clientWroteLocked records a client's level. It is newer than any level a key
// had set while a restore wrote over it (restoreWrite). Caller holds l.mu.
func (l *newPlayLevelState) clientWroteLocked(level int, now time.Time) {
	// A person's level: a watch after a restore leaves it (echoOf).
	l.userAt, l.writtenLevel, l.writtenAt = now, level, now
	if l.restore.lower = 0; level >= l.restore.vol {
		l.restore = restoreWrite{}
	}
}

// clientLevelSince returns the level a client wrote through STR's volume API
// after t (0 is a level, too), and false when none did or when a volume key
// changed it again afterwards.
func (l *newPlayLevelState) clientLevelSince(t time.Time) (level int, ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.writtenAt.IsZero() || l.writtenAt.Before(t) || l.userAt.After(l.writtenAt) {
		return 0, false
	}
	return l.writtenLevel, true
}

func (l *newPlayLevelState) arm() {
	l.mu.Lock()
	l.muting = true
	l.remutes = 0
	l.powerOn = 0
	l.clientLevel, l.clientBy = 0, ""
	l.episodes++
	l.mu.Unlock()
}

// clientVolumeLogQuiet is how long after one client volume write the next is
// logged at Debug only: a slider drag sends a level every few hundred
// milliseconds, and its first one names the writer well enough. While a
// muted wake holds the level every write is logged.
const clientVolumeLogQuiet = 5 * time.Second

// noteClientVolumeWrite logs a level a client writes through STR's volume API
// (PUT /api/box/volume) with its address and user agent, and records it for
// the restore of a muted wake for a new play that is still ahead. Before this
// line nothing in a bundle named such a write: an ST20 with a start volume of
// 30 was found at 19 before the restore, and only the speaker's own syslog
// (EVT_SYSTEM_BROWSER_SET_VOLUME) showed that something had written it
// (#2181, bundle of 2026-12-09 09:48: the app sending its slider's last level
// again after the play).
func (s *Server) noteClientVolumeWrite(r *http.Request, level int) {
	s.groupWake.forgetMuteLeft()
	by := r.RemoteAddr + " " + r.UserAgent()
	l := &s.newPlayLevel
	now := time.Now()
	l.mu.Lock()
	l.clientWroteLocked(level, now)
	episode := l.episodes > 0
	if episode {
		l.clientLevel, l.clientBy = level, by
	}
	info := episode || now.Sub(l.clientLogAt) >= clientVolumeLogQuiet
	if info {
		l.clientLogAt = now
	}
	l.mu.Unlock()
	log := s.logger.Debug
	if info {
		log = s.logger.Info
	}
	log("volume set by a client", "vol", level, "remote", r.RemoteAddr, "userAgent", r.UserAgent(),
		"duringWake", episode)
}

// clientWriteOf names the client that wrote level during the current muted
// wake, "" when no client wrote that level.
func (l *newPlayLevelState) clientWriteOf(level int) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.clientBy == "" || l.clientLevel != level {
		return ""
	}
	return l.clientBy
}

// powerOnLevel returns the power-on level seen while muting, 0 when none.
func (l *newPlayLevelState) powerOnLevel() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.powerOn
}

func (l *newPlayLevelState) stopMuting() {
	l.mu.Lock()
	l.muting = false
	l.mu.Unlock()
}

// inEpisode reports whether a muted wake for a new play has not finished its
// restore yet: STR itself is bringing the speaker out of standby for a play
// the user started, and the level is STR's to put back.
func (l *newPlayLevelState) inEpisode() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.episodes > 0
}

// held reports whether the level is STR's right now: a muted wake for a new
// play is muting the speaker, or has not put its level back yet.
func (l *newPlayLevelState) held() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.muting || l.episodes > 0 || l.fading > 0
}

func (l *newPlayLevelState) episodeDone() {
	l.mu.Lock()
	if l.episodes > 0 {
		l.episodes--
	}
	l.mu.Unlock()
}

// NoteBoxSourceChanged is the gabbo source edge. During a muted wake for a new
// play, the first frame that shows the speaker out of standby mutes it at
// once, instead of a poll noticing it later. Called on the gabbo read loop:
// the write runs in its own goroutine.
func (s *Server) NoteBoxSourceChanged(from, to string) {
	// The settle window after standby of the group volume keys
	// (groupvolumefollow.go) follows every edge.
	s.noteGroupFollowSource(from, to)
	s.noteStationVolumeSource(from, to)
	s.noteDeferredSource(to)
	if to == "STANDBY" {
		// Switched off: the next power-on is a new one and gets its start
		// level, also when it comes within startVolumeOnce of the last.
		s.forgetStartVolumeOnStandby()
		s.dropDeferredOnKeyOff()
		// A speaker that was on and is switched off had its power-on: a
		// level an update handed over for it is used up or outdated.
		if from != "" && from != "STANDBY" {
			s.dropUpdateLevel("the speaker was switched off")
		}
		// Nothing a restore put back is to be held on a speaker that is off.
		s.newPlayLevel.endEcho()
		if s.groupWake.noteStandby() {
			s.logger.Info("wake: the speaker was switched off, no longer holding its level for a group")
		}
	} else {
		if from == "STANDBY" {
			// Switched on: the start level is written on this edge when
			// the speaker came back playing by itself (startvolume.go).
			s.startVolumeOnWakeEdge(to)
			s.unmuteAfterSwitchOff()
			// The syslog can report the wake long before this edge.
			go s.resumeDeferred(s.wakeNow())
		}
		// A power-on watch looks again at once instead of at its next poll.
		s.kickStartVolumeWatch()
	}
	if slot, grab := s.nativeGuard.nativeRegrabOf(from, to, time.Now()); grab && s.boxHost != "" {
		go s.undoNativeRegrab(slot)
	}
	if from != "STANDBY" || to == "STANDBY" || s.boxHost == "" {
		return
	}
	// A quiet wake for a group in its wake phase: mute on this edge, not on
	// the poll's next look (#2477). -1: the edge carries no level.
	s.muteQuietWakeOnFrame(-1, "the speaker left standby", to)
	s.newPlayLevel.mu.Lock()
	muting := s.newPlayLevel.muting
	s.newPlayLevel.mu.Unlock()
	if !muting {
		return
	}
	go s.muteForNewPlay("the speaker left standby", to)
}

// NoteBoxVolumeLevel is the gabbo volume frame (-1 when it carried no level).
// Outside STR's own muted wakes it records the speaker's level, which is what
// a muted wake later puts back: the level read from a speaker in standby is
// not the one it plays at (live ST10: read 5, resumed at 10). A 0 is never
// recorded (noteAwakeLevel).
//
// While STR holds the level down (a muted wake for a new play until its
// restore finished, a quiet wake for a group from before its mute to its
// release, a silent wake for a play) nothing is recorded: the frames are STR's
// own mute, the firmware's power-on level, or a level set for the operation
// (the group volume of a pair being formed). Recording them is how the 0 of a
// quiet wake's mute and of the restore after it became "the level before
// standby" for the next preset (#1774 follow-up). The first non-zero one is
// kept as the power-on level instead (wakelevel.go). During the mute for a new
// play, a level the firmware raises is muted again. Called on the gabbo read
// loop.
func (s *Server) NoteBoxVolumeLevel(level int) {
	if level < 0 {
		return
	}
	// The phone page's slider follows it (mute.go, levelHeader).
	s.noteBoxLevel(level)
	if level > 0 && !s.wokenForClip() {
		// Not a clip's level: the one from before it, STR's mute, comes back.
		s.groupWake.forgetMuteLeft()
	}
	ownPending := s.ownVolumeWritePending(level)
	// Its own mutex, taken before the new-play state's and never inside it.
	client, clientSet := s.newPlayLevel.clientLevelSince(s.groupWake.heldSince())
	groupHeld := s.groupWake.noteLevel(level, ownPending || (clientSet && client == level))
	// The firmware's power-on level during a quiet wake's wake phase is muted
	// the moment its frame arrives (#2477). Recorded as the power-on level
	// just above all the same, so the restore still knows it.
	muted := false
	if s.boxHost != "" {
		muted = s.muteQuietWakeOnFrame(level, "the firmware set its power-on level", "")
	}
	l := &s.newPlayLevel
	// The speaker putting its power-on level back over a restore is STR's to
	// undo, and nobody's volume change (armEcho). Looked at before the group
	// follow uses up the mark of STR's own write below.
	if groupHeld || l.watching() {
		// The order of these lines and of STR's writes is what tells a level
		// the firmware set late from a frame that came late.
		sinceZone := int64(-1)
		if at := s.groupWake.lastZoneChange(); !at.IsZero() {
			sinceZone = time.Since(at).Milliseconds()
		}
		s.logger.Info("wake: the speaker reported its level", "level", level, "held", groupHeld,
			"sinceZoneFrameMs", sinceZone)
	}
	if lower, hit := l.restoreHit(level, s.wroteBefore(level, l.restoreAt())); hit {
		go s.giveWayToLower(level, lower)
	}
	echo, again := l.echoOf(level, ownPending)
	// The volume ceiling sees every change, whoever made it (maxvolume.go),
	// except a level that is being taken back right here: two writes at once
	// would leave the speaker at whichever landed last.
	if !muted && !echo {
		s.enforceMaxVolume(level)
	}
	// In a permanent group the main speaker's volume keys move the members
	// (groupvolumefollow.go). It sees every frame, and is told when the level
	// is STR's to hold, so a muted wake never reaches a member.
	held := groupHeld || l.held() || echo
	own := s.noteGroupFollowLevel(level, held)
	// A person's correction right after a station started is that station's
	// volume offset (stationvolume.go). Own writes and held levels are not.
	s.noteStationVolumeFrame(level, own, held)
	if echo {
		go s.restoreOverEcho(level, again)
		return
	}
	l.mu.Lock()
	switch {
	case l.muting:
		if level > 0 && l.powerOn == 0 {
			l.powerOn = level
		}
		if level == 0 || l.remutes >= newPlayMaxRemutes || s.boxHost == "" {
			l.mu.Unlock()
			return
		}
		l.remutes++
		l.mu.Unlock()
		go s.muteForNewPlay("the firmware raised the level during the wake", "")
		return
	case l.episodes == 0 && l.fading == 0 && !groupHeld && level > 0:
		l.last = level
		l.lastAt = time.Now()
	}
	l.mu.Unlock()
}

// muteQuietWakeOnFrame mutes the speaker from a gabbo frame while a quiet wake
// for a group is in its wake phase (quietWakeState.takeFrameMute): level is
// the frame's level, -1 for a frame without one. The poll of
// setVolumeOnFirstLife stays as the backstop for a bus that stays quiet; it
// alone left the firmware's power-on level standing for 0.1 to 0.7 s on every
// wake of the 2026-12-12 field tests (#2477). Called on the gabbo read loop:
// the write runs in its own goroutine. It reports whether it muted.
func (s *Server) muteQuietWakeOnFrame(level int, why, source string) bool {
	mute, since := s.groupWake.takeFrameMute(level)
	if !mute {
		return false
	}
	afterMs := time.Since(since).Milliseconds()
	go func() {
		ctx, cancel := quietWakeStepCtx()
		defer cancel()
		if err := s.setOwnLevel(ctx, 0); err != nil {
			s.logger.Warn("wake: could not mute the quiet wake on the speaker's frame", "why", why, "err", err)
			return
		}
		s.logger.Info("wake: muted the quiet wake on the speaker's frame", "why", why,
			"level", level, "source", source, "wakePhaseMs", afterMs)
	}()
	return true
}

func (s *Server) muteForNewPlay(why, source string) {
	ctx, cancel := quietWakeStepCtx()
	defer cancel()
	if err := s.setOwnLevel(ctx, 0); err != nil {
		s.logger.Warn("wake: could not mute the speaker's own resume", "why", why, "err", err)
		return
	}
	s.logger.Info("wake: muted the speaker's own resume", "why", why, "source", source)
}

// newPlayRestoreTiming bounds the wait for the speaker to leave what it
// resumed before the level comes back. A play of the very station the speaker
// resumed never "leaves" it, and then the wait is all the silence there is,
// so it is kept about as short as a station takes to start anyway.
type newPlayRestoreTiming struct {
	wait, poll time.Duration
	// echo is how long after the restore the speaker's own power-on level
	// coming back is undone (armEcho).
	echo time.Duration
	// settle is how long after a restore to the start volume any level that
	// is not STR's own and not a person's seen change is undone (armEcho).
	settle time.Duration
}

var productionNewPlayRestoreTiming = newPlayRestoreTiming{
	wait:   2 * time.Second,
	poll:   200 * time.Millisecond,
	echo:   10 * time.Second,
	settle: 4 * time.Second,
}

func (s *Server) newPlayRestoreTimes() newPlayRestoreTiming {
	if s.newPlayRestoreT != nil {
		return *s.newPlayRestoreT
	}
	return productionNewPlayRestoreTiming
}

// restoreAfterNewPlay puts the level back after a muted wake for a new play.
// It first waits (bounded) for the speaker to report something other than what
// the firmware resumed, so the level does not come back over the tail of the
// old station. A level that is no longer 0 was set by someone else meanwhile
// (the user's volume key) and is left as it is. The start volume is not one of
// them: its power-on watch stands down for a wake like this one
// (startvolume.go, #1774), and a configured start volume is instead the level
// this restore puts back, in its one write (wakeRestoreTarget, #2181).
//
// The level put back is never 0 (wakeRestoreTarget): when the level from
// before standby is unknown it is the speaker's own power-on level, and a
// speaker STR muted is never left at 0 because nothing was known. It used to
// be: an unknown level returned without a write and left the speaker muted,
// and a known 0 (STR's own earlier mute, recorded as the user's level) was
// written back.
func (s *Server) restoreAfterNewPlay(in wakeLevelInputs, resumed nowPlayingSnapshot) {
	defer s.newPlayLevel.episodeDone()
	t := s.newPlayRestoreTimes()
	deadline := time.Now().Add(t.wait)
	for {
		ctx, cancel := quietWakeStepCtx()
		np := s.quietWakeNowPlaying(ctx, s.boxHost)
		cancel()
		if np.Source != "" && np.Source != "STANDBY" && movedOnFrom(np, resumed) {
			break
		}
		if !time.Now().Before(deadline) {
			break
		}
		time.Sleep(t.poll)
	}
	// Ahead of the read, so that it sees what was set during the wait, and until
	// the watch is armed, so that giveWayToLower comes after it.
	s.wokenLevelTurn.lock()
	defer s.wokenLevelTurn.unlock()
	powerOn := s.newPlayLevel.powerOnLevel()
	vol, from := s.wakeRestoreTarget(in, powerOn)
	ctx, cancel := quietWakeStepCtx()
	defer cancel()
	firmware := powerOn
	if firmware == 0 {
		firmware = in.remembered
	}
	if v, err := s.ownVolume(ctx); err == nil && v.Actual != 0 {
		if !s.speakerPutOwnLevelBack(in, powerOn, v.Actual, vol) {
			s.noteAwakeLevel(v.Actual)
			changedBy := "not through STR's volume API (the speaker itself, a volume key, the remote, or an app on the speaker's own API)"
			if c := s.newPlayLevel.clientWriteOf(v.Actual); c != "" {
				changedBy = "a client through STR's volume API: " + c
			}
			s.logger.Info("wake: the level was changed during the new play, leaving it", "vol", v.Actual, "restoreTo", vol,
				"changedBy", changedBy)
			return
		}
		s.logger.Info("wake: the speaker put its own level back before the restore, setting the start volume",
			"speakerLevel", v.Actual, "vol", vol)
		firmware = v.Actual
	}
	// The station's learned offset rides on this one write, when the level
	// put back is the one from before standby (stationvolume.go).
	vol, from, stationLevelSet := s.stationVolumeWakeTarget(in, vol, from)
	// Put back to the start volume, a level the speaker sets of its own in
	// the first seconds (a preset key's stored level among them) is undone
	// too; the level from before standby keeps the narrow watch.
	settle := time.Duration(0)
	if _, startSet := s.startVolume(); startSet && in.forPlay {
		settle = t.settle
	}
	writeCtx, writeCancel := quietWakeStepCtx() // not what the read left of its own
	defer writeCancel()
	if err := s.writeRestoredLevel(writeCtx, vol, firmware, settle > 0); err != nil {
		s.logger.Warn("wake: could not restore the level after the new play", "vol", vol, "from", from, "err", err)
		return
	}
	stationLevelSet()
	s.noteAwakeLevel(vol)
	s.newPlayLevel.armEcho(vol, firmware, t.echo, settle)
	s.logger.Info("wake: level restored after the new play", "vol", vol, "from", from)
}

// speakerPutOwnLevelBack reports whether level, found on the speaker before
// the restore, is the speaker's own level coming back rather than a person's
// change, for a play whose restore puts back the start volume. Some speakers
// bring their own level back once the station starts, and with a station that
// takes long enough that happens BEFORE the restore, not after it (armEcho
// covers after): a SoundTouch 20 (sm2) muted at 42.3 jumped from 0 to 50 at
// 45.5, its level from before standby, and the restore at 46.9 took that for
// the user's and left it, so the start volume 25 never came (#2181, bundle of
// 2026-12-05 10:53). A volume key moves from 0 in steps and never lands on
// one of these levels in one go.
//
// Only for the start volume: without one the restore puts back the level from
// before standby, and a level the speaker shows instead (one the user set in
// the app while it slept, say) stays as it always did.
func (s *Server) speakerPutOwnLevelBack(in wakeLevelInputs, powerOn, level, vol int) bool {
	if !in.forPlay || level == vol {
		return false
	}
	if _, set := s.startVolume(); !set {
		return false
	}
	return level == powerOn || level == in.remembered || level == in.standby
}

// echoWriteTries is how often restoreOverEcho writes before it gives up: a
// SoundTouch 10 busy joining its group let one write run into its deadline.
const echoWriteTries = 2

// restoreOverEcho sets the restored level again after the speaker put its
// power-on level back over it (armEcho). The frame that says so can be older
// than the restore, so the level is read first, and again before a retry:
// nothing is written to a speaker that already has the level, or whose level a
// person changed meanwhile.
func (s *Server) restoreOverEcho(echoed, vol int) {
	started, afterRestore := time.Now(), s.newPlayLevel.echoAge()
	var err error
	for try := 1; try <= echoWriteTries; try++ {
		var done bool
		if done, err = s.echoTry(echoed, vol, try, started, afterRestore); done {
			return
		}
	}
	if s.echoOver(echoed, s.capVolume(vol), afterRestore) {
		return // the write that failed for STR had reached the speaker
	}
	s.logger.Warn("wake: the speaker put its own level back after the restore, setting it again failed",
		"speakerLevel", echoed, "vol", vol, "tries", echoWriteTries, "err", err)
	s.enforceMaxVolume(echoed)
}

// echoTry is one look and one write of restoreOverEcho, in turn with the other
// writers of a restored level (wokenLevelTurn).
func (s *Server) echoTry(echoed, vol, try int, started time.Time, afterRestore time.Duration) (done bool, err error) {
	s.wokenLevelTurn.lock()
	defer s.wokenLevelTurn.unlock()
	vol = s.capVolume(vol) // the ceiling can be newer than the restore
	if s.echoOver(echoed, vol, afterRestore) {
		return true, nil
	}
	ctx, cancel := quietWakeStepCtx()
	defer cancel()
	_, _, settling := s.newPlayLevel.echoWatch()
	wrote := time.Now()
	if err := s.writeRestoredLevel(ctx, vol, echoed, settling); err != nil {
		return false, err
	}
	if vol, err = s.giveWayToClient(wrote, vol); err != nil {
		return true, nil
	}
	s.noteLevelUnderCeiling(vol)
	s.noteAwakeLevel(vol)
	s.logger.Info("wake: the speaker put its own level back after the restore, set it again",
		"speakerLevel", echoed, "vol", vol, "tries", try, "afterRestoreMs", afterRestore.Milliseconds(),
		"tookMs", time.Since(started).Milliseconds())
	return true, nil
}

// giveWayToClient sets the level a client wrote since, when STR's own write of
// vol crossed it: the client's is the newer wish. It returns the level the
// speaker has then.
func (s *Server) giveWayToClient(since time.Time, vol int) (int, error) {
	c, ok := s.newPlayLevel.clientLevelSince(since)
	if c = s.capVolume(c); !ok || c == vol {
		return vol, nil
	}
	ctx, cancel := quietWakeStepCtx()
	defer cancel()
	err := s.setOwnLevel(ctx, c)
	if err != nil {
		s.logger.Warn("wake: could not give way to the level a client set meanwhile", "vol", c, "err", err)
	}
	return c, err
}

// giveWayToLower sets the lower level again that somebody had set while a
// restore wrote vol over it (restoreHit). It looks first: whoever changed the
// level since is newer still, and a client's write may still be on its way.
func (s *Server) giveWayToLower(vol, lower int) {
	began := time.Now()
	s.wokenLevelTurn.lock()
	defer s.wokenLevelTurn.unlock()
	ctx, cancel := quietWakeStepCtx()
	v, err := s.ownVolume(ctx)
	cancel()
	if _, set := s.newPlayLevel.clientLevelSince(began); set || (err == nil && v.Actual != vol) {
		return
	}
	// From here on the watch after the restore guards the lower level.
	firmware, wrote := s.newPlayLevel.watchedFirmware(), time.Now()
	s.newPlayLevel.armEcho(lower, firmware, s.newPlayRestoreTimes().echo, 0)
	// Each call with its own deadline, and a second try: a SoundTouch 10 needed
	// 3 s for one, and a write that fails leaves the speaker too loud.
	for range 2 {
		ctx, cancel := quietWakeStepCtx()
		err = s.writeRestoredLevel(ctx, lower, firmware, false)
		cancel()
		if err == nil {
			break
		}
	}
	if err != nil {
		s.logger.Warn("wake: could not give way to the lower level set during the restore", "restored", vol, "vol", lower, "err", err)
		return
	}
	if c, err := s.giveWayToClient(wrote, lower); err != nil || c != lower {
		s.noteAwakeLevel(c)
		return
	}
	s.noteAwakeLevel(lower)
	s.logger.Info("wake: the speaker was turned down while its level was written, that level stays", "restored", vol, "vol", lower)
}

// echoOver reads the speaker and reports whether there is nothing left to put
// back. A level that cannot be read is no reason to stop.
func (s *Server) echoOver(echoed, vol int, afterRestore time.Duration) bool {
	ctx, cancel := quietWakeStepCtx()
	v, err := s.ownVolume(ctx)
	cancel()
	person, off, settling := s.newPlayLevel.echoWatch()
	switch {
	case off:
		return true // a write could wake it
	case person:
		// A frame of this level was kept from the ceiling, so it is told now.
		if err == nil {
			s.enforceMaxVolume(v.Actual)
		}
		s.logger.Info("wake: a person changed the volume meanwhile, not putting the level back", "vol", vol)
		return true
	case err != nil:
		return false
	case v.Actual == vol:
		s.noteLevelUnderCeiling(vol)
		s.noteAwakeLevel(vol)
		s.logger.Info("wake: the speaker reported a level of its own, but has the restored one, leaving it",
			"speakerLevel", echoed, "vol", vol, "afterRestoreMs", afterRestore.Milliseconds())
		return true
	case v.Actual != 0 && v.Actual != echoed && !settling:
		s.enforceMaxVolume(v.Actual)
		s.logger.Info("wake: the level moved on meanwhile, leaving it", "speakerLevel", echoed, "level", v.Actual, "vol", vol)
		return true
	}
	return false
}

// movedOnFrom reports whether np shows something other than resumed. Only what
// the resumed read actually carried counts: a read taken the instant the
// speaker came up can have the source but not yet the station, and treating
// the station's name arriving a moment later as "moved on" would bring the
// level back over the very station the mute is there to hide. Such a read
// leaves only the source to tell them apart, and the bounded wait covers the
// rest.
func movedOnFrom(np, resumed nowPlayingSnapshot) bool {
	if resumed.Source != "" && np.Source != resumed.Source {
		return true
	}
	if resumed.Location != "" && np.Location != resumed.Location {
		return true
	}
	return resumed.ItemName != "" && np.ItemName != resumed.ItemName
}

// wakeForNewPlay is the standby wake itself, seamed for the tests.
func (s *Server) wakeForNewPlay(ctx context.Context) error {
	if s.newPlayWakeFn != nil {
		return s.newPlayWakeFn(ctx)
	}
	return boxcli.WakeAndWait(ctx, s.boxHost, 6*time.Second, s.logger)
}

// ownVolume reads this speaker's level.
func (s *Server) ownVolume(ctx context.Context) (boxapi.Volume, error) {
	if s.ownVolumeFn != nil {
		return s.ownVolumeFn(ctx)
	}
	return boxapi.New(s.boxHost).GetVolume(ctx)
}

// noteStrLevelWrite is noteOwnVolumeWrite for a level STR sets of its own
// accord (an announcement, an alarm, a station's offset, a mute), not for a
// client. A quieter one is nobody turning the speaker down (restoreWrite).
func (s *Server) noteStrLevelWrite(vol int) {
	s.newPlayLevel.endRestoreWatch()
	s.noteOwnVolumeWrite(vol)
}

// setOwnLevel writes this speaker's level.
func (s *Server) setOwnLevel(ctx context.Context, vol int) error {
	s.noteStrLevelWrite(vol)
	return s.writeOwnLevel(ctx, vol)
}

// writeOwnLevel is the bare write of setOwnLevel, for a caller that marked
// the write as its own already (handleBoxVolume).
func (s *Server) writeOwnLevel(ctx context.Context, vol int) error {
	if s.ownLevelSetFn != nil {
		return s.ownLevelSetFn(ctx, vol)
	}
	return boxapi.New(s.boxHost).SetVolume(ctx, vol)
}
