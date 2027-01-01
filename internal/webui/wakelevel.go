package webui

import (
	"context"
	"time"
)

// wakelevel.go: the level a speaker comes back to after STR muted it for a
// wake of its own (a quiet wake for a group operation, a muted wake for a new
// play, a silent wake for a Spotify hand-over).
//
// Each of those wakes used to take the level to put back from GetVolume on the
// SLEEPING speaker, or from the last volume frame it saw. A sleeping speaker
// answers with the last level written into it, and STR itself writes 0 into it
// on every one of these wakes. So once one restore put 0 back, every later
// wake captured that 0 and "restored" it again. Seen on a v1.5.3 bundle (two
// SoundTouch 10 in a stereo pair, groups and pairs formed and dissolved, then
// a preset): the pair master woke at its own level 10, the quiet wake had
// captured 0 before that, the group volume 14 set during the pairing was
// overwritten with 0 when the pair went back to standby, and the preset after
// it read that 0 from the frames and played at 0.
//
// The rules now, for all three wakes:
//
//   - The level to put back is the last non-zero level the speaker reported
//     while it was awake and STR was not holding it down (rememberedAwakeLevel,
//     fed by NoteBoxVolumeLevel). Frames seen while STR mutes the speaker are
//     never taken for it. A level written through STR's volume API (the app
//     and phone page sliders, Home Assistant, a script) is taken for it as
//     well, also while the speaker sleeps (noteLevelWritten): STR does not
//     count on a volume frame from a sleeping speaker, and the level set
//     before the wake is the one the listener wants back. Live on a Portable:
//     set to 45 in standby after a fleet roll had left it elsewhere, a quiet
//     wake for a group then put back the 15 remembered from before.
//   - A non-zero read of the sleeping speaker is still not preferred over the
//     remembered level: a sleeping speaker can report a level it does not
//     play at (live ST10: read 5, resumed at 10), so the read cannot tell a
//     level somebody set from one the firmware moved by itself.
//   - Unknown that (the agent just started), the speaker's own power-on level
//     is the next best: the first non-zero level frame during the wake, before
//     STR's mute took it down. Then a non-zero level read while the speaker
//     slept. A 0 is never a level to put back, wherever it came from.
//   - Unknown all of those, a speaker STR muted is still never left at 0: it
//     goes to the start volume when the user configured one (their own choice
//     of "the level my speaker starts at"), else to defaultWakeRestoreLevel.
//   - A level that is no longer 0 when the restore runs was set by somebody
//     since (the group volume, the volume key, the app) and is left as it is.
//   - A wake for a play (forPlay) switches the speaker on as much as its power
//     key does, so when the user configured a start volume that is the level
//     it comes back to, ahead of everything above (#2181: an ST20 switched on
//     by a song picked in the app came back at the 45 it was switched off
//     at, not at its start volume 30). It is the wake's own single restore
//     write; the start volume's power-on watch still stands down for such a
//     wake, so the level never lands twice (#1774: 12, then 71).
//   - A quiet wake that switched the speaker on for its group (forGroup) is
//     a power-on just the same, and comes back at the start volume too. And
//     the level the speaker shows at the release is not taken for somebody's
//     unless a person was seen changing it during the hold (a volume key the
//     key trace named, a write through STR's volume API, which is also how
//     the group volume reaches a member): the firmware sets a level of its
//     own when the speaker joins the zone. Field case (mail 2026-12-11): a
//     SoundTouch 10 in a permanent group with a SoundTouch 20, start volume
//     35 on both; the ST10 was muted for the quiet wake, showed 10 a third
//     of a second after every zone join (three joins that day, from
//     remembered levels 35, 41 and 41), and the release left that 10 as "set
//     since the mute". The start volume's own power-on watch had stood down
//     for the wake, so the member always started at 10.
//   - Without a start volume, a member's level at the release is replaced by
//     the remembered one only when it is exactly the power-on level this wake
//     saw and nobody asked for it: no volume key, no write through STR, no
//     steps in the volume frames (nobodyAskedFor). The firmware sets that
//     level again on the zone join: a SoundTouch 10 remembered at 4 with a
//     volume ceiling of 5 played at 10 for 2 to 4 s after joining. Any other
//     level is left as before, also a 10 a person or client chose.
//   - A level a client set during a group wake's hold is the one that comes
//     back, also when the mute or the zone join wrote over it. Set during the
//     wake itself it is written at the zone join without a read first, like
//     the remembered level, unless it is louder than the power-on level (then
//     nothing is too loud meanwhile): the read took a joining SoundTouch 10 0.9 to 2.4 s,
//     and it played at its power-on level all that time.
//   - A restore never ends louder than what a person did last. When the frames
//     show that a lower level was set while STR wrote, that one comes back
//     (restoreWrite).

