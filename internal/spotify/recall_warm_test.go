// Tests for the warm same-context recall fast path and the recall boundary
// cut (the 20+s same-preset re-press, live Portable 2026-08-21). The
// mockLibrespot harness has no sink, so Streaming() is false there and every
// pre-existing test keeps exercising the cold path untouched; the warm tests
// inject a fake sink + first-audio stamp to make the stream count as flowing.

package spotify

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/recallintent"
)

// makeWarm makes m look like a box is attached and audibly streaming the
// given context: exactly the state a same-preset re-press finds.
func makeWarm(m *Manager, ctxURI string) {
	m.mu.Lock()
	m.lastContext = ctxURI
	m.sink = io.Discard
	m.sinkAttachedAt = time.Now()
	m.sinkFirstAudioAt = time.Now()
	m.mu.Unlock()
}

// TestPlayWarmShuffleFastPath: re-pressing the playing shuffle preset must
// skip the paused-reload staging entirely (no /player/play) and instead
// reseed the shuffle order (off->on), skip once, and ensure playback - with
// the recall cut left armed so the /player/next BOS is cut, not flushed.
func TestPlayWarmShuffleFastPath(t *testing.T) {
	m, calls, cleanup := mockLibrespot(t)
	defer cleanup()
	const ctxURI = "spotify:playlist:abc"
	makeWarm(m, ctxURI)
	m.ArmRecallCut() // the recall entry point arms before its PlayURLMime

	if err := m.Play(context.Background(), ctxURI, PlayOptions{Shuffle: true}); err != nil {
		t.Fatalf("Play: %v", err)
	}

	// repeat_context rides along now: a preset carries its own repeat state
	// and the fast path is exactly where it used to be lost (Patrick,
	// 2026-09-09, having to set repeat by hand every evening).
	want := []string{"/player/shuffle_context", "/player/shuffle_context", "/player/next", "/player/repeat_context", "/player/resume"}
	got := pathsOf(calls())
	if len(got) != len(want) {
		t.Fatalf("warm shuffle calls = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("warm shuffle calls = %v, want %v", got, want)
		}
	}
	if !strings.Contains((calls())[0].body, `"shuffle_context":false`) ||
		!strings.Contains((calls())[1].body, `"shuffle_context":true`) {
		t.Errorf("warm shuffle must reseed off-then-on, got %q then %q", (calls())[0].body, (calls())[1].body)
	}
	if !m.skipCutArmed() {
		t.Error("the recall cut must stay armed so the /player/next BOS drops the old tail")
	}
}

// TestPlayWarmRepressSkipsToNextTrack: re-pressing the key of the playlist
// that plays right now moves on to its next track (Jens, 2026-10-16), without
// a reload. The cut stays armed so the /player/next BOS drops the old tail.
func TestPlayWarmRepressSkipsToNextTrack(t *testing.T) {
	m, calls, cleanup := mockLibrespot(t)
	defer cleanup()
	const ctxURI = "spotify:playlist:abc"
	makeWarm(m, ctxURI)
	m.ArmRecallCut()

	if err := m.Play(context.Background(), ctxURI, PlayOptions{Shuffle: false}); err != nil {
		t.Fatalf("Play: %v", err)
	}

	sawNext := false
	for _, p := range pathsOf(calls()) {
		if p == "/player/play" {
			t.Errorf("a re-press must not reload the playlist, saw %s", p)
		}
		if p == "/player/next" {
			sawNext = true
		}
	}
	if !sawNext {
		t.Errorf("a re-press of the playing key must skip to the next track, calls %v", pathsOf(calls()))
	}
	shufBody, ok := bodyForPath(calls(), "/player/shuffle_context")
	if !ok || !strings.Contains(shufBody, `"shuffle_context":false`) {
		t.Errorf("a re-press must keep shuffle OFF, got %q ok=%v", shufBody, ok)
	}
	if !m.skipCutArmed() {
		t.Error("the recall cut must stay armed so the /player/next BOS drops the old tail")
	}
}

