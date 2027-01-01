package main

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The field-test flag makes exactly one guard check act, and is gone before
// the restart it causes, so it can never restart a speaker twice.
func TestMemGuardTestFlagIsOneShot(t *testing.T) {
	flag := filepath.Join(t.TempDir(), "memguard-test")
	old := memGuardTestFlag
	memGuardTestFlag = flag
	t.Cleanup(func() { memGuardTestFlag = old })
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	if consumeMemGuardTestFlag(logger) {
		t.Fatal("no flag file, yet the guard was told to act")
	}
	if err := os.WriteFile(flag, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if !consumeMemGuardTestFlag(logger) {
		t.Fatal("the flag file was not seen")
	}
	if _, err := os.Stat(flag); !os.IsNotExist(err) {
		t.Fatal("the flag file is still there after the guard acted on it")
	}
	if consumeMemGuardTestFlag(logger) {
		t.Fatal("the flag acted twice")
	}
}

const guardLowKB = memGuardThresholdKB - 200

// The times of #3016: music until 10:51:07, a check at 10:50:32 that saw it,
// the key pressed at 10:51:00 read at 10:51:28, the check at 10:51:32.
func TestMemGuardWaitsInTheGapOf3016(t *testing.T) {
	at := func(m, s int) time.Time { return time.Date(2027, 1, 1, 10, m, s, 0, time.UTC) }
	for _, tt := range []struct {
		name string
		key  time.Time
	}{
		{"the key was read in time", at(51, 28)},
		{"the key has not been read yet", at(49, 8)},
		{"no key at all", time.Time{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var g memGuardUse
			g.notePlaying(true, at(50, 32))
			g.notePlaying(false, at(51, 32))
			if !g.hold(5836, g.lastUse(tt.key), at(51, 32)) {
				t.Error("the guard restarted the speaker in a short gap in the music")
			}
		})
	}
	// A key read half a minute late is still in the quiet time a check later.
	var g memGuardUse
	if !g.hold(5836, g.lastUse(at(51, 28)), at(52, 32)) {
		t.Error("the wait ended a check after the key")
	}
}

func TestMemGuardWaitHasItsLimits(t *testing.T) {
	t0 := time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC)
	var g memGuardUse
	if g.hold(guardLowKB, time.Time{}, t0) {
		t.Error("nobody ever used the speaker, yet the guard waited")
	}
	if g.hold(memGuardCriticalKB, t0.Add(-4*time.Second), t0) {
		t.Error("the guard waited at the critical floor")
	}
	if g.hold(guardLowKB, t0, t0.Add(memGuardUserQuiet)) {
		t.Error("the guard still waited after the quiet time")
	}

	// Somebody who never stops pressing keys gets the bounded time and no
	// more, also when the memory swings over the threshold now and then.
	g = memGuardUse{}
	held := time.Duration(0)
	for at := time.Duration(0); at < time.Hour; at += time.Minute {
		if at == 2*time.Minute || at == 3*time.Minute {
			g.noteCalm()
			continue
		}
		if !g.hold(guardLowKB, t0.Add(at-time.Second), t0.Add(at)) {
			break
		}
		held = at
	}
	if held >= memGuardUserHoldMax || held < memGuardUserHoldMax-time.Minute {
		t.Errorf("held for %v with a key every minute, want just under %v", held, memGuardUserHoldMax)
	}
	later := t0.Add(2 * time.Hour)
	if g.hold(guardLowKB, later.Add(-time.Second), later) {
		t.Error("the wait was renewed without calm checks in between")
	}
	for range memGuardCalmChecks {
		g.noteCalm()
	}
	if !g.hold(guardLowKB, later.Add(-time.Second), later) {
		t.Error("the next wait did not get its time again")
	}
}
