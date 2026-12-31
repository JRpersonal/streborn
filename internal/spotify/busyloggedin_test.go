package spotify

import (
	"context"
	"strings"
	"testing"
	"time"
)

// A start that names no account (POST /api/spotify/play, a key saved without
// one) must not take the session off the phone of the account logged in, where
// another household account can play instead (field test 2026-12-30: a playlist
// started from the app ended a podcast on a phone).
func TestStartWithoutAccountLeavesABusyAccountAlone(t *testing.T) {
	both := []string{busyKeyAcct, busyOtherAcct}
	cases := []struct {
		name     string
		cluster  string
		copies   []string
		players  map[string]string
		uri      string
		off      bool
		wantUser string
		wantTook string // AccountTakenOverSince, "" for none
	}{
		{name: "it plays on a phone: a free household account plays", cluster: phonePlaying, copies: both, uri: publicList, wantUser: busyOtherAcct},
		{name: "it plays on another speaker: the same", cluster: speakerTookIt, copies: both, uri: publicList, wantUser: busyOtherAcct},
		{name: "it is paused on the phone: as before", cluster: phonePaused, copies: both, uri: publicList, wantUser: busyKeyAcct},
		{name: "nothing plays: as before", cluster: nothingPlays, copies: both, uri: publicList, wantUser: busyKeyAcct},
		{name: "the engine has no cluster: as before", copies: both, uri: publicList, wantUser: busyKeyAcct},
		{name: "a private playlist: played on purpose, as before", cluster: phonePlaying, copies: both, uri: privateList, wantUser: busyKeyAcct, wantTook: TookOverOwnList},
		{name: "no other account stored: played on purpose, as before", cluster: phonePlaying, copies: []string{busyKeyAcct}, uri: publicList, wantUser: busyKeyAcct, wantTook: TookOverNoFreeAccount},
		{name: "the other account plays too: as before", cluster: phonePlaying, copies: both, players: map[string]string{busyOtherAcct: webPlaying}, uri: publicList, wantUser: busyKeyAcct, wantTook: TookOverNoFreeAccount},
		{name: "the check is switched off: as before", cluster: phonePlaying, copies: both, uri: publicList, off: true, wantUser: busyKeyAcct},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m, e, _ := newBusyWorld(t, busyWorld{active: busyKeyAcct, copies: tc.copies, plans: busyPremium,
				clusters: map[string]string{busyKeyAcct: tc.cluster, busyOtherAcct: nothingPlays}, players: tc.players})
			m.rememberAccountName(busyKeyAcct, "Alex")
			m.rememberAccountName(busyOtherAcct, "Sam")
			if tc.off {
				if err := m.SetBusyCheckEnabled(false); err != nil {
					t.Fatal(err)
				}
			}
			at := time.Now()
			if err := m.PlayAccount(context.Background(), tc.uri, "", PlayOptions{}); err != nil {
				t.Fatalf("PlayAccount: %v", err)
			}
			if got := e.user(); got != tc.wantUser {
				t.Fatalf("engine logged in as %q, want %q", got, tc.wantUser)
			}
			if plays, _ := e.snapshot(); len(plays) == 0 || plays[0]["uri"] != tc.uri {
				t.Fatalf("plays %v, want the list asked for", plays)
			}
			busy, as, ok := m.KeyAccountBusySince(at)
			if swapped := tc.wantUser != busyKeyAcct; ok != swapped || (ok && (busy != "Alex" || as != "Sam")) {
				t.Fatalf("KeyAccountBusySince = %q %q %v", busy, as, ok)
			}
			if why, took := m.AccountTakenOverSince(at); why != tc.wantTook || took != (tc.wantTook != "") {
				t.Fatalf("AccountTakenOverSince = %q %v, want %q", why, took, tc.wantTook)
			}
		})
	}
}

