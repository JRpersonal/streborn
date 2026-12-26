package webui

import (
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/presets"
)

// The light follows a key moved while it plays, Spotify and radio alike.
func TestStatusNamesTheKeyAPlayingStationMovedTo(t *testing.T) {
	for _, tc := range []struct {
		name, loc string
		p         presets.Preset
	}{
		{"spotify", "http://127.0.0.1:8888/spotify/stream-6.ogg", presets.Preset{Type: "spotify", URI: "spotify:playlist:TestPlaylistMix0001"}},
		{"radio", "http://127.0.0.1:8888/stream/6", presets.Preset{Type: "radio", StreamURL: "http://radio.example/rock"}},
	} {
		store, err := presets.Load(filepath.Join(t.TempDir(), "presets.json"))
		if err != nil {
			t.Fatal(err)
		}
		tc.p.Slot = 6
		if err := store.SetSlot(tc.p); err != nil {
			t.Fatal(err)
		}
		tc.p.Slot = 5
		if err := store.MoveSlot(6, tc.p); err != nil {
			t.Fatal(err)
		}
		s := &Server{
			boxHost:        "127.0.0.1:1",
			presets:        store,
			spotifyContext: func() string { return "spotify:playlist:TestPlaylistMix0001" },
			statusBody:     []byte(`<nowPlaying><ContentItem location="` + tc.loc + `"></ContentItem></nowPlaying>`),
			statusCode:     http.StatusOK,
			statusAt:       time.Now(),
		}
		if got := pollStatus(s).Header().Get(playingKeyHeader); got != "5" {
			t.Errorf("%s: header = %q, want 5", tc.name, got)
		}
		if got := s.playingPresetSlot("PLAY_STATE", tc.loc); got != 5 {
			t.Errorf("%s: presetSlot = %d, want 5", tc.name, got)
		}
	}
}
