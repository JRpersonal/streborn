package spotify

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/JRpersonal/streborn/anonymise"
)

// Three household accounts. keyOwner saved the key, loggedIn is the account
// the engine sits on, thirdAcct is another account the speaker holds a login
// for.
const (
	keyOwner  = "keyowneraccount1"
	loggedIn  = "loggedinaccount2"
	thirdAcct = "thirdaccount0003"
	plainList = "spotify:playlist:0abcdefghijklmnopqrstu"
	likedList = "spotify:playlist:" + likedSongsAlias
)

// keyAcctWorld is what the speaker knows about each account before a recall.
type keyAcctWorld struct {
	plans    map[string]string // remembered plan per account
	refused  []string          // accounts in refused.json
	copies   []string          // accounts with a stored login copy
	active   string            // the account the engine is logged in as
	fresh    string            // the plan read for active in this engine run
	freeLog  bool              // the engine's free-account log line latched
	rejected string            // the stored login Spotify refused (credreject.go)
}

func keyAcctManager(t *testing.T, w keyAcctWorld) *Manager {
	t.Helper()
	m := productTestManager(t, "http://127.0.0.1:1")
	noBackgroundRead(m)
	for _, a := range w.copies {
		writeAccountCopy(t, m, a, []byte(a+"-login"))
	}
	for a, p := range w.plans {
		m.rememberAccountPlan(a, p)
	}
	for _, a := range w.refused {
		m.markAccountRefused(a)
	}
	if w.rejected != "" {
		if err := os.MkdirAll(m.configDir, 0o755); err != nil {
			t.Fatal(err)
		}
		blob, _ := json.Marshal(storedCredential{Username: w.rejected, Data: []byte(w.rejected + "-login")})
		if err := os.WriteFile(filepath.Join(m.configDir, rejectedCredentialFile), blob, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	m.noteEngineAccount(w.active)
	m.mu.Lock()
	m.productType, m.sawFreeAccountLog = w.fresh, w.freeLog
	m.mu.Unlock()
	return m
}

func TestKeyAccountChoice(t *testing.T) {
	all := []string{keyOwner, loggedIn, thirdAcct}
	cases := []struct {
		name         string
		world        keyAcctWorld
		key, uri     string
		wantCase     string
		wantSwitchTo string
		wantPlays    string
		wantReason   string
		wantRequired bool
	}{
		{
			name:  "refused key account, the logged-in account works: no switch, plays with it",
			world: keyAcctWorld{copies: all, refused: []string{keyOwner}, plans: map[string]string{keyOwner: "premium", loggedIn: "premium"}, active: loggedIn, fresh: "premium"},
			key:   keyOwner, uri: plainList,
			wantCase: keyAcctUseLoggedIn, wantSwitchTo: "", wantPlays: loggedIn, wantReason: keyAcctRefused,
		},
		{
			name:  "logged-in account known Premium only from an earlier run still counts",
			world: keyAcctWorld{copies: all, refused: []string{keyOwner}, plans: map[string]string{loggedIn: "premium"}, active: loggedIn},
			key:   keyOwner, uri: plainList,
			wantCase: keyAcctUseLoggedIn, wantSwitchTo: "", wantPlays: loggedIn, wantReason: keyAcctRefused,
		},
		{
			name: "refused key account, the logged-in one refused too, a third stored Premium account: switches to the third",
			world: keyAcctWorld{copies: all, refused: []string{keyOwner, loggedIn},
				plans: map[string]string{keyOwner: "premium", loggedIn: "premium", thirdAcct: "premium"}, active: loggedIn, fresh: "premium"},
			key: keyOwner, uri: plainList,
			wantCase: keyAcctUseStored, wantSwitchTo: thirdAcct, wantPlays: thirdAcct, wantReason: keyAcctRefused,
		},
		{
			name:  "free key account: plays with the Premium account logged in",
			world: keyAcctWorld{copies: all, plans: map[string]string{keyOwner: "free", loggedIn: "premium"}, active: loggedIn, fresh: "premium"},
			key:   keyOwner, uri: plainList,
			wantCase: keyAcctUseLoggedIn, wantSwitchTo: "", wantPlays: loggedIn, wantReason: keyAcctFree,
		},
		{
			name:  "open key account counts as free",
			world: keyAcctWorld{copies: all, plans: map[string]string{keyOwner: "open", thirdAcct: "premium"}, active: loggedIn, fresh: "free"},
			key:   keyOwner, uri: plainList,
			wantCase: keyAcctUseStored, wantSwitchTo: thirdAcct, wantPlays: thirdAcct, wantReason: keyAcctOpen,
		},
		{
			name: "key of the free account logged in now: switches to a stored Premium account, the gate lets it past",
			world: keyAcctWorld{copies: all, plans: map[string]string{loggedIn: "premium", thirdAcct: "premium"},
				active: keyOwner, fresh: "free"},
			key: keyOwner, uri: plainList,
			wantCase: keyAcctUseStored, wantSwitchTo: loggedIn, wantPlays: loggedIn, wantReason: keyAcctFree,
		},
		{
			name:  "the engine's free-account line marks the logged-in key account free",
			world: keyAcctWorld{copies: all, plans: map[string]string{keyOwner: "premium", thirdAcct: "premium"}, active: keyOwner, freeLog: true},
			key:   keyOwner, uri: plainList,
			wantCase: keyAcctUseStored, wantSwitchTo: thirdAcct, wantPlays: thirdAcct, wantReason: keyAcctFree,
		},
		{
			name:  "working key account switches to it exactly as before",
			world: keyAcctWorld{copies: all, plans: map[string]string{keyOwner: "premium", loggedIn: "premium"}, active: loggedIn, fresh: "premium"},
			key:   keyOwner, uri: plainList,
			wantCase: keyAcctOwn, wantSwitchTo: keyOwner, wantPlays: keyOwner,
		},
		{
			name:  "key account whose plan was never read is not passed over",
			world: keyAcctWorld{copies: all, plans: map[string]string{loggedIn: "premium"}, active: loggedIn, fresh: "premium"},
			key:   keyOwner, uri: plainList,
			wantCase: keyAcctOwn, wantSwitchTo: keyOwner, wantPlays: keyOwner,
		},
		{
			name: "no working account: the key's account as before, and the free account logged in still gates its own key",
			world: keyAcctWorld{copies: all, refused: []string{thirdAcct},
				plans: map[string]string{keyOwner: "free", thirdAcct: "premium"}, active: keyOwner, fresh: "free"},
			key: keyOwner, uri: plainList,
			wantCase: keyAcctNoneWorks, wantSwitchTo: keyOwner, wantPlays: keyOwner, wantReason: keyAcctFree, wantRequired: true,
		},
		{
			name: "no working account, key of another account: switches to it, the gate answers as before",
			world: keyAcctWorld{copies: all, refused: []string{keyOwner},
				plans: map[string]string{keyOwner: "premium", loggedIn: "free"}, active: loggedIn, fresh: "free"},
			key: keyOwner, uri: plainList,
			wantCase: keyAcctNoneWorks, wantSwitchTo: keyOwner, wantPlays: keyOwner, wantReason: keyAcctRefused,
		},
		{
			name:  "an account whose plan is unknown is never the fallback",
			world: keyAcctWorld{copies: all, refused: []string{keyOwner}, active: loggedIn},
			key:   keyOwner, uri: plainList,
			wantCase: keyAcctNoneWorks, wantSwitchTo: keyOwner, wantPlays: keyOwner, wantReason: keyAcctRefused,
		},
		{
			name: "a stored login Spotify rejected is never the fallback",
			world: keyAcctWorld{copies: all, refused: []string{keyOwner}, rejected: thirdAcct,
				plans: map[string]string{loggedIn: "free", thirdAcct: "premium"}, active: loggedIn, fresh: "free"},
			key: keyOwner, uri: plainList,
			wantCase: keyAcctNoneWorks, wantSwitchTo: keyOwner, wantPlays: keyOwner, wantReason: keyAcctRefused,
		},
		{
			name:  "Liked Songs stay with their account",
			world: keyAcctWorld{copies: all, refused: []string{keyOwner}, plans: map[string]string{loggedIn: "premium"}, active: loggedIn, fresh: "premium"},
			key:   keyOwner, uri: likedList,
			wantCase: keyAcctOwnList, wantSwitchTo: keyOwner, wantPlays: keyOwner, wantReason: keyAcctRefused,
		},
		{
			name:  "the collection form of Liked Songs too",
			world: keyAcctWorld{copies: all, plans: map[string]string{keyOwner: "free", loggedIn: "premium"}, active: loggedIn, fresh: "premium"},
			key:   keyOwner, uri: "spotify:user:" + keyOwner + ":collection",
			wantCase: keyAcctOwnList, wantSwitchTo: keyOwner, wantPlays: keyOwner, wantReason: keyAcctFree,
		},
		{
			name:  "key without an account: as before",
			world: keyAcctWorld{copies: all, refused: []string{loggedIn}, plans: map[string]string{thirdAcct: "premium"}, active: loggedIn},
			key:   "", uri: plainList,
			wantCase: keyAcctOwn, wantSwitchTo: "", wantPlays: loggedIn,
		},
		{
			name:  "key account without a stored login: as before (plays with the logged-in one)",
			world: keyAcctWorld{copies: []string{loggedIn, thirdAcct}, refused: []string{keyOwner}, plans: map[string]string{loggedIn: "premium", thirdAcct: "premium"}, active: loggedIn, fresh: "premium"},
			key:   keyOwner, uri: plainList,
			wantCase: keyAcctOwn, wantSwitchTo: keyOwner, wantPlays: loggedIn,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := keyAcctManager(t, c.world)
			got := m.chooseKeyAccount(c.key, c.uri, c.world.active)
			if got.kase != c.wantCase || got.switchTo != c.wantSwitchTo || got.plays != c.wantPlays || got.reason != c.wantReason {
				t.Fatalf("choice = %+v\nwant case %q, switchTo %q, plays %q, reason %q", got, c.wantCase, c.wantSwitchTo, c.wantPlays, c.wantReason)
			}
			required, why := m.PremiumRequiredForKeyWhy(c.key, c.uri)
			if required != c.wantRequired {
				t.Errorf("plan gate: required = %v, want %v (why %q)", required, c.wantRequired, why)
			}
			if got.fallback() && !strings.HasPrefix(why, premiumWhyFallsBack+" (") {
				t.Errorf("plan gate why = %q, want the fallback case", why)
			}
			for _, raw := range []string{keyOwner, loggedIn, thirdAcct} {
				if strings.Contains(why, raw) {
					t.Errorf("why carries the raw account %q: %q", raw, why)
				}
			}
			if s := anonymise.ScrubPII(why); s != why {
				t.Errorf("the scrubber rewrote why:\n got %q\nwant %q", s, why)
			}
		})
	}
}

// A play by the refused account clears its mark, and its keys go back to it.
func TestKeyAccountComesBackAfterItPlays(t *testing.T) {
	m, eng := refusedManager(t, keyOwner)
	writeAccountCopy(t, m, keyOwner, []byte("k"))
	writeAccountCopy(t, m, loggedIn, []byte("l"))
	m.rememberAccountPlan(loggedIn, "premium")
	m.rememberAccountPlan(keyOwner, "premium")
	m.markAccountRefused(keyOwner)
	m.noteEngineAccount(loggedIn)
	if c := m.chooseKeyAccount(keyOwner, plainList, loggedIn); c.kase != keyAcctUseLoggedIn {
		t.Fatalf("refused key account: case %q, want %q", c.kase, keyAcctUseLoggedIn)
	}
	// The key's account taps the (STR) entry from its phone and audio flows.
	eng.setUser(keyOwner)
	m.noteAccountStreamed()
	waitUntil(t, "the refusal to be cleared by the account playing", func() bool { return !isRefused(m, keyOwner) })
	if c := m.chooseKeyAccount(keyOwner, plainList, loggedIn); c.kase != keyAcctOwn || c.switchTo != keyOwner {
		t.Fatalf("after the account played: %+v, want its own account again", c)
	}
}

// What the choice rests on lives on the NAND: a restarted agent decides the same.
func TestKeyAccountChoiceSurvivesARestart(t *testing.T) {
	m := keyAcctManager(t, keyAcctWorld{
		copies:  []string{keyOwner, loggedIn, thirdAcct},
		refused: []string{keyOwner, loggedIn},
		plans:   map[string]string{loggedIn: "premium", thirdAcct: "premium"},
		active:  loggedIn,
	})
	m2 := New(m.binPath, m.configDir, "", nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	noBackgroundRead(m2)
	if m2.credStore != m.credStore {
		t.Fatalf("store moved: %q vs %q", m2.credStore, m.credStore)
	}
	c := m2.chooseKeyAccount(keyOwner, plainList, loggedIn)
	if c.kase != keyAcctUseStored || c.switchTo != thirdAcct {
		t.Fatalf("after a restart: %+v, want a switch to the third account", c)
	}
	// The store files are not logins.
	for _, f := range []string{accountRefusedFile, accountPlansFile, accountNamesFile} {
		if isCredentialCopy(f) {
			t.Errorf("%s reads as a stored login", f)
		}
	}
	if got := m2.storedAccounts(); strings.Join(got, ",") != strings.Join([]string{keyOwner, loggedIn, thirdAcct}, ",") {
		t.Errorf("storedAccounts = %q", got)
	}
}

// One INFO line names the case, masked, and the spotify_auth section shows it.
func TestKeyAccountChoiceIsLoggedAndInTheDebugState(t *testing.T) {
	m := keyAcctManager(t, keyAcctWorld{
		copies:  []string{keyOwner, loggedIn},
		refused: []string{keyOwner},
		plans:   map[string]string{loggedIn: "premium"},
		active:  loggedIn, fresh: "premium",
	})
	var buf syncBuffer
	m.logger = slog.New(slog.NewTextHandler(&buf, nil))
	c := m.chooseKeyAccount(keyOwner, plainList, loggedIn)
	m.noteKeyAccountChoice(c)
	m.noteKeyAccountChoice(m.chooseKeyAccount("", plainList, loggedIn)) // the normal case: silent
	log := buf.String()
	if strings.Count(log, "level=INFO") != 1 || !strings.Contains(log, "case="+keyAcctUseLoggedIn) ||
		!strings.Contains(log, "reason="+keyAcctRefused) ||
		!strings.Contains(log, anonymise.MaskAccount(keyOwner)) || !strings.Contains(log, anonymise.MaskAccount(loggedIn)) {
		t.Fatalf("log = %q", log)
	}
	if strings.Contains(log, keyOwner) || strings.Contains(log, loggedIn) {
		t.Fatalf("raw account in the log: %q", log)
	}
	snap := m.CredentialSnapshot()
	want := map[string]string{
		"keyAccountChoiceCase":    keyAcctUseLoggedIn,
		"keyAccountChoiceKey":     anonymise.MaskAccount(keyOwner),
		"keyAccountChoicePlaysAs": anonymise.MaskAccount(loggedIn),
		"keyAccountChoiceReason":  keyAcctRefused,
		"refusedAccounts":         anonymise.MaskAccount(keyOwner),
		"accountPlans":            anonymise.MaskAccount(loggedIn) + "=premium",
	}
	for k, v := range want {
		if snap[k] != v {
			t.Errorf("%s = %v, want %q", k, snap[k], v)
		}
	}
	if s, _ := snap["keyAccountChoiceAt"].(string); s == "" {
		t.Error("keyAccountChoiceAt is empty")
	}
	blob, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(blob, []byte(keyOwner)) || bytes.Contains(blob, []byte(loggedIn)) {
		t.Fatalf("raw account in spotify_auth: %s", blob)
	}
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// stateEngine is a fake engine logged in as whoever state.json names, the way
// go-librespot logs in from it after the restart a switch makes.
func stateEngine(t *testing.T, cfg string) (*httptest.Server, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var plays []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/status":
			var st struct {
				Credentials storedCredential `json:"credentials"`
			}
			if b, err := os.ReadFile(filepath.Join(cfg, "state.json")); err == nil {
				_ = json.Unmarshal(b, &st)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"username": st.Credentials.Username,
				"track": map[string]any{"uri": "spotify:track:cur", "name": "Cur"}})
		case "/player/play":
			mu.Lock()
			plays = append(plays, r.URL.Path)
			mu.Unlock()
		}
	}))
	t.Cleanup(ts.Close)
	return ts, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), plays...)
	}
}

