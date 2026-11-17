// drain_pause_test.go: the drain pauses an engine nobody listens to without
// stopping to read the engine's output (fleet roll v1.6.5: a synchronous pause
// stalled the read loop, go-librespot blocked in its write, and both its own
// pause and the user's stop pause ran into their timeout).

package spotify

import (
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
)

func TestDrainNoSinkPauseDoesNotStallTheReadLoop(t *testing.T) {
	var pauses int32
	release := make(chan struct{})
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/player/pause" {
			atomic.AddInt32(&pauses, 1)
			// An engine that cannot answer while its output is not read.
			select {
			case <-release:
			case <-time.After(5 * time.Second):
			}
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer api.Close()
	defer close(release)

	bin := filepath.Join(t.TempDir(), "engine")
	if err := os.WriteFile(bin, []byte("stub"), 0o755); err != nil {
		t.Fatal(err)
	}
	m := New(bin, filepath.Join(t.TempDir(), "cfg"), "", nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	m.apiAddr = strings.TrimPrefix(api.URL, "http://")

	chain := newTestChain(t, 1<<40, nil)
	holdSeams(chain)
	d := m.newOggDrain(1, 0, chain)
	d.sleep = func(time.Duration) {} // no-sink pacing is not under test

	track := synthVorbisTrack(0x51, 20, false)
	start := time.Now()
	feed(d, track) // no box attached, engine not hot: the drain pauses it
	if took := time.Since(start); took > time.Second {
		t.Fatalf("feeding with no box attached took %v: the pause blocked the read loop", took)
	}
	if !d.paused {
		t.Error("the drain did not mark the engine paused")
	}
	deadline := time.Now().Add(2 * time.Second)
	for atomic.LoadInt32(&pauses) == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := atomic.LoadInt32(&pauses); got != 1 {
		t.Errorf("engine pauses = %d, want exactly 1 per no-sink stretch", got)
	}
}
