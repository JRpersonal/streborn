package pispeaker

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/netutil"
)

// Production wraps mpv/ffplay with the SSRF-guarded proxy: a stream URL that
// points at a loopback service must be refused before the inner player starts.
func TestGuardedPlayerBlocksLoopbackAndBadSchemes(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "stream")
	}))
	defer upstream.Close()
	inner := &fakePlayer{}
	gp, err := NewGuardedPlayer(inner, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("NewGuardedPlayer: %v", err)
	}
	defer func() { _ = gp.Close() }()

	for _, target := range []string{
		upstream.URL + "/radio",
		strings.Replace(upstream.URL, "127.0.0.1", "localhost", 1) + "/radio",
	} {
		err := gp.Play(context.Background(), target)
		if err == nil {
			t.Fatalf("Play(%q) succeeded; loopback must be refused", target)
		}
		if !strings.Contains(err.Error(), "blocked") && !strings.Contains(err.Error(), "refused") {
			t.Errorf("Play(%q) error = %v, want the SSRF block reason", target, err)
		}
	}
	if err := gp.Play(context.Background(), "file:///etc/passwd"); err == nil || !strings.Contains(err.Error(), "disallowed url scheme") {
		t.Errorf("Play(file://) error = %v, want disallowed scheme", err)
	}
	if inner.playCount() != 0 {
		t.Errorf("inner player was called for refused targets: %v", inner.plays)
	}
}

// The proxy is loopback-only, token-gated, rewrites the player URL and streams
// the upstream answer. The test clients reach a loopback httptest server; the
// production constructor above supplies the guarded clients.
func TestGuardedPlayerProxyStreamsAndCloses(t *testing.T) {
	body := strings.Repeat("radio-bytes-", 100)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/radio" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "audio/mpeg")
		w.Header().Set("icy-name", "Test Radio")
		w.Header().Set("Set-Cookie", "secret=1")
		_, _ = io.WriteString(w, body)
	}))
	defer upstream.Close()

	inner := &fakePlayer{}
	gp, err := newGuardedPlayerWithClients(inner, slog.New(slog.NewTextHandler(io.Discard, nil)), upstream.Client(), upstream.Client())
	if err != nil {
		t.Fatalf("newGuardedPlayerWithClients: %v", err)
	}
	defer func() { _ = gp.Close() }()
	client := upstream.Client()

	// A non-2xx preflight fails before the inner player runs.
	if err := gp.Play(context.Background(), upstream.URL+"/missing"); err == nil || !strings.Contains(err.Error(), "HTTP 404") {
		t.Fatalf("Play(404) error = %v, want HTTP 404", err)
	}
	if inner.playCount() != 0 {
		t.Fatalf("inner player ran after a failed preflight")
	}

	if err := gp.Play(context.Background(), upstream.URL+"/radio"); err != nil {
		t.Fatalf("Play: %v", err)
	}
	proxied := inner.lastPlay()
	if !strings.HasPrefix(proxied, "http://127.0.0.1:") || !strings.Contains(proxied, "/stream/") {
		t.Fatalf("inner player URL = %q, want loopback proxy URL", proxied)
	}
	if proxied == upstream.URL+"/radio" {
		t.Fatalf("inner player received the original upstream URL")
	}

	resp, err := client.Get(proxied)
	if err != nil {
		t.Fatalf("GET proxy: %v", err)
	}
	gotBody, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(gotBody) != body {
		t.Errorf("proxy response = %d with %d bytes, want 200 and %d bytes", resp.StatusCode, len(gotBody), len(body))
	}
	if ct := resp.Header.Get("Content-Type"); ct != "audio/mpeg" {
		t.Errorf("proxy Content-Type = %q", ct)
	}
	if icy := resp.Header.Get("Icy-Name"); icy != "Test Radio" {
		t.Errorf("proxy Icy-Name = %q", icy)
	}
	if cookie := resp.Header.Get("Set-Cookie"); cookie != "" {
		t.Errorf("proxy leaked upstream Set-Cookie header: %q", cookie)
	}

	bad := strings.Replace(proxied, "/stream/", "/stream/wrong-", 1)
	resp, err = client.Get(bad)
	if err != nil {
		t.Fatalf("GET wrong token: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("wrong token status = %d, want 404", resp.StatusCode)
	}

	if err := gp.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := client.Get(proxied); err == nil {
		t.Errorf("proxy still answers after Close")
	}
	if !inner.closed {
		t.Errorf("Close did not close the inner player")
	}
}

func allowOnlyUpstreamClient(t *testing.T, rawURL string) *http.Client {
	t.Helper()
	allowed := strings.TrimPrefix(strings.TrimPrefix(rawURL, "http://"), "https://")
	dialer := &net.Dialer{Timeout: 2 * time.Second}
	return &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if addr != allowed {
				return nil, &netutil.BlockedTargetError{IP: net.ParseIP("127.0.0.1")}
			}
			return dialer.DialContext(ctx, network, addr)
		},
	}}
}

