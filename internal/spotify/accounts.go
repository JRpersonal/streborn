// accounts.go: the multi-account credential plane — per-account credential
// capture and swap, login/product-type detection, and credential
// export/import between speakers.

package spotify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/JRpersonal/streborn/anonymise"
)

// ---- Multi-account credential swap (#27) ----
//
// go-librespot is a single-user receiver: it persists ONE zeroconf credential
// (credentials.json in configDir) and logs in as the last account that tapped
// the device. To recall a preset saved by a different household account, the
// manager keeps a per-account copy of each credential as it taps (captureLoop),
// then on a cross-account recall swaps the right copy into credentials.json and
// restarts go-librespot, which re-reads it at startup (it has no runtime login
// API). The restart takes ~3s, shorter than the box's playback buffer, so the
// switch is audibly seamless. Same-account recall does not switch or restart.

// spotifyMeURL is the one Web API call STR makes. Everything else it needs comes
// from the engine's own API.
const spotifyMeURL = "https://api.spotify.com/v1/me"

// errSpotifyRateLimited marks the one answer that has to change behaviour
// rather than merely be logged.
var errSpotifyRateLimited = errors.New("spotify answered 429, too many requests")

// rateLimitError carries how long Spotify asked to be left alone, and what the
// answer's body said about why (rateLimitBody): reason and message are "" when
// it said nothing.
type rateLimitError struct {
	after   time.Duration
	reason  string
	message string
}

func (e rateLimitError) Error() string {
	s := fmt.Sprintf("%v (retry after %s", errSpotifyRateLimited, e.after)
	if e.reason != "" {
		s += ", reason " + e.reason
	}
	if e.message != "" {
		s += fmt.Sprintf(", message %q", e.message)
	}
	return s + ")"
}

// rateLimitBody reads why Spotify answered 429, from the body of that answer:
// the Web API's error object, {"error":{"status":429,"message":...}}, and the
// reason a quota refusal adds to it ("QUOTA_EXCEEDED" for an application over
// its quota; none for the short-term limit). Every account name tried on one
// field household's speakers was answered 429 for days, three speakers and
// several accounts alike, with nothing in the log to tell the two apart
// (discussion #1077, 2026-12-15). Both values are Spotify's own words about
// the client, never about the account, and are bounded to one short line, so
// they are fit for the log. "" for a body that carries neither.
func rateLimitBody(r io.Reader) (reason, message string) {
	var body struct {
		Error struct {
			Message string `json:"message"`
			Reason  string `json:"reason"`
		} `json:"error"`
	}
	data, _ := io.ReadAll(io.LimitReader(r, 4<<10))
	if json.Unmarshal(data, &body) != nil {
		return "", ""
	}
	return logField(body.Error.Reason), logField(body.Error.Message)
}

// logField makes a value from the network fit for one log line: the first
// line, trimmed, at most 120 characters.
func logField(v string) string {
	if i := strings.IndexAny(v, "\r\n"); i >= 0 {
		v = v[:i]
	}
	v = strings.TrimSpace(v)
	if r := []rune(v); len(r) > 120 {
		v = string(r[:120])
	}
	return v
}
func (e rateLimitError) Unwrap() error { return errSpotifyRateLimited }

const (
	// productRateLimitQuiet is the fallback when Spotify rate-limits without
	// saying for how long.
	productRateLimitQuiet = 30 * time.Minute
	// productRateLimitMin / Max bound what a Retry-After header can ask for:
	// low enough that a short cooldown is honoured as the short cooldown it is
	// (measured: Spotify asked for 42 seconds), high enough that a silly value
	// cannot make the speaker ask in a loop or stop asking for a week.
	productRateLimitMin = 30 * time.Second
	productRateLimitMax = 6 * time.Hour
)

// parseRetryAfter reads the header both ways the spec allows, seconds or an
// HTTP date, and keeps the result inside the bounds above. Spotify sends
// seconds; the date form is here because the spec allows it and a surprise in
// this direction costs a speaker its plan check for a day.
func parseRetryAfter(v string) time.Duration {
	v = strings.TrimSpace(v)
	if v == "" {
		return productRateLimitQuiet
	}
	d := productRateLimitQuiet
	if secs, err := strconv.Atoi(v); err == nil {
		d = time.Duration(secs) * time.Second
	} else if when, err := http.ParseTime(v); err == nil {
		d = time.Until(when)
	}
	return min(max(d, productRateLimitMin), productRateLimitMax)
}

// accountProduct returns the Spotify account product type ("premium"/"free"/
// "open"), cached for a few minutes. The engine's own report (status
// product_type, see engineAccount) is used first; /v1/me is the fallback for
// an engine build that does not report it. When Spotify cannot be asked or does not
// answer, it returns the plan remembered for the logged-in account
// (accountplans.go), and "" only when that is unknown too (the zeroconf token
// may lack the user-read-private scope, in which case /v1/me omits product), so
// callers fall back to the log signal. Best-effort.
//
// The engine used to proxy this (GET /web-api/v1/me). Upstream removed that
// passthrough on 2026-08-29 and offers the session's access token instead, which
// is the better shape anyway: one endpoint that hands out a token beats a
// catch-all proxy. So the speaker asks the engine for a token and makes the one
// call itself. It costs the speaker its own TLS handshake with Spotify, which is
// why this stays strictly best-effort: a speaker that cannot make it simply
// reports "unknown" and the log signal decides.
func (m *Manager) accountProduct(ctx context.Context) string {
	return m.accountProductAt(ctx, spotifyMeURL)
}

// accountProductAt is accountProduct with the endpoint as a parameter, so a test
// can answer as Spotify without the test being a copy of the logic.
func (m *Manager) accountProductAt(ctx context.Context, meURL string) string {
	return m.accountProductRead(ctx, meURL, readPlan)
}

// planRead says which kind of read accountProductRead is.
type planRead int

const (
	// readPlan is the plan check itself.
	readPlan planRead = iota
	// readNameRetry is a scheduled try for the display name
	// (accountnameretry.go): it skips the five minute cache, which would
	// answer from the engine's plan without asking Spotify.
	readNameRetry
	// readNameBurst is one try of the short burst after the engine had no
	// access token (accountnameretry.go). Like readNameRetry, and a failure
	// schedules nothing: the burst decides what comes next.
	readNameBurst
)

