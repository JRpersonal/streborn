package webui

import (
	"context"
	"fmt"
	"time"

	"github.com/JRpersonal/streborn/internal/alarm"
	"github.com/JRpersonal/streborn/internal/boxapi"
	"github.com/JRpersonal/streborn/internal/boxcli"
	"github.com/JRpersonal/streborn/internal/clocksync"
)

// The alarm clock: at a set time on set weekdays, wake the speaker and recall
// one of the six presets. The scheduler runs HERE, on the box, because the
// thing that sets an alarm (a phone, the desktop app) is not awake at 06:30.
//
// Two rules keep it honest, both about the clock rather than the alarm, because
// these speakers have no battery-backed RTC:
//
//  1. Nothing fires while the clock is implausible (clocksync.Implausible), so
//     a box that boots believing it is 2015 rings nothing.
//  2. A due instant more than alarmGrace old is skipped, so a restart at 06:31
//     still wakes you and a box first plugged in at 09:00 stays quiet.
//
// That is deliberately all. An earlier draft also refused to fire for anything
// due before the runner watched the clock become trustworthy, on the principle
// that it should only act on time it had witnessed. It was wrong: once the
// clock IS repaired it is accurate (the HTTP Date header is the true time), so
// "06:30 was two minutes ago" is a fact, not a reconstruction. Rule 2 already
// discards instants from the wrong decade, because they are nowhere near
// alarmGrace old on the corrected clock, and the fired state stops a repeat.
// The extra rule only ever ate a legitimate alarm whose clock repair landed a
// few minutes late - power restored at 06:31 for an 06:30 alarm - which is
// exactly the morning someone wants to be woken.
//
// One thing the two rules cannot do on their own is tell "the agent restarted
// at 06:33" from "the user pressed Save at 06:33". A new alarm has no fired
// record, and a disabled one is never marked, so an alarm added, re-enabled or
// moved inside its own grace window went off at once. The runner therefore
// remembers the document it evaluated last time and, before firing anything,
// acknowledges every alarm the editor just changed: its current due instant is
// recorded exactly as a fire would record it, so its first real fire is the
// next one. A restart takes the stored document as its baseline instead, and
// so still fires the alarm the power cut missed. See acknowledgeAlarmEdits.
var (
	// alarmGrace is how late a due alarm may still fire. Long enough to cover
	// an agent restart or an OTA plus the wake itself, short enough that a late
	// boot is silent.
	alarmGrace = 5 * time.Minute
	// alarmFireTimeout bounds one wake-and-recall.
	alarmFireTimeout = 90 * time.Second
	// alarmWakeTimeout bounds the wake alone, so a speaker that never comes out
	// of standby cannot hold the recall up for the whole fire budget.
	alarmWakeTimeout = 20 * time.Second
)

// alarmTiming is the scheduler's clock: the durations a test shrinks so a
// runner that sleeps half a minute between evaluations, and a verify that
// waits most of a minute, run out in milliseconds. Production reads
// productionAlarmTiming; a test installs its own copy on the server
// (Server.alarmTiming), so no test ever writes a package-level knob that a
// runner or verify goroutine of another test still reads.
type alarmTiming struct {
	// maxSleep caps how long the runner sleeps between evaluations while
	// an alarm is scheduled at all.
	//
	// This cap is the whole reason the runner is a loop rather than one
	// time.AfterFunc per alarm, as the sleep timer does it. Go timers run on
	// the MONOTONIC clock: a timer armed for eight hours while the wall clock
	// reads 2015 still fires eight real hours later, long after clocksync
	// jumped the clock to the right decade, and the alarm would be silently
	// hours out. Re-deriving the next fire from the wall clock at least twice a
	// minute bounds that damage to one cycle.
	//
	// With nothing scheduled there is nothing to re-derive, so the runner parks
	// on the reload channel with no timer at all: most speakers in the fleet
	// will never set an alarm, and they should not pay a wake-up twice a minute
	// for a feature they do not use.
	maxSleep time.Duration
	// minSleep keeps the loop from spinning if a fire leaves an alarm due.
	minSleep time.Duration
	// verifyDelay is how long to let the recall's own verify (three
	// attempts, five seconds apart) finish before second-guessing it.
	verifyDelay time.Duration
	// fadeIn is how long an alarm that fades in takes to reach its volume,
	// and fadeInTick how far apart its steps are (alarmfade.go).
	fadeIn     time.Duration
	fadeInTick time.Duration
}

