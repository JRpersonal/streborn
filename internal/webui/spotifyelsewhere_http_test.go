package webui

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSpotifyElsewhereAnswers(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		e    SpotifyElsewhere
		want string
	}{
		{"phone", SpotifyElsewhere{Known: true, Playing: true, DeviceType: "smartphone", STRSpeakerKnown: true},
			`{"deviceType":"smartphone","known":true,"ok":true,"playing":true,"strSpeaker":false}`},
		{"a speaker that may be ours", SpotifyElsewhere{Known: true, Playing: true, DeviceType: "speaker"},
			`{"deviceType":"speaker","known":true,"ok":true,"playing":true}`},
		{"nothing", SpotifyElsewhere{Known: true, STRSpeakerKnown: true}, `{"known":true,"ok":true,"playing":false}`},
		{"unknown", SpotifyElsewhere{Why: "engine-has-no-cluster"}, `{"known":false,"ok":true,"why":"engine-has-no-cluster"}`},
	}
	ask := func(s *Server, method, from string) (int, string) {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(method, "/api/spotify/elsewhere", nil)
		r.RemoteAddr = from
		s.handleSpotifyElsewhere(w, r)
		return w.Code, strings.TrimSpace(w.Body.String())
	}
	for _, c := range cases {
		s := &Server{spotifyElsewhere: func(context.Context) SpotifyElsewhere { return c.e }}
		if code, body := ask(s, http.MethodGet, "127.0.0.1:1234"); code != http.StatusOK || body != c.want {
			t.Errorf("%s: %d %s, want %s", c.name, code, body, c.want)
		}
	}
	asked := &Server{spotifyElsewhere: func(context.Context) SpotifyElsewhere {
		t.Error("asked for a refused request")
		return SpotifyElsewhere{}
	}}
	if code, _ := ask(asked, http.MethodGet, "203.0.113.5:1234"); code != http.StatusForbidden {
		t.Errorf("from outside the LAN: %d, want 403", code)
	}
	if code, _ := ask(asked, http.MethodPost, "127.0.0.1:1234"); code != http.StatusMethodNotAllowed {
		t.Errorf("POST: %d, want 405", code)
	}
	if code, body := ask(&Server{}, http.MethodGet, "127.0.0.1:1234"); code != http.StatusConflict || !strings.Contains(body, "no-engine") {
		t.Errorf("without the engine: %d %s, want 409 no-engine", code, body)
	}
}

// GET /api/spotify/play says what a start did about an account that was playing
// on another device, in the words of the key note.
func TestSpotifyPlayAPISaysWhatWasDoneAboutABusyAccount(t *testing.T) {
	cases := []struct {
		name  string
		setup func(s *Server)
		want  map[string]any
	}{
		{"another account played", func(s *Server) {
			s.spotifyKeyAccountBusySince = func(time.Time) (string, string, bool) { return "Alex", "Sam", true }
		}, map[string]any{"note": KeyOutcomeAccountBusyPlayedOther, "account": "Alex", "playsAs": "Sam"}},
		{"the account was taken", func(s *Server) {
			s.spotifyAccountTakenOverSince = func(time.Time) (string, bool) { return "own-list", true }
		}, map[string]any{"note": "account-busy-taken-over", "noteWhy": "own-list"}},
		{"nothing played elsewhere", func(s *Server) {
			s.spotifyKeyAccountBusySince = func(time.Time) (string, string, bool) { return "", "", false }
			s.spotifyAccountTakenOverSince = func(time.Time) (string, bool) { return "", false }
		}, map[string]any{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, _, _ := newSpotifyAPIServer(t)
			c.setup(s)
			if code, out := postSpotifyPlay(t, s, `{"uri":"`+testPlaylistURI+`"}`); code != http.StatusOK {
				t.Fatalf("answer %d %v", code, out)
			}
			st := spotifyPlayState(t, s, "started")
			for _, k := range []string{"note", "noteWhy", "account", "playsAs"} {
				if st[k] != c.want[k] {
					t.Errorf("%s = %v, want %v (%v)", k, st[k], c.want[k], st)
				}
			}
		})
	}
}

type supersededStart struct{}

func (supersededStart) Error() string         { return "something newer was asked for" }
func (supersededStart) StartSuperseded() bool { return true }

// A start the engine side ended for something newer is neither a failure nor
// repeated, and carries no note.
func TestSpotifyPlayAPISupersededStartIsNoFailure(t *testing.T) {
	s, _, calls := newSpotifyAPIServer(t, supersededStart{})
	s.spotifyKeyAccountBusySince = func(time.Time) (string, string, bool) { return "Alex", "Sam", true }
	if code, out := postSpotifyPlay(t, s, `{"uri":"`+testPlaylistURI+`"}`); code != http.StatusOK {
		t.Fatalf("answer %d %v", code, out)
	}
	if st := spotifyPlayState(t, s, "superseded"); st["state"] != "superseded" || st["note"] != nil || st["code"] != nil {
		t.Fatalf("GET answered %v", st)
	}
	if n := len(calls); n != 1 {
		t.Fatalf("%d plays, want the one", n)
	}
}

// Something else was played while a cold engine started: the playlist is not
// loaded over it any more.
func TestSpotifyStartStandsDownAfterAColdEngine(t *testing.T) {
	s, _, calls := newSpotifyAPIServer(t)
	ready := make(chan struct{})
	s.spotifyReady = func() bool {
		select {
		case <-ready:
			return true
		default:
			return false
		}
	}
	if code, out := postSpotifyPlay(t, s, `{"uri":"`+testPlaylistURI+`"}`); code != http.StatusOK {
		t.Fatalf("answer %d %v", code, out)
	}
	s.setLastPlay("http://127.0.0.1:8888/stream/3", "Radio", "", "audio/mpeg")
	close(ready)
	if st := spotifyPlayState(t, s, "superseded"); st["state"] != "superseded" {
		t.Fatalf("GET answered %v", st)
	}
	if n := len(calls); n != 0 {
		t.Fatalf("%d plays, want none", n)
	}
}
