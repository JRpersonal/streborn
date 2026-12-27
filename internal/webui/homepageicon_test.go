package webui

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/JRpersonal/streborn/internal/presets"
)

// STR tries the station's own logos first (Jens, 2026-12-10). The WDR 2 key
// wore DuckDuckGo's 48 px favicon, blurry on the tile, while wdr2.de declares
// a sharp 180 px apple-touch-icon.

const wdrTouchIcon = "https://www1.wdr.de/resources/img/favicon/apple-touch-icon.png"

func stubHomepageIcon(t *testing.T, icons map[string]string) *[]string {
	t.Helper()
	var asked []string
	saved := homepageIconLookup
	homepageIconLookup = func(_ context.Context, host string) string {
		asked = append(asked, host)
		return icons[host]
	}
	t.Cleanup(func() { homepageIconLookup = saved })
	return &asked
}

func TestWithHomepageIconGoesFirst(t *testing.T) {
	asked := stubHomepageIcon(t, map[string]string{"wdr2.de": wdrTouchIcon})
	ddg := ddgIconPrefix + "wdr2.de.ico"
	cases := []struct{ name, art, home, want string }{
		{"a chain of DuckDuckGo icons", ddg, "http://wdr2.de/", wdrTouchIcon + "|" + ddg},
		{"ahead of the radio-browser favicon", "https://cdn.example/fav.png|" + ddg, "http://wdr2.de/",
			wdrTouchIcon + "|https://cdn.example/fav.png|" + ddg},
		{"already in the chain moves to the front", ddg + "|" + wdrTouchIcon, "http://wdr2.de/", wdrTouchIcon + "|" + ddg},
		{"a homepage that declares none", ddg, "https://other.example/", ddg},
		{"no homepage", ddg, "", ddg},
		{"a shared or dynamic-DNS homepage is never asked", ddg, "http://radio.ddns.net/", ddg},
		{"a LAN homepage is never asked", ddg, "http://nas.local/", ddg},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := withHomepageIcon(context.Background(), c.art, c.home); got != c.want {
				t.Errorf("got  %q\nwant %q", got, c.want)
			}
		})
	}
	for _, h := range *asked {
		if h != "wdr2.de" && h != "other.example" {
			t.Errorf("asked %q", h)
		}
	}
}

// A key saved from any client gets the homepage icon in front of its chain.
func TestPresetSavePutsTheHomepageIconFirst(t *testing.T) {
	stubHomepageIcon(t, map[string]string{"www.jazzlounge.example": "https://www.jazzlounge.example/apple-touch-icon.png"})
	s := newSavePlayingServer(t, nil)
	saved, ref := s.savePresetSlot(context.Background(), presetSaveRequest{Slot: 1, Preset: presets.Preset{
		Type: "radio", Name: "Jazz Lounge", StreamURL: savePlayingStation,
		Art: "https://cdn.example/jl.png", Homepage: "https://www.jazzlounge.example",
	}})
	if ref != nil {
		t.Fatalf("refused: %+v", ref)
	}
	want := "https://www.jazzlounge.example/apple-touch-icon.png|https://cdn.example/jl.png|https://www.jazzlounge.example/favicon.ico|" +
		ddgIconPrefix + "www.jazzlounge.example.ico|" + ddgIconPrefix + "jazzlounge.example.ico"
	if saved.Art != want {
		t.Fatalf("art %q\nwant %q", saved.Art, want)
	}
}

// The phone page asks /art?home=<host>: the agent serves the declared icon, or
// 404 so the page moves on to the key's next candidate.
func TestArtProxyServesTheHomepageIcon(t *testing.T) {
	asked := stubHomepageIcon(t, map[string]string{"wdr2.de": wdrTouchIcon})
	png := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{0}, 32)...)
	var fetched []string
	saved := artFetchClient
	artFetchClient = &http.Client{Transport: sharedHostArtTrip(func(r *http.Request) (*http.Response, error) {
		fetched = append(fetched, r.URL.String())
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"image/png"}},
			Body: io.NopCloser(bytes.NewReader(png)), Request: r}, nil
	})}
	defer func() { artFetchClient = saved }()
	s := &Server{logger: slog.New(slog.DiscardHandler)}

	rec := httptest.NewRecorder()
	s.handleArt(rec, httptest.NewRequest(http.MethodGet, "/art?home=wdr2.de&to=browser", nil))
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("status %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	if len(fetched) != 1 || fetched[0] != wdrTouchIcon {
		t.Errorf("fetched %v, want the declared icon", fetched)
	}

	for _, host := range []string{"other.example", "radio.ddns.net", "192.0.2.1", "nas.local"} {
		rec := httptest.NewRecorder()
		s.handleArt(rec, httptest.NewRequest(http.MethodGet, "/art?home="+host+"&to=browser", nil))
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s: status %d, want 404", host, rec.Code)
		}
	}
	for _, h := range *asked {
		if h != "wdr2.de" && h != "other.example" {
			t.Errorf("looked up %q", h)
		}
	}
}

// The phone page's key order matches the app's: homepage icon, stored image,
// homepage favicon, DuckDuckGo.
func TestPhoneRemotePresetArtOrderStationFirst(t *testing.T) {
	i := strings.Index(indexHTML, "function presetArtCands(p, allowHome)")
	if i < 0 {
		t.Fatal("presetArtCands not found")
	}
	body := indexHTML[i:]
	body = body[:strings.Index(body, "\n}\n")]
	steps := []string{
		"push('/art?home='",
		"push(direct.src)",
		"push('https://' + brand + '/favicon.ico')",
		"if (s.ddg) push(s.src)",
		"push(ddgViaAgent(",
	}
	last := -1
	for _, st := range steps {
		at := strings.Index(body, st)
		if at < 0 {
			t.Fatalf("presetArtCands lacks %q", st)
		}
		if at < last {
			t.Errorf("%q comes too early", st)
		}
		last = at
	}
}

// Jens, 2026-12-10 (privacy): the phone page asks the agent for a homepage's
// icon only for its keys. The favorites list (stations the user may never have
// played) builds its candidates without allowHome, so no /art?home= request.
func TestPhoneRemoteHomepageIconOnlyForKeys(t *testing.T) {
	if n := strings.Count(indexHTML, "presetArtCands(p, true)"); n != 1 {
		t.Errorf("%d key calls with the homepage allowed, want exactly the preset grid's", n)
	}
	if n := strings.Count(indexHTML, "presetArtCands("); n != 5 {
		t.Errorf("%d presetArtCands occurrences (definition + calls), want 5: check a new caller's allowHome", n)
	}
	// Now playing (#2796): the homepage only for a station that sits on a key.
	if !strings.Contains(indexHTML, "st && st.key ? presetArtCands(st.key, true) : []") ||
		!strings.Contains(indexHTML, "presetArtCands({ type: 'radio', art: st.favicon, homepage: st.homepage, stream_url: st.url_resolved })") {
		t.Error("Now playing must pass allowHome for a key's station only")
	}
	if !strings.Contains(indexHTML, "presetArtCands({ art: st.art || '' })") {
		t.Error("the favorites list must not pass allowHome")
	}
}
