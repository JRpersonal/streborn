package spotify

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// spotifyNameLimited answers /v1/me with a 429 (Retry-After: retryAfter) while
// limited, and with a plan and a display name once it is not.
func spotifyNameLimited(t *testing.T, limited *atomic.Bool, retryAfter string, calls *atomic.Int32) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if limited.Load() {
			if retryAfter != "" {
				w.Header().Set("Retry-After", retryAfter)
			}
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"product": "premium", "display_name": "Alpha Household"})
	}))
	t.Cleanup(srv.Close)
	return srv
}

// due moves a scheduled retry and Spotify's quiet window into the past, as if
// the wait had passed.
func due(m *Manager) {
	m.mu.Lock()
	if !m.nameRetryAt.IsZero() {
		m.nameRetryAt = time.Now().Add(-time.Second)
	}
	m.productQuietUntil = time.Time{}
	m.mu.Unlock()
}

func retryState(m *Manager) (time.Time, int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.nameRetryAt, m.nameRetries
}

// The field case of #2318: the engine reports the plan, so /v1/me is asked for
// the name alone, and Spotify answers 429. The name used to wait for the next
// engine process; now a retry is scheduled, no sooner than two minutes and no
// sooner than Spotify asked, and the next /spotify/info read once it is due
// starts it.
func TestAThrottledNameIsAskedForAgainLater(t *testing.T) {
	eng := &productEngine{user: "accountalpha0001", product: "premium"}
	var limited atomic.Bool
	limited.Store(true)
	var meCalls atomic.Int32
	spot := spotifyNameLimited(t, &limited, "600", &meCalls)
	m := productTestManager(t, eng.serve(t).URL)
	old := nameRetryMeURL
	nameRetryMeURL = spot.URL
	t.Cleanup(func() { nameRetryMeURL = old })

	if got := m.accountProductAt(context.Background(), spot.URL); got != "premium" {
		t.Fatalf("throttled = %q, want the engine's premium", got)
	}
	at, n := retryState(m)
	if n != 1 || at.IsZero() {
		t.Fatalf("after a 429: retries=%d at=%v, want one scheduled", n, at)
	}
	// Spotify asked for ten minutes: the retry honours that over the two
	// minute backoff.
	if wait := time.Until(at); wait < 9*time.Minute {
		t.Fatalf("retry in %v, want no sooner than Spotify's Retry-After", wait)
	}

	// Not due yet: a read of /spotify/info starts nothing.
	noBackgroundRead(m)
	m.PremiumRequired()
	time.Sleep(50 * time.Millisecond)
	if c := meCalls.Load(); c != 1 {
		t.Fatalf("/v1/me calls = %d before the retry was due, want 1", c)
	}

	// Due, and Spotify answers now: the next read starts the try in the
	// background and the name is learned.
	limited.Store(false)
	due(m)
	m.PremiumRequired()
	deadline := time.Now().Add(5 * time.Second)
	for m.AccountNames()["accountalpha0001"] == "" && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := m.AccountNames()["accountalpha0001"]; got != "Alpha Household" {
		t.Fatalf("name after the retry = %q, want it learned", got)
	}
	if at, _ := retryState(m); !at.IsZero() {
		t.Error("a retry is still scheduled after the name was learned")
	}
	if c := meCalls.Load(); c != 2 {
		t.Fatalf("/v1/me calls = %d, want 2 (the 429 and the retry)", c)
	}
}

// A Spotify that keeps answering 429 gets the bounded number of retries per
// engine process, with growing waits, and then is left alone until the
// engine restarts, which starts the count again.
func TestNameRetriesAreBoundedPerEngineProcess(t *testing.T) {
	eng := &productEngine{user: "accountalpha0001", product: "premium"}
	var limited atomic.Bool
	limited.Store(true)
	var meCalls atomic.Int32
	spot := spotifyNameLimited(t, &limited, "", &meCalls)
	m := productTestManager(t, eng.serve(t).URL)

	if got := m.accountProductAt(context.Background(), spot.URL); got != "premium" {
		t.Fatalf("first try = %q, want premium", got)
	}
	var waits []time.Duration
	for i := 0; i < 10; i++ {
		at, _ := retryState(m)
		if at.IsZero() {
			break
		}
		// The scheduled wait: the backoff, or the quiet window when longer.
		waits = append(waits, time.Until(at).Round(time.Minute))
		due(m)
		if !m.takeNameRetryDue(time.Now()) {
			t.Fatalf("retry %d not due after its wait", i+1)
		}
		if m.takeNameRetryDue(time.Now()) {
			t.Fatal("one due retry started two tries")
		}
		m.retryAccountName(context.Background(), spot.URL)
	}
	if c := meCalls.Load(); int(c) != len(nameRetryBackoff)+1 {
		t.Fatalf("/v1/me calls = %d, want %d (one try and %d retries)", c, len(nameRetryBackoff)+1, len(nameRetryBackoff))
	}
	if len(waits) != len(nameRetryBackoff) {
		t.Fatalf("waits = %v, want %d of them", waits, len(nameRetryBackoff))
	}
	// Without a Retry-After the quiet window is Spotify's 30 minute default,
	// so every wait is at least that long; never a tight loop.
	for i, w := range waits {
		if w < nameRetryBackoff[i] {
			t.Errorf("wait %d = %v, shorter than the backoff %v", i+1, w, nameRetryBackoff[i])
		}
	}
	if at, n := retryState(m); !at.IsZero() || n != len(nameRetryBackoff) {
		t.Fatalf("after the last retry: at=%v retries=%d, want nothing scheduled", at, n)
	}

	// A new engine process may try again, from the start of the backoff.
	engineRestart(m)
	if at, n := retryState(m); !at.IsZero() || n != 0 {
		t.Fatalf("after an engine restart: at=%v retries=%d, want a fresh count", at, n)
	}
}

// An answer is the end of it: a known name, or an answer without one (a token
// without the scope), schedules nothing.
func TestAnAnsweredNameSchedulesNoRetry(t *testing.T) {
	eng := &productEngine{user: "accountalpha0001", product: "premium"}
	var limited atomic.Bool
	var meCalls atomic.Int32
	spot := spotifyNameLimited(t, &limited, "", &meCalls)
	m := productTestManager(t, eng.serve(t).URL)
	if got := m.accountProductAt(context.Background(), spot.URL); got != "premium" {
		t.Fatalf("accountProduct = %q, want premium", got)
	}
	if at, n := retryState(m); !at.IsZero() || n != 0 {
		t.Fatalf("after an answer: at=%v retries=%d, want none", at, n)
	}
}
