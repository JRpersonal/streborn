package webui

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func guardHandlerProbe(t *testing.T, method, remote, host, path string, hdr map[string]string) (int, bool, string) {
	t.Helper()
	ran := false
	inner := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		ran = true
		w.WriteHeader(http.StatusOK)
	})
	h := GuardHandler(slog.New(slog.NewTextHandler(io.Discard, nil)), inner)
	req := httptest.NewRequest(method, "http://"+host+path, strings.NewReader(`{}`))
	req.Host = host
	req.RemoteAddr = remote
	req.Header.Set("Content-Type", "application/json")
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code, ran, rec.Body.String()
}

func TestGuardHandlerAllowsDirectLANFirstPartyRequests(t *testing.T) {
	cases := []struct {
		name, method, remote, host, path string
		hdr                              map[string]string
	}{
		{"LAN GET", http.MethodGet, "192.168.1.20:50000", "192.168.1.10:8888", "/api/status", nil},
		{"LAN native POST", http.MethodPost, "192.168.1.20:50000", "192.168.1.10:8888", "/api/play", nil},
		{"LAN phone page POST", http.MethodPost, "192.168.1.20:50000", "192.168.1.10:8888", "/api/play",
			map[string]string{"Origin": "http://192.168.1.10:8888", "Sec-Fetch-Site": "same-origin"}},
		{"LAN box API POST", http.MethodPost, "192.168.1.20:50000", "192.168.1.10:8090", "/volume", nil},
		{"localhost POST", http.MethodPost, "127.0.0.1:50000", "127.0.0.1:8888", "/api/play", nil},
		{"desktop app webview", http.MethodPost, "192.168.1.20:50000", "192.168.1.10:8888", "/api/play",
			map[string]string{"Origin": "wails://wails", "Sec-Fetch-Site": "cross-site"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			code, ran, body := guardHandlerProbe(t, c.method, c.remote, c.host, c.path, c.hdr)
			if code != http.StatusOK || !ran {
				t.Fatalf("status %d, handler ran %v, body %q; want served", code, ran, body)
			}
		})
	}
}

func TestGuardHandlerRefusesOffLANProxiedAndCrossOriginRequests(t *testing.T) {
	cases := []struct {
		name, method, remote, host, path string
		hdr                              map[string]string
		wantBody                         string
	}{
		{"off-LAN GET", http.MethodGet, "203.0.113.9:50000", "192.168.1.10:8888", "/api/status", nil, "local network"},
		{"off-LAN POST", http.MethodPost, "203.0.113.9:50000", "192.168.1.10:8888", "/api/play", nil, "local network"},
		{"proxied LAN GET", http.MethodGet, "192.168.1.20:50000", "192.168.1.10:8888", "/api/status",
			map[string]string{"X-Forwarded-For": "198.51.100.4"}, "X-Forwarded-For header"},
		{"proxied LAN box POST", http.MethodPost, "192.168.1.20:50000", "192.168.1.10:8090", "/volume",
			map[string]string{"Forwarded": "for=198.51.100.4"}, "Forwarded header"},
		{"foreign origin POST", http.MethodPost, "192.168.1.20:50000", "192.168.1.10:8888", "/api/play",
			map[string]string{"Origin": "https://example.org"}, "cross-origin"},
		{"cross-site fetch metadata", http.MethodPost, "192.168.1.20:50000", "192.168.1.10:8888", "/api/play",
			map[string]string{"Sec-Fetch-Site": "cross-site"}, "cross-origin"},
		{"other port origin", http.MethodPost, "192.168.1.20:50000", "192.168.1.10:8888", "/api/play",
			map[string]string{"Origin": "http://192.168.1.10:8080"}, "cross-origin"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			code, ran, body := guardHandlerProbe(t, c.method, c.remote, c.host, c.path, c.hdr)
			if code != http.StatusForbidden || ran {
				t.Fatalf("status %d, handler ran %v; want 403 before handler", code, ran)
			}
			if !strings.Contains(body, c.wantBody) {
				t.Errorf("refusal body %q missing %q", body, c.wantBody)
			}
		})
	}
}