func proxyBaseOf(proxyURL string) string {
	i := strings.Index(proxyURL, "/stream/")
	if i < 0 {
		return ""
	}
	return proxyURL[:i]
}

func playlistURIs(body string) []string {
	var out []string
	for _, raw := range strings.Split(body, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "#") {
			for {
				i := strings.Index(line, `URI="`)
				if i < 0 {
					break
				}
				rest := line[i+len(`URI="`):]
				j := strings.IndexByte(rest, '"')
				if j < 0 {
					break
				}
				out = append(out, rest[:j])
				line = rest[j+1:]
			}
			continue
		}
		out = append(out, line)
	}
	return out
}

// HLS playlists are rewritten so relative segments, init segments and keys all
// point at the local proxy, which fetches them through the guarded client.
func TestGuardedPlayerRewritesHLSPlaylist(t *testing.T) {
	assets := map[string]string{
		"/radio/init.mp4": "INIT",
		"/radio/key.bin":  "KEY",
		"/radio/seg1.ts":  "SEG1",
		"/radio/seg2.ts":  "SEG2",
	}
	var mu sync.Mutex
	hits := map[string]int{}
	const playlistBody = "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:6\n" +
		"#EXT-X-MAP:URI=\"init.mp4\"\n" +
		"#EXT-X-KEY:METHOD=AES-128,URI=\"key.bin\",IV=0x01\n" +
		"#EXTINF:6,\nseg1.ts\n" +
		"#EXTINF:6,\n/radio/seg2.ts\n"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits[r.URL.Path]++
		mu.Unlock()
		if r.URL.Path == "/radio/index.m3u8" {
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			if r.Header.Get("Range") != "" {
				w.Header().Set("Content-Range", fmt.Sprintf("bytes 0-%d/%d", len(playlistBody)-1, len(playlistBody)))
				w.WriteHeader(http.StatusPartialContent)
			}
			_, _ = io.WriteString(w, playlistBody)
			return
		}
		if body, ok := assets[r.URL.Path]; ok {
			w.Header().Set("Content-Type", "video/mp2t")
			_, _ = io.WriteString(w, body)
			return
		}
		http.NotFound(w, r)
	}))
	defer upstream.Close()

	inner := &fakePlayer{}
	gp, err := newGuardedPlayerWithClients(inner, slog.New(slog.NewTextHandler(io.Discard, nil)), upstream.Client(), allowOnlyUpstreamClient(t, upstream.URL))
	if err != nil {
		t.Fatalf("newGuardedPlayerWithClients: %v", err)
	}
	defer func() { _ = gp.Close() }()
	if err := gp.Play(context.Background(), upstream.URL+"/radio/index.m3u8"); err != nil {
		t.Fatalf("Play: %v", err)
	}
	client := upstream.Client()
	proxyPlaylist := inner.lastPlay()
	resp, err := client.Get(proxyPlaylist)
	if err != nil {
		t.Fatalf("GET playlist: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("playlist status = %d: %s", resp.StatusCode, body)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "application/vnd.apple.mpegurl" {
		t.Errorf("playlist Content-Type = %q", ct)
	}
	// A ranged playlist answer is rewritten too, never passed through raw.
	rreq, err := http.NewRequest(http.MethodGet, proxyPlaylist, nil)
	if err != nil {
		t.Fatalf("NewRequest range: %v", err)
	}
	rreq.Header.Set("Range", "bytes=0-")
	rresp, err := client.Do(rreq)
	if err != nil {
		t.Fatalf("GET ranged playlist: %v", err)
	}
	rbody, _ := io.ReadAll(rresp.Body)
	_ = rresp.Body.Close()
	if rresp.StatusCode != http.StatusOK || string(rbody) != string(body) || rresp.Header.Get("Content-Range") != "" {
		t.Errorf("ranged playlist = %d %q (Content-Range %q), want rewritten 200", rresp.StatusCode, rbody, rresp.Header.Get("Content-Range"))
	}
	for _, raw := range []string{"init.mp4", "key.bin", "seg1.ts", "seg2.ts"} {
		if strings.Contains(string(body), raw) {
			t.Errorf("rewritten playlist still exposes raw URI %q: %s", raw, body)
		}
	}
	uris := playlistURIs(string(body))
	wantBodies := []string{"INIT", "KEY", "SEG1", "SEG2"}
	if len(uris) != len(wantBodies) {
		t.Fatalf("rewritten playlist has %d URIs, want %d: %s", len(uris), len(wantBodies), body)
	}
	proxyBase := proxyBaseOf(proxyPlaylist)
	for i, uri := range uris {
		if !strings.HasPrefix(uri, proxyBase+"/stream/") {
			t.Errorf("URI %d = %q, want local proxy URL", i, uri)
			continue
		}
		resp, err := client.Get(uri)
		if err != nil {
			t.Fatalf("GET proxied URI %d: %v", i, err)
		}
		got, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK || string(got) != wantBodies[i] {
			t.Errorf("proxied URI %d = %d %q, want 200 %q", i, resp.StatusCode, got, wantBodies[i])
		}
	}
	mu.Lock()
	defer mu.Unlock()
	for path := range assets {
		if hits[path] != 1 {
			t.Errorf("asset %s fetched %d times, want 1", path, hits[path])
		}
	}
}

