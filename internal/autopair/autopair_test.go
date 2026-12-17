package autopair

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const pairedInfo = `<info><margeAccountUUID>stick@local</margeAccountUUID></info>`
const unpairedInfo = `<info><margeAccountUUID></margeAccountUUID></info>`

// fakeBox simulates the BoseApp :8090 endpoints the manager talks to.
type fakeBox struct {
	mu        sync.Mutex
	infoBody  string
	infoDate  string // optional Date header (the RTC clock gate reads it)
	infoDelay time.Duration
	// infoStatus is the /info answer's status (0 = 200 OK).
	infoStatus int
	pairDelay  time.Duration // how long the box sits on /setMargeAccount
	pairPosts  atomic.Int64
	// pairStatus lets a test make /setMargeAccount fail (0 = 200 OK).
	pairStatus int
	// nowPlaying is served on /now_playing (empty = 404, which reads as idle).
	nowPlaying string
}

func (f *fakeBox) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/info", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		body, date, delay, status := f.infoBody, f.infoDate, f.infoDelay, f.infoStatus
		f.mu.Unlock()
		if delay > 0 {
			time.Sleep(delay)
		}
		if date != "" {
			w.Header().Set("Date", date)
		}
		if status != 0 {
			w.WriteHeader(status)
		}
		_, _ = w.Write([]byte(body))
	})
	mux.HandleFunc("/setMargeAccount", func(w http.ResponseWriter, r *http.Request) {
		f.pairPosts.Add(1)
		f.mu.Lock()
		delay := f.pairDelay
		f.mu.Unlock()
		if delay > 0 {
			time.Sleep(delay)
		}
		f.mu.Lock()
		st := f.pairStatus
		f.mu.Unlock()
		if st == 0 {
			st = http.StatusOK
		}
		w.WriteHeader(st)
	})
	mux.HandleFunc("/now_playing", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		np := f.nowPlaying
		f.mu.Unlock()
		if np == "" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(np))
	})
	return mux
}

func newTestManager(t *testing.T, box *fakeBox) *Manager {
	t.Helper()
	srv := httptest.NewServer(box.handler())
	t.Cleanup(srv.Close)
	m := New(slog.Default(), Config{BoxHost: "127.0.0.1"})
	m.base = srv.URL
	return m
}

func TestEnsurePairedSkipsWhenPaired(t *testing.T) {
	box := &fakeBox{infoBody: pairedInfo}
	m := newTestManager(t, box)
	if err := m.EnsurePaired(context.Background()); err != nil {
		t.Fatalf("EnsurePaired: %v", err)
	}
	if got := box.pairPosts.Load(); got != 0 {
		t.Fatalf("paired box must not be re-paired, got %d setMargeAccount POSTs", got)
	}
}

func TestEnsurePairedPairsWhenUnpaired(t *testing.T) {
	box := &fakeBox{infoBody: unpairedInfo}
	m := newTestManager(t, box)
	if err := m.EnsurePaired(context.Background()); err != nil {
		t.Fatalf("EnsurePaired: %v", err)
	}
	if got := box.pairPosts.Load(); got != 1 {
		t.Fatalf("unpaired box must be paired exactly once, got %d POSTs", got)
	}
}

func TestForceReassertsDespitePaired(t *testing.T) {
	// First cycle after agent start: a stale "paired" must not skip the
	// re-assert (dead-cloud amber icon, ST300 silent login loss).
	box := &fakeBox{infoBody: pairedInfo}
	m := newTestManager(t, box)
	if err := m.ensure(context.Background(), true); err != nil {
		t.Fatalf("ensure(force): %v", err)
	}
	if got := box.pairPosts.Load(); got != 1 {
		t.Fatalf("forced cycle must POST setMargeAccount once, got %d", got)
	}
}

// --- Fake-login maintenance (the 1036 NOT_LOGGED_IN class) ---
//
// A margeAccountUUID on the box does not mean the box considers itself logged
// in: fresh installs / factory-reset boxes keep the UUID while the MargeHSM
// drops to not-logged-in, and every UPnP source activation is refused with
// 1036 (field bundles 2026-07-22, all models). Boxes that still carry a cached
// pre-shutdown Bose account never show this. These tests pin the maintenance
// contract: a rejection marks the box login-suspect, and while suspect every
// pair cycle re-asserts the account instead of trusting the UUID-present skip.

