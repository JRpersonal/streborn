package spotify

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// transferEngine loses its session on the first load the way the Portable did
// on 2026-10-16: the load lands, then Spotify moves the account's playback to
// another device and every resume does nothing. A second /player/play takes
// the playback back.
type transferEngine struct {
	mu        sync.Mutex
	m         *Manager
	plays     int
	lost      bool
	paused    bool
	track     string
	lostAgain bool   // every load loses the session
	to        string // the device the session goes to, "" for <unknown>
	paths     []string
	bodies    []string
}

func (e *transferEngine) handler(w http.ResponseWriter, r *http.Request) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if r.URL.Path != "/status" {
		e.paths = append(e.paths, time.Now().Format("05.000")+" "+r.URL.Path)
	}
	switch r.URL.Path {
	case "/status":
		_ = json.NewEncoder(w).Encode(map[string]any{
			"username": "u", "paused": e.paused, "buffering": false, "shuffle_context": false,
			"track": map[string]string{"uri": "spotify:track:" + e.track, "name": e.track},
		})
		return
	case "/player/play":
		e.plays++
		e.track, e.paused = "New", true
		// A real load takes seconds; without a gap the commit can share the
		// play request's clock tick on Windows and never count as after it.
		waitForClockTick()
		e.m.noteLibrespotLine(`level=info msg="loaded track \"New\" (paused: true, position: 0ms, duration: 200000ms, prefetched: false)"`)
		if e.plays == 1 || e.lostAgain {
			e.lost = true
			to := e.to
			if to == "" {
				to = "<unknown>"
			}
			e.m.noteLibrespotLine(`level=info msg="playback was transferred to ` + to + `"`)
		} else {
			e.lost = false
		}
	case "/player/pause":
		e.paused = true
	case "/player/resume":
		if !e.lost {
			e.paused = false
		}
	}
	w.WriteHeader(http.StatusOK)
}

func (e *transferEngine) snapshot() (plays int, paused bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.plays, e.paused
}

func fastReclaim(t *testing.T) {
	t.Helper()
	fastConfirm(t)
	s, in := recallReclaimSettle, recallReclaimSignIn
	recallReclaimSettle, recallReclaimSignIn = 50*time.Millisecond, 100*time.Millisecond
	t.Cleanup(func() { recallReclaimSettle, recallReclaimSignIn = s, in })
}

// noTransferHook keeps the log hook's own decision about a transfer
// (onTransferredAway) from starting. It stands down during a recall anyway, and
// its goroutine would outlive the test and read timings the next one changes.
// The take-back asks either way.
func noTransferHook(t *testing.T, m *Manager) {
	t.Helper()
	if err := m.SetBusyCheckEnabled(false); err != nil {
		t.Fatal(err)
	}
}

// waitRepeatReturned waits until the take-back's repeat is through. It is a
// Play running on the resume check's goroutine, and it is still on its last
// steps when the engine starts playing: a test that returned then let it read
// the confirm timing while the cleanup put the production values back (-race).
// Its closing log line comes after the last of those reads.
func waitRepeatReturned(t *testing.T, log *syncBuf) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); strings.Count(log.String(), "spotify: recall play") < 2; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the take-back's repeat never returned")
		}
	}
}

