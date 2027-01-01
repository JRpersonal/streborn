package webui

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/boxwrites"
)

// guardServer is a speaker that plays its own Bose Spotify until PAUSE.
type guardServer struct {
	mu      sync.Mutex
	pauses  int
	replays []int
	status  string
}

func newGuardServer(t *testing.T) (*Server, *guardServer) {
	t.Helper()
	g := &guardServer{status: "PLAY_STATE"}
	s := &Server{logger: slog.New(slog.NewTextHandler(io.Discard, nil)), boxHost: "192.0.2.10"}
	s.nativePauseKeyFn = func(context.Context) error {
		g.mu.Lock()
		g.pauses++
		g.status = "PAUSE_STATE"
		g.mu.Unlock()
		return nil
	}
	s.quietWakeNowPlayingFn = func(context.Context, string) nowPlayingSnapshot {
		g.mu.Lock()
		defer g.mu.Unlock()
		return nowPlayingSnapshot{Source: nativeSpotifySource, PlayStatus: g.status}
	}
	s.nativeReplayFn = func(_ context.Context, slot int) error {
		g.mu.Lock()
		g.replays = append(g.replays, slot)
		g.mu.Unlock()
		return nil
	}
	return s, g
}

func (g *guardServer) counts() (int, []int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.pauses, append([]int(nil), g.replays...)
}

// SoundTouch 30, 2026-12-05: key 3 switched the speaker to STR's stream and
// the speaker's own Spotify took it back 1.6 s later. STR pauses it and plays
// the key again, once.
func TestBoseSpotifyGrabAfterAKeyIsPausedAndTheKeyPlaysAgain(t *testing.T) {
	t.Parallel()
	s, g := newGuardServer(t)
	s.NoteKeyPress(3)
	s.NoteBoxSourceChanged("UPNP", nativeSpotifySource)
	deadline := time.Now().Add(2 * time.Second)
	for {
		p, r := g.counts()
		if p == 1 && len(r) == 1 {
			if r[0] != 3 {
				t.Fatalf("replayed slot %d, want 3", r[0])
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("pauses %d replays %v, want one of each", p, r)
		}
		time.Sleep(10 * time.Millisecond)
	}
	// A second grab after the same press is left alone: the fix is once.
	s.NoteBoxSourceChanged("UPNP", nativeSpotifySource)
	time.Sleep(100 * time.Millisecond)
	if p, r := g.counts(); p != 1 || len(r) != 1 {
		t.Fatalf("second grab acted again: pauses %d replays %v", p, r)
	}
}

func TestBoseSpotifyGrabRules(t *testing.T) {
	t.Parallel()
	now := time.Now()
	cases := []struct {
		name     string
		keyAgo   time.Duration
		noKey    bool
		from, to string
		want     bool
	}{
		{"grab right after a key", time.Second, false, "UPNP", "SPOTIFY", true},
		{"grab from a station key", 5 * time.Second, false, "LOCAL_INTERNET_RADIO", "SPOTIFY", true},
		{"no key pressed", 0, true, "UPNP", "SPOTIFY", false},
		{"long after the key, somebody's choice", nativeRegrabWindow + time.Second, false, "UPNP", "SPOTIFY", false},
		{"the Bose Spotify waking the speaker", time.Second, false, "STANDBY", "SPOTIFY", false},
		{"the key leaving the Bose Spotify", time.Second, false, "SPOTIFY", "UPNP", false},
	}
	for _, c := range cases {
		g := &nativeSpotifyGuard{}
		if !c.noKey {
			g.keyAt, g.slot = now.Add(-c.keyAgo), 3
		}
		if _, got := g.nativeRegrabOf(c.from, c.to, now); got != c.want {
			t.Errorf("%s: grab %v, want %v", c.name, got, c.want)
		}
	}
}

// A play STR starts on a speaker that plays its own Bose Spotify pauses it
// first; any other source is not touched.
func TestPlayPausesTheBoseSpotifyFirst(t *testing.T) {
	t.Parallel()
	s, g := newGuardServer(t)
	s.pauseNativeSpotifyFirst(context.Background(), nowPlayingSnapshot{Source: "LOCAL_INTERNET_RADIO"})
	if p, _ := g.counts(); p != 0 {
		t.Fatalf("paused a radio station")
	}
	s.pauseNativeSpotifyFirst(context.Background(), nowPlayingSnapshot{Source: nativeSpotifySource})
	if p, _ := g.counts(); p != 1 {
		t.Fatalf("pauses %d, want 1", p)
	}
}

// A frame handled late is still the echo of STR's own command when it came in
// right after it, and a person's key when it came in later. The press itself
// counts from when it is handled: the play it starts comes after that.
func TestALateKeyFrameIsReadByItsArrival(t *testing.T) {
	boxwrites.NoteSlot("presetkey", 5)
	sent := time.Now()
	for _, tc := range []struct {
		arrived time.Duration
		played  bool
	}{
		{300 * time.Millisecond, false},
		{5 * time.Second, true},
		{-5 * time.Second, true},
	} {
		s := &Server{}
		s.NoteKeyPressAt(5, sent.Add(tc.arrived))
		time.Sleep(20 * time.Millisecond)
		s.standbyStop.noteUserPlay()
		if got := s.keyPlayedSince(sent.Add(-time.Second)); got != tc.played {
			t.Errorf("arrived %v after the command: read as a person's key = %v, want %v", tc.arrived, got, tc.played)
		}
	}
}
