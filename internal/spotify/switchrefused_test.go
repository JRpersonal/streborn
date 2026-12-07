package spotify

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// login5RefusalLine is the engine's exit when Spotify refuses the stored login
// a switch put in, as discussion #2318's bundle has it.
const login5RefusalLine = `time="2026-12-06T11:05:16-06:00" level=fatal msg="daemon exited with error" error="failed authenticating with login5: failed authenticating with login5: INVALID_CREDENTIALS"`

// switchManager is a Manager running on prev's login (state.json), with a
// stored copy of target's login to switch to, no engine listening and a
// restart that counts.
func switchManager(t *testing.T, prev *storedCredential, target storedCredential) (*Manager, *atomic.Int64) {
	t.Helper()
	m := usableCredManager(t)
	st := map[string]any{"device_id": "device-id-here"}
	if prev != nil {
		st["credentials"] = *prev
		writeJSON(t, filepath.Join(m.credStore, sanitizeUser(prev.Username)+".json"), *prev)
	}
	writeJSON(t, filepath.Join(m.configDir, "state.json"), st)
	writeJSON(t, filepath.Join(m.credStore, sanitizeUser(target.Username)+".json"), target)
	var restarts atomic.Int64
	m.mu.Lock()
	m.runCancel = context.CancelFunc(func() { restarts.Add(1) })
	m.mu.Unlock()
	return m, &restarts
}