func TestPairedBoxNoOpEvenAfterLoginError(t *testing.T) {
	// v0.9.0 behaviour, restored: a paired box (margeAccountUUID present) is a
	// no-op on the regular pair cycle even right after the box refused a source
	// as not-logged-in (1036). The old proactive per-heartbeat re-assert was
	// removed because re-onboarding a playing box powered it off mid-song (the
	// 0.9.17 self-off) and never prevented the box's own post-standby 1036. Only
	// the reactive ForcePair re-logs in, and only after a real failed press.
	box := &fakeBox{infoBody: pairedInfo}
	m := newTestManager(t, box)

	for i := 0; i < 5; i++ {
		if err := m.EnsurePaired(context.Background()); err != nil {
			t.Fatalf("EnsurePaired #%d: %v", i, err)
		}
	}
	if got := box.pairPosts.Load(); got != 0 {
		t.Fatalf("a paired box must never be re-asserted on the regular cycle, got %d POSTs", got)
	}
}

func TestForcePairReLogsInReactively(t *testing.T) {
	// The reactive re-login (boxws 1036 routing -> webui -> ForcePair) must POST
	// unconditionally to un-wedge the box (#342, ST300), independent of the
	// UUID-present skip. A second ForcePair right behind it coalesces so a burst
	// of failed presses does not storm setMargeAccount (#375).
	box := &fakeBox{infoBody: pairedInfo}
	m := newTestManager(t, box)

	m.ForcePair(context.Background())
	if got := box.pairPosts.Load(); got != 1 {
		t.Fatalf("ForcePair must POST unconditionally, got %d", got)
	}
	// Immediately again: coalesced into the just-completed re-login.
	m.ForcePair(context.Background())
	if got := box.pairPosts.Load(); got != 1 {
		t.Fatalf("a ForcePair right behind another must coalesce, got %d POSTs", got)
	}
}

func TestForcePairPostsEvenWhenInfoFails(t *testing.T) {
	// ForcePair is the reactive last resort: it must not depend on /info
	// being readable (a mid-flap box can refuse it) - it POSTs directly.
	box := &fakeBox{infoBody: pairedInfo}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/info" {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		if r.URL.Path == "/setMargeAccount" {
			box.pairPosts.Add(1)
			w.WriteHeader(http.StatusOK)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	m := New(slog.Default(), Config{BoxHost: "127.0.0.1"})
	m.base = srv.URL

	m.ForcePair(context.Background())
	if got := box.pairPosts.Load(); got != 1 {
		t.Fatalf("ForcePair must POST even when /info fails, got %d", got)
	}
}

func TestClockGateDefersPairing(t *testing.T) {
	// The 2015-RTC gate holds pairing: pairing against a not-yet-synced clock
	// fails with a TLS error anyway, so the cycle defers and the next tick
	// retries. Uses an unpaired box, the only path that reaches the clock gate
	// now that a paired box short-circuits to a no-op.
	box := &fakeBox{infoBody: unpairedInfo, infoDate: "Mon, 02 Feb 2015 10:00:00 GMT"}
	m := newTestManager(t, box)
	if err := m.EnsurePaired(context.Background()); err != nil {
		t.Fatalf("EnsurePaired: %v", err)
	}
	if got := box.pairPosts.Load(); got != 0 {
		t.Fatalf("a box on the 2015 RTC must not be paired yet, got %d POSTs", got)
	}
}

func TestPairXMLEscapesCredentials(t *testing.T) {
	xml := buildPairXML(`a&b<c>"d`, "tok&", "e<f")
	for _, want := range []string{"a&amp;b&lt;c&gt;&quot;d", "tok&amp;", "e&lt;f"} {
		if !strings.Contains(xml, want) {
			t.Fatalf("pair XML must escape credentials, missing %q in %s", want, xml)
		}
	}
}

func TestEnsurePairedSingleFlight(t *testing.T) {
	// Concurrent triggers (ticker + hardware press + app recall) must
	// coalesce into ONE cycle instead of stacking POSTs on a slow box (#375).
	box := &fakeBox{infoBody: unpairedInfo, infoDelay: 150 * time.Millisecond}
	m := newTestManager(t, box)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = m.EnsurePaired(context.Background())
		}()
	}
	wg.Wait()
	if got := box.pairPosts.Load(); got != 1 {
		t.Fatalf("8 concurrent triggers must coalesce into 1 pair POST, got %d", got)
	}
}

