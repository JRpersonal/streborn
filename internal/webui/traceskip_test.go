package webui

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/boxurl"
	"github.com/JRpersonal/streborn/internal/upnp"
)

// tracePressAsync runs one traced press with a short wait and reports whether
// it skipped by itself.
func tracePressAsync(st *traceSkipState, at time.Time) <-chan bool {
	out := make(chan bool, 1)
	go func() { out <- st.tracePress(at, 150*time.Millisecond) }()
	return out
}

// The live double press of Back on the ST30 (2026-11-21): the first press
// brought a frame and a trace line, the second only a trace line, because the
// speaker was tearing its stream down. The first press must not skip twice,
// the second must skip once, whatever order the first press's reports come in.
func TestTraceSkipTakesTheSecondPressOfADoublePress(t *testing.T) {
	t0 := time.Now()
	for name, frameFirst := range map[string]bool{"frame first": true, "trace first": false} {
		var st traceSkipState
		var first <-chan bool
		if frameFirst {
			st.noteFrame(t0)
			first = tracePressAsync(&st, t0.Add(300*time.Millisecond))
		} else {
			first = tracePressAsync(&st, t0)
			time.Sleep(20 * time.Millisecond)
			st.noteFrame(t0.Add(60 * time.Millisecond))
		}
		if <-first {
			t.Errorf("%s: the first press skipped from the trace as well as from its frame", name)
		}
		if !<-tracePressAsync(&st, t0.Add(800*time.Millisecond)) {
			t.Errorf("%s: the second press, which had no frame, did not skip", name)
		}
	}
}

// A frame from long before is not this press's frame.
func TestTraceSkipIgnoresAnOldFrame(t *testing.T) {
	var st traceSkipState
	t0 := time.Now()
	st.noteFrame(t0)
	if !<-tracePressAsync(&st, t0.Add(3*time.Second)) {
		t.Fatal("a press three seconds after an unpaired frame was taken for that frame's press")
	}
}

type traceSkipRig struct {
	s     *Server
	mu    sync.Mutex
	skips []bool
	steps []int
}

func (r *traceSkipRig) skipCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.skips)
}

func newTraceSkipRig(t *testing.T, lastPlay, source, location string, follower bool) *traceSkipRig {
	t.Helper()
	r := &traceSkipRig{}
	s, _ := newRadioStepServer(t, 0, source, location)
	s.spotifySkip = func(_ context.Context, forward bool) error {
		r.mu.Lock()
		r.skips = append(r.skips, forward)
		r.mu.Unlock()
		return nil
	}
	s.radioStepPlayFn = func(_ context.Context, slot int) error {
		r.mu.Lock()
		r.steps = append(r.steps, slot)
		r.mu.Unlock()
		return nil
	}
	s.traceSkipWait = 100 * time.Millisecond
	s.groupFollowerFn = func() (bool, string) { return follower, "" }
	if lastPlay != "" {
		s.play.record(&lastPlayInfo{boxURL: lastPlay})
	}
	r.s = s
	return r
}

func waitSkips(t *testing.T, r *traceSkipRig, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && r.skipCount() < want {
		time.Sleep(10 * time.Millisecond)
	}
	// Give a wrong extra skip the chance to show up.
	time.Sleep(150 * time.Millisecond)
	if got := r.skipCount(); got != want {
		t.Fatalf("engine skipped %d times, want %d", got, want)
	}
}

// A traced Back on a Spotify key with no frame of its own skips the engine.
func TestRemoteTrackKeySkipsSpotifyWhenTheFrameMissedThePress(t *testing.T) {
	r := newTraceSkipRig(t, boxurl.SpotifySlot(2), "INVALID_SOURCE", "", false)
	r.s.RemoteTrackKey(false)
	waitSkips(t, r, 1)
}

// The frame and the trace line of one press skip once.
func TestRemoteTrackKeyAndFrameOfOnePressSkipOnce(t *testing.T) {
	r := newTraceSkipRig(t, boxurl.SpotifySlot(2), "UPNP", boxurl.SpotifySlot(2), false)
	if src, err := r.s.HardwareSkip(context.Background(), false); err != nil || src != "spotify-skip" {
		t.Fatalf("HardwareSkip = %q, %v", src, err)
	}
	r.s.RemoteTrackKey(false)
	waitSkips(t, r, 1)
}

