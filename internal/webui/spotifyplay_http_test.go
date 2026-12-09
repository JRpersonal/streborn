package webui

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/boxurl"
	"github.com/JRpersonal/streborn/internal/presets"
	"github.com/JRpersonal/streborn/internal/spotify"
	"github.com/JRpersonal/streborn/internal/upnp"
)

const testPlaylistURI = "spotify:playlist:37i9dQZF1DXcBWIGoYBM5M"

func TestSpotifyContextKindTakesOnlyStableContexts(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in, uri, kind string
	}{
		{testPlaylistURI, testPlaylistURI, "playlist"},
		{"  spotify:album:4aawyAB9vmqN3uQ7FjRGTy ", "spotify:album:4aawyAB9vmqN3uQ7FjRGTy", "album"},
		{"spotify:artist:0OdUWJ0sBjDrqHygGUXeCF", "spotify:artist:0OdUWJ0sBjDrqHygGUXeCF", "artist"},
		{"spotify:user:some.user_1:playlist:37i9dQZF1DXcBWIGoYBM5M", "spotify:user:some.user_1:playlist:37i9dQZF1DXcBWIGoYBM5M", "playlist"},
		// An ephemeral station wrapper is taken off, as for a key.
		{"spotify:station:playlist:37i9dQZF1DXcBWIGoYBM5M", testPlaylistURI, "playlist"},
		{"spotify:track:4uLU6hMCjMI75M1A2tKUQC", "", ""},
		{"spotify:episode:4uLU6hMCjMI75M1A2tKUQC", "", ""},
		{"spotify:collection", "", ""},
		{"spotify:playlist:short", "", ""},
		{"spotify:playlist:37i9dQZF1DXcBWIGoYBM5M:extra", "", ""},
		{"https://open.spotify.com/playlist/37i9dQZF1DXcBWIGoYBM5M", "", ""},
		{"http://127.0.0.1:8888/spotify/stream.ogg", "", ""},
		{"", "", ""},
	}
	for _, c := range cases {
		uri, kind, ok := spotifyContextKind(c.in)
		if ok != (c.uri != "") || uri != c.uri || kind != c.kind {
			t.Errorf("spotifyContextKind(%q) = %q, %q, %v; want %q, %q", c.in, uri, kind, ok, c.uri, c.kind)
		}
	}
}

// uriRecorder is a fake AVTransport endpoint that keeps every URI the speaker
// was handed.
type uriRecorder struct {
	mu   sync.Mutex
	uris []string
	acts []string
}

func (rec *uriRecorder) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	action := r.Header.Get("SOAPACTION")
	if i := strings.Index(action, "#"); i >= 0 {
		action = strings.Trim(action[i+1:], `"`)
	}
	rec.mu.Lock()
	rec.acts = append(rec.acts, action)
	if m := currentURIRe.FindSubmatch(body); len(m) == 2 {
		rec.uris = append(rec.uris, string(m[1]))
	}
	rec.mu.Unlock()
	_, _ = w.Write([]byte(`<?xml version="1.0"?><s:Envelope><s:Body/></s:Envelope>`))
}

func (rec *uriRecorder) snapshot() (acts, uris []string) {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	return append([]string(nil), rec.acts...), append([]string(nil), rec.uris...)
}

type spotifyPlayCall struct {
	uri, account    string
	shuffle, repeat bool
}

// newSpotifyAPIServer is a speaker with a logged-in Premium engine whose
// plays answer with results, one per call (nil after the last).
func newSpotifyAPIServer(t *testing.T, results ...error) (*Server, *uriRecorder, chan spotifyPlayCall) {
	t.Helper()
	s, _ := newPlayTestServer(t)
	rec := &uriRecorder{}
	box := httptest.NewServer(rec)
	t.Cleanup(box.Close)
	s.renderer = &upnp.Renderer{ControlURL: box.URL, Client: box.Client()}
	s.spotifyCanRecall = func(context.Context) bool { return true }
	calls := make(chan spotifyPlayCall, 8)
	var mu sync.Mutex
	n := 0
	s.spotifyPlay = func(_ context.Context, uri, account string, shuffle, repeat bool) error {
		mu.Lock()
		i := n
		n++
		mu.Unlock()
		select {
		case calls <- spotifyPlayCall{uri, account, shuffle, repeat}:
		default:
		}
		if i < len(results) {
			return results[i]
		}
		return nil
	}
	return s, rec, calls
}

