package stationicon

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func mustURL(t *testing.T, s string) *url.URL {
	t.Helper()
	u, err := url.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// pngOf returns the first bytes of a PNG of the given size: enough for
// ImageEdge to read its header.
func pngOf(w, h int) []byte {
	b := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\x0dIHDR")
	b = binary.BigEndian.AppendUint32(b, uint32(w))
	b = binary.BigEndian.AppendUint32(b, uint32(h))
	return append(b, 8, 6, 0, 0, 0, 0, 0, 0, 0)
}

// The page from the report (WDR 2, 2026-12-10), reduced to its head: the
// 180 px apple-touch-icon wins over the 32 and 16 px favicons, and the
// relative href resolves against the page the redirect ended on.
func TestParsePagePicksTheLargeTouchIcon(t *testing.T) {
	page := `<!DOCTYPE html><html><head>
<link rel="apple-touch-icon" sizes="180x180" href="/resources-v5.184.1/img/favicon/apple-touch-icon.png">
<link rel="icon" type="image/png" href="/resources-v5.184.1/img/favicon/favicon-32x32.png" sizes="32x32">
<link rel="icon" type="image/png" href="/resources-v5.184.1/img/favicon/favicon-16x16.png" sizes="16x16">
<link rel="manifest" href="/resources-v5.184.1/img/favicon/manifest.json">
<link rel="shortcut icon" href="/resources-v5.184.1/img/favicon/favicon.ico">
</head><body></body></html>`
	icons, manifest := ParsePage([]byte(page), mustURL(t, "https://www1.wdr.de/radio/wdr2/index.html"))
	if len(icons) != 1 || icons[0].URL != "https://www1.wdr.de/resources-v5.184.1/img/favicon/apple-touch-icon.png" || icons[0].Size != 180 {
		t.Fatalf("icons = %+v, want only the 180 px apple-touch-icon", icons)
	}
	if manifest != "https://www1.wdr.de/resources-v5.184.1/img/favicon/manifest.json" {
		t.Errorf("manifest = %q", manifest)
	}
}

func TestParsePageHrefsAndSizes(t *testing.T) {
	base := mustURL(t, "https://radio.example/de/start.html")
	cases := []struct {
		name string
		page string
		want []string
	}{
		{"absolute https", `<link rel="apple-touch-icon" href="https://cdn.example/touch.png">`, []string{"https://cdn.example/touch.png"}},
		{"protocol-relative", `<link rel=apple-touch-icon href=//cdn.example/t.png>`, []string{"https://cdn.example/t.png"}},
		{"relative to the page directory", `<LINK REL="apple-touch-icon" HREF="img/t.png">`, []string{"https://radio.example/de/img/t.png"}},
		{"base href", `<base href="https://static.example/assets/"><link rel="apple-touch-icon" href="t.png">`, []string{"https://static.example/assets/t.png"}},
		{"escaped ampersand", `<link rel="apple-touch-icon" href="/t.png?a=1&amp;b=2">`, []string{"https://radio.example/t.png?a=1&b=2"}},
		{"http icon is mixed content", `<link rel="apple-touch-icon" href="http://radio.example/t.png">`, nil},
		{"data URI", `<link rel="apple-touch-icon" href="data:image/png;base64,AAAA">`, nil},
		{"icon without sizes is assumed small", `<link rel="icon" href="/favicon.png">`, nil},
		{"icon with a large size", `<link rel="icon" sizes="192x192" href="/i192.png">`, []string{"https://radio.example/i192.png"}},
		{"size under the minimum", `<link rel="apple-touch-icon" sizes="76x76" href="/t76.png">`, nil},
		{"several sizes in one attribute", `<link rel="icon" sizes="16x16 32x32 256x256" href="/multi.ico">`, []string{"https://radio.example/multi.ico"}},
		{"svg is left out", `<link rel="icon" type="image/svg+xml" sizes="any" href="/logo.svg">`, nil},
		{"svg by extension", `<link rel="apple-touch-icon" href="/logo.svg">`, nil},
		{"mask-icon is not an icon", `<link rel="mask-icon" href="/pin.png" sizes="512x512">`, nil},
		{"commented out", `<!-- <link rel="apple-touch-icon" href="/old.png"> -->`, nil},
		{"after the head does not count", `</head><body><link rel="apple-touch-icon" href="/late.png">`, nil},
		{"precomposed", `<link rel="apple-touch-icon-precomposed" sizes="152x152" href="/p.png">`, []string{"https://radio.example/p.png"}},
		{
			"largest first",
			`<link rel="icon" sizes="192x192" href="/192.png"><link rel="apple-touch-icon" sizes="180x180" href="/180.png"><link rel="icon" sizes="512x512" href="/512.png">`,
			[]string{"https://radio.example/512.png", "https://radio.example/192.png", "https://radio.example/180.png"},
		},
		{"no icon at all", `<html><head><title>Radio</title></head></html>`, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			icons, _ := ParsePage([]byte(c.page), base)
			var got []string
			for _, ic := range icons {
				got = append(got, ic.URL)
			}
			if strings.Join(got, " ") != strings.Join(c.want, " ") {
				t.Errorf("got %v, want %v", got, c.want)
			}
		})
	}
}