// A recall whose session Spotify moved away while it started takes it back
// once, and then plays.
func TestRecallTakesBackATransferredSession(t *testing.T) {
	fastReclaim(t)
	e := &transferEngine{track: "Old"}
	ts := httptest.NewServer(http.HandlerFunc(e.handler))
	defer ts.Close()
	m := newTestManagerAt(t, ts.URL)
	var logBuf syncBuf
	m.logger = slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	e.m = m
	noTransferHook(t, m)
	if err := m.Play(context.Background(), "spotify:playlist:abc", PlayOptions{}); err != nil {
		t.Fatalf("Play: %v", err)
	}
	defer func() {
		if t.Failed() {
			t.Log(logBuf.String())
		}
	}()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if plays, paused := e.snapshot(); plays == 2 && !paused {
			waitRepeatReturned(t, &logBuf)
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	plays, paused := e.snapshot()
	e.mu.Lock()
	t.Log(e.paths)
	e.mu.Unlock()
	t.Fatalf("plays=%d paused=%v, want the recall repeated once and playing", plays, paused)
}

// Only one repeat: when the session is taken away again, the recall gives up
// instead of fighting the other device forever.
func TestRecallReclaimIsBounded(t *testing.T) {
	fastReclaim(t)
	e := &transferEngine{track: "Old", lostAgain: true}
	ts := httptest.NewServer(http.HandlerFunc(e.handler))
	defer ts.Close()
	m := newTestManagerAt(t, ts.URL)
	e.m = m
	noTransferHook(t, m)
	if err := m.Play(context.Background(), "spotify:playlist:abc", PlayOptions{}); err != nil {
		t.Fatalf("Play: %v", err)
	}
	time.Sleep(recallConfirmWindow + time.Second)
	if plays, _ := e.snapshot(); plays != 2 {
		t.Fatalf("plays=%d, want the original and exactly one repeat", plays)
	}
}

// syncBuf is a goroutine-safe log sink for the reclaim tests.
type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// lateLoadEngine loses its session WHILE the first load is still running,
// and that load lands afterwards in the session the engine signed back into:
// the #2534 ST10 sequence ("playback was transferred to <unknown>", the
// engine logs in again, the recall's own load commits and plays). Every play
// body and every command is recorded.
type lateLoadEngine struct {
	mu     sync.Mutex
	m      *Manager
	plays  []map[string]any
	paused bool
	track  string
	paths  []string
}

func (e *lateLoadEngine) handler(w http.ResponseWriter, r *http.Request) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if r.URL.Path != "/status" {
		e.paths = append(e.paths, r.URL.Path)
	}
	switch r.URL.Path {
	case "/status":
		_ = json.NewEncoder(w).Encode(map[string]any{
			"username": "u", "paused": e.paused, "buffering": false, "shuffle_context": false,
			"track": map[string]string{"uri": "spotify:track:" + e.track, "name": e.track},
		})
		return
	case "/player/play":
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		e.plays = append(e.plays, body)
		if len(e.plays) == 1 {
			e.m.noteLibrespotLine(`level=info msg="playback was transferred to <unknown>"`)
			waitForClockTick()
		}
		e.track, e.paused = "Chicago", true
		e.m.noteLibrespotLine(`level=info msg="loaded track \"Chicago\" (paused: true, position: 0ms, duration: 139608ms, prefetched: false)"`)
	case "/player/pause":
		e.paused = true
	case "/player/resume":
		e.paused = false
	case "/player/next":
		e.track = "Rainbow"
	}
	w.WriteHeader(http.StatusOK)
}

// A transfer the recall's own load outlasted is not taken back: the song the
// press started keeps playing and nothing skips to the next one (#2534).
func TestRecallDoesNotTakeBackASessionItsLoadOutlasted(t *testing.T) {
	fastReclaim(t)
	e := &lateLoadEngine{track: "Old"}
	ts := httptest.NewServer(http.HandlerFunc(e.handler))
	defer ts.Close()
	m := newTestManagerAt(t, ts.URL)
	var logBuf syncBuf
	m.logger = slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	e.m = m
	noTransferHook(t, m)
	if err := m.Play(context.Background(), "spotify:playlist:abc", PlayOptions{}); err != nil {
		t.Fatalf("Play: %v", err)
	}
	time.Sleep(recallConfirmWindow / 2)
	e.mu.Lock()
	plays, track, paused, paths := len(e.plays), e.track, e.paused, append([]string(nil), e.paths...)
	e.mu.Unlock()
	if strings.Contains(logBuf.String(), "taking it back") || plays != 1 {
		t.Fatalf("plays=%d, want the recall left alone once its own load landed after the transfer\n%s", plays, logBuf.String())
	}
	for _, p := range paths {
		if p == "/player/next" {
			t.Fatalf("the recall skipped to the next song: %v", paths)
		}
	}
	if track != "Chicago" || paused {
		t.Fatalf("track=%q paused=%v, want the recalled song playing", track, paused)
	}
}

// A real take-back repeats the press on the song it was on, with a full load
// (which claims the session back), never with the re-press fast path's skip.
func TestRecallTakeBackStartsTheSameSong(t *testing.T) {
	fastReclaim(t)
	e := &transferEngine{track: "Old"}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/player/play" {
			// The metadata event of the loaded song, as the engine sends it.
			defer func() {
				e.m.mu.Lock()
				e.m.curTrackURI = "spotify:track:New"
				e.m.mu.Unlock()
			}()
			body, _ := io.ReadAll(r.Body)
			e.mu.Lock()
			e.bodies = append(e.bodies, string(body))
			e.mu.Unlock()
		}
		e.handler(w, r)
	}))
	defer ts.Close()
	m := newTestManagerAt(t, ts.URL)
	var logBuf syncBuf
	m.logger = slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	e.m = m
	noTransferHook(t, m)
	if err := m.Play(context.Background(), "spotify:playlist:abc", PlayOptions{}); err != nil {
		t.Fatalf("Play: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && strings.Count(logBuf.String(), "spotify: recall play") < 2 {
		time.Sleep(10 * time.Millisecond)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.bodies) != 2 {
		t.Fatalf("plays=%d, want the original and one take-back\n%s", len(e.bodies), logBuf.String())
	}
	if !strings.Contains(e.bodies[1], `"skip_to_uri":"spotify:track:New"`) {
		t.Fatalf("take-back play = %s, want it on the song the recall was on", e.bodies[1])
	}
	for _, p := range e.paths {
		if strings.HasSuffix(p, "/player/next") {
			t.Fatalf("the take-back skipped a song: %v", e.paths)
		}
	}
}
