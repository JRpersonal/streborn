// forgetlogin.go: the owner takes ONE account's Spotify login off this speaker
// (idea #2584). ForgetLogins (forgetlogins.go) removes all of them.
//
// An account that is only stored here goes without touching the engine: the
// music plays on. The account the speaker is logged in as takes the engine
// down with it, and the speaker then logs in with another login it still
// holds, so the keys of the household's other accounts keep playing.

package spotify

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/JRpersonal/streborn/anonymise"
)

// ForgetLoginResult says what ForgetLogin did.
type ForgetLoginResult struct {
	// Removed is false when the speaker held no login of that account.
	Removed bool `json:"removed"`
	// EngineRestarted says whether a running engine was restarted because the
	// account was the one it was logged in as.
	EngineRestarted bool `json:"engineRestarted"`
}

// ForgetLogin removes the login of one account: the active one, every copy and
// what the speaker knows about the account. The other accounts stay. It fails
// when a file that holds the login could not be changed; calling it again
// retries.
func (m *Manager) ForgetLogin(username string) (ForgetLoginResult, error) {
	var res ForgetLoginResult
	username = strings.TrimSpace(username)
	if username == "" {
		return res, errors.New("no account named")
	}
	same := func(v string) bool { return strings.EqualFold(strings.TrimSpace(v), username) }

	m.credMu.Lock()
	defer m.credMu.Unlock()
	// A switch or restore that read this login before drops its write.
	m.mu.Lock()
	m.loginGen++
	m.mu.Unlock()

	cred, ok := m.readStateCredential()
	active := ok && same(cred.Username)
	var failed []string
	if active {
		// Stopped first, so it cannot write the login back.
		res.EngineRestarted = m.stopEngineForForget()
	}

	// Every file that can hold a login, by what is in it. A damaged one that
	// names the account goes too: a repair would bring the login back.
	remove := func(path string) {
		if err := os.Remove(path); err == nil {
			res.Removed = true
		} else if !errors.Is(err, os.ErrNotExist) {
			// The file is named after the account: say which kind it is only.
			failed = append(failed, "a stored login")
		}
	}
	quoted, _ := json.Marshal(strings.ToLower(username))
	sweep := func(dir string, candidate func(string) bool) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, e := range entries {
			if e.IsDir() || !candidate(e.Name()) {
				continue
			}
			path := filepath.Join(dir, e.Name())
			if c, ok := readCredentialFile(path); ok {
				if same(c.Username) {
					remove(path)
				}
				continue
			}
			b, rerr := os.ReadFile(path)
			if rerr == nil && bytes.Contains(bytes.ToLower(b), quoted) {
				remove(path)
			}
		}
	}
	sweep(m.configDir, loginFileInConfigDir)
	copyFile := sanitizeUser(username) + ".json"
	if m.credStore != "" {
		sweep(m.credStore, func(name string) bool {
			for _, own := range []string{accountNamesFile, accountPlansFile, accountRefusedFile} {
				if name == own || strings.HasPrefix(name, own+".") {
					return false
				}
			}
			return accountFileInStore(name)
		})
		// A copy without a readable login in it is known by its name alone.
		if isCredentialCopy(copyFile) {
			remove(filepath.Join(m.credStore, copyFile))
		}
	}

	if active {
		if err := m.replaceActiveLogin(); err != nil {
			failed = append(failed, "state.json")
		} else {
			res.Removed = true
		}
	}
	m.forgetAccountFacts(same, active)

	if len(failed) > 0 {
		err := fmt.Errorf("could not remove %s", strings.Join(failed, ", "))
		m.logger.Warn("spotify: the owner removed one Spotify login from this speaker, but it could not be deleted everywhere",
			"user", anonymise.MaskAccount(username), "err", err)
		return res, err
	}
	m.logger.Info("spotify: the owner removed one Spotify login from this speaker",
		"user", anonymise.MaskAccount(username), "removed", res.Removed, "wasActive", active, "engineRestarted", res.EngineRestarted)
	return res, nil
}

// replaceActiveLogin puts the first other login the speaker holds in place of
// the active one, or leaves state.json without a login when there is none.
// The account that leaves must be gone from the store already. Caller holds
// credMu.
func (m *Manager) replaceActiveLogin() error {
	path := filepath.Join(m.configDir, "state.json")
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	st := map[string]json.RawMessage{}
	if err := json.Unmarshal(b, &st); err != nil {
		return err
	}
	delete(st, "credentials")
	out, err := json.Marshal(st)
	if err != nil {
		return err
	}
	if err := writeFileAtomic(path, out, 0o600); err != nil {
		return err
	}
	// Refused accounts last: they would log in and play nothing.
	m.mu.Lock()
	m.loadRefusedAccountsLocked()
	refused := m.refusedSnapshotLocked()
	m.mu.Unlock()
	var next *AccountCredential
	for _, c := range m.exportAllLocked(true) {
		_, bad := refused[c.Username]
		if !bad {
			next = &c
			break
		}
		if next == nil {
			next = &c
		}
	}
	if next == nil {
		return nil
	}
	return m.writeActiveCredentialLocked(storedCredential{Username: next.Username, Data: next.Data})
}

// forgetAccountFacts drops the name, the plan and the refusal filed under the
// account, and, when it was the active one, what was read about the session.
func (m *Manager) forgetAccountFacts(same func(string) bool, active bool) {
	m.storeWriteMu.Lock()
	defer m.storeWriteMu.Unlock()
	if m.credStore != "" {
		for _, name := range []string{accountNamesFile, accountPlansFile, accountRefusedFile} {
			path := filepath.Join(m.credStore, name)
			b, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			facts := map[string]json.RawMessage{}
			if json.Unmarshal(b, &facts) != nil {
				continue
			}
			changed := false
			for id := range facts {
				if same(id) {
					delete(facts, id)
					changed = true
				}
			}
			if !changed {
				continue
			}
			out, err := json.Marshal(facts)
			if err == nil {
				err = writeFileAtomic(path, out, 0o644)
			}
			if err != nil {
				m.logger.Warn("spotify: could not drop what was stored about a removed account", "file", name, "err", err)
			}
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	// nil makes the next reader load the files again.
	m.accountNames, m.accountPlans, m.refusedAccounts = nil, nil, nil
	m.keyAcctLast, m.keyAcctLastAt = keyAccountChoice{}, time.Time{}
	m.keyRefusedSwitch = refusedKeySwitch{}
	if active {
		m.resetProductStateLocked()
		m.credReject = credRejectState{}
	}
}
