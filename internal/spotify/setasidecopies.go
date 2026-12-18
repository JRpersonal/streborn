package spotify

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Bringing back the account login copies an older engine's refusal set aside
// (discussion #1077, 2026-12-18).
//
// When Spotify refuses the login the engine starts with, credreject.go moves
// it out of the engine's way: state.json loses it, rejected-credential.json
// keeps it, and the identical copy in the per-account store is renamed to
// "<account>.json.rejected". From then on a key of that account finds no copy
// ("no stored credential for account, playing with current") and plays with
// whoever is logged in, silently, and its Liked Songs key plays that person's
// list.
//
// The first refusal wipe (refusalreset.go, v1.16.0) forgot the refusals the
// engines before the Login5 fix recorded for accounts that play fine, on the
// promise that "a real refusal is recorded again on the next press of a key of
// that account". It renamed rejected-credential.json aside, but left the
// account's copy under its .rejected name. The next press then had nothing to
// switch to, so it was never tried again, and the account could only come back
// by its owner picking the speaker in the Spotify app once more. Two of a
// tester's three ST10s had stored a household member's login (switched to and
// captured on 2026-11-22 and 2026-11-24) and had lost it by 2026-12-18 while
// the plan remembered for it stayed. Of the code paths that take a copy away,
// this is the only one that leaves the plan behind (a removal of the logins
// takes the plans with it), and on both speakers the engine's directory had
// grown by exactly what the first wipe's rename of rejected-credential.json
// adds.
//
// So the first start of an agent with this code renames every set-aside copy
// back, once (marker spotify-set-aside-copies-reset-v3). What the wipe
// promised then holds: if Spotify still refuses the login, the next press of
// a key of that account meets the refusal, credreject.go sets the copy aside
// again with a fresh rejected-credential.json, the apps show the account as
// blocked, and switchrefused.go puts the previous login back. One slower press
// per such account, once.
//
// Kept aside: a copy that is the login rejected-credential.json holds now (a
// refusal recorded after the first wipe, by the fixed engine, which the apps
// show and which only a new tap ends), and any copy whose account already has
// a copy again (a new tap since; the newer login wins).

// setAsideCopiesResetMarker is the marker of this restore, beside the other
// reset markers in the agent's NAND directory.
const setAsideCopiesResetMarker = "spotify-set-aside-copies-reset-v3"

// setAsideCopySuffix is what credreject.go appends to a refused account copy.
const setAsideCopySuffix = ".rejected"

func (m *Manager) setAsideCopiesResetMarkerPath() string {
	return filepath.Join(filepath.Dir(m.configDir), setAsideCopiesResetMarker)
}

// restoreSetAsideCopiesV3 renames the set-aside account copies back, once.
// Returns whether it ran now. The marker is written only when every copy that
// should come back did, so a failure is tried again on the next start.
func (m *Manager) restoreSetAsideCopiesV3() bool {
	if m.configDir == "" || m.credStore == "" {
		return false
	}
	marker := m.setAsideCopiesResetMarkerPath()
	if _, err := os.Stat(marker); err == nil {
		return false
	}
	restored, kept, err := m.restoreSetAsideCopies()
	if err != nil {
		m.logger.Warn("spotify: could not bring back the account logins an older engine set aside; trying again on the next start",
			"restored", restored, "err", err)
		return false
	}
	if err := os.MkdirAll(filepath.Dir(marker), 0o755); err == nil {
		err = writeFileAtomic(marker, []byte(fmt.Sprintf("%s\n", time.Now().UTC().Format(time.RFC3339))), 0o644)
		if err != nil {
			m.logger.Warn("spotify: could not write the set-aside login marker; the restore runs again on the next start", "err", err)
		}
	}
	if restored > 0 || kept > 0 {
		// Counts only, never an account.
		m.logger.Info("spotify: brought back the account logins an older engine had set aside as refused; a key of such an account tries its own login again, and a refusal that is real is recorded again",
			"restored", restored, "keptAside", kept)
	}
	return true
}

// restoreSetAsideCopies is the restore itself: every "<account>.json.rejected"
// in the store becomes "<account>.json" again, unless it is the login Spotify
// refuses now or the account has a copy already. Returns how many came back,
// how many stay aside, and the first rename that failed.
func (m *Manager) restoreSetAsideCopies() (restored, kept int, err error) {
	// A forget (forgetlogins.go) must not interleave: it removes the copies
	// this renames, and a copy renamed back after it would be a removed login
	// returning.
	m.credMu.Lock()
	defer m.credMu.Unlock()
	entries, rerr := os.ReadDir(m.credStore)
	if rerr != nil {
		if errors.Is(rerr, os.ErrNotExist) {
			return 0, 0, nil
		}
		return 0, 0, rerr
	}
	standing, hasStanding := readCredentialFile(filepath.Join(m.configDir, rejectedCredentialFile))
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".json"+setAsideCopySuffix) {
			continue
		}
		copyName := strings.TrimSuffix(name, setAsideCopySuffix)
		if !isCredentialCopy(copyName) {
			continue
		}
		from := filepath.Join(m.credStore, name)
		cred, ok := readCredentialFile(from)
		// Only a copy that would be read back under its own name: the account
		// inside is the one the file is named for.
		if !ok || sanitizeUser(cred.Username)+".json" != copyName {
			kept++
			continue
		}
		if hasStanding && standing.Username == cred.Username && bytes.Equal(standing.Data, cred.Data) {
			kept++
			continue
		}
		to := filepath.Join(m.credStore, copyName)
		if _, serr := os.Stat(to); serr == nil {
			kept++
			continue
		}
		if rnerr := os.Rename(from, to); rnerr != nil {
			if err == nil {
				err = rnerr
			}
			continue
		}
		restored++
	}
	return restored, kept, err
}

// hasSetAsideCopy reports whether the store holds a copy of username's login
// that a refusal set aside, for the log line of a key that finds no copy.
func (m *Manager) hasSetAsideCopy(username string) bool {
	if m.credStore == "" || username == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(m.credStore, sanitizeUser(username)+".json"+setAsideCopySuffix))
	return err == nil
}
