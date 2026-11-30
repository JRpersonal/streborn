package main

import (
	"net"
	"net/http"
	"net/url"
	"strings"
)

// speakerProxy is the proxy rule for every request the app sends: the
// environment's HTTP(S)_PROXY as before, except for a host that can only be on
// the user's own network (a private, link-local or loopback address, or an
// mDNS .local name), which is always dialled directly.
//
// The speaker refuses its LAN-only endpoints when a request carries a proxy
// header (internal/webui/lanrequest.go, discussion #2168). Go's
// ProxyFromEnvironment does not skip private addresses on its own, so on a PC
// with HTTP_PROXY set the app's own update, engine push and settings calls
// would have gone through that proxy and been refused. A speaker is never
// reached through a proxy on purpose; GitHub downloads still are.
func speakerProxy(req *http.Request) (*url.URL, error) {
	if req != nil && req.URL != nil && isLocalNetworkHost(req.URL.Hostname()) {
		return nil, nil
	}
	return http.ProxyFromEnvironment(req)
}

func isLocalNetworkHost(host string) bool {
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLoopback()
	}
	h := strings.ToLower(host)
	return h == "localhost" || strings.HasSuffix(h, ".local")
}

// init makes speakerProxy the rule of http.DefaultTransport, which every
// client built without its own Transport (and http.DefaultClient) uses. An
// init rather than a call in main, so the tests run under the same rule.
func init() {
	if t, ok := http.DefaultTransport.(*http.Transport); ok {
		t.Proxy = speakerProxy
	}
}
