package spotify

import (
	"path/filepath"
	"sort"
	"strings"
)

// Which of the speaker's Spotify accounts Spotify blocks, for the apps to name.
//
// accountRefused on /spotify/info is about the account the engine is logged in
// as NOW, which is the right thing for the now-playing notice and the wrong one
// for the Spotify page: a household with two accounts whose second one Spotify
// refuses saw nothing at all while the first was logged in, and could not tell
// which account the keys that stayed silent belonged to (Jens, 2026-12-07: the
// Spotify tab has to show WHICH account is blocked, and ask its owner to tell
// Spotify). So the reply also lists every account the speaker knows to be
// blocked, by id, and the apps print the account's NAME (accountNames), never
// the id (#2318).
//
// Two kinds, because the way on differs:
//
//	refused        Spotify refused the audio keys for the account on this
//	               engine and it has not played here since (refused.json,
//	               accountrefused.go), or the account logged in now while
//	               its plan is free or open, which never gets as far as a
//	               refusal (freeActiveAccountLocked). Free marks one whose plan the speaker
//	               knows to be free or open: Premium is the cure for that one,
//	               not Spotify support. Premium marks one whose stored plan
//	               reads Premium. The speaker learns an account's plan only
//	               when that account is logged in on it, so an account whose
//	               Premium ran out while another one was logged in still
//	               reads Premium; the apps then add that a lapsed Premium
//	               looks the same.
//	loginRejected  Spotify refused the account's saved login and the speaker
//	               set it aside (credreject.go). One tap on the speaker's
//	               (STR) entry in the Spotify app with that account logs it in
//	               again. The speaker keeps only the most recently refused
//	               login, so this names one account at most.
//	noLogin        a Spotify key on the speaker is saved under the account,
//	               and the speaker holds no usable login of it: Spotify
//	               ended it before the one loginRejected names, or the
//	               speaker never had one (keyloginmissing.go). The key plays
//	               with the account logged in now, which can open a public
//	               playlist but not the key's account's private ones, and
//	               the same tap as for loginRejected brings the account in.
//	               Listed while somebody is logged in, and while nobody is
//	               although the speaker keeps a login (savedloginblocked.go).
//
// Each entry also says whether a key saved under the account plays anyway
// (keysPlay): the recall plays such a key with another account the speaker
// knows to work (keyaccount.go), so the desktop app's red badge on a key
// (#2353) goes only on keys that really stay silent. A key holding the
// account's own list (Liked Songs) never falls back; the app tells that one
// apart by the key's URI, so the answer here is for a key with any other list.
//
// Nothing here is written or fetched: refused.json and plans.json are already
// in memory once read, and the login check reads the set-aside backup, which
// is absent on nearly every speaker (one failed open per reply).

const (
	blockedRefused       = "refused"
	blockedLoginRejected = "loginRejected"
	blockedNoLogin       = "noLogin"
)

// BlockedAccount is one account the speaker knows Spotify blocks. Account is
// the id the names are filed under; the apps never print it.
type BlockedAccount struct {
	Account string `json:"account"`
	Kind    string `json:"kind"`
	Free    bool   `json:"free,omitempty"`
	// Premium marks a refused account whose stored plan is Premium. That plan
	// may be out of date (it is read only while the account is logged in),
	// so the apps say a lapsed Premium shows up the same way.
	Premium bool `json:"premium,omitempty"`
	// KeysPlay is true when a key saved under this account plays anyway, with
	// another account the speaker knows to work: the choice a recall makes
	// now (chooseKeyAccount). It does not hold for a key with the account's
	// own list (Liked Songs), which the app tells apart by the key's URI.
	// For a noLogin account on a signed-out speaker it is also true when a
	// start would sign in with a login kept here: nothing says it fails.
	KeysPlay bool `json:"keysPlay,omitempty"`
}

