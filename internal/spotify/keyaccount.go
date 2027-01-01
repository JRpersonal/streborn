package spotify

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/JRpersonal/streborn/anonymise"
)

// Which account a Spotify key plays with.
//
// Every Spotify key keeps the account it was saved under, and a recall
// switches the engine to that account's stored login first (accounts.go,
// "Multi-account credential swap"). In a household with two Premium accounts
// that is what keeps each person's playlists under their own account, so a key
// never takes over the other person's phone session.
//
// It goes wrong when the key's account cannot stream on (STR) at all: Spotify
// refuses its audio keys (the PlayPlay cohort, docs/streaming/spotify.md
// "Known limitation"), or it is a free account. Switching to it then stops
// whatever played, restarts the engine and ends in the refusal notice, while
// another account of the same household could have played the key. So a key
// whose account is KNOWN not to work plays with one that is known to work:
//
//  1. the account logged in now, when it works (no switch, no restart);
//  2. otherwise another account the speaker holds a login for and knows to
//     work, the first in name order so the choice is stable;
//  3. otherwise nothing changes: the recall switches to the key's account as
//     it always did, and the refusal or free-account notice explains it.
//
// The press that first meets Spotify's refusal of the key's account, before
// anything is recorded against it, plays the key once more with an account
// that works instead of staying silent (keyrefusedreplay.go, #2534).
//
// "Known not to work" is what the speaker has seen for that account, not a
// guess: the refusal recorded in refused.json (accountrefused.go, cleared by
// the first audio that account plays), or a free/open plan, fresh for the
// account logged in and remembered in plans.json for the others. "Known to
// work" is the opposite and also needs a known plan: not refused and a plan
// that is not free/open. An account whose plan the speaker has never read is
// neither, so its keys switch to it as before and it is never picked as the
// account to fall back to. The plan of a stored login that never played here is
// read in the background (accountplanlearn.go), so that does not stay so.
//
// A key whose account has no usable stored login plays with the logged-in
// account, unless that one is known not to work: then with another stored
// account that is, or not at all (keywithoutlogin.go).
//
// Unchanged on purpose: a key without an account, and a key
// holding the account's OWN list (Liked Songs, the collection), which under
// another account would play that person's list instead. What a save stores is
// not touched either: a key keeps the account it was saved under, so the key
// goes back to its own account by itself once that account plays again (a tap
// on the (STR) entry from its phone clears the refusal and re-reads the plan),
// and a press retries the account once a day (keyaccountretest.go).

// The cases a key's account choice is logged and reported under.
const (
	// keyAcctOwn: the key plays under its own account, exactly as before.
	// Not logged: it is the normal case and "spotify: recall start" says it.
	keyAcctOwn = "key-account"
	// keyAcctUseLoggedIn: the key's account cannot play, the logged-in one
	// can, so the key plays with it and nothing switches.
	keyAcctUseLoggedIn = "fallback-to-logged-in-account"
	// keyAcctUseStored: neither the key's nor the logged-in account can play,
	// another stored account can, and the recall switches to that one.
	keyAcctUseStored = "fallback-to-stored-account"
	// keyAcctNoneWorks: the key's account cannot play and no account the
	// speaker knows to work exists; the recall switches to the key's account
	// as before and the notice explains the refusal.
	keyAcctNoneWorks = "no-working-account"
	// keyAcctOwnList: the key's account cannot play, but the key holds that
	// account's own list (Liked Songs), which another account cannot play as
	// the same list. As before.
	keyAcctOwnList = "key-holds-the-accounts-own-list"
	// keyAcctNoLoginUseStored: the key's account has no login here, the
	// logged-in account cannot play, another stored account can, and the
	// recall switches to that one (keywithoutlogin.go).
	keyAcctNoLoginUseStored = "no-login-fallback-to-stored-account"
	// keyAcctNoLoginNoneWorks: the same with no such stored account.
	keyAcctNoLoginNoneWorks = "no-login-no-working-account"
)

