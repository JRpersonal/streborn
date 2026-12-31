package spotify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
// It is asked for, in this order (learnStoredPlan):
//
//  1. the other STR speakers on the LAN: the one the account usually plays on
//     knows its plan (householdspeakers.go). No Spotify call at all.
//  2. Spotify's own client endpoint for the account's product state, with a
//     token the engine mints for the stored login without switching to it (POST
//     /token/account). Undocumented; public clients use it with nothing but the
//     bearer token.
//  3. the Web API's /v1/me with the same token. Last, because the client id all
//     these engines share is rate-limited most of the time (field 2026-12-26:
//     429 on every try, on two speakers).
//
// When:
//
//   - a few seconds after a login was copied to this speaker, and a while after
//     the engine logged in, in the background, so the answer is there before a
//     key needs it;
//   - once on the key press itself, when it is still missing
//     (freeHouseholdAccount, inside busyCheckBudget).
//
// A round is at most planLearnRetries+1 tries, far apart. A try that only a 429
// kept from an answer is not one of them: it is repeated after Spotify's quiet
// window, at most len(planLearnThrottled) times a round. The round ends as soon
// as every plan is known, and an account that gave no plan planLearnMaxAsks
// times is left alone until the agent starts again or its login is copied anew;
// a 429 and an engine that cannot mint tokens do not count there either, they
// say nothing about the account. Every new engine process starts a fresh round,
// so a swapped engine is asked soon and not after the old one's waits. Nothing
// is written unless a plan was learned (rememberAccountPlan). Refused accounts
// are not asked about: they are never picked anyway.

// storedPlanMeURL is where a stored account's plan is read; a variable only so
// a test can answer as Spotify. productStateURL is the client endpoint that
// goes first.
var (
	storedPlanMeURL = spotifyMeURL
	productStateURL = "https://spclient.wg.spotify.com/melody/v1/product_state"
)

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
	// planLearnThrottled are the least waits after a try Spotify answered with
	// 429; the quiet window is waited out when it is longer.
	planLearnThrottled = []time.Duration{time.Minute, 2 * time.Minute, 5 * time.Minute, 15 * time.Minute, 30 * time.Minute, time.Hour}
)

const (
	// planLearnMaxAsks bounds how often one account is asked about in vain.
	planLearnMaxAsks = 4
	// planLearnTimeout bounds one account's token and answer.
	planLearnTimeout = 20 * time.Second
	// productStateTimeout keeps a client endpoint that does not answer from
	// using up the time of the Web API behind it.
	productStateTimeout = 3 * time.Second
	// planLearnSpeakersTimeout bounds asking the other speakers in the
	// background; on a key press it is speakersPressTimeout.
	planLearnSpeakersTimeout = 4 * time.Second
)

