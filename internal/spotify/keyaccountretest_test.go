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
	"time"
)

// retestEngine is refusingEngine with a plan per account: /status reports
// product_type for the account state.json logs it in as, the way the fork's
// engine reports the ProductInfo packet. Plays under refused are refused.
func retestEngine(t *testing.T, cfg, refused string, products map[string]string, mgr *atomic.Pointer[Manager]) (*httptest.Server, func() []string) {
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
			u := user()
			_ = json.NewEncoder(w).Encode(map[string]any{"username": u, "product_type": products[u],
				"track": map[string]any{"uri": "spotify:track:cur", "name": "Cur"}})
		case "/player/play":
			u := user()
			mu.Lock()
			plays = append(plays, u)
			mu.Unlock()
			if u == refused {
				if m := mgr.Load(); m != nil {
					m.noteEngineKeyDenied("stopping playback: " + engineKeyDeniedSentinel)
				}
				http.Error(w, "", http.StatusInternalServerError)
			}
		}
	}))
	t.Cleanup(ts.Close)
	return ts, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), plays...)
	}
}

// retestWorld is a speaker whose engine runs on the household's working
// Premium account (loggedIn) while the key belongs to keyOwner, which the
// speaker has passed over since evidenceAge ago: refused (refusedOwner) or
// remembered on a free plan.
func retestWorld(t *testing.T, refusedOwner bool, evidenceAge time.Duration, engineRefuses string, products map[string]string) (*Manager, func() []string) {
	t.Helper()
	fastConfirm(t)
	cfg := filepath.Join(t.TempDir(), "cfg")
	var mp atomic.Pointer[Manager]
	ts, plays := retestEngine(t, cfg, engineRefuses, products, &mp)
	m := newTestManagerAt(t, ts.URL)
	m.configDir, m.credStore = cfg, filepath.Join(filepath.Dir(cfg), "sp-accounts")
	mp.Store(m)
	noBackgroundRead(m)
	for _, a := range []string{keyOwner, loggedIn} {
		writeAccountCopy(t, m, a, []byte(a+"-login"))
	}
	if err := m.writeActiveCredential(storedCredential{Username: loggedIn, Data: []byte(loggedIn + "-login")}); err != nil {
		t.Fatal(err)
	}
	m.rememberAccountPlan(loggedIn, "premium")
	at := time.Now().Add(-evidenceAge).UTC()
	if refusedOwner {
		m.rememberAccountPlan(keyOwner, "premium")
		m.mu.Lock()
		m.loadRefusedAccountsLocked()
		m.refusedAccounts[keyOwner] = at
		m.mu.Unlock()
	} else {
		m.rememberAccountPlan(keyOwner, "free")
		m.mu.Lock()
		m.accountPlans[keyOwner] = rememberedPlan{Product: "free", CheckedAt: at}
		m.mu.Unlock()
	}
	return m, plays
}

