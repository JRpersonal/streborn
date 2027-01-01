package oled

// The look at the panel in a long standby (#841, 2026-11-13).
//
// The watch in darkwatch.go looks at the panel in the first minute after a
// power-off. A bundle from an ST20 on v1.6.1 showed that this is not enough:
// after the power-off at 22:04 the clock was drawn, and when the owner
// switched the speaker on and off again at 09:13 the panel was black with
// BoseApp's 0x01 fill. The clock had stopped some time in the night, and
// nothing looked at it until the next morning.
//
// So, while the speaker is in standby, the same watch runs again every
// longStandbyEvery. It needs no timer of its own: it rides on the firmware's
// syslog lines, which the agent reads anyway and which call it about once a
// minute (boxlog.SetMinuteHandler). A working clock costs two reads of the
// framebuffer in RAM per look and nothing else: no NAND, no request to the
// speaker, so deep standby is untouched. Only a stuck panel goes on to the
// watch's own steps (the standby nudge, then one restart).
//
// A watch that finds the clock stuck and cannot bring it back stops the
// looks until the next standby. The nudge sends the speaker a standby, and
// repeating that every half hour all night would keep it out of deep standby
// for nothing.
//
// Whether the speaker is in standby comes from its own messages, and one of
// them misleads: a standby sent to a sleeping speaker (the nudge after an
// update, this watch's own) makes its power daemon log a wake although the
// speaker stays asleep. Taken at its word, no look followed until somebody
// used the speaker again. So half an hour after a reported wake the speaker is
// asked once.

import (
	"context"
	"sync"
	"time"
)

// longStandbyEvery is how often the panel is looked at in a long standby.
const longStandbyEvery = 30 * time.Minute

// longStandbyState decides when the next look is due.
type longStandbyState struct {
	mu sync.Mutex
	// inStandby is the agent's word on the speaker's state.
	inStandby bool
	// last is the last look, or when the standby began (zero: unknown, the
	// first minute line starts the count).
	last time.Time
	// wokeAt is when the speaker was reported awake, askDue whether it still
	// has to be asked if that is true.
	wokeAt time.Time
	askDue bool
	// blocked is set by a watch that found the clock stuck and could not
	// bring it back; the next standby clears it.
	blocked bool
}

var longStandby longStandbyState

// note records that the speaker went to standby (on) or left it. A standby
// the state already knows about (the bus frame and the syslog line of the
// same power-off) does not restart the count.
func (s *longStandbyState) note(on bool, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if on && !s.inStandby {
		s.last = now
		s.blocked = false
	}
	if !on && s.inStandby {
		s.wokeAt = now
	}
	s.askDue = !on && (s.inStandby || s.askDue)
	s.inStandby = on
}

// doubtWake reports, once per reported wake, that the speaker should be asked
// whether it really is awake.
func (s *longStandbyState) doubtWake(now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.askDue || now.Sub(s.wokeAt) < longStandbyEvery {
		return false
	}
	s.askDue = false
	return true
}

// stillAsleep puts the standby back after a wake the speaker denied, unless
// something newer was reported since asked. A clock that could not be brought
// back before stays left alone: it is still the same standby.
func (s *longStandbyState) stillAsleep(asked, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.inStandby || s.askDue || s.wokeAt.After(asked) {
		return
	}
	s.inStandby = true
	s.last = now
}

// block stops the looks until the next standby.
func (s *longStandbyState) block() {
	s.mu.Lock()
	s.blocked = true
	s.mu.Unlock()
}

// due reports whether a look should start now, and counts it when it does.
func (s *longStandbyState) due(now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.inStandby || s.blocked {
		return false
	}
	if s.last.IsZero() {
		s.last = now
		return false
	}
	if now.Sub(s.last) < longStandbyEvery {
		return false
	}
	s.last = now
	return true
}

// NotePanelStandby is the agent telling the panel code that the speaker went
// to standby (true) or left it (false). Cheap; call it on every switch.
func NotePanelStandby(on bool) { longStandby.note(on, time.Now()) }

// StandbyMinute is called about once a minute while the firmware logs. In a
// long standby it starts a look at the panel every longStandbyEvery. Returns
// at once.
func StandbyMinute(at time.Time) {
	hooks := currentDarkHooks()
	if hooks.ClockExpected == nil || panelHeldBySTR() || darkWatchLive.Load() != 0 {
		return
	}
	if longStandby.doubtWake(at) {
		go confirmWake(hooks, at)
		return
	}
	if !longStandby.due(at) {
		return
	}
	startDarkWatch("standby, long", true, longStandbyVerdict)
}

// confirmWake asks a speaker that was reported awake whether its standby clock
// should be showing. If so it never woke, and the looks go on.
func confirmWake(hooks DarkPanelHooks, at time.Time) {
	if !panelSupported() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), wakeAskLimit)
	defer cancel()
	if asleep, err := hooks.ClockExpected(ctx); err == nil && asleep {
		longStandby.stillAsleep(at, time.Now())
	}
}

// wakeAskLimit bounds the one question after a reported wake.
const wakeAskLimit = 30 * time.Second

// panelWatchLog is what the watches did, for the diagnostic bundle: a look
// that finds a working clock writes no log line, so without this a bundle
// could not tell "looked, all well" from "never looked" (#841).
var panelWatchLog struct {
	mu       sync.Mutex
	watches  int
	at       time.Time
	reason   string
	verdict  darkVerdict
	verdicts map[darkVerdict]int
}

func noteWatchStarted(reason string, now time.Time) {
	panelWatchLog.mu.Lock()
	defer panelWatchLog.mu.Unlock()
	panelWatchLog.watches++
	panelWatchLog.at, panelWatchLog.reason, panelWatchLog.verdict = now, reason, ""
}

func noteWatchEnded(v darkVerdict) {
	panelWatchLog.mu.Lock()
	defer panelWatchLog.mu.Unlock()
	if panelWatchLog.verdicts == nil {
		panelWatchLog.verdicts = map[darkVerdict]int{}
	}
	panelWatchLog.verdicts[v]++
	panelWatchLog.verdict = v
}

// PanelWatchSnapshot is the standby_clock_watch debug section.
func PanelWatchSnapshot() map[string]any {
	stamp := func(t time.Time) string {
		if t.IsZero() {
			return ""
		}
		return t.Format(time.RFC3339)
	}
	longStandby.mu.Lock()
	out := map[string]any{
		"inStandby":      longStandby.inStandby,
		"lastLongLook":   stamp(longStandby.last),
		"stoppedAsStuck": longStandby.blocked,
	}
	longStandby.mu.Unlock()
	panelWatchLog.mu.Lock()
	defer panelWatchLog.mu.Unlock()
	verdicts := make(map[string]int, len(panelWatchLog.verdicts))
	for v, n := range panelWatchLog.verdicts {
		verdicts[string(v)] = n
	}
	out["watches"] = panelWatchLog.watches
	out["lastWatchAt"] = stamp(panelWatchLog.at)
	out["lastWatchReason"] = panelWatchLog.reason
	out["lastWatchResult"] = string(panelWatchLog.verdict)
	out["results"] = verdicts
	return out
}

// longStandbyVerdict hears how a watch ended: a clock that stayed stuck
// stops the long looks until the next standby.
func longStandbyVerdict(v darkVerdict) {
	noteWatchEnded(v)
	if v == darkLeft || v == darkStuck {
		longStandby.block()
	}
}