// productionAlarmTiming is the scheduler's clock on a real speaker.
var productionAlarmTiming = alarmTiming{
	maxSleep:    30 * time.Second,
	minSleep:    time.Second,
	verifyDelay: 45 * time.Second,
	fadeIn:      alarmFadeInFor,
	fadeInTick:  alarmFadeInTick,
}

// alarmTimes is the scheduler's clock: the production values unless a test
// installed a faster one.
func (s *Server) alarmTimes() *alarmTiming {
	if s.alarmTiming != nil {
		return s.alarmTiming
	}
	return &productionAlarmTiming
}

// Seams for the tests, in the package's style (selectFn, alarmLiveStateFn): a
// nil Server field means the real implementation, which reaches the firmware
// on fixed ports that a test server on a random port cannot stand in for.

// alarmWakeBox wakes the speaker for a fire and sets the alarm's volume.
func (s *Server) alarmWakeBox(ctx context.Context, vol int) {
	if s.alarmWakeBoxFn != nil {
		s.alarmWakeBoxFn(ctx, vol)
		return
	}
	s.wakeForAlarm(ctx, vol)
}

// alarmRecallSlot recalls the alarm's preset and reports the recall's status.
func (s *Server) alarmRecallSlot(ctx context.Context, slot int) int {
	if s.alarmRecallSlotFn != nil {
		return s.alarmRecallSlotFn(ctx, slot)
	}
	return s.recallSlotClean(ctx, slot)
}

// alarmSlotAlreadyPlaying reports whether the speaker is pulling the alarm's
// key's stream right now, before the alarm did anything. Only the stream
// proxy's open connection counts: no request to the speaker, and a key that
// plays outside the proxy (Spotify, a folder) is fired as before.
func (s *Server) alarmSlotAlreadyPlaying(slot int) bool {
	if s.alarmAlreadyPlayingFn != nil {
		return s.alarmAlreadyPlayingFn(slot)
	}
	return s.streamProxy != nil && s.streamProxy.SlotFetchLive(slot)
}

// alarmPlayingCheck reports whether the alarm's preset has been playing since
// the fire.
func (s *Server) alarmPlayingCheck(slot int, since time.Time) bool {
	if s.alarmPlayingCheckFn != nil {
		return s.alarmPlayingCheckFn(slot, since)
	}
	return s.alarmPlaying(slot, since)
}

// alarmNowTime is the runner's clock. Nil means time.Now; the tests set it.
func (s *Server) alarmNowTime() time.Time {
	if s.alarmNow != nil {
		return s.alarmNow()
	}
	return time.Now()
}

// KickAlarms tells the runner the document changed, so an alarm moved earlier
// is picked up at once instead of at the next evaluation. Never blocks: the
// channel is buffered and a send that would block means a kick is already
// pending, which does the same job.
func (s *Server) KickAlarms() {
	if s.alarmReload == nil {
		return
	}
	select {
	case s.alarmReload <- struct{}{}:
	default:
	}
}

// runAlarms is the scheduler. One goroutine owns the whole feature: it is the
// only thing that reads the document to fire from and the only thing that
// fires, so unlike the sleep timer it needs no generation counter to prove a
// cancelled timer lost its race. An edit just kicks alarmReload.
func (s *Server) runAlarms(ctx context.Context) {
	if s.alarms == nil {
		return
	}
	s.logger.Info("alarms: scheduler started")
	for {
		now := s.alarmNowTime()
		s.evaluateAlarms(now)

		next, _, ok := s.alarms.Get().NextFire(now)
		if !ok {
			// No enabled alarm (or no usable zone): nothing to re-derive, so no
			// timer. Only a save can change that, and a save kicks.
			select {
			case <-ctx.Done():
				s.logger.Info("alarms: scheduler stopped")
				return
			case <-s.alarmReload:
			}
			continue
		}
		wait := next.Sub(now)
		times := s.alarmTimes()
		if wait > times.maxSleep {
			wait = times.maxSleep
		}
		if wait < times.minSleep {
			wait = times.minSleep
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			s.logger.Info("alarms: scheduler stopped")
			return
		case <-s.alarmReload:
			t.Stop()
		case <-t.C:
		}
	}
}

