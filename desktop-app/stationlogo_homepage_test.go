package main

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
)

// homepageTestApp is an App whose homepage icon lookup and HTTP answers are
// stubbed: every URL in ok answers 200 image/png, everything else 404.
func homepageTestApp(home func(host string) (string, bool), ok ...string) (*App, *[]string, *[]string) {
	var mu sync.Mutex
	var asked, homes []string
	a := &App{
		logger: slog.New(slog.DiscardHandler),
		httpClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			mu.Lock()
			asked = append(asked, r.URL.String())
			mu.Unlock()
			status := http.StatusNotFound
			for _, u := range ok {
				if r.URL.String() == u {
					status = http.StatusOK
				}
			}
			return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": []string{"image/png"}},
				Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
		})},
		homeIconFind: func(_ context.Context, host string) (string, bool) {
			mu.Lock()
			homes = append(homes, host)
			mu.Unlock()
			return home(host)
		},
	}
	return a, &asked, &homes
}

// Jens, 2026-12-10: "STR should always first try to load the logos from the
// radio station directly." The icon the station's homepage declares (WDR 2: a
// sharp 180 px apple-touch-icon) beats even a working radio-browser favicon,
// and the 48 px DuckDuckGo favicon that made the key blurry is not asked.
func TestResolveStationLogoHomepageIconFirst(t *testing.T) {
	const touch = "https://www1.wdr.de/resources/img/favicon/apple-touch-icon.png"
	const fav = "https://cdn.example/wdr2-favicon.png"
	a, asked, homes := homepageTestApp(func(string) (string, bool) { return touch, true },
		fav, "https://icons.duckduckgo.com/ip3/wdr2.de.ico")
	got := a.ResolveStationLogo(fav, "wdr2.de", []string{"wdr2.de", "wdr-wdr2-rheinruhr.icecastssl.wdr.de"})
	if got != touch {
		t.Fatalf("got %q, want the homepage's declared icon", got)
	}
	if len(*asked) != 0 {
		t.Errorf("asked %v after the homepage icon answered, want nothing more", *asked)
	}
	if strings.Join(*homes, ",") != "wdr2.de" {
		t.Errorf("homepage lookups %v, want one for wdr2.de", *homes)
	}
}

// The rest of the order: radio-browser favicon, then the homepage's
// /favicon.ico, then DuckDuckGo.
func TestResolveStationLogoOrderAfterTheHomepageIcon(t *testing.T) {
	none := func(string) (string, bool) { return "", true }
	const fav = "https://cdn.example/logo.png"
	const brandIco = "https://radio.example/favicon.ico"
	const ddg = "https://icons.duckduckgo.com/ip3/radio.example.ico"
	hosts := []string{"radio.example"}

	a, _, _ := homepageTestApp(none, fav, brandIco, ddg)
	if got := a.ResolveStationLogo(fav, "radio.example", hosts); got != fav {
		t.Errorf("favicon serves: got %q, want %q", got, fav)
	}
	a, _, _ = homepageTestApp(none, brandIco, ddg)
	if got := a.ResolveStationLogo(fav, "radio.example", hosts); got != brandIco {
		t.Errorf("favicon gone: got %q, want the homepage's /favicon.ico ahead of DuckDuckGo", got)
	}
	a, _, _ = homepageTestApp(none, ddg)
	if got := a.ResolveStationLogo("", "radio.example", hosts); got != ddg {
		t.Errorf("nothing of the station's own: got %q, want DuckDuckGo", got)
	}
	a, _, _ = homepageTestApp(none)
	if got := a.ResolveStationLogo("", "radio.example", hosts); got != "" {
		t.Errorf("nothing at all: got %q, want the monogram (empty)", got)
	}
}

// A key saved with only DuckDuckGo entries (the tile hands no favicon, only
// the homepage host) picks up the homepage icon, with one lookup per host
// however many tiles ask.
func TestResolveStationLogoExistingKeyOneLookup(t *testing.T) {
	const touch = "https://radio.example/apple-touch-icon.png"
	a, _, homes := homepageTestApp(func(string) (string, bool) { return touch, true })
	for _, hosts := range [][]string{{"radio.example"}, {"radio.example", "stream.radio.example"}} {
		if got := a.ResolveStationLogo("", "radio.example", hosts); got != touch {
			t.Fatalf("got %q, want %q", got, touch)
		}
	}
	if len(*homes) != 1 {
		t.Errorf("%d homepage lookups, want 1", len(*homes))
	}
}

// Never a shared or dynamic-DNS host, nor an IP literal (#1773).
func TestResolveStationLogoHomepageIconNeverForSharedHost(t *testing.T) {
	for _, brand := range []string{"radio.ddns.net", "192.0.2.1", "nas.local"} {
		a, asked, homes := homepageTestApp(func(string) (string, bool) { return "https://x.example/t.png", true })
		_ = a.ResolveStationLogo("", brand, nil)
		if len(*homes) != 0 {
			t.Errorf("%s: homepage looked up", brand)
		}
		for _, u := range *asked {
			if strings.Contains(u, "ddns.net") || strings.Contains(u, "192.0.2.1") {
				t.Errorf("%s: asked %s", brand, u)
			}
		}
	}
}

// A homepage lookup that got no answer keeps the result soft (#1898 rule).
func TestResolveStationLogoHomepageUnansweredIsSoft(t *testing.T) {
	a, _, _ := homepageTestApp(func(string) (string, bool) { return "", false })
	_ = a.ResolveStationLogo("", "radio.example", nil)
	a.logoMu.Lock()
	defer a.logoMu.Unlock()
	if len(a.logoSoft) != 1 || len(a.logoCache) != 0 {
		t.Errorf("soft=%d cached=%d, want the answer kept soft, not for the run", len(a.logoSoft), len(a.logoCache))
	}
}
