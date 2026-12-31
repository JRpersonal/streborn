package spotify

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/anonymise"
)

// A busy account's stand-in when the speaker knows little about it: a copied
// login that never played here, Spotify rate-limiting, an engine between two
// logins (busyaccount.go, accountplanlearn.go; field cases 2026-12-26).

var busyBoth = []string{busyKeyAcct, busyOtherAcct}

// onlyKeyPlan is a speaker that only ever played the key's account.
var onlyKeyPlan = map[string]string{busyKeyAcct: "premium"}

func setQuiet(m *Manager, d time.Duration) {
	m.mu.Lock()
	m.productQuietUntil = time.Now().Add(d)
	m.mu.Unlock()
}

func lastDecision(m *Manager) (string, string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.busy.lastDecision, m.busy.lastDecisionW
}

func knownPlan(m *Manager, account string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.accountPlanLocked(account, m.productUser)
}

// Field case, forward: the key's account plays in another room, the second
// account's login was copied here and never played, so its plan is unknown. The
// press reads the plan and plays with that account.
func TestFieldKeyPlaysWithACopiedLoginThatNeverPlayedHere(t *testing.T) {
	m, e, _ := newBusyWorld(t, busyWorld{active: busyKeyAcct, copies: busyBoth, plans: onlyKeyPlan,
		clusters: map[string]string{busyKeyAcct: speakerTookIt, busyOtherAcct: nothingPlays},
		me:       map[string]string{busyOtherAcct: "premium"}})
	if err := m.PlayAccount(context.Background(), publicList, busyKeyAcct, PlayOptions{}); err != nil {
		t.Fatalf("PlayAccount: %v", err)
	}
	if got := e.user(); got != busyOtherAcct {
		t.Fatalf("the engine plays as %q and takes the session from the other room, want the second account", got)
	}
	if _, mints := e.snapshot(); len(mints) != 1 {
		t.Fatalf("minted %v, want one token for the plan and the playing state", mints)
	}
	if p := knownPlan(m, busyOtherAcct); p != "premium" {
		t.Fatalf("plan %q, want it remembered", p)
	}
	if d, _ := lastDecision(m); d != keyAcctBusyUseStored {
		t.Fatalf("decision %q", d)
	}
}

// Field case, forward, second half: Spotify answered 429 seconds before the
// press. The second account is known to work, whether it plays cannot be read:
// it is still the better choice than the account that is known to be playing.
func TestFieldKeyPlaysWithAnUnreadableAccountRatherThanTheBusyOne(t *testing.T) {
	m, e, log := newBusyWorld(t, busyWorld{active: busyKeyAcct, copies: busyBoth, plans: busyPremium,
		clusters: map[string]string{busyKeyAcct: speakerTookIt, busyOtherAcct: nothingPlays}})
	setQuiet(m, time.Minute)
	if err := m.PlayAccount(context.Background(), publicList, busyKeyAcct, PlayOptions{}); err != nil {
		t.Fatalf("PlayAccount: %v", err)
	}
	if got := e.user(); got != busyOtherAcct {
		t.Fatalf("the engine plays as %q, want the second account", got)
	}
	if d, why := lastDecision(m); d != keyAcctBusyUseUnread || why != whyWebQuiet {
		t.Fatalf("decision %q (%q)", d, why)
	}
	if !strings.Contains(log.String(), "state could not be read") {
		t.Fatal("the case has no log line of its own")
	}
}

// newLocalServer serves h for the test and returns its address.
func newLocalServer(t *testing.T, h http.Handler) string {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv.URL
}