// accountProductRead is the plan check; kind says whether it is the check
// itself or a later try for the display name.
func (m *Manager) accountProductRead(ctx context.Context, meURL string, kind planRead) string {
	nameRetry := kind != readPlan
	m.mu.Lock()
	if !nameRetry && m.productType != "" && time.Since(m.productCheckedAt) < 5*time.Minute {
		p := m.productType
		m.mu.Unlock()
		return p
	}
	quiet := m.productQuietUntil
	gen := m.productGen
	m.mu.Unlock()
	// No engine, no question. The plan is read with a token the engine hands
	// out, so a speaker whose engine is not there has nobody to ask, and asking
	// anyway writes a log line every thirty seconds saying so: 31 of them on a
	// speaker that had lost its engine for six hours (2026-09-27). The engine
	// coming back re-arms this by itself.
	if !m.Ready() {
		return m.productPlan()
	}
	// Who the engine is logged in as, asked before anything that can fail: it
	// is a call to the engine next door, not to Spotify, and it is what lets a
	// rate-limited or unreachable Spotify fall back to the plan remembered for
	// THIS account instead of to "unknown".
	user, enginePlan, userOK := m.engineAccount(ctx)
	if userOK {
		m.noteEngineAccount(user)
	}
	// The engine already knows the plan: Spotify's access point tells it at
	// login, no Web API call involved. That answer comes in the same /status
	// as the account, so it is this account's plan, and it is immune to the
	// 429/503 the Web API answers with for hours on some households (#1077).
	// An older engine has no such field and falls through to /v1/me below.
	//
	// The plan is settled then, but /v1/me is still the only place the
	// account's display name comes from (accountnames.go). So an account whose
	// name is not known yet still gets ONE /v1/me call per engine process, for
	// the name alone: its product field does not override the engine's plan.
	// Once the name is known, or that call has been answered, Spotify is not
	// asked again.
	nameOnly := false
	if userOK && m.takeEnginePlan(user, enginePlan, gen) {
		if !m.wantsAccountName(user) {
			return enginePlan
		}
		nameOnly = true
	}
	// What to return when /v1/me cannot be used: the engine's plan when that
	// is what decided, otherwise the fresh or remembered plan.
	fallback := func() string {
		if nameOnly {
			return enginePlan
		}
		return m.productPlan()
	}
	if time.Now().Before(quiet) {
		if nameOnly && kind != readNameBurst {
			// Not asked at all: try again once Spotify's window is over.
			m.scheduleNameRetry(user, gen, "spotify asked to wait")
		}
		return fallback()
	}
	data, err := m.spotifyWebGet(ctx, meURL)
	if err != nil {
		// Info, not Debug: a plan that cannot be read is why a Premium warning
		// does not appear, and Debug is off on a speaker, so the one line that
		// explains it was invisible exactly when it was needed. Bounded by the
		// 30 s retry gate in PremiumRequired, so it cannot become chatter.
		var limited rateLimitError
		if errors.As(err, &limited) {
			// Each refusal is also an escalation: measured on a real account,
			// Spotify asked for 37 s, then 47 s, then 57 s as the speaker kept
			// coming back the moment each window expired. Honouring the header
			// alone therefore keeps feeding the throttle. Double the previous
			// wait instead, with the header as the floor.
			// Spotify said "too often", and it also said for how long. Honour
			// that: the first version of this waited six hours on a header that
			// asked for forty-two seconds, which trades one wrong answer for
			// another.
			m.notePlanThrottled(limited.after)
		}
		if nameOnly {
			m.logger.Info("spotify: could not read the account name from Spotify", "err", err)
		} else {
			m.logger.Info("spotify: could not read the account plan from Spotify", "err", err)
		}
		var noToken engineTokenError
		switch {
		case kind == readNameBurst:
			// The burst decides what comes next.
		case errors.As(err, &noToken) && userOK && m.wantsAccountName(user) && m.startNameTokenBurst(user, gen, meURL):
			// The engine had no access token yet, typically right after an
			// account connected: a few tries within the next minute, not
			// minutes later (accountnameretry.go).
		case nameOnly:
			why := "error"
			if errors.As(err, &limited) {
				why = "429"
			}
			m.scheduleNameRetry(user, gen, why)
		}
		return fallback()
	}
	var me struct {
		Product string `json:"product"`
		// The display name rides along in the answer the plan check already
		// makes, and was being discarded. It is what the apps draw instead of
		// the account id; see accountnames.go for why it is then remembered.
		DisplayName string `json:"display_name"`
	}
	// Read the name before the plan is judged below: an answer that carries a
	// name but no product (the missing-scope case) is still worth learning from,
	// and the early return under it would otherwise throw the name away too.
	//
	// The account is asked for again after the answer: the token belonged to
	// whoever was logged in when it was handed out, and an account switch in
	// between would otherwise file this answer under the previous account.
	// Only an account that was the same on both sides gets the answer stored,
	// in the file AND in memory: an answer about account A must not become the
	// fresh plan account B is judged by.
	after, afterOK := m.engineUsername(ctx)
	if afterOK {
		m.noteEngineAccount(after)
	}
	owner := ""
	if after != "" && after == user {
		owner = after
	}
	if json.Unmarshal(data, &me) == nil && me.DisplayName != "" && owner != "" {
		m.rememberAccountName(owner, me.DisplayName)
	}
	if nameOnly {
		// Spotify answered, so its throttle is over. The plan in this answer
		// is ignored: the engine's report from login is authoritative and was
		// already taken. The question is not asked again in this engine
		// process for this account, whether or not a name came back (a token
		// without the scope never carries one), unless the answer could not be
		// tied to the account; then the next check asks again.
		m.mu.Lock()
		m.productQuietFor = 0
		if m.productGen == gen && owner != "" {
			m.productNameAsked = owner
			m.nameRetryAt = time.Time{}
		}
		m.mu.Unlock()
		// The tries belong to the account that is logged in now.
		if after != "" {
			user = after
		}
		if owner == "" && kind != readNameBurst && !m.startNameTokenBurst(user, gen, meURL) {
			// The answer could not be tied to the account, so nothing was
			// learned; with the engine's plan in hand nothing else asks again.
			// That happens right after a login, so the short burst goes first
			// when it has not run yet.
			m.scheduleNameRetry(user, gen, "account changed during the read")
		}
		return enginePlan
	}
	if err := json.Unmarshal(data, &me); err != nil || me.Product == "" {
		// The silent third way to fail, and the one that cost an evening: the
		// call SUCCEEDS and the answer simply carries no product field, which
		// happens when the token's scopes do not include user-read-private.
		// Log the FIELD NAMES that did arrive, never their values: this
		// response carries the account holder's display name and email.
		var fields map[string]json.RawMessage
		keys := make([]string, 0, 8)
		if json.Unmarshal(data, &fields) == nil {
			for k := range fields {
				keys = append(keys, k)
			}
			sort.Strings(keys)
		}
		m.logger.Info("spotify: the account answer carried no plan",
			"err", err, "fieldsSeen", strings.Join(keys, ","), "bytes", len(data))
		return m.productPlan()
	}
	m.mu.Lock()
	// Spotify answered, so whatever throttle there was is over either way.
	m.productQuietFor = 0
	// A read that began under an older engine process (runOnce reset the state
	// while it was in flight) is not this process's fresh plan.
	current := owner != "" && m.productGen == gen && m.productUser == owner
	firstFresh := false
	if current {
		m.productType, m.productCheckedAt = me.Product, time.Now()
		firstFresh = !m.productFreshLogged
		m.productFreshLogged = true
	}
	m.mu.Unlock()
	if owner == "" {
		m.logger.Info("spotify: the plan answer could not be tied to one account (switch or no login during the read), not used",
			"before", anonymise.MaskAccount(user), "after", anonymise.MaskAccount(after))
		return m.productPlan()
	}
	if firstFresh {
		// Once per engine process: the counterpart of the "remembered" line in
		// accountplans.go, so a bundle shows which of the two the plan came from.
		m.logger.Info("spotify: read the account plan from Spotify",
			"plan", me.Product, "user", anonymise.MaskAccount(owner))
	}
	// The answer is about owner whichever engine process is running now, so
	// it is remembered even when it no longer becomes the fresh plan.
	m.rememberAccountPlan(owner, me.Product)
	if !current {
		return m.productPlan()
	}
	return me.Product
}