// evaluateAlarms fires everything that is due and not yet fired. Called only
// from runAlarms, which is the single owner of the whole feature.
func (s *Server) evaluateAlarms(now time.Time) {
	if s.alarms == nil || s.alarmState == nil {
		return
	}
	doc := s.alarms.Get()
	if !s.alarmSeeded {
		// Whatever is on NAND at start is the baseline, clock or no clock: a
		// restart must not read its own stored alarms as freshly saved.
		s.alarmSeen, s.alarmSeeded = doc, true
	}
	if !s.alarmClockUsable(now) {
		return
	}
	loc, err := doc.Location()
	if err != nil {
		// A zone that no longer resolves schedules nothing rather than quietly
		// reverting to UTC and going off an hour out.
		if !s.alarmZoneWarned {
			s.logger.Warn("alarms: the stored time zone is unknown, nothing is scheduled", "zone", doc.Zone, "err", err)
			s.alarmZoneWarned = true
		}
		return
	}
	s.alarmZoneWarned = false

	keep := make(map[string]bool, len(doc.Alarms))
	for _, a := range doc.Alarms {
		keep[a.ID] = true
	}
	s.alarmState.Prune(keep)
	s.acknowledgeAlarmEdits(doc, now, loc)

	// A skipped day (a holiday on the user's list) has no due instant at all,
	// so nothing below fires on it; the next ring is the next unskipped day.
	skip := doc.Skips()
	for _, a := range doc.Alarms {
		if !a.Enabled {
			continue
		}
		due, ok := a.MostRecentDue(now, loc, skip)
		if !ok || now.Sub(due) > alarmGrace {
			continue
		}
		if !s.alarmState.FiredFor(a.ID).Before(due) {
			continue
		}
		s.fireAlarm(a, due)
	}
}

// acknowledgeAlarmEdits records the current due instant of every alarm the
// editor just added, re-enabled or moved, when that instant is still inside
// the grace window and has not fired: the save is the user's answer to it, so
// the first real fire is the next one. An alarm the editor did not touch is
// left alone, so saving a second alarm at 06:31 cannot swallow the 06:30 one.
//
// Called only once the clock is usable and the zone resolves. A save made
// while the box still believes it is 2015 is therefore acknowledged on the
// first trustworthy evaluation, against real due instants, rather than lost.
// The mark goes through the same MarkFired a fire uses, so it survives a
// restart and this stays the only goroutine that writes the state file.
func (s *Server) acknowledgeAlarmEdits(doc alarm.Document, now time.Time, loc *time.Location) {
	prev := make(map[string]alarm.Alarm, len(s.alarmSeen.Alarms))
	for _, a := range s.alarmSeen.Alarms {
		prev[a.ID] = a
	}
	zoneChanged := doc.Zone != s.alarmSeen.Zone
	oldSkip, skip := s.alarmSeen.Skips(), doc.Skips()
	s.alarmSeen = doc

	for _, a := range doc.Alarms {
		if !a.Enabled {
			continue
		}
		due, ok := a.MostRecentDue(now, loc, skip)
		old, had := prev[a.ID]
		if had && old.Enabled && !zoneChanged && old.SameSchedule(a) {
			// Same time and days, but the skip dates can still have moved
			// the due instant: taking today off the list at 06:31 is an
			// edit like any other and must not ring the 06:30 alarm at once.
			before, wasDue := a.MostRecentDue(now, loc, oldSkip)
			if wasDue == ok && before.Equal(due) {
				continue
			}
		}
		if !ok || now.Sub(due) > alarmGrace {
			continue
		}
		if !s.alarmState.FiredFor(a.ID).Before(due) {
			continue
		}
		s.logger.Info("alarm: saved inside its own window, the first fire is the next one",
			"id", a.ID, "due", due)
		if err := s.alarmState.MarkFired(a.ID, due); err != nil {
			s.logger.Warn("alarm: could not record the save, it may go off after a restart", "id", a.ID, "err", err)
		}
	}
}

