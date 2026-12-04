package webui

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/upnp"
)

// soapBox is a fake speaker that accepts every AVTransport action and records
// them in order, with the URI of each SetAVTransportURI.
type soapBox struct {
	mu      sync.Mutex
	actions []string
	uris    []string
	onCall  func(action string)
}

func (b *soapBox) handler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		action := r.Header.Get("SOAPACTION")
		if i := strings.LastIndex(action, "#"); i >= 0 {
			action = strings.Trim(action[i+1:], `"`)
		}
		b.mu.Lock()
		b.actions = append(b.actions, action)
		if action == "SetAVTransportURI" {
			body := string(raw)
			if i := strings.Index(body, "<CurrentURI>"); i >= 0 {
				rest := body[i+len("<CurrentURI>"):]
				if j := strings.Index(rest, "</CurrentURI>"); j >= 0 {
					b.uris = append(b.uris, rest[:j])
				}
			}
		}
		cb := b.onCall
		b.mu.Unlock()
		if cb != nil {
			cb(action)
		}
		_, _ = w.Write([]byte(`<?xml version="1.0"?><s:Envelope><s:Body/></s:Envelope>`))
	}
}

func (b *soapBox) seen() (actions, uris []string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.actions...), append([]string(nil), b.uris...)
}

func newSoapBoxServer(t *testing.T) (*Server, *soapBox) {
	t.Helper()
	rec := &soapBox{}
	box := httptest.NewServer(rec.handler())
	t.Cleanup(box.Close)
	return &Server{
		logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
		queue:    newPlayQueue(),
		renderer: &upnp.Renderer{ControlURL: box.URL, Client: box.Client()},
	}, rec
}

// The field resume (Portable, 2026-12-04): the speaker's plain Play reopened
// the paused Spotify stream under its stale url id and dropped it twice. A
// Spotify pause STR made is resumed with one fresh push of the stream instead,
// after the engine has been put back in place.
func TestResumeOfASpotifyPauseFromSTRPushesTheStreamAfresh(t *testing.T) {
	s, box := newSoapBoxServer(t)
	var resumedEngine int
	s.spotifyResumeForUser = func(context.Context) bool {
		resumedEngine++
		return true
	}
	s.notePausedItem(nowPlayingSnapshot{Source: "UPNP", PlayStatus: "PLAY_STATE",
		Location: testSpotifyBoxURL, ItemName: "Spotify"}, true)
	withResumeSeams(t, s, nowPlayingSnapshot{Source: "UPNP", PlayStatus: "PLAY_STATE", Location: testSpotifyBoxURL})

	w := httptest.NewRecorder()
	s.handleResume(w, httptest.NewRequest(http.MethodPost, "/api/resume", nil))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "playing") {
		t.Fatalf("resume answered %d %s, want 200 playing", w.Code, w.Body.String())
	}
	if resumedEngine != 1 {
		t.Fatalf("the engine was resumed %d times, want once", resumedEngine)
	}
	actions, uris := box.seen()
	if strings.Join(actions, ",") != "SetAVTransportURI,Play" {
		t.Fatalf("speaker actions %v, want one fresh SetAVTransportURI and its Play", actions)
	}
	if len(uris) != 1 || uris[0] != testSpotifyBoxURL {
		t.Fatalf("pushed %v, want the Spotify stream %s", uris, testSpotifyBoxURL)
	}
}

// A pause STR did not make (the Spotify app, the speaker's own key) has no
// place on record, and the resume stays the speaker's plain Play.
func TestResumeWithoutAPauseFromSTRStaysThePlainPlay(t *testing.T) {
	s, box := newSoapBoxServer(t)
	s.spotifyResumeForUser = func(context.Context) bool { return false }
	s.notePausedItem(nowPlayingSnapshot{Source: "UPNP", PlayStatus: "PLAY_STATE",
		Location: testSpotifyBoxURL, ItemName: "Spotify"}, true)
	withResumeSeams(t, s, nowPlayingSnapshot{Source: "UPNP", PlayStatus: "PLAY_STATE", Location: testSpotifyBoxURL})

	w := httptest.NewRecorder()
	s.handleResume(w, httptest.NewRequest(http.MethodPost, "/api/resume", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("resume answered %d %s", w.Code, w.Body.String())
	}
	if actions, _ := box.seen(); strings.Join(actions, ",") != "Play" {
		t.Fatalf("speaker actions %v, want the plain Play", actions)
	}
}

// A radio station is not Spotify: the engine is never asked.
func TestResumeOfAStationNeverAsksTheSpotifyEngine(t *testing.T) {
	s, _ := newSoapBoxServer(t)
	s.spotifyResumeForUser = func(context.Context) bool {
		t.Error("a station's resume asked the Spotify engine")
		return true
	}
	recordStation(s)
	s.notePausedItem(nowPlayingSnapshot{Source: "UPNP", PlayStatus: "PLAY_STATE",
		Location: testStationBoxURL, ItemName: "Station One"}, false)
	withResumeSeams(t, s, nowPlayingSnapshot{Source: "UPNP", PlayStatus: "PLAY_STATE", Location: testStationBoxURL})
	w := httptest.NewRecorder()
	s.handleResume(w, httptest.NewRequest(http.MethodPost, "/api/resume", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("resume answered %d %s", w.Code, w.Body.String())
	}
}

// The pause: engine first, while the speaker still takes the stream (only then
// can the engine's pause land), the speaker second, and the moment the speaker
// took it is reported back.
func TestPauseOfSpotifyPausesTheEngineBeforeTheSpeaker(t *testing.T) {
	s, box := newSoapBoxServer(t)
	var mu sync.Mutex
	var order []string
	note := func(what string) {
		mu.Lock()
		order = append(order, what)
		mu.Unlock()
	}
	box.onCall = func(action string) {
		if action == "Pause" {
			note("speaker")
		}
	}
	s.spotifyStreaming = func() bool { return true }
	s.spotifyPauseForUser = func(context.Context) { note("engine") }
	var pausedAt time.Time
	s.spotifySpeakerPaused = func(at time.Time) {
		note("released")
		pausedAt = at
	}
	s.spotifyUserStopped = func(context.Context, string) {
		t.Error("the Spotify pause also went down the background stop path")
	}

	before := time.Now()
	w := httptest.NewRecorder()
	s.handlePause(w, httptest.NewRequest(http.MethodPost, "/api/pause", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("pause answered %d %s", w.Code, w.Body.String())
	}
	mu.Lock()
	got := strings.Join(order, ",")
	mu.Unlock()
	if got != "engine,speaker,released" {
		t.Fatalf("pause order %q, want engine,speaker,released", got)
	}
	if pausedAt.Before(before) {
		t.Fatalf("the speaker's pause was stamped %v, before the press", pausedAt)
	}
}