func TestGuardedPlayerRewritesM3UAndPLS(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/list.m3u":
			w.Header().Set("Content-Type", "audio/x-mpegurl")
			_, _ = io.WriteString(w, "#EXTM3U\n#EXTINF:-1,Station\nstream.mp3\n")
		case "/list.pls":
			w.Header().Set("Content-Type", "audio/x-scpls")
			_, _ = io.WriteString(w, "[playlist]\nNumberOfEntries=1\nFile1=stream.mp3\nTitle1=Station\n")
		case "/stream.mp3":
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = io.WriteString(w, "MP3-DATA")
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	inner := &fakePlayer{}
	gp, err := newGuardedPlayerWithClients(inner, slog.New(slog.NewTextHandler(io.Discard, nil)), upstream.Client(), allowOnlyUpstreamClient(t, upstream.URL))
	if err != nil {
		t.Fatalf("newGuardedPlayerWithClients: %v", err)
	}
	defer func() { _ = gp.Close() }()
	client := upstream.Client()

	for _, tc := range []struct{ name, path string }{
		{"m3u", "/list.m3u"},
		{"pls", "/list.pls"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := gp.Play(context.Background(), upstream.URL+tc.path); err != nil {
				t.Fatalf("Play: %v", err)
			}
			proxyPlaylist := inner.lastPlay()
			resp, err := client.Get(proxyPlaylist)
			if err != nil {
				t.Fatalf("GET playlist: %v", err)
			}
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("playlist status = %d: %s", resp.StatusCode, body)
			}
			var uri string
			if tc.name == "pls" {
				lines := strings.Split(string(body), "\n")
				if len(lines) < 4 || lines[0] != "[playlist]" || lines[1] != "NumberOfEntries=1" || lines[3] != "Title1=Station" {
					t.Errorf("rewritten PLS changed its metadata lines: %q", body)
				}
				for _, line := range lines {
					if v, ok := strings.CutPrefix(strings.TrimSpace(line), "File1="); ok {
						uri = v
					}
				}
			} else if uris := playlistURIs(string(body)); len(uris) == 1 {
				uri = uris[0]
			}
			if !strings.HasPrefix(uri, proxyBaseOf(proxyPlaylist)+"/stream/") {
				t.Fatalf("rewritten playlist URI = %q: %s", uri, body)
			}
			resp, err = client.Get(uri)
			if err != nil {
				t.Fatalf("GET proxied stream: %v", err)
			}
			got, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusOK || string(got) != "MP3-DATA" {
				t.Errorf("proxied stream = %d %q", resp.StatusCode, got)
			}
		})
	}
}

// A loopback URL inside a playlist must never reach the player directly: the
// playlist is rewritten and the guarded stream client refuses the fetch.
func TestGuardedPlayerBlocksLoopbackInPlaylist(t *testing.T) {
	cases := []struct{ name, path, ct, bodyFmt string }{
		{"m3u segment", "/list.m3u", "audio/x-mpegurl", "#EXTM3U\n#EXTINF:-1,Evil\n%s/secret\n"},
		{"hls key", "/list.m3u8", "application/vnd.apple.mpegurl", "#EXTM3U\n#EXT-X-KEY:METHOD=AES-128,URI=\"%s/key.bin\"\n#EXTINF:6,\nseg.ts\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var secretHits atomic.Int32
			secret := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				secretHits.Add(1)
				_, _ = io.WriteString(w, "SECRET")
			}))
			defer secret.Close()
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == tc.path {
					w.Header().Set("Content-Type", tc.ct)
					_, _ = io.WriteString(w, fmt.Sprintf(tc.bodyFmt, secret.URL))
					return
				}
				http.NotFound(w, r)
			}))
			defer upstream.Close()

			inner := &fakePlayer{}
			gp, err := newGuardedPlayerWithClients(inner, slog.New(slog.NewTextHandler(io.Discard, nil)), upstream.Client(), allowOnlyUpstreamClient(t, upstream.URL))
			if err != nil {
				t.Fatalf("newGuardedPlayerWithClients: %v", err)
			}
			defer func() { _ = gp.Close() }()
			if err := gp.Play(context.Background(), upstream.URL+tc.path); err != nil {
				t.Fatalf("Play: %v", err)
			}
			client := upstream.Client()
			resp, err := client.Get(inner.lastPlay())
			if err != nil {
				t.Fatalf("GET playlist: %v", err)
			}
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("playlist status = %d: %s", resp.StatusCode, body)
			}
			if strings.Contains(string(body), secret.URL) {
				t.Fatalf("rewritten playlist exposes raw loopback URL: %s", body)
			}
			uris := playlistURIs(string(body))
			if len(uris) == 0 {
				t.Fatalf("rewritten playlist has no URIs: %s", body)
			}
			resp, err = client.Get(uris[0])
			if err != nil {
				t.Fatalf("GET proxied loopback URI: %v", err)
			}
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusBadGateway {
				t.Errorf("proxied loopback URI status = %d, want 502", resp.StatusCode)
			}
			if secretHits.Load() != 0 {
				t.Errorf("loopback service was reached %d times", secretHits.Load())
			}
		})
	}
}