// A press on a source the speaker plays itself is not STR's to skip.
func TestRemoteTrackKeyLeavesOtherSourcesAlone(t *testing.T) {
	for name, c := range map[string]struct{ lastPlay, source, location string }{
		"bluetooth":       {boxurl.SpotifySlot(2), "BLUETOOTH", ""},
		"another stream":  {boxurl.SpotifySlot(2), "UPNP", "http://other.example/x.mp3"},
		"nothing of STRs": {"", "INVALID_SOURCE", ""},
	} {
		r := newTraceSkipRig(t, c.lastPlay, c.source, c.location, false)
		r.s.RemoteTrackKey(true)
		if got := r.skipCount(); got != 0 {
			t.Errorf("%s: skipped %d times", name, got)
		}
	}
}

// The kitchen ST10 following the ST30 read the ST30's Back as a radio step
// from the station it played before it joined, and its recall put the whole
// group on that station. A follower leaves Next and Previous to its main
// speaker, from either signal.
func TestGroupFollowerLeavesRemoteTrackKeysToItsMainSpeaker(t *testing.T) {
	r := newTraceSkipRig(t, boxurl.StreamSlot(1), "INVALID_SOURCE", "", true)
	r.s.RemoteTrackKey(false)
	if src, _ := r.s.HardwareSkip(context.Background(), false); src != "group-follower" {
		t.Errorf("HardwareSkip on a follower answered %q", src)
	}
	time.Sleep(200 * time.Millisecond)
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.steps) != 0 || len(r.skips) != 0 {
		t.Fatalf("a follower acted on the remote: steps %v, skips %v", r.steps, r.skips)
	}
	// The same speaker standing alone steps as before.
	alone := newTraceSkipRig(t, boxurl.StreamSlot(1), "INVALID_SOURCE", "", false)
	alone.s.RemoteTrackKey(false)
	alone.mu.Lock()
	defer alone.mu.Unlock()
	if len(alone.steps) != 1 {
		t.Fatalf("a speaker on its own did not step: %v", alone.steps)
	}
}

// The check that a skip left the speaker playing stands down once a newer
// press came in: on the ST30 the check of a Next fired one second into the
// Back that followed it, read the Back's teardown as "not playing", and its
// recall moved the playlist on (2026-11-21).
func TestSkipRecoveryStandsDownForANewerSkip(t *testing.T) {
	var buf syncBuffer
	s := &Server{
		logger:           slog.New(slog.NewTextHandler(&buf, nil)),
		renderer:         &upnp.Renderer{},
		boxNowReadFn:     scriptNowPlaying("INVALID_SOURCE", "", ""),
		skipRecoverWaits: [2]time.Duration{50 * time.Millisecond, 50 * time.Millisecond},
	}
	s.play.record(&lastPlayInfo{boxURL: boxurl.SpotifySlot(2)})
	s.spotifyRecoverAfterSkip(s.skipOriginNow())
	s.spotifySkipSeq.Add(1) // the newer press
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !strings.Contains(buf.String(), "a newer skip came in") {
		time.Sleep(10 * time.Millisecond)
	}
	if got := buf.String(); !strings.Contains(got, "a newer skip came in") || strings.Contains(got, "clean slot recall") {
		t.Fatalf("the recovery did not stand down for the newer skip:\n%s", got)
	}
}

// A speaker switched off after a skip stays off. A skip never puts a speaker
// into standby, so the recovery's "not playing" must not read standby as a
// stalled skip: its recall woke the Portable and played on (2026-12-01,
// Next at 11:51:36, standby at 11:51:44, woken again at 11:51:49).
func TestSkipRecoveryLeavesASpeakerInStandbyOff(t *testing.T) {
	var buf syncBuffer
	s := &Server{
		logger:           slog.New(slog.NewTextHandler(&buf, nil)),
		renderer:         &upnp.Renderer{},
		boxNowReadFn:     scriptNowPlaying("STANDBY", "", ""),
		skipRecoverWaits: [2]time.Duration{20 * time.Millisecond, 20 * time.Millisecond},
	}
	s.play.record(&lastPlayInfo{boxURL: boxurl.SpotifySlot(2)})
	s.spotifyRecoverAfterSkip(s.skipOriginNow())
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !strings.Contains(buf.String(), "leaving it off") {
		time.Sleep(10 * time.Millisecond)
	}
	if got := buf.String(); !strings.Contains(got, "leaving it off") || strings.Contains(got, "clean slot recall") {
		t.Fatalf("the recovery did not leave the switched-off speaker alone:\n%s", got)
	}
}

