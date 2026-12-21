package main

import (
	"fmt"
	"log/slog"
	"os"
	"strings"
	"testing"
)

// A second launch that the single-instance lock turns away must not touch the
// log files. It used to rotate them before the lock was even checked, so every
// double click on an already open app pushed a real session out of the kept
// five and moved the running session's file from under it (#2694).

// newTestSessionLog is newFileLogger without the stderr side effects: the test
// process's own stderr must never be redirected into a temp file.
func newTestSessionLog(t *testing.T) (*slog.Logger, *sessionLog) {
	t.Helper()
	s := newSessionLog(false, nil)
	t.Cleanup(func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.file != nil {
			_ = s.file.Close()
		}
	})
	return slog.New(slog.NewTextHandler(s, nil)), s
}

func TestASecondLaunchTurnedAwayDoesNotRotateTheLogs(t *testing.T) {
	p := withTempLogDir(t)
	writeLog(t, p, "session-1 the one that matters")
	if err := os.WriteFile(p+".1", []byte("session-0"), 0o644); err != nil {
		t.Fatal(err)
	}

	// The second launch builds its logger and logs, then the lock turns it
	// away inside wails.Run: startup, and with it claim, never runs.
	logger, _ := newTestSessionLog(t)
	logger.Info("second launch starting")

	if got := readOrEmpty(p); got != "session-1 the one that matters" {
		t.Errorf("the live log changed under a turned-away launch: %q", got)
	}
	if got := readOrEmpty(p + ".1"); got != "session-0" {
		t.Errorf("the kept sessions moved for a turned-away launch: .1 = %q", got)
	}
	if _, err := os.Stat(p + ".2"); err == nil {
		t.Error("a turned-away launch pushed the ring along")
	}
}

func TestTheLaunchThatWinsTheLockRotatesOnceAndKeepsItsEarlyLines(t *testing.T) {
	p := withTempLogDir(t)
	writeLog(t, p, "previous session")

	logger, s := newTestSessionLog(t)
	logger.Info("early line before the lock")

	// Nothing on disk yet: the lock has not been decided.
	if got := readOrEmpty(p); got != "previous session" {
		t.Fatalf("str.log was touched before the lock was won: %q", got)
	}

	f := s.claim()
	if f == nil {
		t.Fatal("claim could not open the log")
	}
	logger.Info("late line after the lock")
	if again := s.claim(); again != f {
		t.Error("a second claim opened a different file")
	}
	logger.Info("after the second claim")

	if got := readOrEmpty(p + ".1"); got != "previous session" {
		t.Errorf(".1 = %q, want the previous session", got)
	}
	if _, err := os.Stat(p + ".2"); err == nil {
		t.Error("the winner rotated more than once")
	}
	live := readOrEmpty(p)
	early := strings.Index(live, "early line before the lock")
	late := strings.Index(live, "late line after the lock")
	if early < 0 || late < 0 || early > late {
		t.Errorf("str.log does not hold the early then the late line:\n%s", live)
	}
	if !strings.Contains(live, "after the second claim") {
		t.Errorf("logging stopped after a repeated claim:\n%s", live)
	}
}

func TestATurnedAwayLaunchLeavesTheRunningSessionAlone(t *testing.T) {
	p := withTempLogDir(t)
	writeLog(t, p, "previous session")

	running, s := newTestSessionLog(t)
	s.claim()
	running.Info("running session line 1")

	// Double click on the open app: a whole second process's logger lives and
	// dies without claiming.
	second, _ := newTestSessionLog(t)
	second.Info("second launch")

	running.Info("running session line 2")

	live := readOrEmpty(p)
	if !strings.Contains(live, "running session line 1") || !strings.Contains(live, "running session line 2") {
		t.Errorf("the running session's log was split or moved:\n%s", live)
	}
	if strings.Contains(live, "second launch") {
		t.Errorf("the turned-away launch wrote into the running session's log:\n%s", live)
	}
	if got := readOrEmpty(p + ".1"); got != "previous session" {
		t.Errorf(".1 = %q, want the previous session", got)
	}
	if got := len(PreviousLogPaths()); got != 1 {
		t.Errorf("kept %d sessions, want 1", got)
	}
}

func TestStartupLinesHeldBeforeTheLockAreBounded(t *testing.T) {
	p := withTempLogDir(t)
	_, s := newTestSessionLog(t)
	line := []byte(strings.Repeat("x", 1023) + "\n")
	for i := 0; i < maxPendingLogBytes/len(line)+10; i++ {
		_, _ = s.Write(line)
	}
	if s.pending.Len() > maxPendingLogBytes {
		t.Fatalf("held %d bytes, cap is %d", s.pending.Len(), maxPendingLogBytes)
	}
	s.claim()
	if live := readOrEmpty(p); !strings.Contains(live, fmt.Sprintf("count=%d", 10)) {
		t.Errorf("the dropped lines are not accounted for:\n%s", live[max(0, len(live)-300):])
	}
}

func TestACrashBeforeTheLockKeepsTheHeldLines(t *testing.T) {
	p := withTempLogDir(t)
	writeLog(t, p, "previous session\n")
	logger, s := newTestSessionLog(t)
	prev := pendingSessionLog
	pendingSessionLog = s
	t.Cleanup(func() { pendingSessionLog = prev })

	logger.Info("line before the crash")
	logCrash("test", "boom")

	live := readOrEmpty(p)
	if !strings.Contains(live, "line before the crash") || !strings.Contains(live, "PANIC") {
		t.Errorf("the crash record lost the held lines:\n%s", live)
	}
	if _, err := os.Stat(p + ".1"); err == nil {
		t.Error("the crash path rotated the logs")
	}
}
