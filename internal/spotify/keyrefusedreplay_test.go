package spotify

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
)

// refusingEngine is a fake engine logged in as whoever state.json names (as
// stateEngine), whose plays Spotify refuses while it runs as refused: the
// engine reports the key_denied stop and the play answers 500, the way a
// newer go-librespot does. It returns the plays, per account they ran under.
func refusingEngine(t *testing.T, cfg, refused string, mgr *atomic.Pointer[Manager]) (*httptest.Server, func() []string) {
	t.Helper()
	return refusingEngineWith(t, cfg, func(u string) bool { return u == refused }, mgr, nil)
}

// refusingEngineWith is refusingEngine for any set of refused accounts. onPlay
// runs inside every play, for a refused one right after the engine's report.
func refusingEngineWith(t *testing.T, cfg string, refused func(user string) bool, mgr *atomic.Pointer[Manager], onPlay func(user string)) (*httptest.Server, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var plays []string
	user := func() string {
		var st struct {
			Credentials storedCredential `json:"credentials"`
		}
		if b, err := os.ReadFile(filepath.Join(cfg, "state.json")); err == nil {
			_ = json.Unmarshal(b, &st)
		}
		return st.Credentials.Username
	}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/status":
			_ = json.NewEncoder(w).Encode(map[string]any{"username": user(),
				"track": map[string]any{"uri": "spotify:track:cur", "name": "Cur"}})
		case "/player/play":
			u := user()
			mu.Lock()
			plays = append(plays, u)
			mu.Unlock()
			no := refused(u)
			if m := mgr.Load(); no && m != nil {
				m.noteEngineKeyDenied("stopping playback: " + engineKeyDeniedSentinel)
			}
			if onPlay != nil {
				onPlay(u)
			}
			if no {
				http.Error(w, "", http.StatusInternalServerError)
			}
		}
	}))
	t.Cleanup(ts.Close)
	// The refusal is written to disk in the background: wait for it, or the
	// test's temp dir is removed under it (CI 2026-12-27).
	t.Cleanup(func() {
		if m := mgr.Load(); m != nil {
			m.bg.Wait()
		}
	})
	return ts, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), plays...)
	}
}

// Discussion #2534: the press that first meets Spotify's refusal of the key's
// own account plays the key with a stored account that can, instead of
// staying silent until the next press. Where no other account is known to
// work, or the key holds the account's own list, the refusal stands as before
// and nothing is played under the refused account a second time.
func TestPlayAccountReplaysWithAWorkingAccountWhenTheKeysOwnIsRefused(t *testing.T) {
	cases := []struct {
		name      string
		uri       string
		plans     map[string]string
		wantErr   bool
		wantPlays []string
		wantLogin string
	}{
		{
			name:  "a working Premium account is stored: the same press plays with it",
			uri:   plainList,
			plans: map[string]string{keyOwner: "premium", loggedIn: "premium"},
			// Refused under the key's account, then played under the working one.
			wantPlays: []string{keyOwner, loggedIn}, wantLogin: loggedIn,
		},
		{
			name:    "no other account known to work: the refusal stands, no second play",
			uri:     plainList,
			plans:   map[string]string{keyOwner: "premium"},
			wantErr: true, wantPlays: []string{keyOwner}, wantLogin: keyOwner,
		},
		{
			name:    "the key holds the account's own list: the refusal stands",
			uri:     likedList,
			plans:   map[string]string{keyOwner: "premium", loggedIn: "premium"},
			wantErr: true, wantPlays: []string{keyOwner}, wantLogin: keyOwner,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fastConfirm(t)
			cfg := filepath.Join(t.TempDir(), "cfg")
			var mp atomic.Pointer[Manager]
			ts, plays := refusingEngine(t, cfg, keyOwner, &mp)
			m := newTestManagerAt(t, ts.URL)
			m.configDir, m.credStore = cfg, filepath.Join(filepath.Dir(cfg), "sp-accounts")
			mp.Store(m)
			noBackgroundRead(m)
			for _, a := range []string{keyOwner, loggedIn} {
				writeAccountCopy(t, m, a, []byte(a+"-login"))
			}
			// The engine runs on the household's working account, and nothing
			// is recorded against the key's account yet (a first press, or the
			// first one after refusalreset.go forgot the record).
			if err := m.writeActiveCredential(storedCredential{Username: loggedIn, Data: []byte(loggedIn + "-login")}); err != nil {
				t.Fatal(err)
			}
			for a, p := range c.plans {
				m.rememberAccountPlan(a, p)
			}

			err := m.PlayAccount(context.Background(), c.uri, keyOwner, PlayOptions{})
			if c.wantErr {
				if !IsAudioKeyDenied(err) {
					t.Fatalf("PlayAccount = %v, want the audio-key refusal", err)
				}
			} else if err != nil {
				t.Fatalf("PlayAccount: %v", err)
			}
			got := plays()
			if len(got) != len(c.wantPlays) {
				t.Fatalf("plays under %q, want %q", got, c.wantPlays)
			}
			for i := range got {
				if got[i] != c.wantPlays[i] {
					t.Fatalf("plays under %q, want %q", got, c.wantPlays)
				}
			}
			if cred, _ := m.readStateCredential(); cred.Username != c.wantLogin {
				t.Errorf("engine logs in as %q, want %q", cred.Username, c.wantLogin)
			}
			if c.wantErr {
				return
			}
			// The refusal is on record at once, so every later press of the
			// key plays with the working account without asking again.
			if works, why := m.accountWorks(keyOwner, loggedIn); works || why != keyAcctRefused {
				t.Errorf("key account works=%v why=%q, want recorded as refused", works, why)
			}
			if c := m.chooseKeyAccount(keyOwner, c.uri, loggedIn); c.kase != keyAcctUseLoggedIn {
				t.Errorf("next press: case %q, want %q", c.kase, keyAcctUseLoggedIn)
			}
		})
	}
}