// refuseActiveLogin plays the supervisor's part once the engine the switch
// started has read the swapped login: Spotify refuses it, the run exits, and
// afterEngineExit sets the login aside.
func refuseActiveLogin(t *testing.T, m *Manager, restarts *atomic.Int64) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for restarts.Load() == 0 {
		if time.Now().After(deadline) {
			t.Error("the switch never restarted the engine")
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	m.resetCredRejectRun()
	m.noteLibrespotLine(login5RefusalLine)
	if _, handled := m.afterEngineExit(); !handled {
		t.Error("the refused login was not handled")
	}
}

// #2318: a key saved under a second account switched the engine to that
// account's stored login, Spotify refused it, and the speaker was left with no
// login at all. The login it ran on before must come back, with a restart,
// and the switch must end as soon as the refusal is handled.
func TestRefusedAccountSwitchPutsThePreviousLoginBack(t *testing.T) {
	prev := storedCredential{Username: "user-a", Data: []byte("a-blob")}
	target := storedCredential{Username: "user-b", Data: []byte("b-blob")}
	m, restarts := switchManager(t, &prev, target)

	go refuseActiveLogin(t, m, restarts)
	start := time.Now()
	switched, err := m.switchAccountFrom(context.Background(), "user-a", "user-b")
	if !switched || err == nil || !strings.Contains(err.Error(), "refused by Spotify") {
		t.Fatalf("switchAccountFrom = (%v, %v), want (true, refused by Spotify)", switched, err)
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Fatalf("the switch waited %s after the refusal was handled", took)
	}
	active, ok := m.readStateCredential()
	if !ok || active.Username != prev.Username || string(active.Data) != string(prev.Data) {
		t.Fatalf("active login after the refused switch = %+v (ok=%v), want the previous one back", active, ok)
	}
	// One restart for the switch, one for the login that came back.
	if got := restarts.Load(); got != 2 {
		t.Fatalf("restarts = %d, want 2", got)
	}
	if !m.recallRestartedRecently() {
		t.Fatal("the restart for the previous login is not marked, the recall's session check would skip it")
	}
	// The refused login stays aside: its copy cannot be switched to again.
	if _, found, _ := m.readAccountCredential("user-b"); found {
		t.Fatal("the refused account's copy is still switchable")
	}
	if !m.hasUsableCredential() {
		t.Fatal("the speaker reports no usable login with the previous one back")
	}
	// The previous login is not the refused one and must not count as such.
	if m.isRejectedCredential(prev) {
		t.Fatal("the previous login was recorded as the refused one")
	}
	// The recall's session check waits for the restart already on its way
	// instead of asking for a third.
	if _, fresh := m.engineStartedSince(start.Add(-ensureSessionWait)); !fresh {
		t.Fatal("the restart for the previous login does not count as a fresh engine")
	}
}

// Nothing to go back to: the switch reports the refusal and leaves the speaker
// as the set-aside left it, waiting for a tap.
func TestRefusedAccountSwitchWithoutPreviousLogin(t *testing.T) {
	target := storedCredential{Username: "user-b", Data: []byte("b-blob")}
	m, restarts := switchManager(t, nil, target)

	go refuseActiveLogin(t, m, restarts)
	switched, err := m.switchAccountFrom(context.Background(), "", "user-b")
	if !switched || err == nil || !strings.Contains(err.Error(), "refused by Spotify") {
		t.Fatalf("switchAccountFrom = (%v, %v), want (true, refused by Spotify)", switched, err)
	}
	if _, ok := m.readStateCredential(); ok {
		t.Fatal("a login was put in although there was none before the switch")
	}
	if got := restarts.Load(); got != 1 {
		t.Fatalf("restarts = %d, want only the switch's own", got)
	}
}

// A switch that simply does not get a session in time (no refusal) changes
// nothing about the login: the target's login stays in, as before.
func TestSwitchTimeoutWithoutRefusalKeepsTheSwitchedLogin(t *testing.T) {
	prev := storedCredential{Username: "user-a", Data: []byte("a-blob")}
	target := storedCredential{Username: "user-b", Data: []byte("b-blob")}
	m, _ := switchManager(t, &prev, target)
	ctx, cancel := context.WithTimeout(context.Background(), 700*time.Millisecond)
	defer cancel()
	_, _ = m.switchAccountFrom(ctx, "user-a", "user-b")
	active, ok := m.readStateCredential()
	if !ok || active.Username != "user-b" {
		t.Fatalf("active login = %+v (ok=%v), want the switched-to one", active, ok)
	}
}

// A speaker already left without a login (state.json empty, copies in the
// store) gets a stored login staged when a key needs a session, preferring an
// account known to play over a free one, and the engine is restarted for it
// even when it started moments ago (with nothing to log in with).
func TestEnsureSessionStagesAStoredLoginWhenTheEngineHasNone(t *testing.T) {
	m := usableCredManager(t)
	writeJSON(t, filepath.Join(m.configDir, "state.json"), map[string]any{"device_id": "device-id-here"})
	free := storedCredential{Username: "user-free", Data: []byte("free-blob")}
	premium := storedCredential{Username: "user-premium", Data: []byte("premium-blob")}
	writeJSON(t, filepath.Join(m.credStore, "user-premium.json"), premium)
	// The free account's copy is the newer one: the plan must win over age.
	past := time.Now().Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(m.credStore, "user-premium.json"), past, past); err != nil {
		t.Fatal(err)
	}
	writeJSON(t, filepath.Join(m.credStore, "user-free.json"), free)
	m.rememberAccountPlan("user-free", "free")
	m.rememberAccountPlan("user-premium", "premium")

	var restarts atomic.Int64
	now := time.Now()
	m.mu.Lock()
	m.runCancel = context.CancelFunc(func() { restarts.Add(1) })
	m.engineStartedAt = now.Add(-2 * time.Second) // a fresh engine, but with no login
	m.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if err := m.ensureSessionSince(ctx, now); !errors.Is(err, ErrSpotifyNotReachable) {
		t.Fatalf("ensureSessionSince = %v, want ErrSpotifyNotReachable (no engine listening in the test)", err)
	}
	active, ok := m.readStateCredential()
	if !ok || active.Username != "user-premium" {
		t.Fatalf("staged login = %+v (ok=%v), want the premium account's", active, ok)
	}
	if got := restarts.Load(); got != 1 {
		t.Fatalf("restarts = %d, want 1 (the fresh engine had nothing to log in with)", got)
	}
	b, _ := os.ReadFile(filepath.Join(m.configDir, "state.json"))
	if !strings.Contains(string(b), "device-id-here") {
		t.Fatalf("staging dropped the engine's other state: %s", b)
	}
}

