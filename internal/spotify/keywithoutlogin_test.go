package spotify

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func household(plan string) func(context.Context) SpeakerAccounts {
	return func(context.Context) SpeakerAccounts {
		return SpeakerAccounts{Asked: 1, Answered: 1, Accounts: []SpeakerAccount{{Account: keyOwner, Plan: plan}}}
	}
}

// Discussion #1587: which account plays a key whose own account has no login
// here, and when the press asks for that login instead.
func TestChoiceForAKeyWithoutItsLogin(t *testing.T) {
	premium := map[string]string{loggedIn: "premium", thirdAcct: "premium"}
	both := []string{loggedIn, thirdAcct}
	cases := []struct {
		name        string
		world       keyAcctWorld
		uri         string
		house       string
		wantCase    string
		wantPlays   string
		wantMissing bool
		wantBlock   string
	}{
		{name: "the logged-in account is refused, a third works",
			world:    keyAcctWorld{copies: both, plans: premium, refused: []string{loggedIn}, active: loggedIn},
			wantCase: keyAcctNoLoginUseStored, wantPlays: thirdAcct},
		{name: "the logged-in account is free, a third works",
			world:    keyAcctWorld{copies: both, plans: premium, active: loggedIn, fresh: "free"},
			wantCase: keyAcctNoLoginUseStored, wantPlays: thirdAcct},
		{name: "the third is refused too",
			world:    keyAcctWorld{copies: both, plans: premium, refused: both, active: loggedIn},
			wantCase: keyAcctNoLoginNoneWorks, wantPlays: loggedIn, wantMissing: true, wantBlock: keyAcctRefused},
		{name: "the third is free",
			world:    keyAcctWorld{copies: both, plans: map[string]string{thirdAcct: "free"}, refused: []string{loggedIn}, active: loggedIn},
			wantCase: keyAcctNoLoginNoneWorks, wantPlays: loggedIn, wantMissing: true, wantBlock: keyAcctRefused},
		{name: "the third's plan was never read",
			world:    keyAcctWorld{copies: both, refused: []string{loggedIn}, active: loggedIn},
			wantCase: keyAcctNoLoginNoneWorks, wantPlays: loggedIn, wantMissing: true, wantBlock: keyAcctRefused},
		{name: "the third's login was rejected",
			world:    keyAcctWorld{copies: both, plans: premium, refused: []string{loggedIn}, active: loggedIn, rejected: thirdAcct},
			wantCase: keyAcctNoLoginNoneWorks, wantPlays: loggedIn, wantMissing: true, wantBlock: keyAcctRefused},
		{name: "a free account alone",
			world:    keyAcctWorld{copies: []string{loggedIn}, active: loggedIn, fresh: "free"},
			wantCase: keyAcctNoLoginNoneWorks, wantPlays: loggedIn, wantMissing: true, wantBlock: keyAcctFree},
		{name: "the key's account is free itself: signing it in helps nobody",
			world: keyAcctWorld{copies: []string{loggedIn}, plans: premium, refused: []string{loggedIn}, active: loggedIn}, house: "free",
			wantCase: keyAcctNoLoginNoneWorks, wantPlays: loggedIn, wantBlock: keyAcctRefused},
		{name: "the key's account is refused itself",
			world:    keyAcctWorld{copies: []string{loggedIn}, refused: []string{keyOwner, loggedIn}, active: loggedIn},
			wantCase: keyAcctNoLoginNoneWorks, wantPlays: loggedIn, wantBlock: keyAcctRefused},
		{name: "the logged-in account works: as before",
			world:    keyAcctWorld{copies: both, plans: premium, active: loggedIn, fresh: "premium"},
			wantCase: keyAcctOwn, wantPlays: loggedIn},
		{name: "nothing known against the logged-in account: as before",
			world:    keyAcctWorld{copies: both, active: loggedIn},
			wantCase: keyAcctOwn, wantPlays: loggedIn},
		{name: "Liked Songs keep their own rule", uri: likedList,
			world:    keyAcctWorld{copies: both, plans: premium, refused: []string{loggedIn}, active: loggedIn},
			wantCase: keyAcctOwn, wantPlays: loggedIn, wantBlock: keyAcctRefused},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if c.uri == "" {
				c.uri = plainList
			}
			m := keyAcctManager(t, c.world)
			m.rememberAccountName(keyOwner, "Grace")
			m.SetSpeakerAccounts(household(c.house))
			got := m.chooseKeyAccount(keyOwner, c.uri, loggedIn)
			if got.kase != c.wantCase || got.plays != c.wantPlays {
				t.Fatalf("choice = %+v, want case %q playing as %q", got, c.wantCase, c.wantPlays)
			}
			name, missing := m.KeyNeedsItsLogin(keyOwner, c.uri)
			if missing != c.wantMissing || (missing && name != "Grace") {
				t.Errorf("KeyNeedsItsLogin = %q, %v, want %v", name, missing, c.wantMissing)
			}
			if got := m.KeySaveBlock(keyOwner, c.uri); got != c.wantBlock {
				t.Errorf("KeySaveBlock = %q, want %q", got, c.wantBlock)
			}
			if c.wantCase == keyAcctNoLoginUseStored {
				if required, why := m.PremiumRequiredForKeyWhy(keyOwner, c.uri); required {
					t.Errorf("the plan gate refuses a key another account plays: %s", why)
				}
				if m.ownAccountRetestDue(got, time.Now()) {
					t.Error("a key account without a login is due for a retry of its own")
				}
			}
		})
	}
}

