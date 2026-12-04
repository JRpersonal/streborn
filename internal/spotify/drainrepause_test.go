package spotify

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// #2204: an iPhone held an ST20 on AirPlay, the no-audio guard stopped
// switching it to Spotify after three tries, and the listener pressed play in
// the Spotify app again. The drain had paused the engine once and never again,
// so go-librespot played the episode to nobody for 21 minutes while the app
// showed it playing. Every new "playing" must let the drain pause it again.
func TestDrainPausesAnEngineThatPlaysAgainWithNoSpeaker(t *testing.T) {
	var pauses atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/player/pause" {
			pauses.Add(1)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer ts.Close()
	m := newTestManagerAt(t, ts.URL)
	chain := newTestChain(t, 1<<40, nil)
	holdSeams(chain)
	d := m.newOggDrain(1<<20, 0, chain)
	fakeDrainClock(d)
	// No speaker attached and nothing keeps the engine hot: the guard has
	// given up on the speaker.
	m.sink = nil
	m.engineHotUntil = time.Time{}

	// The drain pauses in the background (pausekeep.go), so the counts are
	// waited for rather than read at once.
	feed(d, synthVorbisTrack(1, 40, false))
	if got := waitCount(&pauses, 1); got != 1 {
		t.Fatalf("pauses after the first stretch with no speaker = %d, want 1", got)
	}
	feed(d, synthVorbisTrack(2, 40, false))
	time.Sleep(100 * time.Millisecond)
	if got := pauses.Load(); got != 1 {
		t.Fatalf("the drain paused again without a new play: %d pauses", got)
	}

	// The Spotify app's play button: the engine reports "playing" again, and
	// the no-audio guard has given up on switching the speaker over.
	m.SetOnActivate(func(context.Context) { t.Error("the guard let a fourth switch through") })
	m.mu.Lock()
	m.idleActivations = idleGuardMax + 1
	m.idleActivationAt = time.Now().Add(-10 * time.Second)
	m.idleGuardWarned = true
	m.mu.Unlock()
	m.maybeActivate()
	feed(d, synthVorbisTrack(3, 40, false))
	if got := waitCount(&pauses, 2); got != 2 {
		t.Fatalf("pauses after the app played again with no speaker = %d, want 2", got)
	}
}

// waitCount waits briefly for a counter fed from a background goroutine.
func waitCount(n *atomic.Int32, want int32) int32 {
	deadline := time.Now().Add(2 * time.Second)
	for n.Load() < want && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	return n.Load()
}

// A recall keeps the engine playing through the speaker's source flap; the
// re-pause must not cut into that.
func TestDrainRepauseLeavesAHotEnginePlaying(t *testing.T) {
	var pauses atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/player/pause" {
			pauses.Add(1)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer ts.Close()
	m := newTestManagerAt(t, ts.URL)
	chain := newTestChain(t, 1<<40, nil)
	holdSeams(chain)
	d := m.newOggDrain(1<<20, 0, chain)
	fakeDrainClock(d)
	m.sink = nil
	d.paused = true
	m.mu.Lock()
	m.drainRepause = true
	m.engineHotUntil = time.Now().Add(time.Hour)
	m.mu.Unlock()
	feed(d, synthVorbisTrack(1, 40, false))
	time.Sleep(100 * time.Millisecond)
	if got := pauses.Load(); got != 0 {
		t.Fatalf("a hot engine was paused %d time(s)", got)
	}
}

// An ordinary play from the Spotify app with the speaker on another source:
// the auto-switch points the speaker at the stream, and the engine is not
// paused in the meantime (the app would show it flicker to paused).
func TestAnAdmittedAutoSwitchDoesNotAskForARepause(t *testing.T) {
	m := newStallTestManager()
	switched := make(chan struct{}, 1)
	m.SetOnActivate(func(context.Context) { switched <- struct{}{} })
	m.maybeActivate()
	select {
	case <-switched:
	case <-time.After(2 * time.Second):
		t.Fatal("the auto-switch did not run")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.drainRepause {
		t.Error("an auto-switch that went through asked the drain to pause the engine")
	}
}
