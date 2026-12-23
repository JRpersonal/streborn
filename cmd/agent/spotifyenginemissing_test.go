package main

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/presets"
	"github.com/JRpersonal/streborn/internal/spotify"
	"github.com/JRpersonal/streborn/internal/webui"
)

// The tests run off the speaker, where the engine binary never exists: unless
// a test says otherwise, the engine is there.
func init() {
	spotifyEngineMissing = func() bool { return false }
}

// #2694: a hardware press of a Spotify key on a speaker without its engine
// waited out a cold start and two logins before it said why. It says so at
// once: the display names the update, and the apps get the outcome.
func TestSpotifyKeyPressEngineMissing(t *testing.T) {
	spotifyEngineMissing = func() bool { return true }
	t.Cleanup(func() { spotifyEngineMissing = func() bool { return false } })
	var shown []webui.DisplayMsgKind
	var noted []int
	h := &presetWsHandler{
		logger:                slog.New(slog.NewTextHandler(io.Discard, nil)),
		spotify:               &spotify.Manager{},
		showDisplayMessage:    func(k webui.DisplayMsgKind) { shown = append(shown, k) },
		noteSpotifyKeyNoLogin: func(slot int) { noted = append(noted, slot) },
	}
	start := time.Now()
	h.playSpotifyPreset(context.Background(), 1, start, 6, presets.Preset{Type: "spotify", URI: "spotify:playlist:x", Name: "Mix"})
	if took := time.Since(start); took > 2*time.Second {
		t.Fatalf("the press waited %s for an engine that is not there", took)
	}
	if len(shown) != 1 || shown[0] != webui.DisplayMsgSpotifyEngine {
		t.Fatalf("display = %v, want %s", shown, webui.DisplayMsgSpotifyEngine)
	}
	if len(noted) != 1 || noted[0] != 6 {
		t.Fatalf("outcome slots = %v, want [6]", noted)
	}
}