// Who is picked when the state of some accounts is not known.
func TestBusyPickWithUnknownStates(t *testing.T) {
	three := []string{busyKeyAcct, busyOtherAcct, busyThirdAcct}
	busyKey := map[string]string{busyKeyAcct: phonePlaying}
	cases := []struct {
		name      string
		world     busyWorld
		quiet     bool
		mintCode  map[string]int
		wantPlays string
		wantCase  string
		wantSkips []string // "<account>=<why>", the account masked by the test
	}{
		{
			name: "429 on the playing state: the unread account plays",
			world: busyWorld{active: busyKeyAcct, copies: busyBoth, plans: busyPremium, clusters: busyKey,
				players: map[string]string{busyOtherAcct: "429"}},
			wantPlays: busyOtherAcct, wantCase: keyAcctBusyUseUnread,
			wantSkips: []string{busyOtherAcct + "=state-unknown (web-api-429)"},
		},
		{
			name:  "a confirmed free account goes before an unread one",
			world: busyWorld{active: busyKeyAcct, copies: three, plans: busyPremium, clusters: busyKey},
			// 502: a moment's failure of the engine, not a refused login.
			mintCode:  map[string]int{busyOtherAcct: http.StatusBadGateway},
			wantPlays: busyThirdAcct, wantCase: keyAcctBusyUseStored,
		},
		{
			name: "a playing account is never picked, the unread one is",
			world: busyWorld{active: busyKeyAcct, copies: three, plans: busyPremium, clusters: busyKey,
				players: map[string]string{busyOtherAcct: webPlaying, busyThirdAcct: "429"}},
			wantPlays: busyThirdAcct, wantCase: keyAcctBusyUseUnread,
			wantSkips: []string{busyOtherAcct + "=playing-elsewhere", busyThirdAcct + "=state-unknown (web-api-429)"},
		},
		{
			name:     "a login Spotify refuses is not picked as unread",
			world:    busyWorld{active: busyKeyAcct, copies: busyBoth, plans: busyPremium, clusters: busyKey},
			mintCode: map[string]int{busyOtherAcct: http.StatusForbidden}, wantPlays: busyKeyAcct, wantCase: keyAcctOwn,
			wantSkips: []string{busyOtherAcct + "=state-unknown (mint-failed: engine answered 403)"},
		},
		{
			name: "the plan read on the press says free: never picked",
			world: busyWorld{active: busyKeyAcct, copies: busyBoth, plans: onlyKeyPlan, clusters: busyKey,
				me: map[string]string{busyOtherAcct: "free"}},
			wantPlays: busyKeyAcct, wantCase: keyAcctOwn, wantSkips: []string{busyOtherAcct + "=free"},
		},
		{
			name: "the plan cannot be read in the quiet window: it may be a free account, not picked",
			world: busyWorld{active: busyKeyAcct, copies: busyBoth, plans: onlyKeyPlan, clusters: busyKey,
				me: map[string]string{busyOtherAcct: "premium"}},
			quiet:     true,
			wantPlays: busyKeyAcct, wantCase: keyAcctOwn, wantSkips: []string{busyOtherAcct + "=plan-unknown (product-state-404, web-api-quiet-window)"},
		},
		{
			name: "the plan read is answered 429: not picked",
			world: busyWorld{active: busyKeyAcct, copies: busyBoth, plans: onlyKeyPlan, clusters: busyKey,
				me: map[string]string{busyOtherAcct: "429"}},
			wantPlays: busyKeyAcct, wantCase: keyAcctOwn, wantSkips: []string{busyOtherAcct + "=plan-unknown (product-state-404, web-api-429)"},
		},
		{
			name: "plan learned on the press, but the account is playing too: not picked",
			world: busyWorld{active: busyKeyAcct, copies: busyBoth, plans: onlyKeyPlan, clusters: busyKey,
				me: map[string]string{busyOtherAcct: "premium"}, players: map[string]string{busyOtherAcct: webPlaying}},
			wantPlays: busyKeyAcct, wantCase: keyAcctOwn, wantSkips: []string{busyOtherAcct + "=playing-elsewhere"},
		},
		{
			name: "the logged-in account has no cluster yet: unread, played without a switch",
			world: busyWorld{active: busyOtherAcct, copies: busyBoth, plans: busyPremium,
				players: map[string]string{busyKeyAcct: webPlaying}},
			wantPlays: busyOtherAcct, wantCase: keyAcctBusyUseUnread,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m, e, log := newBusyWorld(t, tc.world)
			e.mintCode = tc.mintCode
			if tc.quiet {
				setQuiet(m, time.Minute)
			}
			c := m.avoidBusyKeyAccount(context.Background(), m.chooseKeyAccount(busyKeyAcct, publicList, tc.world.active), publicList)
			if c.plays != tc.wantPlays || c.kase != tc.wantCase {
				t.Fatalf("plays %q case %q, want %q %q", c.plays, c.kase, tc.wantPlays, tc.wantCase)
			}
			if c.plays == tc.world.active && c.plays != busyKeyAcct && c.switchTo != "" {
				t.Fatalf("switches to %q, the account that is logged in", c.switchTo)
			}
			for _, s := range tc.wantSkips {
				acct, why, _ := strings.Cut(s, "=")
				if want := anonymise.MaskAccount(acct) + "=" + why; !strings.Contains(log.String(), want) {
					t.Errorf("the log does not say %q", want)
				}
			}
			if c.kase == keyAcctOwn {
				if d, why := lastDecision(m); d != "no-free-account" || why == "" {
					t.Errorf("decision %q (%q), want the reasons with it", d, why)
				}
			}
			for _, raw := range tc.world.copies {
				if strings.Contains(log.String(), raw) {
					t.Errorf("raw account name in the log")
				}
			}
		})
	}
}

// The whole budget is gone before the candidate could be asked: a timeout like
// any other, the account that is known to work plays.
func TestBusyPickAfterTheBudgetRanOut(t *testing.T) {
	m, _, _ := newBusyWorld(t, busyWorld{active: busyKeyAcct, copies: busyBoth, plans: busyPremium})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	p := m.freeHouseholdAccount(ctx, busyKeyAcct, false, nil, busyKeyAcct)
	if p.free != "" || p.unread != busyOtherAcct || p.unreadWhy != whyNoTimeLeft {
		t.Fatalf("pick %+v", p)
	}
}

// ---- Reverse ----

func fastTakeoverAsk(t *testing.T) {
	t.Helper()
	w, e := takeoverAskWindow, takeoverAskEvery
	takeoverAskWindow, takeoverAskEvery = 600*time.Millisecond, 50*time.Millisecond
	t.Cleanup(func() { takeoverAskWindow, takeoverAskEvery = w, e })
}