// Why an account cannot play, as the choice reports it.
const (
	keyAcctRefused = "refused" // Spotify refused its audio keys (refused.json)
	keyAcctFree    = "free"    // plan free
	keyAcctOpen    = "open"    // plan open (Spotify's other free tier)
	// keyAcctPremium is not a reason an account cannot play: blockedAccounts
	// marks a refused account with it, because that plan may have run out.
	keyAcctPremium = "premium"
	// keyAcctPlanUnknown says nothing either way: the plan was never read.
	keyAcctPlanUnknown = "plan-unknown"
)

// keyAccountChoice is the answer for one key.
type keyAccountChoice struct {
	// key is the account the key was saved under, active the account logged
	// in when the choice was made.
	key, active string
	// switchTo is the account switchAccountFrom is asked for; "" means no
	// switch at all (the logged-in account plays the key).
	switchTo string
	// plays is the account the key will play with as far as the speaker can
	// tell before the engine has answered.
	plays string
	// kase is one of the keyAcct* cases above.
	kase string
	// reason is why the key's account was passed over ("refused", "free",
	// "open"), "" in the keyAcctOwn case. In the two no-login cases it is why
	// the logged-in account was.
	reason string
	// next is what a keyAcctNoLoginNoneWorks press does (keywithoutlogin.go),
	// for the log; "" in every other case.
	next string
	// busy is the account that was playing on another device when the key
	// played with another one instead (busyaccount.go), "" otherwise.
	busy string
	// verdict is what the busy check found out about the account it was asked
	// for (busyUnknown when it did not ask).
	verdict busyVerdict
}

// fallback reports whether the key plays with an account other than its own
// because its own cannot, or has no login here while the logged-in one cannot.
func (c keyAccountChoice) fallback() bool {
	return c.kase == keyAcctUseLoggedIn || c.kase == keyAcctUseStored || c.kase == keyAcctNoLoginUseStored
}

// noLogin reports whether the key's account has no login here and the
// logged-in account, which would play the key, is known not to work.
func (c keyAccountChoice) noLogin() bool {
	return c.kase == keyAcctNoLoginUseStored || c.kase == keyAcctNoLoginNoneWorks
}

// chooseKeyAccount decides which account a key saved under key plays with,
// with active the account logged in now ("" when unknown). Reads only what the
// speaker already holds (memory, refused.json, plans.json and the stored
// logins): it never asks the engine or Spotify, so the recall gate can ask it
// before the speaker is woken, and both recall paths get the same answer.
func (m *Manager) chooseKeyAccount(key, uri, active string) keyAccountChoice {
	key, active = strings.TrimSpace(key), strings.TrimSpace(active)
	c := keyAccountChoice{key: key, active: active, switchTo: key, plays: key, kase: keyAcctOwn}
	if key == "" {
		c.plays = active
		return c
	}
	if key != active {
		// No login to switch to: it plays with the logged-in account already
		// (switchAccountFrom), unless that one is known not to work.
		if !m.hasUsableAccountCopy(key) {
			c.plays = active
			return m.chooseWithoutLogin(c, uri)
		}
	}
	works, why := m.accountWorks(key, active)
	if works || (why != keyAcctRefused && why != keyAcctFree && why != keyAcctOpen) {
		// Works, or nothing is known against it (plan never read): its own.
		return c
	}
	c.reason = why
	if accountBoundKeyURI(uri) {
		c.kase = keyAcctOwnList
		return c
	}
	if active != "" && active != key {
		if ok, _ := m.accountWorks(active, active); ok {
			c.kase, c.switchTo, c.plays = keyAcctUseLoggedIn, "", active
			return c
		}
	}
	if other := m.workingStoredAccount(key, active); other != "" {
		c.kase, c.switchTo, c.plays = keyAcctUseStored, other, other
		return c
	}
	c.kase = keyAcctNoneWorks
	return c
}