// TestPlayWarmPausedRepressResumes: on a paused engine the press asks for the
// music back, so it resumes where it stood instead of skipping. No BOS is
// coming, so the cut must be disarmed or it would drop the live audio.
func TestPlayWarmPausedRepressResumes(t *testing.T) {
	var mu sync.Mutex
	var got []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/status" {
			_, _ = w.Write([]byte(`{"username":"u","paused":true,"track":{"uri":"spotify:track:cur","name":"Cur"}}`))
			return
		}
		mu.Lock()
		got = append(got, r.URL.Path)
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()
	m := newTestManagerAt(t, ts.URL)
	const ctxURI = "spotify:playlist:abc"
	makeWarm(m, ctxURI)
	m.ArmRecallCut()
	if err := m.Play(context.Background(), ctxURI, PlayOptions{Shuffle: false}); err != nil {
		t.Fatalf("Play: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, p := range got {
		if p == "/player/next" || p == "/player/play" {
			t.Errorf("a press on a paused playlist must resume, not skip or reload, saw %s", p)
		}
	}
	if m.skipCutArmed() {
		t.Error("a resume must clear the recall cut (no BOS is coming)")
	}
}

// pausedEngine is a go-librespot stand-in whose engine reports paused, the
// state SwitchedAway leaves behind. It records every call but /status.
func pausedEngine(t *testing.T) (*Manager, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var got []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/status" {
			_, _ = w.Write([]byte(`{"username":"u","paused":true,"track":{"uri":"spotify:track:cur","name":"Cur"}}`))
			return
		}
		mu.Lock()
		got = append(got, r.URL.Path)
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(ts.Close)
	return newTestManagerAt(t, ts.URL), func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), got...)
	}
}

func sawPath(paths []string, want string) bool {
	for _, p := range paths {
		if p == want {
			return true
		}
	}
	return false
}

// A double press whose row 1 is a radio key and whose row 2 is the playlist
// that plays: the first press switched away and paused the playing engine, so
// the second finds it paused. That pause is STR's own, so the press moves on
// to the next track like every re-press of the playing playlist, instead of
// resuming the song that played (Jens' ST30, 2026-11-22).
func TestPlayWarmDoublePressMovesOnPastTheFirstPressSwitchAway(t *testing.T) {
	m, calls := pausedEngine(t)
	const ctxURI = "spotify:playlist:abc"
	makeWarm(m, ctxURI)
	m.mu.Lock()
	m.sinkLastPageAt = time.Now() // the box was being fed audio
	m.mu.Unlock()
	first := time.Now()
	m.SwitchedAway(context.Background()) // row 1's recall on the first press
	m.ArmRecallCut()

	if err := m.Play(recallintent.WithPressSince(context.Background(), first), ctxURI, PlayOptions{Shuffle: false}); err != nil {
		t.Fatalf("Play: %v", err)
	}
	got := calls()
	if !sawPath(got, "/player/next") {
		t.Errorf("the double press must move on to the next track, calls %v", got)
	}
	if sawPath(got, "/player/play") {
		t.Errorf("a re-press must not reload the playlist, calls %v", got)
	}
	if !m.skipCutArmed() {
		t.Error("the recall cut must stay armed so the /player/next BOS drops the old tail")
	}
}

// The engine paused for any other reason still resumes where it stood on a
// double press: the listener paused it before (no audio reached the box when
// the first press switched away), or the switch-away came before this press.
func TestPlayWarmDoublePressResumesAPauseThatIsNotItsOwn(t *testing.T) {
	cases := []struct {
		name        string
		lastPageAgo time.Duration
		pressAfter  bool // the press began after the switch-away
	}{
		{"engine already paused by the listener", time.Minute, false},
		{"switch-away from an earlier press", 0, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m, calls := pausedEngine(t)
			const ctxURI = "spotify:playlist:abc"
			makeWarm(m, ctxURI)
			m.mu.Lock()
			m.sinkLastPageAt = time.Now().Add(-tc.lastPageAgo)
			m.mu.Unlock()
			first := time.Now()
			m.SwitchedAway(context.Background())
			if tc.pressAfter {
				first = time.Now().Add(time.Millisecond)
			}
			m.ArmRecallCut()
			if err := m.Play(recallintent.WithPressSince(context.Background(), first), ctxURI, PlayOptions{Shuffle: false}); err != nil {
				t.Fatalf("Play: %v", err)
			}
			if got := calls(); sawPath(got, "/player/next") {
				t.Errorf("a pause that is not the press's own must resume, not skip, calls %v", got)
			}
			if m.skipCutArmed() {
				t.Error("a resume must clear the recall cut (no BOS is coming)")
			}
		})
	}
}

