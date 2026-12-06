package spotify

import (
	"context"
	"errors"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// oneRestartManager is a Manager with a saved login for user-id-here, a
// stored copy of it, no live session (nothing listens on the engine API) and
// a restart that counts.
func oneRestartManager(t *testing.T) (*Manager, *atomic.Int64) {
	t.Helper()
	m := usableCredManager(t)
	login := storedCredential{Username: "user-id-here", Data: []byte("blob")}
	writeJSON(t, filepath.Join(m.configDir, "state.json"), map[string]any{"credentials": login})
	writeJSON(t, filepath.Join(m.credStore, "user-id-here.json"), login)
	var restarts atomic.Int64
	m.mu.Lock()
	m.runCancel = context.CancelFunc(func() { restarts.Add(1) })
	m.mu.Unlock()
	return m, &restarts
}

// #2300: the engine had no session, so the recall read the active account as
// "" and swapped the saved login for itself, restarting the engine for
// nothing. The saved login already being the key's account is no switch.
func TestNoAccountSwitchWhenTheSavedLoginIsAlreadyTheKeysAccount(t *testing.T) {
	m, restarts := oneRestartManager(t)
	switched, err := m.switchAccountFrom(context.Background(), "", "user-id-here")
	if switched || err != nil {
		t.Fatalf("switchAccountFrom = (%v, %v), want (false, nil)", switched, err)
	}
	if got := restarts.Load(); got != 0 {
		t.Fatalf("the engine was restarted %d times for a switch to the login it already has", got)
	}
}

// A different saved login still switches, with its restart.
func TestAccountSwitchStillRestartsForAnotherAccount(t *testing.T) {
	m, restarts := oneRestartManager(t)
	writeJSON(t, filepath.Join(m.credStore, "other-user.json"), storedCredential{Username: "other-user", Data: []byte("other")})
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	switched, _ := m.switchAccountFrom(ctx, "", "other-user")
	if !switched {
		t.Fatal("a switch to another account did not happen")
	}
	if got := restarts.Load(); got != 1 {
		t.Fatalf("want one restart for the switch, got %d", got)
	}
}

// ensureSession must not restart an engine that was started for this press
// (or just before it): it waits for that one to log in. An engine that has
// run for long, or has exited, is restarted as before.
func TestEnsureSessionRestartsOnlyAnEngineThatIsNotFresh(t *testing.T) {
	cases := []struct {
		name         string
		startedAgo   time.Duration
		exited       bool
		wantRestarts int64
	}{
		{"started for this press", 2 * time.Second, false, 0},
		{"started just before the press", ensureSessionWait - time.Second, false, 0},
		{"running for an hour", time.Hour, false, 1},
		{"started recently but exited", 2 * time.Second, true, 1},
		{"never started", 0, false, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m, restarts := oneRestartManager(t)
			now := time.Now()
			m.mu.Lock()
			if tc.startedAgo > 0 {
				m.engineStartedAt = now.Add(-tc.startedAgo)
				if tc.exited {
					m.engineExitedAt = now.Add(-time.Second)
				}
			}
			m.mu.Unlock()
			ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
			defer cancel()
			if err := m.ensureSessionSince(ctx, now); !errors.Is(err, ErrSpotifyNotReachable) {
				t.Fatalf("ensureSessionSince = %v, want ErrSpotifyNotReachable (a login, but no engine listening)", err)
			}
			if got := restarts.Load(); got != tc.wantRestarts {
				t.Fatalf("restarts = %d, want %d", got, tc.wantRestarts)
			}
		})
	}
}
