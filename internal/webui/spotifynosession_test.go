package webui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/presets"
	"github.com/JRpersonal/streborn/internal/spotify"
	"github.com/JRpersonal/streborn/internal/upnp"
)

// webui recognises the spotify package's no-session error by its text; this
// pins the two together so a rewording on one side fails here.
func TestNoSpotifySessionIsRecognised(t *testing.T) {
	if !isNoSpotifySession(spotify.ErrNoSpotifySession) {
		t.Fatal("spotify.ErrNoSpotifySession is not recognised")
	}
	if !isNoSpotifySession(fmt.Errorf("recall: %w", spotify.ErrNoSpotifySession)) {
		t.Fatal("a wrapped ErrNoSpotifySession is not recognised")
	}
	if isNoSpotifySession(errors.New("spotify: audio key denied")) || isNoSpotifySession(nil) {
		t.Fatal("an unrelated error was taken for a missing login")
	}
}

// #2300: a speaker that has a login but could not reach Spotify in time was
// told to pick the speaker in the Spotify app. The two errors must be told
// apart by their text, in both directions.
func TestSpotifyNotReachableIsToldApartFromNoLogin(t *testing.T) {
	if !isSpotifyNotReachable(spotify.ErrSpotifyNotReachable) {
		t.Fatal("spotify.ErrSpotifyNotReachable is not recognised")
	}
	if !isSpotifyNotReachable(fmt.Errorf("recall: %w", spotify.ErrSpotifyNotReachable)) {
		t.Fatal("a wrapped ErrSpotifyNotReachable is not recognised")
	}
	if isNoSpotifySession(spotify.ErrSpotifyNotReachable) {
		t.Fatal("not reachable was taken for a missing login")
	}
	if isSpotifyNotReachable(spotify.ErrNoSpotifySession) || isSpotifyNotReachable(nil) {
		t.Fatal("a missing login was taken for not reachable")
	}
}

// sessionlessServer is a Server whose renderer counts UPnP Stops.
func sessionlessServer(t *testing.T) (*Server, *atomic.Int64) {
	t.Helper()
	var stops atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.Header.Get("SOAPACTION"), "#Stop") {
			stops.Add(1)
		}
		_, _ = w.Write([]byte(`<?xml version="1.0"?><s:Envelope><s:Body/></s:Envelope>`))
	}))
	t.Cleanup(srv.Close)
	s := &Server{
		logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
		renderer: &upnp.Renderer{ControlURL: srv.URL, Client: srv.Client()},
	}
	return s, &stops
}

// A recall giving up without a session stops the speaker, unless a newer
// press has already ARRIVED: in #2300 the give-up ran 100 ms after the second
// press came in, before that press had moved the recall generation, and
// stopped the speaker under it.
func TestSessionlessRecallLeavesANewerPressAlone(t *testing.T) {
	cases := []struct {
		name      string
		newer     func(s *Server)
		wantStops int64
	}{
		{name: "nothing newer: stopped", newer: func(*Server) {}, wantStops: 1},
		{name: "an app press arrived", newer: func(s *Server) { s.noteSlotPress() }, wantStops: 0},
		{name: "a hardware press asked for a play", newer: func(s *Server) { s.NoteUserPlay() }, wantStops: 0},
		{name: "a newer play moved the generation", newer: func(s *Server) { s.play.recallGen++ }, wantStops: 0},
	}
	for _, c := range cases {
		for _, notReachable := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/notReachable=%v", c.name, notReachable), func(t *testing.T) {
				s, stops := sessionlessServer(t)
				const gen = 3
				s.play.recallGen = gen
				// The recall's own press and play stamps come before its start.
				s.noteSlotPress()
				s.NoteUserPlay()
				time.Sleep(2 * time.Millisecond)
				started := time.Now()
				time.Sleep(2 * time.Millisecond)
				c.newer(s)
				s.abandonSessionlessRecall(gen, started, 8, notReachable)
				if got := stops.Load(); got != c.wantStops {
					t.Fatalf("UPnP Stops = %d, want %d", got, c.wantStops)
				}
			})
		}
	}
}

// The recall's own stamps never stand it down.
func TestSessionlessStandDownIgnoresTheRecallsOwnPress(t *testing.T) {
	s, _ := sessionlessServer(t)
	s.noteSlotPress()
	s.NoteUserPlay()
	time.Sleep(2 * time.Millisecond)
	started := time.Now()
	if reason := s.sessionlessStandDownReason(0, started); reason != "" {
		t.Fatalf("stood down for its own press: %q", reason)
	}
	if s.SlotPressSince(started) {
		t.Fatal("SlotPressSince counted a press from before the moment asked about")
	}
	time.Sleep(2 * time.Millisecond)
	s.noteSlotPress()
	if !s.SlotPressSince(started) {
		t.Fatal("SlotPressSince missed a press after the moment asked about")
	}
}

// #2300 on the app path (Home Assistant pressed the key): a play that finds a
// login but no session in time is tried once more, and only a second failure
// ends the recall with a Stop. A missing login is not retried.
func TestSpotifyRecallRetriesOnceWhenNotReachable(t *testing.T) {
	cases := []struct {
		name      string
		results   []error
		wantCalls int32
		wantStop  bool
	}{
		{"reachable on the second go", []error{spotify.ErrSpotifyNotReachable, nil}, 2, false},
		{"still not reachable", []error{spotify.ErrSpotifyNotReachable, spotify.ErrSpotifyNotReachable}, 2, true},
		{"no login: no retry", []error{spotify.ErrNoSpotifySession}, 1, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, rec := newPlayTestServer(t)
			if err := s.presets.SetSlot(presets.Preset{
				Slot: 8, Name: "My List", Type: "spotify", URI: "spotify:playlist:37i9dQZF1DWX7rdRjO",
			}); err != nil {
				t.Fatalf("SetSlot: %v", err)
			}
			var calls atomic.Int32
			done := make(chan struct{})
			s.spotifyPlay = func(ctx context.Context, uri, account string, shuffle, repeat bool) error {
				n := int(calls.Add(1))
				if n == len(c.results) {
					defer close(done)
				}
				if n > len(c.results) {
					return nil // a verify re-play after the success
				}
				return c.results[n-1]
			}
			s.spotifyCanRecall = func(context.Context) bool { return true }
			w := httptest.NewRecorder()
			s.handlePlaySlot(w, httptest.NewRequest(http.MethodPost, "/api/play/8", nil))
			if w.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
			}
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatalf("the background play ran %d times, want %d", calls.Load(), c.wantCalls)
			}
			// Let the abandon run.
			deadline := time.Now().Add(2 * time.Second)
			for c.wantStop && !rec.has("Stop") && time.Now().Before(deadline) {
				time.Sleep(10 * time.Millisecond)
			}
			if got := calls.Load(); got != c.wantCalls {
				t.Fatalf("plays = %d, want %d", got, c.wantCalls)
			}
			if rec.has("Stop") != c.wantStop {
				t.Fatalf("Stop sent = %v, want %v (actions %v)", rec.has("Stop"), c.wantStop, rec.list())
			}
		})
	}
}