// A stop made after the skip, before the recovery looks, holds.
func TestSkipRecoveryStandsDownForAStopSinceTheSkip(t *testing.T) {
	var buf syncBuffer
	s := &Server{
		logger:           slog.New(slog.NewTextHandler(&buf, nil)),
		renderer:         &upnp.Renderer{},
		boxNowReadFn:     scriptNowPlaying("INVALID_SOURCE", "", ""),
		skipRecoverWaits: [2]time.Duration{20 * time.Millisecond, 20 * time.Millisecond},
	}
	s.play.record(&lastPlayInfo{boxURL: boxurl.SpotifySlot(2)})
	s.spotifyRecoverAfterSkip(s.skipOriginNow())
	s.NoteUserStop()
	time.Sleep(300 * time.Millisecond)
	if got := buf.String(); strings.Contains(got, "clean slot recall") {
		t.Fatalf("the recovery recalled over a stop made after the skip:\n%s", got)
	}
}

// A skip made while STR's pause stands keeps the speaker paused: the
// recovery's "not playing" is the pause, and its recall started the music
// again and cost the new song its start (Portable, 2026-12-04: Next six
// seconds after a pause, the song came back 70 s in).
func TestSkipRecoveryLeavesASpeakerSTRPausedAlone(t *testing.T) {
	var buf syncBuffer
	s := &Server{
		logger:             slog.New(slog.NewTextHandler(&buf, nil)),
		renderer:           &upnp.Renderer{},
		boxNowReadFn:       scriptNowPlaying("UPNP", "PAUSE_STATE", boxurl.SpotifySlot(2)),
		skipRecoverWaits:   [2]time.Duration{20 * time.Millisecond, 20 * time.Millisecond},
		spotifyPauseStands: func() bool { return true },
	}
	s.play.record(&lastPlayInfo{boxURL: boxurl.SpotifySlot(2)})
	s.spotifyRecoverAfterSkip(s.skipOriginNow())
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !strings.Contains(buf.String(), "leaving it paused") {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	if got := buf.String(); !strings.Contains(got, "leaving it paused") || strings.Contains(got, "clean slot recall") {
		t.Fatalf("the recovery did not leave the speaker STR paused alone:\n%s", got)
	}
}

// A key pressed right after Next owns the speaker: the recovery of that Next
// recalled the key that had played before over it (Portable, 2026-12-27). A
// press counts from its arrival, also before its play is on record.
func TestSkipRecoveryStandsDownForAKeyPressedMeanwhile(t *testing.T) {
	for name, press := range map[string]func(*Server){
		"key still starting": func(s *Server) { s.noteSlotPress() },
		"new play on record": func(s *Server) { s.setLastPlay(boxurl.SpotifySlot(5), "five", "", "") },
	} {
		for _, before := range []bool{true, false} {
			var buf syncBuffer
			s := &Server{
				logger:           slog.New(slog.NewTextHandler(&buf, nil)),
				renderer:         &upnp.Renderer{},
				boxNowReadFn:     scriptNowPlaying("INVALID_SOURCE", "", ""),
				skipRecoverWaits: [2]time.Duration{30 * time.Millisecond, 30 * time.Millisecond},
			}
			s.play.record(&lastPlayInfo{boxURL: boxurl.SpotifySlot(4)})
			origin := s.skipOriginNow()
			time.Sleep(20 * time.Millisecond) // the Windows clock is coarse
			if before {
				press(s)
			}
			s.spotifyRecoverAfterSkip(origin)
			if !before {
				press(s)
			}
			time.Sleep(300 * time.Millisecond)
			if got := buf.String(); strings.Contains(got, "clean slot recall") || strings.Contains(got, "no slot to recall") {
				t.Errorf("%s, before the check=%v: the old key was recalled:\n%s", name, before, got)
			}
		}
	}
}

// A skip still queued when a key is pressed must not skip that key's song.
func TestQueuedSkipIsDroppedForAKeyPressedMeanwhile(t *testing.T) {
	var skips atomic.Int32
	entered, release := make(chan struct{}, 2), make(chan struct{})
	s := &Server{
		logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		spotifySkip: func(context.Context, bool) error {
			skips.Add(1)
			entered <- struct{}{}
			<-release
			return nil
		},
	}
	s.enqueueSpotifySkip(spotifySkipReq{forward: true})
	<-entered
	s.enqueueSpotifySkip(spotifySkipReq{forward: true})
	time.Sleep(20 * time.Millisecond)
	s.noteSlotPress()
	close(release)
	time.Sleep(200 * time.Millisecond)
	if got := skips.Load(); got != 1 {
		t.Fatalf("%d skips reached the engine, want only the one from before the key", got)
	}
}

// Next on the remote while a session of the Spotify app plays (discussion
// #1761): the speaker has torn the stream down when the skip gets
// here. The engine skips and the speaker is put back on the stream.
func TestHardwareSkipOnASpotifyAppSessionSkipsAndReattaches(t *testing.T) {
	const appURL = "http://127.0.0.1:8888/spotify/stream.ogg"
	var pushes atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		pushes.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	r := newTraceSkipRig(t, appURL, "INVALID_SOURCE", "", false)
	r.s.renderer = &upnp.Renderer{ControlURL: srv.URL}
	if src, err := r.s.HardwareSkip(context.Background(), true); err != nil || src != "spotify-skip" {
		t.Fatalf("HardwareSkip = %q, %v", src, err)
	}
	waitSkips(t, r, 1)
	r.s.RemoteTrackKey(true) // the key trace's report of the same press
	r.s.RemoteTrackKey(true) // a quick second press, which has no frame
	waitSkips(t, r, 2)
	for end := time.Now().Add(4 * time.Second); pushes.Load() < 2; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("the speaker got %d commands, want SetURI and Play", pushes.Load())
		}
	}

	// Another source or another sender's stream is not the app's session.
	for name, c := range map[string]struct{ source, location string }{
		"bluetooth":      {"BLUETOOTH", ""},
		"another stream": {"UPNP", "http://other.example/x.mp3"},
	} {
		r := newTraceSkipRig(t, appURL, c.source, c.location, false)
		if src, _ := r.s.HardwareSkip(context.Background(), true); src != "queue" {
			t.Errorf("%s: HardwareSkip = %q", name, src)
		}
		r.s.RemoteTrackKey(true)
		r.s.RemoteTrackKey(true)
		if got := r.skipCount(); got != 0 {
			t.Errorf("%s: skipped %d times", name, got)
		}
	}
}