// playingKey puts m in the state of a speaker that plays a key STR started.
func playingKey(m *Manager) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.busy.lastPlayURI = publicList
	m.lastContext = publicList
	m.curTrackURI = "spotify:track:mid"
	m.sink = io.Discard
	m.sinkLastPageAt = time.Now()
}

func waitDecision(t *testing.T, m *Manager, want string) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if d, _ := lastDecision(m); d == want {
			return
		}
	}
	d, _ := lastDecision(m)
	t.Fatalf("decision %q, want %q", d, want)
}

// Field case, reverse: the transfer comes while the engine renews its login, so
// the first questions find neither a cluster nor a token. The speaker asks
// again and goes on with the other account once the engine can answer.
func TestFieldTakeoverWaitsForTheEngineToSignInAgain(t *testing.T) {
	m, e, _ := newBusyWorld(t, busyWorld{active: busyKeyAcct, copies: busyBoth, plans: busyPremium,
		clusters: map[string]string{busyKeyAcct: phonePlaying, busyOtherAcct: nothingPlays}})
	fastTakeoverAsk(t)
	e.relogin = 3
	playingKey(m)
	waitContinued := expectContinuation(t, m)
	m.noteLibrespotLine(`level=info msg="playback was transferred to Alex's Phone"`)
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if plays, _ := e.snapshot(); len(plays) > 0 {
			if plays[0]["skip_to_uri"] != "spotify:track:mid" || e.user() != busyOtherAcct {
				t.Fatalf("play %v as %q", plays[0], e.user())
			}
			waitContinued()
			return
		}
	}
	t.Fatal("the speaker gave up instead of asking again")
}

// An engine that never answers in time: stopped as before, and the log and the
// decision say that it is not known who plays.
func TestTakeoverUnknownIsCalledUnknown(t *testing.T) {
	m, e, log := newBusyWorld(t, busyWorld{active: busyKeyAcct, copies: busyBoth, plans: busyPremium,
		clusters: map[string]string{busyKeyAcct: phonePlaying}})
	fastTakeoverAsk(t)
	e.relogin = -1
	playingKey(m)
	m.noteLibrespotLine(`level=info msg="playback was transferred to Alex's Phone"`)
	waitDecision(t, m, "takeover-state-unknown")
	if _, why := lastDecision(m); why != whyNoEngineToken {
		t.Errorf("why %q", why)
	}
	if strings.Contains(log.String(), "nothing plays on another device") {
		t.Error("the log claims to know that nothing plays")
	}
	if plays, _ := e.snapshot(); len(plays) != 0 {
		t.Fatalf("plays %v", plays)
	}
}

// Whatever the user does while the speaker still asks ends it.
func TestTakeoverAskEndsWhenTheSpeakerIsWantedOtherwise(t *testing.T) {
	for name, act := range map[string]func(*Manager){
		"stop":             func(m *Manager) { m.armUserStop(time.Now()) },
		"another key":      func(m *Manager) { m.SetRecalling() },
		"another source":   func(m *Manager) { m.SwitchedAway(context.Background()) },
		"AUX or Bluetooth": func(m *Manager) { m.NoteInputChosen("AUX") },
		"a newer transfer": func(m *Manager) {
			m.mu.Lock()
			m.lastTransferAwayAt = time.Now()
			m.mu.Unlock()
		},
	} {
		t.Run(name, func(t *testing.T) {
			m, e, _ := newBusyWorld(t, busyWorld{active: busyKeyAcct, copies: busyBoth, plans: busyPremium,
				clusters: map[string]string{busyKeyAcct: phonePlaying}})
			fastTakeoverAsk(t)
			takeoverAskWindow = 5 * time.Second
			e.relogin = -1
			playingKey(m)
			m.mu.Lock()
			snap := m.takeoverSnapshotLocked(time.Now())
			m.mu.Unlock()
			time.AfterFunc(150*time.Millisecond, func() { act(m) })
			began := time.Now()
			if ans, ok := m.whoTookTheSession(context.Background(), snap); ok {
				t.Fatalf("went on deciding with %+v", ans)
			}
			if took := time.Since(began); took > 3*time.Second {
				t.Fatalf("ended after %s", took)
			}
			if m.continueWithOtherAccount(context.Background(), snap, busyAnswer{verdict: busyYes, deviceType: "smartphone"}, 0) {
				t.Fatal("went on although the speaker is wanted for something else")
			}
			if plays, _ := e.snapshot(); len(plays) != 0 || e.user() != busyKeyAcct {
				t.Fatalf("plays %v as %q", plays, e.user())
			}
		})
	}
}