// noLoginWorld is a speaker whose engine runs on loggedIn, refused by Spotify
// since age ago, with a key of keyOwner, which has no login here. engineRefuses
// is the account the engine cannot play with now.
func noLoginWorld(t *testing.T, age time.Duration, engineRefuses string, stored ...string) (*Manager, func() []string) {
	t.Helper()
	fastConfirm(t)
	cfg := filepath.Join(t.TempDir(), "cfg")
	var mp atomic.Pointer[Manager]
	ts, plays := refusingEngine(t, cfg, engineRefuses, &mp)
	m := newTestManagerAt(t, ts.URL)
	m.configDir, m.credStore = cfg, filepath.Join(filepath.Dir(cfg), "sp-accounts")
	mp.Store(m)
	noBackgroundRead(m)
	for _, a := range append([]string{loggedIn}, stored...) {
		writeAccountCopy(t, m, a, []byte(a+"-login"))
		m.rememberAccountPlan(a, "premium")
	}
	if err := m.writeActiveCredential(storedCredential{Username: loggedIn, Data: []byte(loggedIn + "-login")}); err != nil {
		t.Fatal(err)
	}
	m.rememberAccountName(keyOwner, "Grace")
	m.mu.Lock()
	m.loadRefusedAccountsLocked()
	m.refusedAccounts[loggedIn] = time.Now().Add(-age).UTC()
	m.mu.Unlock()
	m.noteEngineAccount(loggedIn)
	return m, plays
}

func TestPlayAccountWithoutTheKeysLogin(t *testing.T) {
	day := ownAccountRetestAfter
	cases := []struct {
		name        string
		age         time.Duration
		refuses     string
		stored      []string
		house       string
		wantPlays   []string
		wantMissing bool
		wantDenied  bool
	}{
		{name: "another working login plays the key", age: time.Hour, refuses: loggedIn, stored: []string{thirdAcct}, wantPlays: []string{thirdAcct}},
		{name: "no other login: nothing is played", age: time.Hour, refuses: loggedIn, wantMissing: true},
		{name: "a day later the refused account is tried, still refused", age: day + time.Hour, refuses: loggedIn, wantPlays: []string{loggedIn}, wantMissing: true},
		{name: "a day later the refusal is lifted", age: day + time.Hour, wantPlays: []string{loggedIn}},
		{name: "a free key account keeps its own answer", age: time.Hour, refuses: loggedIn, house: "free", wantPlays: []string{loggedIn}, wantDenied: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m, plays := noLoginWorld(t, c.age, c.refuses, c.stored...)
			m.SetSpeakerAccounts(household(c.house))
			err := m.PlayAccount(context.Background(), plainList, keyOwner, PlayOptions{})
			var missing *KeyLoginMissingError
			if errors.As(err, &missing) != c.wantMissing || IsAudioKeyDenied(err) != c.wantDenied {
				t.Fatalf("PlayAccount = %v, want login missing %v, refused %v", err, c.wantMissing, c.wantDenied)
			}
			if !c.wantMissing && !c.wantDenied && err != nil {
				t.Fatalf("PlayAccount = %v, want it to play", err)
			}
			if c.wantMissing && missing.Name != "Grace" {
				t.Errorf("name = %q, want Grace", missing.Name)
			}
			if got := plays(); !samePlays(got, c.wantPlays) {
				t.Fatalf("plays = %v, want %v", got, c.wantPlays)
			}
		})
	}
}

// The gate only looks at a due retry; the press makes it, once a day.
func TestTheDailyRetryWithoutTheKeysLoginIsMadeOnce(t *testing.T) {
	m, plays := noLoginWorld(t, ownAccountRetestAfter+time.Hour, loggedIn)
	for range 2 {
		if _, missing := m.KeyNeedsItsLogin(keyOwner, plainList); missing {
			t.Fatal("the gate refused a press whose retry is due")
		}
	}
	_ = m.PlayAccount(context.Background(), plainList, keyOwner, PlayOptions{})
	if _, missing := m.KeyNeedsItsLogin(keyOwner, plainList); !missing {
		t.Fatal("the gate let a second press through on the same day")
	}
	_ = m.PlayAccount(context.Background(), plainList, keyOwner, PlayOptions{})
	if got := plays(); len(got) != 1 {
		t.Fatalf("plays = %v, want the one retry", got)
	}
}

// One line says which login was chosen and why, with masked accounts.
func TestTheChoiceWithoutTheKeysLoginIsLogged(t *testing.T) {
	m := keyAcctManager(t, keyAcctWorld{copies: []string{loggedIn}, refused: []string{loggedIn}, active: loggedIn})
	var log syncBuffer
	m.logger = slog.New(slog.NewTextHandler(&log, nil))
	m.KeyNeedsItsLogin(keyOwner, plainList)
	got := log.String()
	if strings.Count(got, "\n") != 1 || !strings.Contains(got, "case="+keyAcctNoLoginNoneWorks) ||
		!strings.Contains(got, "reason=refused") || !strings.Contains(got, `next="not played`) {
		t.Errorf("log = %q", got)
	}
	for _, raw := range []string{keyOwner, loggedIn} {
		if strings.Contains(got, raw) {
			t.Errorf("raw account in the log: %q", got)
		}
	}
	if s := m.CredentialSnapshot(); s["keyAccountChoiceNext"] != withoutLoginAsk {
		t.Errorf("debug state next = %v", s["keyAccountChoiceNext"])
	}
}