// workingStoredAccount is the first stored account in name order, other than
// key and active, that is known to work and has a login a switch can use; ""
// when there is none.
func (m *Manager) workingStoredAccount(key, active string) string {
	for _, other := range m.storedAccounts() {
		if other == key || other == active {
			continue
		}
		if ok, _ := m.accountWorks(other, active); ok && m.hasUsableAccountCopy(other) {
			return other
		}
	}
	return ""
}

// accountWorks reports whether account is known to stream on this engine, and
// when it is not, why: "refused", "free", "open", or "plan-unknown" when the
// speaker has never read its plan (which says nothing either way). active is
// the account logged in now, whose plan read in this engine process counts
// before the remembered one, and whose free-account log line counts as free.
func (m *Manager) accountWorks(account, active string) (bool, string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.loadRefusedAccountsLocked()
	if _, refused := m.refusedAccounts[account]; refused {
		return false, keyAcctRefused
	}
	switch plan := m.accountPlanLocked(account, active); plan {
	case "":
		return false, keyAcctPlanUnknown
	case keyAcctFree, keyAcctOpen:
		return false, plan
	}
	return true, ""
}

// accountPlanLocked is the plan the speaker knows for account: for the account
// logged in now (active), the plan read in this engine process or its
// free-account log line; otherwise the plan remembered in plans.json. "" when
// the speaker has never read it, and when the account is remembered as free but
// its music plays in this engine run: a free account gets no audio here, so
// that memory is out of date (a plan upgraded since). Caller holds m.mu.
func (m *Manager) accountPlanLocked(account, active string) string {
	plan := ""
	if account == active && m.productUser == account {
		// The fresh plan belongs to productUser alone (noteEngineAccount
		// drops it on every change of account).
		plan = m.productType
	}
	if account == active && m.sawFreeAccountLog {
		plan = keyAcctFree
	}
	if plan == "" {
		m.loadAccountPlansLocked()
		plan = m.accountPlans[account].Product
		if planIsFree(plan) && account == active && m.productUser == account && m.audioThisLogin {
			plan = ""
		}
	}
	return plan
}

// storedAccounts lists the accounts the speaker holds a login copy for, in
// name order. The account comes from inside the copy, the name the plans and
// refusals are filed under; a copy whose file name does not match it is not
// the one a switch would read, and is left out.
func (m *Manager) storedAccounts() []string {
	if m.credStore == "" {
		return nil
	}
	entries, err := os.ReadDir(m.credStore)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() || !isCredentialCopy(e.Name()) {
			continue
		}
		cred, ok := readCredentialFile(filepath.Join(m.credStore, e.Name()))
		if !ok || sanitizeUser(cred.Username)+".json" != e.Name() {
			continue
		}
		out = append(out, cred.Username)
	}
	sort.Strings(out)
	return out
}

// readCredentialFile reads one stored login copy. ok is false for anything
// that is not a usable copy with an account name in it.
func readCredentialFile(path string) (storedCredential, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return storedCredential{}, false
	}
	var cred storedCredential
	if json.Unmarshal(data, &cred) != nil || strings.TrimSpace(cred.Username) == "" || len(cred.Data) == 0 {
		return storedCredential{}, false
	}
	cred.Username = strings.TrimSpace(cred.Username)
	return cred, true
}

// likedSongsAlias is the playlist id Spotify Connect announces for Liked Songs,
// the same for every account (webui likedSongsAliasURI, #1983).
const likedSongsAlias = "37i9dQZF1F5p3rmiWPIYgZ"

// accountBoundKeyURI reports whether uri names a list that is a different one
// for every account: Liked Songs (the alias, the collection in any form).
// Played with another account it would play that account's list.
func accountBoundKeyURI(uri string) bool {
	u := strings.ToLower(strings.TrimSpace(uri))
	return strings.Contains(uri, likedSongsAlias) || strings.Contains(u, ":collection") || strings.Contains(u, "/collection")
}

