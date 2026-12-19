package marge

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

// The speaker itself is loopback, or a connection from one of its own
// addresses to that same address: on a Lifestyle module whose console names
// point at the console-link address, the firmware arrives that way (#2091).
// Any other caller, the console included, is not the speaker.
func TestFromLoopbackSelfConnection(t *testing.T) {
	req := func(remote string, local net.Addr) *http.Request {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.RemoteAddr = remote
		if local != nil {
			r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, local))
		}
		return r
	}
	link := &net.TCPAddr{IP: net.ParseIP("203.0.113.1"), Port: 443}
	cases := []struct {
		name string
		r    *http.Request
		want bool
	}{
		{"loopback", req("127.0.0.1:40000", nil), true},
		{"own link address to itself", req("203.0.113.1:40000", link), true},
		{"the console on the link", req("203.0.113.2:40000", link), false},
		{"a LAN device", req("192.0.2.7:40000", &net.TCPAddr{IP: net.ParseIP("192.0.2.5"), Port: 443}), false},
		{"no local address known", req("203.0.113.1:40000", nil), false},
		{"garbage", req("nonsense", link), false},
	}
	for _, c := range cases {
		if got := fromLoopback(c.r); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}
