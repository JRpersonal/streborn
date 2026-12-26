package spotify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/JRpersonal/streborn/anonymise"
)

// Every Spotify login a speaker holds, and copying them all (Jens, 2026-12-20:
// "lassen sich nicht mehr als 1 Spotify-Account auf die Lautsprecher kopieren,
// bei mir wird immer nur einer angezeigt").
//
// A speaker keeps one login it plays with (state.json) and a copy per account
// that ever played on it (the per-account store, captureLoop), which a key of
// that account switches to. ExportCredential hands out only the first, and
// ImportCredential makes what it receives the login the speaker plays with, so
// copying two accounts to every speaker left each speaker with the second one
// in front and the app could name only that one. ExportAllCredentials and
// ImportStoredCredential move every login as a stored copy instead, and leave
// the login each speaker plays with where it is.

// IsCredentialRejected reports whether err is the refusal of a login Spotify
// already rejected on this speaker, for the HTTP layer to answer 409 with.
func IsCredentialRejected(err error) bool { return errors.Is(err, errCredentialRejected) }

// AccountCredential is one login a speaker holds: Active is the one the engine
// starts with, Name what the account is called when the speaker learned it, Plan
// what plan it is on when the speaker knows it: for the speaker that receives
// the copy, and for the others that ask (householdspeakers.go).
type AccountCredential struct {
	Username string `json:"username"`
	Data     []byte `json:"data,omitempty"`
	Active   bool   `json:"active"`
	Name     string `json:"name,omitempty"`
	Plan     string `json:"plan,omitempty"`
}

// StoredImportResult says what ImportStoredCredential did: Active when the
// speaker had no login at all and now plays with this one, Unchanged when it
// already held exactly this copy and nothing was written.
type StoredImportResult struct {
	Active    bool `json:"active"`
	Unchanged bool `json:"unchanged"`
}

// ExportAllCredentials returns every usable login this speaker holds, the one
// it plays with first, then the stored copies by account. A login Spotify
// already rejected here (credreject.go) and the copies set aside for one
// (".json.rejected") are left out: they cannot log in anywhere. withData false
// leaves the login bytes out, for a list on screen.
func (m *Manager) ExportAllCredentials(withData bool) []AccountCredential {
	m.credMu.Lock()
	defer m.credMu.Unlock()
	return m.exportAllLocked(withData)
}

// exportAllLocked is ExportAllCredentials. Caller holds credMu.
func (m *Manager) exportAllLocked(withData bool) []AccountCredential {
	names := m.AccountNames()
	seen := map[string]bool{}
	var out []AccountCredential
	add := func(c storedCredential, active bool) {
		user := strings.TrimSpace(c.Username)
		if user == "" || len(c.Data) == 0 || m.isRejectedCredential(c) {
			return
		}
		key := strings.ToLower(user)
		if seen[key] {
			return
		}
		seen[key] = true
		ac := AccountCredential{Username: user, Active: active, Name: names[user]}
		if withData {
			ac.Data = c.Data
		}
		m.mu.Lock()
		ac.Plan = m.accountPlanLocked(user, m.productUser)
		m.mu.Unlock()
		out = append(out, ac)
	}
	if cred, ok := m.readStateCredential(); ok {
		add(cred, true)
	}
	entries, _ := os.ReadDir(m.credStore)
	var copies []storedCredential
	for _, e := range entries {
		if e.IsDir() || !isCredentialCopy(e.Name()) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(m.credStore, e.Name()))
		if err != nil {
			continue
		}
		var c storedCredential
		if json.Unmarshal(data, &c) != nil {
			continue
		}
		if c.Username == "" {
			c.Username = strings.TrimSuffix(e.Name(), ".json")
		}
		copies = append(copies, c)
	}
	sort.Slice(copies, func(i, j int) bool { return copies[i].Username < copies[j].Username })
	for _, c := range copies {
		add(c, false)
	}
	return out
}

// ImportStoredCredential stores a login copied from another speaker as this
// speaker's copy for that account, without touching the login it plays with
// and without restarting the engine: a key of that account switches to it when
// it is pressed. Only a speaker that holds no login at all takes it as the one
// it plays with, because there is nothing to keep then. name, when given, is
// what the account is called, so this speaker can show it before Spotify ever
// answered it. A "plan" in data is the plan the other speaker knows for the
// account: taken when this speaker knows none itself, so the login can stand in
// for a busy account from the start (busyaccount.go). Without one the plan is
// read in the background (accountplanlearn.go).
//
// A login Spotify already rejected here is refused with errCredentialRejected.
// The copy is written only when it is missing or differs (NAND wear).
func (m *Manager) ImportStoredCredential(ctx context.Context, data []byte, name string) (StoredImportResult, error) {
	var res StoredImportResult
	var cred storedCredential
	if json.Unmarshal(data, &cred) != nil || strings.TrimSpace(cred.Username) == "" || len(cred.Data) == 0 {
		return res, errors.New("not a Spotify login")
	}
	cred.Username = strings.TrimSpace(cred.Username)
	if m.isRejectedCredential(cred) {
		return res, errCredentialRejected
	}
	var extra struct {
		Plan string `json:"plan"`
	}
	_ = json.Unmarshal(data, &extra) // a plan of another shape is no plan
	restart, err := m.storeCopy(cred, &res)
	if err != nil {
		return res, err
	}
	if name != "" {
		m.rememberAccountName(cred.Username, name)
	}
	if plan := cleanPlan(extra.Plan); plan != "" && !m.accountPlanKnown(cred.Username) {
		m.rememberAccountPlan(cred.Username, plan)
	}
	if !res.Active && !m.accountPlanKnown(cred.Username) {
		m.forgetPlanAsks(cred.Username)
		m.startPlanLearn(planLearnAfterCopy, true)
	}
	m.logger.Info("spotify: stored a login copied from another speaker",
		"user", anonymise.MaskAccount(cred.Username), "active", res.Active, "unchanged", res.Unchanged)
	if restart {
		m.mu.Lock()
		cancel := m.runCancel
		m.mu.Unlock()
		if cancel != nil {
			cancel() // the supervise loop starts the engine again with the login
		}
	}
	return res, nil
}

// storeCopy writes cred into the per-account store, and into state.json when
// the speaker has no login there. Reports whether the engine must start again
// to pick up a new active login.
func (m *Manager) storeCopy(cred storedCredential, res *StoredImportResult) (bool, error) {
	m.credMu.Lock()
	defer m.credMu.Unlock()
	blob, err := json.Marshal(cred)
	if err != nil {
		return false, err
	}
	path := filepath.Join(m.credStore, sanitizeUser(cred.Username)+".json")
	same := false
	if old, err := os.ReadFile(path); err == nil {
		var c storedCredential
		if json.Unmarshal(old, &c) == nil && c.Username == cred.Username && bytes.Equal(c.Data, cred.Data) {
			same = true
		}
	}
	if !same {
		if err := os.MkdirAll(m.credStore, 0o755); err != nil {
			return false, err
		}
		if err := writeFileAtomic(path, blob, 0o600); err != nil {
			return false, err
		}
	}
	if _, ok := m.readStateCredential(); !ok {
		if err := m.writeActiveCredentialLocked(cred); err != nil {
			return false, err
		}
		res.Active = true
		return true, nil
	}
	res.Unchanged = same
	return false, nil
}
