package webui

import (
	"sync"
	"time"
)

// quietWakeState is the group-wake bookkeeping of this speaker: what is known
// about the level a quiet wake muted from and how long that hold lasts, the
// wakes that are muting the speaker right now, the settling window of the
// group operation the wake was made for, and when the firmware last reported a
// zone change. One mutex guards all of it; the methods below are the only way
// to it, and the arm/release decisions that read and change two of the fields
// together stay one critical section.
type quietWakeState struct {
	mu sync.Mutex
	// waking counts the wakes in progress that mute this speaker for STR's
	// own purposes: a quiet wake for a group operation, from before its mute
	// to the end of the wake, and a silent wake for a play, until its level
	// comes back. While one runs, or while a quiet wake holds the level down
	// (until), the speaker's volume frames are STR's own mute, the firmware's
	// power-on level or a level set for the group operation, and none of them
	// is taken for the level the speaker played at before (NoteBoxVolumeLevel).
	// Guarded by mu.
	waking int
	// in and until are the quiet wake: a member wake done for a group join,
	// what is known about the level the speaker played at before it was muted
	// for the wake, and how long the hold lasts. The level comes back once the
	// speaker joins a zone or the window runs out. Guarded by mu.
	in    wakeLevelInputs
	until time.Time
	// powerOn is the first non-zero level the speaker reported while a wake
	// above was running: the firmware's own power-on level, before STR's mute
	// took it down. The restore falls back to it when nothing better is
	// known (wakelevel.go). Guarded by mu.
	powerOn int
	// knownPowerOn is the power-on level of the last wake that reported one. A
	// wake can pass without its frame, and the firmware sets the same level
	// again at the zone join: a level nobody knew for its own was then taken
	// for a person's (heldPowerOn). held is the last level reported in this
	// hold. Both guarded by mu.
	knownPowerOn int
	held         int
	// since is when the current hold began: the first muting wake that found
	// the level free (begin). A person's volume change after it is the
	// listener's level for the restore to leave (restoreWokenLevel); anything
	// else the speaker shows by then is its own. Guarded by mu.
	since time.Time
	// askedFor: while the hold was armed and the wake over, the speaker
	// reported a non-zero level that STR wrote (for a client, or the Spotify
	// app's slider) or that is not its power-on level. The firmware jumps
	// straight to that one; a volume key gets there in steps, also on a
	// chassis whose key trace never names one.
	// restored: the level of this hold was put back (or left to its owner), so
	// nothing may mute the speaker for it any more. Both guarded by mu.
	askedFor bool
	restored bool
	// phaseOver: a quiet wake's wake phase ended in this hold, so a level that
	// moves from here on is not the firmware coming up (noteLevel). A silent
	// wake for a play has no such phase. Guarded by mu.
	phaseOver bool
	// switchedOff: the speaker was switched off during this wake, so the wake
	// is over and whoever switches it on next is not STR. It counts only while
	// the group episode runs (switchedOffInEpisode). muteLeft: the mute of that
	// wake is still in the speaker, however long it sleeps, until somebody
	// else's level is seen (muteLeftBehind). Two flags, because the firmware's
	// own level at the power-on ends the second and not the first. Guarded by
	// mu.
	switchedOff bool
	muteLeft    bool
	// episodeUntil is how long this speaker counts as "STR woke me for
	// a group operation", independently of the mute. until answers a
	// different question (is the level still held down) and the zone join
	// CLEARS it, which is why the preset reconcile could not use it: the join
	// lands a second before the reconcile looks (#900). This one is a plain
	// deadline that nothing clears early. Guarded by mu.
	episodeUntil time.Time
	// zoneChangedAt is when the speaker last joined, led or left a zone, as the
	// firmware itself reported it. It exists so the re-push watchdog can tell a
	// stream that DROPPED from one that ended because the group changed under it
	// (#900). Deliberately not derived from until: the zone join is what
	// CLEARS that, so reading it here is a race that the push wins or loses by a
	// quarter of a second. Guarded by mu, which already covers the other
	// piece of group-wake state and is taken on the same events.
	zoneChangedAt time.Time
	// muting counts the quiet wakes in their wake phase: from just before the
	// power-on until the mute after it was written (quietWakeFor). Inside it
	// the gabbo frames that show the speaker coming up (its source leaving
	// STANDBY, the firmware's power-on level) mute it at once, instead of the
	// poll noticing a few hundred milliseconds later (#2477). mutingSince is
	// when the outermost one began, for the log; remutes counts the mutes the
	// frames fired in it, capped at quietWakeMaxFrameMutes. Guarded by mu.
	muting      int
	mutingSince time.Time
	remutes     int
}

