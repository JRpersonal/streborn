package spotify

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/JRpersonal/streborn/anonymise"
)

// Learning the plan of a stored account the engine is not logged in as.
//
// The plan of an account used to be read only while it was the one logged in.
// A login copied from another speaker that never played here therefore stayed
// "plan-unknown" for good, and an account of unknown plan is never picked to
// stand in for another one (keyaccount.go, it may be a free account). Field
// case 2026-12-26: a speaker held the logins of two Premium accounts, the first
// one was playing in another room, a key of it was pressed, and the second one
// was passed over for that reason alone. The key took the first account's
// session and the other room went silent.
//
// The engine can mint a token for a stored login without switching to it (POST
// /token/account), and /v1/me answers the plan for it. That is asked:
//
//   - a few seconds after a login was copied to this speaker, and a while after
//     the engine logged in, in the background, so the answer is there before a
//     key needs it;
//   - once on the key press itself, when it is still missing
//     (freeHouseholdAccount, inside busyCheckBudget).
//
// A round is at most planLearnRetries+1 tries, far apart and never inside the
// quiet window Spotify's 429 started; it ends as soon as every plan is known,
// and an account that gave no plan planLearnMaxAsks times is left alone until
// the agent starts again or its login is copied anew. Nothing is written unless
// a plan was learned (rememberAccountPlan). Refused accounts are not asked
// about: they are never picked anyway.

// storedPlanMeURL is where a stored account's plan is read; a variable only so
// a test can answer as Spotify.
var storedPlanMeURL = spotifyMeURL

// Vars so the tests can shorten them.
var (
	// planLearnAfterCopy is the wait after a login was copied here: long
	// enough for the app to copy the other logins too.
	planLearnAfterCopy = 5 * time.Second
	// planLearnAfterLogin is the wait after the engine logged in. A login is
	// usually followed by somebody listening, which goes first.
	planLearnAfterLogin = time.Minute
	// planLearnRetries are the waits before the further tries of one round.
	planLearnRetries = []time.Duration{2 * time.Minute, 10 * time.Minute, time.Hour}
)

const (
	// planLearnMaxAsks bounds how often one account is asked about in vain.
	planLearnMaxAsks = 4
	// planLearnTimeout bounds one account's token and answer.
	planLearnTimeout = 20 * time.Second
)

// planLearnState is the background read's memory. Guarded by m.mu.
type planLearnState struct {
	// round numbers the rounds; a newer one ends an older one. running says
	// whether the newest is still going.
	round   uint64
	running bool
	// asks counts, per account, the questions that ended without a plan.
	asks map[string]int
	// lastWhy / lastAt are the newest outcome, for the debug section.
	lastWhy string
	lastAt  time.Time
}

// accountPlanKnown reports whether the speaker knows a plan for account.
func (m *Manager) accountPlanKnown(account string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.accountPlanLocked(account, m.productUser) != ""
}

// forgetPlanAsks lets account be asked about again: its login is new here.
func (m *Manager) forgetPlanAsks(account string) {
	m.mu.Lock()
	delete(m.planLearn.asks, account)
	m.mu.Unlock()
}

// startPlanLearn starts a round, its first try after wait. With replace a round
// under way gives way to this one; otherwise it is left to finish.
func (m *Manager) startPlanLearn(wait time.Duration, replace bool) {
	m.mu.Lock()
	if m.planLearn.running && !replace {
		m.mu.Unlock()
		return
	}
	m.planLearn.round++
	m.planLearn.running = true
	round := m.planLearn.round
	m.mu.Unlock()
	waits := append([]time.Duration{wait}, planLearnRetries...)
	go m.runPlanLearn(round, waits, storedPlanMeURL)
}