func TestOnPairedFiresOnlyOnUnpairedToPairedTransition(t *testing.T) {
	box := &fakeBox{infoBody: unpairedInfo}
	m := newTestManager(t, box)
	fired := 0
	m.SetOnPaired(func() { fired++ })

	// Initial observation (unpaired) is not a transition.
	if err := m.EnsurePaired(context.Background()); err != nil {
		t.Fatalf("EnsurePaired: %v", err)
	}
	if fired != 0 {
		t.Fatalf("initial unpaired observation must not fire, got %d", fired)
	}

	// The box completed its onboarding: unpaired -> paired must fire once
	// (the firmware wipes its key registrations during the onboarding, and
	// this hook is what schedules the immediate re-registration).
	box.mu.Lock()
	box.infoBody = pairedInfo
	box.mu.Unlock()
	if err := m.EnsurePaired(context.Background()); err != nil {
		t.Fatalf("EnsurePaired: %v", err)
	}
	if fired != 1 {
		t.Fatalf("unpaired->paired must fire the hook once, got %d", fired)
	}

	// Steady paired state: no more fires.
	if err := m.EnsurePaired(context.Background()); err != nil {
		t.Fatalf("EnsurePaired: %v", err)
	}
	if fired != 1 {
		t.Fatalf("steady paired state must not re-fire, got %d", fired)
	}
}

func TestOnPairedDoesNotFireOnInitialPairedObservation(t *testing.T) {
	// A box that is already paired at agent start went through no onboarding:
	// no wipe happened, so no forced re-sync is needed.
	box := &fakeBox{infoBody: pairedInfo}
	m := newTestManager(t, box)
	fired := 0
	m.SetOnPaired(func() { fired++ })
	if err := m.EnsurePaired(context.Background()); err != nil {
		t.Fatalf("EnsurePaired: %v", err)
	}
	if fired != 0 {
		t.Fatalf("initial paired observation must not fire, got %d", fired)
	}
}

// TestOnPairedFiresAfterLandedReassert pins the 2026-10-22 SoundTouch 20
// field case: the box read paired at agent start, the start-up re-assert
// landed a minute later and wiped the hardware-key registrations, and because
// paired stayed paired no transition fired the hook. The keys stayed dead until
// a press tripped the self-heal. A landed re-assert must fire the hook once; a
// failed or deferred one must not.
func TestOnPairedFiresAfterLandedReassert(t *testing.T) {
	box := &fakeBox{infoBody: pairedInfo, pairStatus: http.StatusInternalServerError}
	m := newTestManager(t, box)
	fired := 0
	m.SetOnPaired(func() { fired++ })

	// Re-assert refused (the 1038 boot window): no re-sync ask yet.
	if err := m.ensure(context.Background(), !m.firstAssertDone.Load()); err == nil {
		t.Fatalf("ensure should report the failed re-assert")
	}
	if fired != 0 {
		t.Fatalf("a failed re-assert must not fire the hook, got %d", fired)
	}

	// Re-assert lands: exactly one ask.
	box.mu.Lock()
	box.pairStatus = http.StatusOK
	box.mu.Unlock()
	if err := m.ensure(context.Background(), !m.firstAssertDone.Load()); err != nil {
		t.Fatalf("retried re-assert: %v", err)
	}
	if fired != 1 {
		t.Fatalf("a landed re-assert of a paired box must fire the hook once, got %d", fired)
	}

	// Steady paired ticks afterwards: no more asks.
	if err := m.ensure(context.Background(), !m.firstAssertDone.Load()); err != nil {
		t.Fatalf("steady tick: %v", err)
	}
	if fired != 1 {
		t.Fatalf("steady paired ticks must not re-fire, got %d", fired)
	}
}

// TestOnPairedNotFiredWhenReassertDeferred: a playing box defers the
// re-assert, so nothing was re-onboarded and nothing may be re-synced.
func TestOnPairedNotFiredWhenReassertDeferred(t *testing.T) {
	box := &fakeBox{infoBody: pairedInfo, nowPlaying: `<nowPlaying source="LOCAL_INTERNET_RADIO"></nowPlaying>`}
	m := newTestManager(t, box)
	fired := 0
	m.SetOnPaired(func() { fired++ })
	if err := m.ensure(context.Background(), true); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if fired != 0 {
		t.Fatalf("a deferred re-assert must not fire the hook, got %d", fired)
	}
}