// planLearnState is the background read's memory. Guarded by m.mu.
type planLearnState struct {
	// round numbers the rounds; a newer one ends an older one. running says
	// whether the newest is still going.
	round   uint64
	running bool
	// engineRun is the engine process the newest round started under.
	engineRun uint64
	// asks counts, per account, the questions that ended without a plan.
	asks map[string]int
	// nameAsks is when each account's name was last asked for
	// (accountnameprofile.go).
	nameAsks map[string]time.Time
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

// planLearnRound is what a round works with, read once when it starts.
type planLearnRound struct {
	waits, throttled []time.Duration
	urls             planURLs
}

// planURLs are the two Spotify addresses a plan is asked at.
type planURLs struct{ state, me string }

func currentPlanURLs() planURLs { return planURLs{state: productStateURL, me: storedPlanMeURL} }

// startPlanLearn starts a round, its first try after wait. A round under way is
// left to finish, unless replace is set or it began under another engine
// process: what kept that one from an answer may be gone.
func (m *Manager) startPlanLearn(wait time.Duration, replace bool) {
	m.mu.Lock()
	if m.planLearn.running && !replace && m.planLearn.engineRun == m.engineRun {
		m.mu.Unlock()
		return
	}
	m.planLearn.round++
	m.planLearn.running, m.planLearn.engineRun = true, m.engineRun
	round := m.planLearn.round
	m.mu.Unlock()
	go m.runPlanLearn(round, planLearnRound{
		waits:     append([]time.Duration{wait}, planLearnRetries...),
		throttled: planLearnThrottled,
		urls:      currentPlanURLs(),
	})
}

// runPlanLearn is one round, until every stored account's plan is known or its
// tries are used up.
func (m *Manager) runPlanLearn(round uint64, r planLearnRound) {
	defer func() {
		m.mu.Lock()
		if m.planLearn.round == round {
			m.planLearn.running = false
		}
		m.mu.Unlock()
	}()
	wait, more := r.waits[0], true
	for more {
		time.Sleep(wait)
		m.mu.Lock()
		current := m.planLearn.round == round
		m.mu.Unlock()
		if !current {
			return
		}
		m.learnProfileNames()
		missing := m.accountsWithoutPlan()
		if len(missing) == 0 {
			return
		}
		speakers := m.newSpeakersLook(planLearnSpeakersTimeout)
		limited := false
		for _, account := range missing {
			ctx, cancel := context.WithTimeout(context.Background(), planLearnTimeout)
			res := m.learnStoredPlan(ctx, account, r.urls, speakers)
			cancel()
			limited = limited || res.limited
			if res.why != "" {
				m.logger.Info("spotify: could not learn a stored account's plan yet", "user", anonymise.MaskAccount(account), "why", res.why)
			}
		}
		if len(m.accountsWithoutPlan()) == 0 {
			return
		}
		m.mu.Lock()
		quiet := time.Until(m.productQuietUntil)
		m.mu.Unlock()
		wait, more = r.next(limited, quiet)
	}
}

// next is the wait before the round's next try, false when it has none left.
// limited says that only Spotify's 429 kept the last one from an answer: it is
// repeated once quiet, the rest of the quiet window, is over, and uses up one of
// the throttled waits instead of a try.
func (r *planLearnRound) next(limited bool, quiet time.Duration) (time.Duration, bool) {
	if limited && len(r.throttled) > 0 {
		wait := max(r.throttled[0], quiet)
		r.throttled = r.throttled[1:]
		return wait, true
	}
	if r.waits = r.waits[1:]; len(r.waits) == 0 {
		return 0, false
	}
	return r.waits[0], true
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
		if !m.hasUsableAccountCopy(account) {
			continue
		}
		out = append(out, account)
	}
	return out
}

// learnedPlan is what one attempt to learn a plan came to.
type learnedPlan struct {
	// why is "" when the plan is known now, otherwise what each source said.
	why string
	// token is the minted token, when one was needed: the caller can ask for the
	// account's playing state without a second login.
	token string
	// limited: only Spotify's rate limit stood in the way of the last source.
	limited bool
}