// TestPlayColdPathArmsCutBeforePost: a different context (or, below, no sink)
// must keep today's staged cold reload, with the cut armed by the time the
// /player/play POST goes out so the box never re-buffers the old track during
// the load.
func TestPlayColdPathArmsCutBeforePost(t *testing.T) {
	var (
		mu          sync.Mutex
		mgr         *Manager
		sawPlay     bool
		armedAtPost bool
	)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/status" {
			_, _ = w.Write([]byte(`{"username":"u","track":{"uri":"spotify:track:cur","name":"Cur"}}`))
			return
		}
		if r.URL.Path == "/player/play" {
			mu.Lock()
			sawPlay = true
			armedAtPost = mgr.skipCutArmed()
			mu.Unlock()
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()
	m := New("", filepath.Join(t.TempDir(), "cfg"), "", nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	m.apiAddr = strings.TrimPrefix(ts.URL, "http://")
	mu.Lock()
	mgr = m
	mu.Unlock()
	makeWarm(m, "spotify:playlist:OLD") // streaming, but a DIFFERENT context

	if err := m.Play(context.Background(), "spotify:playlist:NEW", PlayOptions{Shuffle: false}); err != nil {
		t.Fatalf("Play: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if !sawPlay {
		t.Fatal("a cross-context recall must take the cold path (/player/play)")
	}
	if !armedAtPost {
		t.Error("the recall cut must be armed before the /player/play POST")
	}
}

// TestPlaySameContextNoSinkTakesColdPath: the warm shortcut requires audio to
// actually be flowing to a box; the same context with no sink attached (box
// detached, engine paused) must still get the full staged reload.
func TestPlaySameContextNoSinkTakesColdPath(t *testing.T) {
	m, calls, cleanup := mockLibrespot(t)
	defer cleanup()
	const ctxURI = "spotify:playlist:abc"
	m.mu.Lock()
	m.lastContext = ctxURI // same context, but no sink
	m.mu.Unlock()

	if err := m.Play(context.Background(), ctxURI, PlayOptions{Shuffle: false}); err != nil {
		t.Fatalf("Play: %v", err)
	}
	if _, ok := bodyForPath(calls(), "/player/play"); !ok {
		t.Fatal("same context with no sink must reload via /player/play")
	}
}

// TestPlayPostFailureDisarmsCut: when the cold path's /player/play fails, no
// track boundary will ever arrive, so the armed cut must be cleared or it
// silently drops whatever is still playing for up to 30s.
func TestPlayPostFailureDisarmsCut(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/status" {
			_, _ = w.Write([]byte(`{"username":"u","track":{"uri":"spotify:track:cur","name":"Cur"}}`))
			return
		}
		if r.URL.Path == "/player/play" {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()
	m := New("", filepath.Join(t.TempDir(), "cfg"), "", nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	m.apiAddr = strings.TrimPrefix(ts.URL, "http://")

	if err := m.Play(context.Background(), "spotify:playlist:abc", PlayOptions{}); err == nil {
		t.Fatal("Play must surface the /player/play failure")
	}
	if m.skipCutArmed() {
		t.Error("a failed /player/play must disarm the recall cut")
	}
}

// TestPlayAccountAbortDisarmsCut: PlayAccount bailing out before /player/play
// (no live session, no credential) is the other no-BOS exit and must disarm
// the cut the recall entry point armed.
func TestPlayAccountAbortDisarmsCut(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "cfg")
	if err := os.MkdirAll(cfg, 0o755); err != nil {
		t.Fatal(err)
	}
	m := New("", cfg, "", nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	m.apiAddr = "127.0.0.1:0" // nothing listening: no live session
	m.ArmRecallCut()

	err := m.PlayAccount(context.Background(), "spotify:playlist:abc", "", PlayOptions{})
	if !errors.Is(err, ErrNoSpotifySession) {
		t.Fatalf("PlayAccount = %v, want ErrNoSpotifySession", err)
	}
	if m.skipCutArmed() {
		t.Error("an aborted recall must disarm the recall cut (no BOS is coming)")
	}
}

// TestPlayAccountWarmStatusProbeBudget: the warm recall preamble must stay
// cheap. The old shape probed /status three times, each a potential 5s
// timeout on a slow engine. Two are legitimate now: the session check, and
// the proof that the engine still HOLDS a track before the fast path is
// taken (a transferred-away session leaves it logged in with an empty queue,
// where the fast path produces silence).
func TestPlayAccountWarmStatusProbeBudget(t *testing.T) {
	var (
		mu          sync.Mutex
		statusCount int
	)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/status" {
			mu.Lock()
			statusCount++
			mu.Unlock()
			_, _ = w.Write([]byte(`{"username":"u","track":{"uri":"spotify:track:cur","name":"Cur"}}`))
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()
	m := New("", filepath.Join(t.TempDir(), "cfg"), "", nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	m.apiAddr = strings.TrimPrefix(ts.URL, "http://")
	const ctxURI = "spotify:playlist:abc"
	makeWarm(m, ctxURI)

	if err := m.PlayAccount(context.Background(), ctxURI, "", PlayOptions{Shuffle: true}); err != nil {
		t.Fatalf("PlayAccount: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if statusCount != 2 {
		t.Errorf("warm PlayAccount made %d /status probes, want exactly 2 (session + queue proof)", statusCount)
	}
}

// A warm re-press must NOT take the fast path when the engine holds no track:
// Spotify can transfer the session away mid-session, leaving the engine
// logged in with an empty queue where shuffle/next/resume do nothing and the
// box sits on a byte-less stream until it dies with 3101 (live 2026-08-21,
// three silent presses in a row).
func TestWarmRecallFallsBackWhenTheEngineHoldsNoTrack(t *testing.T) {
	var (
		mu    sync.Mutex
		paths []string
	)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.Path)
		mu.Unlock()
		if r.URL.Path == "/status" {
			// Logged in, but no track: the transferred-away shape.
			_, _ = w.Write([]byte(`{"username":"u"}`))
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()
	m := New("", filepath.Join(t.TempDir(), "cfg"), "", nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	m.apiAddr = strings.TrimPrefix(ts.URL, "http://")
	const ctxURI = "spotify:playlist:abc"
	makeWarm(m, ctxURI)

	if err := m.Play(context.Background(), ctxURI, PlayOptions{Shuffle: true}); err != nil {
		t.Fatalf("Play: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	sawPlay := false
	for _, p := range paths {
		if p == "/player/play" {
			sawPlay = true
		}
	}
	if !sawPlay {
		t.Errorf("an engine without a track must get the full recall (a /player/play), got %v", paths)
	}
}

// TestRecallCutWindowAndStaleSnapshot covers the mechanics behind the recall
// cut: the 30s arm that only ever extends, and the boundary-time snapshot of
// how much stale (non-header) audio the attachment received, which gates the
// recall re-push (~0 = the cut kept the box clean, no push needed).
func TestRecallCutWindowAndStaleSnapshot(t *testing.T) {
	m := New("", filepath.Join(t.TempDir(), "cfg"), "", nil, slog.New(slog.NewTextHandler(io.Discard, nil)))

	// A skip's 15s window is extended to the recall's 30s...
	m.NoteSkip()
	m.ArmRecallCut()
	m.mu.Lock()
	until := m.skipCutUntil
	m.mu.Unlock()
	if time.Until(until) < 29*time.Second {
		t.Errorf("ArmRecallCut after NoteSkip left %v, want ~30s", time.Until(until))
	}
	// ...and a re-arm never SHRINKS a longer window.
	m.mu.Lock()
	m.skipCutUntil = time.Now().Add(40 * time.Second)
	m.mu.Unlock()
	m.ArmRecallCut()
	m.mu.Lock()
	until = m.skipCutUntil
	m.mu.Unlock()
	if time.Until(until) < 39*time.Second {
		t.Errorf("ArmRecallCut shrank an armed window to %v", time.Until(until))
	}

	// Boundary snapshot: sink bytes minus the header pages, in KB.
	m.mu.Lock()
	m.headerPages = make([]byte, 4096)
	m.sinkBytes = 300*1024 + 4096
	m.mu.Unlock()
	m.noteSkipBoundary()
	if got := m.LastBoundaryStaleKB(); got != 300 {
		t.Errorf("LastBoundaryStaleKB = %d, want 300 (headers subtracted)", got)
	}
	if m.LastSkipBoundary().IsZero() {
		t.Error("noteSkipBoundary must stamp the boundary time")
	}

	// Clamped at zero when only header bytes (or nothing) flowed.
	m.mu.Lock()
	m.sinkBytes = 1024 // less than the header pages
	m.mu.Unlock()
	m.noteSkipBoundary()
	if got := m.LastBoundaryStaleKB(); got != 0 {
		t.Errorf("LastBoundaryStaleKB = %d, want 0 (never negative)", got)
	}
}

// STR's own recall after a skip (webui spotifyRecoverAfterSkip) keeps the
// track the listener just chose: no next, no reshuffle, for a shuffle preset
// and a resume preset alike (Jens' ST30, 2026-11-21: Back landed two songs on).
func TestPlayWarmRecoveryRecallKeepsTheTrack(t *testing.T) {
	for _, shuffle := range []bool{true, false} {
		m, calls, cleanup := mockLibrespot(t)
		const ctxURI = "spotify:playlist:abc"
		makeWarm(m, ctxURI)
		m.ArmRecallCut()
		if err := m.Play(recallintent.WithKeepTrack(context.Background()), ctxURI, PlayOptions{Shuffle: shuffle}); err != nil {
			t.Fatalf("Play: %v", err)
		}
		for _, p := range pathsOf(calls()) {
			if p == "/player/next" || p == "/player/shuffle_context" || p == "/player/play" {
				t.Errorf("shuffle=%v: a recovery recall called %s (calls %v)", shuffle, p, pathsOf(calls()))
			}
		}
		if m.skipCutArmed() {
			t.Errorf("shuffle=%v: no track boundary is coming, the cut must be cleared", shuffle)
		}
		cleanup()
	}
}

// An engine still fetching the song skipped to names no track. STR's recovery
// after that skip keeps the song: the full recall it took instead started the
// playlist on another one (Portable, 2027-01-01, a fetch of 4 s). An engine
// whose session Spotify moved away, or whose load failed, names no track either,
// and does need it.
func TestRecoveryRecallKeepsASongStillBeingFetched(t *testing.T) {
	for name, c := range map[string]struct{ movedAway, failed, lands, full bool }{
		"fetching":                    {},
		"landed between the readings": {lands: true},
		"session moved away":          {movedAway: true, full: true},
		"load failed":                 {failed: true, full: true},
	} {
		t.Run(name, func(t *testing.T) {
			var played, landed atomic.Bool
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.URL.Path == "/player/play":
					played.Store(true)
				case r.URL.Path == "/status" && (landed.Load() || played.Load()):
					_, _ = w.Write([]byte(`{"username":"u","paused":false,"track":{"uri":"spotify:track:n","name":"N"}}`))
				case r.URL.Path == "/status":
					_, _ = w.Write([]byte(`{"username":"u","paused":false,"buffering":true}`))
					landed.Store(c.lands)
				}
			}))
			defer ts.Close()
			m := New("", filepath.Join(t.TempDir(), "cfg"), "", nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
			m.apiAddr = strings.TrimPrefix(ts.URL, "http://")
			const ctxURI = "spotify:playlist:abc"
			makeWarm(m, ctxURI)
			if c.movedAway {
				m.mu.Lock()
				m.lastTransferAwayAt = time.Now()
				m.mu.Unlock()
			}
			if c.failed {
				m.noteLibrespotLine(`level=error msg="failed advancing to next track"`)
			}
			m.NoteSkip()
			if err := m.Play(recallintent.WithKeepTrack(context.Background()), ctxURI, PlayOptions{Shuffle: true}); err != nil {
				t.Fatalf("Play: %v", err)
			}
			if played.Load() != c.full {
				t.Errorf("full recall = %v, want %v", played.Load(), c.full)
			}
			if name == "fetching" && !m.skipCutArmed() {
				t.Error("the song's boundary is still coming, the skip's cut must stay armed")
			}
			landed.Store(true) // lets the background check end
		})
	}
}