func TestShouldSettleToSteady(t *testing.T) {
	const fastFor = 2 * time.Minute
	const unpairedMax = 10 * time.Minute
	cases := []struct {
		name    string
		elapsed time.Duration
		paired  bool
		want    bool
	}{
		{"paired, inside fast window", time.Minute, true, false},
		{"paired, fast window elapsed", 3 * time.Minute, true, true},
		{"unpaired, would have settled before", 3 * time.Minute, false, false},
		{"unpaired, holds the fast cadence long", 9 * time.Minute, false, false},
		{"unpaired, capped eventually", 11 * time.Minute, false, true},
	}
	for _, c := range cases {
		if got := shouldSettleToSteady(c.elapsed, c.paired, fastFor, unpairedMax); got != c.want {
			t.Errorf("%s: shouldSettleToSteady = %v, want %v", c.name, got, c.want)
		}
	}
}

// TestForcePairDoesNotOverlapEnsure: the press-time suspect re-assert and the
// same press's 1036-driven ForcePair used to POST setMargeAccount concurrently
// - exactly the stacked-POST pattern the single-flight guard exists for
// (#375). ForcePair now runs inside the same guard: with a slow POST handler
// one of the two waits, and no two POSTs are ever in flight at once.
func TestForcePairDoesNotOverlapEnsure(t *testing.T) {
	var mu sync.Mutex
	inFlight, maxInFlight, total := 0, 0, 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/setMargeAccount" {
			mu.Lock()
			inFlight++
			total++
			if inFlight > maxInFlight {
				maxInFlight = inFlight
			}
			mu.Unlock()
			time.Sleep(400 * time.Millisecond) // the slow box the guard exists for
			mu.Lock()
			inFlight--
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
			return
		}
		_, _ = w.Write([]byte(unpairedInfo))
	}))
	defer srv.Close()
	m := New(slog.Default(), Config{BoxHost: "127.0.0.1"})
	m.base = srv.URL
	// Unpaired box: the EnsurePaired cycle POSTs to pair, and the concurrent
	// ForcePair POSTs too - the two must not overlap (single-flight guard, #375).

	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); _ = m.EnsurePaired(context.Background()) }()
	go func() {
		defer wg.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		m.ForcePair(ctx)
	}()
	wg.Wait()

	mu.Lock()
	defer mu.Unlock()
	if maxInFlight > 1 {
		t.Fatalf("setMargeAccount POSTs overlapped (max %d in flight); the single-flight guard must cover ForcePair too (#375)", maxInFlight)
	}
	if total < 1 {
		t.Fatal("at least one re-assert must have been sent")
	}
}

// TestForcePairStampsSuspectAssert: the forced re-login IS a suspect
// re-assert, so the next ensure trigger inside the min-gap must not POST a
// second re-onboarding right behind it.
func TestForcePairStampsSuspectAssert(t *testing.T) {
	box := &fakeBox{infoBody: pairedInfo}
	m := newTestManager(t, box)

	m.ForcePair(context.Background())
	if got := box.pairPosts.Load(); got != 1 {
		t.Fatalf("ForcePair must POST, got %d", got)
	}

	if err := m.EnsurePaired(context.Background()); err != nil {
		t.Fatalf("EnsurePaired: %v", err)
	}
	if got := box.pairPosts.Load(); got != 1 {
		t.Fatalf("an ensure right after a forced re-login must coalesce into its min-gap, got %d POSTs", got)
	}
}

// TestPairOutlivesTheStatusDeadline is the regression guard for #433: the box
// sits on /setMargeAccount for longer than the cheap status read is allowed to
// take. Both used to share one 8 s deadline, so pairing was cut off, the box
// kept no account, and every later preset press came back 1036 NOT_LOGGED_IN
// (#510, #511, and the downgrade in #428).
func TestPairOutlivesTheStatusDeadline(t *testing.T) {
	oldStatus, oldPair := statusTimeout, pairTimeout
	statusTimeout, pairTimeout = 100*time.Millisecond, 3*time.Second
	t.Cleanup(func() { statusTimeout, pairTimeout = oldStatus, oldPair })

	// Slower than the status deadline, well inside the pair deadline.
	box := &fakeBox{infoBody: unpairedInfo, pairDelay: 400 * time.Millisecond}
	m := newTestManager(t, box)

	if err := m.Pair(context.Background()); err != nil {
		t.Fatalf("a box that answers in %v must still get paired, got: %v", box.pairDelay, err)
	}
	if got := box.pairPosts.Load(); got != 1 {
		t.Fatalf("expected exactly one setMargeAccount POST, got %d", got)
	}
}

