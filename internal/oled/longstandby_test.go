package oled

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestLongStandbyLooksEveryHalfHourWhileInStandby(t *testing.T) {
	var s longStandbyState
	t0 := time.Date(2026, 11, 12, 22, 4, 0, 0, time.UTC)

	if s.due(t0.Add(2 * time.Hour)) {
		t.Fatal("a look before any standby")
	}
	s.note(true, t0)
	for m := 1; m < 30; m++ {
		if s.due(t0.Add(time.Duration(m) * time.Minute)) {
			t.Fatalf("a look %d min into the standby, want none before 30", m)
		}
	}
	if !s.due(t0.Add(30 * time.Minute)) {
		t.Fatal("no look 30 min into the standby")
	}
	if s.due(t0.Add(31 * time.Minute)) {
		t.Fatal("a second look one minute after the first")
	}
	if !s.due(t0.Add(60 * time.Minute)) {
		t.Fatal("no look an hour into the standby")
	}
}

// The bus frame and the syslog line of one power-off both report it; the
// second must not push the next look back.
func TestLongStandbyRepeatedStandbyKeepsTheCount(t *testing.T) {
	var s longStandbyState
	t0 := time.Date(2026, 11, 12, 22, 4, 0, 0, time.UTC)
	s.note(true, t0)
	s.note(true, t0.Add(20*time.Minute))
	if !s.due(t0.Add(30 * time.Minute)) {
		t.Fatal("a repeated standby report restarted the count")
	}
}

func TestLongStandbyStopsOnWake(t *testing.T) {
	var s longStandbyState
	t0 := time.Date(2026, 11, 12, 22, 4, 0, 0, time.UTC)
	s.note(true, t0)
	s.note(false, t0.Add(10*time.Minute))
	if s.due(t0.Add(45 * time.Minute)) {
		t.Fatal("a look on a speaker that is awake")
	}
	// A new standby counts from its own start.
	s.note(true, t0.Add(50*time.Minute))
	if s.due(t0.Add(70 * time.Minute)) {
		t.Fatal("a look 20 min into the new standby")
	}
	if !s.due(t0.Add(80 * time.Minute)) {
		t.Fatal("no look 30 min into the new standby")
	}
}

// An agent that starts while the speaker is already in standby, with no
// standby time to count from, takes the first minute line as the start.
func TestLongStandbyUnknownStartCountsFromFirstMinute(t *testing.T) {
	s := longStandbyState{inStandby: true}
	t0 := time.Date(2026, 11, 13, 1, 0, 0, 0, time.UTC)
	if s.due(t0) {
		t.Fatal("a look on the very first minute line")
	}
	if s.due(t0.Add(29 * time.Minute)) {
		t.Fatal("a look before 30 min")
	}
	if !s.due(t0.Add(30 * time.Minute)) {
		t.Fatal("no look 30 min after the first minute line")
	}
}

// A clock the watch could not bring back stops the looks until the next
// standby: the nudge is a standby sent to the speaker, and sending one every
// half hour all night would keep it out of deep standby.
func TestLongStandbyStuckVerdictBlocksUntilNextStandby(t *testing.T) {
	resetLongStandby()
	t.Cleanup(resetLongStandby)

	t0 := time.Date(2026, 11, 12, 22, 4, 0, 0, time.UTC)
	longStandby.note(true, t0)
	if !longStandby.due(t0.Add(30 * time.Minute)) {
		t.Fatal("no first look")
	}
	for _, v := range []darkVerdict{darkPainted, darkRecovered, darkNotClock, darkSuperseded, darkUnreadable} {
		longStandbyVerdict(v)
		if longStandby.blocked {
			t.Fatalf("verdict %q blocked the looks", v)
		}
	}
	longStandbyVerdict(darkStuck)
	if longStandby.due(t0.Add(2 * time.Hour)) {
		t.Fatal("a look after the clock was found stuck")
	}
	longStandby.note(false, t0.Add(9*time.Hour))
	longStandby.note(true, t0.Add(9*time.Hour+time.Minute))
	if !longStandby.due(t0.Add(9*time.Hour + 31*time.Minute)) {
		t.Fatal("the next standby did not clear the block")
	}

	longStandbyVerdict(darkLeft)
	if !longStandby.blocked {
		t.Fatal("a stuck clock with no nudge sent did not block")
	}
}

// resetLongStandby puts the package state back to a fresh agent's.
func resetLongStandby() {
	longStandby.mu.Lock()
	defer longStandby.mu.Unlock()
	longStandby.inStandby = false
	longStandby.last = time.Time{}
	longStandby.blocked = false
	longStandby.reported, longStandby.askDue = false, false
	longStandby.askAt, longStandby.asks, longStandby.asked = time.Time{}, 0, ""
	longStandby.held = 0
}

