package spotify

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// Discussion #2737: the account that played was removed from the speaker and
// only accounts Spotify refuses kept a login. keyOwner is the removed one.
func signedOutWorld(t *testing.T, w keyAcctWorld) *Manager {
	t.Helper()
	m := keyAcctManager(t, w)
	m.SetKeyAccountsFn(func() []string { return []string{loggedIn, keyOwner, keyOwner} })
	return m
}

func noLoginEntry(list []BlockedAccount, id string) *BlockedAccount {
	for i := range list {
		if list[i].Account == id && list[i].Kind == blockedNoLogin {
			return &list[i]
		}
	}
	return nil
}

func TestSavedLoginBlocked(t *testing.T) {
	cases := []struct {
		name     string
		world    keyAcctWorld
		want     string
		listed   bool // keyOwner is listed as noLogin
		keysPlay bool
	}{
		{
			name:  "the login kept is a free account Spotify refused",
			world: keyAcctWorld{copies: []string{loggedIn}, refused: []string{loggedIn}, plans: map[string]string{loggedIn: "free"}},
			want:  "free", listed: true,
		},
		{
			name:  "a refused account whose plan reads Premium is not called free",
			world: keyAcctWorld{copies: []string{loggedIn}, refused: []string{loggedIn}, plans: map[string]string{loggedIn: "premium"}},
			want:  "refused", listed: true,
		},
		{
			name:  "nor one whose plan nobody read",
			world: keyAcctWorld{copies: []string{loggedIn}, refused: []string{loggedIn}},
			want:  "refused", listed: true,
		},
		{
			name:  "two refused logins, one of them free",
			world: keyAcctWorld{copies: []string{loggedIn, thirdAcct}, refused: []string{loggedIn, thirdAcct}, plans: map[string]string{thirdAcct: "premium", loggedIn: "free"}},
			want:  "free", listed: true,
		},
		{
			name:  "another login is kept that is known to work: a press signs in with it",
			world: keyAcctWorld{copies: []string{loggedIn, thirdAcct}, refused: []string{loggedIn}, plans: map[string]string{thirdAcct: "premium", loggedIn: "free"}},
			want:  "", listed: true, keysPlay: true,
		},
		{
			name:  "a login of unknown plan is tried: nothing is claimed",
			world: keyAcctWorld{copies: []string{loggedIn}},
			want:  "", listed: true, keysPlay: true,
		},
		{
			name:  "a remembered free plan without a refusal is tried too: it may be renewed",
			world: keyAcctWorld{copies: []string{loggedIn}, plans: map[string]string{loggedIn: "free"}},
			want:  "", listed: true, keysPlay: true,
		},
		{
			name:  "no login kept at all: canRecall says it",
			world: keyAcctWorld{refused: []string{loggedIn}, plans: map[string]string{loggedIn: "free"}},
			want:  "",
		},
		{
			name:  "somebody is signed in",
			world: keyAcctWorld{active: thirdAcct, fresh: "premium", copies: []string{loggedIn, thirdAcct}, refused: []string{loggedIn}, plans: map[string]string{loggedIn: "free", thirdAcct: "premium"}},
			want:  "", listed: true, keysPlay: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := signedOutWorld(t, tc.world)
			if got := m.savedLoginBlocked(tc.world.active); got != tc.want {
				t.Errorf("savedLoginBlocked = %q, want %q", got, tc.want)
			}
			e := noLoginEntry(m.blockedAccounts(tc.world.active), keyOwner)
			if (e != nil) != tc.listed {
				t.Fatalf("noLogin entry = %+v, want listed %v", e, tc.listed)
			}
			if e != nil && e.KeysPlay != tc.keysPlay {
				t.Errorf("keysPlay = %v, want %v", e.KeysPlay, tc.keysPlay)
			}
			// The claim is the press's own outcome: a start has no login to
			// stage exactly when one is blocked.
			if tc.want != "" && m.stageStoredLoginIfNone() {
				t.Error("a start signs in with a login the apps were told cannot play")
			}
		})
	}
}

// While the engine restarts nobody is signed in for some seconds either, but
// it has its login: nothing is claimed, or every restart would flash badges.
func TestSavedLoginBlockedNotWhileTheEngineStarts(t *testing.T) {
	m := signedOutWorld(t, keyAcctWorld{copies: []string{loggedIn}, refused: []string{loggedIn}, plans: map[string]string{loggedIn: "free"}})
	writeJSON(t, filepath.Join(m.configDir, "state.json"), map[string]any{
		"credentials": storedCredential{Username: thirdAcct, Data: []byte("login")},
	})
	if got := m.savedLoginBlocked(""); got != "" {
		t.Errorf("savedLoginBlocked = %q with a login to start from", got)
	}
	if e := noLoginEntry(m.blockedAccounts(""), keyOwner); e != nil {
		t.Errorf("listed while the engine starts: %+v", e)
	}
}

// A renewed plan alone does not prove the account plays; the audio does, and
// it clears the whole claim.
func TestSavedLoginBlockedClearsWhenTheAccountPlaysAgain(t *testing.T) {
	m := signedOutWorld(t, keyAcctWorld{copies: []string{loggedIn}, refused: []string{loggedIn}, plans: map[string]string{loggedIn: "free"}})
	m.rememberAccountPlan(loggedIn, "premium")
	if got := m.savedLoginBlocked(""); got != "refused" {
		t.Errorf("after the renewal, still refused: %q", got)
	}
	m.clearAccountRefused(loggedIn)
	if got := m.savedLoginBlocked(""); got != "" {
		t.Errorf("after it played again: %q, want nothing", got)
	}
}

// Removing the account that plays is how the reporter got there, and the reply
// carries the answer to the apps.
func TestInfoAfterRemovingTheAccountThatPlayed(t *testing.T) {
	m := productTestManager(t, "http://127.0.0.1:1") // the engine names nobody
	noBackgroundRead(m)
	m.SetKeyAccountsFn(func() []string { return []string{keyOwner, loggedIn} })
	if err := os.MkdirAll(m.credStore, 0o755); err != nil {
		t.Fatal(err)
	}
	writeAccountCopy(t, m, loggedIn, []byte("a"))
	writeAccountCopy(t, m, keyOwner, []byte("b"))
	writeJSON(t, filepath.Join(m.configDir, "state.json"), map[string]any{
		"credentials": storedCredential{Username: keyOwner, Data: []byte("b")},
	})
	m.rememberAccountPlan(loggedIn, "free")
	m.markAccountRefused(loggedIn)
	if _, err := m.ForgetLogin(keyOwner); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	m.ServeInfo(w, httptest.NewRequest("GET", "/spotify/info", nil))
	var got struct {
		Account           string           `json:"account"`
		CanRecall         bool             `json:"canRecall"`
		SavedLoginBlocked string           `json:"savedLoginBlocked"`
		BlockedAccounts   []BlockedAccount `json:"blockedAccounts"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Account != "" || !got.CanRecall || got.SavedLoginBlocked != "free" {
		t.Errorf("info = %+v, want signed out, canRecall and savedLoginBlocked free", got)
	}
	if e := noLoginEntry(got.BlockedAccounts, keyOwner); e == nil || e.KeysPlay {
		t.Errorf("the removed account's keys = %+v, want listed and silent", got.BlockedAccounts)
	}
}
