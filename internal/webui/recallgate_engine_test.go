package webui

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"testing"

	"github.com/JRpersonal/streborn/internal/presets"
)

// #2694: a Spotify start on a speaker without its engine is refused at once,
// before any login or plan question, instead of 43 seconds later. With the
// engine there the gate asks on as before.
func TestSpotifyStartRefusalEngineMissing(t *testing.T) {
	asked := false
	s := &Server{
		logger:           slog.New(slog.NewTextHandler(io.Discard, nil)),
		spotifyPlay:      func(context.Context, string, string, bool, bool) error { return nil },
		spotifyCanRecall: func(context.Context) bool { asked = true; return true },
	}
	p := presets.Preset{Type: "spotify", URI: "spotify:playlist:x", Name: "Mix"}

	withEngineMissing(t, true)
	for _, slot := range []int{0, 7} {
		ref := s.spotifyStartRefusal(slot, p)
		if ref == nil {
			t.Fatalf("slot %d: not refused without an engine", slot)
		}
		if ref.Code != "spotify-engine-missing" || ref.Status != http.StatusUnprocessableEntity {
			t.Fatalf("slot %d: refusal = %d %q", slot, ref.Status, ref.Code)
		}
	}
	if asked {
		t.Fatal("the login was asked although no engine is there to use it")
	}

	withEngineMissing(t, false)
	if ref := s.spotifyStartRefusal(7, p); ref != nil {
		t.Fatal("refused although the engine is there")
	}
}
