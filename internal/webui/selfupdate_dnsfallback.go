package webui

// A release host the router's name server cannot find.
//
// Field case #2663 (2026-12-20, SoundTouch 20 on a Speedport router, agent
// v1.2.0): the owner pressed "Check for updates" on the phone page a dozen
// times in six minutes and every check failed with
//
//	lookup github.com on <router>:53: no such host
//
// while the same speaker played a radio station from the internet the whole
// time. The router answered the first lookup of a round and then failed the
// next ones (release-assets.githubusercontent.com, then github.com itself),
// and the resolv.conf it hands out carries a search domain, so Go's resolver
// ends on the router's NXDOMAIN for "github.com.<search domain>" and reports
// "no such host" instead of the timeout before it. The phone page reads that as
// a network failure and says the speaker could not reach the internet; the
// owner took it as "not on Wi-Fi" and set the speaker up again with the Bose
// app, which changed nothing.
//
// So the update client, and only it, asks a public name server when the
// speaker's own resolver fails to find a release host. The owner asked for
// this connection by pressing the button, the host is STR's own release
// source, and what gets installed is still decided by the signed index, so a
// wrong answer from a public resolver can at worst fail the download. Radio
// stations keep using the household's resolver alone (dnsfail.go): bypassing
// it there would also bypass an ad-blocker the household runs on purpose.

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"time"
)

// selfUpdateFallbackDNS are the public name servers asked, in order, when the
// speaker's resolver fails to look up a release host. The same pair dnsboot
// falls back to when a speaker has no resolver at all.
var selfUpdateFallbackDNS = []string{"1.1.1.1:53", "8.8.8.8:53"}

// selfUpdateFallbackLookup resolves a host through selfUpdateFallbackDNS. A
// seam for tests.
var selfUpdateFallbackLookup = lookupViaPublicDNS

// lookupViaPublicDNS asks each fallback name server in turn and returns the
// first usable answer: public addresses only, so a resolver that answers with
// a loopback, private or blocked address is treated like no answer.
func lookupViaPublicDNS(ctx context.Context, host string) ([]string, error) {
	var lastErr error
	for _, server := range selfUpdateFallbackDNS {
		server := server
		r := &net.Resolver{
			PreferGo: true,
			Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
				d := net.Dialer{Timeout: 5 * time.Second}
				return d.DialContext(ctx, network, server)
			},
		}
		lctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		addrs, err := r.LookupHost(lctx, host)
		cancel()
		if err != nil {
			lastErr = err
			continue
		}
		var out []string
		for _, a := range addrs {
			if ip := net.ParseIP(a); ip != nil && publicAddress(ip) {
				out = append(out, a)
			}
		}
		if len(out) > 0 {
			return out, nil
		}
		lastErr = errors.New("no public address for " + host)
	}
	if lastErr == nil {
		lastErr = errors.New("no fallback name server configured")
	}
	return nil, lastErr
}

// publicAddress reports whether ip is a routable internet address.
func publicAddress(ip net.IP) bool {
	return !ip.IsLoopback() && !ip.IsUnspecified() && !ip.IsPrivate() &&
		!ip.IsLinkLocalUnicast() && !ip.IsLinkLocalMulticast() && !ip.IsMulticast()
}

// dialFunc is net.Dialer.DialContext's shape.
type dialFunc func(ctx context.Context, network, addr string) (net.Conn, error)

// dialWithDNSFallback dials addr the normal way and, only when that failed
// because the host name could not be looked up, looks the host up through the
// public name servers and dials the addresses they gave. Any other failure,
// and a fallback that does not help, returns the original error, so the
// failure the owner sees still names the speaker's own lookup.
func dialWithDNSFallback(ctx context.Context, network, addr string, dial dialFunc, lookup func(context.Context, string) ([]string, error), logger *slog.Logger) (net.Conn, error) {
	conn, err := dial(ctx, network, addr)
	if err == nil {
		return conn, nil
	}
	var dnsErr *net.DNSError
	if !errors.As(err, &dnsErr) {
		return nil, err
	}
	host, port, serr := net.SplitHostPort(addr)
	if serr != nil || net.ParseIP(host) != nil {
		return nil, err
	}
	ips, lerr := lookup(ctx, host)
	if lerr != nil || len(ips) == 0 {
		if logger != nil {
			logger.Info("self-update: the speaker's name server could not find the release host, and the public fallback did not help either",
				"host", host, "err", err, "fallbackErr", lerr)
		}
		return nil, err
	}
	for _, ip := range ips {
		c, derr := dial(ctx, network, net.JoinHostPort(ip, port))
		if derr == nil {
			if logger != nil {
				logger.Info("self-update: the speaker's name server could not find the release host, reached it through a public name server",
					"host", host, "err", err, "ip", ip)
			}
			return c, nil
		}
		if ctx.Err() != nil {
			break
		}
	}
	return nil, err
}
