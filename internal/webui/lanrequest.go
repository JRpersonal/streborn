// Deciding whether a REQUEST comes from the home network, not only its socket.

package webui

import (
	"log/slog"
	"net/http"
	"sync/atomic"
	"time"
)

// proxyHeaders are the headers a reverse proxy, a tunnel or a CDN adds when
// it passes a request on. A browser on the LAN talking to the speaker sends
// none of them.
var proxyHeaders = []string{
	"Forwarded",
	"X-Forwarded-For",
	"X-Forwarded-Host",
	"X-Forwarded-Proto",
	"X-Real-Ip",
	"Via",
	"Cf-Connecting-Ip",
	"True-Client-Ip",
}

// proxiedBy returns the first proxy header the request carries, or "".
func proxiedBy(r *http.Request) string {
	for _, h := range proxyHeaders {
		if r.Header.Get(h) != "" {
			return h
		}
	}
	return ""
}

// lastProxyRefusalLog rate-limits the log line below to one a minute, so a
// page polling through a proxy cannot fill the speaker's log.
var lastProxyRefusalLog atomic.Int64

// isLocalRequest is the gate every LAN-only endpoint asks: the caller's
// address is on the home network (isLocalLAN) AND the request did not arrive
// through a proxy.
//
// The second half exists because of discussion #2168. A user put each
// speaker's page on the internet through a Synology reverse proxy. The proxy
// sits on the LAN, so every request it forwards arrives from a LAN address,
// and isLocalLAN alone let anybody on the internet who opened that URL change
// the Wi-Fi, run an update, or switch on SSH. A proxy says it is one by the
// headers it adds; a request that carries one is treated as coming from
// wherever the proxy's visitor is, which the speaker cannot know, so it is
// refused. Playing, volume and the other open endpoints are untouched.
//
// Adding a header can only get a caller refused, never let in, so this check
// cannot be turned against the speaker. A proxy that adds none of these
// headers is invisible to it; that is the limit, and why the reply on #2168
// still says to put a login or a VPN in front.
func isLocalRequest(r *http.Request) bool {
	if !isLocalLAN(r.RemoteAddr) {
		return false
	}
	if h := proxiedBy(r); h != "" {
		now := time.Now().Unix()
		if last := lastProxyRefusalLog.Load(); now-last >= 60 && lastProxyRefusalLog.CompareAndSwap(last, now) {
			slog.Warn("LAN-only endpoint refused: request came through a proxy",
				"path", r.URL.Path, "header", h, "from", r.RemoteAddr)
		}
		return false
	}
	return true
}

// proxyRefusalNote is what a refusal adds when the caller IS on the home
// network and only the proxy header got it refused. "only allowed from LAN"
// alone sent a Home Assistant Ingress user (#2352) looking for a network
// problem: the proxy sat on the LAN and the speaker refused it for the header.
func proxyRefusalNote(r *http.Request) string {
	h := proxiedBy(r)
	if h == "" || !isLocalLAN(r.RemoteAddr) {
		return ""
	}
	return ": the request came through a proxy (it carries a " + h +
		" header), and this speaker accepts LAN-only requests only when they are sent to it directly"
}

// refuseLANOnly answers a LAN-only endpoint's refusal with msg, plus the
// proxy reason when that is why the request was refused.
func refuseLANOnly(w http.ResponseWriter, r *http.Request, msg string) {
	http.Error(w, msg+proxyRefusalNote(r), http.StatusForbidden)
}