// An engine without a cluster at all: the Web API's "nothing plays" is taken
// after a few more questions to the engine, not after the whole window.
func TestTakeoverTakesTheWebAPIsWordWithoutACluster(t *testing.T) {
	m, _, _ := newBusyWorld(t, busyWorld{active: busyKeyAcct, copies: busyBoth, plans: busyPremium})
	fastTakeoverAsk(t)
	takeoverAskWindow = 5 * time.Second
	began := time.Now()
	ans, ok := m.whoTookTheSession(context.Background(), takeoverSnapshot{account: busyKeyAcct})
	if !ok || ans.verdict != busyNo || ans.source != "web-api" {
		t.Fatalf("answer %+v %v", ans, ok)
	}
	if took := time.Since(began); took > 3*time.Second {
		t.Fatalf("took %s", took)
	}
}

// Asking again changes no rule: another speaker that took the session is
// somebody moving the music, and an account whose state cannot be read is not
// worth a guess when the alternative is a silent speaker.
func TestTakeoverAfterReconnectKeepsTheRules(t *testing.T) {
	for _, tc := range []struct {
		name, cluster, want string
		players             map[string]string
	}{
		{"moved to another speaker", speakerTookIt, "takeover-moved-to-a-speaker", nil},
		{"the other account cannot be read", phonePlaying, "takeover-no-free-account", map[string]string{busyOtherAcct: "429"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, e, _ := newBusyWorld(t, busyWorld{active: busyKeyAcct, copies: busyBoth, plans: busyPremium,
				clusters: map[string]string{busyKeyAcct: tc.cluster}, players: tc.players})
			fastTakeoverAsk(t)
			e.relogin = 2
			playingKey(m)
			m.noteLibrespotLine(`level=info msg="playback was transferred to Kitchen"`)
			waitDecision(t, m, tc.want)
			if plays, _ := e.snapshot(); len(plays) != 0 || e.user() != busyKeyAcct {
				t.Fatalf("plays %v as %q", plays, e.user())
			}
		})
	}
}

// A recall that loses its session to a named device while the engine renews its
// login asks again too. Here nothing plays there after all, so the press is
// taken back; without an answer it had to be given up.
func TestRecallReclaimAsksAgainWhileTheEngineSignsIn(t *testing.T) {
	fastReclaim(t)
	fastTakeoverAsk(t)
	e := &transferEngine{track: "Old", to: "Kitchen"}
	var asked atomic.Int32
	m := newTestManagerAt(t, newLocalServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/connect/devices" {
			if asked.Add(1) <= 2 {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			_, _ = w.Write([]byte(nothingPlays))
			return
		}
		e.handler(w, r)
	})))
	var logBuf syncBuf
	m.logger = slog.New(slog.NewTextHandler(&logBuf, nil))
	m.noteEngineAccount("u")
	e.m = m
	noTransferHook(t, m)
	if err := m.Play(context.Background(), publicList, PlayOptions{}); err != nil {
		t.Fatalf("Play: %v", err)
	}
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if plays, paused := e.snapshot(); plays == 2 && !paused {
			waitRepeatReturned(t, &logBuf)
			return
		}
	}
	plays, paused := e.snapshot()
	t.Fatalf("plays=%d paused=%v, want the recall taken back once the engine could answer", plays, paused)
}

// ---- Learning plans ahead of time ----

func fastPlanLearn(t *testing.T) {
	t.Helper()
	c, l, r, th := planLearnAfterCopy, planLearnAfterLogin, planLearnRetries, planLearnThrottled
	planLearnAfterCopy, planLearnAfterLogin = 20*time.Millisecond, 20*time.Millisecond
	planLearnRetries = []time.Duration{20 * time.Millisecond, 20 * time.Millisecond, 20 * time.Millisecond}
	planLearnThrottled = []time.Duration{20 * time.Millisecond, 20 * time.Millisecond, 20 * time.Millisecond}
	t.Cleanup(func() {
		planLearnAfterCopy, planLearnAfterLogin, planLearnRetries, planLearnThrottled = c, l, r, th
	})
}

func waitPlanLearnDone(t *testing.T, m *Manager) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		m.mu.Lock()
		running := m.planLearn.running
		m.mu.Unlock()
		if !running {
			return
		}
	}
	t.Fatal("the round never ended")
}

// A login copied here has its plan read in the background, without the engine
// switching to it, and the round ends there.
func TestCopiedLoginsPlanIsLearnedWithoutASwitch(t *testing.T) {
	m, e, _ := newBusyWorld(t, busyWorld{active: busyKeyAcct, copies: []string{busyKeyAcct}, plans: onlyKeyPlan,
		me: map[string]string{busyOtherAcct: "premium"}})
	fastPlanLearn(t)
	blob, _ := json.Marshal(storedCredential{Username: busyOtherAcct, Data: []byte("copied-login")})
	if _, err := m.ImportStoredCredential(context.Background(), blob, ""); err != nil {
		t.Fatal(err)
	}
	waitPlanLearnDone(t, m)
	if p := knownPlan(m, busyOtherAcct); p != "premium" {
		t.Fatalf("plan %q", p)
	}
	if plays, mints := e.snapshot(); len(plays) != 0 || len(mints) != 1 || e.user() != busyKeyAcct {
		t.Fatalf("plays %v mints %v as %q, want one token and nothing else", plays, mints, e.user())
	}
}

