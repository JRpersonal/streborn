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

const likedAlias = "spotify:playlist:" + likedSongsAlias

func (e *busyEngine) setCluster(account, answer string) {
	e.mu.Lock()
	e.clusters[account] = answer
	e.mu.Unlock()
}

// asideWorld is a speaker logged in as Alex (busyKeyAcct), who listens on a
// phone, and Sam (busyOtherAcct). The returned players map is what the Web API
// says about each account and may be changed between two starts.
func asideWorld(t *testing.T) (*Manager, *busyEngine, map[string]string) {
	t.Helper()
	players := map[string]string{busyKeyAcct: webPlaying}
	m, e, _ := newBusyWorld(t, busyWorld{active: busyKeyAcct, copies: []string{busyKeyAcct, busyOtherAcct}, plans: busyPremium,
		clusters: map[string]string{busyKeyAcct: phonePlaying, busyOtherAcct: nothingPlays}, players: players})
	return m, e, players
}

// startNow is a start as the recall entry points make one.
func startNow(t *testing.T, m *Manager, uri, account string) time.Time {
	t.Helper()
	at := time.Now()
	m.SetRecalling()
	if err := m.PlayAccount(context.Background(), uri, account, PlayOptions{}); err != nil {
		t.Fatalf("PlayAccount(%s): %v", uri, err)
	}
	return at
}

// A start that played with a stand-in must not make the next one run as the
// wrong person.
func TestSecondStartGoesBackToTheAccountSetAside(t *testing.T) {
	cases := []struct {
		name     string
		uri      string
		player   string // the Web API about the account set aside at the second start
		wantUser string
		wantTook string
		wantNote bool
	}{
		{"Liked Songs, still on the phone", likedAlias, webPlaying, busyKeyAcct, TookOverOwnList, false},
		{"a private playlist, still on the phone", privateList, webPlaying, busyKeyAcct, TookOverOwnList, false},
		{"a private playlist, the phone is silent", privateList, webPaused, busyKeyAcct, "", false},
		{"Liked Songs, not known", likedAlias, "429", busyKeyAcct, "", false},
		{"a public playlist, still on the phone", publicList, webPlaying, busyOtherAcct, "", true},
		{"a public playlist, the phone is silent", publicList, webPaused, busyKeyAcct, "", false},
		{"a public playlist, not known", publicList, "429", busyOtherAcct, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m, e, players := asideWorld(t)
			startNow(t, m, publicList, "")
			if e.user() != busyOtherAcct {
				t.Fatal("the first start did not play with the stand-in")
			}
			players[busyKeyAcct] = tc.player
			at := startNow(t, m, tc.uri, "")
			if got := e.user(); got != tc.wantUser {
				t.Fatalf("second start as %q, want %q", got, tc.wantUser)
			}
			if why, _ := m.AccountTakenOverSince(at); why != tc.wantTook {
				t.Fatalf("taken over: %q, want %q", why, tc.wantTook)
			}
			if _, _, ok := m.KeyAccountBusySince(at); ok != tc.wantNote {
				t.Fatalf("played with another account noted: %v, want %v", ok, tc.wantNote)
			}
			if set := m.accountSetAside(e.user()) != ""; set != (tc.wantUser == busyOtherAcct) {
				t.Fatalf("still set aside: %v", set)
			}
		})
	}
}

// With the check switched off the speaker simply returns to its account.
func TestAccountSetAsideReturnsWithTheCheckOff(t *testing.T) {
	m, e, _ := asideWorld(t)
	startNow(t, m, publicList, "")
	if err := m.SetBusyCheckEnabled(false); err != nil {
		t.Fatal(err)
	}
	startNow(t, m, publicList, "")
	if e.user() != busyKeyAcct {
		t.Fatalf("engine on %q", e.user())
	}
}

