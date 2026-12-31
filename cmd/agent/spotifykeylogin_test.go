package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/presets"
	"github.com/JRpersonal/streborn/internal/spotify"
	"github.com/JRpersonal/streborn/internal/upnp"
	"github.com/JRpersonal/streborn/internal/webui"
)

// Discussion #1587: a hardware press of a key whose account has no login here,
// while Spotify refuses the only account that is signed in, asks for the login
// at once. No play, and nothing is sent to the speaker (the handler has no
// renderer: a push would panic).
func TestHardwareKeyWithoutItsLoginAsksForIt(t *testing.T) {
	dir := t.TempDir()
	put := func(name string, v any) {
		t.Helper()
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	login := map[string]any{"username": "signed-in", "data": []byte("login")}
	put("engine", "binary")
	put("cfg/state.json", map[string]any{"credentials": login})
	put("sp-accounts/signed-in.json", login)
	put("sp-accounts/refused.json", map[string]time.Time{"signed-in": time.Now().Add(-time.Hour)})
	put("sp-accounts/names.json", map[string]string{"key-owner": "Grace"})

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	var shown []webui.DisplayMsgKind
	var noted error
	h := &presetWsHandler{
		logger:                logger,
		spotify:               spotify.New(filepath.Join(dir, "engine"), filepath.Join(dir, "cfg"), "", nil, logger),
		showDisplayMessage:    func(k webui.DisplayMsgKind) { shown = append(shown, k) },
		noteSpotifyKeyOutcome: func(_ int, err error, _ time.Time) { noted = err },
	}
	h.playSpotifyPreset(context.Background(), 1, time.Now(), 5,
		presets.Preset{Type: "spotify", URI: "spotify:playlist:x", Name: "Mix", Account: "key-owner"})
	var missing *spotify.KeyLoginMissingError
	if !errors.As(noted, &missing) || missing.Name != "Grace" {
		t.Fatalf("outcome = %v, want Grace's missing login", noted)
	}
	if len(shown) != 1 || shown[0] != webui.DisplayMsgSpotifyLogin {
		t.Fatalf("display = %v", shown)
	}
}

// The first half of a double press that gets this far after the second one
// marks no recall and touches nothing: it would count as asked for after row
// 2's start, which would then stand down for it.
func TestSupersededSpotifyPressMarksNoRecall(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "engine"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "cfg"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cfg", "state.json"), []byte(`{"credentials":{"username":"signed-in","data":"bG9naW4="}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var pushes atomic.Int32
	soap := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { pushes.Add(1) }))
	defer soap.Close()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	h := &presetWsHandler{
		logger:       logger,
		spotify:      spotify.New(filepath.Join(dir, "engine"), filepath.Join(dir, "cfg"), "", nil, logger),
		renderer:     &upnp.Renderer{ControlURL: soap.URL, Client: soap.Client()},
		noteLastPlay: func(string, string, string, string) uint64 { t.Error("it was noted as the last play"); return 0 },
	}
	seq := h.pressSeq.Add(1)
	h.pressSeq.Add(1) // the second half
	h.playSpotifyPreset(context.Background(), seq, time.Now(), 1, presets.Preset{Type: "spotify", URI: "spotify:playlist:x", Name: "Mix"})
	if n := pushes.Load(); n != 0 {
		t.Fatalf("the replaced press sent the speaker %d commands", n)
	}
}