// The engine's login starts a round for logins that were here before; with
// every plan known it asks nobody and writes nothing.
func TestEngineLoginLearnsMissingPlansOnce(t *testing.T) {
	m, e, _ := newBusyWorld(t, busyWorld{active: busyKeyAcct, copies: busyBoth, plans: onlyKeyPlan,
		me: map[string]string{busyOtherAcct: "premium"}})
	fastPlanLearn(t)
	const login = `level=info msg="authenticated AP" username=x`
	m.noteLibrespotLine(login)
	waitPlanLearnDone(t, m)
	if p := knownPlan(m, busyOtherAcct); p != "premium" {
		t.Fatalf("plan %q", p)
	}
	path := filepath.Join(m.credStore, accountPlansFile)
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	m.noteLibrespotLine(login)
	waitPlanLearnDone(t, m)
	if _, mints := e.snapshot(); len(mints) != 1 {
		t.Fatalf("minted %v, want nothing asked once the plan is known", mints)
	}
	if st, err := os.Stat(path); err != nil || time.Since(st.ModTime()) < 50*time.Minute {
		t.Fatal("plans.json was written again although nothing changed (NAND wear)")
	}
}

// The tries are bounded: an account without an answer is asked about
// planLearnMaxAsks times, however often the engine logs in, and a fresh copy of
// its login allows new ones.
func TestPlanLearnIsBounded(t *testing.T) {
	m, e, _ := newBusyWorld(t, busyWorld{active: busyKeyAcct, copies: busyBoth, plans: onlyKeyPlan})
	fastPlanLearn(t)
	for range 3 {
		m.startPlanLearn(planLearnAfterLogin, false)
		waitPlanLearnDone(t, m)
	}
	if _, mints := e.snapshot(); len(mints) != planLearnMaxAsks {
		t.Fatalf("%d questions, want %d", len(mints), planLearnMaxAsks)
	}
	blob, _ := json.Marshal(storedCredential{Username: busyOtherAcct, Data: []byte("newer-login")})
	if _, err := m.ImportStoredCredential(context.Background(), blob, ""); err != nil {
		t.Fatal(err)
	}
	waitPlanLearnDone(t, m)
	if _, mints := e.snapshot(); len(mints) != 2*planLearnMaxAsks {
		t.Fatalf("%d questions after a new copy, want %d", len(mints), 2*planLearnMaxAsks)
	}
}

// oneRound runs a round on the spot, its first try at once.
func oneRound(m *Manager, waits, throttled []time.Duration) {
	m.mu.Lock()
	m.planLearn.round++
	m.planLearn.running = true
	round := m.planLearn.round
	m.mu.Unlock()
	m.runPlanLearn(round, planLearnRound{waits: waits, throttled: throttled, urls: currentPlanURLs()})
}

// The Web API is not asked inside the quiet window, and waiting it out is not
// one of the round's tries: a round of a single try still gets its answer.
func TestPlanLearnWaitsOutTheQuietWindow(t *testing.T) {
	m, e, _ := newBusyWorld(t, busyWorld{active: busyKeyAcct, copies: busyBoth, plans: onlyKeyPlan,
		me: map[string]string{busyOtherAcct: "premium"}})
	setQuiet(m, 400*time.Millisecond)
	began := time.Now()
	oneRound(m, []time.Duration{0}, []time.Duration{time.Millisecond})
	if took := time.Since(began); took < 350*time.Millisecond {
		t.Fatalf("asked after %s, inside the quiet window", took)
	}
	if p := knownPlan(m, busyOtherAcct); p != "premium" {
		t.Fatalf("plan %q after the window", p)
	}
	if _, mints := e.snapshot(); len(mints) != 2 {
		t.Fatalf("minted %v, want the first try and the one after the window", mints)
	}
}

// Field case: Spotify answers every try with 429. The try is repeated after the
// quiet window with growing waits, a bounded number of times, and only then are
// the round's own tries used up.
func TestPlanLearnRepeatsAThrottledTryBounded(t *testing.T) {
	r := planLearnRound{waits: []time.Duration{0, 10 * time.Second}, throttled: []time.Duration{time.Second, 2 * time.Second}}
	for i, want := range []time.Duration{40 * time.Second, 2 * time.Second, 10 * time.Second} {
		quiet := time.Duration(0)
		if i == 0 {
			quiet = 40 * time.Second // the window outlasts the first wait
		}
		if got, more := r.next(true, quiet); !more || got != want {
			t.Fatalf("wait %d: %s %v, want %s", i, got, more, want)
		}
	}
	if _, more := r.next(true, 0); more {
		t.Fatal("the round never ends")
	}

	// One 429 on the wire: said with its status, and not held against the
	// account.
	m, _, _ := newBusyWorld(t, busyWorld{active: busyKeyAcct, copies: busyBoth, plans: onlyKeyPlan,
		me: map[string]string{busyOtherAcct: "429"}, state: map[string]string{busyOtherAcct: "403"}})
	res := m.learnStoredPlan(context.Background(), busyOtherAcct, currentPlanURLs(), nil)
	if res.why != "product-state-403, web-api-429" || !res.limited || res.token == "" {
		t.Fatalf("result limited=%v why=%q", res.limited, res.why)
	}
	m.mu.Lock()
	asks := m.planLearn.asks[busyOtherAcct]
	m.mu.Unlock()
	if asks != 0 || !m.webAPIQuiet() {
		t.Fatalf("asks=%d, want none counted and the quiet window started", asks)
	}
}

