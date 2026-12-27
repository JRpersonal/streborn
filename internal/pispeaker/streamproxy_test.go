package pispeaker

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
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
