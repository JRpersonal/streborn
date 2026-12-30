package spotify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/JRpersonal/streborn/anonymise"
)

// Changing the account by restarting the engine costs a key about five
// seconds on a speaker (live Portable, 2026-12-29), nearly all of them spent on
// starting the engine and not on the login. An engine that lists
// "switch_account" logs the other account in while it runs (POST
// /account/switch) and drops the old session only once the new one is there.
//
// The restart stays as the safety net. The login is already in state.json when
// the engine is asked, so whatever goes wrong here, a refused login included,
// takes the way it always took: restart, and the refusal handling after it
// (switchrefused.go).

// engineFeatureSwitchAccount: POST /account/switch changes the account of the
// running engine (JRpersonal/go-librespot).
const engineFeatureSwitchAccount = "switch_account"

// switchInPlaceTimeout is how long the running engine gets. The login takes
// about a second; after this the restart takes over.
var switchInPlaceTimeout = 6 * time.Second

// switchInPlace asks the running engine to change to username, whose login
// cred the caller has staged under the login generation gen. false means the
// caller restarts the engine.
func (m *Manager) switchInPlace(ctx context.Context, username string, cred storedCredential, gen uint64) bool {
	if !m.engineSupports(ctx, engineFeatureSwitchAccount) {
		return false
	}
	if from, to, same := m.bitrateAfterSwitch(); !same {
		m.logger.Info("spotify: the account streams in another quality, restarting the engine to switch to it",
			"user", anonymise.MaskAccount(username), "fromKbps", from, "kbps", to)
		return false
	}
	if m.loginGeneration() != gen {
		return false // the owner has just taken all logins off the speaker
	}

	start := time.Now()
	if err := m.postSwitchAccount(ctx, cred); err != nil {
		m.logger.Warn("spotify: the running engine could not switch the account, restarting it instead",
			"want", anonymise.MaskAccount(username), "tookMs", time.Since(start).Milliseconds(), "err", err)
		return false
	}

	// What an engine start resets for the next login.
	m.mu.Lock()
	m.engineRun++                  // events of the login before belong to that one (accountOfRun)
	m.engineStartedAt = time.Now() // a session that is still settling is waited for, not restarted (engineStartedSince)
	m.runLoginUser = username
	m.mu.Unlock()
	m.noteEngineAccount(username)
	m.confirmSwitchedLogin(username)
	m.logger.Info("spotify: switched account without restarting the engine",
		"user", anonymise.MaskAccount(username), "tookMs", time.Since(start).Milliseconds())
	return true
}

// bitrateAfterSwitch compares the bitrate the engine runs at with the one the
// staged login asks for. The engine reads it at its start only.
func (m *Manager) bitrateAfterSwitch() (from, to int, same bool) {
	plan := m.startPlan()
	m.mu.Lock()
	defer m.mu.Unlock()
	to, _ = effectiveBitrate(m.bitrChoice, plan)
	return m.bitrStarted, to, m.bitrStarted == to && !m.bitrPending
}

func (m *Manager) postSwitchAccount(ctx context.Context, cred storedCredential) error {
	cred.Username = strings.TrimSpace(cred.Username)
	body, err := json.Marshal(cred)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, switchInPlaceTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+m.apiAddr+"/account/switch", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := m.client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("engine answered %d", resp.StatusCode)
	}
	return nil
}
