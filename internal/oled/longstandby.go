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
// used the speaker again. And an agent that starts while the speaker sleeps
// may hear nothing at all. So half an hour after a reported wake, and half an
// hour after the start when nothing was reported, the speaker is asked once.
// An unanswered question is asked again, wakeAskTries times in all.

import (
	"context"
	"sync"
	"time"
)

// longStandbyEvery is how often the panel is looked at in a long standby.
const longStandbyEvery = 30 * time.Minute

const (
	// wakeAskLimit bounds one question to the speaker, wakeAskTries how often
	// it is asked without getting an answer, wakeAskAgain the pause between.
	wakeAskLimit = 30 * time.Second
	wakeAskTries = 3
	wakeAskAgain = 10 * time.Minute
	// longStandbyHolds is how many looks in a row may find the clock stuck and
	// wait with the next step.
	longStandbyHolds = 4
)

// longStandbyState decides when the next look is due.
type longStandbyState struct {
	mu sync.Mutex
	// inStandby is the agent's word on the speaker's state.
	inStandby bool
	// last is the last look, or when the standby began (zero: unknown, the
	// first minute line starts the count).
	last time.Time
	// reported is set once the agent has heard anything about the speaker's
	// state, or has begun to wait half an hour for it.
	reported bool
	// askDue: the speaker still has to be asked whether it really is awake,
	// at askAt at the earliest. asks counts the questions since the last
	// report, asked says how the last one ended, for the bundle.
	askDue bool
	askAt  time.Time
	asks   int
	asked  string
	// gen moves on with every report, so an answer can tell it came late.
	gen uint64
	// held counts the looks in a row that found the clock stuck and had to
	// wait with the next step (an alarm, an update).
	held int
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
	switch {
	case on:
		s.askDue = false
	case s.inStandby || !s.reported:
		s.askDue, s.askAt, s.asks = true, now.Add(longStandbyEvery), 0
	}
	s.inStandby = on
	s.reported = true
	s.gen++
}

// doubtWake reports that the speaker should be asked now whether it really is
// awake. gen goes back with the answer.
func (s *longStandbyState) doubtWake(now time.Time) (gen uint64, ask bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.reported && !s.inStandby {
		s.reported = true
		s.askDue, s.askAt, s.asks = true, now.Add(longStandbyEvery), 0
	}
	if !s.askDue || now.Before(s.askAt) {
		return 0, false
	}
	s.askDue = false
	s.asks++
	return s.gen, true
}

// answer takes the speaker's answer to the question of gen. A speaker that
// sleeps gets its looks back; a clock that could not be brought back before
// stays left alone, it is still the same standby. Without an answer the
// speaker is asked again later, up to wakeAskTries times. Something newer that
// was reported meanwhile wins; when that was the same wake once more, which
// plans no question of its own, the speaker is asked again half an hour later.
// Reports how many questions are left.
func (s *longStandbyState) answer(gen uint64, asleep bool, err error, now time.Time) (left int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if gen != s.gen {
		s.asked = "overtaken by a newer report"
		if !s.inStandby && !s.askDue {
			s.askDue, s.askAt = true, now.Add(longStandbyEvery)
		}
		return 0
	}
	switch {
	case err != nil:
		s.asked = "no answer"
		left = wakeAskTries - s.asks
		if left > 0 {
			s.askDue, s.askAt = true, now.Add(wakeAskAgain)
		}
	case asleep:
		s.asked = "in standby, the looks go on"
		s.inStandby = true
		s.last = now
	default:
		s.asked = "no standby clock expected"
	}
	return left
}

// heldBack counts a look that had to wait with the next step. After
// longStandbyHolds in a row it stops the looks like a stuck clock does, so a
// reason that never ends cannot nudge the speaker all night.
func (s *longStandbyState) heldBack() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.held++
	if s.held >= longStandbyHolds {
		s.blocked = true
	}
}

func (s *longStandbyState) clearHeld() {
	s.mu.Lock()
	s.held = 0
	s.mu.Unlock()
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
func NotePanelStandby(on bool) {
	if on && darkWatchLive.Load() == 0 {
		// Not while a watch runs: its own nudge comes back as a standby, and
		// would keep the count of held looks from ever adding up.
		longStandby.clearHeld()
	}
	longStandby.note(on, time.Now())
}

// StandbyMinute is called about once a minute while the firmware logs. In a
// long standby it starts a look at the panel every longStandbyEvery. Returns
// at once.
func StandbyMinute(at time.Time) {
	hooks := currentDarkHooks()
	if hooks.ClockExpected == nil || panelHeldBySTR() || darkWatchLive.Load() != 0 {
		return
	}
	if gen, ask := longStandby.doubtWake(at); ask {
		go func() {
			if panelSupported() {
				confirmWake(&longStandby, hooks, gen, time.Now)
			}
		}()
		return
	}
	if !longStandby.due(at) {
		return
	}
	startDarkWatch("standby, long", true, longStandbyVerdict)
}

// confirmWake asks a speaker that was reported awake, or said nothing since the
// agent started, whether its standby clock should be showing. If so it sleeps,
// and the looks go on.
func confirmWake(s *longStandbyState, hooks DarkPanelHooks, gen uint64, clock func() time.Time) {
	ctx, cancel := context.WithTimeout(context.Background(), wakeAskLimit)
	defer cancel()
	asleep, err := hooks.ClockExpected(ctx)
	left := s.answer(gen, asleep, err, clock())
	switch {
	case err != nil:
		noticeLogger().Warn("display: the speaker did not say whether it is in standby, so its standby clock is not looked at for now",
			"err", err, "questionsLeft", left)
	case asleep:
		noticeLogger().Info("display: the speaker is in standby although it was reported awake or said nothing, its standby clock is looked at again")
	}
}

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
		"heldInARow":     longStandby.held,
		"wakeQuestions":  longStandby.asks,
		"wakeAnswer":     longStandby.asked,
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
// stops the long looks until the next standby. One that only had to wait (an
// alarm, an update) is looked at again with the next long look.
func longStandbyVerdict(v darkVerdict) {
	noteWatchEnded(v)
	switch v {
	case darkLeft, darkStuck:
		longStandby.block()
	case darkHeld:
		longStandby.heldBack()
	case darkPainted, darkRecovered:
		longStandby.clearHeld()
	}
}
