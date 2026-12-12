package main

import (
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// The readiness probe in front of every play had a dial budget and an answer
// budget on paper, but handed the 1.2 s dial budget to httpGetSmall as the
// whole request's timeout. A speaker that accepted the connection and took a
// little longer than 1.2 s to answer was refused on every attempt, and a key
// pressed on a speaker that was playing turned red with "the speaker is not
// responding" (#2376, #2446: both refusals took exactly 13.6 s, which is
// 10 attempts x 1.2 s + 4 pauses x 0.4 s).

// slowAgent answers /api/agent/version after delay and records play POSTs.
func slowAgent(t *testing.T, delay time.Duration) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var plays atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/agent/version" {
			select {
			case <-time.After(delay):
			case <-r.Context().Done():
				return
			}
			_, _ = w.Write([]byte(`{"version":"v1.16.0"}`))
			return
		}
		if r.URL.Path == "/api/play/8" {
			plays.Add(1)
			_, _ = w.Write([]byte(`{"slot":8,"type":"queue"}`))
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv, &plays
}

// pinAltPort points the "other agent port" at port, so the probe never wanders
// off to a real :8888 or :17008 on the test machine.
func pinAltPort(t *testing.T, port int) {
	t.Helper()
	old := altAgentPortFor
	altAgentPortFor = func(int) int { return port }
	t.Cleanup(func() { altAgentPortFor = old })
}

func TestAPressOnASpeakerThatAnswersSlowlyIsDelivered(t *testing.T) {
	srv, plays := slowAgent(t, 2500*time.Millisecond)
	port := listenPort(t, srv)
	pinAltPort(t, port)
	a := copyApp(t)

	start := time.Now()
	if err := a.PlaySlot("127.0.0.1", port, 8); err != nil {
		t.Fatalf("PlaySlot on a speaker that answers in 2.5 s: %v; the readiness probe cut the answer off", err)
	}
	if n := plays.Load(); n != 1 {
		t.Errorf("play POSTs = %d, want 1", n)
	}
	// One unhurried answer, not a run of hurried refusals.
	if el := time.Since(start); el > 5*time.Second {
		t.Errorf("the press took %v; a speaker answering in 2.5 s should be reached on the first attempt", el)
	}
}

func TestTheReadinessProbeStillGivesUpOnASpeakerThatNeverAnswers(t *testing.T) {
	if testing.Short() {
		t.Skip("waits out the whole readiness budget")
	}
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(release) })
	port := listenPort(t, srv)
	pinAltPort(t, port)
	a := copyApp(t)

	start := time.Now()
	if a.waitAgentReady("127.0.0.1", port) {
		t.Fatal("a speaker that never answers was reported ready")
	}
	// The attempts are cut to the overall budget, so a speaker that takes
	// every connection and answers none is not waited on for two full answer
	// budgets per round past it.
	if el := time.Since(start); el > readyOverallBudget+readyDialTimeout+2*time.Second {
		t.Errorf("gave up after %v, want about the overall budget %v", el, readyOverallBudget)
	}
}

func TestReadyAttemptBudget(t *testing.T) {
	cases := []struct {
		left, want time.Duration
	}{
		{20 * time.Second, readyAnswerBudget},
		{readyAnswerBudget, readyAnswerBudget},
		{3 * time.Second, 3 * time.Second},
		{500 * time.Millisecond, readyDialTimeout},
		{-time.Second, readyDialTimeout},
	}
	for _, c := range cases {
		if got := readyAttemptBudget(c.left); got != c.want {
			t.Errorf("readyAttemptBudget(%v) = %v, want %v", c.left, got, c.want)
		}
	}
	// The point of the split: an attempt may wait far longer for an answer
	// than for a connection.
	if readyAttemptBudget(readyOverallBudget) <= readyDialTimeout {
		t.Error("a fresh attempt gets no more than the dial timeout; the answer budget is not in effect")
	}
}

func TestProbeFailedAtConnect(t *testing.T) {
	dial := &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("i/o timeout")}
	if !probeFailedAtConnect(dial) {
		t.Error("a dial error is a connect failure")
	}
	if probeFailedAtConnect(&net.OpError{Op: "read", Net: "tcp", Err: errors.New("i/o timeout")}) {
		t.Error("a read error came after the connection was taken")
	}
	if probeFailedAtConnect(errors.New("context deadline exceeded")) {
		t.Error("a bare deadline names no connect failure")
	}
	if probeFailedAtConnect(nil) {
		t.Error("nil is no failure")
	}
}