// The re-attach after a remote skip in a session of the Spotify app has no key
// to fall back on: when its push fails, the recovery pushes once more.
func TestAFailedReattachInASpotifyAppSessionIsPushedAgain(t *testing.T) {
	for name, c := range map[string]struct {
		source string
		stop   bool
		want   int32
	}{
		"torn down":      {"INVALID_SOURCE", false, 2},
		"stopped since":  {"INVALID_SOURCE", true, 0},
		"another source": {"BLUETOOTH", false, 0},
	} {
		var pushes atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			pushes.Add(1)
			w.WriteHeader(http.StatusOK)
		}))
		r := newTraceSkipRig(t, "http://127.0.0.1:8888/spotify/stream.ogg", c.source, "", false)
		r.s.renderer = &upnp.Renderer{ControlURL: srv.URL}
		r.s.skipRecoverWaits = [2]time.Duration{20 * time.Millisecond, 20 * time.Millisecond}
		r.s.spotifyRecoverAfterSkip(r.s.skipOriginNow())
		if c.stop {
			r.s.NoteUserStop()
		}
		for end := time.Now().Add(2 * time.Second); pushes.Load() < c.want && time.Now().Before(end); {
			time.Sleep(10 * time.Millisecond)
		}
		time.Sleep(300 * time.Millisecond) // a wrong or a second push shows up
		if got := pushes.Load(); got != c.want {
			t.Errorf("%s: the speaker got %d commands, want %d", name, got, c.want)
		}
		srv.Close()
	}
}

// The recovery's push stays away from a speaker that holds the stream, also
// while it waits for the first audio, and also when the first push only got it
// there while the recovery waited for its turn.
func TestTheSkipRecoveryDoesNotPushOverAnAttachedStream(t *testing.T) {
	for name, late := range map[string]bool{"waiting for a slow engine": false, "attached by a slow first push": true} {
		var pushes, asked atomic.Int32
		var attached atomic.Bool
		attached.Store(!late)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			pushes.Add(1)
			w.WriteHeader(http.StatusOK)
		}))
		r := newTraceSkipRig(t, "http://127.0.0.1:8888/spotify/stream.ogg", "INVALID_SOURCE", "", false)
		r.s.renderer = &upnp.Renderer{ControlURL: srv.URL}
		r.s.skipRecoverWaits = [2]time.Duration{20 * time.Millisecond, 20 * time.Millisecond}
		r.s.spotifyStreaming = func() bool { return false } // no audio yet
		r.s.spotifyLastAttach = func() (time.Time, bool) {
			on := attached.Load()
			asked.Add(1)
			return time.Time{}, on
		}
		r.s.boxCmdMu.Lock() // the first push
		r.s.spotifyRecoverAfterSkip(r.s.skipOriginNow())
		for end := time.Now().Add(2 * time.Second); asked.Load() == 0 && time.Now().Before(end); {
			time.Sleep(5 * time.Millisecond)
		}
		attached.Store(true)
		r.s.boxCmdMu.Unlock()
		time.Sleep(300 * time.Millisecond)
		if asked.Load() == 0 {
			t.Errorf("%s: the recovery never looked", name)
		}
		if got := pushes.Load(); got != 0 {
			t.Errorf("%s: the speaker got %d commands", name, got)
		}
		srv.Close()
	}
}
