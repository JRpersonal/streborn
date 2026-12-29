package spotify

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// assertGone fails when any file of the speaker still names the account.
func assertGone(t *testing.T, m *Manager, account string) {
	t.Helper()
	for _, dir := range []string{m.configDir, m.credStore} {
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			b, _ := os.ReadFile(filepath.Join(dir, e.Name()))
			if strings.Contains(e.Name(), account) || strings.Contains(string(b), account) {
				t.Errorf("%s still names %s", e.Name(), account)
			}
		}
	}
}

// The account the speaker is logged in as goes; the other one takes over.
func TestForgetLoginActiveHandsOverToTheOther(t *testing.T) {
	m := usableCredManager(t)
	seedHousehold(t, m)
	// account-a was refused with this very login; give it a fresh one. Nor may
	// it be on record as refused audio: such an account never takes over.
	_ = os.Remove(filepath.Join(m.configDir, rejectedCredentialFile))
	_ = os.Remove(filepath.Join(m.credStore, accountRefusedFile))
	res, err := m.ForgetLogin("Account-B")
	if err != nil || !res.Removed {
		t.Fatalf("ForgetLogin = %+v, %v", res, err)
	}
	assertGone(t, m, "account-b")
	c, ok := m.readStateCredential()
	if !ok || c.Username != "account-a" || string(c.Data) != "blob-a" {
		t.Fatalf("active login = %+v, %v; want account-a", c, ok)
	}
	b, _ := os.ReadFile(filepath.Join(m.configDir, "state.json"))
	if !strings.Contains(string(b), "device-id-here") {
		t.Error("the engine's device id was lost")
	}
	if n := m.AccountNames(); len(n) != 1 || n["account-a"] != "Name A" {
		t.Errorf("names = %v", n)
	}
}

// A login that is only stored goes without touching the one that plays.
func TestForgetLoginStoredLeavesTheActiveOne(t *testing.T) {
	m := usableCredManager(t)
	seedHousehold(t, m)
	res, err := m.ForgetLogin("account-a")
	if err != nil || !res.Removed || res.EngineRestarted {
		t.Fatalf("ForgetLogin = %+v, %v", res, err)
	}
	assertGone(t, m, "account-a")
	if c, ok := m.readStateCredential(); !ok || c.Username != "account-b" {
		t.Fatalf("active login = %+v, %v; want account-b", c, ok)
	}
	if got := m.storedAccounts(); len(got) != 1 || got[0] != "account-b" {
		t.Errorf("stored = %v", got)
	}
}

// The last login leaves the speaker logged out, an unknown one changes nothing.
func TestForgetLoginLastAndUnknown(t *testing.T) {
	m := usableCredManager(t)
	seedHousehold(t, m)
	if res, err := m.ForgetLogin("nobody"); err != nil || res.Removed {
		t.Fatalf("unknown account: %+v, %v", res, err)
	}
	if len(m.storedAccounts()) != 2 {
		t.Fatal("an unknown account removed a login")
	}
	if _, err := m.ForgetLogin(" "); err == nil {
		t.Error("an empty account was accepted")
	}
	for _, a := range []string{"account-a", "account-b"} {
		if _, err := m.ForgetLogin(a); err != nil {
			t.Fatal(err)
		}
	}
	if m.LoggedIn() || len(m.storedAccounts()) != 0 {
		t.Error("a login is left")
	}
}
