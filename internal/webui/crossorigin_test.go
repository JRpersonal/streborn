package webui

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/JRpersonal/streborn/internal/webhooks"
)

// guardProbe sends one request through the same chain the agent serves
// (corsMiddleware around the cross-origin guard) and reports the status and
// whether the handler ran.
func guardProbe(t *testing.T, method, host, path string, hdr map[string]string) (int, bool) {
	t.Helper()
	ran := false
	inner := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		ran = true
		w.WriteHeader(http.StatusOK)
	})
	h := corsMiddleware(newCrossOriginGuard(slog.New(slog.NewTextHandler(io.Discard, nil))).handler(inner))
	r := httptest.NewRequest(method, "http://"+host+path, strings.NewReader(`{}`))
	r.Host = host
	r.RemoteAddr = "192.168.1.20:50000"
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return rec.Code, ran
}

func TestAnotherWebsiteCannotChangeTheSpeaker(t *testing.T) {
	cases := []struct {
		name   string
		method string
		host   string
		path   string
		hdr    map[string]string
	}{
		{"foreign origin POST", http.MethodPost, "192.168.1.10:8888", "/api/agent/reboot",
			map[string]string{"Origin": "https://example.org"}},
		{"foreign origin PUT", http.MethodPut, "192.168.1.10:8888", "/api/webhooks",
			map[string]string{"Origin": "http://evil.test"}},
		{"foreign origin DELETE", http.MethodDelete, "192.168.1.10:8888", "/api/presets/1",
			map[string]string{"Origin": "http://evil.test"}},
		{"null origin", http.MethodPost, "192.168.1.10:8888", "/api/agent/enable-ssh",
			map[string]string{"Origin": "null"}},
		{"another LAN page", http.MethodPost, "192.168.1.10:8888", "/api/agent/update",
			map[string]string{"Origin": "http://192.168.1.1"}},
		{"same host, other port", http.MethodPost, "192.168.1.10:8888", "/api/volume",
			map[string]string{"Origin": "http://192.168.1.10:8080"}},
		{"cross-site fetch metadata", http.MethodPost, "192.168.1.10:8888", "/api/agent/reboot",
			map[string]string{"Sec-Fetch-Site": "cross-site"}},
		{"same-site fetch metadata", http.MethodPost, "192.168.1.10:8888", "/api/agent/reboot",
			map[string]string{"Sec-Fetch-Site": "same-site", "Origin": "http://192.168.1.10:9000"}},
		{"look-alike app origin", http.MethodPost, "192.168.1.10:8888", "/api/agent/reboot",
			map[string]string{"Origin": "https://wails.localhost.evil.test"}},
		{"app origin on another port", http.MethodPost, "192.168.1.10:8888", "/api/agent/reboot",
			map[string]string{"Origin": "http://localhost:34116"}},
		{"forwarded host that does not match", http.MethodPost, "192.168.1.10:8888", "/api/volume",
			map[string]string{"Origin": "http://evil.test", "X-Forwarded-Host": "ha.example"}},
		{"forwarded host on a cross-site fetch", http.MethodPost, "192.168.1.10:8888", "/api/volume",
			map[string]string{"Origin": "http://ha.example", "X-Forwarded-Host": "ha.example", "Sec-Fetch-Site": "cross-site"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			code, ran := guardProbe(t, c.method, c.host, c.path, c.hdr)
			if code != http.StatusForbidden || ran {
				t.Fatalf("status %d, handler ran %v; want 403 before the handler", code, ran)
			}
		})
	}
}