// alarmClockUsable reports whether the wall clock can be trusted at all. The
// clockBad flag exists only to log the two transitions once each, rather than
// on every evaluation while a box waits for its clock.
func (s *Server) alarmClockUsable(now time.Time) bool {
	if clocksync.Implausible(now) {
		s.alarmMu.Lock()
		first := !s.alarmClockBad
		s.alarmClockBad = true
		s.alarmMu.Unlock()
		if first {
			s.logger.Warn("alarms: the speaker does not know the time yet, nothing will go off until it does", "clock", now.UTC())
		}
		return false
	}
	s.alarmMu.Lock()
	healed := s.alarmClockBad
	if healed {
		s.alarmClockBad = false
	}
	s.alarmMu.Unlock()
	if healed {
		// Anything still inside its grace window on the corrected clock fires
		// from here, which is what a power cut just before an alarm deserves.
		s.logger.Info("alarms: the clock is trustworthy again", "now", now.UTC())
	}
	return true
}

// AlarmClockTrusted reports whether the scheduler currently believes the clock,
// for the status block the editor shows.
func (s *Server) AlarmClockTrusted() bool {
	return !clocksync.Implausible(s.alarmNowTime())
}

// fireAlarm marks the alarm fired and drives the box in the background, so a
// wake that takes eight seconds does not hold up the evaluation loop.
func (s *Server) fireAlarm(a alarm.Alarm, due time.Time) {
	// An empty slot is not worth waking a bedroom for.
	if s.presets != nil {
		if _, ok := s.presets.Get(a.Slot); !ok {
			s.logger.Warn("alarm: that preset is empty, not waking the speaker", "id", a.ID, "slot", a.Slot)
			_ = s.alarmState.MarkFired(a.ID, due)
			s.alarmState.NoteOutcome(alarm.FireOutcome{
				ID: a.ID, At: due, Slot: a.Slot, OK: false, Detail: "the preset is empty",
			})
			return
		}
	}
	// Marked BEFORE the wake, not after: a crash midway through costs one
	// missed alarm instead of a re-fire loop on a box whose memory guard
	// reboots it.
	if err := s.alarmState.MarkFired(a.ID, due); err != nil {
		// Still fire. A repeat after a restart is a smaller problem than a
		// morning of silence because one NAND write failed.
		s.logger.Warn("alarm: could not record the fire, it may repeat after a restart", "id", a.ID, "err", err)
	}
	s.alarmBackground.Add(1)
	go func() {
		defer s.alarmBackground.Done()
		s.driveAlarm(a, due)
	}()
}

