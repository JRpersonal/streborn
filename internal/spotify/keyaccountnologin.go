package spotify

import (
	"errors"
	"strings"
)

// A key holding its account's own list whose account has no login here.
//
// A key of another account switches the engine to that account's stored login
// before it plays (accounts.go). When the speaker holds no usable login of that
// account, the recall used to go on with whoever was logged in. For a playlist
// or an album that is a fair fallback: anybody can open it. For Liked Songs and
// the other collection contexts it is not: the shared alias is resolved per
// account, so the key played the logged-in person's Liked Songs under the other
// person's key, and the apps named the key over it (discussion #1077, issue 38:
// "Liked Songs (G)" played the owner's Liked Songs on two speakers that had
// lost her login). keyaccount.go already refuses that fallback for an account
// that cannot stream; this is the same rule for an account with no login.
//
// Such a key now does not play. The recall gates refuse it before the speaker
// is woken (webui recallgate.go for the apps, the hardware key path in
// cmd/agent), PlayAccount refuses it as well for a press that got past them, and
// the apps tell whose login is missing and how to bring it back: a tap on the
// speaker's "(STR)" entry in that account's Spotify app, which the capture loop
// stores within 15 s.

// ErrKeyAccountNoLogin is the error of a key refused for that reason. A
// KeyAccountNoLoginError wraps it.
var ErrKeyAccountNoLogin = errors.New("spotify: the key's account has no login on this speaker, and the key holds that account's own list")

// KeyAccountNoLoginError carries the display name of the key's account, ""
// when the speaker does not know it. Never the account id.
type KeyAccountNoLoginError struct {
	Name string
}

func (e *KeyAccountNoLoginError) Error() string { return ErrKeyAccountNoLogin.Error() }
func (e *KeyAccountNoLoginError) Unwrap() error { return ErrKeyAccountNoLogin }

// KeyAccountNoLogin is how the webui recognises the error without importing
// this package: the display name of the key's account.
func (e *KeyAccountNoLoginError) KeyAccountNoLogin() string { return e.Name }

// NewKeyAccountNoLoginError is the error for a key of the account with the
// display name name.
func NewKeyAccountNoLoginError(name string) error {
	return &KeyAccountNoLoginError{Name: name}
}

// KeyAccountWithoutLogin reports whether a key saved under account and holding
// uri must not play here: it holds the account's own list (Liked Songs, a
// collection) and the speaker holds no usable login of that account. name is
// the account's display name, "" when unknown. Reads only what the speaker
// holds; never asks the engine or Spotify, so the gates can ask it before the
// speaker is woken.
func (m *Manager) KeyAccountWithoutLogin(account, uri string) (name string, missing bool) {
	return m.keyAccountWithoutLogin(account, uri, m.activeAccount())
}

// keyAccountWithoutLogin is KeyAccountWithoutLogin with the logged-in account
// already known (the recall has asked the engine).
func (m *Manager) keyAccountWithoutLogin(account, uri, active string) (name string, missing bool) {
	account, active = strings.TrimSpace(account), strings.TrimSpace(active)
	if account == "" || account == active || !accountBoundKeyURI(uri) {
		return "", false
	}
	if m.hasUsableAccountCopy(account) {
		return "", false
	}
	return m.AccountNames()[account], true
}

// hasUsableAccountCopy reports whether the store holds a login copy of account
// a switch can use: readable, and not the login Spotify refuses now.
func (m *Manager) hasUsableAccountCopy(account string) bool {
	_, ok := m.usableAccountCredential(account)
	return ok
}

// usableAccountCredential is hasUsableAccountCopy with the login itself.
func (m *Manager) usableAccountCredential(account string) (storedCredential, bool) {
	cred, found, err := m.readAccountCredential(account)
	if !found || err != nil || m.isRejectedCredential(cred) {
		return storedCredential{}, false
	}
	return cred, true
}