// notePlanThrottled starts (or grows) the quiet window after Spotify answered a
// Web API call with 429 and asked for the wait after. The plan read and the
// busy check share the client id, and with it the window and its growth. A
// longer window already running is never cut short.
func (m *Manager) notePlanThrottled(after time.Duration) {
	m.mu.Lock()
	wait := after
	if grown := 2 * m.productQuietFor; grown > wait {
		wait = grown
	}
	if wait > productRateLimitMax {
		wait = productRateLimitMax
	}
	m.productQuietFor = wait
	if until := time.Now().Add(wait); until.After(m.productQuietUntil) {
		m.productQuietUntil = until
	}
	m.mu.Unlock()
	m.logger.Info("spotify: leaving Spotify's Web API alone for a while", "wait", wait)
}

// PremiumRequired reports whether the current Spotify account cannot do the
// autonomous on-demand playback a preset recall needs, i.e. it is a free/open
// account rather than Premium (#45). Non-blocking: it uses the cached product
// type and the go-librespot free-account log signal, kicking a background product
// refresh when the type is not yet known. Conservative: returns true only on a
// FRESH positive non-Premium signal, never on "unknown" and never on a plan
// remembered from an earlier engine process (accountplans.go), so a Premium
// user is never wrongly blocked.
func (m *Manager) PremiumRequired() bool {
	m.mu.Lock()
	free := m.sawFreeAccountLog
	fresh := m.productType
	tried := m.productTriedAt
	m.mu.Unlock()
	if fresh != "" && m.takeNameRetryDue(time.Now()) {
		// The plan is settled, but the account's name is still owed after a
		// try Spotify did not answer (accountnameretry.go). Before the free
		// return below, so a free account's name is asked for too. The same
		// budget as the plan read.
		m.bg.Add(1)
		go func() {
			defer m.bg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			m.retryAccountName(ctx, nameRetryMeURL)
		}()
	}
	if free {
		return true
	}
	// Only the FRESH plan gates. A remembered one feeds the apps' "product"
	// label and nothing else; accountplans.go says why. The background read
	// below keeps asking until a fresh answer is in hand.
	if fresh == "" && time.Since(tried) > 30*time.Second {
		m.mu.Lock()
		m.productTriedAt = time.Now()
		m.mu.Unlock()
		m.bg.Add(1)
		go func() {
			defer m.bg.Done()
			// Generous, and it has to be: this is no longer a call into the
			// engine next door but the speaker's own TLS handshake with
			// Spotify, on a CPU that does softfloat arithmetic. Four seconds
			// was enough for the old proxy and was not enough for this
			// (measured on the Portable, 2026-09-26: the answer never arrived
			// and the plan stayed unknown). It runs in the background, so the
			// only thing a longer budget costs is a goroutine that waits.
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			m.accountProduct(ctx)
		}()
	}
	return fresh == "free" || fresh == "open"
}

// PremiumRequiredFor is PremiumRequired asked for a recall of a key saved under
// account, which is the question both recall paths actually have.
//
// PremiumRequired judges the account the engine is logged in as NOW. A recall
// of another household account's key does not play under that account: it
// first switches to the account the key was saved under (switchAccountFrom).
// Asking about the current account there refused every Spotify key on the
// speaker as soon as the engine sat on one account that is free, including the
// keys a Premium account had saved and that would have switched and played
// (discussion #1947: a lapsed account's keys failed, and the Premium account's
// keys beside them failed with the same "free account" message until that
// Premium account was tapped in again). So when the key belongs to a different
// account AND the speaker holds a usable credential copy for it, the recall
// will switch, the current account's plan says nothing about it, and the
// answer is false. The engine reads the plan of the account it switched to,
// and a refusal there is that account's own (the audio-key refusal message, and
// PremiumRequired for the next press of that account's key).
//
// Everything else keeps PremiumRequired's answer: a key of the current account,
// a key without an account, and a key whose account has no copy to switch to
// (switchAccountFrom then plays it with the current account, which is exactly
// the account the plan describes).
//
// One case comes before all of these: a key whose own account is known not to
// stream on (STR) plays with a household account that does (keyaccount.go). The
// recall does not play under the account the plan gate would judge, so the
// answer is false whenever chooseKeyAccount picks such a fallback, also for a
// key of the free account logged in now.
func (m *Manager) PremiumRequiredFor(account string) bool {
	required, _ := m.PremiumRequiredForWhy(account)
	return required
}

