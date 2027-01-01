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

// noteSwitchedOff records at t a switch-off somebody asked for by name: the app,
// the phone page or another remote (boxStandby), or the sleep timer. Called
// before the speaker is asked, so a wake running at that moment sees it. undo
// takes it back when the speaker did not go to standby.
//
// Only such requests count. A key press cannot be read here: the firmware's
// activity frame does not say which key it was, and STR's own keys and the
// volume keys send it too. NoteUserStop also stands for a pause and for the STOP
// a quiet wake sends, and lastStop for a source that dropped because a group was
// taken apart. A form that is ended by mistake is worse than one that is not
// ended.
func (st *standbyStopState) noteSwitchedOff(t time.Time) (undo func()) {
	st.mu.Lock()
	defer st.mu.Unlock()
	prev := st.lastSwitchOff
	st.lastSwitchOff = t
	return func() {
		st.mu.Lock()
		defer st.mu.Unlock()
		if st.lastSwitchOff.Equal(t) {
			st.lastSwitchOff = prev
		}
	}
}

// forgetSwitchOff drops the record: the user chose an input since.
func (st *standbyStopState) forgetSwitchOff() {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.lastSwitchOff = time.Time{}
}

// switchedOffSince reports whether the user switched the speaker off after
// since, the start of a group operation, and has not started anything newer. A
// zero since means there is no start to compare with: never. Both times come
// from time.Now in this process, so they compare on the monotonic clock and a
// wall clock jump (no battery RTC) does not matter.
func (s *Server) switchedOffSince(since time.Time) bool {
	if since.IsZero() {
		return false
	}
	st := &s.standbyStop
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.lastSwitchOff.After(since)
}

// SwitchedOffSince is switchedOffSince for the hardware preset keys: a press
// that waited behind a slow frame must not switch the speaker back on.
func (s *Server) SwitchedOffSince(t time.Time) bool { return s.switchedOffSince(t) }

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
	s.logger.Info("zone: the main speaker was switched off while the group was being formed, ending the form",
		"when", when, "master", run.master.DeviceID, "formingForMs", time.Since(run.startedAt).Milliseconds())
	s.restorePreviousZoneDoc(run.prevStored)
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
	s.logger.Info("stereo: the main speaker was switched off while the pair was being formed, ending the pairing",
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

// noteMemberSwitchedOff remembers that a member was switched off while it was
// being woken for the permanent group, or forgets it after a wake it took.
func (s *Server) noteMemberSwitchedOff(ip string, off bool) {
	s.zoneLossMu.Lock()
	defer s.zoneLossMu.Unlock()
	if !off {
		delete(s.memberSwitchedOffAt, ip)
		return
	}
	if s.memberSwitchedOffAt == nil {
		s.memberSwitchedOffAt = map[string]time.Time{}
	}
	s.memberSwitchedOffAt[ip] = time.Now()
}

// memberStaysOff reports whether the member at ip was switched off during a wake
// inside rejoinFreshBootWindow. The rounds nobody asked for (the tick, a member
// that restarted) wake a sleeping member whose agent is that fresh, because its
// standby is then no one's choice. Here it is. A play on the main speaker still
// wakes it.
func (s *Server) memberStaysOff(ip string) bool {
	s.zoneLossMu.Lock()
	at, ok := s.memberSwitchedOffAt[ip]
	s.zoneLossMu.Unlock()
	if !ok || time.Since(at) > rejoinFreshBootWindow {
		return false
	}
	s.logger.Info("default group: member was switched off while it was being woken a moment ago, leaving it off", "ip", ip)
	return true
}
