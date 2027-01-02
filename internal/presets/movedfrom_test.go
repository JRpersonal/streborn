package presets

import (
	"path/filepath"
	"testing"
)

// A station moved while it plays is still asked for under its old key.
func TestMovedFrom(t *testing.T) {
	s, err := Load(filepath.Join(t.TempDir(), "presets.json"))
	if err != nil {
		t.Fatal(err)
	}
	p := Preset{Slot: 6, Type: "radio", Name: "Rock", StreamURL: "http://radio.example/rock"}
	if err := s.SetSlot(p); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.MovedFrom(6); ok {
		t.Error("nothing moved yet")
	}
	p.Slot = 5
	if err := s.MoveSlot(6, p); err != nil {
		t.Fatal(err)
	}
	if got, ok := s.MovedFrom(6); !ok || got.Slot != 5 || got.StreamURL != p.StreamURL {
		t.Errorf("MovedFrom(6) = %+v, %v; want key 5", got, ok)
	}
	// Another station on the new key: the old one is on no key any more.
	if err := s.SetSlot(Preset{Slot: 5, Type: "radio", StreamURL: "http://radio.example/other"}); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.MovedFrom(6); ok {
		t.Error("the moved station was replaced, nothing to name")
	}
	if err := s.SetSlot(p); err != nil {
		t.Fatal(err)
	}
	// The old key was filled again: it speaks for itself.
	if err := s.SetSlot(Preset{Slot: 6, Type: "radio", StreamURL: "http://radio.example/new"}); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.MovedFrom(6); ok {
		t.Error("key 6 holds a station of its own")
	}
}

// A swap with an empty key is a move; one between two full keys is not.
func TestMovedFromAfterASwap(t *testing.T) {
	s, err := Load(filepath.Join(t.TempDir(), "presets.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetSlot(Preset{Slot: 1, Type: "radio", Name: "Rock", StreamURL: "http://radio.example/rock"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SwapSlots(3, 1); err != nil {
		t.Fatal(err)
	}
	if p, ok := s.MovedFrom(1); !ok || p.Slot != 3 {
		t.Fatalf("MovedFrom(1) = %+v, %v; want key 3", p, ok)
	}
	if err := s.SetSlot(Preset{Slot: 1, Type: "radio", Name: "Jazz", StreamURL: "http://radio.example/jazz"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SwapSlots(3, 1); err != nil {
		t.Fatal(err)
	}
	for _, key := range []int{1, 3} {
		if p, ok := s.MovedFrom(key); ok {
			t.Fatalf("MovedFrom(%d) = %+v, want nothing", key, p)
		}
	}
}
