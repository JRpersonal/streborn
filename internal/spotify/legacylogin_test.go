package spotify

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// legacyManager is a speaker that plays with a login from before state.json
// held it: only the engine's legacy credentials.json has it.
func legacyManager(t *testing.T) (*Manager, *bool) {
	t.Helper()
	m := usableCredManager(t)
	writeJSON(t, filepath.Join(m.configDir, "state.json"), map[string]any{"device_id": "device-id-here"})
	writeJSON(t, filepath.Join(m.configDir, "credentials.json"), storedCredential{Username: "alice", Data: []byte("a-blob")})
	restarted := false
	m.runCancel = func() { restarted = true }
	return m, &restarted
}

func TestACopiedLoginDoesNotReplaceALegacyLogin(t *testing.T) {
	m, restarted := legacyManager(t)
	bob, _ := json.Marshal(storedCredential{Username: "bob", Data: []byte("b-blob")})
	res, err := m.ImportStoredCredential(context.Background(), bob, "")
	if err != nil {
		t.Fatal(err)
	}
	if res.Active || *restarted || activeUser(m) != "" {
		t.Fatalf("res=%+v restarted=%v active=%q, want a stored copy only", res, *restarted, activeUser(m))
	}
}

func TestExportListsALegacyLoginAsTheActiveOne(t *testing.T) {
	m, _ := legacyManager(t)
	writeAccountCopy(t, m, "bob", []byte("b-blob"))
	got := m.ExportAllCredentials(true)
	if len(got) != 2 || got[0].Username != "alice" || !got[0].Active || string(got[0].Data) != "a-blob" || got[1].Active {
		t.Fatalf("got %+v, want alice active, then bob", got)
	}
}

func TestForgetLoginTreatsALegacyLoginAsTheActiveOne(t *testing.T) {
	m, _ := legacyManager(t)
	writeAccountCopy(t, m, "bob", []byte("b-blob"))
	if res, err := m.ForgetLogin("alice"); err != nil || !res.Removed {
		t.Fatalf("ForgetLogin = %+v, %v", res, err)
	}
	assertGone(t, m, "alice")
	if got := activeUser(m); got != "bob" {
		t.Fatalf("active login = %q, want bob", got)
	}
}

// The account that takes over after a removal is chosen like the one staged on
// a speaker without a login: known to play first, never a refused one.
func TestForgetLoginHandsOverToAnAccountKnownToPlay(t *testing.T) {
	m := usableCredManager(t)
	writeJSON(t, filepath.Join(m.configDir, "state.json"), map[string]any{"credentials": storedCredential{Username: "alice", Data: []byte("a-blob")}})
	for _, a := range []string{"bob", "carol", "dave"} {
		writeAccountCopy(t, m, a, []byte(a))
	}
	m.rememberAccountPlan("bob", "free")
	m.rememberAccountPlan("dave", "premium")
	if _, err := m.ForgetLogin("alice"); err != nil {
		t.Fatal(err)
	}
	if got := activeUser(m); got != "dave" {
		t.Fatalf("active login = %q, want dave, the only one known to play", got)
	}
}

func TestForgetLoginNeverHandsOverToARefusedAccount(t *testing.T) {
	m := usableCredManager(t)
	writeJSON(t, filepath.Join(m.configDir, "state.json"), map[string]any{"credentials": storedCredential{Username: "alice", Data: []byte("a-blob")}})
	writeAccountCopy(t, m, "bob", []byte("b"))
	m.markAccountRefused("bob")
	if _, err := m.ForgetLogin("alice"); err != nil {
		t.Fatal(err)
	}
	if got := activeUser(m); got != "" {
		t.Fatalf("active login = %q, an account Spotify refuses", got)
	}
	// A key press then asks for the tap at once; no restart can log this in.
	restarted := false
	m.runCancel = func() { restarted = true }
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := m.ensureSessionSince(ctx, time.Now()); !errors.Is(err, ErrNoSpotifySession) || restarted {
		t.Errorf("ensureSessionSince = %v, restarted %v, want ErrNoSpotifySession and no restart", err, restarted)
	}
}

// A stored copy that is the login Spotify rejected is no login: the choice,
// the gate and the switch all have to say so.
func TestARejectedCopyIsNoLoginToSwitchTo(t *testing.T) {
	m := keyAcctManager(t, keyAcctWorld{copies: []string{keyOwner, loggedIn}, rejected: keyOwner,
		plans: map[string]string{loggedIn: "premium"}, active: loggedIn, fresh: "premium"})
	restarted := false
	m.runCancel = func() { restarted = true }
	if c := m.chooseKeyAccount(keyOwner, plainList, loggedIn); c.plays != loggedIn {
		t.Errorf("the key would play as %q, want the logged-in account", c.plays)
	}
	if _, why := m.PremiumRequiredForKeyWhy(keyOwner, plainList); len(why) < len(premiumWhyBadCred) || why[:len(premiumWhyBadCred)] != premiumWhyBadCred {
		t.Errorf("gate reason = %q, want %s", why, premiumWhyBadCred)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if switched, err := m.switchAccountFrom(ctx, loggedIn, keyOwner); switched || err != nil || restarted {
		t.Errorf("switch = (%v, %v), restarted %v: the rejected login was put in again", switched, err, restarted)
	}
}

// A legacy file a power cut left empty or cut off is no login: the copied or
// stored one has to become active, or no key press can ever log in.
func TestADamagedLegacyLoginDoesNotBlockAnother(t *testing.T) {
	for name, body := range map[string]string{"empty": "", "cut off": `{"username":"alice","da`} {
		t.Run(name, func(t *testing.T) {
			m, restarted := legacyManager(t)
			if err := os.WriteFile(filepath.Join(m.configDir, "credentials.json"), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			bob, _ := json.Marshal(storedCredential{Username: "bob", Data: []byte("b-blob")})
			res, err := m.ImportStoredCredential(context.Background(), bob, "")
			if err != nil {
				t.Fatal(err)
			}
			if !res.Active || !*restarted || activeUser(m) != "bob" {
				t.Errorf("copied login: res=%+v restarted=%v active=%q, want bob active", res, *restarted, activeUser(m))
			}

			m, _ = legacyManager(t)
			if err := os.WriteFile(filepath.Join(m.configDir, "credentials.json"), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			writeAccountCopy(t, m, "carol", []byte("c-blob"))
			if !m.stageStoredLoginIfNone() || activeUser(m) != "carol" {
				t.Errorf("stored login: active=%q, want carol", activeUser(m))
			}
		})
	}
}