// The client endpoint answers inside the Web API's quiet window, and the Web API
// is left alone then. Its own 429 starts no window.
func TestPlanFromProductState(t *testing.T) {
	m, _, log := newBusyWorld(t, busyWorld{active: busyKeyAcct, copies: busyBoth, plans: onlyKeyPlan,
		state: map[string]string{busyOtherAcct: "premium"}})
	setQuiet(m, time.Minute)
	if res := m.learnStoredPlan(context.Background(), busyOtherAcct, currentPlanURLs(), nil); res.why != "" {
		t.Fatalf("why %q", res.why)
	}
	if p := knownPlan(m, busyOtherAcct); p != "premium" {
		t.Fatalf("plan %q", p)
	}
	if !strings.Contains(log.String(), "source=product-state") {
		t.Fatal("the log does not say which source answered")
	}

	m2, _, _ := newBusyWorld(t, busyWorld{active: busyKeyAcct, copies: busyBoth, plans: onlyKeyPlan,
		state: map[string]string{busyOtherAcct: "429"}, me: map[string]string{busyOtherAcct: "premium"}})
	if res := m2.learnStoredPlan(context.Background(), busyOtherAcct, currentPlanURLs(), nil); res.why != "" || m2.webAPIQuiet() {
		t.Fatalf("why %q quiet %v, want the Web API to answer", res.why, m2.webAPIQuiet())
	}
}

// ---- The other speakers ----

// saysSpeakers wires fixed answers and counts the questions.
func saysSpeakers(m *Manager, accounts ...SpeakerAccount) *atomic.Int32 {
	var asked atomic.Int32
	m.SetSpeakerAccounts(func(context.Context) SpeakerAccounts {
		asked.Add(1)
		return SpeakerAccounts{Asked: 2, Answered: 1, Accounts: accounts}
	})
	return &asked
}

// Another speaker knows the plan: taken without a word to Spotify, also with an
// engine that cannot mint tokens, and only for an account stored here.
func TestPlanFromAnotherSpeaker(t *testing.T) {
	m, e, log := newBusyWorld(t, busyWorld{active: busyKeyAcct, copies: busyBoth, plans: onlyKeyPlan, noMint: true})
	asked := saysSpeakers(m, SpeakerAccount{Account: strings.ToUpper(busyOtherAcct), Plan: " Premium "},
		SpeakerAccount{Account: busyThirdAcct, Plan: "premium"})
	oneRound(m, []time.Duration{0}, nil)
	if p := knownPlan(m, busyOtherAcct); p != "premium" {
		t.Fatalf("plan %q", p)
	}
	if knownPlan(m, busyThirdAcct) != "" {
		t.Fatal("took over an account this speaker does not store")
	}
	if _, mints := e.snapshot(); len(mints) != 0 || asked.Load() != 1 {
		t.Fatalf("minted %v, asked the speakers %d times", mints, asked.Load())
	}
	if !strings.Contains(log.String(), `source="another speaker"`) {
		t.Fatal("the log does not say which source answered")
	}
}

// Speakers that know nothing leave it to Spotify, and the log counts them.
func TestSpeakersWithoutThePlanAreCounted(t *testing.T) {
	m, _, _ := newBusyWorld(t, busyWorld{active: busyKeyAcct, copies: busyBoth, plans: onlyKeyPlan})
	saysSpeakers(m, SpeakerAccount{Account: busyOtherAcct, Plan: "not a plan"})
	res := m.learnStoredPlan(context.Background(), busyOtherAcct, currentPlanURLs(), m.newSpeakersLook(time.Second))
	if !strings.HasPrefix(res.why, "other speakers: 1 of 2 answered") || !strings.Contains(res.why, "product-state-404") {
		t.Fatalf("why %q", res.why)
	}
}

