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
	"slices"
	"time"
)

// errSwitchedOff ends a group wake because the user switched the speaker off
// after the group operation began.
var errSwitchedOff = errors.New("the speaker was switched off in the meantime")

// beginSwitchOff records a switch-off somebody asked for by name: the app, the
// phone page or another remote (boxStandby), or the sleep timer. It is called
// before the speaker is asked, so a wake running at that moment sees it, and the
// returned func says whether the speaker took it. One it refused never happened.
//
// Only such requests count. A key press cannot be read here: the firmware's
// activity frame does not say which key it was, and STR's own keys and the
// volume keys send it too. NoteUserStop also stands for a pause and for the STOP
// a quiet wake sends, and lastStop for a source that dropped because a group was
// taken apart. A form that is ended by mistake is worse than one that is not
// ended.
func (st *standbyStopState) beginSwitchOff(t time.Time) (answered func(ok bool)) {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.switchOffsPending = append(st.switchOffsPending, t)
	return func(ok bool) {
		st.mu.Lock()
		defer st.mu.Unlock()
		i := slices.Index(st.switchOffsPending, t)
		if i < 0 {
			return // something was started since (noteUserPlay)
		}
		st.switchOffsPending = slices.Delete(st.switchOffsPending, i, i+1)
		if ok && t.After(st.lastSwitchOff) {
			st.lastSwitchOff = t
		}
	}
}

// switchedOffAfter reports whether the user switched the speaker off strictly
// after t and has not started anything since (noteUserPlay clears the record),
// and whether that still waits for the speaker's answer. A zero t means the
// caller has no start to compare with: never.
func (st *standbyStopState) switchedOffAfter(t time.Time) (off, pending bool) {
	if t.IsZero() {
		return false, false
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.lastSwitchOff.After(t) {
		return true, false
	}
	pending = slices.ContainsFunc(st.switchOffsPending, func(p time.Time) bool { return p.After(t) })
	return pending, pending
}

// switchedOffSince reports whether the speaker was asked to switch off after
// since, the start of a group operation. It is what holds back a wake toggle:
// a request still on its way counts. Both times come from time.Now in this
// process, so they compare on the monotonic clock and a wall clock jump (no
// battery RTC) does not matter.
func (s *Server) switchedOffSince(since time.Time) bool {
	off, _ := s.standbyStop.switchedOffAfter(since)
	return off
}

// switchOffAnswerWait bounds the wait for the speaker's answer to a standby
// request: a little over the timeout of boxStandby.
const switchOffAnswerWait = 7 * time.Second

// switchedOffForGood is switchedOffSince for a decision that cannot be taken
// back, like ending the form: it waits for the speaker's answer first, so a
// standby the speaker refused does not end a form on a speaker that stays on.
func (s *Server) switchedOffForGood(since time.Time) bool {
	for deadline := time.Now().Add(switchOffAnswerWait); ; time.Sleep(20 * time.Millisecond) {
		off, pending := s.standbyStop.switchedOffAfter(since)
		if !pending || time.Now().After(deadline) {
			return off
		}
	}
}

// standDownSettle is how long a speaker gets to finish going to standby.
const standDownSettle = time.Second

// standDownAfterWake sends a speaker back to standby that a group wake brought
// up although the user switched it off after since: the toggle was already on
// its way when the standby came. The second read is for a speaker that is still
// on its way down: on some chassis a standby request in standby wakes it.
func (s *Server) standDownAfterWake(since time.Time) {
	ctx, cancel := quietWakeStepCtx()
	defer cancel()
	var np nowPlayingSnapshot
	for i := range 2 {
		if i > 0 {
			time.Sleep(standDownSettle)
		}
		np = s.quietWakeNowPlaying(ctx, s.boxHost)
		if np.Source == "" || np.Source == "STANDBY" || !s.switchedOffSince(since) {
			return
		}
	}
	s.NoteUserStop()
	if err := s.pairStandbySend(ctx, s.boxHost); err != nil {
		s.logger.Warn("wake: the speaker came up although it was switched off meanwhile, and could not be put back to standby", "err", err)
		return
	}
	s.logger.Info("wake: the speaker came up although it was switched off meanwhile, put it back to standby", "source", np.Source)
}

// switchedOffText is what the clients show for a form that ended this way.
const switchedOffText = "the main speaker was switched off while the group was being formed, so the group was not formed"

// zoneFormSwitchedOff ends the form when the user switched the main speaker
// off after it began, nil otherwise. The stored group goes back to what it was;
// the live one is not formed again, since that would switch the speaker on.
// Only called once the before-picture was taken.
func (s *Server) zoneFormSwitchedOff(run *zoneFormRun, when string) *zoneFormAnswer {
	if !s.switchedOffForGood(run.startedAt) {
		return nil
	}
	s.logger.Info("zone: the main speaker was switched off while the group was being formed, ending the form and leaving it off",
		"when", when, "master", run.master.DeviceID, "formingForMs", time.Since(run.startedAt).Milliseconds())
	s.restorePreviousZoneDoc(run.prevStored)
	return zoneFormOK(map[string]any{
		"ok": false, "mode": run.mode, "switchedOff": true, "error": switchedOffText,
	})
}

// stereoPairSwitchedOff is zoneFormSwitchedOff for a stereo pair. A pair
// document already stored for this attempt is taken back.
func (s *Server) stereoPairSwitchedOff(run *stereoPairRun, when string) *zoneFormAnswer {
	if !s.switchedOffForGood(run.startedAt) {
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
	if !s.switchedOffForGood(since) {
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
