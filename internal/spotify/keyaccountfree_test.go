package spotify

import (
	"context"
	"errors"
	"path/filepath"
	"sync/atomic"
	"testing"
)

// A key of a free account, pressed while the Premium account signed in on the
// speaker is one Spotify refuses, says so (#1077, issue 42). Every other pair
// of accounts keeps the error it had.
func TestKeyAccountFree(t *testing.T) {
	denied := NewAudioKeyDeniedError(nil, keyDeniedBackoffHint)
	other := errors.New("spotify api /player/play: 500")
	both := []string{keyOwner, loggedIn}
	free := map[string]string{keyOwner: "free", loggedIn: "premium"}
	cases := []struct {
		name   string
		world  keyAcctWorld
		before string
		err    error
		house  []SpeakerAccount
		want   bool
		asked  int
	}{
		{name: "free here, the signed-in one refused", world: keyAcctWorld{copies: both, plans: free, active: loggedIn}, before: loggedIn, err: denied, want: true},
		{name: "Spotify's other free plan", world: keyAcctWorld{copies: both, plans: map[string]string{keyOwner: "open", loggedIn: "premium"}, active: loggedIn}, before: loggedIn, err: denied, want: true},
		{
			name:  "no login here, another speaker knows it is free",
			world: keyAcctWorld{copies: []string{loggedIn}, plans: map[string]string{loggedIn: "premium"}, active: loggedIn}, before: loggedIn, err: denied,
			house: []SpeakerAccount{{Account: keyOwner, Plan: "free"}}, want: true, asked: 1,
		},
		{
			name:  "no login here and remembered as Premium, lapsed since",
			world: keyAcctWorld{copies: []string{loggedIn}, plans: map[string]string{keyOwner: "premium", loggedIn: "premium"}, active: loggedIn}, before: loggedIn, err: denied,
			house: []SpeakerAccount{{Account: keyOwner, Plan: "free", Active: true}}, want: true, asked: 1,
		},
		{
			name:  "no login here and remembered as free, Premium again since",
			world: keyAcctWorld{copies: []string{loggedIn}, plans: free, active: loggedIn}, before: loggedIn, err: denied,
			house: []SpeakerAccount{{Account: keyOwner, Plan: "premium"}}, asked: 1,
		},
		{
			name:  "the engine switched to the free account, away from the refused one",
			world: keyAcctWorld{copies: both, plans: free, refused: []string{loggedIn}, active: keyOwner, fresh: "free"}, before: loggedIn, err: other, want: true,
		},
		// The combinations that keep their own message.
		{name: "no login here, nobody knows the plan", world: keyAcctWorld{copies: []string{loggedIn}, plans: map[string]string{loggedIn: "premium"}, active: loggedIn}, before: loggedIn, err: denied, asked: 1},
		{name: "the key's account is Premium", world: keyAcctWorld{copies: both, plans: map[string]string{keyOwner: "premium", loggedIn: "premium"}, active: loggedIn}, before: loggedIn, err: denied},
		{name: "the key's own account was refused", world: keyAcctWorld{copies: both, plans: map[string]string{keyOwner: "premium", loggedIn: "premium"}, refused: []string{keyOwner}, active: keyOwner}, before: loggedIn, err: denied},
		{name: "free, and the account before it plays", world: keyAcctWorld{copies: both, plans: free, active: keyOwner, fresh: "free"}, before: loggedIn, err: denied},
		{name: "both are free", world: keyAcctWorld{copies: both, plans: map[string]string{keyOwner: "free", loggedIn: "free"}, active: loggedIn}, before: loggedIn, err: denied},
		{name: "the free account is the one signed in", world: keyAcctWorld{copies: both, plans: free, active: keyOwner, fresh: "free"}, before: keyOwner, err: denied},
		{name: "Spotify was not reachable", world: keyAcctWorld{copies: both, plans: free, refused: []string{loggedIn}, active: keyOwner, fresh: "free"}, before: loggedIn, err: ErrSpotifyNotReachable},
		{name: "another failure", world: keyAcctWorld{copies: both, plans: free, active: loggedIn}, before: loggedIn, err: other},
		{name: "it played", world: keyAcctWorld{copies: both, plans: free, active: loggedIn}, before: loggedIn},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := keyAcctManager(t, c.world)
			m.rememberAccountName(keyOwner, "Grace")
			asked := 0
			m.SetSpeakerAccounts(func(context.Context) SpeakerAccounts {
				asked++
				return SpeakerAccounts{Asked: 1, Answered: 1, Accounts: c.house}
			})
			err := m.keyAccountFree(context.Background(), keyOwner, c.before, c.err)
			var free *KeyAccountFreeError
			if got := errors.As(err, &free); got != c.want {
				t.Fatalf("KeyAccountFreeError = %v (%v), want %v", got, err, c.want)
			}
			if asked != c.asked {
				t.Errorf("the other speakers were asked %d times, want %d", asked, c.asked)
			}
			if !c.want {
				if !errors.Is(err, c.err) || (err == nil) != (c.err == nil) {
					t.Errorf("err = %v, want it unchanged: %v", err, c.err)
				}
				return
			}
			if free.KeyAccountFree() != "Grace" {
				t.Errorf("name = %q, want Grace", free.KeyAccountFree())
			}
			// The recall paths still see a refused audio key, or not, as before.
			if IsAudioKeyDenied(err) != IsAudioKeyDenied(c.err) {
				t.Errorf("IsAudioKeyDenied changed from %v", IsAudioKeyDenied(c.err))
			}
		})
	}
}

// The press as it was reported: the key's account has no login on the speaker,
// the signed-in account plays the key and Spotify refuses it.
func TestPlayAccountTellsAFreeKeyAccount(t *testing.T) {
	fastConfirm(t)
	cfg := filepath.Join(t.TempDir(), "cfg")
	var mp atomic.Pointer[Manager]
	ts, plays := refusingEngine(t, cfg, loggedIn, &mp)
	m := newTestManagerAt(t, ts.URL)
	m.configDir, m.credStore = cfg, filepath.Join(filepath.Dir(cfg), "sp-accounts")
	mp.Store(m)
	noBackgroundRead(m)
	writeAccountCopy(t, m, loggedIn, []byte(loggedIn+"-login"))
	if err := m.writeActiveCredential(storedCredential{Username: loggedIn, Data: []byte(loggedIn + "-login")}); err != nil {
		t.Fatal(err)
	}
	m.rememberAccountPlan(loggedIn, "premium")
	m.SetSpeakerAccounts(func(context.Context) SpeakerAccounts {
		return SpeakerAccounts{Asked: 1, Answered: 1, Accounts: []SpeakerAccount{{Account: keyOwner, Plan: "free"}}}
	})
	err := m.PlayAccount(context.Background(), plainList, keyOwner, PlayOptions{})
	var free *KeyAccountFreeError
	if !errors.As(err, &free) || !IsAudioKeyDenied(err) {
		t.Fatalf("PlayAccount = %v, want the free key account over a refused audio key", err)
	}
	if got := plays(); len(got) != 1 || got[0] != loggedIn {
		t.Errorf("plays under %q, want one under the signed-in account", got)
	}
}
