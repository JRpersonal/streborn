package spotify

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// seedHousehold puts the logins of two accounts on a speaker the way a
// household leaves them: the active login in state.json, a copy per account,
// a copy Spotify refused, the refused-login backup from an older reset, a
// damaged-state backup, names, plans and refusals, plus the speaker's own
// settings that must survive.
func seedHousehold(t *testing.T, m *Manager) {
	t.Helper()
	a := storedCredential{Username: "account-a", Data: []byte("blob-a")}
	b := storedCredential{Username: "account-b", Data: []byte("blob-b")}
	writeJSON(t, filepath.Join(m.configDir, "state.json"), map[string]any{
		"device_id":   "device-id-here",
		"last_volume": 42,
		"credentials": b,
	})
	writeJSON(t, filepath.Join(m.configDir, "credentials.json"), a)
	writeJSON(t, filepath.Join(m.configDir, rejectedCredentialFile), a)
	writeJSON(t, filepath.Join(m.configDir, rejectedCredentialFile+refusalResetAside), a)
	if err := os.WriteFile(filepath.Join(m.configDir, corruptStateFile), []byte(`{"credentials":{"username":"account-b"`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(m.configDir, "config.yml"), []byte("bitrate: 320\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeJSON(t, filepath.Join(m.credStore, "account-a.json"), a)
	writeJSON(t, filepath.Join(m.credStore, "account-b.json"), b)
	writeJSON(t, filepath.Join(m.credStore, "account-a.json.rejected"), a)
	writeJSON(t, filepath.Join(m.credStore, accountNamesFile), map[string]string{"account-a": "Name A", "account-b": "Name B"})
	writeJSON(t, filepath.Join(m.credStore, accountPlansFile), map[string]any{"account-b": map[string]any{"product": "premium"}})
	writeJSON(t, filepath.Join(m.credStore, accountRefusedFile), map[string]any{"account-a": "2026-12-14T04:01:31Z"})
	if err := os.WriteFile(filepath.Join(m.credStore, busyCheckOffFile), []byte("off\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// The owner removes the Spotify logins (#2434, #2533): afterwards the speaker
// holds no login of any account, knows no account by name, and keeps its own
// settings and the engine's device id.
func TestForgetLoginsRemovesEveryLogin(t *testing.T) {
	m := usableCredManager(t)
	seedHousehold(t, m)
	if !m.LoggedIn() || len(m.AccountNames()) != 2 {
		t.Fatal("precondition: the household's logins and names are on the speaker")
	}

	res, err := m.ForgetLogins()
	if err != nil {
		t.Fatalf("ForgetLogins: %v", err)
	}
	if res.Accounts != 2 {
		t.Errorf("accounts = %d, want 2", res.Accounts)
	}
	if res.EngineRestarted {
		t.Error("no engine runs in this test, none can have been restarted")
	}

	if m.LoggedIn() {
		t.Error("the speaker still counts as logged in")
	}
	if got := m.storedAccounts(); len(got) != 0 {
		t.Errorf("stored accounts left: %v", got)
	}
	if got := m.AccountNames(); len(got) != 0 {
		t.Errorf("account names left: %v", got)
	}
	if _, err := m.ExportCredential(); err == nil {
		t.Error("a login can still be exported from the speaker")
	}
	for _, gone := range []string{
		filepath.Join(m.configDir, "credentials.json"),
		filepath.Join(m.configDir, rejectedCredentialFile),
		filepath.Join(m.configDir, rejectedCredentialFile+refusalResetAside),
		filepath.Join(m.configDir, corruptStateFile),
		filepath.Join(m.credStore, "account-a.json"),
		filepath.Join(m.credStore, "account-b.json"),
		filepath.Join(m.credStore, "account-a.json.rejected"),
		filepath.Join(m.credStore, accountNamesFile),
		filepath.Join(m.credStore, accountPlansFile),
		filepath.Join(m.credStore, accountRefusedFile),
	} {
		if exists(gone) {
			t.Errorf("%s is still there", filepath.Base(gone))
		}
	}
	for _, kept := range []string{
		filepath.Join(m.configDir, "config.yml"),
		filepath.Join(m.credStore, busyCheckOffFile),
	} {
		if !exists(kept) {
			t.Errorf("%s, a setting of the speaker, was removed", filepath.Base(kept))
		}
	}

	b, err := os.ReadFile(filepath.Join(m.configDir, "state.json"))
	if err != nil {
		t.Fatalf("state.json was removed instead of rewritten: %v", err)
	}
	var st map[string]json.RawMessage
	if err := json.Unmarshal(b, &st); err != nil {
		t.Fatalf("state.json: %v", err)
	}
	if _, ok := st["credentials"]; ok {
		t.Error("state.json still holds a login")
	}
	if string(st["device_id"]) != `"device-id-here"` || string(st["last_volume"]) != "42" {
		t.Errorf("the engine's own state was not kept: %s", b)
	}
}

// A speaker without any login answers the removal with nothing to do.
func TestForgetLoginsOnASpeakerWithoutLogins(t *testing.T) {
	m := usableCredManager(t)
	res, err := m.ForgetLogins()
	if err != nil {
		t.Fatalf("ForgetLogins: %v", err)
	}
	if res.Accounts != 0 || res.Files != 0 {
		t.Errorf("removed %+v from an empty speaker", res)
	}
}

// An account switch that read its login before the removal must not write it
// back afterwards: the key would bring back the very login the owner removed.
func TestASwitchUnderWayCannotBringARemovedLoginBack(t *testing.T) {
	m := usableCredManager(t)
	seedHousehold(t, m)
	gen := m.loginGeneration()
	cred, found, err := m.readAccountCredential("account-a")
	if !found || err != nil {
		t.Fatalf("precondition: the copy of account-a is readable: %v", err)
	}
	if _, err := m.ForgetLogins(); err != nil {
		t.Fatalf("ForgetLogins: %v", err)
	}
	if err := m.writeActiveCredentialFrom(cred, gen); !errors.Is(err, errLoginsForgotten) {
		t.Fatalf("the write of a login read before the removal returned %v, want errLoginsForgotten", err)
	}
	if _, ok := m.readStateCredential(); ok {
		t.Fatal("the removed login is back in state.json")
	}
	// The login the switch replaced is not put back either.
	m.pendingSwitch = &pendingLoginSwitch{want: "account-a", prev: cred, hadPrev: true, gen: gen}
	if m.restoreLoginAfterRefusedSwitchLocked("account-a") {
		t.Fatal("the restore reported success")
	}
	if _, ok := m.readStateCredential(); ok {
		t.Fatal("the restore after a refused switch brought a removed login back")
	}
	// A login the next person taps in afterwards is written as usual.
	if err := m.writeActiveCredentialFrom(storedCredential{Username: "account-c", Data: []byte("blob-c")}, m.loginGeneration()); err != nil {
		t.Fatalf("a login after the removal: %v", err)
	}
}

// After the removal the capture loop finds nothing to copy, and a new tap is
// captured as on a fresh install.
func TestCaptureAfterForgetStartsFresh(t *testing.T) {
	m := usableCredManager(t)
	seedHousehold(t, m)
	if _, err := m.ForgetLogins(); err != nil {
		t.Fatalf("ForgetLogins: %v", err)
	}
	if err := m.captureCredential("account-b"); err == nil {
		t.Fatal("a login was captured from a speaker that holds none")
	}
	if exists(filepath.Join(m.credStore, "account-b.json")) {
		t.Fatal("the removed copy came back")
	}
	c := storedCredential{Username: "account-c", Data: []byte("blob-c")}
	writeJSON(t, filepath.Join(m.configDir, "state.json"), map[string]any{"device_id": "device-id-here", "credentials": c})
	if err := m.captureCredential("account-c"); err != nil {
		t.Fatalf("capture of a new tap: %v", err)
	}
	if got := m.storedAccounts(); len(got) != 1 || got[0] != "account-c" {
		t.Fatalf("stored accounts after a new tap = %v", got)
	}
}

func TestLoginFileNames(t *testing.T) {
	for name, want := range map[string]bool{
		"credentials.json":                     true,
		"credentials.json.rejected":            true,
		rejectedCredentialFile:                 true,
		rejectedCredentialFile + ".before-x":   true,
		corruptStateFile:                       true,
		"state.json":                           false,
		"config.yml":                           false,
		"stream-headers.ogg":                   false,
		"credentials.jsonx":                    false,
		"rejected-credential.json-not-a-split": false,
	} {
		if got := loginFileInConfigDir(name); got != want {
			t.Errorf("loginFileInConfigDir(%q) = %v, want %v", name, got, want)
		}
	}
	for name, want := range map[string]bool{
		"account-a.json":          true,
		"account-a.json.rejected": true,
		"account-a.json.tmp":      true,
		accountNamesFile:          true,
		busyCheckOffFile:          false,
	} {
		if got := accountFileInStore(name); got != want {
			t.Errorf("accountFileInStore(%q) = %v, want %v", name, got, want)
		}
	}
}