// learnStoredPlan asks each source once for a stored account's plan, without
// switching to it, and remembers the first answer. speakers may be nil.
func (m *Manager) learnStoredPlan(ctx context.Context, account string, urls planURLs, speakers *speakersLook) (res learnedPlan) {
	var said []string
	source := ""
	defer func() {
		outcome := res.why
		if res.why == "" {
			outcome = "learned from " + source
			m.logger.Info("spotify: learned a stored account's plan", "user", anonymise.MaskAccount(account),
				"source", source, "before", strings.Join(said, ", "))
		}
		m.mu.Lock()
		m.planLearn.lastAt, m.planLearn.lastWhy = time.Now(), anonymise.MaskAccount(account)+"="+outcome
		m.mu.Unlock()
	}()
	gen := m.loginGeneration()
	// keep files the answer of from. "" when it did.
	keep := func(from, plan, name string) string {
		if why := m.keepLearnedPlan(gen, account, plan, name); why != "" {
			return from + ": " + why
		}
		source = from
		return ""
	}
	failed := func(limited bool) learnedPlan {
		return learnedPlan{why: strings.Join(said, ", "), token: res.token, limited: limited}
	}

	if seen := speakers.get(ctx); seen.plans[accountKey(account)] != "" {
		if why := keep(planFromSpeaker, seen.plans[accountKey(account)], ""); why != "" {
			said = append(said, why)
			return failed(false)
		}
		return learnedPlan{}
	} else if seen.asked > 0 {
		said = append(said, fmt.Sprintf("other speakers: %d of %d answered, none knows it", seen.answered, seen.asked))
	}

	token, noToken := m.storedAccountToken(ctx, account)
	if token == "" {
		if noToken.why != whyCannotMint {
			m.countPlanAsk(account)
		}
		said = append(said, noToken.why)
		return failed(false)
	}
	res.token = token

	sctx, cancel := context.WithTimeout(ctx, productStateTimeout)
	data, err := m.spotifyWebGetWith(sctx, urls.state, token)
	cancel()
	if err != nil {
		// Its 429 is this endpoint's own and starts no quiet window for the
		// Web API, which is asked next anyway.
		said = append(said, planSourceWhy(planFromProductState, err))
	} else {
		var state struct {
			Product string `json:"product"`
		}
		_ = json.Unmarshal(data, &state)
		why := keep(planFromProductState, state.Product, "")
		if why == "" {
			return learnedPlan{token: token}
		}
		said = append(said, why)
	}

	if m.webAPIQuiet() {
		said = append(said, whyWebQuiet)
		return failed(true)
	}
	data, err = m.spotifyWebGetWith(ctx, urls.me, token)
	if err != nil {
		said = append(said, planSourceWhy(planFromWebAPI, err))
		var limited rateLimitError
		if errors.As(err, &limited) {
			// Not counted: Spotify said "later", nothing about the account.
			m.notePlanThrottled(limited.after)
			return failed(true)
		}
		m.countPlanAsk(account)
		return failed(false)
	}
	m.mu.Lock()
	m.productQuietFor = 0 // the Web API answered
	m.mu.Unlock()
	var me struct {
		Product     string `json:"product"`
		DisplayName string `json:"display_name"`
	}
	_ = json.Unmarshal(data, &me)
	if why := keep(planFromWebAPI, me.Product, me.DisplayName); why != "" {
		said = append(said, why)
		m.countPlanAsk(account)
		return failed(false)
	}
	return learnedPlan{token: token}
}

// The sources of a plan, as the log and the debug section name them.
const (
	planFromSpeaker      = "another speaker"
	planFromProductState = "product-state"
	planFromWebAPI       = "web-api"
)

// planSourceWhy says why source gave no plan: with the HTTP status when it
// answered with one ("product-state-403").
func planSourceWhy(source string, err error) string {
	var limited rateLimitError
	var status webStatusError
	switch {
	case errors.As(err, &limited):
		return source + "-429"
	case errors.As(err, &status):
		return fmt.Sprintf("%s-%d", source, status.code)
	}
	return source + ": " + err.Error()
}

// keepLearnedPlan remembers a plan, and a display name when there is one. gen is
// loginGeneration() from before the question: under credMu, which ForgetLogins
// holds from start to end, so an answer about a login the owner removed
// meanwhile leaves neither here. "" when the plan was kept.
func (m *Manager) keepLearnedPlan(gen uint64, account, plan, name string) string {
	m.credMu.Lock()
	defer m.credMu.Unlock()
	if m.loginGeneration() != gen {
		return errLoginsForgotten.Error()
	}
	if name != "" {
		m.rememberAccountName(account, name)
	}
	if plan = cleanPlan(plan); plan == "" {
		return "no plan in the answer"
	}
	m.rememberAccountPlan(account, plan)
	return ""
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