// The cases PremiumRequiredForWhy names for whose plan judged a key.
const (
	// premiumWhySwitches: the key belongs to another account the speaker holds
	// a usable login for, so the recall switches and the logged-in plan is not
	// asked. The only case that always comes with "not required".
	premiumWhySwitches = "key-account-will-switch"
	// The ways a key ends up judged by the logged-in account's plan.
	premiumWhyNoAccount = "key-has-no-account"
	premiumWhySameAcct  = "key-account-is-logged-in"
	premiumWhyNoCred    = "key-account-has-no-stored-login"
	premiumWhyBadCred   = "key-account-stored-login-unusable"
	// premiumWhyFallsBack: the key's account is known not to stream on (STR)
	// and the key plays with another account that is known to (keyaccount.go).
	// Always "not required".
	premiumWhyFallsBack = "key-account-cannot-play-uses-another"
)

// PremiumRequiredForWhy is PremiumRequiredFor plus the evidence behind the
// answer, as one value for the log. The verdict is PremiumRequiredFor's own.
//
// Discussion #1947, second round: a Premium account's key was refused while the
// engine sat on a lapsed free account, and the bundle could not say which of
// the fall-through cases it was (the key carries no account, the key's account
// is the logged-in one, or the speaker holds no usable login for the key's
// account). why names the case, the logged-in account in the masked form every
// other log line uses, and the plan values the verdict was read from: the
// fresh plan of this engine process, whether the engine's free-account log
// line latched, and the plan remembered for the key's own account.
func (m *Manager) PremiumRequiredForWhy(account string) (required bool, why string) {
	return m.PremiumRequiredForKeyWhy(account, "")
}

// PremiumRequiredForKeyWhy is PremiumRequiredForWhy for a key that holds uri.
// The list matters for one case only: a key holding its account's own Liked
// Songs never plays with another account (keyaccount.go), so the gate must not
// let it past on the strength of a fallback it will not take. uri "" is a key
// whose list does not matter.
func (m *Manager) PremiumRequiredForKeyWhy(account, uri string) (required bool, why string) {
	account = strings.TrimSpace(account)
	active := m.activeAccount()
	choice := m.chooseKeyAccount(account, uri, active)
	reason := premiumWhyNoAccount
	switch {
	case choice.fallback():
		reason = premiumWhyFallsBack
	case account == "":
	case account == active:
		reason = premiumWhySameAcct
	default:
		_, found, _ := m.readAccountCredential(account)
		switch {
		case m.hasUsableAccountCopy(account):
			reason = premiumWhySwitches
		case found:
			reason = premiumWhyBadCred
		default:
			reason = premiumWhyNoCred
		}
	}
	m.mu.Lock()
	fresh, freeLog := m.productType, m.sawFreeAccountLog
	keyPlan := ""
	if account != "" {
		m.loadAccountPlansLocked()
		keyPlan = m.accountPlans[account].Product
	}
	m.mu.Unlock()
	if reason != premiumWhySwitches && reason != premiumWhyFallsBack {
		required = m.PremiumRequired()
	}
	orUnknown := func(v string) string {
		if v == "" {
			return "unknown"
		}
		return v
	}
	why = fmt.Sprintf("%s (logged in: %s, its plan read in this engine run: %s, free-account log line seen: %t, the key account's remembered plan: %s",
		reason, orUnknown(anonymise.MaskAccount(active)), orUnknown(fresh), freeLog, orUnknown(keyPlan))
	if choice.kase != keyAcctOwn {
		passedOver := "key account"
		if choice.noLogin() {
			passedOver = "logged-in account"
		}
		why += fmt.Sprintf(", %s passed over as: %s, account choice: %s, plays as: %s",
			passedOver, choice.reason, choice.kase, orUnknown(anonymise.MaskAccount(choice.plays)))
	}
	why += ")"
	return required, why
}

// activeAccount is the account the engine is logged in as, answered without
// asking the engine (the recall gate runs before the speaker is woken and must
// not wait on anything): the account the last /status read named, or, before
// one has, the login the engine starts from (state.json). "" when neither is
// known.
func (m *Manager) activeAccount() string {
	m.mu.Lock()
	user := m.productUser
	m.mu.Unlock()
	if user != "" {
		return user
	}
	if cred, ok := m.readStateCredential(); ok {
		return strings.TrimSpace(cred.Username)
	}
	return ""
}

// StartingAccount is activeAccount for callers outside the package: the
// preset save stamps it on a key saved while the engine logs back in (#2254).
func (m *Manager) StartingAccount() string { return m.activeAccount() }

// readAccountCredential reads the per-account credential copy a recall swaps in
// for username. found is false when there is no copy at all; err is set when a
// copy exists but cannot be used (unparseable, or no login data in it).
func (m *Manager) readAccountCredential(username string) (cred storedCredential, found bool, err error) {
	data, rerr := os.ReadFile(filepath.Join(m.credStore, sanitizeUser(username)+".json"))
	if rerr != nil {
		return storedCredential{}, false, rerr
	}
	if err := json.Unmarshal(data, &cred); err != nil {
		return storedCredential{}, true, err
	}
	if len(cred.Data) == 0 {
		return storedCredential{}, true, errors.New("the credential copy holds no login data")
	}
	if cred.Username == "" {
		cred.Username = username
	}
	return cred, true, nil
}

// currentUsername returns the Spotify account go-librespot is currently logged
// in as, or "" if it is not reachable / not authed yet.
func (m *Manager) currentUsername(ctx context.Context) string {
	u, _ := m.engineUsername(ctx)
	return u
}

// engineUsername is currentUsername that also says whether the engine actually
// answered: ok with "" is an engine logged into nobody, !ok is an engine that
// could not be asked and says nothing about the login.
func (m *Manager) engineUsername(ctx context.Context) (string, bool) {
	user, _, ok := m.engineAccount(ctx)
	return user, ok
}

// engineAccount is engineUsername plus the plan the engine reports for that
// same account (status "product_type", from the ProductInfo packet Spotify's
// access point sends at login). Both come out of ONE /status answer, which is
// what ties the plan to the user: the engine keeps it on the per-session
// player, so it cannot belong to an earlier login. product is "" when the
// engine has not received the packet yet, or is a build without the field.
func (m *Manager) engineAccount(ctx context.Context) (user, product string, ok bool) {
	data, err := m.apiGet(ctx, "/status")
	if err != nil {
		return "", "", false
	}
	var st struct {
		Username    string `json:"username"`
		ProductType string `json:"product_type"`
	}
	if json.Unmarshal(data, &st) != nil {
		return "", "", false
	}
	if st.Username == "" {
		// A plan without an account to file it under is no plan.
		return "", "", true
	}
	m.confirmSwitchedLogin(st.Username)
	return st.Username, cleanPlan(st.ProductType), true
}