func TestParseManifest(t *testing.T) {
	body := `{"icons":[
		{"src":"icon-96.png","sizes":"96x96"},
		{"src":"icon-mask-512.png","sizes":"512x512","purpose":"maskable"},
		{"src":"icon-mono.png","sizes":"512x512","purpose":"monochrome"},
		{"src":"icon-192.png","sizes":"192x192","type":"image/png"},
		{"src":"logo.svg","sizes":"any","type":"image/svg+xml"},
		{"src":"http://plain.example/i.png","sizes":"256x256"}
	]}`
	got := ParseManifest([]byte(body), mustURL(t, "https://radio.example/static/manifest.json"))
	var urls []string
	for _, ic := range got {
		urls = append(urls, ic.URL)
	}
	want := "https://radio.example/static/icon-192.png https://radio.example/static/icon-mask-512.png"
	if strings.Join(urls, " ") != want {
		t.Errorf("got %v, want %s (plain icons before maskable ones, no monochrome, svg or http)", urls, want)
	}
	if ParseManifest([]byte("not json"), mustURL(t, "https://radio.example/m.json")) != nil {
		t.Error("a broken manifest must give no icons")
	}
}

func TestEligible(t *testing.T) {
	for host, want := range map[string]bool{
		"wdr2.de":             true,
		"www.radio.example":   true,
		"":                    false,
		"localhost":           false,
		"192.0.2.1":           false,
		"radio.ddns.net":      false,
		"nas.local":           false,
		"box.fritz.box":       false,
		"radio.example:8443":  false,
		"radio.example/path":  false,
		"user@radio.example":  false,
		"stream.dyndns.org":   false,
		"WWW.Radio.Example.":  true,
		"radio.example\\evil": false,
	} {
		if got := Eligible(host); got != want {
			t.Errorf("Eligible(%q) = %v, want %v", host, got, want)
		}
	}
	if got := HostOf("http://WDR2.de/"); got != "wdr2.de" {
		t.Errorf("HostOf = %q", got)
	}
	if got := HostOf("ftp://wdr2.de/"); got != "" {
		t.Errorf("HostOf(ftp) = %q", got)
	}
}

func TestImageEdge(t *testing.T) {
	if e, ok := ImageEdge(pngOf(180, 180)); !ok || e != 180 {
		t.Errorf("png: %d %v", e, ok)
	}
	ico := []byte{0, 0, 1, 0, 2, 0}
	ico = append(ico, 16, 16, 0, 0, 1, 0, 32, 0, 0, 0, 0, 0, 0, 0, 0, 0)
	ico = append(ico, 0, 0, 0, 0, 1, 0, 32, 0, 0, 0, 0, 0, 0, 0, 0, 0) // 0 = 256
	if e, ok := ImageEdge(ico); !ok || e != 256 {
		t.Errorf("ico: %d %v", e, ok)
	}
	if _, ok := ImageEdge([]byte{0xFF, 0xD8, 0xFF, 0xE0}); ok {
		t.Error("a JPEG's size is not read from its first bytes")
	}
}

// site is a fake web: path -> response.
type resp struct {
	status int
	ctype  string
	body   []byte
	err    error
}

func siteClient(pages map[string]resp, hits *[]string) *http.Client {
	var mu sync.Mutex
	return &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		*hits = append(*hits, r.URL.String())
		mu.Unlock()
		p, ok := pages[r.URL.String()]
		if !ok {
			p = resp{status: http.StatusNotFound, ctype: "text/html"}
		}
		if p.err != nil {
			return nil, p.err
		}
		return &http.Response{StatusCode: p.status, Header: http.Header{"Content-Type": []string{p.ctype}},
			Body: io.NopCloser(bytes.NewReader(p.body)), Request: r}, nil
	})}
}