// driveAlarm wakes the speaker and plays the alarm's preset. It is the fire
// path for a scheduled fire and for the ring after a snooze alike
// (alarmsnooze.go), so both get the same wake, level, recall and retry.
func (s *Server) driveAlarm(a alarm.Alarm, due time.Time) {
	firedAt := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), alarmFireTimeout)
	defer cancel()
	// The alarm is STARTING from here and ringing once the recall returned:
	// a snooze key pressed in between is ignored (alarmsnooze.go).
	ring := s.ringStart(a, due, firedAt)

	// Somebody already up and listening to this very key: recalling it again
	// only cut the stream for a moment, and arming the alarm's switch-off
	// would end, hours later, listening the alarm never started (mail
	// 2026-11-24, an ST20 on NDR 1 since 06:44 with a 07:00 alarm on key 1).
	// Left alone, and recorded as a fire that found its station playing.
	if s.alarmSlotAlreadyPlaying(a.Slot) {
		s.logger.Info("alarm: the speaker is already playing this key, leaving it alone", "id", a.ID, "slot", a.Slot)
		s.alarmState.NoteOutcome(alarm.FireOutcome{ID: a.ID, At: due, Slot: a.Slot, OK: true, Detail: "already playing"})
		s.endRing(ring, "the speaker was already playing this key")
		return
	}

	// Armed BEFORE the wake, not after the recall: the firmware resumes its own
	// last station on power-on (wakeForAlarm stops it a moment later), and that
	// resume already reports a play start over gabbo, which is a group re-form
	// trigger. By the time the recall runs it would be too late.
	s.hushGroupForm(groupFormHushWindow)
	// Clears the stop latches, so the recall's own verify does not read a
	// stale user-stop as a reason to stand down (#419).
	s.NoteUserPlay()
	s.noteRequestedPlay()
	// An alarm that fades in wakes at a low level and rises from there once
	// it rings (alarmfade.go); any other alarm wakes at its volume.
	fade := s.alarmFadePlanFor(a)
	s.alarmWakeBox(ctx, fade.wakeLevel(a.Volume))
	status := s.alarmRecallSlot(ctx, a.Slot)
	gen := s.RecallGeneration()
	s.logger.Info("alarm: fired", "id", a.ID, "slot", a.Slot, "volume", a.Volume,
		"fadeIn", fade.on(), "autoOffMin", a.AutoOff, "offAt", a.OffAt, "status", status)

	if status >= 400 {
		// The recall refused for a structural reason (an unplayable Spotify
		// preset, no Spotify login). Waking the box a second time would not
		// change that answer.
		fade.done()
		detail := fmt.Sprintf("the preset could not be played (%d)", status)
		s.logger.Warn("alarm: the preset could not be played, not retrying", "id", a.ID, "status", status)
		s.alarmState.NoteOutcome(alarm.FireOutcome{ID: a.ID, At: due, Slot: a.Slot, OK: false, Detail: detail})
		s.endRing(ring, "the preset could not be played")
		return
	}
	s.ringArmed(ring, gen)
	s.startAlarmFadeIn(a, ring, fade)
	if after, ok := s.alarmSwitchOffAfter(a, due); ok && after > 0 {
		// The sleep timer, armed from here: the same standby, the same "already
		// asleep, stand down" guard and the same NoteUserStop (#419), and it
		// shows on the phone's sleep card so the user can see it and cancel it.
		// group=false for the same reason the group re-form is hushed above: an
		// alarm is per speaker, and switching off other rooms because THIS
		// alarm timed out would be the worse default.
		//
		// A monotonic timer is right here, unlike the scheduler above: this is
		// armed at fire time, a moment the scheduler has already judged the
		// clock trustworthy, so there is no decade-sized jump left to miss.
		// A time-of-day switch-off is turned into a duration at this moment
		// for the same reason.
		//
		// After a snooze this arms it afresh: the switch-off counts from the
		// latest ring, and the snooze cancelled the one the earlier ring armed.
		// A time-of-day switch-off stays at its time of day.
		s.armSleep(after, false)
		s.ringNoteAutoOff(ring, s.sleepGeneration())
	} else if ok {
		// Only reachable for a time of day, after a snooze rang past it.
		// Switching off the alarm that has just started ringing would be the
		// worse surprise; the user is plainly awake to end it.
		s.logger.Info("alarm: the switch-off time has already passed, not switching off", "id", a.ID, "offAt", a.OffAt)
	}
	s.alarmBackground.Add(1)
	go func() {
		defer s.alarmBackground.Done()
		s.verifyAlarm(a, due, gen, firedAt, ring)
	}()
}