// takeEnginePlan makes the plan the engine reported for user the fresh plan,
// exactly as a fresh /v1/me answer would be: it may gate PremiumRequired and it
// is remembered for later engine processes. It is only taken when the engine
// process (gen) and the account are still the ones the read began with.
// Returns false when the answer could not be used, so the caller falls back.
func (m *Manager) takeEnginePlan(user, product string, gen uint64) bool {
	if user == "" || product == "" {
		return false
	}
	m.mu.Lock()
	current := m.productGen == gen && m.productUser == user
	firstFresh := false
	if current {
		m.productType, m.productCheckedAt = product, time.Now()
		firstFresh = !m.productFreshLogged
		m.productFreshLogged = true
	}
	m.mu.Unlock()
	if !current {
		return false
	}
	if firstFresh {
		// Once per engine process, beside "read the account plan from Spotify",
		// so a bundle shows which source the plan came from.
		m.logger.Info("spotify: read the account plan from the engine",
			"plan", product, "user", anonymise.MaskAccount(user))
	}
	m.rememberAccountPlan(user, product)
	return true
}

// wantsAccountName reports whether the plan check should still make its one
// /v1/me call for user's display name although the engine already reported the
// plan: true while no name is remembered for user and this engine process has
// not had that call answered yet.
func (m *Manager) wantsAccountName(user string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.productNameAsked == user {
		return false
	}
	m.loadAccountNames()
	return m.accountNames[user] == ""
}

// CurrentUsername is the exported form; the preset-save path stamps it onto a
// new Spotify preset so a later recall can switch back to that account.
func (m *Manager) CurrentUsername(ctx context.Context) string {
	return m.currentUsername(ctx)
}

// LoggedIn reports whether this speaker has ever completed a Spotify Connect
// login, i.e. a reusable credential is persisted on disk. Recall needs this:
// without a credential go-librespot cannot start playback on its own, so the
// preset does nothing (#45 Pierre: the saved preset had account="" and
// go-librespot was not running). It is a filesystem check (not a :3678 query), so
// it stays true while go-librespot is mid-restart, distinguishing "never logged
// in" (actionable: log the speaker into Spotify first) from "logged in but
// momentarily down" (recovers on its own).
//
// Current go-librespot persists the zeroconf credential into configDir/state.json
// (under .credentials.username); credentials.json is only its read-only LEGACY
// fallback for installs predating that merged-state layout, so a box logged in
// via a current binary has state.json and NO credentials.json. Checking only
// credentials.json reported every fresh install as not-logged-in and silently
// blocked all Spotify recall, even with an active session (a user diagnostic,
// 2026-06-23: go-librespot loaded its persisted credential and authenticated,
// yet LoggedIn() was false). So check state.json too. go-librespot
// also writes a bare state.json (device_id/last_volume only) before any login, so
// require a non-empty persisted username there rather than mere file presence.
func (m *Manager) LoggedIn() bool {
	if stateHasCredential(filepath.Join(m.configDir, "state.json")) {
		return true
	}
	if _, err := os.Stat(filepath.Join(m.configDir, "credentials.json")); err == nil {
		return true
	}
	// A per-account credential copy (multi-account swap store) also counts: the
	// active credential can be briefly absent during a SwitchAccount swap.
	if entries, err := os.ReadDir(m.credStore); err == nil {
		for _, e := range entries {
			if isCredentialCopy(e.Name()) {
				return true
			}
		}
	}
	return false
}

// isCredentialCopy reports whether a file in the per-account store is a
// credential copy. The store also holds what accounts are called (names.json),
// what plan they are on (plans.json) and which ones Spotify refuses
// (refused.json); all are .json and all would otherwise read as "a login is
// stored here", so a speaker whose credentials were all gone would still claim
// it could play a Spotify key.
func isCredentialCopy(name string) bool {
	return strings.HasSuffix(name, ".json") && name != accountNamesFile && name != accountPlansFile &&
		name != accountRefusedFile
}

// stateHasCredential reports whether go-librespot's state.json at path holds a
// persisted zeroconf credential (a non-empty credentials.username). go-librespot
// writes state.json with only device_id/last_volume before any login, so file
// presence alone is not proof of a credential.
func stateHasCredential(path string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var st struct {
		Credentials struct {
			Username string `json:"username"`
		} `json:"credentials"`
	}
	if json.Unmarshal(data, &st) != nil {
		return false
	}
	return st.Credentials.Username != ""
}

// sanitizeUser maps a Spotify username to a filesystem-safe credential filename.
func sanitizeUser(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteRune('_')
		}
	}
	return b.String()
}

// storedCredential is the on-disk shape STR uses for a captured, exported, or
// per-account-stored Spotify credential. It is exactly go-librespot's
// AppState.Credentials, so the same blob loads whether it lands in state.json
// (.credentials, the active account) or credentials.json (go-librespot's legacy
// read-only fallback). Data marshals as base64, matching go-librespot.
type storedCredential struct {
	Username string `json:"username"`
	Data     []byte `json:"data"`
}

// readStateCredential returns the credential go-librespot has persisted in
// state.json (its current store; credentials.json is only a legacy read-fallback
// and is never written by go-librespot). ok is false when none is present.
func (m *Manager) readStateCredential() (storedCredential, bool) {
	b, err := os.ReadFile(filepath.Join(m.configDir, "state.json"))
	if err != nil {
		return storedCredential{}, false
	}
	var s struct {
		Credentials storedCredential `json:"credentials"`
	}
	if json.Unmarshal(b, &s) != nil || s.Credentials.Username == "" || len(s.Credentials.Data) == 0 {
		return storedCredential{}, false
	}
	return s.Credentials, true
}

// startingCredential is the login the engine starts with: state.json's, or,
// when that names none, the one in the legacy credentials.json.
func (m *Manager) startingCredential() (storedCredential, bool) {
	if cred, ok := m.readStateCredential(); ok {
		return cred, true
	}
	return readCredentialFile(filepath.Join(m.configDir, "credentials.json"))
}

// engineHasLogin reports whether the engine has a login to start with. A
// legacy file that holds none (empty or cut off by a power cut) does not count:
// the engine cannot log in with it, and a stored or copied login has to be able
// to take its place.
func (m *Manager) engineHasLogin() bool {
	if _, ok := m.readStateCredential(); ok {
		return true
	}
	cred, ok := readCredentialFile(filepath.Join(m.configDir, "credentials.json"))
	return ok && !m.isRejectedCredential(cred)
}