func postSpotifyPlay(t *testing.T, s *Server, body string) (int, map[string]any) {
	t.Helper()
	w := httptest.NewRecorder()
	s.handleSpotifyPlay(w, httptest.NewRequest(http.MethodPost, "/api/spotify/play", strings.NewReader(body)))
	out := map[string]any{}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func spotifyPlayState(t *testing.T, s *Server, want string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		w := httptest.NewRecorder()
		s.handleSpotifyPlay(w, httptest.NewRequest(http.MethodGet, "/api/spotify/play", nil))
		out := map[string]any{}
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		if out["state"] == want || time.Now().After(deadline) {
			return out
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// #2016: a playlist no key holds starts the way a key starts it: the speaker
// is pointed at the plain Spotify stream, the engine gets the URI with the
// shuffle and repeat asked for and the speaker's own account, and no key or
// key outcome is touched.
func TestSpotifyPlayAPIStartsThePlaylistLikeAKey(t *testing.T) {
	s, rec, calls := newSpotifyAPIServer(t)
	code, out := postSpotifyPlay(t, s, `{"uri":"`+testPlaylistURI+`","shuffle":true,"name":"Morning"}`)
	if code != http.StatusOK || out["ok"] != true || out["queued"] != true || out["kind"] != "playlist" || out["name"] != "Morning" {
		t.Fatalf("answer %d %v", code, out)
	}
	select {
	case c := <-calls:
		want := spotifyPlayCall{uri: testPlaylistURI, shuffle: true}
		if c != want {
			t.Fatalf("engine got %+v, want %+v", c, want)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the engine was never asked to play")
	}
	acts, uris := rec.snapshot()
	if len(uris) == 0 || uris[0] != boxurl.SpotifyDefault() {
		t.Fatalf("speaker was handed %q (actions %q), want the plain Spotify stream first", uris, acts)
	}
	if st := spotifyPlayState(t, s, "started"); st["state"] != "started" || st["uri"] != testPlaylistURI {
		t.Fatalf("GET answered %v, want state started for the playlist", st)
	}
	if got := s.presets.All(); len(got) != 0 {
		t.Fatalf("a key was taken: %+v", got)
	}
	if o := s.KeyOutcomes(); len(o) != 0 {
		t.Fatalf("a key outcome was recorded: %+v", o)
	}
}

// Every refusal is answered before anything reaches the speaker.
func TestSpotifyPlayAPIRefusesBeforeTouchingTheSpeaker(t *testing.T) {
	cases := []struct {
		name   string
		body   string
		setup  func(s *Server)
		status int
		code   string
	}{
		{"a track", `{"uri":"spotify:track:4uLU6hMCjMI75M1A2tKUQC"}`, nil, http.StatusBadRequest, "unsupported-spotify-context"},
		{"a web link", `{"uri":"https://open.spotify.com/playlist/37i9dQZF1DXcBWIGoYBM5M"}`, nil, http.StatusBadRequest, "unsupported-spotify-context"},
		{"no engine", `{"uri":"` + testPlaylistURI + `"}`, func(s *Server) { s.spotifyPlay = nil }, http.StatusServiceUnavailable, "spotify-no-engine"},
		{"not logged in", `{"uri":"` + testPlaylistURI + `"}`, func(s *Server) {
			s.spotifyCanRecall = func(context.Context) bool { return false }
		}, http.StatusUnprocessableEntity, "spotify-not-logged-in"},
		{"free account", `{"uri":"` + testPlaylistURI + `"}`, func(s *Server) {
			s.spotifyPremiumRequired = func(string, string) (bool, string) { return true, "test" }
		}, http.StatusUnprocessableEntity, "spotify-premium-required"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, rec, _ := newSpotifyAPIServer(t)
			if c.setup != nil {
				c.setup(s)
			}
			code, out := postSpotifyPlay(t, s, c.body)
			if code != c.status || out["code"] != c.code {
				t.Fatalf("answer %d %v, want %d %s", code, out, c.status, c.code)
			}
			if _, has := out["slot"]; has {
				t.Fatalf("a start without a key named a slot: %v", out)
			}
			if acts, _ := rec.snapshot(); len(acts) != 0 {
				t.Fatalf("the speaker was touched: %q", acts)
			}
		})
	}
}

// What the engine answered in the background is what GET reports.
func TestSpotifyPlayAPIReportsTheBackgroundOutcome(t *testing.T) {
	cases := []struct {
		name    string
		results []error
		state   string
		code    string
	}{
		{"no login", []error{spotify.ErrNoSpotifySession}, "failed", "spotify-not-logged-in"},
		{"not reachable twice", []error{spotify.ErrSpotifyNotReachable, spotify.ErrSpotifyNotReachable}, "failed", "spotify-not-reachable"},
		{"audio key refused", []error{spotify.NewAudioKeyDeniedError(errors.New("500"), "audio key denied")}, "failed", "spotify-account-refused"},
		{"other", []error{errors.New("go-librespot /player/play: status 500")}, "failed", "spotify-play-failed"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, _, _ := newSpotifyAPIServer(t, c.results...)
			if code, out := postSpotifyPlay(t, s, `{"uri":"`+testPlaylistURI+`"}`); code != http.StatusOK {
				t.Fatalf("answer %d %v", code, out)
			}
			st := spotifyPlayState(t, s, c.state)
			if st["state"] != c.state || st["code"] != c.code {
				t.Fatalf("GET answered %v, want %s %s", st, c.state, c.code)
			}
			if o := s.KeyOutcomes(); len(o) != 0 {
				t.Fatalf("a key outcome was recorded for a start without a key: %+v", o)
			}
		})
	}
}

func TestSpotifyPlayAPIGetBeforeAnyStart(t *testing.T) {
	t.Parallel()
	s := &Server{}
	w := httptest.NewRecorder()
	s.handleSpotifyPlay(w, httptest.NewRequest(http.MethodGet, "/api/spotify/play", nil))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"state":"none"`) {
		t.Fatalf("GET answered %d %s", w.Code, w.Body.String())
	}
}

// The shared gate kept the key's answer exactly as it was: slot and name,
// no URI, and no code on the missing engine.
func TestSpotifyKeyRefusalKeepsItsShape(t *testing.T) {
	s, _ := newPlayTestServer(t)
	p := presets.Preset{Slot: 5, Name: "Key five", Type: "spotify", URI: testPlaylistURI}
	ref := s.recallRefusal(5, &p)
	if ref == nil || ref.Status != http.StatusServiceUnavailable {
		t.Fatalf("refusal %+v, want 503", ref)
	}
	body, _ := ref.JSON.(map[string]any)
	if body["slot"] != 5 || body["name"] != "Key five" || body["uri"] != nil || body["code"] != nil {
		t.Fatalf("key refusal body %v changed shape", body)
	}
}
