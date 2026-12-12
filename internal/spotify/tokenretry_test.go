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

// The field case of 2026-12-12 (an ST30): a second account connected from the
// Spotify app and started a private playlist, and four seconds later the
// engine's /token did not answer within the lookup's deadline. The playlist
// stayed "Spotify" with no cover and the account "a name not known yet",
// because nothing asked again.

// slowTokenEngine is an engine logged in as user whose /token hangs until the
// caller gives up (or 300 ms pass, then without a token) while ready is false, and hands out a token once it is true.
func slowTokenEngine(t *testing.T, user string, ready *atomic.Bool, tokenCalls *atomic.Int32) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			tokenCalls.Add(1)
			if !ready.Load() {
				select {
				case <-r.Context().Done():
				case <-time.After(300 * time.Millisecond):
				}
				return
			}
			_, _ = w.Write([]byte(`{"token":"BQ-test-token"}`))
		case "/status":
			_ = json.NewEncoder(w).Encode(map[string]string{"username": user, "product_type": "premium"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func notFoundServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "Not found", http.StatusNotFound)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestAPlaylistLookupWithoutATokenSaysAskAgain(t *testing.T) {
	var ready atomic.Bool
	var tokenCalls atomic.Int32
	engine := slowTokenEngine(t, "accountalpha0001", &ready, &tokenCalls)
	oembed := notFoundServer(t)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"name":"Worship Hits","images":[{"url":"https://i.scdn.co/image/w300","width":300}]}`))
	}))
	t.Cleanup(api.Close)
	m := productTestManager(t, engine.URL)

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	cover, title, retry := m.playlistLookupAt(ctx, "spotify:playlist:priv", oembed.URL, api.URL)
	cancel()
	if cover != "" || title != "" || !retry {
		t.Fatalf("no token in time: cover=%q title=%q retry=%v, want nothing and retry", cover, title, retry)
	}

	ready.Store(true)
	cover, title, retry = m.playlistLookupAt(context.Background(), "spotify:playlist:priv", oembed.URL, api.URL)
	if cover != "https://i.scdn.co/image/w300" || title != "Worship Hits" || retry {
		t.Fatalf("token ready: cover=%q title=%q retry=%v, want the playlist and no retry", cover, title, retry)
	}
}

// Only a question nobody answered is worth asking again. Spotify saying "not
// found" or "forbidden" is final, a 5xx or a throttle is not.
func TestAPlaylistLookupSpotifyAnsweredIsFinal(t *testing.T) {
	for _, tc := range []struct {
		name  string
		code  int
		retry bool
	}{
		{"not found", http.StatusNotFound, false},
		{"forbidden", http.StatusForbidden, false},
		{"server error", http.StatusServiceUnavailable, true},
		{"throttled", http.StatusTooManyRequests, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var tokenCalls atomic.Int32
			engine := metaTestEngine(t, &tokenCalls)
			defer engine.Close()
			oembed := notFoundServer(t)
			api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tc.code == http.StatusTooManyRequests {
					w.Header().Set("Retry-After", "30")
				}
				w.WriteHeader(tc.code)
			}))
			defer api.Close()
			m := productTestManager(t, engine.URL)
			_, title, retry := m.playlistLookupAt(context.Background(), "spotify:playlist:priv", oembed.URL, api.URL)
			if title != "" || retry != tc.retry {
				t.Fatalf("Spotify answered %d: title=%q retry=%v, want retry=%v", tc.code, title, retry, tc.retry)
			}
		})
	}
}

func shortNameBurst(t *testing.T) {
	t.Helper()
	old := nameTokenBurst
	nameTokenBurst = []time.Duration{20 * time.Millisecond, 20 * time.Millisecond, 20 * time.Millisecond}
	t.Cleanup(func() { nameTokenBurst = old })
}

func waitForCond(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// The account's name: the first /v1/me never reached Spotify because the
// engine had no token. A try a few seconds later learns the name, instead of
// one minutes later and only when an app happens to read /spotify/info.
func TestAnAccountNameIsLearnedShortlyAfterTheEngineHadNoToken(t *testing.T) {
	shortNameBurst(t)
	var ready atomic.Bool
	var tokenCalls, meCalls atomic.Int32
	engine := slowTokenEngine(t, "accountbeta00002", &ready, &tokenCalls)
	var limited atomic.Bool
	spot := spotifyNameLimited(t, &limited, "", &meCalls)
	m := productTestManager(t, engine.URL)

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	if got := m.accountProductAt(ctx, spot.URL); got != "premium" {
		t.Fatalf("plan = %q, want the engine's premium", got)
	}
	cancel()
	if m.AccountNames()["accountbeta00002"] != "" {
		t.Fatal("a name was learned without a token")
	}
	ready.Store(true)
	waitForCond(t, "the name", func() bool { return m.AccountNames()["accountbeta00002"] == "Alpha Household" })
	time.Sleep(100 * time.Millisecond)
	if c := meCalls.Load(); c != 1 {
		t.Fatalf("/v1/me calls = %d, want exactly 1 (the try that had a token)", c)
	}
	if at, n := retryState(m); !at.IsZero() || n != 0 {
		t.Fatalf("after the name was learned: at=%v retries=%d, want nothing scheduled", at, n)
	}
}

// A token that never comes: the burst makes its few tries, once per engine
// process, and then hands over to the minutes-apart schedule. A second failed
// read in the same process starts no second burst.
func TestTheNameBurstIsBoundedAndHandsOver(t *testing.T) {
	shortNameBurst(t)
	var ready atomic.Bool
	var tokenCalls, meCalls atomic.Int32
	engine := slowTokenEngine(t, "accountbeta00002", &ready, &tokenCalls)
	var limited atomic.Bool
	spot := spotifyNameLimited(t, &limited, "", &meCalls)
	m := productTestManager(t, engine.URL)

	// Every try runs into a short deadline, as the first did.
	read := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		m.accountProductAt(ctx, spot.URL)
	}
	read()
	// The burst's own reads have a 20 s budget; the engine gives up on them
	// after 300 ms with no token.
	waitForCond(t, "the hand-over to the slow schedule", func() bool {
		_, n := retryState(m)
		return n == 1
	})
	// The first read's own token request may be cancelled before the engine
	// sees it, so it is counted as "at most one".
	burstCalls := tokenCalls.Load()
	if n := int32(len(nameTokenBurst)); burstCalls < n || burstCalls > n+1 {
		t.Fatalf("token calls = %d, want the burst's %d plus at most the first read's", burstCalls, n)
	}
	if c := meCalls.Load(); c != 0 {
		t.Fatalf("/v1/me calls = %d without a token, want 0", c)
	}
	// The scheduled retry runs and finds no token either: it goes on with the
	// slow schedule and does not start the burst again.
	m.mu.Lock()
	m.nameRetryAt = time.Time{}
	m.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	m.retryAccountName(ctx, spot.URL)
	cancel()
	time.Sleep(200 * time.Millisecond)
	if _, n := retryState(m); n != 2 {
		t.Fatalf("retries = %d after the scheduled retry failed, want 2", n)
	}
	if c := tokenCalls.Load(); c > burstCalls+1 {
		t.Fatalf("token calls = %d after the scheduled retry, want at most %d (no second burst)", c, burstCalls+1)
	}
}