// minutes returns moments counted in minutes from a fixed start.
func minutes() func(int) time.Time {
	t0 := time.Date(2026, 12, 29, 12, 59, 4, 0, time.UTC)
	return func(m int) time.Time { return t0.Add(time.Duration(m) * time.Minute) }
}

func wantAsk(t *testing.T, s *longStandbyState, now time.Time, want bool, what string) uint64 {
	t.Helper()
	gen, ask := s.doubtWake(now)
	if ask != want {
		t.Fatalf("%s: asked = %v, want %v", what, ask, want)
	}
	return gen
}

// The standby the nudge sends makes the speaker log a wake although it stays
// asleep. Half an hour later the speaker is asked, once, and the looks go on.
func TestLongStandbyAsksOnceAfterAReportedWake(t *testing.T) {
	var s longStandbyState
	at := minutes()
	s.note(true, at(0))
	wantAsk(t, &s, at(0), false, "no wake reported")
	s.note(false, at(1))
	wantAsk(t, &s, at(30), false, "29 min after the wake")
	s.note(false, at(30)) // the same wake, reported again
	gen := wantAsk(t, &s, at(31), true, "30 min after the wake")
	wantAsk(t, &s, at(90), false, "a second time for one wake")
	s.answer(gen, true, nil, at(31))
	if s.due(at(60)) || !s.due(at(61)) {
		t.Fatal("the looks must go on 30 min after the speaker said it sleeps")
	}
}

// An agent that starts on a sleeping speaker may never hear a standby frame.
func TestLongStandbyAsksWhenNothingWasReported(t *testing.T) {
	var s longStandbyState
	at := minutes()
	wantAsk(t, &s, at(0), false, "right at the start")
	wantAsk(t, &s, at(29), false, "29 min after the start")
	gen := wantAsk(t, &s, at(30), true, "30 min after the start")
	s.answer(gen, true, nil, at(30))
	if !s.due(at(60)) {
		t.Fatal("no look at a speaker that was asleep when the agent started")
	}

	// A standby reported in time leaves nothing to ask.
	s = longStandbyState{}
	wantAsk(t, &s, at(0), false, "right at the start")
	s.note(true, at(1))
	wantAsk(t, &s, at(40), false, "after a reported standby")
}

// One failed answer must not end the looks for the whole standby, and a
// speaker that never answers must not be asked for ever.
func TestConfirmWakeAsksAgainAfterAnError(t *testing.T) {
	var s longStandbyState
	asks := 0
	err := errors.New("timeout")
	hooks := DarkPanelHooks{ClockExpected: func(context.Context) (bool, error) { asks++; return err == nil, err }}
	now := minutes()(0)
	clock := func() time.Time { return now }
	s.note(true, now.Add(-2*time.Hour))
	s.note(false, now.Add(-time.Hour))

	for i := 1; i <= wakeAskTries; i++ {
		confirmWake(&s, hooks, wantAsk(t, &s, now, true, "question"), clock)
		if s.asked != "no answer" || s.inStandby {
			t.Fatalf("after failed answer %d: asked=%q inStandby=%v", i, s.asked, s.inStandby)
		}
		wantAsk(t, &s, now.Add(wakeAskAgain-time.Minute), false, "too soon after a failed answer")
		now = now.Add(wakeAskAgain)
	}
	wantAsk(t, &s, now.Add(24*time.Hour), false, "after the last try")
	if asks != wakeAskTries {
		t.Fatalf("asked %d times, want %d", asks, wakeAskTries)
	}

	// The next wake starts afresh, and the speaker answers this time.
	err = nil
	s.note(true, now)
	s.note(false, now)
	now = now.Add(longStandbyEvery)
	confirmWake(&s, hooks, wantAsk(t, &s, now, true, "after the next wake"), clock)
	if !s.inStandby || !s.last.Equal(now) || s.asked != "in standby, the looks go on" {
		t.Fatalf("after a good answer: inStandby=%v last=%v asked=%q", s.inStandby, s.last, s.asked)
	}
}

func TestConfirmWakeOnASpeakerThatIsAwake(t *testing.T) {
	var s longStandbyState
	at := minutes()
	s.note(true, at(0))
	s.note(false, at(1))
	hooks := DarkPanelHooks{ClockExpected: func(context.Context) (bool, error) { return false, nil }}
	confirmWake(&s, hooks, wantAsk(t, &s, at(31), true, "after the wake"), func() time.Time { return at(31) })
	if s.inStandby || s.askDue || s.asked != "no standby clock expected" {
		t.Fatalf("state after the answer: %+v", s.asked)
	}
}

