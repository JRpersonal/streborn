package webui

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// updateLevelServer is keyWokenServer without a start volume: a speaker in
// standby whose firmware wakes it at 10, the level it stored itself.
func updateLevelServer(t *testing.T) (*Server, *keyWokenBox) {
	t.Helper()
	s, b := keyWokenServer(t, false)
	if err := os.Remove(s.startVolumePath); err != nil {
		t.Fatal(err)
	}
	s.maxVolumePath = filepath.Join(t.TempDir(), "max-volume")
	b.setSilently(10)
	s.newPlayWakeFn = func(context.Context) error {
		t.Error("putting the level back must not wake the speaker")
		return nil
	}
	return s, b
}

func putVolume(t *testing.T, s *Server, body string) map[string]any {
	t.Helper()
	r := httptest.NewRequest(http.MethodPut, "/api/box/volume", strings.NewReader(body))
	r.RemoteAddr = "192.0.2.20:5555"
	w := httptest.NewRecorder()
	s.handleBoxVolume(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("PUT %s: status %d %s", body, w.Code, w.Body.String())
	}
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return out
}

// The 2026-12-12 field case: an ST10 left at 0 came back from the update's
// restart at 10, in standby. The app puts 0 back: the speaker takes it at
// once without being woken, and its next power-on sets it again over the
// firmware's own power-on level.
func TestUpdateLevelIsHeldForTheNextPowerOn(t *testing.T) {
	t.Parallel()
	s, b := updateLevelServer(t)
	out := putVolume(t, s, `{"value":0,"afterUpdate":true}`)
	if out["heldForPowerOn"] != true || out["value"] != float64(0) {
		t.Fatalf("reply %v, want value 0 held for the power-on", out)
	}
	waitWrites(t, b, []int{0}, time.Second)
	if v, held := s.updateLevelHeld(); !held || v != 0 {
		t.Fatalf("held %v %v, want 0", v, held)
	}
	// Switched on by a key: the firmware plays at its own 10.
	b.mu.Lock()
	b.playing, b.level = true, 10
	b.mu.Unlock()
	s.NoteBoxSourceChanged("STANDBY", "LOCAL_INTERNET_RADIO")
	waitWrites(t, b, []int{0, 0}, time.Second)
	if _, held := s.updateLevelHeld(); held {
		t.Fatal("the level is used once, at the first power-on")
	}
	// The next power-on is the speaker's own again.
	s.NoteBoxSourceChanged("LOCAL_INTERNET_RADIO", "STANDBY")
	s.NoteBoxSourceChanged("STANDBY", "LOCAL_INTERNET_RADIO")
	time.Sleep(200 * time.Millisecond)
	if w, _, _ := b.snapshot(); !slices.Equal(w, []int{0, 0}) {
		t.Fatalf("level writes %v, want nothing at the second power-on", w)
	}
}

// An awake speaker keeps a level written into it: nothing is held.
func TestUpdateLevelOnAnAwakeSpeakerIsNotHeld(t *testing.T) {
	t.Parallel()
	s, b := updateLevelServer(t)
	b.mu.Lock()
	b.playing = true
	b.mu.Unlock()
	out := putVolume(t, s, `{"value":5,"afterUpdate":true}`)
	if out["heldForPowerOn"] != false {
		t.Fatalf("reply %v, want nothing held", out)
	}
	waitWrites(t, b, []int{5}, time.Second)
	if _, held := s.updateLevelHeld(); held {
		t.Fatal("an awake speaker holds the level itself")
	}
	if got := s.rememberedAwakeLevel(); got != 5 {
		t.Fatalf("STR's own wakes put back %d, want 5", got)
	}
}

// A configured start volume wins at the power-on over a held level.
func TestUpdateLevelYieldsToTheStartVolume(t *testing.T) {
	t.Parallel()
	s, b := updateLevelServer(t)
	putVolume(t, s, `{"value":0,"afterUpdate":true}`)
	if err := os.WriteFile(s.startVolumePath, []byte("20"), 0o644); err != nil {
		t.Fatal(err)
	}
	b.mu.Lock()
	b.playing = true
	b.mu.Unlock()
	s.NoteBoxSourceChanged("STANDBY", "LOCAL_INTERNET_RADIO")
	waitWrites(t, b, []int{0, 20}, time.Second)
	if _, held := s.updateLevelHeld(); held {
		t.Fatal("the power-on used up the held level")
	}
}

// The maximum volume caps the level put back, and the power-on sets the
// capped level.
func TestUpdateLevelIsHeldToTheMaximumVolume(t *testing.T) {
	t.Parallel()
	s, b := updateLevelServer(t)
	if err := os.WriteFile(s.maxVolumePath, []byte("30"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out := putVolume(t, s, `{"value":60,"afterUpdate":true}`); out["value"] != float64(30) {
		t.Fatalf("reply %v, want the level held to 30", out)
	}
	b.mu.Lock()
	b.playing = true
	b.mu.Unlock()
	s.NoteBoxSourceChanged("STANDBY", "LOCAL_INTERNET_RADIO")
	waitWrites(t, b, []int{30, 30}, time.Second)
}

// A level somebody sets through STR's volume API after the hand-over is newer
// and wins: the power-on writes nothing of its own.
func TestUpdateLevelGivesWayToANewerLevel(t *testing.T) {
	t.Parallel()
	s, b := updateLevelServer(t)
	putVolume(t, s, `{"value":0,"afterUpdate":true}`)
	putVolume(t, s, `{"value":25}`)
	if _, held := s.updateLevelHeld(); held {
		t.Fatal("a newer level drops the held one")
	}
	b.mu.Lock()
	b.playing = true
	b.mu.Unlock()
	s.NoteBoxSourceChanged("STANDBY", "LOCAL_INTERNET_RADIO")
	time.Sleep(200 * time.Millisecond)
	if w, _, _ := b.snapshot(); !slices.Equal(w, []int{0, 25}) {
		t.Fatalf("level writes %v, want only the two PUTs", w)
	}
}
