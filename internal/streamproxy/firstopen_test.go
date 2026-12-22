package streamproxy

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/presets"
)

// firstOpenProxy is a proxy in front of upstream, with a counter of the
// failures it reported.
func firstOpenProxy(t *testing.T, budget time.Duration) (*Server, *atomic.Int32, func(url string) *http.Response) {
	t.Helper()
	s := New(presets.New(), silentLogger())
	s.client = &http.Client{} // bypass the SSRF guard for loopback
	s.firstOpenFor = budget
	var failures atomic.Int32
	s.SetOnUpstreamFailure(func(string, int) { failures.Add(1) })
	mux := http.NewServeMux()
	s.Register(mux)
	proxy := httptest.NewServer(mux)
	t.Cleanup(proxy.Close)
	return s, &failures, func(url string) *http.Response {
		t.Helper()
		resp, err := http.Get(proxy.URL + "/stream/raw?u=" + base64.RawURLEncoding.EncodeToString([]byte(url)))
		if err != nil {
			t.Fatalf("GET via proxy: %v", err)
		}
		t.Cleanup(func() { resp.Body.Close() })
		return resp
	}
}

// serveClip answers with a short finite file, so the proxy ends by itself.
func serveClip(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "audio/mpeg")
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Content-Length", "4")
	_, _ = io.WriteString(w, "clip")
}

// The broadcaster outage of 2026-12-22: the edge remembered from before the
// drop answers 503, the station's own address knows a server that is up.
func TestFirstFetchLeavesADeadRememberedEdge(t *testing.T) {
	t.Parallel()
	for _, code := range []int{http.StatusServiceUnavailable, http.StatusForbidden} {
		up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/edge" {
				w.WriteHeader(code)
				return
			}
			serveClip(w)
		}))
		defer up.Close()
		// No time for a second try: leaving the edge must not need any.
		s, failures, get := firstOpenProxy(t, 0)
		s.pinEdge(up.URL+"/station", up.URL+"/edge")
		if resp := get(up.URL + "/station"); resp.StatusCode != http.StatusOK {
			t.Errorf("edge answers %d: speaker got %d, want 200 from the station's own address", code, resp.StatusCode)
		}
		if n := failures.Load(); n != 0 {
			t.Errorf("edge answers %d: %d failures reported for a station that plays", code, n)
		}
	}
}

func TestFirstFetchTriesAPassing503Again(t *testing.T) {
	t.Parallel()
	var hits atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		serveClip(w)
	}))
	defer up.Close()
	_, failures, get := firstOpenProxy(t, firstOpenFor)
	if resp := get(up.URL + "/s"); resp.StatusCode != http.StatusOK {
		t.Fatalf("speaker got %d, want 200 from the second try", resp.StatusCode)
	}
	if failures.Load() != 0 {
		t.Error("the app was told the station failed although it plays")
	}
}

// A station that stays down is reported once, inside the app's six seconds.
func TestFirstFetchGivesUpInTimeForTheApp(t *testing.T) {
	t.Parallel()
	var hits atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer up.Close()
	_, failures, get := firstOpenProxy(t, firstOpenFor)
	started := time.Now()
	if resp := get(up.URL + "/s"); resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("speaker got %d, want 502", resp.StatusCode)
	}
	if took := time.Since(started); took > 5*time.Second {
		t.Errorf("the verdict took %v", took)
	}
	if hits.Load() < 3 || failures.Load() != 1 {
		t.Errorf("tries=%d failures=%d, want at least 3 tries and one report", hits.Load(), failures.Load())
	}
}

func TestFirstFetchDoesNotRetryAFinalVerdict(t *testing.T) {
	t.Parallel()
	var hits atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.NotFound(w, r)
	}))
	defer up.Close()
	_, failures, get := firstOpenProxy(t, firstOpenFor)
	get(up.URL + "/gone")
	if hits.Load() != 1 || failures.Load() != 1 {
		t.Errorf("tries=%d failures=%d for a 404, want 1 and 1", hits.Load(), failures.Load())
	}
}

// Mid-stream, an expired session on the remembered edge (403) is not the end
// of the station.
func TestReconnectKeepsGoingWhenOnlyTheEdgeRefuses(t *testing.T) {
	s := pinServer()
	a := &streamAttempt{s: s, url: "https://edge.example/x"}
	_, alive, err := a.refuse(&upstreamStatusError{Code: http.StatusForbidden}, "", "https://station.example/x")
	if !alive || isPermanentUpstream(err) {
		t.Errorf("alive=%v permanent=%v, want the reconnect to go on", alive, isPermanentUpstream(err))
	}
	if _, _, err = a.refuse(&upstreamStatusError{Code: http.StatusForbidden}, "", ""); !isPermanentUpstream(err) {
		t.Error("a 403 from the station itself must stay final")
	}
}

func TestDialAskingAgain(t *testing.T) {
	notFound := &net.DNSError{Err: "no such host", IsNotFound: true}
	ok, _ := net.Pipe()
	defer ok.Close()
	cases := []struct {
		name, addr string
		first      error
		asked      []string
	}{
		{"router denies the name once", "radio.example:443", notFound, []string{"radio.example:443", "radio.example.:443"}},
		{"lookup timed out", "radio.example:443", &net.DNSError{IsTimeout: true}, []string{"radio.example:443"}},
		{"refused is no lookup failure", "radio.example:443", errors.New("connection refused"), []string{"radio.example:443"}},
		{"a bare LAN name needs the search domain", "nas:80", notFound, []string{"nas:80"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var asked []string
			conn, err := dialAskingAgain(context.Background(), "tcp", c.addr, func(_ context.Context, _, addr string) (net.Conn, error) {
				asked = append(asked, addr)
				if len(asked) == 1 {
					return nil, c.first
				}
				return ok, nil
			})
			if len(asked) != len(c.asked) || asked[len(asked)-1] != c.asked[len(c.asked)-1] {
				t.Fatalf("asked %v, want %v", asked, c.asked)
			}
			if (len(asked) == 2) != (conn != nil && err == nil) {
				t.Errorf("conn=%v err=%v", conn, err)
			}
		})
	}
}
