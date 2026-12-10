package spotify

import "testing"

// A save is refused exactly when the key would come up badged as silent: the
// same facts the recall's account choice and the apps' badge read (#2434).
func TestKeySaveBlock(t *testing.T) {
	all := []string{keyOwner, loggedIn, thirdAcct}
	cases := []struct {
		name  string
		world keyAcctWorld
		key   string
		uri   string
		want  string
	}{
		{
			// The discussion #2434 speaker: the engine sat on a free account
			// Spotify had refused, and no other account was known to work.
			name:  "the refused free account logged in, nothing to fall back to",
			world: keyAcctWorld{copies: []string{keyOwner}, refused: []string{keyOwner}, plans: map[string]string{keyOwner: "free"}, active: keyOwner, fresh: "free"},
			key:   keyOwner, uri: plainList,
			want: keyAcctRefused,
		},
		{
			name:  "a free account logged in, nothing to fall back to",
			world: keyAcctWorld{copies: []string{keyOwner}, plans: map[string]string{keyOwner: "free"}, active: keyOwner, fresh: "free"},
			key:   keyOwner, uri: plainList,
			want: keyAcctFree,
		},
		{
			name:  "an open account counts as free",
			world: keyAcctWorld{copies: []string{keyOwner}, plans: map[string]string{keyOwner: "open"}, active: keyOwner},
			key:   keyOwner, uri: plainList,
			want: keyAcctOpen,
		},
		{
			name:  "a refused account whose key another stored Premium account plays: saved",
			world: keyAcctWorld{copies: all, refused: []string{keyOwner}, plans: map[string]string{keyOwner: "free", thirdAcct: "premium"}, active: keyOwner, fresh: "free"},
			key:   keyOwner, uri: plainList,
			want: "",
		},
		{
			name:  "the same account's Liked Songs never fall back: refused",
			world: keyAcctWorld{copies: all, refused: []string{keyOwner}, plans: map[string]string{thirdAcct: "premium"}, active: keyOwner},
			key:   keyOwner, uri: likedList,
			want: keyAcctRefused,
		},
		{
			name:  "a Premium account that plays: saved",
			world: keyAcctWorld{copies: all, plans: map[string]string{keyOwner: "premium"}, active: keyOwner, fresh: "premium"},
			key:   keyOwner, uri: plainList,
			want: "",
		},
		{
			name:  "an account whose plan was never read: saved, never a guess",
			world: keyAcctWorld{copies: []string{keyOwner}, active: keyOwner},
			key:   keyOwner, uri: plainList,
			want: "",
		},
		{
			name:  "a login Spotify rejected: refused until it is logged in again",
			world: keyAcctWorld{copies: []string{keyOwner, loggedIn}, rejected: keyOwner, plans: map[string]string{loggedIn: "premium"}, active: loggedIn, fresh: "premium"},
			key:   keyOwner, uri: plainList,
			want: keySaveLoginRejected,
		},
		{
			name:  "no stored login for the key's account, the logged-in one is refused: refused",
			world: keyAcctWorld{copies: []string{loggedIn}, refused: []string{loggedIn}, plans: map[string]string{loggedIn: "premium"}, active: loggedIn},
			key:   keyOwner, uri: plainList,
			want: keyAcctRefused,
		},
		{
			name:  "no stored login for the key's account, the logged-in one works: saved",
			world: keyAcctWorld{copies: []string{loggedIn}, plans: map[string]string{loggedIn: "premium"}, active: loggedIn, fresh: "premium"},
			key:   keyOwner, uri: plainList,
			want: "",
		},
		{
			name:  "no account at all is the caller's question",
			world: keyAcctWorld{refused: []string{loggedIn}, active: loggedIn},
			key:   "", uri: plainList,
			want: "",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := keyAcctManager(t, c.world)
			if got := m.KeySaveBlock(c.key, c.uri); got != c.want {
				t.Fatalf("KeySaveBlock(%q, %q) = %q, want %q", c.key, c.uri, got, c.want)
			}
		})
	}
}

// The save gate and the badge answer alike: whenever blockedAccounts says a
// key of the account plays anyway, the save goes through.
func TestKeySaveBlockAgreesWithTheBadge(t *testing.T) {
	worlds := map[string]keyAcctWorld{
		"a third account plays for both": {
			copies:  []string{keyOwner, loggedIn, thirdAcct},
			refused: []string{keyOwner, loggedIn},
			plans:   map[string]string{keyOwner: "premium", loggedIn: "free", thirdAcct: "premium"},
			active:  loggedIn,
			fresh:   "free",
		},
		"nothing plays for either": {
			copies:  []string{keyOwner, loggedIn},
			refused: []string{keyOwner, loggedIn},
			plans:   map[string]string{keyOwner: "premium", loggedIn: "free"},
			active:  loggedIn,
			fresh:   "free",
		},
	}
	for name, w := range worlds {
		t.Run(name, func(t *testing.T) {
			m := keyAcctManager(t, w)
			list := m.blockedAccounts(loggedIn)
			if len(list) == 0 {
				t.Fatal("no blocked account listed; the world is wrong")
			}
			for _, b := range list {
				got := m.KeySaveBlock(b.Account, plainList)
				if b.KeysPlay && got != "" {
					t.Errorf("%s: the badge says its keys play, the save refuses with %q", b.Account, got)
				}
				if !b.KeysPlay && got == "" {
					t.Errorf("%s: the badge says its keys stay silent, the save goes through", b.Account)
				}
			}
		})
	}
}
