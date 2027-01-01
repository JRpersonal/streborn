package spotify

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/JRpersonal/streborn/anonymise"
)

// A Spotify key whose account has no usable login on the speaker.
//
// A key keeps the account it was saved under, and a recall switches the engine
// to that account's stored login (accounts.go). When there is none, because
// Spotify ended it (credreject.go set it aside after Login5 answered
// INVALID_CREDENTIALS) or because the speaker never held one, the recall plays
// the key with the account logged in now (switchAccountFrom, switchrefused.go).
// For a public playlist that works. For a list only the key's account may open
// (a private playlist) Spotify answers the context resolve with 403, the play
// fails with a bare 500, and the speaker buffered for half a minute and fell
// back to INVALID_SOURCE (discussion #1077, ST10, v1.20.3: key 5 saved under
// a second account whose login Spotify had just ended, every later press of
// it the same). Neither app said a word, and the Music services card named
// only the account Spotify refuses on (STR), not the one whose login was gone.
//
// The press ends the same way, before any play, when the account logged in is
// already known not to stream (keywithoutlogin.go).
//
// Two answers, both read from what the speaker already knows:
//
//  1. The press ends with ErrKeyLoginMissing when the key's account has no
//     usable login here, the engine plays as another account, and the engine
//     logged a context resolve failure for this play. The recall paths stop
//     the speaker at once instead of the dead attach, and the apps get a key
//     note naming the account and the one tap that brings it back. Without a
//     resolve failure the old verify and retry stays in charge: a 500 can be
//     a cold engine too.
//  2. /spotify/info lists every account a key on the speaker is saved under
//     that has no usable login here as blockedAccounts kind "noLogin"
//     (blockedaccounts.go), beside the "loginRejected" entry for the one login
//     Spotify refused last. The apps name the key and the tap in Music
//     services.

// ErrKeyLoginMissing is the error of a key press that ended for that reason. A
// KeyLoginMissingError wraps it.
var ErrKeyLoginMissing = errors.New("spotify: the key's account has no usable login on this speaker, and the account the speaker played it with could not open the key's list")

// KeyLoginMissingError carries the display name of the key's account, ""
// when the speaker does not know it, and the play's own error. Never the
// account id.
type KeyLoginMissingError struct {
	Name  string
	Cause error
}

func (e *KeyLoginMissingError) Error() string {
	if e.Cause == nil {
		return ErrKeyLoginMissing.Error()
	}
	return ErrKeyLoginMissing.Error() + ": " + e.Cause.Error()
}

// Unwrap is ErrKeyLoginMissing only: the cause is a plain play failure, and
// nothing that tests for a missing session or a refused audio key should match
// it through this error.
func (e *KeyLoginMissingError) Unwrap() error { return ErrKeyLoginMissing }

// KeyLoginMissing is how the webui recognises the error without importing this
// package: the display name of the key's account.
func (e *KeyLoginMissingError) KeyLoginMissing() string { return e.Name }

// NewKeyLoginMissingError is the error for a key saved under account, with the
// name the speaker knows for it. cause is the failed play, nil when none ran.
func (m *Manager) NewKeyLoginMissingError(account string, cause error) error {
	return &KeyLoginMissingError{Name: m.AccountNames()[strings.TrimSpace(account)], Cause: cause}
}

// keyLoginMissingWait is how long a failed play waits for the engine's
// context resolve line: the line usually lands with the API's 500, a slow
// pipe gets one more beat (the same beat playDenialHint gives its line).
const keyLoginMissingWait = 200 * time.Millisecond

// keyLoginMissing turns a failed play of a key saved under account into
// ErrKeyLoginMissing when the key's account has no usable login here, the
// engine is not logged in as it, and the engine could not resolve the key's
// list since playAt. Otherwise it returns err as it is.
func (m *Manager) keyLoginMissing(ctx context.Context, account string, playAt time.Time, err error) error {
	account = strings.TrimSpace(account)
	if err == nil || account == "" || ctx.Err() != nil || IsAudioKeyDenied(err) {
		return err
	}
	if m.activeAccount() == account || m.hasUsableAccountCopy(account) {
		return err
	}
	if !m.ctxResolveFailedSince(playAt, keyLoginMissingWait) {
		return err
	}
	m.logger.Warn("spotify: the key's account has no usable login on this speaker, and the account logged in cannot open the key's list; stopping instead of retrying. One tap on the speaker's (STR) entry in the Spotify app from the key's account brings it back",
		"keyAccount", anonymise.MaskAccount(account), "loggedIn", anonymise.MaskAccount(m.activeAccount()), "err", err)
	return m.NewKeyLoginMissingError(account, err)
}

// ctxResolveFailedSince reports whether the engine logged a context resolve
// failure at or after t, waiting up to wait for a line still in the pipe.
func (m *Manager) ctxResolveFailedSince(t time.Time, wait time.Duration) bool {
	deadline := time.Now().Add(wait)
	for {
		m.mu.Lock()
		at := m.lastCtxResolveFailAt
		m.mu.Unlock()
		if !at.IsZero() && !at.Before(t) {
			return true
		}
		if !time.Now().Before(deadline) {
			return false
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// keyAccountsHook is where the speaker's keys come from: the Spotify keys'
// accounts, read from the preset store the agent wires in (SetKeyAccountsFn).
type keyAccountsHook struct {
	mu sync.Mutex
	fn func() []string
}

// SetKeyAccountsFn wires the accounts the speaker's Spotify keys are saved
// under ("" entries are ignored). Without it no "noLogin" entry is listed.
func (m *Manager) SetKeyAccountsFn(fn func() []string) {
	m.keyAccounts.mu.Lock()
	m.keyAccounts.fn = fn
	m.keyAccounts.mu.Unlock()
}

// keyAccountsWithoutLogin lists, in id order and once each, the accounts a
// Spotify key here is saved under that have no usable login on the speaker:
// not the account logged in now (active), not skip (already listed for
// another reason), and no stored copy a switch could use. Empty while nobody
// is logged in and no login is kept: the apps then say the speaker is not
// signed in at all, and naming each key's account on top of that says nothing
// new. With a login kept they cannot say that, so the accounts are listed
// (savedloginblocked.go).
func (m *Manager) keyAccountsWithoutLogin(active string, skip map[string]bool) []string {
	active = strings.TrimSpace(active)
	if active == "" && !m.keepsLoginsSignedOut(active) {
		return nil
	}
	m.keyAccounts.mu.Lock()
	fn := m.keyAccounts.fn
	m.keyAccounts.mu.Unlock()
	if fn == nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, a := range fn() {
		a = strings.TrimSpace(a)
		if a == "" || a == active || seen[a] || skip[a] {
			continue
		}
		seen[a] = true
		if m.hasUsableAccountCopy(a) {
			continue
		}
		out = append(out, a)
	}
	sort.Strings(out)
	return out
}