// wakeLevelInputs is what is known before a muted wake about the level the
// speaker played at. 0 in a field means unknown.
type wakeLevelInputs struct {
	// remembered is the last non-zero level the speaker reported while awake
	// and not held by STR, or that was written through STR's volume API.
	remembered int
	// standby is a non-zero level read from the speaker while it slept (its
	// target level first). Weaker than the power-on level: a sleeping speaker
	// can report a level below the one it plays at (live ST10: read 5, resumed
	// at 10), and it reports whatever was last written into it.
	standby int
	// forPlay marks a wake for a play the user started: a muted wake for a
	// new play (a preset, station or library item picked in the app) or a
	// silent wake for a Spotify hand-over. Such a wake switches the speaker
	// on, so a configured start volume is the level it comes back to (#2181).
	// A quiet wake for a group operation leaves it false.
	forPlay bool
	// forGroup marks a quiet wake that switched the speaker on out of standby
	// for its group (quietWakeFor, set once the wake succeeded). Like a play,
	// it comes back at a configured start volume, and a level the firmware
	// set on its own during the hold (the zone join's) is replaced by it.
	forGroup bool
}

// zoneJoined is the reason of a release by the zone join.
const zoneJoined = "zone joined"

// clientDuringWake names a restored level a client set, for the log.
const clientDuringWake = "the level a client set during the wake"

// defaultWakeRestoreLevel is the level a speaker STR muted for a wake comes
// back to when nothing at all is known about its own level and no start
// volume is configured. 15 of 100 is a quiet but clearly audible level on
// every SoundTouch model: audible, so the user hears that the play started
// instead of finding the speaker "broken" at 0, and low enough that it never
// startles. The levels seen in field bundles sit between 10 and 35.
const defaultWakeRestoreLevel = 15

// rememberedAwakeLevel is the last non-zero level the speaker reported while
// awake and not held down by STR, or that was written through STR's volume
// API whatever the speaker's state (noteLevelWritten), 0 when none was seen
// since the agent started.
func (s *Server) rememberedAwakeLevel() int {
	l := &s.newPlayLevel
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.lastAt.IsZero() || l.last <= 0 {
		return 0
	}
	return l.last
}

// noteAwakeLevel records level as the one the speaker plays at. 0 is never
// recorded: a 0 is a level nobody wants back after a wake, and STR's own mute
// is the most common source of one.
func (s *Server) noteAwakeLevel(level int) {
	if level <= 0 {
		return
	}
	l := &s.newPlayLevel
	l.mu.Lock()
	l.last = level
	l.lastAt = time.Now()
	l.mu.Unlock()
}

// noteLevelWritten records a level written through STR's volume API
// (handleBoxVolume) as the level the speaker plays at, in standby as much as
// awake. Awake, the speaker's volume frame records it anyway; asleep, no frame
// is to be counted on, and the level remembered from before standby used to
// win over the one set since. It is recorded even while STR holds the level for a wake: it is
// a level somebody asked for, never STR's mute, and the wake's restore leaves
// a level set meanwhile in place (restoreWokenLevel) and records it the same
// way. A 0 is not recorded (noteAwakeLevel).
func (s *Server) noteLevelWritten(level int) {
	s.noteAwakeLevel(level)
}