// Whoever decides who is logged in ends the memory.
func TestAccountSetAsideIsForgotten(t *testing.T) {
	cases := map[string]func(t *testing.T, m *Manager){
		"a tap in the Spotify app": func(t *testing.T, m *Manager) {
			m.noteTapLoginLine(`level=info msg="accepted zeroconf from Phone"`, time.Now())
		},
		"a login copied from another speaker": func(t *testing.T, m *Manager) {
			if err := m.ImportCredential(context.Background(), []byte(`{"username":"`+busyThirdAcct+`","data":"bG9naW4="}`)); err != nil {
				t.Fatal(err)
			}
		},
		"a key of the stand-in": func(t *testing.T, m *Manager) { startNow(t, m, publicList, busyOtherAcct) },
		"the login was removed": func(t *testing.T, m *Manager) {
			if _, err := m.ForgetLogin(busyKeyAcct); err != nil {
				t.Fatal(err)
			}
		},
		"all logins were removed": func(t *testing.T, m *Manager) {
			if _, err := m.ForgetLogins(); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, end := range cases {
		t.Run(name, func(t *testing.T) {
			m, _, _ := asideWorld(t)
			startNow(t, m, publicList, "")
			if m.accountSetAside(busyOtherAcct) != busyKeyAcct {
				t.Fatal("nothing was set aside")
			}
			end(t, m)
			m.mu.Lock()
			left := m.asideLocked()
			m.mu.Unlock()
			if left != (accountAside{}) {
				t.Fatalf("still set aside: %+v", left)
			}
			if _, err := os.Stat(filepath.Join(m.credStore, accountAsideFile)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("its file is still there: %v", err)
			}
		})
	}
}

// The stand-in's login survives a restart of the agent, so the memory does too;
// it does not count for anybody else, and the file is no login.
func TestAccountSetAsideSurvivesARestart(t *testing.T) {
	m, _, _ := asideWorld(t)
	startNow(t, m, publicList, "")
	m.mu.Lock()
	m.busy.aside, m.busy.asideLoaded = accountAside{}, false
	m.mu.Unlock()
	if got := m.accountSetAside(busyOtherAcct); got != busyKeyAcct {
		t.Fatalf("after a restart %q is set aside", got)
	}
	if got := m.accountSetAside(busyThirdAcct); got != "" {
		t.Fatalf("a third account stands in for %q", got)
	}
	if got := m.storedAccounts(); len(got) != 2 {
		t.Fatalf("stored accounts %v", got)
	}
}

// A stand-in for a stand-in still stands for the first; a key names its own.
func TestAccountSetAsideChain(t *testing.T) {
	m, _, _ := asideWorld(t)
	m.setAccountAside(busyKeyAcct, busyOtherAcct, true)
	m.setAccountAside(busyOtherAcct, busyThirdAcct, true)
	read := func() (a accountAside) {
		b, _ := os.ReadFile(filepath.Join(m.credStore, accountAsideFile))
		_ = json.Unmarshal(b, &a)
		return a
	}
	if a := read(); a != (accountAside{busyKeyAcct, busyThirdAcct}) {
		t.Fatalf("got %+v", a)
	}
	m.setAccountAside(busyThirdAcct, busyOtherAcct, false)
	if a := read(); a != (accountAside{busyThirdAcct, busyOtherAcct}) {
		t.Fatalf("got %+v", a)
	}
	m.setAccountAside(busyOtherAcct, busyThirdAcct, true)
	if a := read(); a != (accountAside{}) {
		t.Fatalf("an account stands in for itself: %+v", a)
	}
}

// What was asked for while a start was still checking its account wins: the
// start neither switches nor loads, and its note does not land on the newer one.
func TestStartStandsDownWhenOvertaken(t *testing.T) {
	const newer = "spotify:album:0albumalbumalbumalbum1"
	newerStart := func(m *Manager) { m.SetRecalling(); m.ArmRecallCut() }
	overtake := map[string]func(m *Manager){
		"another source": func(m *Manager) { m.SwitchedAway(context.Background()) },
		"a stop":         func(m *Manager) { m.UserStopped(context.Background(), "stop") },
		"a newer start":  newerStart,
	}
	for _, account := range []string{"", busyKeyAcct} {
		for name, during := range overtake {
			t.Run(name+" during a start for "+account, func(t *testing.T) {
				m, e, _ := asideWorld(t)
				first := true
				m.SetSpeakerAccounts(func(context.Context) SpeakerAccounts {
					if first {
						first = false
						during(m)
					}
					return SpeakerAccounts{}
				})
				at := time.Now()
				newerStart(m)
				err := m.PlayAccount(context.Background(), publicList, account, PlayOptions{})
				if !errors.Is(err, ErrStartSuperseded) {
					t.Fatalf("err = %v, want ErrStartSuperseded", err)
				}
				if plays, _ := e.snapshot(); len(plays) != 0 || e.user() != busyKeyAcct {
					t.Fatalf("it went on: plays %v as %q", plays, e.user())
				}
				if _, _, ok := m.KeyAccountBusySince(at); ok {
					t.Fatal("its note counts for the newer one")
				}
				// Its cut waits for a song that never comes; a newer start's is its own.
				if armed := m.skipCutArmed(); armed != (name == "a newer start") {
					t.Fatalf("the skip cut is armed: %v", armed)
				}
			})
		}
	}
	t.Run("two starts", func(t *testing.T) {
		m, e, _ := asideWorld(t)
		inside := false
		m.SetSpeakerAccounts(func(context.Context) SpeakerAccounts {
			if !inside {
				inside = true
				startNow(t, m, newer, "")
			}
			return SpeakerAccounts{}
		})
		m.SetRecalling()
		if err := m.PlayAccount(context.Background(), publicList, "", PlayOptions{}); !errors.Is(err, ErrStartSuperseded) {
			t.Fatalf("err = %v", err)
		}
		if plays, _ := e.snapshot(); len(plays) != 1 || plays[0]["uri"] != newer {
			t.Fatalf("plays %v, want the newer start only", plays)
		}
	})
}

// The start's own marks and an input the speaker passes through while it wakes
// are no newer wish.
func TestStartIsNotOvertakenByItself(t *testing.T) {
	m, e, _ := asideWorld(t)
	m.SetSpeakerAccounts(func(context.Context) SpeakerAccounts {
		m.NoteInputChosen("AUX")
		m.setRecalling(false)
		return SpeakerAccounts{}
	})
	startNow(t, m, publicList, "")
	if plays, _ := e.snapshot(); len(plays) != 1 {
		t.Fatalf("plays %v", plays)
	}
}

// The switch to the free account fails: the phone loses the account, and that
// is what is said.
func TestFailedSwitchIsATakeover(t *testing.T) {
	for _, account := range []string{"", busyKeyAcct} {
		t.Run("for "+account, func(t *testing.T) {
			m, e, _ := asideWorld(t)
			e.stuck = busyKeyAcct
			at := startNow(t, m, publicList, account)
			if why, ok := m.AccountTakenOverSince(at); !ok || why != TookOverSwitchFailed {
				t.Fatalf("taken over: %q %v", why, ok)
			}
			if _, _, ok := m.KeyAccountBusySince(at); ok {
				t.Fatal("it says another account played")
			}
			if m.accountSetAside(busyOtherAcct) != "" {
				t.Fatal("the account that plays is set aside")
			}
		})
	}
}

// An engine that does not answer costs a start a moment, not five seconds.
func TestHangingEngineDelaysAStartBriefly(t *testing.T) {
	old := clusterStartTimeout
	clusterStartTimeout = 100 * time.Millisecond
	t.Cleanup(func() { clusterStartTimeout = old })
	if old < time.Second || old > 2*time.Second {
		t.Fatalf("the limit is %v", old)
	}
	m, e, _ := asideWorld(t)
	e.hang = 1500 * time.Millisecond
	began := time.Now()
	c := m.avoidBusyKeyAccount(context.Background(), m.chooseKeyAccount("", publicList, busyKeyAcct), publicList)
	if took := time.Since(began); took > time.Second || c.switchTo != "" {
		t.Fatalf("took %v, choice %+v", took, c)
	}
}

// A Web API that hangs says nothing about the list: a public playlist the
// speaker has not seen before stays with the stand-in.
func TestHangingWebAPIKeepsThePublicPlaylistWithTheStandIn(t *testing.T) {
	old := asideCheckBudget
	asideCheckBudget = 300 * time.Millisecond
	t.Cleanup(func() { asideCheckBudget = old })
	m, e, players := asideWorld(t)
	startNow(t, m, "spotify:album:0albumalbumalbumalbum1", "")
	players[busyKeyAcct] = "hang"
	startNow(t, m, publicList, "")
	if e.user() != busyOtherAcct {
		t.Fatalf("the busy account was taken back: %q", e.user())
	}
}

// Liked Songs of the account set aside never play as the stand-in, whose Liked
// Songs those would be.
func TestLikedSongsNeverPlayAsTheStandIn(t *testing.T) {
	cases := map[string]struct {
		broken func(m *Manager, e *busyEngine)
		want   error
	}{
		"the switch back fails": {func(_ *Manager, e *busyEngine) { e.stuck = busyOtherAcct }, ErrSpotifyNotReachable},
		"its login is unusable": {func(m *Manager, _ *busyEngine) { _ = os.Remove(filepath.Join(m.credStore, busyKeyAcct+".json")) }, ErrKeyAccountNoLogin},
		"it is free by now": {func(m *Manager, _ *busyEngine) {
			m.mu.Lock()
			m.accountPlans[busyKeyAcct] = rememberedPlan{Product: "free"}
			m.mu.Unlock()
		}, ErrKeyAccountNoLogin},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			m, e, _ := asideWorld(t)
			startNow(t, m, publicList, "")
			tc.broken(m, e)
			m.SetRecalling()
			m.ArmRecallCut()
			if err := m.PlayAccount(context.Background(), likedAlias, "", PlayOptions{}); !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if plays, _ := e.snapshot(); len(plays) != 1 {
				t.Fatalf("it played as %q: %v", e.user(), plays)
			}
			if m.skipCutArmed() {
				t.Fatal("the skip cut is still armed")
			}
		})
	}
}
