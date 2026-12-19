package webui

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// TestPhoneSearchBoxSaysWhatItSearches pins #2615: with the Find picker on a
// music library choice the search box kept saying "Station name". The
// placeholder now follows the picker on every path that changes it: the
// language pass, the picker itself, and the picker appearing once a music
// server is known.
func TestPhoneSearchBoxSaysWhatItSearches(t *testing.T) {
	t.Parallel()
	b, err := os.ReadFile("assets/index.html")
	if err != nil {
		t.Fatal(err)
	}
	page := string(b)
	if !strings.Contains(page, "function syncFindPlaceholder()") {
		t.Fatal("syncFindPlaceholder is gone")
	}
	if strings.Contains(page, "q.placeholder = T.qph;") {
		t.Fatal("the language pass sets the station placeholder unconditionally again")
	}
	if n := strings.Count(page, "syncFindPlaceholder();"); n < 3 {
		t.Fatalf("syncFindPlaceholder is called %d times, want the language pass, the picker and the server count", n)
	}
	// Each choice has its own short words since the tester asked for
	// "Music library", not the picker's "Music library only", and for no
	// ellipsis in the box (#2615, #1587). A hidden picker (no music server)
	// asks for the station name only.
	for _, want := range []string{
		"var FIND_PLACEHOLDER = { any: 'phAny', stations: 'qph', lib: 'phLib', album: 'phAlbum', artist: 'phArtist', title: 'phTrack' };",
		"var key = (!row || row.hidden) ? 'qph' : FIND_PLACEHOLDER[findScope()];",
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("syncFindPlaceholder is missing %q", want)
		}
	}
	for _, want := range []string{`phLib:"Music library"`, `phAny:"Station or music"`, `phLib:"Musikbibliothek"`} {
		if !strings.Contains(page, want) {
			t.Errorf("the placeholder words are missing %s", want)
		}
	}
	for _, m := range regexp.MustCompile(`[,{](?:qph|phAny|phLib|phAlbum|phArtist|phTrack):"([^"]*)"`).FindAllStringSubmatch(page, -1) {
		if strings.Contains(m[1], "…") || strings.Contains(m[1], "...") {
			t.Errorf("a search box placeholder carries an ellipsis: %q", m[1])
		}
	}
}