// blockedAccounts lists what the speaker knows Spotify blocks, the login
// refusal first (its step is the one the owner can take at once), then the
// key accounts without a login here, then the refused accounts in id order, then the logged-in account when only its free
// plan stands in its way, so two replies list the same thing the same way. active is the account the engine is logged in as now ("" for none or
// unknown). An account whose login Spotify rejected is not listed again as
// refused: until it is logged in again, the login is what stands in its way.
func (m *Manager) blockedAccounts(active string) []BlockedAccount {
	active = strings.TrimSpace(active)
	var out []BlockedAccount
	rejected := m.rejectedLoginAccount(active)
	if rejected != "" {
		out = append(out, BlockedAccount{Account: rejected, Kind: blockedLoginRejected})
	}
	m.mu.Lock()
	m.loadRefusedAccountsLocked()
	// A key's account without a login, after the rejected one (its step is
	// the same tap) and before the refusals. A refused account stays listed
	// as refused: Spotify's refusal of its audio is what stands in its way
	// even with a login.
	skip := map[string]bool{rejected: true}
	for id := range m.refusedAccounts {
		skip[id] = true
	}
	m.mu.Unlock()
	for _, id := range m.keyAccountsWithoutLogin(active, skip) {
		out = append(out, BlockedAccount{Account: id, Kind: blockedNoLogin})
	}
	m.mu.Lock()
	m.loadRefusedAccountsLocked()
	ids := make([]string, 0, len(m.refusedAccounts))
	for id := range m.refusedAccounts {
		if id != rejected {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	for _, id := range ids {
		plan := m.accountPlanLocked(id, active)
		out = append(out, BlockedAccount{
			Account: id,
			Kind:    blockedRefused,
			Free:    plan == keyAcctFree || plan == keyAcctOpen,
			Premium: plan == keyAcctPremium,
		})
	}
	if free := m.freeActiveAccountLocked(active, rejected); free != "" {
		out = append(out, BlockedAccount{Account: free, Kind: blockedRefused, Free: true})
	}
	m.mu.Unlock()
	// After the unlock: chooseKeyAccount and accountWorks take m.mu.
	for i := range out {
		out[i].KeysPlay = m.keyPlaysElsewhere(out[i].Account, active)
		if active == "" && out[i].Kind == blockedNoLogin {
			out[i].KeysPlay = m.savedLoginBlocked(active) == ""
		}
	}
	return out
}

// freeActiveAccountLocked names the account logged in now when the speaker
// knows its plan to be free or open and refused.json does not list it yet: ""
// otherwise. Caller holds m.mu, with the refusals loaded.
//
// refused.json alone was not enough for a free account (#2318). The recall
// gate refuses a key of the logged-in free account before the speaker is
// woken (PremiumRequired, "recall needs Premium, not waking the speaker"), so
// the engine never asks for an audio key and the refusal is never recorded.
// Once refused.json was emptied (the one-time reset of refusalreset.go after
// v1.16.0, or an account that played once and lapsed to free since), that key
// lost its badge for good, and a press only brought back the short "needs
// Premium" outcome. The plan is the speaker's own knowledge, so the entry goes
// by itself the moment Spotify reports Premium for the account.
//
// Only the logged-in account: its plan is the one the gate judges, read in
// this engine run or, until then, remembered and not yet disproved by audio
// (accountPlanLocked). Another account's free plan is a
// remembered one that may be out of date; a press of its key switches the
// engine to it, which then either records the refusal in refused.json or
// makes it the logged-in account this function reads.
func (m *Manager) freeActiveAccountLocked(active, rejected string) string {
	if active == "" || active == rejected {
		return ""
	}
	if _, listed := m.refusedAccounts[active]; listed {
		return ""
	}
	if plan := m.accountPlanLocked(active, active); plan != keyAcctFree && plan != keyAcctOpen {
		return ""
	}
	return active
}

// keyPlaysElsewhere reports whether a key saved under account, holding a list
// any account can play, plays with another account the speaker knows to work:
// the recall's fallback (keyAcctUseLoggedIn, keyAcctUseStored), or a key whose
// account has no stored login and therefore plays with the logged-in one, when
// that one works. Reads what chooseKeyAccount reads, nothing more.
func (m *Manager) keyPlaysElsewhere(account, active string) bool {
	c := m.chooseKeyAccount(account, "", active)
	if c.plays == "" || c.plays == c.key {
		return false
	}
	if c.fallback() {
		return true
	}
	ok, _ := m.accountWorks(c.plays, active)
	return ok
}

// rejectedLoginAccount names the account whose saved login Spotify refused and
// the speaker set aside, while that account still has no login Spotify takes:
// "" once the engine is logged in as it again (active), or once a newer login
// of the same account sits on the speaker (a tap since, or a copy from another
// speaker). "" too when no login was ever refused here.
func (m *Manager) rejectedLoginAccount(active string) string {
	cred, ok := readCredentialFile(filepath.Join(m.configDir, rejectedCredentialFile))
	if !ok {
		return ""
	}
	user := cred.Username
	if user == active {
		return ""
	}
	if st, ok := m.readStateCredential(); ok && strings.TrimSpace(st.Username) == user && !m.isRejectedCredential(st) {
		return ""
	}
	if m.credStore != "" {
		if c, ok := readCredentialFile(filepath.Join(m.credStore, sanitizeUser(user)+".json")); ok &&
			c.Username == user && !m.isRejectedCredential(c) {
			return ""
		}
	}
	if c, ok := readCredentialFile(filepath.Join(m.configDir, "credentials.json")); ok &&
		c.Username == user && !m.isRejectedCredential(c) {
		return ""
	}
	return user
}