// wakeLevelInputsNow gathers what is known about the speaker's level just
// before a muted wake. The read of the sleeping speaker is made only when
// nothing was remembered, so a play out of standby is not slowed by it.
func (s *Server) wakeLevelInputsNow(ctx context.Context) wakeLevelInputs {
	in := wakeLevelInputs{remembered: s.rememberedAwakeLevel()}
	if in.remembered > 0 {
		return in
	}
	volCtx, cancel := context.WithTimeout(ctx, quietWakeStepBudget)
	defer cancel()
	if v, err := s.ownVolume(volCtx); err == nil {
		switch {
		case v.Target > 0:
			in.standby = v.Target
		case v.Actual > 0:
			in.standby = v.Actual
		}
	}
	return in
}

// wakeRestoreTarget picks the level a speaker STR muted comes back to, and
// names where it came from for the log. powerOn is the first non-zero level
// the speaker reported during the wake, 0 when none. Never 0.
func (s *Server) wakeRestoreTarget(in wakeLevelInputs, powerOn int) (vol int, from string) {
	start, startSet := s.startVolume()
	switch {
	case in.forPlay && startSet:
		vol, from = start, "the start volume, the play switched the speaker on"
	case in.forGroup && startSet:
		vol, from = start, "the start volume, the group switched the speaker on"
	case in.remembered > 0:
		vol, from = in.remembered, "the level before standby"
	case powerOn > 0:
		vol, from = powerOn, "the speaker's own power-on level"
	case in.standby > 0:
		vol, from = in.standby, "the level read in standby"
	default:
		if startSet {
			vol, from = start, "the start volume"
		} else {
			vol, from = defaultWakeRestoreLevel, "the default level, nothing else was known"
		}
	}
	if capped := s.capVolume(vol); capped != vol {
		vol, from = capped, from+", held to the maximum volume"
	}
	return vol, from
}