// With a login in state.json nothing is staged, whatever the store holds.
func TestNothingIsStagedOverAnActiveLogin(t *testing.T) {
	m, _ := oneRestartManager(t)
	writeJSON(t, filepath.Join(m.credStore, "other-user.json"), storedCredential{Username: "other-user", Data: []byte("other")})
	if m.stageStoredLoginIfNone() {
		t.Fatal("a stored login was staged over the active one")
	}
	if active, _ := m.readStateCredential(); active.Username != "user-id-here" {
		t.Fatalf("active login changed to %q", active.Username)
	}
}

// The refused login's own copy is never staged.
func TestTheRefusedLoginIsNeverStaged(t *testing.T) {
	m := usableCredManager(t)
	writeJSON(t, filepath.Join(m.configDir, "state.json"), map[string]any{"device_id": "device-id-here"})
	dead := storedCredential{Username: "user-dead", Data: []byte("dead")}
	writeJSON(t, filepath.Join(m.credStore, "user-dead.json"), dead)
	writeJSON(t, filepath.Join(m.configDir, rejectedCredentialFile), dead)
	if m.stageStoredLoginIfNone() {
		t.Fatal("the login Spotify refused was staged again")
	}
}

// A restart asked for and not yet started counts as the fresh engine; once an
// engine has started after it, the normal rules apply again.
func TestAPendingRestartCountsAsFresh(t *testing.T) {
	m := usableCredManager(t)
	now := time.Now()
	m.mu.Lock()
	m.engineStartedAt = now.Add(-time.Hour)
	m.engineExitedAt = now.Add(-time.Second)
	m.restartAskedAt = now.Add(-500 * time.Millisecond)
	m.mu.Unlock()
	if _, fresh := m.engineStartedSince(now.Add(-ensureSessionWait)); !fresh {
		t.Fatal("a restart on its way was not taken as the fresh engine")
	}
	if _, fresh := m.engineStartedSince(now); fresh {
		t.Fatal("a restart asked before the recall began counted as fresh")
	}
	m.mu.Lock()
	m.engineStartedAt = now.Add(-200 * time.Millisecond)
	m.engineExitedAt = now.Add(-100 * time.Millisecond)
	m.mu.Unlock()
	if _, fresh := m.engineStartedSince(now.Add(-ensureSessionWait)); fresh {
		t.Fatal("an engine that started after the restart and exited again still counted as fresh")
	}
}

// An account Spotify refuses audio for is never staged, even when it is the
// only stored copy left: in #2353 the main login was rejected and the speaker
// staged a second, refused account, so every key ended in that account's
// audio refusal instead of asking for a tap in the Spotify app.
func TestAnAudioRefusedAccountIsNeverStaged(t *testing.T) {
	m := usableCredManager(t)
	writeJSON(t, filepath.Join(m.configDir, "state.json"), map[string]any{"device_id": "device-id-here"})
	writeJSON(t, filepath.Join(m.credStore, "user-refused.json"), storedCredential{Username: "user-refused", Data: []byte("refused")})
	m.markAccountRefused("user-refused")
	if m.stageStoredLoginIfNone() {
		t.Fatal("an account Spotify refuses audio for was staged")
	}
	if _, ok := m.readStateCredential(); ok {
		t.Fatal("state.json holds a login after a refused-only store")
	}
}

// With a refused and a usable copy, the usable one is staged.
func TestStagingSkipsTheRefusedAccountForAUsableOne(t *testing.T) {
	m := usableCredManager(t)
	writeJSON(t, filepath.Join(m.configDir, "state.json"), map[string]any{"device_id": "device-id-here"})
	writeJSON(t, filepath.Join(m.credStore, "user-refused.json"), storedCredential{Username: "user-refused", Data: []byte("refused")})
	writeJSON(t, filepath.Join(m.credStore, "user-other.json"), storedCredential{Username: "user-other", Data: []byte("other")})
	m.markAccountRefused("user-refused")
	if !m.stageStoredLoginIfNone() {
		t.Fatal("the usable copy was not staged")
	}
	if active, _ := m.readStateCredential(); active.Username != "user-other" {
		t.Fatalf("staged %q, want user-other", active.Username)
	}
}
