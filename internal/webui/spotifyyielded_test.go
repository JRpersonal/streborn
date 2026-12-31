package webui

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/presets"
	"github.com/JRpersonal/streborn/internal/recallintent"
	"github.com/JRpersonal/streborn/internal/spotify"
)

// The last repeat of a key the speaker did not play is marked as STR's own, so
// it cannot take the account from the device the start left it to. When it
// stands down for that, the silence is not held against the speaker.
func TestLastSpotifyRepeatIsMarkedAndNotHeldAgainstTheSpeaker(t *testing.T) {
	s, _ := newPlayTestServer(t)
	if err := s.presets.SetSlot(presets.Preset{
		Slot: 8, Name: "My List", Type: "spotify", URI: "spotify:playlist:37i9dQZF1DWX7rdRjO",
	}); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	marks := make(chan [2]bool, 1)
	var first atomic.Bool
	s.spotifyPlay = func(ctx context.Context, _, _ string, _, _ bool) error {
		if calls.Add(1) == 1 {
			first.Store(recallintent.LastResort(ctx))
			return nil
		}
		select {
		case marks <- [2]bool{first.Load(), recallintent.LastResort(ctx)}:
		default:
		}
		return spotify.ErrStartSuperseded
	}
	s.spotifyCanRecall = func(context.Context) bool { return true }
	s.spotifyStreaming = func() bool { return false }
	s.handlePlaySlot(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/api/play/8", nil))
	select {
	case m := <-marks:
		if m[0] || !m[1] {
			t.Fatalf("marked: press %v, last repeat %v; want only the repeat", m[0], m[1])
		}
	case <-time.After(60 * time.Second):
		t.Fatal("the last repeat never came")
	}
	for end := time.Now().Add(2 * time.Second); s.recallYielded.Load() != s.play.gen(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the stand-down was not noted for this start")
		}
	}
}