func TestFirstPartyClientsStillReachTheSpeaker(t *testing.T) {
	cases := []struct {
		name   string
		method string
		host   string
		path   string
		hdr    map[string]string
	}{
		{"native client, no Origin", http.MethodPost, "192.168.1.10:8888", "/api/agent/reboot", nil},
		{"native client PUT", http.MethodPut, "192.168.1.10:8888", "/api/webhooks", nil},
		{"phone page on :8888", http.MethodPost, "192.168.1.10:8888", "/api/volume",
			map[string]string{"Origin": "http://192.168.1.10:8888"}},
		{"phone page on :17008", http.MethodPost, "192.168.1.10:17008", "/api/volume",
			map[string]string{"Origin": "http://192.168.1.10:17008"}},
		{"phone page by .local name", http.MethodPost, "kitchen.local:8888", "/api/presets/1",
			map[string]string{"Origin": "http://kitchen.local:8888"}},
		{"same-origin fetch metadata", http.MethodPost, "192.168.1.10:8888", "/api/volume",
			map[string]string{"Sec-Fetch-Site": "same-origin", "Origin": "http://192.168.1.10:8888"}},
		{"user typed it", http.MethodPost, "192.168.1.10:8888", "/api/volume",
			map[string]string{"Sec-Fetch-Site": "none"}},
		{"Windows app webview", http.MethodPost, "192.168.1.10:8888", "/api/agent/update",
			map[string]string{"Origin": "http://wails.localhost"}},
		{"Windows app webview, cross-site metadata", http.MethodPost, "192.168.1.10:8888", "/api/agent/update",
			map[string]string{"Origin": "http://wails.localhost", "Sec-Fetch-Site": "cross-site"}},
		{"macOS/Linux app webview", http.MethodPost, "192.168.1.10:8888", "/api/agent/update",
			map[string]string{"Origin": "wails://wails"}},
		{"wails dev server", http.MethodPost, "192.168.1.10:8888", "/api/agent/update",
			map[string]string{"Origin": "http://localhost:34115"}},
		{"wails dev window on Windows", http.MethodPost, "192.168.1.10:8888", "/api/box/mute",
			map[string]string{"Origin": "http://wails.localhost:34115", "Sec-Fetch-Site": "cross-site"}},
		{"wails dev window on macOS/Linux", http.MethodPost, "192.168.1.10:8888", "/api/box/mute",
			map[string]string{"Origin": "wails://wails.localhost:34115"}},
		{"another speaker's page asks for its self-update", http.MethodPost, "192.168.1.10:8888", selfUpdateAPIPath,
			map[string]string{"Origin": "http://192.168.1.11:8888"}},
		{"reverse proxy serving the page", http.MethodPost, "192.168.1.10:8888", "/api/volume",
			map[string]string{"Origin": "https://ha.example:8123", "X-Forwarded-Host": "ha.example:8123"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			code, ran := guardProbe(t, c.method, c.host, c.path, c.hdr)
			if code != http.StatusOK || !ran {
				t.Fatalf("status %d, handler ran %v; want it served", code, ran)
			}
		})
	}
}

// Reading stays as it was: a GET from any origin is served (CORS decides
// whether the page may read it), and a preflight keeps its own rules.
func TestCrossOriginGuardLeavesReadsAlone(t *testing.T) {
	for _, m := range []string{http.MethodGet, http.MethodHead} {
		code, ran := guardProbe(t, m, "192.168.1.10:8888", "/api/status",
			map[string]string{"Origin": "https://example.org", "Sec-Fetch-Site": "cross-site"})
		if code != http.StatusOK || !ran {
			t.Fatalf("%s: status %d, ran %v; want served", m, code, ran)
		}
	}
	code, _ := guardProbe(t, http.MethodOptions, "192.168.1.10:8888", "/api/agent/reboot",
		map[string]string{"Origin": "https://example.org"})
	if code != http.StatusForbidden {
		t.Fatalf("foreign preflight: %d, want corsMiddleware's 403", code)
	}
	code, _ = guardProbe(t, http.MethodOptions, "192.168.1.10:8888", "/api/agent/reboot",
		map[string]string{"Origin": "http://wails.localhost"})
	if code != http.StatusNoContent {
		t.Fatalf("app preflight: %d, want 204", code)
	}
}

