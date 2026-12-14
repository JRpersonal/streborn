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
//  1. The switch keeps the login it replaces and puts it back once the
//     refusal has been handled, then restarts the engine for it. The key then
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
	"sort"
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

// restoreLoginAfterRefusedSwitch puts prev, the login the engine ran on
// before the switch to want, back as the active login and restarts the engine
// for it. It returns the error the switch reports either way: the switch to
// want did not happen. gen is the login generation the switch began with: a
// forget since then (ForgetLogins) leaves the speaker without a login.
func (m *Manager) restoreLoginAfterRefusedSwitch(want string, prev storedCredential, hadPrev bool, gen uint64) error {
	refused := fmt.Errorf("account switch to %s refused by Spotify", anonymise.MaskAccount(want))
	if !hadPrev || strings.TrimSpace(prev.Username) == want || m.isRejectedCredential(prev) {
		m.logger.Warn("spotify: Spotify refused the stored login of the key's account, and the speaker had no other login to go back to; one tap on the speaker in the Spotify app logs it back in",
			"want", anonymise.MaskAccount(want))
		return refused
	}
	// The set-aside has finished (credRefusalHandledSince), so nothing takes
	// this write out again.
	if err := m.writeActiveCredentialFrom(prev, gen); err != nil {
		m.logger.Warn("spotify: Spotify refused the stored login of the key's account, and putting the previous login back failed",
			"want", anonymise.MaskAccount(want), "back", anonymise.MaskAccount(prev.Username), "err", err)
		return refused
	}
	m.mu.Lock()
	now := time.Now()
	m.recallRestartAt = now // the recall's session check re-verifies after this restart
	m.keyRefusedSwitch = refusedKeySwitch{at: now, want: want}
	m.mu.Unlock()
	m.RestartEngineNow()
	m.logger.Warn("spotify: Spotify refused the stored login of the key's account; the speaker logs back in with the account it had, which plays the key. One tap on the speaker in the Spotify app from the key's account brings that account back",
		"want", anonymise.MaskAccount(want), "back", anonymise.MaskAccount(prev.Username))
	return fmt.Errorf("%w, back on %s", refused, anonymise.MaskAccount(prev.Username))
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
// usable legacy credentials.json. It picks an account known to play (a
// remembered plan that is not free, no audio refusal) before any other, and
// the most recently captured copy among equals. An account Spotify refuses
// audio for is never staged. It reports whether it staged
// one; the caller then restarts the engine so it reads it.
func (m *Manager) stageStoredLoginIfNone() bool {
	gen := m.loginGeneration()
	if _, ok := m.readStateCredential(); ok {
		return false
	}
	if usableCredentialFile(m, filepath.Join(m.configDir, "credentials.json")) {
		return false // the engine falls back to it by itself
	}
	type candidate struct {
		cred  storedCredential
		works bool
		at    time.Time
	}
	var cands []candidate
	for _, user := range m.storedAccounts() {
		cred, found, err := m.readAccountCredential(user)
		if !found || err != nil || m.isRejectedCredential(cred) {
			continue
		}
		var at time.Time
		if fi, serr := os.Stat(filepath.Join(m.credStore, sanitizeUser(user)+".json")); serr == nil {
			at = fi.ModTime()
		}
		works, reason := m.accountWorks(user, "")
		if reason == keyAcctRefused {
			// Spotify already refuses this account's audio on the speaker.
			// Staging it turns a rejected login into a speaker that answers
			// every key with the audio refusal of another account (#2353):
			// better to stay logged out and ask for a tap in the Spotify app.
			continue
		}
		cands = append(cands, candidate{cred: cred, works: works, at: at})
	}
	if len(cands) == 0 {
		return false
	}
	sort.SliceStable(cands, func(i, j int) bool {
		if cands[i].works != cands[j].works {
			return cands[i].works
		}
		return cands[i].at.After(cands[j].at)
	})
	pick := cands[0].cred
	if err := m.writeActiveCredentialFrom(pick, gen); err != nil {
		m.logger.Warn("spotify: the engine has no login to start from, and staging a stored one failed",
			"user", anonymise.MaskAccount(pick.Username), "err", err)
		return false
	}
	m.logger.Info("spotify: the engine had no login to start from; staged a stored login so the restart can log in",
		"user", anonymise.MaskAccount(pick.Username), "knownToPlay", cands[0].works)
	return true
}