// A play that was refused while the engine ran on another account (the switch
// to the key's account did not happen) is not the key's refusal: no record
// against the key's account and no replay.
func TestReplayKeyAfterRefusalNeedsTheKeysEngineRun(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "cfg")
	ts, _ := stateEngine(t, cfg)
	m := newTestManagerAt(t, ts.URL)
	m.configDir, m.credStore = cfg, filepath.Join(filepath.Dir(cfg), "sp-accounts")
	noBackgroundRead(m)
	for _, a := range []string{keyOwner, loggedIn} {
		writeAccountCopy(t, m, a, []byte(a+"-login"))
	}
	if err := m.writeActiveCredential(storedCredential{Username: loggedIn, Data: []byte(loggedIn + "-login")}); err != nil {
		t.Fatal(err)
	}
	m.rememberAccountPlan(keyOwner, "premium")
	m.rememberAccountPlan(loggedIn, "premium")
	first := keyAccountChoice{key: keyOwner, active: loggedIn, switchTo: keyOwner, plays: keyOwner, kase: keyAcctOwn}
	denied := NewAudioKeyDeniedError(nil, keyDeniedBackoffHint)
	replayed, err := m.replayKeyAfterOwnAccountRefused(context.Background(), plainList, keyOwner, first, m.engineRunNow(), PlayOptions{}, denied)
	if replayed || err != nil {
		t.Fatalf("replayed=%v err=%v, want no replay", replayed, err)
	}
	if works, _ := m.accountWorks(keyOwner, loggedIn); !works {
		t.Error("the key's account was recorded as refused for another account's refusal")
	}
	// Nor for anything but a refused audio key, or a press that already
	// played with another account.
	for _, c := range []struct {
		name  string
		first keyAccountChoice
		err   error
	}{
		{"no error", first, nil},
		{"another error", first, ErrSpotifyNotReachable},
		{"already a fallback", keyAccountChoice{key: keyOwner, plays: loggedIn, kase: keyAcctUseLoggedIn}, denied},
	} {
		if replayed, _ := m.replayKeyAfterOwnAccountRefused(context.Background(), plainList, keyOwner, c.first, m.engineRunNow(), PlayOptions{}, c.err); replayed {
			t.Errorf("%s: replayed", c.name)
		}
	}
}

// A key's play still waits when a newer press switches the account, and Spotify
// refuses that one: nothing is stored against the first key's account.
func TestARefusalAfterANewerSwitchIsNotTheFirstKeys(t *testing.T) {
	m, _ := switchHoldWorld(t, []string{keyOwner}, nil)
	m.noteEngineAccount(keyOwner)
	first := keyAccountChoice{key: keyOwner, active: keyOwner, plays: keyOwner, kase: keyAcctOwn}
	run := m.engineRunNow()
	m.mu.Lock()
	m.accountSwitches++
	m.mu.Unlock()
	m.noteEngineAccount(loggedIn)
	m.noteEngineKeyDenied("stopping playback: " + engineKeyDeniedSentinel)
	m.bg.Wait()
	denied := NewAudioKeyDeniedError(nil, keyDeniedBackoffHint)
	if replayed, err := m.replayKeyAfterOwnAccountRefused(context.Background(), plainList, keyOwner, first, run, PlayOptions{}, denied); replayed || err != nil {
		t.Errorf("replayed=%v err=%v, want no replay", replayed, err)
	}
	if isRefused(m, keyOwner) {
		t.Error("the first key's account is stored as refused")
	}
}
