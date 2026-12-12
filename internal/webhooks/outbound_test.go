package webhooks

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The default client refuses a target on loopback: a webhook can never call
// the speaker's own services.
func TestWebhookRefusesTheSpeakerItself(t *testing.T) {
	hit := false
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hit = true }))
	defer srv.Close()
	s, err := Load("", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range []string{srv.URL + "/api/agent/reboot", "http://localhost:" + srv.URL[strings.LastIndex(srv.URL, ":")+1:] + "/x"} {
		_, err := s.Fire(context.Background(), Action{Enabled: true, Method: http.MethodPost, URL: u})
		if err == nil || !strings.Contains(err.Error(), "refused") {
			t.Fatalf("%s: err = %v, want refused", u, err)
		}
	}
	if hit {
		t.Fatal("the loopback target was reached")
	}
}

// A webhook announces itself with a Via header (so every STR speaker treats it
// as proxied and keeps its LAN-only endpoints shut) and does not follow a
// redirect.
func TestWebhookCarriesViaAndFollowsNoRedirect(t *testing.T) {
	var gotVia []string
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotVia = append(gotVia, r.Header.Get("Via"))
		paths = append(paths, r.URL.Path)
		if r.URL.Path == "/hook" {
			http.Redirect(w, r, "/elsewhere", http.StatusFound)
		}
	}))
	defer srv.Close()
	s, err := Load("", nil)
	if err != nil {
		t.Fatal(err)
	}
	// Keep the real client's redirect rule; only let it dial the loopback
	// test server.
	c := *s.client
	c.Transport = srv.Client().Transport
	s.SetHTTPClient(&c)
	code, err := s.Fire(context.Background(), Action{Enabled: true, URL: srv.URL + "/hook"})
	if err != nil {
		t.Fatal(err)
	}
	if code != http.StatusFound {
		t.Fatalf("status %d, want the redirect itself (302)", code)
	}
	if len(paths) != 1 {
		t.Fatalf("requests %v, want exactly one (no redirect followed)", paths)
	}
	if gotVia[0] != ViaHeader {
		t.Fatalf("Via = %q, want %q", gotVia[0], ViaHeader)
	}
}

func TestUDPTargetCheck(t *testing.T) {
	for _, s := range []string{"127.0.0.1", "0.0.0.0", "169.254.1.2"} {
		if err := checkUDPTarget(net.ParseIP(s)); err == nil {
			t.Errorf("%s allowed, want refused", s)
		}
	}
	if err := checkUDPTarget(nil); err == nil {
		t.Error("nil address allowed")
	}
	for _, s := range []string{"255.255.255.255", "192.0.2.255", "198.51.100.77", "239.255.255.250"} {
		if err := checkUDPTarget(net.ParseIP(s)); err != nil {
			t.Errorf("%s refused: %v (broadcast, multicast and other devices stay allowed)", s, err)
		}
	}
}