// writeActiveCredential makes cred the active account by setting .credentials in
// state.json, preserving every other field (device_id, last_volume, ...) so
// go-librespot logs in as that account on its next start. The restart SIGKILLs
// go-librespot (exec.CommandContext cancel), so the outgoing process never saves
// state on the way out and cannot clobber this write. Writing credentials.json
// instead would be ignored whenever the target's state.json already names an
// account, which is why an account switch must land here.
func (m *Manager) writeActiveCredential(cred storedCredential) error {
	m.credMu.Lock()
	defer m.credMu.Unlock()
	return m.writeActiveCredentialLocked(cred)
}

// writeActiveCredentialFrom is writeActiveCredential for a login read from
// disk earlier (a stored copy, or the login a switch replaced): gen is
// loginGeneration() from before that read. When the owner removed every login
// from the speaker in between (ForgetLogins), the write is dropped with
// errLoginsForgotten, so a switch that was under way cannot bring a removed
// login back.
func (m *Manager) writeActiveCredentialFrom(cred storedCredential, gen uint64) error {
	m.credMu.Lock()
	defer m.credMu.Unlock()
	if m.loginGeneration() != gen {
		return errLoginsForgotten
	}
	return m.writeActiveCredentialLocked(cred)
}

// writeActiveCredentialLocked is the write itself. Caller holds credMu.
func (m *Manager) writeActiveCredentialLocked(cred storedCredential) error {
	if err := os.MkdirAll(m.configDir, 0o755); err != nil {
		return err
	}
	path := filepath.Join(m.configDir, "state.json")
	st := map[string]json.RawMessage{}
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &st) // best-effort merge; a missing/corrupt file just starts fresh
	}
	raw, err := json.Marshal(cred)
	if err != nil {
		return err
	}
	st["credentials"] = raw
	out, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return writeFileAtomic(path, out, 0o600)
}

// captureCredential snapshots go-librespot's current persisted credential into
// the per-account store keyed by username, so a later recall of a preset stamped
// with that account can switch back to it. This is the multi-account case: two
// people each Connect to the same box, go-librespot persists whoever logged in
// last, and each must be saved so each preset replays under its own account.
// Reads state.json (go-librespot's current credential store).
func (m *Manager) captureCredential(user string) error {
	if user == "" {
		return nil
	}
	// Read and copy under credMu: a forget between the two would otherwise
	// leave a copy of a login the owner just removed.
	m.credMu.Lock()
	defer m.credMu.Unlock()
	cred, ok := m.readStateCredential()
	if !ok {
		return errNoCredentialToCapture
	}
	// The engine names user, but its saved login may be another account's
	// for a moment: an account switch writes the next login into state.json
	// before the engine restarts on it. Copied now, that login would be filed
	// under user, and a key of user would later switch to the other account
	// ("account switch overridden by a connected app").
	if !strings.EqualFold(strings.TrimSpace(cred.Username), strings.TrimSpace(user)) {
		return errCaptureOtherAccount
	}
	blob, err := json.Marshal(cred)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(m.credStore, 0o755); err != nil {
		return err
	}
	// Atomic: this copy is what a damaged state.json is restored from
	// (staterepair.go), so it must not be the file a power cut truncates.
	return writeFileAtomic(filepath.Join(m.credStore, sanitizeUser(user)+".json"), blob, 0o600)
}

// errNoCredentialToCapture: the engine names an account, but state.json holds
// no login to copy.
var errNoCredentialToCapture = errors.New("no spotify credential to capture")

// errCaptureOtherAccount: state.json holds another account's login than the one
// the engine names (an account switch under way).
var errCaptureOtherAccount = errors.New("the saved login is another account's")

// captureFailReason is why a capture failed, in words that name no file (the
// copy's file is named after the account).
func captureFailReason(err error) string {
	switch {
	case errors.Is(err, errNoCredentialToCapture):
		return "the engine saved no login"
	case errors.Is(err, errCaptureOtherAccount):
		return "the saved login is another account's (an account switch under way)"
	case errors.Is(err, syscall.ENOSPC):
		return "the speaker's storage is full"
	default:
		return "the copy could not be written"
	}
}

// captureQuickTries looks follow an accepted login, captureQuickWait apart.
// Variables for the tests.
var (
	captureQuickTries = 4
	captureQuickWait  = time.Second
)

// captureLoop watches the active account and snapshots its credential whenever a
// new account taps the device (go-librespot rewrites state.json on each tap). Low
// NAND wear: it only writes on an account change or a missing copy.
//
// A login the engine just accepted (captureNow) is looked at right away and
// again shortly after: the engine reports it a moment before /status names the
// account and state.json holds it. The ticker stays the safety net.
func (m *Manager) captureLoop(ctx context.Context) {
	t := time.NewTicker(15 * time.Second)
	defer t.Stop()
	last := ""
	// The last failure that was logged, so a capture that keeps failing every
	// 15 s says so once, not every tick.
	failedUser, failedErr := "", ""
	soon := time.NewTimer(time.Hour)
	soon.Stop()
	defer soon.Stop()
	quick := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-m.captureNow:
			quick = captureQuickTries
			soon.Reset(captureQuickWait)
			continue
		case <-soon.C:
			if quick--; quick > 0 {
				soon.Reset(captureQuickWait)
			}
		case <-t.C:
		}
		user := m.currentUsername(ctx)
		if user == "" {
			continue
		}
		if user == last {
			if _, err := os.Stat(filepath.Join(m.credStore, sanitizeUser(user)+".json")); err == nil {
				continue // already captured
			}
		}
		if err := m.captureCredential(user); err != nil {
			// Info, once per account and reason: a login that is never
			// stored is a key of that account that never plays with it, and
			// at Debug nothing on a speaker said so.
			// The reason, not the error: a failed write names the file, and
			// the file is named after the account.
			if why := captureFailReason(err); user != failedUser || why != failedErr {
				failedUser, failedErr = user, why
				m.logger.Info("spotify: could not store the login of the account that is logged in; its keys cannot switch to it until it is stored",
					"user", anonymise.MaskAccount(user), "reason", why)
			}
			continue
		}
		failedUser, failedErr = "", ""
		last = user
		m.logger.Info("spotify: captured account credential", "user", anonymise.MaskAccount(user))
	}
}

// SwitchAccount makes go-librespot log in as username if it is not already. It
// returns (false, nil) with no restart when username is empty, already active,
// or has no stored credential (the recall then plays with the current account;
// public playlists still work). Otherwise it swaps the credential and restarts
// go-librespot, waiting until it re-auths as the target.
func (m *Manager) SwitchAccount(ctx context.Context, username string) (bool, error) {
	return m.switchAccountFrom(ctx, m.currentUsername(ctx), username)
}