// noteKeyAccountChoice logs a recall's account choice when the key's own
// account was known not to work, and keeps it for the spotify_auth debug
// section. The normal case (the key plays under its own account) is neither
// logged nor kept: "spotify: recall start" already names the account.
func (m *Manager) noteKeyAccountChoice(c keyAccountChoice) {
	if c.kase == keyAcctOwn {
		return
	}
	m.mu.Lock()
	m.keyAcctLast, m.keyAcctLastAt = c, time.Now()
	m.mu.Unlock()
	msg := "spotify: the key's account cannot stream on this speaker's engine"
	switch c.kase {
	case keyAcctUseLoggedIn:
		msg += "; playing the key with the logged-in account, which can"
	case keyAcctUseStored:
		msg += "; switching to another stored account that can"
	case keyAcctNoneWorks:
		msg += ", and no account the speaker knows to work is stored; switching to it as before"
	case keyAcctOwnList:
		msg += ", but the key holds that account's own list; switching to it as before"
	case keyAcctNoLoginUseStored:
		msg = "spotify: the key's account has no login on this speaker and the logged-in account cannot stream; switching to another stored account that can"
	case keyAcctNoLoginNoneWorks:
		msg = "spotify: the key's account has no login on this speaker, the logged-in account cannot stream, and no account the speaker knows to work is stored"
	}
	attrs := []any{"case", c.kase, "keyAccount", anonymise.MaskAccount(c.key),
		"playsAs", anonymise.MaskAccount(c.plays), "loggedIn", anonymise.MaskAccount(c.active), "reason", c.reason}
	if c.next != "" {
		attrs = append(attrs, "next", c.next)
	}
	m.logger.Info(msg, attrs...)
}

// keyAccountSnapshot is the account-choice part of the spotify_auth debug
// section: the last choice that passed over a key's account, and what the
// speaker knows against each account. Masked accounts only, plain strings.
func (m *Manager) keyAccountSnapshot() map[string]any {
	m.mu.Lock()
	last, at := m.keyAcctLast, m.keyAcctLastAt
	m.loadRefusedAccountsLocked()
	refused := make([]string, 0, len(m.refusedAccounts))
	// When each refusal was recorded: a bundle could not tell a refusal of
	// this morning from one an older agent left behind (#2516).
	refusedSince := make([]string, 0, len(m.refusedAccounts))
	for id, at := range m.refusedAccounts {
		refused = append(refused, anonymise.MaskAccount(id))
		refusedSince = append(refusedSince, anonymise.MaskAccount(id)+"="+fmtTime(at))
	}
	m.loadAccountPlansLocked()
	plans := make([]string, 0, len(m.accountPlans))
	for id, p := range m.accountPlans {
		plans = append(plans, anonymise.MaskAccount(id)+"="+p.Product)
	}
	learnWhy, learnAt := m.planLearn.lastWhy, m.planLearn.lastAt
	m.mu.Unlock()
	sort.Strings(refused)
	sort.Strings(refusedSince)
	sort.Strings(plans)
	out := m.busySnapshot()
	out["savedLoginBlocked"] = m.savedLoginBlocked(m.activeAccount())
	for k, v := range map[string]any{
		"keyAccountChoiceAt":      fmtTime(at),
		"keyAccountChoiceCase":    last.kase,
		"keyAccountChoiceKey":     anonymise.MaskAccount(last.key),
		"keyAccountChoicePlaysAs": anonymise.MaskAccount(last.plays),
		"keyAccountChoiceReason":  last.reason,
		"keyAccountChoiceNext":    last.next,
		"refusedAccounts":         strings.Join(refused, ","),
		"refusedAccountsSince":    strings.Join(refusedSince, ","),
		"accountPlans":            strings.Join(plans, ","),
		"accountPlanLearnAt":      fmtTime(learnAt),
		"accountPlanLearnResult":  learnWhy,
	} {
		out[k] = v
	}
	return out
}
