package spotify

import (
	"context"
	"strings"
	"time"
)

// A key whose account has no login here, while the account logged in is known
// not to stream (discussion #1587).
//
// Such a key plays with the logged-in account (switchAccountFrom). When Spotify
// refuses that one, or it is on a free plan, the press could only fail: three
// tracks refused, the engine stopped, and a message about the refusal of an
// account the key has nothing to do with, while the login the key needs was
// never mentioned and another account on the speaker might have played it.
//
// Now:
//
//  1. another stored account that is known to work plays the key
//     (chooseWithoutLogin, the rule of keyaccount.go). A list only the key's
//     account may open still ends as ErrKeyLoginMissing (keyloginmissing.go).
//  2. Without one the press ends before any play, with the same
//     ErrKeyLoginMissing: the gates answer it before the speaker is woken
//     (KeyNeedsItsLogin), PlayAccount for a press that got past them.
//
// Two things keep 2 from saying something untrue or lasting forever:
//
//   - The login is no cure when the key's own account is on record as refused
//     or is on a free plan (which cannot pick the "(STR)" entry at all). Those
//     presses go on as before, and end in the refusal, the plan gate's answer
//     or the free key's note (keyaccountfree.go).
//   - Spotify can lift a refusal, and only a play shows it. Once a day such a
//     press plays with the logged-in account after all, the same daily retry a
//     passed-over key account gets (keyaccountretest.go). Its own keys never
//     stopped trying it.

// What a keyAcctNoLoginNoneWorks press does next.
const (
	withoutLoginAsk      = "not played, asking for the key account's login"
	withoutLoginRetry    = "daily retry with the logged-in account"
	withoutLoginAsBefore = "played as before, the key's account is refused or free itself"
)

// chooseWithoutLogin finishes the choice c of a key whose account has no login
// here and that would play with c.active. Unchanged while nothing is known
// against that account, and for a key holding its account's own list, which
// never plays with another one (keyaccountnologin.go).
func (m *Manager) chooseWithoutLogin(c keyAccountChoice, uri string) keyAccountChoice {
	if c.active == "" || accountBoundKeyURI(uri) {
		return c
	}
	ok, why := m.accountWorks(c.active, c.active)
	if ok || !accountBlockedReason(why) {
		return c
	}
	c.kase, c.reason = keyAcctNoLoginNoneWorks, why
	if other := m.workingStoredAccount(c.key, c.active); other != "" {
		c.kase, c.switchTo, c.plays = keyAcctNoLoginUseStored, other, other
	}
	return c
}

// nextWithoutLogin decides what a press with the choice c
// (keyAcctNoLoginNoneWorks) does. claim marks a due daily retry as made; the
// gates only look.
func (m *Manager) nextWithoutLogin(ctx context.Context, c keyAccountChoice, claim bool) string {
	switch {
	case !m.loginWouldHelp(ctx, c.key, c.active):
		return withoutLoginAsBefore
	case m.retestDue(c.active, c.active, c.reason, time.Now(), claim):
		return withoutLoginRetry
	}
	return withoutLoginAsk
}

// loginWouldHelp reports whether signing account in on this speaker could make
// its keys play: not when the speaker has seen Spotify refuse it, and not when
// it is on a free plan. The other speakers are asked for the plan, since one
// remembered for an account without a login here may be out of date.
func (m *Manager) loginWouldHelp(ctx context.Context, account, active string) bool {
	_, why := m.accountWorks(account, active)
	if why == keyAcctRefused {
		return false
	}
	if p := m.newSpeakersLook(speakersPressTimeout).get(ctx).plans[accountKey(account)]; p != "" {
		return !planIsFree(p)
	}
	return !planIsFree(why)
}

// KeyNeedsItsLogin reports whether a key saved under account and holding uri
// must not be started: the account has no login here, the logged-in one is
// known not to stream, no other stored one is known to, and signing the key's
// account in would help. name is that account's display name, "" when unknown.
// It asks neither the engine nor Spotify, so the gates can ask it before the
// speaker is woken.
func (m *Manager) KeyNeedsItsLogin(account, uri string) (name string, missing bool) {
	account = strings.TrimSpace(account)
	c := m.chooseKeyAccount(account, uri, m.activeAccount())
	if c.kase != keyAcctNoLoginNoneWorks {
		return "", false
	}
	c.next = m.nextWithoutLogin(context.Background(), c, false)
	if c.next != withoutLoginAsk {
		return "", false // PlayAccount decides again, and logs it
	}
	m.noteKeyAccountChoice(c)
	return m.AccountNames()[account], true
}

// refusedWithoutLogin is the error of a play Spotify refused although another
// account than the key's was tried for want of its login: the missing login,
// unless that login would not help.
func (m *Manager) refusedWithoutLogin(ctx context.Context, account string, err error) error {
	if !m.loginWouldHelp(ctx, account, m.activeAccount()) {
		return err
	}
	return m.NewKeyLoginMissingError(account, err)
}