// quietWakeMaxFrameMutes bounds the mutes the frames of one wake phase may
// fire: the firmware sets its power-on level once, and a speaker that keeps
// raising it is not out-shouted by writing 0 for ever.
const quietWakeMaxFrameMutes = 3

// beginMuting opens a quiet wake's wake phase.
func (q *quietWakeState) beginMuting() {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.muting == 0 {
		q.mutingSince = time.Now()
		q.remutes = 0
	}
	q.muting++
}

// endMuting closes a wake phase opened with beginMuting. From here on a level
// frame is no longer muted: the hold's own restore (or the group volume of the
// pair being formed) is what sets the level now.
func (q *quietWakeState) endMuting() {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.muting > 0 {
		q.muting--
		q.phaseOver = true
	}
}

// takeFrameMute reports whether a frame should mute the speaker now: a quiet
// wake is in its wake phase, level is not already 0 (-1 for a frame that does
// not carry one, the source edge), and the cap is not reached. A true answer
// uses up one mute of the cap. since is when the wake phase began.
func (q *quietWakeState) takeFrameMute(level int) (mute bool, since time.Time) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.muting == 0 || level == 0 || q.remutes >= quietWakeMaxFrameMutes {
		return false, time.Time{}
	}
	q.remutes++
	return true, q.mutingSince
}

// noteEpisode stamps the settling window of a group operation.
func (q *quietWakeState) noteEpisode(window time.Duration) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.episodeUntil = time.Now().Add(window)
}

// episodeActive reports whether the settling window is still open.
func (q *quietWakeState) episodeActive() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return time.Now().Before(q.episodeUntil)
}

// episode reports whether the settling window is still open and, if so, when
// the wake that opened it happened (the window is `window` long).
func (q *quietWakeState) episode(window time.Duration) (active bool, since time.Time) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if !time.Now().Before(q.episodeUntil) {
		return false, time.Time{}
	}
	return true, q.episodeUntil.Add(-window)
}

// active reports whether a quiet wake still holds the level down.
func (q *quietWakeState) active() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return !q.until.IsZero()
}

// holdingLocked reports whether STR holds this speaker's level: a wake that
// mutes it is running, or a quiet wake still holds it down. Caller holds mu.
func (q *quietWakeState) holdingLocked() bool {
	return q.waking > 0 || !q.until.IsZero()
}

// holding is holdingLocked for callers without the mutex.
func (q *quietWakeState) holding() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.holdingLocked()
}

// begin marks a muting wake as running. A hold that starts from nothing
// forgets the power-on level the previous one saw.
func (q *quietWakeState) begin() {
	q.mu.Lock()
	defer q.mu.Unlock()
	if !q.holdingLocked() {
		q.powerOn, q.held = 0, 0
		q.since = time.Now()
		q.askedFor = false
		q.phaseOver = false
	}
	q.restored = false
	q.switchedOff, q.muteLeft = false, false
	q.waking++
}

// end marks a muting wake begun with begin as finished.
func (q *quietWakeState) end() {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.waking > 0 {
		q.waking--
	}
}

// noteLevel sees every volume frame. While STR holds the level it keeps the
// first non-zero level a running wake reports (the firmware's power-on level)
// and reports held, so the caller does not take the frame for the level the
// speaker plays at. asked says the level is one STR or a client wrote: such a
// level is neither the firmware's power-on level nor a volume key's step.
func (q *quietWakeState) noteLevel(level int, asked bool) (held bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if !q.holdingLocked() {
		return false
	}
	from := q.held
	q.held = max(level, 0)
	if level <= 0 {
		return true
	}
	if q.waking > 0 && q.powerOn == 0 && !asked {
		q.powerOn, q.knownPowerOn = level, level
		return true
	}
	if q.powerOn == 0 && !asked {
		// The wake passed without a power-on level. The one of an earlier wake
		// is the firmware's again, and so is, with none known, a jump up from
		// the mute that no volume key makes in one frame.
		if level == q.knownPowerOn || (q.knownPowerOn == 0 && from == 0 && level > keyFrameSteps) {
			return true
		}
	}
	// After the wake phase only: during it the firmware is still coming up.
	settled := q.waking == 0 || (q.phaseOver && q.muting == 0)
	if settled && (asked || level != q.powerOn) {
		q.askedFor = true
	}
	return true
}

// levelAskedFor reports whether the frames of this hold showed a level somebody
// asked for (askedFor).
func (q *quietWakeState) levelAskedFor() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.askedFor
}

// noteRestored marks the level of the hold as put back.
func (q *quietWakeState) noteRestored() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.restored = true
}

// mustStayMuted reports whether STR holds the level down and has not put it
// back yet.
func (q *quietWakeState) mustStayMuted() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.holdingLocked() && !q.restored && !q.switchedOff
}

