package spotify

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

// A key's account switch that nobody waits for any more when Spotify refuses
// the login: the login it replaced must come back all the same (switchrefused.go).

func refuseRun(t *testing.T, m *Manager) {
	t.Helper()
	m.resetCredRejectRun()
	m.noteLibrespotLine(login5RefusalLine)
	if _, handled := m.afterEngineExit(); !handled {
		t.Fatal("the refused login was not handled")
	}
}

// abandonSwitch starts a switch to want and gives up on it at once, as a
// cancelled press does.
func abandonSwitch(t *testing.T, m *Manager, cur, want string) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if switched, err := m.switchAccountFrom(ctx, cur, want); !switched || err == nil {
		t.Fatalf("switchAccountFrom = (%v, %v), want an abandoned switch", switched, err)
	}
}

func activeUser(m *Manager) string {
	cred, _ := m.readStateCredential()
	return cred.Username
}

func TestALateRefusalPutsThePreviousLoginBack(t *testing.T) {
	prev := storedCredential{Username: "alice", Data: []byte("a-blob")}
	m, restarts := switchManager(t, &prev, storedCredential{Username: "bob", Data: []byte("b-blob")})
	began := time.Now()
	abandonSwitch(t, m, "alice", "bob")
	refuseRun(t, m)
	if got := activeUser(m); got != "alice" {
		t.Fatalf("active login after the late refusal = %q, want alice back", got)
	}
	if got := restarts.Load(); got != 2 {
		t.Fatalf("restarts = %d, want the switch's and the restore's", got)
	}
	if _, ok := m.KeyAccountRefusedSince(began); !ok {
		t.Fatal("the apps are not told that the key's account was refused")
	}
	// Once only: alice's own refusal later has nothing to go back to.
	refuseRun(t, m)
	if got := activeUser(m); got != "" {
		t.Fatalf("a second refusal put %q in", got)
	}
}

// The refused switch replaced a login the engine reads from the legacy file:
// that one is set aside with the refused one, so it has to come back too.
func TestARefusedSwitchBringsALegacyLoginBack(t *testing.T) {
	m, _ := switchManager(t, nil, storedCredential{Username: "bob", Data: []byte("b-blob")})
	writeJSON(t, filepath.Join(m.configDir, "credentials.json"), storedCredential{Username: "alice", Data: []byte("a-blob")})
	abandonSwitch(t, m, "alice", "bob")
	refuseRun(t, m)
	if got := activeUser(m); got != "alice" {
		t.Fatalf("active login = %q, want alice back", got)
	}
}

// Two presses in a row, neither login confirmed: the one that worked before
// both comes back, not the unproven one in between.
func TestASecondSwitchKeepsTheLoginThatWorked(t *testing.T) {
	prev := storedCredential{Username: "alice", Data: []byte("a-blob")}
	m, _ := switchManager(t, &prev, storedCredential{Username: "bob", Data: []byte("b-blob")})
	writeJSON(t, filepath.Join(m.credStore, "carol.json"), storedCredential{Username: "carol", Data: []byte("c-blob")})
	abandonSwitch(t, m, "alice", "bob")
	abandonSwitch(t, m, "", "carol")
	refuseRun(t, m)
	if got := activeUser(m); got != "alice" {
		t.Fatalf("active login = %q, want alice", got)
	}
}

// The engine came up with the switched-to login: the switch is over, and a
// refusal of that login much later is no reason to log an old account in.
func TestAConfirmedSwitchIsNotUndoneLater(t *testing.T) {
	prev := storedCredential{Username: "alice", Data: []byte("a-blob")}
	m, _ := switchManager(t, &prev, storedCredential{Username: "bob", Data: []byte("b-blob")})
	abandonSwitch(t, m, "alice", "bob")
	eng := &productEngine{user: "bob"}
	m.apiAddr = eng.serve(t).Listener.Addr().String()
	if got := m.currentUsername(context.Background()); got != "bob" {
		t.Fatalf("engine account = %q", got)
	}
	refuseRun(t, m)
	if got := activeUser(m); got != "" {
		t.Fatalf("a refusal after a confirmed switch put %q in", got)
	}
}

// A login that arrived after the switch is never replaced by the old one.
func TestALateRefusalLeavesANewerLoginAlone(t *testing.T) {
	prev := storedCredential{Username: "alice", Data: []byte("a-blob")}
	m, _ := switchManager(t, &prev, storedCredential{Username: "bob", Data: []byte("b-blob")})
	abandonSwitch(t, m, "alice", "bob")
	// The refused engine was started with bob's login ...
	m.noteRunLogin()
	// ... and the owner copies carol's login here before it has exited.
	if err := m.ImportCredential(context.Background(), []byte(`{"username":"carol","data":"Yy1ibG9i"}`)); err != nil {
		t.Fatal(err)
	}
	refuseRun(t, m)
	if got := activeUser(m); got != "carol" {
		t.Fatalf("active login = %q, want the newer login carol", got)
	}
}

// The owner removed the logins meanwhile: nothing comes back.
func TestALateRefusalAfterAForgetRestoresNothing(t *testing.T) {
	prev := storedCredential{Username: "alice", Data: []byte("a-blob")}
	m, _ := switchManager(t, &prev, storedCredential{Username: "bob", Data: []byte("b-blob")})
	abandonSwitch(t, m, "alice", "bob")
	if _, err := m.ForgetLogins(); err != nil {
		t.Fatal(err)
	}
	refuseRun(t, m)
	if m.LoggedIn() {
		t.Fatal("a removed login came back")
	}
}