// Nothing plays elsewhere: the start asks nobody but the engine next door, so
// it is not slower than before.
func TestStartWithoutAccountAsksNobodyWhenNothingPlays(t *testing.T) {
	m, e, _ := newBusyWorld(t, busyWorld{active: busyKeyAcct, copies: []string{busyKeyAcct, busyOtherAcct}, plans: busyPremium,
		clusters: map[string]string{busyKeyAcct: nothingPlays}})
	m.SetSpeakerAccounts(func(context.Context) SpeakerAccounts {
		t.Error("the other speakers were asked")
		return SpeakerAccounts{}
	})
	if err := m.PlayAccount(context.Background(), publicList, "", PlayOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, mints := e.snapshot(); len(mints) != 0 {
		t.Fatalf("minted %v, want none", mints)
	}
}

// The log says it about the start, not about a key nobody pressed.
func TestStartWithoutAccountLogNamesNoKey(t *testing.T) {
	m, _, log := newBusyWorld(t, busyWorld{active: busyKeyAcct, copies: []string{busyKeyAcct, busyOtherAcct}, plans: busyPremium,
		clusters: map[string]string{busyKeyAcct: phonePlaying, busyOtherAcct: nothingPlays}})
	if err := m.PlayAccount(context.Background(), publicList, "", PlayOptions{}); err != nil {
		t.Fatal(err)
	}
	if s := log.String(); !strings.Contains(s, "the logged-in account is playing on another device; the start plays with") || strings.Contains(s, "the key's account is playing") {
		t.Fatal("the log line does not name the start")
	}
}

func TestElsewhere(t *testing.T) {
	kitchen := func(asked, answered int, playing bool) func(context.Context) SpeakerAccounts {
		return func(context.Context) SpeakerAccounts {
			return SpeakerAccounts{Asked: asked, Answered: answered,
				Accounts: []SpeakerAccount{{Account: strings.ToUpper(busyKeyAcct), Active: true, Playing: playing}}}
		}
	}
	cases := []struct {
		name     string
		active   string
		cluster  string
		speakers func(context.Context) SpeakerAccounts
		want     Elsewhere
	}{
		{name: "phone", active: busyKeyAcct, cluster: phonePlaying, want: Elsewhere{Known: true, Playing: true, DeviceType: "smartphone", STRSpeakerKnown: true}},
		{name: "phone paused", active: busyKeyAcct, cluster: phonePaused, want: Elsewhere{Known: true, STRSpeakerKnown: true}},
		{name: "nothing", active: busyKeyAcct, cluster: nothingPlays, want: Elsewhere{Known: true, STRSpeakerKnown: true}},
		{name: "an STR speaker", active: busyKeyAcct, cluster: speakerTookIt, speakers: kitchen(2, 1, true),
			want: Elsewhere{Known: true, Playing: true, DeviceType: "speaker", STRSpeaker: true, STRSpeakerKnown: true}},
		{name: "some other speaker", active: busyKeyAcct, cluster: speakerTookIt, speakers: kitchen(1, 1, false),
			want: Elsewhere{Known: true, Playing: true, DeviceType: "speaker", STRSpeakerKnown: true}},
		{name: "a speaker, and one of STR's did not answer", active: busyKeyAcct, cluster: speakerTookIt, speakers: kitchen(2, 1, false),
			want: Elsewhere{Known: true, Playing: true, DeviceType: "speaker"}},
		{name: "no cluster", active: busyKeyAcct, want: Elsewhere{Why: whyNoCluster}},
		{name: "not logged in", want: Elsewhere{Why: whyNotLoggedIn}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m, e, _ := newBusyWorld(t, busyWorld{active: tc.active, copies: []string{busyKeyAcct}, plans: busyPremium,
				clusters: map[string]string{busyKeyAcct: tc.cluster}})
			m.SetSpeakerAccounts(tc.speakers)
			if got := m.Elsewhere(context.Background()); got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
			if plays, mints := e.snapshot(); len(plays)+len(mints) != 0 {
				t.Fatalf("a question changed something: plays %v mints %v", plays, mints)
			}
		})
	}
}
