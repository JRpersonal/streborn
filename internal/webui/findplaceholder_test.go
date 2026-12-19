package webui

import (
	"os"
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
	if !strings.Contains(page, "scope === 'stations' || !opt || !opt.textContent) ? T.qph : opt.textContent") {
		t.Fatal("the placeholder must stay the station text for a stations-only search and take the picker's text otherwise")
	}
}