// TestStatusReadKeepsTheShortDeadline makes sure the long pair deadline was not
// handed to the status read as well: a wedged box must not hold the pair cycle
// for a minute on a call that answers instantly when healthy.
func TestStatusReadKeepsTheShortDeadline(t *testing.T) {
	oldStatus, oldPair := statusTimeout, pairTimeout
	statusTimeout, pairTimeout = 100*time.Millisecond, 3*time.Second
	t.Cleanup(func() { statusTimeout, pairTimeout = oldStatus, oldPair })

	box := &fakeBox{infoBody: pairedInfo, infoDelay: 400 * time.Millisecond}
	m := newTestManager(t, box)

	start := time.Now()
	if _, err := m.IsPaired(context.Background()); err == nil {
		t.Fatal("a status read slower than its deadline must fail, not wait")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("status read waited %v, so it is using the long pair deadline", elapsed)
	}
}

// TestStartupReassertRetriesUntilLanded pins the 2026-08-19 field failure: the
// start-up re-assert timed out against the still-booting firmware, every later
// tick saw the stale "paired" and no-oped, and the box answered group creates
// with 5580 for as long as it was up. The force flag must stay on until a
// re-assert actually lands, and turn off afterwards.
func TestStartupReassertRetriesUntilLanded(t *testing.T) {
	box := &fakeBox{infoBody: pairedInfo, pairStatus: http.StatusInternalServerError}
	m := newTestManager(t, box)

	// Tick 1: the forced re-assert runs and FAILS (boot-window class).
	if err := m.ensure(context.Background(), !m.firstAssertDone.Load()); err == nil {
		t.Fatalf("ensure should report the failed re-assert")
	}
	if m.firstAssertDone.Load() {
		t.Fatalf("a failed re-assert must keep the flag pending")
	}

	// Tick 2: the box has settled; the retry must still be FORCED and land.
	box.mu.Lock()
	box.pairStatus = http.StatusOK
	box.mu.Unlock()
	if err := m.ensure(context.Background(), !m.firstAssertDone.Load()); err != nil {
		t.Fatalf("retried re-assert: %v", err)
	}
	if !m.firstAssertDone.Load() {
		t.Fatalf("a landed re-assert must mark the flag done")
	}

	// Tick 3: done - a paired box is a no-op again (the v0.9.0 contract).
	if err := m.ensure(context.Background(), !m.firstAssertDone.Load()); err != nil {
		t.Fatalf("steady tick: %v", err)
	}
	if got := box.pairPosts.Load(); got != 2 {
		t.Fatalf("want exactly 2 setMargeAccount POSTs (fail + landed), got %d", got)
	}
}

// TestStartupReassertDefersWhilePlaying: a retried re-assert can land minutes
// after boot with the user already listening, and re-onboarding a playing box
// bounces its source (the 0.9.17 self-off lesson). While the box plays, the
// re-assert defers and the flag stays pending.
func TestStartupReassertDefersWhilePlaying(t *testing.T) {
	box := &fakeBox{infoBody: pairedInfo, nowPlaying: `<nowPlaying source="LOCAL_INTERNET_RADIO"></nowPlaying>`}
	m := newTestManager(t, box)
	if err := m.ensure(context.Background(), true); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if got := box.pairPosts.Load(); got != 0 {
		t.Fatalf("re-assert must not run against a playing box, got %d POSTs", got)
	}
	if m.firstAssertDone.Load() {
		t.Fatalf("a deferred re-assert must keep the flag pending")
	}
}

func stoppedNowPlaying(source, status string) string {
	return `<nowPlaying source="` + source + `"><ContentItem source="` + source + `" location="http://127.0.0.1:8888/stream/1"><itemName>Station</itemName></ContentItem><playStatus>` + status + `</playStatus></nowPlaying>`
}

// TestStartupReassertRunsOnStoppedSource: a box that powers on parked on its
// last source without playing it (CineMate field bundle 2026-10-25: UPnP held
// in STOP_STATE, every radio start answered 1036) has no audio to lose, so the
// start-up re-assert must land instead of deferring tick after tick. It lands
// on the second consecutive stopped read: the first one only arms it.
func TestStartupReassertRunsOnStoppedSource(t *testing.T) {
	for _, status := range []string{"STOP_STATE", "INVALID_PLAY_STATUS"} {
		t.Run(status, func(t *testing.T) {
			box := &fakeBox{infoBody: pairedInfo, nowPlaying: stoppedNowPlaying("UPNP", status)}
			m := newTestManager(t, box)
			for tick := 1; tick <= 2; tick++ {
				if err := m.ensure(context.Background(), !m.firstAssertDone.Load()); err != nil {
					t.Fatalf("ensure tick %d: %v", tick, err)
				}
			}
			if got := box.pairPosts.Load(); got != 1 {
				t.Fatalf("a stopped source must not hold off the start-up re-assert, got %d POSTs", got)
			}
			if !m.firstAssertDone.Load() {
				t.Fatalf("a landed re-assert must clear the pending flag")
			}
		})
	}
}

