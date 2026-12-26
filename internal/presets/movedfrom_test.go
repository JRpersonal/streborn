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
