// switchrefused.go: what happens to the speaker's login when Spotify refuses
// the login a key's account switch put in.
//
// A Spotify key saved under another household account switches the engine to
// that account's stored login first (switchAccountFrom): the copy goes into
// state.json in place of the login the engine runs on, and the engine
// restarts with it. When Spotify refuses that copy (Login5
// INVALID_CREDENTIALS, the access point's BadCredentials), the supervisor sets
// it aside as it should (credreject.go). But the login it replaced was gone by
// then, so the speaker was left with no login at all, the recall logged
// "playing with current account" with no current account left, and every
// Spotify key on the speaker failed from then on with "pick this speaker in
// the Spotify app once" (discussion #2318, ST10 stereo pair, v1.12.1: one
// press of a key saved under a second Premium account, refused, and its keys
// and the others' stayed silent for the next half hour).
//
// Two answers, both event-driven, no new timer or poll:
//
//  1. The switch keeps the login it replaces, and the supervisor puts it back
//     in the same step that sets the refused one aside, then restarts the
//     engine for it, also when the refusal comes after the switch stopped
//     waiting (its press was cancelled, or its 8 s were over). The key then
//     plays with that account, exactly as a key whose account has no stored
//     login does, and the key's own account comes back with one tap on the
//     (STR) entry from that person's phone.
//  2. A speaker already left in that state (state.json with no login, a usable
//     copy of another account in the store) gets one of those copies staged
//     when a key needs a session, instead of a restart into an engine that has
//     nothing to log in with. hasUsableCredential already counted those copies
//     as a login, so the press waited out the full session window, and on the
//     current code would have asked to "press again in a moment" for ever.

package spotify

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/JRpersonal/streborn/anonymise"
)

// credRefusalHandledSince reports whether the supervisor finished handling a
// refused saved login (set aside, next start planned) at or after t.
func (m *Manager) credRefusalHandledSince(t time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return !m.credReject.handledAt.IsZero() && !m.credReject.handledAt.Before(t)
}

// pendingLoginSwitch is a key account switch between the moment its login went
// into state.json and the first proof of what Spotify makes of it: the engine
// answers as that account (confirmSwitchedLogin), or refuses the login
// (restoreLoginAfterRefusedSwitchLocked). It lives on the Manager and not in
// the switch, because the switch waits 8 s at most and ends with its press,
// while the refusal can come later.
type pendingLoginSwitch struct {
	want    string           // the key's account
	prev    storedCredential // the login it replaced
	hadPrev bool
	gen     uint64 // loginGeneration() the switch began with
}

// stageSwitchLogin makes cred, the stored login of want, the active one and
// remembers the login it replaces. When that one is itself an earlier switch's
// that nobody has seen work yet, the login from before that switch is kept.
func (m *Manager) stageSwitchLogin(want string, cred storedCredential, gen uint64) error {
	m.credMu.Lock()
	defer m.credMu.Unlock()
	if m.loginGeneration() != gen {
		return errLoginsForgotten
	}
	p := &pendingLoginSwitch{want: want, gen: gen}
	p.prev, p.hadPrev = m.startingCredential()
	m.mu.Lock()
	if old := m.pendingSwitch; old != nil && old.gen == gen && old.hadPrev && p.hadPrev &&
		strings.TrimSpace(p.prev.Username) == old.want && strings.TrimSpace(old.prev.Username) != want {
		p.prev = old.prev
	}
	m.mu.Unlock()
	if err := m.writeActiveCredentialLocked(cred); err != nil {
		return err
	}
	m.mu.Lock()
	m.pendingSwitch = p
	m.mu.Unlock()
	return nil
}

// confirmSwitchedLogin ends the pending switch to user: the engine answers as
// that account, so its login works and the one it replaced is history.
func (m *Manager) confirmSwitchedLogin(user string) {
	m.mu.Lock()
	if m.pendingSwitch != nil && m.pendingSwitch.want == user {
		m.pendingSwitch = nil
	}
	m.mu.Unlock()
}

