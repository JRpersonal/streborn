package spotify

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const dealerFailLine = `time="2026-12-06T13:55:25+01:00" level=error msg="failed connecting to dealer" error="failed to WebSocket dial: context deadline exceeded"`

// sessionLostManager is a Manager with a saved login, a live engine run and a
// fake restart that counts. The engine API is not listening, so the session
// reads as gone.
func sessionLostManager(t *testing.T, withLogin bool) (*Manager, *atomic.Int64) {
	t.Helper()
	old := sessionLostRestartDelay
	sessionLostRestartDelay = 20 * time.Millisecond
	t.Cleanup(func() { sessionLostRestartDelay = old })
	m := usableCredManager(t)
	if withLogin {
		writeJSON(t, filepath.Join(m.configDir, "state.json"),
			map[string]any{"credentials": storedCredential{Username: "user-id-here", Data: []byte("blob")}})
	}
	var restarts atomic.Int64
	m.mu.Lock()
	m.runCancel = context.CancelFunc(func() { restarts.Add(1) })
	m.engineRun = 1
	m.engineStartedAt = time.Now()
	m.mu.Unlock()
	return m, &restarts
}

// waitHealSettled waits until no heal is pending any more.
func waitHealSettled(t *testing.T, m *Manager) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		m.mu.Lock()
		pending := m.sessionLostPending
		m.mu.Unlock()
		if !pending {
			time.Sleep(20 * time.Millisecond)
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the scheduled heal never ran")
}

// #2300: the first dealer connect after a login failed, the engine closed its
// session and waited 96 minutes for a phone tap. The line must restart it
// once, a moment later, and a second line while that restart is pending must
// not add another.
func TestDealerFailureRestartsTheEngineOnce(t *testing.T) {
	m, restarts := sessionLostManager(t, true)
	m.noteLibrespotLine(dealerFailLine)
	m.noteLibrespotLine(dealerFailLine)
	if got := restarts.Load(); got != 0 {
		t.Fatalf("restarted at once, want a short delay first (got %d)", got)
	}
	waitHealSettled(t, m)
	if got := restarts.Load(); got != 1 {
		t.Fatalf("want exactly one restart, got %d", got)
	}
}

// Heals back to back back off, so a dealer that stays unreachable does not
// put the engine into a restart loop; once the gap has passed it heals again.
func TestDealerFailureHealIsRateLimited(t *testing.T) {
	m, restarts := sessionLostManager(t, true)
	m.noteLibrespotLine(dealerFailLine)
	waitHealSettled(t, m)
	if got := restarts.Load(); got != 1 {
		t.Fatalf("first heal: want 1 restart, got %d", got)
	}
	// The restarted engine fails the same way at once: inside the gap.
	m.noteLibrespotLine(dealerFailLine)
	time.Sleep(80 * time.Millisecond)
	if got := restarts.Load(); got != 1 {
		t.Fatalf("a second failure inside the backoff restarted again (%d restarts)", got)
	}
	// After the gap the next failure heals again, and the streak grows.
	m.mu.Lock()
	m.sessionLostHealAt = time.Now().Add(-sessionLostFirstGap - time.Second)
	m.mu.Unlock()
	m.noteLibrespotLine(dealerFailLine)
	waitHealSettled(t, m)
	if got := restarts.Load(); got != 2 {
		t.Fatalf("after the gap: want 2 restarts, got %d", got)
	}
	m.mu.Lock()
	streak := m.sessionLostHealStreak
	m.mu.Unlock()
	if streak != 2 {
		t.Fatalf("streak = %d, want 2", streak)
	}
}

func TestSessionLostGapBacksOff(t *testing.T) {
	want := []time.Duration{0, time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 15 * time.Minute, 15 * time.Minute}
	for streak, w := range want {
		if got := sessionLostGap(streak); got != w {
			t.Errorf("sessionLostGap(%d) = %v, want %v", streak, got, w)
		}
	}
}

// Without a saved login a restart has nothing to log in with: the engine waits
// for a tap, as before.
func TestDealerFailureWithoutLoginDoesNotRestart(t *testing.T) {
	m, restarts := sessionLostManager(t, false)
	m.noteLibrespotLine(dealerFailLine)
	time.Sleep(80 * time.Millisecond)
	if got := restarts.Load(); got != 0 {
		t.Fatalf("restarted an engine with no login, got %d", got)
	}
}

// An engine that was replaced between the line and the heal (a key press, the
// supervise loop) is a fresh one and is left alone.
func TestDealerFailureHealSkipsAReplacedEngine(t *testing.T) {
	m, restarts := sessionLostManager(t, true)
	m.noteLibrespotLine(dealerFailLine)
	m.mu.Lock()
	m.engineRun++
	m.engineStartedAt = time.Now()
	m.mu.Unlock()
	waitHealSettled(t, m)
	if got := restarts.Load(); got != 0 {
		t.Fatalf("restarted an engine that was already replaced, got %d", got)
	}
}

// A session that came back by itself (somebody picked the speaker in the
// Spotify app) is not cut off.
func TestDealerFailureHealSkipsALiveSession(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/status" {
			_, _ = w.Write([]byte(`{"username":"user-id-here"}`))
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()
	m, restarts := sessionLostManager(t, true)
	m.apiAddr = strings.TrimPrefix(ts.URL, "http://")
	m.noteLibrespotLine(dealerFailLine)
	waitHealSettled(t, m)
	if got := restarts.Load(); got != 0 {
		t.Fatalf("restarted an engine with a live session, got %d", got)
	}
}