// restoreWokenLevel brings back the level of a speaker STR muted for a wake.
// kind names the wake for the log ("quiet wake", "silent wake"), why the
// reason of the release. A level that is no longer 0 was set by somebody
// since and is left; it is also the level the speaker plays at from now on.
// The exception is a group wake: with a start volume
// (groupWakeStartsAtStartVolume) a level nobody was seen setting is the
// firmware's and the start volume replaces it, without one the power-on level
// nobody asked for goes back to the remembered level when the zone join
// released it (nobodyAskedFor). A level that cannot be read is treated as
// still muted, so a failed read never leaves the speaker at 0.
func (s *Server) restoreWokenLevel(kind, why string, in wakeLevelInputs, powerOn int) {
	called := time.Now()
	// The volume ceiling's turn-down writes under the same lock, so its mute
	// never lands behind the level put back here (turnDownOnce).
	s.wokenLevelTurn.lock()
	defer s.wokenLevelTurn.unlock()
	run := restoreRun{kind: kind, why: why, waited: time.Since(called), began: time.Now(), way: "read first"}
	s.groupWake.noteRestored()
	vol, from := s.wakeRestoreTarget(in, powerOn)
	startOnPowerOn := s.groupWakeStartsAtStartVolume(in)
	forGroup := in.forGroup && !in.forPlay
	// Only the zone join makes the firmware set its power-on level again. A
	// stereo half never sees one, and its partner may move its level.
	joined := forGroup && why == zoneJoined
	if joined && powerOn == 0 {
		powerOn = s.groupWake.lastPowerOn()
	}
	firmware := powerOn
	since := s.groupWake.heldSince()
	ours := 0 // the level STR wrote here while somebody set another one
	asked := time.Now()
	fast, fastVol, fastFrom, fastSettle := joined && s.nobodyAskedFor(powerOn, powerOn, since), vol, from, startOnPowerOn
	if joined && !fast && !s.groupWake.levelAskedFor() {
		// A client set the level while the speaker was still coming up, and
		// the wake muted it again: that level is known without a read too.
		if c, ok := s.newPlayLevel.clientLevelSince(since); ok {
			fast, fastVol, fastFrom, fastSettle = true, s.capVolume(c), clientDuringWake, false
		}
	}
	// Only to make the speaker quieter is there a hurry. A louder level waits
	// for the read, which shows whether somebody is turning it down right now.
	if fast && fastVol <= powerOn {
		// The frames up to the zone frame showed only the mute and the
		// power-on level, and both give way. The speaker answers slowly while
		// it joins, so the read is saved: it kept a SoundTouch 10 at its
		// power-on level for another second. Should the write fail, the way
		// below reads and writes once more.
		fastCtx, fastCancel := quietWakeStepCtx()
		err := s.writeRestoredLevel(fastCtx, fastVol, powerOn, fastSettle)
		fastCancel()
		switch {
		case err != nil:
			s.logger.Info("wake: the speaker did not take its level at the zone join, trying once more", "vol", fastVol, "err", err)
			run.way = "at once, then read"
		case s.newPlayLevel.userChangedSince(asked):
			ours = fastVol
			run.way = "at once, then read"
		default:
			run.way = "at once"
			s.wokenLevelSet(run, fastVol, fastFrom, firmware, true, fastSettle)
			return
		}
	}
	again := joined // one more round for a level set while the write below ran
readLevel:
	ctx, cancel := quietWakeStepCtx()
	v, err := s.ownVolume(ctx)
	cancel()
	// Asked after the read: it can take a second while the zone forms, and a
	// level set in that second counts too.
	client, clientSet := 0, false
	if forGroup {
		if client, clientSet = s.newPlayLevel.clientLevelSince(since); clientSet {
			vol, from = s.capVolume(client), clientDuringWake
		}
	}
	if joined && powerOn == 0 && err == nil && v.Actual > vol {
		// No wake since the agent started told the power-on level. Too loud and
		// nobody seen setting it: it is taken for the firmware's.
		powerOn = v.Actual
	}
	if err == nil && v.Actual != 0 {
		replace := false
		switch {
		case clientSet:
			replace = (v.Actual == powerOn || v.Actual == ours) && v.Actual != vol
		case startOnPowerOn:
			replace = !s.newPlayLevel.userChangedSince(since)
		case joined:
			replace = v.Actual != vol && s.nobodyAskedFor(v.Actual, powerOn, since)
		}
		if !replace {
			s.leaveWokenLevel(run, v.Actual)
			if joined && v.Actual == vol && (clientSet || !s.newPlayLevel.userChangedSince(since)) {
				// The zone join's own level can still land on top of it.
				s.newPlayLevel.armEcho(vol, firmware, s.newPlayRestoreTimes().echo, 0)
			}
			return
		}
		s.logger.Info("wake: the speaker set a level of its own while it was held for its group (nobody asked for it), replacing it",
			"speakerLevel", v.Actual, "vol", vol, "from", from, "why", why)
		if v.Actual != ours {
			firmware = v.Actual
		}
	}
	settle := startOnPowerOn && !clientSet
	started := time.Now()
	// Not what the read left of its deadline: a speaker busy joining can need
	// 3 s for each of the two.
	writeCtx, writeCancel := quietWakeStepCtx()
	defer writeCancel()
	write := func() error { return s.writeRestoredLevel(writeCtx, vol, firmware, settle) }
	if _, ok := s.newPlayLevel.clientLevelSince(asked); ok {
		// A client set this level while STR was at it. The key frames that
		// still wait behind this run are older.
		write = func() error { return s.setOwnLevel(writeCtx, vol) }
	}
	if err := write(); err != nil {
		s.logger.Warn("wake: could not restore the level after a "+kind, "vol", vol, "from", from, "why", why, "err", err)
		return
	}
	if again && s.newPlayLevel.userChangedSince(started) {
		again, ours = false, vol
		goto readLevel
	}
	s.wokenLevelSet(run, vol, from, firmware, joined || startOnPowerOn, settle)
}

// restoreRun is one run of restoreWokenLevel, for its log lines. A zone join's
// run holds up the gabbo read loop, so waited and the time since began say how
// long a volume frame of the speaker waited behind it.
type restoreRun struct {
	kind, why string
	waited    time.Duration // for the volume ceiling's write
	began     time.Time     // once it had its turn
	way       string        // written at once, or after a read
}

