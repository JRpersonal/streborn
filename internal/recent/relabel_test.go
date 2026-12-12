package recent

import "testing"

// A Spotify card opened before its playlist's name could be read carries the
// placeholder; RelabelCard puts the name and cover on its rows later, and
// touches nothing else.
func TestRelabelCardFillsOnlyThePlaceholder(t *testing.T) {
	s := New()
	s.Add(Entry{Source: "spotify", CardKey: "spotify:playlist:a", CardName: "Spotify", CardArt: "https://song/1", Track: "A - One"})
	s.Add(Entry{Source: "spotify", CardKey: "spotify:playlist:a", CardName: "Spotify", CardArt: "https://song/1", Track: "A - Two"})
	s.Add(Entry{Source: "spotify", CardKey: "spotify:playlist:b", CardName: "Mine", CardArt: "https://own", Track: "B - One"})
	s.dirty = false

	if n := s.RelabelCard("spotify:playlist:a", "Spotify", "Worship Hits", "https://song/1", "https://list"); n != 2 {
		t.Fatalf("relabelled %d rows, want 2", n)
	}
	for _, e := range s.All() {
		switch e.CardKey {
		case "spotify:playlist:a":
			if e.CardName != "Worship Hits" || e.CardArt != "https://list" {
				t.Fatalf("row %+v", e)
			}
		case "spotify:playlist:b":
			if e.CardName != "Mine" || e.CardArt != "https://own" {
				t.Fatalf("another card changed: %+v", e)
			}
		}
	}
	if !s.dirty {
		t.Fatal("a relabel did not mark the ring for its write")
	}

	// A card with a real name and its own cover is left alone, and nothing
	// changed means nothing to write.
	s.dirty = false
	if n := s.RelabelCard("spotify:playlist:b", "Spotify", "Other", "", "https://list"); n != 0 {
		t.Fatalf("relabelled %d rows of a named card, want 0", n)
	}
	if n := s.RelabelCard("spotify:playlist:a", "Spotify", "Worship Hits", "", "https://list"); n != 0 {
		t.Fatalf("a repeat relabelled %d rows, want 0", n)
	}
	if s.dirty {
		t.Fatal("a relabel that changed nothing marked the ring dirty")
	}
}
