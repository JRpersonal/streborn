// forgetlogins.go: the owner takes every Spotify login off this speaker
// (discussions #2434 and #2533).
//
// The speaker keeps the login of whoever chose its "(STR)" entry in the
// Spotify app: go-librespot's saved login in state.json, a copy per account in
// the multi-account store (sp-accounts/, accounts.go), what each account is
// called and which plan it is on, and the login Spotify refused, if any. Keys
// play with these logins, also keys saved by another person (keyaccount.go,
// busyaccount.go): that is what makes a household speaker work, and it is
// also why somebody who logged a speaker in by accident, or who does not want
// a key of somebody else to start their account, needs a way to take the
// login off again. Until now the only one was removing STR from the speaker:
// a Bose factory reset does not touch /mnt/nv/streborn (docs/THREAT-MODEL.md).
//
// ForgetLogins removes all of them and restarts the engine without a login, so
// the speaker is exactly where a fresh install is: its "(STR)" entry stays in
// the Spotify app and the next person who chooses it logs it in again. What
// stays: the keys (a Spotify key keeps the account id it was saved under, and
// plays with whatever login the speaker holds when pressed, see keyaccount.go),
// the streaming quality choice, the busy-account switch and the engine's
// device id and volume in state.json.
//
// Nothing that was read before the forget may write a login after it: the
// engine is stopped and held back while the files go (credMu), and a switch
// or restore that read a login earlier drops its write (loginGen).

package spotify

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// errLoginsForgotten is what a login write returns when the owner removed every
// login from the speaker after the login being written was read.
var errLoginsForgotten = errors.New("the Spotify logins were removed from this speaker meanwhile")

// ForgetLoginsResult says what ForgetLogins removed: counts only, never an
// account.
type ForgetLoginsResult struct {
	// Accounts is how many different accounts had a login on the speaker.
	Accounts int `json:"accounts"`
	// Files is how many files were removed or rewritten.
	Files int `json:"files"`
	// EngineRestarted says whether a running engine was stopped and started
	// again without a login.
	EngineRestarted bool `json:"engineRestarted"`
}

// loginGeneration is the current forget generation (see Manager.loginGen).
func (m *Manager) loginGeneration() uint64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.loginGen
}

// ForgetLogins removes every Spotify login this speaker holds and restarts the
// engine with none. It fails only when a file that holds a login could not be
// removed; the error then names what is left, and calling it again retries.
func (m *Manager) ForgetLogins() (ForgetLoginsResult, error) {
	m.credMu.Lock()
	defer m.credMu.Unlock()
	m.mu.Lock()
	m.loginGen++
	m.mu.Unlock()

	var res ForgetLoginsResult
	res.EngineRestarted = m.stopEngineForForget()
	accounts, files, err := m.removeLoginFiles()
	res.Accounts, res.Files = len(accounts), files

	m.storeWriteMu.Lock()
	m.mu.Lock()
	// What the speaker remembered about the accounts goes with their logins;
	// nil makes the next reader load the (now absent) files again.
	m.accountNames, m.accountPlans, m.refusedAccounts = nil, nil, nil
	m.resetProductStateLocked()
	m.planLearn.nameAsks = nil
	m.planLearn.asks, m.planLearn.lastWhy, m.planLearn.lastAt = nil, "", time.Time{}
	m.keyAcctLast, m.keyAcctLastAt = keyAccountChoice{}, time.Time{}
	m.keyRefusedSwitch = refusedKeySwitch{}
	m.credReject = credRejectState{}
	m.busy.aside, m.busy.asideLoaded = accountAside{}, false
	m.mu.Unlock()
	m.storeWriteMu.Unlock()

	if err != nil {
		m.logger.Warn("spotify: the owner removed the Spotify logins from this speaker, but some could not be deleted",
			"accounts", res.Accounts, "files", res.Files, "err", err)
	} else {
		// Counts only: which accounts they were is nobody's business here.
		m.logger.Info("spotify: the owner removed every Spotify login from this speaker; the engine starts without one and waits for a tap in the Spotify app",
			"accounts", res.Accounts, "files", res.Files, "engineRestarted", res.EngineRestarted)
	}
	// A stopped engine needs no kick: its run ended as a requested restart,
	// so the supervise loop starts the next one after its short pause, and
	// that start has been waiting in runOnce for credMu.
	return res, err
}

