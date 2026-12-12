package webui

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// The two write-capable debug endpoints must be invisible unless explicitly
// switched on. One removes and rewrites preset slots, the other redirects the
// speaker's cloud traffic to another machine; both sit on port 8888, reachable
// from anywhere on the owner's LAN.
func TestWriteCapableDebugEndpointsAreOffByDefault(t *testing.T) {
	t.Setenv("STR_DEV_TOOLS", "")
	if devToolsEnabled() {
		t.Skip("a devtools marker exists on this machine; the default cannot be observed here")
	}

	s := New(":0", slog.New(slog.NewTextHandler(io.Discard, nil)))
	cases := []struct {
		path string
		body string
		fn   func(http.ResponseWriter, *http.Request)
	}{
		{"/api/debug/native-preset-probe", `{"slot":6}`, s.handleNativeProbe},
		{"/api/debug/marge-lab", `{"target":"192.168.0.2:9080"}`, s.handleMargeLab},
		{"/api/debug/probe?url=http://192.0.2.1/", ``, s.handleDebugProbe},
		{"/api/debug/hold-save-test", `{"acceptAppKeys":true}`, s.handleHoldSaveTest},
	}
	for _, c := range cases {
		t.Run(c.path, func(t *testing.T) {
			for _, method := range []string{http.MethodGet, http.MethodPost} {
				req := httptest.NewRequest(method, c.path, strings.NewReader(c.body))
				req.RemoteAddr = "127.0.0.1:40000"
				w := httptest.NewRecorder()
				c.fn(w, req)
				if w.Code != http.StatusNotFound {
					t.Fatalf("%s %s answered %d, want 404 so it is not even discoverable", method, c.path, w.Code)
				}
			}
		})
	}

	// The read-only state endpoint must stay available: diagnostic bundles are
	// built from it, and gating it would blind every support case.
	w := httptest.NewRecorder()
	s.handleDebugState(w, httptest.NewRequest(http.MethodGet, "/api/debug/state", nil))
	if w.Code == http.StatusNotFound {
		t.Fatal("/api/debug/state must remain reachable; bundles depend on it")
	}
}

// The developer endpoints take an optional body: a bare POST means the
// defaults (clear the relay, probe slot 6). A body that is there and broken is
// refused before anything happens.
func TestDevToolsEndpointsTakeAnEmptyBodyButNotABrokenOne(t *testing.T) {
	t.Setenv("STR_DEV_TOOLS", "1")
	s := New(":0", slog.New(slog.NewTextHandler(io.Discard, nil)))
	var targets []string
	s.margeForward = func(target string) error {
		targets = append(targets, target)
		return nil
	}
	post := func(path string, fn func(http.ResponseWriter, *http.Request), body string) int {
		w := httptest.NewRecorder()
		fn(w, httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)))
		return w.Code
	}

	if code := post("/api/debug/marge-lab", s.handleMargeLab, ""); code != http.StatusOK {
		t.Fatalf("bare POST to marge-lab: %d, want 200 (clears the relay)", code)
	}
	if code := post("/api/debug/marge-lab", s.handleMargeLab, `{"target":`); code != http.StatusBadRequest {
		t.Fatalf("broken marge-lab body: %d, want 400", code)
	}
	if len(targets) != 1 || targets[0] != "" {
		t.Fatalf("forward calls = %q, want one empty clear from the bare POST only", targets)
	}

	// No presets store in this server: a bare body gets as far as that check
	// (503), a broken one is refused before it (400).
	if code := post("/api/debug/native-preset-probe", s.handleNativeProbe, ""); code != http.StatusServiceUnavailable {
		t.Fatalf("bare POST to native-preset-probe: %d, want 503", code)
	}
	if code := post("/api/debug/native-preset-probe", s.handleNativeProbe, `{"slot":`); code != http.StatusBadRequest {
		t.Fatalf("broken native-preset-probe body: %d, want 400", code)
	}
}

func TestDevToolsOptIn(t *testing.T) {
	t.Setenv("STR_DEV_TOOLS", "1")
	if !devToolsEnabled() {
		t.Fatal("STR_DEV_TOOLS=1 must enable the development endpoints")
	}
	t.Setenv("STR_DEV_TOOLS", "0")
	if devToolsEnabled() {
		t.Fatal("STR_DEV_TOOLS=0 must not enable them")
	}
}

// With the developer switch on, the hold-to-save test switch still answers
// only a request sent from the LAN directly.
func TestHoldSaveTestSwitchIsLANOnlyEvenWithDevTools(t *testing.T) {
	t.Setenv("STR_DEV_TOOLS", "1")
	s := New(":0", slog.New(slog.NewTextHandler(io.Discard, nil)))
	calls := 0
	s.SetHoldSaveTestFn(func(bool, time.Duration) time.Time {
		calls++
		return time.Now()
	})
	post := func(remote string, hdr map[string]string) int {
		req := httptest.NewRequest(http.MethodPost, "/api/debug/hold-save-test", strings.NewReader(`{"acceptAppKeys":true}`))
		req.RemoteAddr = remote
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		s.handleHoldSaveTest(w, req)
		return w.Code
	}
	if code := post("203.0.113.9:4000", nil); code != http.StatusForbidden {
		t.Fatalf("non-LAN caller: %d, want 403", code)
	}
	if code := post("192.168.1.20:4000", map[string]string{"X-Forwarded-For": "203.0.113.9"}); code != http.StatusForbidden {
		t.Fatalf("proxied caller: %d, want 403", code)
	}
	if calls != 0 {
		t.Fatalf("switch flipped %d times by refused callers", calls)
	}
	if code := post("192.168.1.20:4000", nil); code != http.StatusOK {
		t.Fatalf("LAN caller: %d, want 200", code)
	}
}