// switchAccountFrom is SwitchAccount with the active account already probed
// (cur, "" when unknown/down). The recall preamble passes its single /status
// result in, so a warm same-account recall spends no extra round trip here.
func (m *Manager) switchAccountFrom(ctx context.Context, cur, username string) (bool, error) {
	username = strings.TrimSpace(username)
	if username == "" {
		return false, nil
	}
	if cur == username {
		return false, nil // already this account: no switch, no restart
	}
	// The engine did not answer with a session, but the login it starts from is
	// already this account. Swapping that login for itself changes nothing, and
	// the restart that went with it was a second one per press: ensureSession
	// restarts a sessionless engine anyway, and in #2300 it killed the very
	// engine this switch had started, seven seconds after it logged in.
	if cur == "" {
		if active, ok := m.readStateCredential(); ok && strings.TrimSpace(active.Username) == username {
			m.logger.Info("spotify: no live session, but the saved login is already this key's account; no account switch",
				"user", anonymise.MaskAccount(username))
			return false, nil
		}
	}
	// Taken before anything is read from disk: a forget after this point
	// drops the writes below (writeActiveCredentialFrom).
	gen := m.loginGeneration()
	// The same read PremiumRequiredFor makes: a key it let past the plan gate
	// because it would switch must be one this actually switches for.
	cred, found, err := m.readAccountCredential(username)
	if !found {
		// setAside tells a login a refusal moved out of the way (credreject.go)
		// from one this speaker never stored: the next bundle has to say which
		// it was (discussion #1077, 2026-12-18: two speakers had lost a
		// household member's login and the log could not say why).
		m.logger.Info("spotify: no stored credential for account, playing with current", "want", anonymise.MaskAccount(username),
			"setAside", m.hasSetAsideCopy(username))
		return false, nil
	}
	if err != nil {
		m.logger.Info("spotify: stored credential unreadable, playing with current", "want", anonymise.MaskAccount(username), "err", err)
		return false, nil
	}
	if m.isRejectedCredential(cred) {
		m.logger.Info("spotify: Spotify already rejected the stored credential, playing with current", "want", anonymise.MaskAccount(username))
		return false, nil
	}
	m.mu.Lock()
	m.accountSwitches++ // events up to here belong to the account being left
	m.mu.Unlock()
	// The login the engine runs on until now is kept. If Spotify refuses the
	// key's login, it goes back (switchrefused.go), so a refused switch does
	// not leave the speaker with no login at all (#2318).
	if err := m.stageSwitchLogin(username, cred, gen); err != nil {
		return false, err
	}
	start := time.Now()
	m.mu.Lock()
	m.recallRestartAt = start // mark the restart so ServeOgg resumes this cross-account recall on re-attach
	m.mu.Unlock()
	if m.switchInPlace(ctx, username, cred, gen) {
		return true, nil
	}
	// The windows that follow a restart count from the restart, not from the
	// try before it (recallRestartedRecently).
	start = time.Now()
	m.mu.Lock()
	restart := m.runCancel
	m.recallRestartAt = start
	m.mu.Unlock()
	if restart != nil {
		restart() // supervise loop relaunches go-librespot, which reads the swapped credential
	}
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return true, ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
		cur := m.currentUsername(ctx)
		if cur == username {
			m.logger.Info("spotify: switched account", "user", anonymise.MaskAccount(username), "tookMs", time.Since(start).Milliseconds())
			return true, nil
		}
		// If go-librespot re-authed as a DIFFERENT account after the restart,
		// that account's app is still connected and overrides the credential
		// swap. Give up fast; the recall then plays with the active account
		// (public playlists still play). Spotify allows only one live session.
		if cur != "" && cur != username && time.Since(start) > 4*time.Second {
			m.logger.Warn("spotify: account switch overridden by a connected app", "want", anonymise.MaskAccount(username), "got", anonymise.MaskAccount(cur))
			return true, fmt.Errorf("account switch to %s overridden by connected app %s", anonymise.MaskAccount(username), anonymise.MaskAccount(cur))
		}
		// Spotify refused the key's login and the supervisor has set it
		// aside: no point waiting out the rest of the window.
		if m.credRefusalHandledSince(start) {
			return true, m.refusedSwitchError(username, start)
		}
	}
	if m.credRefusalHandledSince(start) {
		return true, m.refusedSwitchError(username, start)
	}
	// Masked at the source, not only in the bundle scrubber: this line and
	// the error it returns reached a public issue with a raw user name on
	// 2026-10-23, because the scrubber knows the user= and account= keys but
	// not want=. A hashed account id reads the same for support.
	m.logger.Warn("spotify: account switch timed out", "want", anonymise.MaskAccount(username))
	return true, fmt.Errorf("account switch to %s timed out", anonymise.MaskAccount(username))
}

// ExportCredential returns the active go-librespot credential (credentials.json)
// so it can be copied to another speaker. The blob is a reusable Spotify Connect
// credential for whatever account last logged in here; copying it to another box
// lets that box log into the SAME Spotify account without the user picking it in
// Spotify again. Returns an error when no credential is stored yet (the box was
// never logged in). LAN-only, same trust model as the rest of the agent API.
func (m *Manager) ExportCredential() ([]byte, error) {
	// The credential lives in state.json on a current go-librespot; export it as a
	// {username,data} blob the receiving box stages back in. Fall back to a legacy
	// credentials.json (same shape) for a box that predates the state.json layout.
	if cred, ok := m.readStateCredential(); ok {
		return json.Marshal(cred)
	}
	data, err := os.ReadFile(filepath.Join(m.configDir, "credentials.json"))
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("no spotify credential stored")
	}
	return data, nil
}