// TestStartupReassertDefersOnSingleStoppedRead: a fresh user recall can read
// STOP_STATE for a moment between the stream push and buffering. One stopped
// read alone must not re-assert, or a tick landing in that window would knock
// the start back; a read that then sees it playing disarms the stopped streak.
func TestStartupReassertDefersOnSingleStoppedRead(t *testing.T) {
	box := &fakeBox{infoBody: pairedInfo, nowPlaying: stoppedNowPlaying("UPNP", "STOP_STATE")}
	m := newTestManager(t, box)
	if err := m.ensure(context.Background(), true); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if got := box.pairPosts.Load(); got != 0 {
		t.Fatalf("a single stopped read must defer the re-assert, got %d POSTs", got)
	}
	if m.firstAssertDone.Load() {
		t.Fatalf("a deferred re-assert must keep the flag pending")
	}

	// The recall buffers, then reads stopped again: the streak restarted, so
	// this stopped read is again a first one and must still defer.
	for _, np := range []string{stoppedNowPlaying("UPNP", "BUFFERING_STATE"), stoppedNowPlaying("UPNP", "STOP_STATE")} {
		box.mu.Lock()
		box.nowPlaying = np
		box.mu.Unlock()
		if err := m.ensure(context.Background(), true); err != nil {
			t.Fatalf("ensure: %v", err)
		}
	}
	// A stopped read of a DIFFERENT source does not continue the streak.
	box.mu.Lock()
	box.nowPlaying = stoppedNowPlaying("LOCAL_INTERNET_RADIO", "STOP_STATE")
	box.mu.Unlock()
	if err := m.ensure(context.Background(), true); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if got := box.pairPosts.Load(); got != 0 {
		t.Fatalf("a broken stopped streak must keep deferring, got %d POSTs", got)
	}
}

// TestStartupReassertDefersOnActiveStatus: playing, buffering and paused
// sources keep deferring; the paused listener can still resume.
func TestStartupReassertDefersOnActiveStatus(t *testing.T) {
	for _, status := range []string{"PLAY_STATE", "BUFFERING_STATE", "PAUSE_STATE"} {
		t.Run(status, func(t *testing.T) {
			box := &fakeBox{infoBody: pairedInfo, nowPlaying: `<nowPlaying source="SPOTIFY"><playStatus>` + status + `</playStatus></nowPlaying>`}
			m := newTestManager(t, box)
			if err := m.ensure(context.Background(), true); err != nil {
				t.Fatalf("ensure: %v", err)
			}
			if got := box.pairPosts.Load(); got != 0 {
				t.Fatalf("re-assert must defer on %s, got %d POSTs", status, got)
			}
		})
	}
}

// #2479: the preset forensics wait out the seconds after a setMargeAccount in
// which the speaker's preset list reads empty, so Pair has to stamp when the
// POST went out and when it came back, on a failed POST too (a POST that did
// not answer cleanly may still have landed on the speaker).
func TestPairStampsTheAccountPost(t *testing.T) {
	box := &fakeBox{infoBody: unpairedInfo, pairDelay: 30 * time.Millisecond}
	m := newTestManager(t, box)
	before := time.Now()
	if err := m.Pair(context.Background()); err != nil {
		t.Fatalf("Pair: %v", err)
	}
	sent, done := LastAccountPost()
	if sent.Before(before) || done.Before(sent) {
		t.Fatalf("stamps sent=%v done=%v, want before <= sent <= done (before=%v)", sent, done, before)
	}
	if done.Sub(sent) < 30*time.Millisecond {
		t.Errorf("done must be stamped when the POST came back, got %v after sent", done.Sub(sent))
	}

	box.mu.Lock()
	box.pairStatus = http.StatusInternalServerError
	box.mu.Unlock()
	if err := m.Pair(context.Background()); err == nil {
		t.Fatal("a refused setMargeAccount must report an error")
	}
	sent2, done2 := LastAccountPost()
	if !sent2.After(sent) || done2.Before(sent2) {
		t.Errorf("a refused POST must still be stamped: sent=%v done=%v (previous sent=%v)", sent2, done2, sent)
	}
}