// The recall itself: PlayAccount plays a refused account's key with the
// logged-in Premium account without switching, switches to a third account
// when the logged-in one is refused too, and switches to a working key's own
// account as before.
func TestPlayAccountUsesTheChosenAccount(t *testing.T) {
	cases := []struct {
		name       string
		refused    []string
		plans      map[string]string
		wantLogin  string
		wantSwitch bool
	}{
		{"refused key account, working logged-in account: no switch", []string{keyOwner},
			map[string]string{loggedIn: "premium"}, loggedIn, false},
		{"both refused, a third Premium account: switch to the third", []string{keyOwner, loggedIn},
			map[string]string{loggedIn: "premium", thirdAcct: "premium"}, thirdAcct, true},
		{"free key account, working logged-in account: no switch", nil,
			map[string]string{keyOwner: "free", loggedIn: "premium"}, loggedIn, false},
		{"working key account: switch to it as before", nil,
			map[string]string{keyOwner: "premium", loggedIn: "premium"}, keyOwner, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fastConfirm(t)
			cfg := filepath.Join(t.TempDir(), "cfg")
			ts, plays := stateEngine(t, cfg)
			m := newTestManagerAt(t, ts.URL)
			m.configDir, m.credStore = cfg, filepath.Join(filepath.Dir(cfg), "sp-accounts")
			noBackgroundRead(m)
			for _, a := range []string{keyOwner, loggedIn, thirdAcct} {
				writeAccountCopy(t, m, a, []byte(a+"-login"))
			}
			if err := m.writeActiveCredential(storedCredential{Username: loggedIn, Data: []byte(loggedIn + "-login")}); err != nil {
				t.Fatal(err)
			}
			for a, p := range c.plans {
				m.rememberAccountPlan(a, p)
			}
			for _, a := range c.refused {
				m.markAccountRefused(a)
			}
			if err := m.PlayAccount(context.Background(), plainList, keyOwner, PlayOptions{}); err != nil {
				t.Fatalf("PlayAccount: %v", err)
			}
			cred, _ := m.readStateCredential()
			if cred.Username != c.wantLogin {
				t.Errorf("engine logs in as %q, want %q", cred.Username, c.wantLogin)
			}
			m.mu.Lock()
			switched := !m.recallRestartAt.IsZero()
			m.mu.Unlock()
			if switched != c.wantSwitch {
				t.Errorf("switched = %v, want %v", switched, c.wantSwitch)
			}
			if len(plays()) == 0 {
				t.Error("the key was never played")
			}
		})
	}
}
