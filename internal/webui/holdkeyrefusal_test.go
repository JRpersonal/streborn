package webui

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/presets"
)

// Discussion #1077, issue 46: a Spotify key holds the refusal of the signed-in
// account back before the speaker is touched, and lets go once the engine's
// start has decided, or the speaker did not take the stream.
func TestSpotifyKeyHoldsTheRefusalFromThePressOn(t *testing.T) {
	key := presets.Preset{Slot: 2, Name: "My List", Type: "spotify", URI: "spotify:playlist:37i9dQZF1DWX7rdRjO", Account: "user-b"}
	press := func(s *Server) int {
		w := httptest.NewRecorder()
		s.handlePlaySlot(w, httptest.NewRequest(http.MethodPost, "/api/play/2", nil))
		return w.Code
	}
	hold := func(t *testing.T, s *Server) *atomic.Int32 {
		t.Helper()
		if err := s.presets.SetSlot(key); err != nil {
			t.Fatal(err)
		}
		s.spotifyCanRecall = func(context.Context) bool { return true }
		var state atomic.Int32 // 1 held, 2 released
		s.spotifyHoldKeyRefusal = func(account, uri string) func() {
			if account != key.Account || uri != key.URI {
				t.Errorf("held for %q %q", account, uri)
			}
			state.Store(1)
			return func() { state.Store(2) }
		}
		return &state
	}

	t.Run("the speaker takes the stream", func(t *testing.T) {
		s, rec := newPlayTestServer(t)
		state := hold(t, s)
		var before, during atomic.Int32
		s.spotifySetRecalling = func() { before.Store(state.Load()) }
		s.spotifyPlay = func(context.Context, string, string, bool, bool) error {
			during.Store(state.Load())
			return nil
		}
		if code := press(s); code != http.StatusOK || !rec.has("Play") {
			t.Fatalf("status %d, actions %v", code, rec.list())
		}
		for end := time.Now().Add(5 * time.Second); state.Load() != 2 && time.Now().Before(end); {
			time.Sleep(5 * time.Millisecond)
		}
		if before.Load() != 1 || during.Load() != 1 || state.Load() != 2 {
			t.Errorf("before the push %d, during the play %d, after it %d; want 1, 1, 2", before.Load(), during.Load(), state.Load())
		}
	})
	t.Run("the speaker does not take it", func(t *testing.T) {
		s := newFailingBoxServer(t, "no")
		state := hold(t, s)
		s.spotifyPlay = func(context.Context, string, string, bool, bool) error { return nil }
		if code := press(s); code == http.StatusOK || state.Load() != 2 {
			t.Errorf("status %d, hold %d, want a failure with the hold released", code, state.Load())
		}
	})
	// Such a key plays its stream address, not through the engine.
	t.Run("a key without a Spotify address", func(t *testing.T) {
		s, _ := newPlayTestServer(t)
		key.URI, key.StreamURL = "", "http://192.0.2.1/stream.mp3"
		state := hold(t, s)
		if code := press(s); code != http.StatusOK || state.Load() == 1 {
			t.Errorf("status %d, hold %d, want it played with nothing held", code, state.Load())
		}
	})
}
