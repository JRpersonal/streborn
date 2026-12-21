package savedsongs

import (
	"testing"
	"time"
)

// The same song on the same day is one id, whatever the case and spacing;
// another day is another id.
func TestIDPerSongAndDay(t *testing.T) {
	now := time.Now().UnixMilli()
	if ID("ABBA", "Waterloo", now) != ID(" abba", "WATERLOO  ", now) {
		t.Fatal("case or spacing changed the id")
	}
	if ID("ABBA", "Waterloo", now) == ID("ABBA", "Waterloo", now-48*3600*1000) {
		t.Fatal("another day gave the same id")
	}
}

// Merge keeps the later save of one entry, drops what a deletion or delete
// all covers, and orders newest first.
func TestMerge(t *testing.T) {
	now := time.Now().UnixMilli()
	a := State{Songs: []Song{{Artist: "A", Title: "One", TS: now - 10}, {Artist: "B", Title: "Two", TS: now - 5}}}
	b := State{Songs: []Song{{Artist: "A", Title: "One", TS: now - 1, Station: "later"}}}
	m := Merge(a, b)
	if len(m.Songs) != 2 || m.Songs[0].Station != "later" {
		t.Fatalf("songs = %+v", m.Songs)
	}
	m = Merge(m, State{Removed: []Removal{{ID: m.Songs[0].ID, At: now}}})
	if len(m.Songs) != 1 || m.Songs[0].Title != "Two" {
		t.Fatalf("after deletion = %+v", m.Songs)
	}
	m = Merge(m, State{ClearedAt: now})
	if len(m.Songs) != 0 || len(m.Removed) != 0 {
		t.Fatalf("after delete all = %+v", m)
	}
}

// A non-http address on a library song is dropped; a radio song keeps none.
func TestSanitise(t *testing.T) {
	now := time.Now().UnixMilli()
	e, ok := Sanitise(Song{Title: "x", Source: "library", URL: "file:///etc/passwd", TS: now})
	if !ok || e.URL != "" {
		t.Fatalf("got %+v %v", e, ok)
	}
	e, _ = Sanitise(Song{Title: "x", Source: "<b>weird</b>", URL: "http://h/x.mp3", TS: now})
	if e.Source != "radio" || e.URL != "" {
		t.Fatalf("got %+v", e)
	}
	// A service keeps its name, and no address (#2686 follow-up).
	e, _ = Sanitise(Song{Title: "x", Source: "Pandora", URL: "http://h/x.mp3", TS: now})
	if e.Source != "pandora" || e.URL != "" {
		t.Fatalf("got %+v", e)
	}
	if _, ok := Sanitise(Song{Title: " ", TS: now}); ok {
		t.Fatal("an empty title was kept")
	}
}
