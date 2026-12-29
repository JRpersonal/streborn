package spotify

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// A one-time wipe of the refusal records an older engine left behind (#2318).
//
// Two records tell the apps that Spotify blocks an account on this speaker:
// refused.json (accountrefused.go), which only the account playing again
// clears, and the set-aside login (rejected-credential.json, credreject.go),
// which only a new login of the same account clears. Neither expires, by
// design: a refusal that is real lasts.
//
// But many of the records on speakers in the field were written by engines
// before the Login5 fix (v1.14.0): those refused logins and audio keys of
// accounts that play fine with the fixed engine. Their owners were told to
// write to Spotify support, and the records keep telling them so, because
// nothing ever plays under an account the speaker now steers its keys away
// from (keyaccount.go).
//
// So the first start of an agent with this code forgets both records once,
// and a marker file beside the engine's directories keeps it from happening
// again. A refusal that is real is recorded anew on the next press of a key
// of that account, within seconds; one that was the old engine's is gone.
//
// The set-aside login is not deleted: it is renamed, so it can still be
// staged back by hand exactly as before (credreject.go), and only stops
// counting as "the most recently refused login".

// refusalResetMarker is the marker of this wipe, in the agent's NAND directory
// (the parent of the engine's config dir, /mnt/nv/streborn on a speaker). A
// later wipe for another reason gets a new name, so it runs once too.
const refusalResetMarker = "spotify-refusals-reset-v1"

// refusalResetAside is the suffix the set-aside login is renamed to.
const refusalResetAside = ".before-reset-v1"

func (m *Manager) refusalResetMarkerPath() string {
	return filepath.Join(filepath.Dir(m.configDir), refusalResetMarker)
}

// The second wipe, of refused.json alone (discussion #2516). Up to v1.17.1 a
// refusal was filed under whichever account the engine named a moment AFTER
// the refusal, and a recall that switched accounts in that moment (the next
// key pressed because nothing played) got the refusal of the account before
// it. Its keys then played with another account (keyaccount.go), so the
// account never played here again to clear the record, and Music services
// called it blocked for good while its keys played. The account is now the
// one of the engine run the refusal happened in (accountrefused.go
// accountOfRun); records written before that cannot be told apart, so they go
// once. A refusal that is real is recorded again, under the right account, by
// the next press of a key of that account. The set-aside login is not
// touched: a refused login is filed by the login itself, not by a lookup.
const refusedResetMarker = "spotify-refused-reset-v2"

func (m *Manager) refusedResetMarkerPath() string {
	return filepath.Join(filepath.Dir(m.configDir), refusedResetMarker)
}

// ResetStaleRefusalsOnce forgets the recorded refusals and the set-aside login
// once per speaker, the first time an agent with this code starts, and the
// recorded refusals once more for the second wipe (refusedResetMarker).
// Called by the agent before the engine's first start. Returns whether either
// ran now.
//
// Each marker is written only after its records are gone, so a failure is
// tried again on the next start; a speaker with nothing recorded gets the
// markers too and is never asked again.
func (m *Manager) ResetStaleRefusalsOnce() bool {
	first := m.resetRefusalsV1()
	second := m.resetRefusedV2()
	// The first wipe's promise, kept: the account copies it left set aside
	// come back, so their keys can try them again (setasidecopies.go).
	third := m.restoreSetAsideCopiesV3()
	return first || second || third
}

// resetRefusedV2 is the second wipe: refused.json only, once.
func (m *Manager) resetRefusedV2() bool {
	if m.configDir == "" {
		return false
	}
	marker := m.refusedResetMarkerPath()
	if _, err := os.Stat(marker); err == nil {
		return false
	}
	m.storeWriteMu.Lock()
	defer m.storeWriteMu.Unlock()

	m.mu.Lock()
	m.loadRefusedAccountsLocked()
	refused := len(m.refusedAccounts)
	m.mu.Unlock()
	if err := m.writeRefusedAccounts(nil); err != nil {
		m.logger.Warn("spotify: could not forget the refused accounts recorded before the account fix; trying again on the next start", "err", err)
		return false
	}
	m.mu.Lock()
	m.refusedAccounts = map[string]time.Time{}
	m.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(marker), 0o755); err == nil {
		err = writeFileAtomic(marker, []byte(fmt.Sprintf("%s\n", time.Now().UTC().Format(time.RFC3339))), 0o644)
		if err != nil {
			m.logger.Warn("spotify: could not write the refused-account reset marker; the reset runs again on the next start", "err", err)
		}
	}
	if refused > 0 {
		m.logger.Info("spotify: forgot the account refusals recorded before they were tied to the engine run; a refusal that is real is recorded again on the next key press",
			"refusedAccounts", refused)
	}
	return true
}

// resetRefusalsV1 is the first wipe: both records, once.
func (m *Manager) resetRefusalsV1() bool {
	if m.configDir == "" {
		return false
	}
	marker := m.refusalResetMarkerPath()
	if _, err := os.Stat(marker); err == nil {
		return false
	}
	m.storeWriteMu.Lock()
	defer m.storeWriteMu.Unlock()

	m.mu.Lock()
	m.loadRefusedAccountsLocked()
	refused := len(m.refusedAccounts)
	m.mu.Unlock()
	// An empty snapshot removes the file, also one too corrupt to have loaded.
	if err := m.writeRefusedAccounts(nil); err != nil {
		m.logger.Warn("spotify: could not forget the refused accounts recorded by an older engine; trying again on the next start", "err", err)
		return false
	}
	m.mu.Lock()
	m.refusedAccounts = map[string]time.Time{}
	m.mu.Unlock()

	setAside := false
	rejected := filepath.Join(m.configDir, rejectedCredentialFile)
	if _, err := os.Stat(rejected); err == nil {
		if err := os.Rename(rejected, rejected+refusalResetAside); err != nil {
			m.logger.Warn("spotify: could not retire the login set aside by an older engine; trying again on the next start", "err", err)
			return false
		}
		setAside = true
	} else if !errors.Is(err, os.ErrNotExist) {
		m.logger.Warn("spotify: could not check the login set aside by an older engine; trying again on the next start", "err", err)
		return false
	}

	if err := os.MkdirAll(filepath.Dir(marker), 0o755); err == nil {
		err = writeFileAtomic(marker, []byte(fmt.Sprintf("%s\n", time.Now().UTC().Format(time.RFC3339))), 0o644)
		if err != nil {
			m.logger.Warn("spotify: could not write the refusal reset marker; the reset runs again on the next start", "err", err)
		}
	}
	// Counts only: the accounts are ids, and which ones were recorded is in
	// the earlier "Spotify refuses this account" lines of the log.
	m.logger.Info("spotify: forgot the account refusals recorded by older engines once; a refusal that is real is recorded again on the next key press",
		"refusedAccounts", refused, "setAsideLogin", setAside)
	return true
}