func (r restoreRun) attrs(args ...any) []any {
	return append(args, "why", r.why, "way", r.way, "waitedMs", r.waited.Milliseconds(),
		"tookMs", time.Since(r.began).Milliseconds())
}

// writeRestoredLevel writes a level back over the firmware's own and watches
// the speaker's frames for a person's level the write landed on
// (restoreWrite).
func (s *Server) writeRestoredLevel(ctx context.Context, vol, firmware int, settle bool) error {
	s.newPlayLevel.noteRestoreWrite(vol, firmware, settle)
	s.noteOwnVolumeWrite(vol)
	return s.writeOwnLevel(ctx, vol)
}

// wokenLevelSet notes that the level of a wake was put back. watch undoes the
// firmware's power-on level landing on top of it, settle any level of its own
// in the first seconds.
func (s *Server) wokenLevelSet(run restoreRun, vol int, from string, firmware int, watch, settle bool) {
	s.noteLevelUnderCeiling(vol)
	// A restored level is the listener's own, and a correction of it is about
	// the wake, not a station (stationvolume.go).
	s.stationVolumeListenerLevelSet("the level came from a wake restore")
	s.noteAwakeLevel(vol)
	if watch {
		// The zone join's own level may also land a moment after this write:
		// the watch the new play arms undoes a level the speaker sets of its
		// own in the first seconds. It ends when a person is seen changing the
		// volume: a traced key, or a write through this agent, which is also
		// how the volume keys, the Spotify app and the phone page of another
		// speaker in the group reach it (writeGroupSlider). Without a start
		// volume, and for a level a client set, only a jump back to the
		// power-on level that is too wide for a volume key is undone.
		t := s.newPlayRestoreTimes()
		settleFor := time.Duration(0)
		if settle {
			settleFor = t.settle
		}
		s.newPlayLevel.armEcho(vol, firmware, t.echo, settleFor)
	}
	s.logger.Info("wake: level restored after a "+run.kind, run.attrs("restored", true, "vol", vol, "from", from)...)
}

// leaveWokenLevel ends a hold on a level somebody set since the mute: it
// stays, and only the volume ceiling is above it. The write for the ceiling is
// made here because the frame that would trigger it may be long past.
func (s *Server) leaveWokenLevel(run restoreRun, level int) {
	if capped := s.capVolume(level); capped != level {
		ctx, cancel := quietWakeStepCtx()
		defer cancel()
		if err := s.setOwnLevel(ctx, capped); err != nil {
			s.logger.Warn("wake: could not hold the released level to the maximum volume", "level", level, "max", capped, "err", err)
		} else {
			s.noteLevelUnderCeiling(capped)
			level = capped
		}
	}
	s.noteAwakeLevel(level)
	s.logger.Info("wake: level released after a "+run.kind, run.attrs("restored", false,
		"reason", "the level was set since the mute, leaving it", "vol", level)...)
}

// nobodyAskedFor reports whether level, found on a group member at the
// release, is the firmware's power-on level and nobody's choice. The number
// alone does not say so: a person can choose the same one. What tells them
// apart is STR's record since the hold began: volume keys the key trace named
// and client writes (userChangedSince), a level another part of the agent
// wrote, and frames that showed the level moving in steps (levelAskedFor).
func (s *Server) nobodyAskedFor(level, powerOn int, since time.Time) bool {
	return powerOn > 0 && level == powerOn &&
		!s.newPlayLevel.userChangedSince(since) &&
		!s.ownVolumeWritePending(level) &&
		!s.groupWake.levelAskedFor()
}

// groupWakeStartsAtStartVolume reports whether the restore of a wake puts
// back the start volume because the wake switched the speaker on for its
// group. The silent wake for a play keeps its own rules: a level found there
// is left, as it always was.
func (s *Server) groupWakeStartsAtStartVolume(in wakeLevelInputs) bool {
	if !in.forGroup || in.forPlay {
		return false
	}
	_, set := s.startVolume()
	return set
}