// Two speakers that disagree: the one logged in as the account is right, and
// between equals the free plan is taken.
func TestSpeakersThatDisagreeAboutAPlan(t *testing.T) {
	for _, tc := range []struct {
		name string
		say  []SpeakerAccount
		want string
	}{
		{"the logged-in one over a remembered free", []SpeakerAccount{{Account: "a", Plan: "free"}, {Account: "a", Plan: "premium", Active: true}}, "premium"},
		{"in the other order", []SpeakerAccount{{Account: "a", Plan: "premium", Active: true}, {Account: "a", Plan: "free"}}, "premium"},
		{"free between equals", []SpeakerAccount{{Account: "a", Plan: "premium"}, {Account: "a", Plan: "free"}}, "free"},
		{"free between equals, first", []SpeakerAccount{{Account: "a", Plan: "open"}, {Account: "a", Plan: "premium"}}, "open"},
	} {
		if got := sortSpeakerAccounts(SpeakerAccounts{Accounts: tc.say}).plans["a"]; got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

// On a key press inside the quiet window: the speakers tell a playing account
// from one that may be free, which Spotify would not.
func TestKeyPressBelievesTheOtherSpeakers(t *testing.T) {
	three := []string{busyKeyAcct, busyOtherAcct, busyThirdAcct}
	onOther := map[string]string{busyOtherAcct: nothingPlays}
	for _, tc := range []struct {
		name      string
		world     busyWorld
		say       []SpeakerAccount
		wantPlays string
		wantCase  string
		wantAsked int32
	}{
		{
			name:      "a candidate another speaker plays is busy, the next one plays",
			world:     busyWorld{active: busyKeyAcct, copies: three, plans: busyPremium, clusters: map[string]string{busyKeyAcct: phonePlaying}},
			say:       []SpeakerAccount{{Account: busyOtherAcct, Active: true, Playing: true}},
			wantPlays: busyThirdAcct, wantCase: keyAcctBusyUseUnread, wantAsked: 1,
		},
		{
			name:      "the plan comes from the speaker that also plays it: busy, not picked",
			world:     busyWorld{active: busyKeyAcct, copies: busyBoth, plans: onlyKeyPlan, clusters: map[string]string{busyKeyAcct: phonePlaying}},
			say:       []SpeakerAccount{{Account: busyOtherAcct, Plan: "premium", Active: true, Playing: true}},
			wantPlays: busyKeyAcct, wantCase: keyAcctOwn, wantAsked: 1,
		},
		{
			name:      "the plan comes from a speaker, its state stays unread: it plays",
			world:     busyWorld{active: busyKeyAcct, copies: busyBoth, plans: onlyKeyPlan, clusters: map[string]string{busyKeyAcct: phonePlaying}},
			say:       []SpeakerAccount{{Account: busyOtherAcct, Plan: "premium"}},
			wantPlays: busyOtherAcct, wantCase: keyAcctBusyUseUnread, wantAsked: 1,
		},
		{
			name:      "the key's account needs a switch and plays on another speaker: the logged-in one plays the key",
			world:     busyWorld{active: busyOtherAcct, copies: busyBoth, plans: busyPremium, clusters: onOther},
			say:       []SpeakerAccount{{Account: busyKeyAcct, Active: true, Playing: true}},
			wantPlays: busyOtherAcct, wantCase: keyAcctBusyUseLoggedIn, wantAsked: 1,
		},
		{
			name:      "the usual press under the logged-in account asks nobody",
			world:     busyWorld{active: busyKeyAcct, copies: busyBoth, plans: busyPremium, clusters: map[string]string{busyKeyAcct: nothingPlays}},
			wantPlays: busyKeyAcct, wantCase: keyAcctOwn, wantAsked: 0,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, _, _ := newBusyWorld(t, tc.world)
			setQuiet(m, time.Minute)
			asked := saysSpeakers(m, tc.say...)
			c := m.avoidBusyKeyAccount(context.Background(), m.chooseKeyAccount(busyKeyAcct, publicList, tc.world.active), publicList)
			if c.plays != tc.wantPlays || c.kase != tc.wantCase || asked.Load() != tc.wantAsked {
				t.Fatalf("plays %q case %q asked %d, want %q %q %d", c.plays, c.kase, asked.Load(), tc.wantPlays, tc.wantCase, tc.wantAsked)
			}
		})
	}
}

// /spotify/info says whether the speaker is being fed right now.
func TestInfoSaysWhetherTheAccountPlaysHere(t *testing.T) {
	m, _, _ := newBusyWorld(t, busyWorld{active: busyKeyAcct, copies: busyBoth, plans: busyPremium})
	playing := func() bool {
		rec := httptest.NewRecorder()
		m.ServeInfo(rec, httptest.NewRequest(http.MethodGet, "/spotify/info", nil))
		var got struct {
			Account string `json:"account"`
			Playing bool   `json:"playing"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.Account != busyKeyAcct {
			t.Fatalf("answer %+v %v", got, err)
		}
		return got.Playing
	}
	if playing() {
		t.Fatal("plays without a stream")
	}
	playingKey(m)
	if !playing() {
		t.Fatal("does not say that it plays")
	}
	m.mu.Lock()
	m.sinkLastPageAt = time.Now().Add(-time.Minute) // attached, but paused
	m.mu.Unlock()
	if playing() {
		t.Fatal("a paused speaker says that it plays")
	}
}

// Field case: the engine cannot mint tokens. That uses up nothing on the
// account, and the engine that replaces it is asked in a round of its own
// although the old one's still waits for its next try.
func TestASwappedEngineGetsAFreshRound(t *testing.T) {
	m, e, _ := newBusyWorld(t, busyWorld{active: busyKeyAcct, copies: busyBoth, plans: onlyKeyPlan, noMint: true,
		state: map[string]string{busyOtherAcct: "premium"}})
	fastPlanLearn(t)
	planLearnRetries = []time.Duration{time.Hour}
	const login = `level=info msg="authenticated AP" username=x`
	m.noteLibrespotLine(login)
	asked := func() string {
		m.mu.Lock()
		defer m.mu.Unlock()
		return m.planLearn.lastWhy
	}
	for deadline := time.Now().Add(5 * time.Second); asked() == "" && time.Now().Before(deadline); {
		time.Sleep(5 * time.Millisecond)
	}
	if !strings.Contains(asked(), whyCannotMint) {
		t.Fatalf("outcome %q", asked())
	}
	m.noteLibrespotLine(login) // the same process signing in again changes nothing
	m.mu.Lock()
	round, asks := m.planLearn.round, m.planLearn.asks[busyOtherAcct]
	m.mu.Unlock()
	if round != 1 || asks != 0 {
		t.Fatalf("round %d asks %d", round, asks)
	}

	e.mu.Lock()
	e.noMint = false
	e.mu.Unlock()
	m.mu.Lock()
	m.engineRun++
	m.resetEngineFeaturesLocked()
	m.mu.Unlock()
	m.noteLibrespotLine(login)
	waitPlanLearnDone(t, m)
	if p := knownPlan(m, busyOtherAcct); p != "premium" {
		t.Fatalf("plan %q, want it read by the new engine", p)
	}
}

// A refused account is neither asked about nor picked.
func TestPlanLearnLeavesRefusedAccountsAlone(t *testing.T) {
	m, e, _ := newBusyWorld(t, busyWorld{active: busyKeyAcct, copies: busyBoth, plans: onlyKeyPlan,
		me: map[string]string{busyOtherAcct: "premium"}})
	m.markAccountRefused(busyOtherAcct)
	if got := m.accountsWithoutPlan(); len(got) != 0 {
		t.Fatalf("would ask about %d refused accounts", len(got))
	}
	p := m.freeHouseholdAccount(context.Background(), busyKeyAcct, false, nil, busyKeyAcct)
	if p.free != "" || p.unread != "" {
		t.Fatalf("picked a refused account: %+v", p)
	}
	if _, mints := e.snapshot(); len(mints) != 0 {
		t.Fatalf("minted %v", mints)
	}
}

// An answer that arrives after the owner removed the logins leaves nothing.
func TestPlanLearnAfterForgetLeavesNothing(t *testing.T) {
	m, _, _ := newBusyWorld(t, busyWorld{active: busyKeyAcct, copies: busyBoth, plans: onlyKeyPlan})
	forgetting := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if _, err := m.ForgetLogins(); err != nil {
			t.Error(err)
		}
		_, _ = w.Write([]byte(`{"product":"premium","display_name":"Sam"}`))
	})
	srv := newLocalServer(t, forgetting)
	if res := m.learnStoredPlan(context.Background(), busyOtherAcct, planURLs{state: srv, me: srv}, nil); res.why == "" {
		t.Fatal("the answer was taken")
	}
	if len(m.AccountNames()) != 0 || knownPlan(m, busyOtherAcct) != "" {
		t.Fatal("the removed account's name or plan came back")
	}
}

// The plan travels with a copied login, both ways compatible: an older agent's
// copy has none, and a plan this speaker knows itself is kept.
func TestPlanTravelsWithACopiedLogin(t *testing.T) {
	from, _, _ := newBusyWorld(t, busyWorld{active: busyOtherAcct, copies: []string{busyOtherAcct}, plans: map[string]string{busyOtherAcct: "premium"}})
	all := from.ExportAllCredentials(true)
	if len(all) != 1 || all[0].Plan != "premium" {
		t.Fatalf("exported plan %q", all[0].Plan)
	}
	if l := from.ExportAllCredentials(false); l[0].Plan != "premium" || len(l[0].Data) != 0 {
		t.Fatal("the list the other speakers read needs the plan, and never the login")
	}
	blob, _ := json.Marshal(all[0])

	to, e, _ := newBusyWorld(t, busyWorld{active: busyKeyAcct, copies: []string{busyKeyAcct}, plans: onlyKeyPlan})
	if _, err := to.ImportStoredCredential(context.Background(), blob, ""); err != nil {
		t.Fatal(err)
	}
	if p := knownPlan(to, busyOtherAcct); p != "premium" {
		t.Fatalf("plan %q after the copy", p)
	}
	to.mu.Lock()
	running := to.planLearn.running
	to.mu.Unlock()
	if _, mints := e.snapshot(); running || len(mints) != 0 {
		t.Fatal("Spotify is asked for a plan that came along")
	}
	stored, err := os.ReadFile(filepath.Join(to.credStore, busyOtherAcct+".json"))
	if err != nil || strings.Contains(string(stored), "plan") {
		t.Fatalf("the stored copy must stay a plain login (%v)", err)
	}

	own, _, _ := newBusyWorld(t, busyWorld{active: busyKeyAcct, copies: busyBoth, plans: map[string]string{busyKeyAcct: "premium", busyOtherAcct: "free"}})
	if _, err := own.ImportStoredCredential(context.Background(), blob, ""); err != nil {
		t.Fatal(err)
	}
	if p := knownPlan(own, busyOtherAcct); p != "free" {
		t.Fatalf("plan %q, want the one this speaker read itself", p)
	}
}
