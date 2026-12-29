package spotify

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// Spotify's servers get the time the caller's context allows: the speaker's
// TLS handshake alone can take longer than an engine call may.
func TestTheWebAPIIsNotCutOffByTheEngineTimeout(t *testing.T) {
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(300 * time.Millisecond)
		_, _ = w.Write([]byte(`{"is_playing":false}`))
	}))
	defer slow.Close()
	m := usableCredManager(t)
	m.client.Timeout = 50 * time.Millisecond
	if _, err := m.spotifyWebGetWith(context.Background(), slow.URL, "token"); err != nil {
		t.Errorf("account read: %v", err)
	}
	old := spotifyPlayerURL
	spotifyPlayerURL = slow.URL
	defer func() { spotifyPlayerURL = old }()
	if a := m.webPlayerBusy(context.Background(), "token", ""); a.verdict != busyNo {
		t.Errorf("player read: %+v", a)
	}
	if _, err := m.apiGet(context.Background(), "/status"); err == nil {
		t.Error("the engine address answered; the test is wrong")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := m.spotifyWebGetWith(ctx, slow.URL, "token"); err == nil {
		t.Error("the caller's own deadline no longer counts")
	}
}

// A 429 on the player read grows the shared quiet window like one on the plan
// read, and an answer ends the growth.
func TestAThrottledPlayerReadGrowsTheQuietWindow(t *testing.T) {
	status := http.StatusTooManyRequests
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(status)
	}))
	defer srv.Close()
	old := spotifyPlayerURL
	spotifyPlayerURL = srv.URL
	defer func() { spotifyPlayerURL = old }()
	m := usableCredManager(t)
	ask := func() (busyAnswer, time.Duration) {
		m.mu.Lock()
		m.productQuietUntil = time.Time{}
		m.mu.Unlock()
		a := m.webPlayerBusy(context.Background(), "token", "")
		m.mu.Lock()
		defer m.mu.Unlock()
		return a, time.Until(m.productQuietUntil)
	}
	if a, wait := ask(); a.why != whyWeb429 || wait < 50*time.Second || wait > time.Minute {
		t.Fatalf("first 429: %+v, quiet for %v", a, wait)
	}
	if _, wait := ask(); wait < 110*time.Second {
		t.Fatalf("the second 429 in a row did not grow the wait: %v", wait)
	}
	status = http.StatusNoContent
	if a, _ := ask(); a.verdict != busyNo {
		t.Fatalf("204: %+v", a)
	}
	status = http.StatusTooManyRequests
	if _, wait := ask(); wait > time.Minute {
		t.Fatalf("an answer in between did not end the growth: %v", wait)
	}
}

// One hanging player read must leave the caller time for its next question.
func TestAHangingPlayerReadDoesNotUseUpTheCallersTime(t *testing.T) {
	hang := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-hang }))
	defer srv.Close()
	defer close(hang)
	oldURL, oldTimeout := spotifyPlayerURL, webPlayerTimeout
	spotifyPlayerURL, webPlayerTimeout = srv.URL, 50*time.Millisecond
	defer func() { spotifyPlayerURL, webPlayerTimeout = oldURL, oldTimeout }()
	m := usableCredManager(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if a := m.webPlayerBusy(ctx, "token", ""); a.verdict != busyUnknown {
		t.Errorf("answer = %+v, want unknown", a)
	}
	if ctx.Err() != nil {
		t.Error("the call held on until the caller's own deadline")
	}
}

// A question gets the time a slow speaker needs and leaves some for the next.
func TestAPlayerQuestionLeavesTimeForTheNext(t *testing.T) {
	for _, c := range []struct{ budget, atLeast, atMost time.Duration }{
		{busyCheckBudget, 4500 * time.Millisecond, busyCheckBudget - webPlayerReserve},
		{takeoverBudget, webPlayerTimeout, webPlayerTimeout},
		{2 * time.Second, 900 * time.Millisecond, time.Second},
	} {
		ctx, cancel := context.WithTimeout(context.Background(), c.budget)
		if got := webPlayerLimit(ctx); got < c.atLeast || got > c.atMost {
			t.Errorf("of %v one question gets %v, want %v to %v", c.budget, got, c.atLeast, c.atMost)
		}
		cancel()
	}
}

// An answer cut off after its header is not "nothing plays on this account":
// that would let the speaker take the account from whoever listens with it.
func TestAPlayerAnswerCutOffAfterTheHeaderIsUnknown(t *testing.T) {
	hang := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		<-hang
	}))
	defer srv.Close()
	defer close(hang)
	oldURL, oldTimeout := spotifyPlayerURL, webPlayerTimeout
	spotifyPlayerURL, webPlayerTimeout = srv.URL, 200*time.Millisecond
	defer func() { spotifyPlayerURL, webPlayerTimeout = oldURL, oldTimeout }()
	if a := usableCredManager(t).webPlayerBusy(context.Background(), "token", ""); a.verdict != busyUnknown {
		t.Errorf("answer = %+v, want unknown", a)
	}
}

// A caller with this one question waits for a slow answer.
func TestAPatientCallerWaitsForASlowPlayerAnswer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(300 * time.Millisecond)
		_, _ = w.Write([]byte(`{"is_playing":true,"device":{"name":"phone","type":"Smartphone"}}`))
	}))
	defer srv.Close()
	oldURL, oldTimeout := spotifyPlayerURL, webPlayerTimeout
	spotifyPlayerURL, webPlayerTimeout = srv.URL, 50*time.Millisecond
	defer func() { spotifyPlayerURL, webPlayerTimeout = oldURL, oldTimeout }()
	if a := usableCredManager(t).webPlayerBusy(patientWebPlayer(context.Background()), "token", ""); a.verdict != busyYes {
		t.Errorf("answer = %+v, want busy", a)
	}
}