func TestCrossOriginRefusalIsLoggedOncePerOrigin(t *testing.T) {
	var buf bytes.Buffer
	g := newCrossOriginGuard(slog.New(slog.NewTextHandler(&buf, nil)))
	h := g.handler(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	for i := 0; i < 5; i++ {
		r := httptest.NewRequest(http.MethodPost, "http://192.168.1.10:8888/api/volume", nil)
		r.Header.Set("Origin", "https://example.org")
		h.ServeHTTP(httptest.NewRecorder(), r)
	}
	if n := strings.Count(buf.String(), "refused a state-changing request"); n != 1 {
		t.Fatalf("logged %d times, want once per origin per minute:\n%s", n, buf.String())
	}
}

// enable-ssh wants a JSON request like /api/agent/ssh: a form or a bare POST
// is refused before anything is touched.
func TestEnableSSHNeedsAJSONRequest(t *testing.T) {
	s := New(":0", slog.New(slog.NewTextHandler(io.Discard, nil)))
	for _, ct := range []string{"", "application/x-www-form-urlencoded", "text/plain", "multipart/form-data; boundary=x"} {
		r := httptest.NewRequest(http.MethodPost, "/api/agent/enable-ssh", strings.NewReader("a=b"))
		r.RemoteAddr = "192.168.1.20:50000"
		if ct != "" {
			r.Header.Set("Content-Type", ct)
		}
		rec := httptest.NewRecorder()
		s.handleAgentEnableSSH(rec, r)
		if rec.Code != http.StatusUnsupportedMediaType {
			t.Fatalf("Content-Type %q: %d, want 415", ct, rec.Code)
		}
	}
}

// The webhook settings (reading included: a stored URL can hold a Home
// Assistant webhook id) and the test button answer only a request sent from
// the LAN directly. A request another STR speaker's webhook sends carries the
// webhook Via header and is refused like any proxied one.
func TestWebhookEndpointsAreLANOnly(t *testing.T) {
	store, err := webhooks.Load(filepath.Join(t.TempDir(), "webhooks.json"), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := New(":0", slog.New(slog.NewTextHandler(io.Discard, nil)))
	s.webhooks = store
	type call struct {
		method string
		path   string
		body   string
		fn     func(http.ResponseWriter, *http.Request)
	}
	calls := []call{
		{http.MethodGet, "/api/webhooks", "", s.handleWebhooks},
		{http.MethodPut, "/api/webhooks", `{}`, s.handleWebhooks},
		{http.MethodPost, "/api/webhooks/test", `{"url":"http://192.0.2.1/"}`, s.handleWebhooksTest},
	}
	refused := []struct {
		name   string
		remote string
		hdr    map[string]string
	}{
		{"internet caller", "203.0.113.9:4000", nil},
		{"through a proxy", "192.168.1.20:4000", map[string]string{"X-Forwarded-For": "203.0.113.9"}},
		{"another speaker's webhook", "192.168.1.11:4000", map[string]string{"Via": webhooks.ViaHeader}},
	}
	for _, c := range calls {
		for _, ref := range refused {
			r := httptest.NewRequest(c.method, c.path, strings.NewReader(c.body))
			r.RemoteAddr = ref.remote
			for k, v := range ref.hdr {
				r.Header.Set(k, v)
			}
			rec := httptest.NewRecorder()
			c.fn(rec, r)
			if rec.Code != http.StatusForbidden {
				t.Errorf("%s %s from %s: %d, want 403", c.method, c.path, ref.name, rec.Code)
			}
		}
	}
	r := httptest.NewRequest(http.MethodGet, "/api/webhooks", nil)
	r.RemoteAddr = "192.168.1.20:4000"
	rec := httptest.NewRecorder()
	s.handleWebhooks(rec, r)
	if rec.Code != http.StatusOK {
		t.Fatalf("LAN GET: %d, want 200", rec.Code)
	}
}