// restoreLoginAfterRefusedSwitchLocked puts the login a key's switch replaced
// back as the active one, once Spotify has refused the switch's login and it
// has been set aside. refusedUser is the account whose login that was. Whoever
// ordered the switch may have stopped waiting long ago. It reports whether a
// login went back; the caller then restarts the engine. At most once per
// switch, and never after a forget (ForgetLogins). Caller holds credMu.
func (m *Manager) restoreLoginAfterRefusedSwitchLocked(refusedUser string) bool {
	m.mu.Lock()
	p := m.pendingSwitch
	m.pendingSwitch = nil
	m.mu.Unlock()
	if p == nil || strings.TrimSpace(refusedUser) != p.want || m.loginGeneration() != p.gen {
		return false
	}
	if !p.hadPrev || strings.TrimSpace(p.prev.Username) == p.want || m.isRejectedCredential(p.prev) {
		m.logger.Warn("spotify: Spotify refused the stored login of the key's account, and the speaker had no other login to go back to; one tap on the speaker in the Spotify app logs it back in",
			"want", anonymise.MaskAccount(p.want))
		return false
	}
	if err := m.writeActiveCredentialLocked(p.prev); err != nil {
		m.logger.Warn("spotify: Spotify refused the stored login of the key's account, and putting the previous login back failed",
			"want", anonymise.MaskAccount(p.want), "back", anonymise.MaskAccount(p.prev.Username), "err", err)
		return false
	}
	m.mu.Lock()
	now := time.Now()
	m.recallRestartAt = now // the recall's session check re-verifies after this restart
	m.keyRefusedSwitch = refusedKeySwitch{at: now, want: p.want}
	m.mu.Unlock()
	m.logger.Warn("spotify: Spotify refused the stored login of the key's account; the speaker logs back in with the account it had, which plays the key. One tap on the speaker in the Spotify app from the key's account brings that account back",
		"want", anonymise.MaskAccount(p.want), "back", anonymise.MaskAccount(p.prev.Username))
	return true
}

// refusedSwitchError is the error of a switch to want, begun at start, whose
// login Spotify refused: it did not happen, whether or not the previous login
// went back.
func (m *Manager) refusedSwitchError(want string, start time.Time) error {
	m.mu.Lock()
	r := m.keyRefusedSwitch
	m.mu.Unlock()
	back := ""
	if r.want == want && !r.at.Before(start) {
		back = ", back on the previous account"
	}
	return fmt.Errorf("account switch to %s refused by Spotify%s", anonymise.MaskAccount(want), back)
}

// refusedKeySwitch is one key account switch Spotify refused while the login
// it replaced went back in its place: the key then plays with that login.
type refusedKeySwitch struct {
	at   time.Time
	want string
}

// KeyAccountRefusedSince reports whether a key's account switch was refused
// at or after t and the speaker went back to the login it had, so the key
// played with the speaker's current account instead. name is what the key's
// account is called (accountnames.go), "" when the speaker never learned it.
// The account id itself never leaves the package this way: it is what the
// apps must not print (#2318).
func (m *Manager) KeyAccountRefusedSince(t time.Time) (name string, ok bool) {
	m.mu.Lock()
	r := m.keyRefusedSwitch
	m.mu.Unlock()
	if r.at.IsZero() || r.at.Before(t) {
		return "", false
	}
	return m.AccountNames()[r.want], true
}

// stageStoredLoginIfNone makes a stored login copy the active login when the
// engine has none to start from: state.json holds no login and there is no
// usable legacy credentials.json. bestStoredLogin picks it. It reports whether
// it staged one; the caller then restarts the engine so it reads it.
func (m *Manager) stageStoredLoginIfNone() bool {
	gen := m.loginGeneration()
	if m.engineHasLogin() {
		return false
	}
	pick, works, ok := m.bestStoredLogin()
	if !ok {
		return false
	}
	if err := m.writeActiveCredentialFrom(pick, gen); err != nil {
		m.logger.Warn("spotify: the engine has no login to start from, and staging a stored one failed",
			"user", anonymise.MaskAccount(pick.Username), "err", err)
		return false
	}
	m.logger.Info("spotify: the engine had no login to start from; staged a stored login so the restart can log in",
		"user", anonymise.MaskAccount(pick.Username), "knownToPlay", works)
	return true
}

// bestStoredLogin is the stored login a speaker without an active one goes on
// with: an account known to play before any other, the most recently captured
// among equals, never one Spotify refuses audio for. works says whether it is
// known to play, ok whether there is one at all.
func (m *Manager) bestStoredLogin() (pick storedCredential, works, ok bool) {
	var pickedAt time.Time
	for _, user := range m.storedAccounts() {
		cred, usable := m.usableAccountCredential(user)
		if !usable {
			continue
		}
		plays, reason := m.accountWorks(user, "")
		if reason == keyAcctRefused {
			// Spotify already refuses this account's audio on the speaker.
			// Going on with it turns a rejected login into a speaker that
			// answers every key with the audio refusal of another account
			// (#2353): better to stay logged out and ask for a tap in the
			// Spotify app.
			continue
		}
		var at time.Time
		if fi, err := os.Stat(filepath.Join(m.credStore, sanitizeUser(user)+".json")); err == nil {
			at = fi.ModTime()
		}
		if !ok || (plays && !works) || (plays == works && at.After(pickedAt)) {
			pick, works, pickedAt, ok = cred, plays, at, true
		}
	}
	return pick, works, ok
}
