package spotify

import (
	"context"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// holdWorld is a speaker with two stored Premium accounts whose engine is
// logged in as start. seen collects what /spotify/info says about a refusal
// inside each play, right after a refused one was reported.
type holdWorld struct {
	m    *Manager
	seen []refusalReply
}

func newHoldWorld(t *testing.T, start string, plans []string, refused ...string) *holdWorld {
	t.Helper()
	fastConfirm(t)
	w := &holdWorld{}
	cfg := filepath.Join(t.TempDir(), "cfg")
	var mp atomic.Pointer[Manager]
	ts, _ := refusingEngineWith(t, cfg, func(u string) bool {
		for _, r := range refused {
			if u == r {
				return true
			}
		}
		return false
	}, &mp, func(string) {
		w.expireSwitchWindow()
		w.seen = append(w.seen, refusalInfo(t, w.m))
	})
	w.m = newTestManagerAt(t, ts.URL)
	w.m.configDir, w.m.credStore = cfg, filepath.Join(filepath.Dir(cfg), "sp-accounts")
	mp.Store(w.m)
	noBackgroundRead(w.m)
	for _, a := range []string{keyOwner, loggedIn} {
		writeAccountCopy(t, w.m, a, []byte(a+"-login"))
	}
	for _, a := range plans {
		w.m.rememberAccountPlan(a, "premium")
	}
	if err := w.m.writeActiveCredential(storedCredential{Username: start, Data: []byte(start + "-login")}); err != nil {
		t.Fatal(err)
	}
	return w
}

// expireSwitchWindow makes the last account switch older than the ten seconds
// accountswitchinfo.go covers, as on a speaker that takes its time.
func (w *holdWorld) expireSwitchWindow() {
	w.m.mu.Lock()
	defer w.m.mu.Unlock()
	if !w.m.recallRestartAt.IsZero() {
		w.m.recallRestartAt = time.Now().Add(-11 * time.Second)
	}
}

func (w *holdWorld) press(uri string) error {
	return w.m.PlayAccount(context.Background(), uri, keyOwner, PlayOptions{})
}

// Discussion #1077, issue 46: a key Spotify refuses under its own account and
// a second account then plays never shows the refusal, not between the refusal
// and the switch and not while the second account's audio is on its way.
func TestSpotifyInfoHoldsTheRefusalBackWhileAnotherAccountPlaysTheKey(t *testing.T) {
	both := []string{keyOwner, loggedIn}
	for _, c := range []struct {
		name  string
		start string
		setup func(m *Manager)
	}{
		{"first refusal of the key's account", keyOwner, func(*Manager) {}},
		{"daily retry of a passed-over account", loggedIn, func(m *Manager) {
			m.mu.Lock()
			m.loadRefusedAccountsLocked()
			m.refusedAccounts[keyOwner] = time.Now().Add(-ownAccountRetestAfter - time.Hour)
			m.mu.Unlock()
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newHoldWorld(t, c.start, both, keyOwner)
			c.setup(w.m)
			if err := w.press(plainList); err != nil {
				t.Fatalf("PlayAccount: %v", err)
			}
			if len(w.seen) != 2 {
				t.Fatalf("%d plays, want the refused one and the replay", len(w.seen))
			}
			for i, got := range w.seen {
				if got.any() {
					t.Errorf("play %d: the refusal is shown although another account plays the key: %+v", i+1, got)
				}
			}
			// The refusal is only held back, not forgotten.
			if !w.m.AudioKeyRefused() {
				t.Error("AudioKeyRefused lost the refusal")
			}
			if works, why := w.m.accountWorks(keyOwner, loggedIn); works || why != keyAcctRefused {
				t.Errorf("key account works=%v why=%q, want recorded as refused", works, why)
			}
			w.expireSwitchWindow()
			if got := refusalInfo(t, w.m); got.any() {
				t.Errorf("the refusal is shown while the replay's audio is on its way: %+v", got)
			}
			w.m.noteAccountStreamed()
			if got := refusalInfo(t, w.m); got.any() {
				t.Errorf("the refusal is shown over the playing key: %+v", got)
			}
			// Refused later on, with nothing left to replay it: shown.
			w.m.noteEngineKeyDenied("stopping playback: " + engineKeyDeniedSentinel)
			if got := refusalInfo(t, w.m); !got.AudioKeyRefused {
				t.Errorf("a refusal after the replay played is not shown: %+v", got)
			}
		})
	}
}

// A replay that fails is the press's answer: the refusal shows at once, also
// within the ten seconds after the replay's own account switch.
func TestSpotifyInfoShowsTheRefusalAtOnceWhenTheReplayFails(t *testing.T) {
	both := []string{keyOwner, loggedIn}
	t.Run("the other account is refused too", func(t *testing.T) {
		w := newHoldWorld(t, keyOwner, both, keyOwner, loggedIn)
		if err := w.press(plainList); !IsAudioKeyDenied(err) {
			t.Fatalf("PlayAccount = %v, want the refusal", err)
		}
		if len(w.seen) != 2 || w.seen[0].any() || w.seen[1].any() {
			t.Fatalf("during the press: %+v, want two plays with nothing shown", w.seen)
		}
		w.m.mu.Lock()
		w.m.recallRestartAt = time.Now().Add(-5 * time.Second)
		w.m.mu.Unlock()
		if got := refusalInfo(t, w.m); !got.AudioKeyRefused {
			t.Errorf("the refusal is still held back after the replay failed: %+v", got)
		}
	})
	for _, c := range []struct {
		name string
		end  func(m *Manager)
	}{
		{"refused after its play went through", func(m *Manager) {
			m.noteEngineKeyDenied("stopping playback: " + engineKeyDeniedSentinel)
		}},
		{"no audio within the wait", func(m *Manager) {
			m.mu.Lock()
			m.refusalHold.until = time.Now()
			m.mu.Unlock()
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newHoldWorld(t, keyOwner, both, keyOwner)
			if err := w.press(plainList); err != nil {
				t.Fatalf("PlayAccount: %v", err)
			}
			w.m.mu.Lock()
			w.m.recallRestartAt = time.Now().Add(-5 * time.Second)
			w.m.mu.Unlock()
			if got := refusalInfo(t, w.m); got.any() {
				t.Fatalf("the refusal is shown before the replay failed: %+v", got)
			}
			c.end(w.m)
			if got := refusalInfo(t, w.m); !got.AudioKeyRefused {
				t.Errorf("the refusal is still held back: %+v", got)
			}
		})
	}
}

// Without another account to play the key the refusal shows the moment the
// engine reports it, as before.
func TestSpotifyInfoShowsARefusalWithoutAnotherAccountAtOnce(t *testing.T) {
	for _, c := range []struct {
		name  string
		uri   string
		plans []string
	}{
		{"no other account known to work", plainList, []string{keyOwner}},
		{"the key holds the account's own list", likedList, []string{keyOwner, loggedIn}},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newHoldWorld(t, keyOwner, c.plans, keyOwner)
			if err := w.press(c.uri); !IsAudioKeyDenied(err) {
				t.Fatalf("PlayAccount = %v, want the refusal", err)
			}
			if len(w.seen) != 1 || !w.seen[0].AudioKeyRefused {
				t.Errorf("during the press: %+v, want one play with the refusal shown", w.seen)
			}
			if got := refusalInfo(t, w.m); !got.AudioKeyRefused {
				t.Errorf("after the press: %+v, want the refusal shown", got)
			}
		})
	}
}
