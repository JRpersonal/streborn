package spotify

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// The Spotify page names every account Spotify blocks on the speaker, not only
// the one logged in now (Jens, 2026-12-07).
func TestBlockedAccountsListsEveryBlockedAccount(t *testing.T) {
	cases := []struct {
		name  string
		world keyAcctWorld
		want  []BlockedAccount
	}{
		{
			name:  "nothing blocked",
			world: keyAcctWorld{active: loggedIn, copies: []string{loggedIn}},
			want:  nil,
		},
		{
			name: "a refused account that is not logged in is listed",
			world: keyAcctWorld{
				active: loggedIn, copies: []string{loggedIn, keyOwner},
				refused: []string{keyOwner},
				plans:   map[string]string{keyOwner: "premium"},
			},
			want: []BlockedAccount{{Account: keyOwner, Kind: blockedRefused, Premium: true}},
		},
		{
			name: "the logged-in account and another, in id order, the free one marked",
			world: keyAcctWorld{
				active:  loggedIn,
				refused: []string{thirdAcct, loggedIn},
				plans:   map[string]string{thirdAcct: "free"},
			},
			want: []BlockedAccount{
				{Account: loggedIn, Kind: blockedRefused},
				{Account: thirdAcct, Kind: blockedRefused, Free: true},
			},
		},
		{
			// The plan is read only while an account is logged in, so a
			// Premium that ran out since still reads Premium: the apps say
			// a lapsed Premium looks the same (#2318).
			name: "a refused account whose stored plan is Premium is marked so, a fresh free plan wins",
			world: keyAcctWorld{
				active: loggedIn, fresh: "free", copies: []string{loggedIn, keyOwner},
				refused: []string{keyOwner, loggedIn},
				plans:   map[string]string{keyOwner: "premium", loggedIn: "premium"},
			},
			want: []BlockedAccount{
				{Account: keyOwner, Kind: blockedRefused, Premium: true},
				{Account: loggedIn, Kind: blockedRefused, Free: true},
			},
		},
		{
			name:  "the free-account log line marks the logged-in account free",
			world: keyAcctWorld{active: loggedIn, refused: []string{loggedIn}, freeLog: true},
			want:  []BlockedAccount{{Account: loggedIn, Kind: blockedRefused, Free: true}},
		},
		{
			name:  "a rejected login is listed first and once",
			world: keyAcctWorld{active: "", rejected: keyOwner, refused: []string{keyOwner, thirdAcct}},
			want: []BlockedAccount{
				{Account: keyOwner, Kind: blockedLoginRejected},
				{Account: thirdAcct, Kind: blockedRefused},
			},
		},
		{
			name:  "a rejected login whose account is logged in again is not listed",
			world: keyAcctWorld{active: keyOwner, rejected: keyOwner},
			want:  nil,
		},
		{
			// #2318: the recall gate refuses the logged-in free account's
			// keys before the engine is asked, so refused.json never lists
			// it again once emptied, and its keys lost their badge.
			name:  "the logged-in account read free in this run is listed free without a recorded refusal",
			world: keyAcctWorld{active: loggedIn, fresh: "free", copies: []string{loggedIn}, plans: map[string]string{loggedIn: "free"}},
			want:  []BlockedAccount{{Account: loggedIn, Kind: blockedRefused, Free: true}},
		},
		{
			name:  "the logged-in account remembered as open is listed free, after the refused ones",
			world: keyAcctWorld{active: loggedIn, refused: []string{thirdAcct}, plans: map[string]string{loggedIn: "open", thirdAcct: "premium"}},
			want: []BlockedAccount{
				{Account: thirdAcct, Kind: blockedRefused, Premium: true},
				{Account: loggedIn, Kind: blockedRefused, Free: true},
			},
		},
		{
			name:  "the free-account log line alone lists the logged-in account free",
			world: keyAcctWorld{active: loggedIn, freeLog: true},
			want:  []BlockedAccount{{Account: loggedIn, Kind: blockedRefused, Free: true}},
		},
		{
			name:  "a fresh Premium read wins over a remembered free plan",
			world: keyAcctWorld{active: loggedIn, fresh: "premium", plans: map[string]string{loggedIn: "free"}},
			want:  nil,
		},
		{
			// Only the logged-in account: another one's free plan is a
			// remembered one, and pressing its key records the refusal.
			name:  "another account's remembered free plan is not listed",
			world: keyAcctWorld{active: loggedIn, fresh: "premium", copies: []string{loggedIn, keyOwner}, plans: map[string]string{keyOwner: "free", loggedIn: "premium"}},
			want:  nil,
		},
		{
			name:  "nobody logged in: nothing listed for a free plan",
			world: keyAcctWorld{plans: map[string]string{keyOwner: "free"}},
			want:  nil,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := keyAcctManager(t, tc.world)
			got := m.blockedAccounts(tc.world.active)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("blockedAccounts = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// A rejected login stops being listed once a newer login of the same account
// sits on the speaker (a tap since, or a copy from another speaker), and stays
// listed while only the very login Spotify refused is there.
func TestRejectedLoginClearsWithANewerLogin(t *testing.T) {
	m := keyAcctManager(t, keyAcctWorld{rejected: keyOwner})
	if got := m.rejectedLoginAccount(""); got != keyOwner {
		t.Fatalf("rejectedLoginAccount = %q with only the refused login set aside", got)
	}
	// The same blob back in the account store is still the refused login.
	writeAccountCopy(t, m, keyOwner, []byte(keyOwner+"-login"))
	if got := m.rejectedLoginAccount(""); got != keyOwner {
		t.Fatalf("rejectedLoginAccount = %q with the refused login copied back", got)
	}
	// A newer login of the account is one Spotify has not refused.
	writeAccountCopy(t, m, keyOwner, []byte(keyOwner+"-newer"))
	if got := m.rejectedLoginAccount(""); got != "" {
		t.Errorf("rejectedLoginAccount = %q with a newer login stored", got)
	}

	// The same through state.json, the engine's own store.
	m2 := keyAcctManager(t, keyAcctWorld{rejected: thirdAcct})
	state, _ := json.Marshal(map[string]any{"credentials": storedCredential{Username: thirdAcct, Data: []byte("fresh")}})
	if err := os.WriteFile(filepath.Join(m2.configDir, "state.json"), state, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := m2.rejectedLoginAccount(""); got != "" {
		t.Errorf("rejectedLoginAccount = %q with a fresh login in state.json", got)
	}
}

// /spotify/info carries the list by id, and leaves it out when nothing is
// blocked, so an app reads "no badge" exactly as from an older agent.
func TestSpotifyInfoCarriesBlockedAccounts(t *testing.T) {
	m, _, cleanup := mockLibrespot(t) // the mock engine is logged in as "u"
	defer cleanup()
	noBackgroundRead(m)

	read := func() map[string]json.RawMessage {
		w := httptest.NewRecorder()
		m.ServeInfo(w, httptest.NewRequest("GET", "/spotify/info", nil))
		var got map[string]json.RawMessage
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatalf("not JSON: %v (%s)", err, w.Body.String())
		}
		return got
	}
	if raw, ok := read()["blockedAccounts"]; ok {
		t.Fatalf("blockedAccounts = %s with nothing blocked, want it left out", raw)
	}

	m.markAccountRefused(otherUser)
	raw, ok := read()["blockedAccounts"]
	if !ok {
		t.Fatal("blockedAccounts missing for an account Spotify refuses")
	}
	var list []BlockedAccount
	if err := json.Unmarshal(raw, &list); err != nil {
		t.Fatal(err)
	}
	want := []BlockedAccount{{Account: otherUser, Kind: blockedRefused}}
	if !reflect.DeepEqual(list, want) {
		t.Errorf("blockedAccounts = %+v, want %+v", list, want)
	}
}

// /spotify/info says the agent judges a Spotify key before storing it (#2434),
// so the desktop app trusts a save that went through instead of guessing from
// the account logged in now.
func TestSpotifyInfoSaysKeySavesAreJudged(t *testing.T) {
	m, _, cleanup := mockLibrespot(t)
	defer cleanup()
	noBackgroundRead(m)

	w := httptest.NewRecorder()
	m.ServeInfo(w, httptest.NewRequest("GET", "/spotify/info", nil))
	var got struct {
		KeySaveGate *bool `json:"keySaveGate"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("not JSON: %v (%s)", err, w.Body.String())
	}
	if got.KeySaveGate == nil || !*got.KeySaveGate {
		t.Fatalf("keySaveGate = %v, want true", got.KeySaveGate)
	}
}

// keysPlay says whether a key saved under a blocked account plays anyway, with
// another account the speaker knows to work, so the desktop app's red badge on
// a key (#2353) goes only on keys that stay silent.
func TestBlockedAccountsSayWhetherTheirKeysPlay(t *testing.T) {
	premium := map[string]string{keyOwner: "premium", loggedIn: "premium", thirdAcct: "premium"}
	cases := []struct {
		name  string
		world keyAcctWorld
		want  bool
	}{
		{
			name:  "the logged-in account works: the key plays with it",
			world: keyAcctWorld{active: loggedIn, fresh: "premium", copies: []string{keyOwner, loggedIn}, refused: []string{keyOwner}, plans: premium},
			want:  true,
		},
		{
			name:  "another stored account works: the key switches to it",
			world: keyAcctWorld{active: loggedIn, copies: []string{keyOwner, loggedIn, thirdAcct}, refused: []string{keyOwner, loggedIn}, plans: premium},
			want:  true,
		},
		{
			name:  "no account known to work: silent",
			world: keyAcctWorld{active: loggedIn, copies: []string{keyOwner, loggedIn}, refused: []string{keyOwner, loggedIn}, plans: premium},
			want:  false,
		},
		{
			name:  "the logged-in account's plan was never read: silent, no guess",
			world: keyAcctWorld{active: loggedIn, copies: []string{keyOwner, loggedIn}, refused: []string{keyOwner}, plans: map[string]string{keyOwner: "premium"}},
			want:  false,
		},
		{
			name:  "no stored login of the key's account: it plays with the working logged-in one",
			world: keyAcctWorld{active: loggedIn, fresh: "premium", copies: []string{loggedIn}, refused: []string{keyOwner}, plans: premium},
			want:  true,
		},
		{
			name:  "a rejected login with nobody logged in: silent",
			world: keyAcctWorld{rejected: keyOwner, copies: []string{keyOwner}, plans: premium},
			want:  false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := keyAcctManager(t, tc.world)
			var got *BlockedAccount
			list := m.blockedAccounts(tc.world.active)
			for i := range list {
				if list[i].Account == keyOwner {
					got = &list[i]
				}
			}
			if got == nil {
				t.Fatalf("keyOwner not listed: %+v", list)
			}
			if got.KeysPlay != tc.want {
				t.Errorf("keysPlay = %v, want %v (%+v)", got.KeysPlay, tc.want, list)
			}
		})
	}
}

// #2318, "Bose 1": a key saved under the free account logged in now carries
// the badge exactly while no other account here would play it.
func TestFreeLoggedInAccountSaysWhetherItsKeysPlay(t *testing.T) {
	cases := []struct {
		name  string
		world keyAcctWorld
		want  bool
	}{
		{
			name:  "no other account known to work: silent",
			world: keyAcctWorld{active: keyOwner, fresh: "free", copies: []string{keyOwner}, plans: map[string]string{keyOwner: "free"}},
			want:  false,
		},
		{
			name:  "a stored Premium account plays the key instead",
			world: keyAcctWorld{active: keyOwner, fresh: "free", copies: []string{keyOwner, thirdAcct}, plans: map[string]string{keyOwner: "free", thirdAcct: "premium"}},
			want:  true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := keyAcctManager(t, tc.world)
			list := m.blockedAccounts(tc.world.active)
			if len(list) != 1 || list[0].Account != keyOwner || !list[0].Free {
				t.Fatalf("blockedAccounts = %+v, want the free logged-in account alone", list)
			}
			if list[0].KeysPlay != tc.want {
				t.Errorf("keysPlay = %v, want %v", list[0].KeysPlay, tc.want)
			}
		})
	}
}