func samePlays(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

// Discussion #1077, issue 36: a key whose account the speaker passed over (a
// refusal, or a Free plan remembered from a lapsed subscription) tries its own
// account again once the evidence is a day old, and goes back to the account
// it used before in the same press when that account still cannot stream.
func TestPlayAccountRetriesAPassedOverKeyAccount(t *testing.T) {
	day := ownAccountRetestAfter
	cases := []struct {
		name          string
		refused       bool
		age           time.Duration
		engineRefuses string
		products      map[string]string
		wantPlays     []string
		wantLogin     string
		wantOwnPlan   string
	}{
		{
			name:    "refused a day ago, plays again now: the key plays with its own account",
			refused: true, age: day + time.Hour,
			wantPlays: []string{keyOwner}, wantLogin: keyOwner,
		},
		{
			name:    "refused a day ago, still refused: the same press plays with the account it used",
			refused: true, age: day + time.Hour, engineRefuses: keyOwner,
			wantPlays: []string{keyOwner, loggedIn}, wantLogin: loggedIn,
		},
		{
			name:    "refused an hour ago: no retry, the fallback plays at once",
			refused: true, age: time.Hour,
			wantPlays: []string{loggedIn}, wantLogin: loggedIn,
		},
		{
			name: "remembered Free a day ago, Premium again: its own account, plan remembered",
			age:  day + time.Hour, products: map[string]string{keyOwner: "premium", loggedIn: "premium"},
			wantPlays: []string{keyOwner}, wantLogin: keyOwner, wantOwnPlan: "premium",
		},
		{
			name: "remembered Free a day ago, still Free: back to the account it used, no play under Free",
			age:  day + time.Hour, products: map[string]string{keyOwner: "free", loggedIn: "premium"},
			wantPlays: []string{loggedIn}, wantLogin: loggedIn, wantOwnPlan: "free",
		},
		{
			name: "remembered Free an hour ago: no retry",
			age:  time.Hour, products: map[string]string{keyOwner: "premium", loggedIn: "premium"},
			wantPlays: []string{loggedIn}, wantLogin: loggedIn, wantOwnPlan: "free",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m, plays := retestWorld(t, c.refused, c.age, c.engineRefuses, c.products)
			if err := m.PlayAccount(context.Background(), plainList, keyOwner, PlayOptions{}); err != nil {
				t.Fatalf("PlayAccount: %v", err)
			}
			if got := plays(); !samePlays(got, c.wantPlays) {
				t.Fatalf("plays under %q, want %q", got, c.wantPlays)
			}
			if cred, _ := m.readStateCredential(); cred.Username != c.wantLogin {
				t.Errorf("engine logs in as %q, want %q", cred.Username, c.wantLogin)
			}
			if c.refused && c.wantLogin == keyOwner {
				// Also how an account stored as refused by mistake comes back.
				m.noteAccountStreamed()
				m.bg.Wait()
				if isRefused(m, keyOwner) {
					t.Error("the account plays and is still stored as refused")
				}
				if got := m.chooseKeyAccount(keyOwner, plainList, loggedIn); got.plays != keyOwner {
					t.Errorf("the next press plays as %q, want the key's own account", got.plays)
				}
			}
			if c.wantOwnPlan != "" {
				m.mu.Lock()
				got := m.accountPlans[keyOwner].Product
				m.mu.Unlock()
				if got != c.wantOwnPlan {
					t.Errorf("remembered plan of the key's account %q, want %q", got, c.wantOwnPlan)
				}
			}
		})
	}
}

// A retry that found the account still refused waits another day: the next
// press plays with the fallback at once, without switching.
func TestPassedOverKeyAccountRetryIsOncePerDay(t *testing.T) {
	m, plays := retestWorld(t, true, ownAccountRetestAfter+time.Hour, keyOwner, nil)
	if err := m.PlayAccount(context.Background(), plainList, keyOwner, PlayOptions{}); err != nil {
		t.Fatalf("first press: %v", err)
	}
	if err := m.PlayAccount(context.Background(), plainList, keyOwner, PlayOptions{}); err != nil {
		t.Fatalf("second press: %v", err)
	}
	if got, want := plays(), []string{keyOwner, loggedIn, loggedIn}; !samePlays(got, want) {
		t.Fatalf("plays under %q, want %q (one retry, then the fallback)", got, want)
	}
}

// Only remembered evidence is retried: a free plan the engine reported for the
// logged-in account in this run is fresh, and a key that plays with its own
// account is no retry at all.
func TestOwnAccountRetestDueNeedsOldEvidence(t *testing.T) {
	m, _ := retestWorld(t, false, ownAccountRetestAfter+time.Hour, "", nil)
	now := time.Now()
	fallback := keyAccountChoice{key: keyOwner, active: keyOwner, plays: loggedIn, switchTo: loggedIn, kase: keyAcctUseStored, reason: keyAcctFree}
	m.mu.Lock()
	m.productUser, m.productType = keyOwner, "free"
	m.mu.Unlock()
	if m.ownAccountRetestDue(fallback, now) {
		t.Error("a plan read in this engine run was retried")
	}
	m.mu.Lock()
	m.productUser, m.productType = "", ""
	m.mu.Unlock()
	if !m.ownAccountRetestDue(fallback, now) {
		t.Fatal("a day-old remembered plan was not retried")
	}
	if m.ownAccountRetestDue(fallback, now.Add(time.Hour)) {
		t.Error("retried again an hour after the last retry")
	}
	if m.ownAccountRetestDue(keyAccountChoice{key: keyOwner, plays: keyOwner, kase: keyAcctOwn}, now.Add(48*time.Hour)) {
		t.Error("a key on its own account counted as a retry")
	}
}
