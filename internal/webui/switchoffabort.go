// A group form that is overtaken by the user switching the speaker off.
//
// Forming a group takes seconds and wakes a sleeping main speaker on the way.
// Found in a user's log (v1.26.2): the main speaker was switched off from the
// phone while its group was being formed, it went to standby, and 4 s later the
// form found it asleep and switched it back on. So every form remembers when
// it began, and a switch-off newer than that ends it, with no wake.

package webui

import (
	"errors"
	"time"
)

// errSwitchedOff ends a group wake because the user switched the speaker off
// after the group operation began.
var errSwitchedOff = errors.New("the speaker was switched off in the meantime")

// noteSwitchedOff stamps a switch-off the user asked for at t: the app, the
// phone page or another remote (boxStandby), the sleep timer, or the power key
// (HandleEnterStandby).
//
// Kept apart from NoteUserStop and lastStop on purpose. The first also stands
// for a pause and for the STOP a quiet wake sends itself, the second for a
// source that dropped to STANDBY because a group was taken apart. Neither says
// that somebody wants this speaker off, and reading them here would refuse
// groups nobody cancelled.
func (st *standbyStopState) noteSwitchedOff(t time.Time) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if t.After(st.lastSwitchOff) {
		st.lastSwitchOff = t
	}
}

// switchedOffAfter reports whether the user switched the speaker off strictly
// after t and has not started anything since (noteUserPlay clears the stamp).
// A zero t means the caller has no start to compare with: never.
func (st *standbyStopState) switchedOffAfter(t time.Time) bool {
	if t.IsZero() {
		return false
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.lastSwitchOff.After(t)
}

// switchedOffSince is switchedOffAfter for a group operation that began at
// since. Both times come from time.Now in this process, so they compare on the
// monotonic clock and a wall clock jump (no battery RTC) does not matter.
func (s *Server) switchedOffSince(since time.Time) bool {
	return s.standbyStop.switchedOffAfter(since)
}

// switchedOffText is what the clients show for a form that ended this way.
const switchedOffText = "the main speaker was switched off while the group was being formed, so the group was not formed"

// zoneFormSwitchedOff ends the form when the user switched the main speaker
// off after it began, nil otherwise. The stored group goes back to what it was;
// the live one is not formed again, since that would switch the speaker on.
// Only called once the before-picture was taken.
func (s *Server) zoneFormSwitchedOff(run *zoneFormRun, when string) *zoneFormAnswer {
	if !s.switchedOffSince(run.startedAt) {
		return nil
	}
	s.logger.Info("zone: the main speaker was switched off while the group was being formed, ending the form and leaving it off",
		"when", when, "master", run.master.DeviceID, "formingForMs", time.Since(run.startedAt).Milliseconds())
	s.restorePreviousZoneDoc(run.prevDoc, run.hadPrevDoc)
	return zoneFormOK(map[string]any{
		"ok": false, "mode": run.mode, "switchedOff": true, "error": switchedOffText,
	})
}

// stereoPairSwitchedOff is zoneFormSwitchedOff for a stereo pair. A pair
// document already stored for this attempt is taken back.
func (s *Server) stereoPairSwitchedOff(run *stereoPairRun, when string) *zoneFormAnswer {
	if !s.switchedOffSince(run.startedAt) {
		return nil
	}
	s.logger.Info("stereo: the main speaker was switched off while the pair was being formed, ending the pairing and leaving it off",
		"when", when, "left", run.master.DeviceID, "formingForMs", time.Since(run.startedAt).Milliseconds())
	if run.persisted {
		s.dropStereoDocAfterFailure("the main speaker was switched off")
	}
	return zoneFormOK(map[string]any{
		"ok": false, "stereo": true, "switchedOff": true,
		"error": "the main speaker was switched off while the pair was being formed, so the pair was not formed",
	})
}

// defaultGroupSwitchedOff is the same question for the permanent group, which
// forms itself on a play or after a member restarted: waking the members takes
// up to 20 s, and a /setZone after the main speaker was switched off would
// bring it back.
func (s *Server) defaultGroupSwitchedOff(since time.Time) bool {
	if !s.switchedOffSince(since) {
		return false
	}
	s.logger.Info("default group: the main speaker was switched off while its group was being formed, leaving it off",
		"formingForMs", time.Since(since).Milliseconds())
	return true
}
