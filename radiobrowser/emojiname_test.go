package radiobrowser

import (
	"context"
	"encoding/json"
	"testing"
	"unicode/utf8"
)

// #2640: a search for "RFI" returned "\U0001F4FA RFI Monde", a name with an
// emoji outside the Basic Multilingual Plane. The app broke on it in the
// frontend (see monogramutf16.test.js); this pins the Go half: the client
// hands every name on whole and as valid UTF-8, also when a mirror sends a
// broken one (a lone surrogate escape, a stray byte), so the bindings never
// pass the webview a string it cannot encode.
func TestSearchKeepsEmojiNamesWholeAndValid(t *testing.T) {
	body := "[" +
		"{\"name\":\"\U0001F4FA RFI Monde\",\"url\":\"http://radio.example/rfimonde-64.mp3\",\"lastcheckok\":1,\"lastchecktime\":\"2026-12-18 09:00:00\"}," +
		`{"name":"RFI \ud83d","url":"http://radio.example/cut","lastcheckok":1,"lastchecktime":"2026-12-18 09:00:00"},` +
		`{"name":"\udcfa RFI","url":"http://radio.example/low","lastcheckok":1,"lastchecktime":"2026-12-18 09:00:00"},` +
		"{\"name\":\"RFI \xf0\x9f\",\"url\":\"http://radio.example/bytes\",\"lastcheckok\":1,\"lastchecktime\":\"2026-12-18 09:00:00\"}" +
		"]"
	f := newFakeMirror(t, map[int]string{0: body})
	res, err := f.client().SearchDetailed(context.Background(), SearchOpts{Name: "RFI", OnlyOK: true, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Stations) != 4 {
		t.Fatalf("got %d stations, want all 4: %q", len(res.Stations), names(res.Stations))
	}
	if got := res.Stations[0].Name; got != "\U0001F4FA RFI Monde" {
		t.Errorf("emoji name = %q, want it whole", got)
	}
	for _, s := range res.Stations {
		if !utf8.ValidString(s.Name) {
			t.Errorf("name %q is not valid UTF-8", s.Name)
		}
	}
	// What the Wails binding sends on is the JSON of these stations: it must
	// carry the emoji as one character and nothing a decoder refuses.
	out, err := json.Marshal(res.Stations)
	if err != nil {
		t.Fatal(err)
	}
	if !utf8.Valid(out) {
		t.Errorf("marshalled stations are not valid UTF-8: %q", out)
	}
}