// stopEngineForForget stops a running engine and waits until it has exited, so
// it cannot write its login back after the files are gone. The next start
// waits in runOnce until the caller releases credMu. Reports whether an engine
// was running. Caller holds credMu.
func (m *Manager) stopEngineForForget() bool {
	m.mu.Lock()
	cancel := m.runCancel
	var proc *os.Process
	if m.cmd != nil {
		proc = m.cmd.Process
	}
	m.mu.Unlock()
	if cancel == nil || proc == nil || proc.Signal(syscall.Signal(0)) != nil {
		return false
	}
	m.mu.Lock()
	m.restartAskedAt = time.Now() // the restart is on its way (engineStartedSince)
	m.mu.Unlock()
	// exec.CommandContext kills the process; runOnce reaps it once its output
	// closes. Up to ~5 s.
	cancel()
	for i := 0; i < 50; i++ {
		if proc.Signal(syscall.Signal(0)) != nil {
			return true
		}
		time.Sleep(100 * time.Millisecond)
	}
	m.logger.Warn("spotify: the engine did not exit within 5 s of the stop for the login removal; removing the logins anyway", "pid", proc.Pid)
	return true
}

// removeLoginFiles deletes every file that holds a Spotify login or what the
// speaker knows about an account, and takes the login out of state.json while
// keeping the engine's other state. It returns the accounts whose logins were
// found and how many files changed. Caller holds credMu.
func (m *Manager) removeLoginFiles() (accounts map[string]bool, files int, err error) {
	accounts = map[string]bool{}
	note := func(path string) {
		if c, ok := readCredentialFile(path); ok {
			accounts[c.Username] = true
		}
	}
	var failed []string
	remove := func(path string) {
		if rerr := os.Remove(path); rerr == nil {
			files++
		} else if !errors.Is(rerr, os.ErrNotExist) {
			failed = append(failed, filepath.Base(path))
		}
	}

	// The active login: state.json keeps everything but .credentials.
	statePath := filepath.Join(m.configDir, "state.json")
	if b, rerr := os.ReadFile(statePath); rerr == nil {
		st := map[string]json.RawMessage{}
		if json.Unmarshal(b, &st) != nil {
			// Unreadable: it may still hold the login, and the engine makes a
			// new one without it.
			remove(statePath)
		} else if raw, ok := st["credentials"]; ok {
			var c storedCredential
			if json.Unmarshal(raw, &c) == nil && strings.TrimSpace(c.Username) != "" {
				accounts[strings.TrimSpace(c.Username)] = true
			}
			delete(st, "credentials")
			out, merr := json.Marshal(st)
			if merr == nil {
				merr = writeFileAtomic(statePath, out, 0o600)
			}
			if merr != nil {
				failed = append(failed, "state.json")
			} else {
				files++
			}
		}
	}

	// The engine's legacy login file, the refused login and the damaged
	// state file a repair kept (all may hold a login), with their set-aside
	// variants.
	if entries, rerr := os.ReadDir(m.configDir); rerr == nil {
		for _, e := range entries {
			name := e.Name()
			if e.IsDir() || !loginFileInConfigDir(name) {
				continue
			}
			path := filepath.Join(m.configDir, name)
			note(path)
			remove(path)
		}
	}

	// The multi-account store: every copy (also one set aside as refused) and
	// the names, plans and refusals filed under the accounts. Other files there
	// (the busy-account switch) are settings of the speaker and stay.
	m.storeWriteMu.Lock()
	if entries, rerr := os.ReadDir(m.credStore); rerr == nil {
		for _, e := range entries {
			name := e.Name()
			if e.IsDir() || !accountFileInStore(name) {
				continue
			}
			path := filepath.Join(m.credStore, name)
			note(path)
			remove(path)
		}
	}
	m.storeWriteMu.Unlock()

	if len(failed) > 0 {
		return accounts, files, fmt.Errorf("could not remove %s", strings.Join(failed, ", "))
	}
	return accounts, files, nil
}

// loginFileInConfigDir reports whether name, a file in the engine's config
// directory, can hold a Spotify login: the legacy credentials.json, the
// refused-login backup, the damaged-state backup, and any variant of them set
// aside under another suffix.
func loginFileInConfigDir(name string) bool {
	for _, base := range []string{"credentials.json", rejectedCredentialFile, corruptStateFile} {
		if name == base || strings.HasPrefix(name, base+".") {
			return true
		}
	}
	return false
}

// accountFileInStore reports whether name, a file in the multi-account store,
// belongs to an account: a login copy (also one set aside as refused, and the
// temp file of an interrupted write), the names, plans and refusals, or the
// account set aside (accountaside.go).
func accountFileInStore(name string) bool {
	return strings.HasSuffix(name, ".json") || strings.Contains(name, ".json.") ||
		name == accountAsideFile || strings.HasPrefix(name, accountAsideFile+".")
}
