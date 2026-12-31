package spotify

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

// No test of this package asks Spotify's real profile service: this one knows
// nobody. A test that wants an answer puts a profileWorld in front of it.
func init() {
	profileViewURL = httptest.NewServer(http.NotFoundHandler()).URL + "/user-profile-view/v3/profile/"
	profileNameSettle = 5 * time.Millisecond
}

// profileWorld answers the profile view per account: a status ("403"), "hang",
// or a JSON body; an account without an entry is a 404. Everything else goes
// where it always went.
type profileWorld struct {
	mu      sync.Mutex
	answers map[string]string
	asked   []string
	bearer  string
	before  func(account string) // runs before the answer goes out
}

func (p *profileWorld) RoundTrip(r *http.Request) (*http.Response, error) {
	_, id, ok := strings.Cut(r.URL.Path, "/user-profile-view/v3/profile/")
	if !ok {
		return http.DefaultTransport.RoundTrip(r)
	}
	p.mu.Lock()
	p.asked = append(p.asked, id)
	p.bearer = r.Header.Get("Authorization")
	body, before := p.answers[id], p.before
	p.mu.Unlock()
	if before != nil {
		before(id)
	}
	code := http.StatusOK
	switch body {
	case "hang":
		<-r.Context().Done()
		return nil, r.Context().Err()
	case "":
		code = http.StatusNotFound
	case "401":
		code = http.StatusUnauthorized
	case "403":
		code = http.StatusForbidden
	case "429":
		code = http.StatusTooManyRequests
	case "503":
		code = http.StatusServiceUnavailable
	}
	return &http.Response{StatusCode: code, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
}

func (p *profileWorld) questions() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.asked...)
}

func profileOf(id, name string) string {
	b, _ := json.Marshal(map[string]any{"uri": "spotify:user:" + url.PathEscape(id), "name": name, "followers_count": 1})
	return string(b)
}

func newProfileWorld(t *testing.T, answers map[string]string) (*Manager, *busyEngine, *profileWorld, *syncBuf) {
	t.Helper()
	m, e, log := newBusyWorld(t, busyWorld{active: busyKeyAcct, copies: busyBoth, plans: busyPremium})
	p := &profileWorld{answers: answers}
	m.webClient = &http.Client{Transport: p}
	return m, e, p, log
}

// forgetAsks lets every account be asked about again, as if the hours had passed.
func forgetAsks(m *Manager) {
	m.mu.Lock()
	for id := range m.planLearn.nameAsks {
		m.planLearn.nameAsks[id] = time.Now().Add(-profileNameEvery)
	}
	m.mu.Unlock()
}

// checkNoIDs: no log line of the profile question carries an account or token.
func checkNoIDs(t *testing.T, log *syncBuf) {
	t.Helper()
	for line := range strings.SplitSeq(log.String(), "\n") {
		if !strings.Contains(line, "asked for an account's name") {
			continue
		}
		for _, secret := range []string{busyKeyAcct, busyOtherAcct, "tok-", "Alex", "Sam", "spclient", "http"} {
			if strings.Contains(line, secret) {
				t.Errorf("the log line carries %q: %s", secret, line)
			}
		}
	}
}

// The case this exists for: the plans are known, /v1/me would answer 429, and
// the login round names both household accounts with the one session token,
// asks each once, and never again once the names are stored.
func TestProfileViewNamesEveryStoredAccount(t *testing.T) {
	m, e, p, log := newProfileWorld(t, map[string]string{
		busyKeyAcct: profileOf(busyKeyAcct, "Alex"), busyOtherAcct: profileOf(busyOtherAcct, "Sam")})
	fastPlanLearn(t)
	for range 2 {
		m.startPlanLearn(planLearnAfterLogin, false)
		waitPlanLearnDone(t, m)
		forgetAsks(m)
	}
	if n := m.AccountNames(); n[busyKeyAcct] != "Alex" || n[busyOtherAcct] != "Sam" {
		t.Fatalf("names %v", n)
	}
	if q := p.questions(); len(q) != 2 {
		t.Fatalf("asked %v, want each account once", q)
	}
	if _, mints := e.snapshot(); len(mints) != 0 || p.bearer != "Bearer tok-"+busyKeyAcct {
		t.Fatalf("mints %v bearer %q, want only the session's own token", mints, p.bearer)
	}
	if !strings.Contains(log.String(), "source=profile-view answer=200") {
		t.Error("the answer is not in the log")
	}
	checkNoIDs(t, log)
}