func TestFind(t *testing.T) {
	const home = "https://radio.example/"
	cases := []struct {
		name     string
		pages    map[string]resp
		want     string
		answered bool
	}{
		{
			name: "touch icon",
			pages: map[string]resp{
				home:                          {200, "text/html; charset=utf-8", []byte(`<head><link rel="apple-touch-icon" href="/t.png"></head>`), nil},
				"https://radio.example/t.png": {200, "image/png", pngOf(180, 180), nil},
			},
			want: "https://radio.example/t.png", answered: true,
		},
		{
			name: "the largest is broken, the next one serves",
			pages: map[string]resp{
				home:                            {200, "text/html", []byte(`<link rel="icon" sizes="512x512" href="/512.png"><link rel="apple-touch-icon" href="/180.png">`), nil},
				"https://radio.example/512.png": {200, "text/html", []byte("<html>soft 404</html>"), nil},
				"https://radio.example/180.png": {200, "image/png", pngOf(180, 180), nil},
			},
			want: "https://radio.example/180.png", answered: true,
		},
		{
			name: "declared large, really small",
			pages: map[string]resp{
				home:                          {200, "text/html", []byte(`<link rel="apple-touch-icon" href="/t.png">`), nil},
				"https://radio.example/t.png": {200, "image/png", pngOf(57, 57), nil},
			},
			want: "", answered: true,
		},
		{
			name: "manifest when the page head has nothing large",
			pages: map[string]resp{
				home:                             {200, "text/html", []byte(`<link rel="icon" href="/f.ico"><link rel="manifest" href="/m.json">`), nil},
				"https://radio.example/m.json":   {200, "application/manifest+json", []byte(`{"icons":[{"src":"/i192.png","sizes":"192x192"}]}`), nil},
				"https://radio.example/i192.png": {200, "image/png", pngOf(192, 192), nil},
			},
			want: "https://radio.example/i192.png", answered: true,
		},
		{
			name:  "no icon",
			pages: map[string]resp{home: {200, "text/html", []byte(`<html><head><title>x</title></head></html>`), nil}},
			want:  "", answered: true,
		},
		{
			name:  "not a web page",
			pages: map[string]resp{home: {200, "audio/mpeg", []byte(`<link rel="apple-touch-icon" href="/t.png">`), nil}},
			want:  "", answered: true,
		},
		{
			name:  "page not found",
			pages: map[string]resp{home: {404, "text/html", nil, nil}},
			want:  "", answered: true,
		},
		{
			name:  "server error is asked again later",
			pages: map[string]resp{home: {503, "text/html", nil, nil}},
			want:  "", answered: false,
		},
		{
			name:  "timeout is asked again later",
			pages: map[string]resp{home: {err: context.DeadlineExceeded}},
			want:  "", answered: false,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var hits []string
			got, answered := Find(context.Background(), siteClient(c.pages, &hits), "radio.example", "test")
			if got != c.want || answered != c.answered {
				t.Errorf("got %q answered=%v, want %q answered=%v (requests %v)", got, answered, c.want, c.answered, hits)
			}
		})
	}
}

// A shared or dynamic-DNS host is never asked: its page is the provider's.
func TestFindNeverAsksASharedHost(t *testing.T) {
	var hits []string
	if got, _ := Find(context.Background(), siteClient(nil, &hits), "radio.ddns.net", "test"); got != "" || len(hits) != 0 {
		t.Errorf("got %q after %v", got, hits)
	}
}

// The page is read only up to the end of its head, at most MaxPageBytes.
func TestFindReadsOnlyTheHead(t *testing.T) {
	head := `<head><link rel="apple-touch-icon" href="/t.png"></head>`
	var read atomic.Int64
	body := &countingReader{r: io.MultiReader(strings.NewReader(head), &endless{}), n: &read}
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/" {
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"text/html"}}, Body: io.NopCloser(body), Request: r}, nil
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"image/png"}}, Body: io.NopCloser(bytes.NewReader(pngOf(180, 180))), Request: r}, nil
	})}
	if got, _ := Find(context.Background(), client, "radio.example", "test"); got != "https://radio.example/t.png" {
		t.Fatalf("got %q", got)
	}
	if read.Load() > 32<<10 {
		t.Errorf("read %d bytes of a page whose head ends after %d", read.Load(), len(head))
	}

	// A page whose head never ends is cut at MaxPageBytes.
	read.Store(0)
	body = &countingReader{r: &endless{}, n: &read}
	_, _ = Find(context.Background(), client, "radio.example", "test")
	if read.Load() > MaxPageBytes {
		t.Errorf("read %d bytes, the cap is %d", read.Load(), MaxPageBytes)
	}
}

type endless struct{}

func (*endless) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 'x'
	}
	return len(p), nil
}

type countingReader struct {
	r io.Reader
	n *atomic.Int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n.Add(int64(n))
	return n, err
}

func TestCacheLooksUpOnceAndRetriesUnsettled(t *testing.T) {
	var calls atomic.Int32
	answer := func(context.Context, string) (string, bool) {
		calls.Add(1)
		return "https://radio.example/t.png", true
	}
	c := NewCache(answer, time.Hour, time.Minute, 2)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if got, _ := c.Lookup(context.Background(), "Radio.Example"); got != "https://radio.example/t.png" {
				t.Errorf("got %q", got)
			}
		}()
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Errorf("%d lookups, want 1", calls.Load())
	}

	// An unsettled answer is kept only for the retry time.
	var tries atomic.Int32
	flaky := NewCache(func(context.Context, string) (string, bool) { tries.Add(1); return "", false }, time.Hour, -time.Second, 1)
	flaky.Lookup(context.Background(), "radio.example")
	flaky.Lookup(context.Background(), "radio.example")
	if tries.Load() != 2 {
		t.Errorf("unsettled answer: %d lookups, want 2", tries.Load())
	}

	// Ineligible hosts never reach the lookup.
	if got, _ := c.Lookup(context.Background(), "stream.ddns.net"); got != "" {
		t.Errorf("shared host got %q", got)
	}
}
