package webui

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/JRpersonal/streborn/internal/presets"
)

func TestPresetSwap(t *testing.T) {
	store, err := presets.Load(filepath.Join(t.TempDir(), "presets.json"))
	if err != nil {
		t.Fatal(err)
	}
	for slot, name := range map[int]string{2: "Rock", 8: "Jazz"} {
		if err := store.SetSlot(presets.Preset{Slot: slot, Type: "radio", Name: name, StreamURL: "http://radio.example/" + name}); err != nil {
			t.Fatal(err)
		}
	}
	s := &Server{presets: store, logger: slog.Default()}
	swap := func(body string) int {
		w := httptest.NewRecorder()
		s.handlePresetSwap(w, httptest.NewRequest(http.MethodPost, "/api/box/preset-swap", strings.NewReader(body)))
		return w.Code
	}
	name := func(slot int) string { p, _ := store.Get(slot); return p.Name }

	// An empty target must not be reached with a swap, a bad one neither.
	if c := swap(`{"from":2,"to":3}`); c != http.StatusConflict {
		t.Errorf("empty target: %d, want 409", c)
	}
	if c := swap(`{"from":2,"to":2}`); c != http.StatusBadRequest {
		t.Errorf("same key: %d, want 400", c)
	}
	if name(2) != "Rock" || name(8) != "Jazz" {
		t.Fatal("a refused swap changed a key")
	}

	const playing = "http://127.0.0.1:8888/stream/2"
	if got := s.playingPresetSlot("PLAY_STATE", playing); got != 2 {
		t.Fatalf("before the swap: key %d, want 2", got)
	}
	if c := swap(`{"from":2,"to":8}`); c != http.StatusOK {
		t.Fatalf("swap: %d", c)
	}
	if name(2) != "Jazz" || name(8) != "Rock" {
		t.Errorf("after the swap: 2=%s 8=%s", name(2), name(8))
	}
	// The mark follows the station that plays, until a key is pressed again.
	if got := s.playingPresetSlot("PLAY_STATE", playing); got != 8 {
		t.Errorf("after the swap: key %d, want 8", got)
	}
	s.NoteUserPlay()
	if got := s.playingPresetSlot("PLAY_STATE", playing); got != 2 {
		t.Errorf("after a new press of key 2: key %d, want 2", got)
	}
}