// A refusal or silence leaves the label as it is, is asked once in the long
// stretch, and starts no quiet window for the Web API. Only a 404 is about the
// one account; after anything else the next account is not asked either.
func TestRefusedProfileViewChangesNothing(t *testing.T) {
	for answer, want := range map[string]struct {
		log   string
		asked int
	}{
		"401": {"profile-view-401", 1}, "403": {"profile-view-403", 1}, "": {"profile-view-404", 2},
		"429": {"profile-view-429", 1}, "503": {"profile-view-503", 1}, "hang": {"source=profile-view answer=\"context deadline exceeded", 1},
	} {
		t.Run(want.log, func(t *testing.T) {
			m, _, p, log := newProfileWorld(t, map[string]string{busyKeyAcct: answer, busyOtherAcct: answer})
			if answer == "hang" {
				m.webClient.Timeout = 200 * time.Millisecond
			}
			m.learnProfileNames()
			if q := p.questions(); len(q) != want.asked {
				t.Fatalf("asked %v, want %d", q, want.asked)
			}
			if n := m.AccountNames(); len(n) != 0 {
				t.Fatalf("names %v out of a refusal", n)
			}
			if m.webAPIQuiet() {
				t.Error("it started a quiet window for the Web API")
			}
			if !strings.Contains(log.String(), want.log) {
				t.Errorf("no %q in the log", want.log)
			}
			checkNoIDs(t, log)
			for range 3 {
				m.learnProfileNames()
			}
			seen := map[string]int{}
			for _, id := range p.questions() {
				if seen[id]++; seen[id] > 1 {
					t.Fatalf("asked %v, want each account at most once", p.questions())
				}
			}
			forgetAsks(m)
			m.learnProfileNames()
			if len(p.questions()) == len(seen) {
				t.Error("not asked again after the long stretch")
			}
		})
	}
}

// An answer that names somebody else, nobody, or only repeats the id is not a
// name to show.
func TestProfileViewAnswersThatAreNoName(t *testing.T) {
	for what, body := range map[string]string{
		"another account": profileOf(busyThirdAcct, "Kim"),
		"no account":      `{"name":"Kim"}`,
		"empty":           profileOf(busyKeyAcct, "  "),
		"the id":          profileOf(busyKeyAcct, strings.ToUpper(busyKeyAcct)),
		"not JSON":        "\x0a\x00",
	} {
		m, _, _, log := newProfileWorld(t, map[string]string{busyKeyAcct: body})
		m.learnProfileNames()
		if n := m.AccountNames(); len(n) != 0 {
			t.Errorf("%s: names %v", what, n)
		}
		checkNoIDs(t, log)
	}
}

// The engine changes to the other account while the question is under way: the
// answer is about the account in the address, whoever is logged in.
func TestProfileViewAcrossAnAccountChange(t *testing.T) {
	m, e, p, _ := newProfileWorld(t, map[string]string{
		busyKeyAcct: profileOf(busyKeyAcct, "Alex"), busyOtherAcct: profileOf(busyOtherAcct, "Sam")})
	p.before = func(string) {
		if err := m.writeActiveCredential(storedCredential{Username: busyOtherAcct, Data: []byte("x")}); err != nil {
			t.Error(err)
		}
	}
	m.learnProfileNames()
	if n := m.AccountNames(); n[busyKeyAcct] != "Alex" || n[busyOtherAcct] != "Sam" {
		t.Fatalf("names %v with the engine on %q", n, e.user())
	}
}

// The owner removes the logins while the question is under way: no name of a
// removed account is written.
func TestProfileViewAfterForgottenLogins(t *testing.T) {
	m, _, p, _ := newProfileWorld(t, map[string]string{busyKeyAcct: profileOf(busyKeyAcct, "Alex")})
	p.before = func(string) {
		m.mu.Lock()
		m.loginGen++
		m.mu.Unlock()
	}
	m.learnProfileNames()
	if n := m.AccountNames(); len(n) != 0 {
		t.Fatalf("names %v of a removed login", n)
	}
}

// Nothing is asked while music starts: the round waits, and the /v1/me retry
// goes on without it.
func TestProfileViewWaitsWhileMusicStarts(t *testing.T) {
	m, _, p, _ := newProfileWorld(t, map[string]string{busyKeyAcct: profileOf(busyKeyAcct, "Alex")})
	m.SetRecalling()
	m.learnProfileNames()
	m.retryAccountName(context.Background(), storedPlanMeURL)
	m.mu.Lock()
	m.recallUntil, m.lastLoadCommitAt = time.Time{}, time.Now()
	m.mu.Unlock()
	m.retryAccountName(context.Background(), storedPlanMeURL)
	if q := p.questions(); len(q) != 0 {
		t.Fatalf("asked %v while music starts", q)
	}
	m.mu.Lock()
	m.lastLoadCommitAt = time.Now().Add(-time.Minute)
	m.mu.Unlock()
	m.retryAccountName(context.Background(), storedPlanMeURL)
	if n := m.AccountNames(); n[busyKeyAcct] != "Alex" {
		t.Fatalf("names %v once the music plays", n)
	}
}

// Without an engine token nothing leaves the speaker and nothing is used up.
func TestProfileViewWithoutAToken(t *testing.T) {
	m, e, p, log := newProfileWorld(t, map[string]string{busyKeyAcct: profileOf(busyKeyAcct, "Alex")})
	e.mu.Lock()
	e.relogin = 1
	e.mu.Unlock()
	m.learnProfileNames()
	e.mu.Lock()
	e.relogin = 0
	e.mu.Unlock()
	if q := p.questions(); len(q) != 0 {
		t.Fatalf("asked %v without a token", q)
	}
	checkNoIDs(t, log)
	m.learnProfileNames()
	if n := m.AccountNames(); n[busyKeyAcct] != "Alex" {
		t.Fatalf("names %v with the token back", n)
	}
}