func TestLongStandbyAnswerGivesWayToNewerReports(t *testing.T) {
	at := minutes()
	var s longStandbyState
	s.note(true, at(0))
	s.note(false, at(1))
	gen := wantAsk(t, &s, at(31), true, "after the wake")
	// switched off and on again while the speaker was being asked
	s.note(true, at(32))
	s.note(false, at(33))
	s.answer(gen, true, nil, at(34))
	if s.inStandby || !s.askDue {
		t.Fatal("an old answer overrode a newer wake")
	}

	// A clock that could not be brought back stays left alone: it is still
	// the same standby, and another nudge would only repeat the failure.
	s = longStandbyState{}
	s.note(true, at(0))
	s.note(false, at(1))
	s.block()
	s.answer(wantAsk(t, &s, at(31), true, "after the wake"), true, nil, at(31))
	if s.due(at(120)) {
		t.Fatal("a look after the clock was found stuck in this standby")
	}
}

// A wake reported once more while the speaker is being asked plans no question
// of its own, so the overtaken answer has to, or no look follows until somebody
// uses the speaker (#841).
func TestLongStandbyOvertakenAnswerAsksAgain(t *testing.T) {
	at := minutes()
	var s longStandbyState
	s.note(true, at(0))
	s.note(false, at(1))
	gen := wantAsk(t, &s, at(31), true, "after the wake")
	s.note(false, at(32))
	s.answer(gen, true, nil, at(32))
	if s.inStandby {
		t.Fatal("an overtaken answer was taken")
	}
	wantAsk(t, &s, at(61), false, "29 min after the overtaken answer")
	gen = wantAsk(t, &s, at(62), true, "30 min after the overtaken answer")
	s.answer(gen, true, nil, at(62))
	if !s.due(at(92)) {
		t.Fatal("the looks did not go on")
	}

	// A standby reported meanwhile needs no question.
	s = longStandbyState{}
	s.note(true, at(0))
	s.note(false, at(1))
	gen = wantAsk(t, &s, at(31), true, "after the wake")
	s.note(true, at(32))
	s.answer(gen, false, nil, at(32))
	wantAsk(t, &s, at(90), false, "in a reported standby")
}

// A stuck clock that only had to wait (an alarm, an update) is looked at again
// half an hour later, but not for ever.
func TestLongStandbyHeldLooksAgainBounded(t *testing.T) {
	resetLongStandby()
	t.Cleanup(resetLongStandby)
	at := minutes()
	longStandby.note(true, at(0))
	for i := 1; i <= longStandbyHolds; i++ {
		if !longStandby.due(at(30 * i)) {
			t.Fatalf("no look %d after a step that had to wait", i)
		}
		longStandbyVerdict(darkHeld)
	}
	if longStandby.due(at(600)) {
		t.Fatal("looks went on for ever")
	}
	// A standby reported while a watch runs is its own nudge coming back.
	darkWatchLive.Store(1)
	NotePanelStandby(false)
	NotePanelStandby(true)
	darkWatchLive.Store(0)
	if longStandby.held != longStandbyHolds {
		t.Fatal("the nudge's own standby cleared the count")
	}
	NotePanelStandby(false)
	NotePanelStandby(true)
	if longStandby.held != 0 || longStandby.blocked {
		t.Fatal("the next switch-off must start afresh")
	}
	longStandbyVerdict(darkHeld)
	longStandbyVerdict(darkPainted)
	if longStandby.held != 0 || longStandby.blocked {
		t.Fatal("a drawn clock must clear the count")
	}
}

// The bundle has to tell "looked, all well" from "never looked" (#841).
func TestPanelWatchSnapshotCountsTheLooks(t *testing.T) {
	reset := func() {
		resetLongStandby()
		panelWatchLog.mu.Lock()
		defer panelWatchLog.mu.Unlock()
		panelWatchLog.watches, panelWatchLog.verdicts = 0, nil
		panelWatchLog.at, panelWatchLog.reason, panelWatchLog.verdict = time.Time{}, "", ""
	}
	reset()
	t.Cleanup(reset)
	if got := PanelWatchSnapshot(); got["watches"] != 0 || got["lastWatchAt"] != "" {
		t.Fatalf("fresh snapshot = %v", got)
	}
	noteWatchStarted("standby, long", time.Date(2027, 1, 1, 3, 30, 0, 0, time.UTC))
	longStandbyVerdict(darkPainted)
	got := PanelWatchSnapshot()
	if got["watches"] != 1 || got["lastWatchResult"] != string(darkPainted) ||
		got["lastWatchAt"] != "2027-01-01T03:30:00Z" || got["results"].(map[string]int)["painted"] != 1 {
		t.Fatalf("snapshot after one look = %v", got)
	}
}