// alarmSwitchOffAfter is how long from now a (re)fire of a, due at due, lets
// the speaker play before switching it off, and whether it switches off at
// all. A duration of zero or less means a time-of-day switch-off that has
// already passed.
//
// A switch-off after some minutes is exactly that many minutes from now, the
// moment this (re)fire rings. A time of day is resolved against the
// document's zone and the scheduler's clock, so the duration is the real time
// until that wall-clock reading, DST included (alarm.Alarm.SwitchOff).
func (s *Server) alarmSwitchOffAfter(a alarm.Alarm, due time.Time) (time.Duration, bool) {
	if a.OffAt == "" {
		if a.AutoOff > 0 {
			return time.Duration(a.AutoOff) * time.Minute, true
		}
		return 0, false
	}
	until, ok := a.SwitchOff(due, due, s.alarmLoc())
	if !ok {
		return 0, false
	}
	return until.Sub(s.alarmNowTime()), true
}

// alarmVerifyStandsDownForRing reports, and records, whether the verify of
// ring must stand down because the alarm was snoozed, ended or replaced since:
// re-pushing the preset into a snooze would ring it early.
func (s *Server) alarmVerifyStandsDownForRing(a alarm.Alarm, due time.Time, ring uint64) bool {
	moved, how := s.ringMovedOn(ring)
	if !moved {
		return false
	}
	s.logger.Info("alarm: standing down", "id", a.ID, "why", how)
	s.alarmState.NoteOutcome(alarm.FireOutcome{ID: a.ID, At: due, Slot: a.Slot, OK: true, Detail: how})
	return true
}

// verifyAlarm sits AFTER the recall's own verify (three attempts, five seconds
// apart) has run out, and gives the alarm exactly one more try. One, not a
// loop: a dead station at 06:30 should leave a diagnosable log line, not a
// speaker re-pushing the same URL until somebody unplugs it.
func (s *Server) verifyAlarm(a alarm.Alarm, due time.Time, gen uint64, firedAt time.Time, ring uint64) {
	time.Sleep(s.alarmTimes().verifyDelay)
	if s.alarmVerifyStandsDownForRing(a, due, ring) {
		return
	}
	if reason := s.recallStandDownReason(gen, firedAt); reason != "" {
		// The user already dealt with it. Pushing the station back thirty
		// seconds after they hit stop is the #197 vector all over again.
		s.logger.Info("alarm: standing down", "id", a.ID, "why", reason)
		s.alarmState.NoteOutcome(alarm.FireOutcome{ID: a.ID, At: due, Slot: a.Slot, OK: true, Detail: reason})
		return
	}
	if s.alarmPlayingCheck(a.Slot, firedAt) {
		s.alarmState.NoteOutcome(alarm.FireOutcome{ID: a.ID, At: due, Slot: a.Slot, OK: true})
		return
	}

	s.logger.Warn("alarm: the stream did not start, trying once more", "id", a.ID, "slot", a.Slot)
	// Starting again until the retry's recall returned, so a snooze press in
	// between is not read as "something else was played".
	s.ringDisarm(ring)
	retryAt := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), alarmFireTimeout)
	// A second arm rather than one wider window on the first: this retry is a
	// whole second wake and recall, landing a minute or so after the fire, and
	// it re-opens every group re-form path the first one did.
	s.hushGroupForm(groupFormHushWindow)
	s.NoteUserPlay()
	s.noteRequestedPlay()
	// The retry is a whole new wake: a fade-in still running from the first
	// try stops, and the retry fades in afresh from the low level.
	s.stopAlarmFadeIn()
	fade := s.alarmFadePlanFor(a)
	s.alarmWakeBox(ctx, fade.wakeLevel(a.Volume))
	s.alarmRecallSlot(ctx, a.Slot)
	retryGen := s.RecallGeneration()
	cancel()
	s.ringArmed(ring, retryGen)
	s.startAlarmFadeIn(a, ring, fade)

	time.Sleep(s.alarmTimes().verifyDelay)
	if s.alarmVerifyStandsDownForRing(a, due, ring) {
		return
	}
	if reason := s.recallStandDownReason(retryGen, retryAt); reason != "" {
		s.logger.Info("alarm: standing down after the retry", "id", a.ID, "why", reason)
		s.alarmState.NoteOutcome(alarm.FireOutcome{ID: a.ID, At: due, Slot: a.Slot, OK: true, Detail: reason})
		return
	}
	if s.alarmPlayingCheck(a.Slot, retryAt) {
		s.alarmState.NoteOutcome(alarm.FireOutcome{ID: a.ID, At: due, Slot: a.Slot, OK: true, Detail: "played after a retry"})
		return
	}
	s.logger.Warn("alarm: the speaker never started playing", "id", a.ID, "slot", a.Slot)
	s.alarmState.NoteOutcome(alarm.FireOutcome{
		ID: a.ID, At: due, Slot: a.Slot, OK: false, Detail: "the speaker never started playing",
	})
}