// runPlanLearn is one round: a try after each of waits, until every stored
// account's plan is known.
func (m *Manager) runPlanLearn(round uint64, waits []time.Duration, meURL string) {
	defer func() {
		m.mu.Lock()
		if m.planLearn.round == round {
			m.planLearn.running = false
		}
		m.mu.Unlock()
	}()
	for _, wait := range waits {
		m.mu.Lock()
		if quiet := time.Until(m.productQuietUntil); quiet > wait {
			wait = quiet
		}
		m.mu.Unlock()
		time.Sleep(wait)
		m.mu.Lock()
		current := m.planLearn.round == round
		m.mu.Unlock()
		if !current {
			return
		}
		missing := m.accountsWithoutPlan()
		if len(missing) == 0 {
			return
		}
		for _, account := range missing {
			if m.webAPIQuiet() {
				break // the next try waits the window out
			}
			ctx, cancel := context.WithTimeout(context.Background(), planLearnTimeout)
			_, why := m.learnStoredPlan(ctx, account, meURL)
			cancel()
			if why != "" {
				m.logger.Info("spotify: could not learn a stored account's plan yet", "user", anonymise.MaskAccount(account), "why", why)
			}
		}
	}
}

// accountsWithoutPlan lists the stored accounts whose plan is worth asking for:
// unknown, not refused, a usable login, not asked too often in vain, and not
// the account logged in, whose plan the engine itself reports. In name order.
func (m *Manager) accountsWithoutPlan() []string {
	active := ""
	if cred, ok := m.readStateCredential(); ok {
		active = strings.TrimSpace(cred.Username)
	}
	var out []string
	for _, account := range m.storedAccounts() {
		if account == active {
			continue
		}
		m.mu.Lock()
		worn := m.planLearn.asks[account] >= planLearnMaxAsks || account == m.productUser
		m.mu.Unlock()
		if worn {
			continue
		}
		if _, why := m.accountWorks(account, ""); why != keyAcctPlanUnknown {
			continue
		}
		if cred, found, err := m.readAccountCredential(account); !found || err != nil || m.isRejectedCredential(cred) {
			continue
		}
		out = append(out, account)
	}
	return out
}

// learnStoredPlan asks Spotify once for a stored account's plan, without
// switching to it, and remembers the answer. why is "" when the plan is known
// now. The minted token is returned whenever there is one, so the caller can
// ask for the account's playing state without a second login.
func (m *Manager) learnStoredPlan(ctx context.Context, account, meURL string) (token, why string) {
	defer func() {
		m.mu.Lock()
		m.planLearn.lastAt, m.planLearn.lastWhy = time.Now(), anonymise.MaskAccount(account)+"="+orLearned(why)
		m.mu.Unlock()
	}()
	if m.webAPIQuiet() {
		return "", whyWebQuiet
	}
	gen := m.loginGeneration()
	token, failed := m.storedAccountToken(ctx, account)
	if token == "" {
		m.countPlanAsk(account)
		return "", failed.why
	}
	data, err := m.spotifyWebGetWith(ctx, meURL, token)
	if err != nil {
		var limited rateLimitError
		if errors.As(err, &limited) {
			// Not counted: Spotify said "later", nothing about the account.
			m.notePlanThrottled(limited.after)
			return token, whyWeb429
		}
		m.countPlanAsk(account)
		return token, "web-api: " + err.Error()
	}
	var me struct {
		Product     string `json:"product"`
		DisplayName string `json:"display_name"`
	}
	_ = json.Unmarshal(data, &me)
	plan := cleanPlan(me.Product)
	m.mu.Lock()
	m.productQuietFor = 0 // Spotify answered
	m.mu.Unlock()
	// Under credMu, which ForgetLogins holds from start to end: an answer about
	// a login the owner removed meanwhile must not leave its name or plan here.
	m.credMu.Lock()
	defer m.credMu.Unlock()
	if m.loginGeneration() != gen {
		return "", errLoginsForgotten.Error()
	}
	if me.DisplayName != "" {
		m.rememberAccountName(account, me.DisplayName)
	}
	if plan == "" {
		m.countPlanAsk(account)
		return token, "no plan in the answer"
	}
	m.rememberAccountPlan(account, plan)
	return token, ""
}

// countPlanAsk notes a question about account that ended without a plan.
func (m *Manager) countPlanAsk(account string) {
	m.mu.Lock()
	if m.planLearn.asks == nil {
		m.planLearn.asks = map[string]int{}
	}
	m.planLearn.asks[account]++
	m.mu.Unlock()
}

// orLearned is why for the debug section, "learned" when nothing went wrong.
func orLearned(why string) string {
	if why == "" {
		return "learned"
	}
	return why
}