// noteStandby ends the hold of a speaker that went to standby: whoever switches
// it on next is not waiting for a zone join. Not in the wake phase, where
// STANDBY is where the speaker comes from. It reports whether a hold ended.
func (q *quietWakeState) noteStandby() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.muting > 0 {
		return false
	}
	if q.waking > 0 {
		q.switchedOff = q.phaseOver // the hold is armed only after this
		return false
	}
	return q.dropLocked()
}

// dropIfWentOff is noteStandby for a hold armed after the speaker had already
// gone to standby.
func (q *quietWakeState) dropIfWentOff() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.switchedOff && q.dropLocked()
}

func (q *quietWakeState) dropLocked() bool {
	if q.until.IsZero() {
		return false
	}
	q.until = time.Time{}
	q.switchedOff, q.muteLeft = true, true
	return true
}

// switchedOffInEpisode reports whether the speaker was switched off during the
// wake of the group episode that still runs.
func (q *quietWakeState) switchedOffInEpisode() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.switchedOff && q.waking == 0 && time.Now().Before(q.episodeUntil)
}

// muteLeftBehind reports whether a speaker that was switched off still has the
// wake's mute in it, and what the hold knew.
func (q *quietWakeState) muteLeftBehind() (in wakeLevelInputs, powerOn int, ok bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.in, q.powerOn, q.muteLeft && q.waking == 0
}

// forgetMuteLeft: the level in the speaker is somebody else's from now on. It
// reports whether the mute was still there.
func (q *quietWakeState) forgetMuteLeft() (was bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	was, q.muteLeft = q.muteLeft, false
	return was
}

// lastPowerOn returns the power-on level of the last wake that reported one, 0
// when none did since the agent started.
func (q *quietWakeState) lastPowerOn() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.knownPowerOn
}

// heldPowerOn returns the power-on level noteLevel kept, 0 when none.
func (q *quietWakeState) heldPowerOn() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.powerOn
}

// heldSince returns when the current (or the last) hold began, zero when
// none ever did.
func (q *quietWakeState) heldSince() time.Time {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.since
}

// arm remembers what is known about the level a quiet wake muted from and
// sets the deadline of the bounded fallback restore. What the first arming
// knew wins, and a later one only fills in what the first did not know: the
// app races each wake against a 4 s deadline and retries, while a real wake
// out of standby needs longer than that, so a second quiet wake inside the
// window is the normal case. A repeat arming only pushes the deadline out.
//
// The rule used to be the whole defence against a second wake snapshotting
// the 0 the first one wrote, and it only held while the first hold was still
// armed (#1774 follow-up: a pair formed, put back to standby, formed again
// restored 0 forever). The inputs now come from the level the speaker
// reported while awake and never from a 0 (wakelevel.go), so a repeat arming
// cannot capture STR's own mute whatever the timing.
func (q *quietWakeState) arm(in wakeLevelInputs, window time.Duration) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.until.IsZero() {
		q.in = in
	} else {
		if q.in.remembered <= 0 {
			q.in.remembered = in.remembered
		}
		if q.in.standby <= 0 {
			q.in.standby = in.standby
		}
		// A group wake that switched the speaker on stays one, whichever
		// arming said so first.
		q.in.forGroup = q.in.forGroup || in.forGroup
	}
	q.restored = false
	q.until = time.Now().Add(window)
}

// armed returns what the hold knows about the level to put back, and whether
// a quiet wake holds the level at all.
func (q *quietWakeState) armed() (in wakeLevelInputs, powerOn int, ok bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.in, q.powerOn, !q.until.IsZero()
}

// release ends the hold and reports what is known about the level to put
// back; restore is false when nothing was armed. A timeout release leaves the
// arming alone when the deadline is still ahead: a repeat arming pushed the
// deadline out and started its own timer, so the timer of the earlier wake
// must not un-mute a speaker that a later quiet wake is still holding down;
// the later timer does the work. A zone join is not a deadline and always
// restores.
func (q *quietWakeState) release(timeout bool) (in wakeLevelInputs, powerOn int, restore bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	armed := !q.until.IsZero()
	if armed && timeout && time.Now().Before(q.until) {
		return q.in, q.powerOn, false
	}
	q.until = time.Time{}
	return q.in, q.powerOn, armed
}

// noteZoneChanged stamps a zone membership change.
func (q *quietWakeState) noteZoneChanged() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.zoneChangedAt = time.Now()
}

// lastZoneChange returns when the firmware last reported a zone change, zero
// when never.
func (q *quietWakeState) lastZoneChange() time.Time {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.zoneChangedAt
}