func TestGuardedPlayerForwardsRangeHeaders(t *testing.T) {
	var mu sync.Mutex
	var gotRange, gotIfRange string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/track.mp3" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "audio/mpeg")
		w.Header().Set("Accept-Ranges", "bytes")
		if rng := r.Header.Get("Range"); rng != "" {
			mu.Lock()
			gotRange = rng
			gotIfRange = r.Header.Get("If-Range")
			mu.Unlock()
			w.Header().Set("Content-Range", "bytes 10-19/100")
			w.WriteHeader(http.StatusPartialContent)
			_, _ = io.WriteString(w, "0123456789")
			return
		}
		_, _ = io.WriteString(w, strings.Repeat("x", 100))
	}))
	defer upstream.Close()

	inner := &fakePlayer{}
	gp, err := newGuardedPlayerWithClients(inner, slog.New(slog.NewTextHandler(io.Discard, nil)), upstream.Client(), upstream.Client())
	if err != nil {
		t.Fatalf("newGuardedPlayerWithClients: %v", err)
	}
	defer func() { _ = gp.Close() }()
	if err := gp.Play(context.Background(), upstream.URL+"/track.mp3"); err != nil {
		t.Fatalf("Play: %v", err)
	}
	req, err := http.NewRequest(http.MethodGet, inner.lastPlay(), nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.Header.Set("Range", "bytes=10-19")
	req.Header.Set("If-Range", `"etag-1"`)
	resp, err := upstream.Client().Do(req)
	if err != nil {
		t.Fatalf("GET range: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent || string(body) != "0123456789" {
		t.Errorf("range response = %d %q", resp.StatusCode, body)
	}
	if cr := resp.Header.Get("Content-Range"); cr != "bytes 10-19/100" {
		t.Errorf("Content-Range = %q", cr)
	}
	if ar := resp.Header.Get("Accept-Ranges"); ar != "bytes" {
		t.Errorf("Accept-Ranges = %q", ar)
	}
	mu.Lock()
	defer mu.Unlock()
	if gotRange != "bytes=10-19" || gotIfRange != `"etag-1"` {
		t.Errorf("upstream saw Range %q If-Range %q", gotRange, gotIfRange)
	}
}

// Legacy SHOUTcast stations answer "ICY 200 OK". Both the probe and the stream
// fetch pass through the shared ICY connection wrapper.
func TestGuardedPlayerAcceptsICYStatusLine(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				br := bufio.NewReader(c)
				for {
					line, err := br.ReadString('\n')
					if err != nil || line == "\r\n" {
						break
					}
				}
				_, _ = io.WriteString(c, "ICY 200 OK\r\nContent-Type: audio/mpeg\r\nicy-name: Old Radio\r\n\r\nICY-AUDIO")
			}(conn)
		}
	}()

	icyClient := func() *http.Client {
		d := &net.Dialer{Timeout: 2 * time.Second}
		return &http.Client{Transport: &http.Transport{DialContext: withICY(d.DialContext)}}
	}
	inner := &fakePlayer{}
	gp, err := newGuardedPlayerWithClients(inner, slog.New(slog.NewTextHandler(io.Discard, nil)), icyClient(), icyClient())
	if err != nil {
		t.Fatalf("newGuardedPlayerWithClients: %v", err)
	}
	defer func() { _ = gp.Close() }()
	if err := gp.Play(context.Background(), "http://"+ln.Addr().String()+"/old"); err != nil {
		t.Fatalf("Play ICY station: %v", err)
	}
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get(inner.lastPlay())
	if err != nil {
		t.Fatalf("GET proxied ICY stream: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "ICY-AUDIO" {
		t.Errorf("ICY proxy response = %d %q", resp.StatusCode, body)
	}
}