// ImportCredential writes a credential blob exported from another speaker into
// this box's go-librespot config and restarts go-librespot so it logs in as that
// account. This is the receiving half of "log in once, sync to all speakers":
// the user logs into Spotify on one box, and STR copies that credential to the
// others so recall works everywhere without tapping each box in Spotify.
func (m *Manager) ImportCredential(ctx context.Context, data []byte) error {
	if len(data) == 0 {
		return fmt.Errorf("empty credential")
	}
	if err := os.MkdirAll(m.configDir, 0o755); err != nil {
		return err
	}
	// The blob is go-librespot's {username,data} credential (from another box's
	// state.json, or a legacy credentials.json of the same shape). Set it as the
	// active account in state.json so go-librespot logs in as it on restart, even
	// when the target already named a different account (writing credentials.json
	// would then be ignored). A blob we cannot parse is staged as-is to
	// credentials.json (legacy fallback).
	var cred storedCredential
	if json.Unmarshal(data, &cred) == nil && cred.Username != "" && len(cred.Data) > 0 {
		// Spotify already refused exactly this login here (credreject.go).
		// Staging it again would only send the engine back into the refusal.
		if m.isRejectedCredential(cred) {
			return errCredentialRejected
		}
		if err := m.writeActiveCredential(cred); err != nil {
			return err
		}
	} else if err := writeFileAtomic(filepath.Join(m.configDir, "credentials.json"), data, 0o600); err != nil {
		return err
	}
	m.dropAccountAside("a login was copied here from another speaker")
	m.logger.Info("spotify: imported credential from another speaker, restarting go-librespot")
	m.mu.Lock()
	restart := m.runCancel
	m.mu.Unlock()
	if restart != nil {
		restart() // supervise loop relaunches go-librespot, which reads the imported credential
	}
	return nil
}

// AudioKeyRefused reports whether Spotify has just refused the audio key for a
// run of tracks, which is the signature of an account this engine is not
// allowed to stream: a free account, or one in the cohort Spotify moved to its
// newer DRM, where every request of this kind is refused regardless of Premium.
//
// Deliberately short-lived. The user is told while the silence is fresh and the
// message goes away by itself, because the cause is on Spotify's side and there
// is nothing on the speaker that clearing it would fix. The window is generous
// enough that switching to the app and back still shows it.
//
// It also ends as soon as the engine delivers real audio again
// (noteKeyRefusalStreamedLocked): a notice that the account cannot play,
// shown over a track that is playing, is plainly wrong (discussion #1930).
func (m *Manager) AudioKeyRefused() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.audioKeyRefusedLocked(time.Now())
}

// audioKeyRefusedLocked is AudioKeyRefused at now. Caller holds m.mu.
func (m *Manager) audioKeyRefusedLocked(now time.Time) bool {
	// A newer engine stops after three refusals and reports it itself
	// (keydenied.go), so its run never gets as far as keyRefusalRunTrips.
	// Only a report after the last real audio counts.
	if !m.engineKeyDeniedAt.IsZero() && m.engineKeyDeniedAt.After(m.keyRefusalClearedAt) &&
		now.Sub(m.engineKeyDeniedAt) < keyDeniedShowFor {
		return true
	}
	// Real audio resets the run (noteKeyRefusalStreamedLocked), so a run that
	// trips here was refused track after track since the last thing that played.
	if m.keyRefusalRun < keyRefusalRunTrips {
		return false
	}
	last := m.lastKeyRefusalAt
	if !m.keyRefusalGaveUpAt.IsZero() && m.keyRefusalGaveUpAt.After(last) {
		last = m.keyRefusalGaveUpAt
	}
	return now.Sub(last) < keyDeniedShowFor
}

// spotifyWebGet makes ONE authenticated Spotify Web API call, using an access
// token the engine hands out for its own live session (GET /token).
//
// Deliberately stateless: a fresh token per call. The engine renews its token
// itself and the calls here are rare (a product-type read every few minutes at
// most), so caching a bearer token on the speaker would add an expiry to get
// wrong for no measurable saving.
func (m *Manager) spotifyWebGet(ctx context.Context, url string) ([]byte, error) {
	token, err := m.engineAccessToken(ctx)
	if err != nil {
		return nil, err
	}
	return m.spotifyWebGetWith(ctx, url, token)
}

// engineAccessToken is the engine's token for its own session. Every error is
// an engineTokenError.
func (m *Manager) engineAccessToken(ctx context.Context) (string, error) {
	// POST, not GET. The engine's own router registers this one as
	// `POST /token` (daemon/api_gen.go), whatever the read-shaped name
	// suggests, and a GET comes back 405 with a plain-text body that parses as
	// no token at all. Measured on the Portable on 2026-09-26: the plan stayed
	// unknown on a healthy, playing, Premium speaker until the method was
	// right, which is the sort of thing only a real speaker says out loud.
	raw, err := m.apiPostJSON(ctx, "/token")
	if err != nil {
		return "", engineTokenError{err: err}
	}
	var tok struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(raw, &tok); err != nil || tok.Token == "" {
		return "", engineTokenError{}
	}
	return tok.Token, nil
}

// webAPITimeout is the backstop on a call to Spotify's servers. The caller's
// context sets the real budget; the longest one is 20 s, for the TLS handshake
// on the speaker's slow CPU (PremiumRequired).
const webAPITimeout = 25 * time.Second

// webAPIDo sends a request to Spotify's servers. Not through m.client: its 5 s
// are meant for the engine on the speaker itself and would end the call long
// before the caller's own deadline.
func (m *Manager) webAPIDo(req *http.Request) (*http.Response, error) {
	if m.webClient != nil {
		return m.webClient.Do(req)
	}
	return m.client.Do(req)
}

// spotifyWebGetWith is spotifyWebGet with a token the caller already has: the
// minted one of a stored account (accountplanlearn.go).
func (m *Manager) spotifyWebGetWith(ctx context.Context, url, token string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	resp, err := m.webAPIDo(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests {
		reason, message := rateLimitBody(resp.Body)
		return nil, rateLimitError{after: parseRetryAfter(resp.Header.Get("Retry-After")), reason: reason, message: message}
	}
	if resp.StatusCode != http.StatusOK {
		return nil, webStatusError{code: resp.StatusCode}
	}
	return io.ReadAll(io.LimitReader(resp.Body, 1<<20))
}

// engineTokenError is a Web API call that never left the speaker because the
// engine handed out no access token: it did not answer in time (busy logging
// in, right after an account connected from the Spotify app) or answered
// without a token. err is the engine call's own error, nil for an answer
// without a token. The text is what it always was.
type engineTokenError struct{ err error }

func (e engineTokenError) Error() string {
	if e.err == nil {
		return "the engine returned no usable access token"
	}
	return "no access token from the engine: " + e.err.Error()
}
func (e engineTokenError) Unwrap() error { return e.err }

// webStatusError is a Web API answer other than 200 and 429, typed so a caller
// can tell "Spotify said no" (a 4xx, final) from "Spotify could not answer"
// (a 5xx, worth another try later). The text is what it always was.
type webStatusError struct{ code int }

func (e webStatusError) Error() string { return fmt.Sprintf("spotify answered %d", e.code) }
