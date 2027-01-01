package oled

import (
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
	longStandby.wokeAt = time.Time{}
	longStandby.askDue = false
}

// The standby the nudge sends makes the speaker log a wake although it stays
// asleep. Half an hour later the speaker is asked, once, and the looks go on.
func TestLongStandbyAsksOnceAfterAReportedWake(t *testing.T) {
	var s longStandbyState
	t0 := time.Date(2026, 12, 29, 12, 59, 4, 0, time.UTC)
	at := func(min int) time.Time { return t0.Add(time.Duration(min) * time.Minute) }

	if s.doubtWake(at(0)) {
		t.Fatal("asked with no wake reported")
	}
	s.note(true, at(0))
	s.note(false, at(1))
	if s.doubtWake(at(30)) {
		t.Fatal("asked 29 min after the wake")
	}
	s.note(false, at(30)) // the same wake, reported again
	if !s.doubtWake(at(31)) {
		t.Fatal("not asked 30 min after the wake")
	}
	if s.doubtWake(at(90)) {
		t.Fatal("asked twice for one wake")
	}
	s.stillAsleep(at(31), at(31))
	if s.due(at(60)) || !s.due(at(61)) {
		t.Fatal("the looks must go on 30 min after the speaker said it sleeps")
	}
}

func TestLongStandbyStillAsleepGivesWayToNewerReports(t *testing.T) {
	t0 := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	later := func(min int) time.Time { return t0.Add(time.Duration(min) * time.Minute) }

	var s longStandbyState
	s.note(true, t0)
	s.note(false, later(1))
	s.doubtWake(later(31))
	// switched off and on again while the speaker was being asked
	s.note(true, later(32))
	s.note(false, later(33))
	s.stillAsleep(later(31), later(34))
	if s.inStandby {
		t.Fatal("an old answer overrode a newer wake")
	}

	// A clock that could not be brought back stays left alone: it is still
	// the same standby, and another nudge would only repeat the failure.
	s = longStandbyState{}
	s.note(true, t0)
	s.note(false, later(1))
	s.block()
	s.doubtWake(later(31))
	s.stillAsleep(later(31), later(31))
	if s.due(later(120)) {
		t.Fatal("a look after the clock was found stuck in this standby")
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