// alarmPlaying reports whether the recall actually produced audio. The slot
// proxy is the strongest signal available, because it requires a SUSTAINED
// fetch rather than the box opening a socket once; Spotify and library presets
// do not go through it, so a busy transport stands in for them.
func (s *Server) alarmPlaying(slot int, since time.Time) bool {
	if s.streamProxy != nil && s.streamProxy.SlotPulledSince(slot, since) {
		return true
	}
	_, busy := s.boxPlayLocation()
	return busy
}

// wakeForAlarm is quietWake's sequence with the mute replaced by the alarm's
// own level and no restore armed: an alarm is the one wake that IS about
// listening to the speaker.
//
// vol == 0 means leave the speaker at whatever level it remembers. There is no
// restore afterwards on purpose, following the same verdict the hardware recall
// reached: a control that cannot tell whose intent it is enforcing should not
// enforce one, and putting the level back at some arbitrary later moment would
// fight a user who reached over and turned it down.
func (s *Server) wakeForAlarm(ctx context.Context, vol int) {
	if s.boxHost == "" {
		return
	}
	// An alarm level above the volume ceiling wakes at the ceiling.
	vol = s.capVolume(vol)
	if vol > 0 {
		// The alarm's level is absolute: no station has a share in it
		// (stationvolume.go).
		s.stationVolumeListenerLevelSet("an alarm set the level")
	}
	c := boxapi.New(s.boxHost)
	if !quietWakeNeeded(s.quietWakeNowPlaying(ctx, s.boxHost)) {
		// Already up, so the write lands and stays.
		if vol > 0 {
			s.noteOwnVolumeWrite(vol)
			if err := c.SetVolume(ctx, vol); err != nil {
				s.logger.Warn("alarm: could not set the level", "vol", vol, "err", err)
			}
		}
		return
	}
	// The level has to land AFTER the power-on: one written while the speaker
	// sleeps is accepted by its API and then overwritten by the firmware's own
	// remembered level the moment it powers on (measured 2026-09-06, see
	// quietWake). So a watcher polls for the first sign of life and writes it
	// a few hundred milliseconds into the resume.
	// The watcher polls until its context ends, so it gets one of its own
	// rather than the whole fire's: on a speaker that never comes back, waiting
	// for it on the 90 s fire context would hold the recall up for a minute and
	// a half instead of letting it try anyway.
	wctx, cancel := context.WithTimeout(ctx, alarmWakeTimeout)
	var levelDone <-chan struct{}
	if vol > 0 {
		levelDone = s.setVolumeOnFirstLife(wctx, vol)
	}
	if err := boxcli.WakeAndWait(wctx, s.boxHost, 8*time.Second, s.logger); err != nil {
		s.logger.Warn("alarm: the speaker did not come out of standby", "err", err)
	}
	if levelDone != nil {
		<-levelDone
	}
	cancel()
	if vol > 0 {
		// Belt and braces: the watcher may have raced the firmware's own level
		// restore, so the level is written once more now the box is up.
		s.noteOwnVolumeWrite(vol)
		_ = c.SetVolume(ctx, vol)
	}
	// Whatever the firmware resumed on power-on is stopped, so the alarm's own
	// preset starts on an idle speaker. Without this the room gets half a
	// minute of yesterday's station, at the alarm's level, before the recall
	// lands.
	if np := s.quietWakeNowPlaying(ctx, s.boxHost); np.PlayStatus != "" && np.PlayStatus != "STOP_STATE" && np.Source != "STANDBY" {
		_ = s.ownBoxKey(ctx, "STOP")
	}
}
