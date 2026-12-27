package spotify

import "strings"

// Whether a Spotify key that is about to be SAVED will play (#2434).
//
// The recall side has known for a long time which account a key plays with
// (keyaccount.go) and the apps badge a key whose account Spotify blocks
// (blockedaccounts.go, the desktop "Blocked" / "Sign in again" badges). The
// save side did not ask: a save of what plays stamped the logged-in account on
// the key, stored it, and the key showed the badge the moment it appeared
// (discussion #2434: the phone played to the speaker's own entry, the engine
// sat on a free account Spotify had refused, and the new key came up
// "Blocked" with no other account to fall back to).
//
// KeySaveBlock answers the save's question with the same facts the badge and
// the recall read, so a save is refused exactly when the key would be badged
// as silent: never on a guess, never for an account whose plan the speaker has
// not read, and never when the speaker's own fallback would play the key with
// another household account.

// The reasons KeySaveBlock names. The account-specific ones are the
// keyAcct* reasons of keyaccount.go ("refused", "free", "open").
const (
	// keySaveLoginRejected: Spotify refused the account's saved login and the
	// speaker set it aside (credreject.go); one tap on the (STR) entry logs it
	// in again.
	keySaveLoginRejected = "login-rejected"
)

// KeySaveBlock reports why a Spotify key saved under account and holding uri
// would stay silent when pressed, or "" when it plays (or nothing is known
// against it). The reasons:
//
//	login-rejected  Spotify refused the account's saved login (the badge's
//	                "Sign in again");
//	refused         Spotify refuses the account's audio keys here, and no
//	                other account the speaker knows to work would play the key;
//	free, open      a free plan, and the same: no account to fall back to.
//
// An empty account is the caller's question (a key with no account at all),
// answered "" here. Reads only what the speaker already holds, like the
// recall gate: nothing is asked of the engine or of Spotify.
func (m *Manager) KeySaveBlock(account, uri string) string {
	account = strings.TrimSpace(account)
	if account == "" {
		return ""
	}
	active := m.activeAccount()
	if m.rejectedLoginAccount(active) == account {
		return keySaveLoginRejected
	}
	c := m.chooseKeyAccount(account, uri, active)
	switch c.kase {
	case keyAcctNoneWorks, keyAcctOwnList, keyAcctNoLoginNoneWorks:
		return c.reason
	case keyAcctOwn:
		// An account's own list whose account has no stored login: when the
		// account logged in now is known not to work either, its reason is
		// the answer.
		if c.plays != "" && c.plays != c.key {
			if ok, why := m.accountWorks(c.plays, active); !ok && accountBlockedReason(why) {
				return why
			}
		}
	}
	return ""
}

// accountBlockedReason reports whether why (accountWorks' second answer) says
// the account is known not to play, as opposed to "plan never read".
func accountBlockedReason(why string) bool {
	return why == keyAcctRefused || why == keyAcctFree || why == keyAcctOpen
}
