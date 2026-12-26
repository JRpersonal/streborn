package webui

import (
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
	// Also through a second swap, a move and all the way back.
	if c := swap(`{"from":8,"to":2}`); c != http.StatusOK {
		t.Fatalf("second swap: %d", c)
	}
	if got := s.playingPresetSlot("PLAY_STATE", playing); got != 2 {
		t.Errorf("swapped back: key %d, want 2", got)
	}
	for _, mv := range [][2]int{{2, 5}, {5, 6}} {
		w := httptest.NewRecorder()
		s.handlePresetMove(w, httptest.NewRequest(http.MethodPost, "/api/box/preset-move",
			strings.NewReader(fmt.Sprintf(`{"from":%d,"to":%d}`, mv[0], mv[1]))))
		if w.Code != http.StatusOK {
			t.Fatalf("move %v: %d", mv, w.Code)
		}
	}
	if got := s.playingPresetSlot("PLAY_STATE", playing); got != 6 {
		t.Errorf("after two moves: key %d, want 6", got)
	}
	if c := swap(`{"from":6,"to":8}`); c != http.StatusOK {
		t.Fatalf("third swap: %d", c)
	}
	if err := store.SetSlot(presets.Preset{Slot: 2, Type: "radio", Name: "News", StreamURL: "http://radio.example/News"}); err != nil {
		t.Fatal(err)
	}
	if got := s.playingPresetSlot("PLAY_STATE", playing); got != 8 {
		t.Errorf("after the third swap: key %d, want 8", got)
	}
	time.Sleep(20 * time.Millisecond)
	s.NoteUserPlay()
	time.Sleep(20 * time.Millisecond)
	if got := s.playingPresetSlot("PLAY_STATE", playing); got != 2 {
		t.Errorf("after a new press of key 2: key %d, want 2", got)
	}
}
