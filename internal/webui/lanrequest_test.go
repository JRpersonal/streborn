package webui

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func lanReq(remote string, hdr map[string]string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/api/agent/ssh", nil)
	r.RemoteAddr = remote
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	return r
}

func TestIsLocalRequestAcceptsAPlainLANCaller(t *testing.T) {
	for _, addr := range []string{"192.168.1.20:5000", "10.0.0.7:41000", "127.0.0.1:9000"} {
		if !isLocalRequest(lanReq(addr, nil)) {
			t.Errorf("%s without proxy headers was refused", addr)
		}
	}
}

func TestIsLocalRequestRefusesTheInternet(t *testing.T) {
	if isLocalRequest(lanReq("203.0.113.9:5000", nil)) {
		t.Error("a public caller was let in")
	}
}

// Discussion #2168: a reverse proxy on the LAN forwards internet visitors from
// a LAN address. Every header a proxy, tunnel or CDN adds must get them refused.
func TestIsLocalRequestRefusesAnythingThatCameThroughAProxy(t *testing.T) {
	for _, h := range proxyHeaders {
		if isLocalRequest(lanReq("192.168.1.2:443", map[string]string{h: "198.51.100.4"})) {
			t.Errorf("a LAN request carrying %s was let in", h)
		}
	}
}

// The switch that opens SSH on the speaker is the endpoint #2168 was about.
func TestTheSSHSwitchRefusesAProxiedLANCaller(t *testing.T) {
	useTempNAND(t)
	s := quietServer("127.0.0.1")
	r := httptest.NewRequest(http.MethodPost, "/api/agent/ssh", strings.NewReader(`{"persistent":true}`))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Forwarded-For", "198.51.100.4")
	r.RemoteAddr = "192.168.1.2:5000"
	w := httptest.NewRecorder()
	s.handleAgentSSH(w, r)
	if w.Code != http.StatusForbidden {
		t.Errorf("status %d through a proxy, want 403", w.Code)
	}
}

// Every LAN-only handler must ask the request gate, not the address alone, or
// the next endpoint added is open through a proxy again.
func TestNoHandlerGatesOnTheAddressAlone(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "lanrequest.go" {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(src), "isLocalLAN(r.RemoteAddr)") {
			t.Errorf("%s gates on isLocalLAN(r.RemoteAddr); use isLocalRequest(r)", f)
		}
	}
}

// A LAN caller refused for a proxy header is told so, not sent looking for a
// network problem (#2352, Home Assistant Ingress).
func TestAProxyRefusalNamesTheHeader(t *testing.T) {
	useTempNAND(t)
	s := quietServer("127.0.0.1")
	r := httptest.NewRequest(http.MethodPost, "/api/agent/ssh", strings.NewReader(`{"persistent":true}`))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Forwarded-For", "192.168.1.9")
	r.RemoteAddr = "192.168.1.2:5000"
	w := httptest.NewRecorder()
	s.handleAgentSSH(w, r)
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "X-Forwarded-For header") {
		t.Errorf("status %d body %q, want 403 naming the proxy header", w.Code, w.Body.String())
	}
}

// A caller off the LAN gets no proxy note: the proxy is not why it was refused.
func TestARefusalOffTheLANCarriesNoProxyNote(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Header.Set("X-Forwarded-For", "192.168.1.9")
	r.RemoteAddr = "198.51.100.4:5000"
	if n := proxyRefusalNote(r); n != "" {
		t.Errorf("note %q for a caller off the LAN", n)
	}
}
