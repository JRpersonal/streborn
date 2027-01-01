package netutil

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"syscall"
	"time"
)

// SafeHTTPURL accepts a URL only if its scheme is http or https. It is the
// project's belt-and-braces filter at every outbound HTTP call site that takes
// a URL from a not-strictly-trusted source (the preset store, radio-browser
// search results, playlist auto-discovery). A single rogue value with file://,
// ftp:// or jar:// would otherwise reach Go's stdlib HTTP client and become an
// SSRF vector. Host-level protection runs at dial time (DialGuardSSRF); this
// only gates the scheme.
func SafeHTTPURL(raw string) error {
	if raw == "" {
		return errors.New("url is empty")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("parse url: %w", err)
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		return nil
	default:
		return fmt.Errorf("disallowed url scheme %q (only http/https accepted)", u.Scheme)
	}
}

// DialGuardSSRF runs as the net.Dialer Control hook, i.e. AFTER DNS resolution
// and BEFORE the TCP connect, on the concrete resolved address. It refuses
// connections to addresses that are never a legitimate public stream but that
// an attacker-controlled upstream URL could abuse to make the agent fetch its
// own privileged loopback services (the Bose firmware / STR webui on the box)
// or a cloud metadata endpoint (169.254.169.254). Because it inspects the
// resolved IP, a hostname that resolves to a blocked address (DNS-rebinding) is
// caught too.
//
// Private LAN ranges (192.168/10/172.16) are deliberately NOT blocked so a
// user's own local Icecast/DLNA stream keeps working; the dangerous
// self-targeting case is loopback, which is blocked.
func DialGuardSSRF(network, address string, _ syscall.RawConn) error {
	ip := dialedIP(address)
	if ip == nil {
		return nil // not an IP literal (should not happen post-resolution)
	}
	if ip.IsLoopback() || ip.IsUnspecified() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
		return &BlockedTargetError{IP: ip}
	}
	return nil
}

// dialedIP is the IP in a dial address, nil when it holds none. An IPv6 address
// may carry its interface ("fe80::1%eth0"), which net.ParseIP does not read, so
// the zone is cut off first: the guards must judge that address, not pass it.
func dialedIP(address string) net.IP {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		host = address
	}
	host, _, _ = strings.Cut(host, "%")
	return net.ParseIP(host)
}

// BlockedTargetError is DialGuardSSRF's refusal. It is typed so a caller can
// read the refused address with errors.As: a station name that resolved to
// 0.0.0.0 or a loopback address is what a DNS ad-blocker (Pi-hole, AdGuard)
// answers for a blocked host, and the stream proxy says so instead of calling
// the station unreachable.
type BlockedTargetError struct {
	IP net.IP
}

func (e *BlockedTargetError) Error() string {
	return fmt.Sprintf("stream target %s blocked (loopback/link-local/metadata)", e.IP)
}

// GuardedClient returns an *http.Client whose dialer refuses loopback /
// link-local / metadata targets via DialGuardSSRF, for fetching
// not-strictly-trusted upstream URLs (radio playlists, stream reachability
// probes). Pair it with SafeHTTPURL to gate the scheme before dialing.
func GuardedClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			DialContext: (&net.Dialer{Timeout: timeout, Control: DialGuardSSRF}).DialContext,
		},
	}
}

// ownAddrTTL bounds how long the speaker's own interface addresses are
// cached. A DHCP renewal can move the speaker; a minute is short enough.
const ownAddrTTL = time.Minute

var (
	ownAddrMu   sync.Mutex
	ownAddrList []net.IP
	ownAddrAt   time.Time

	// interfaceAddrs is a seam for the tests.
	interfaceAddrs = net.InterfaceAddrs
)

// IsOwnAddress reports whether ip is one of this machine's own interface
// addresses (any interface: Wi-Fi, Ethernet, the USB gadget).
func IsOwnAddress(ip net.IP) bool {
	if ip == nil {
		return false
	}
	ownAddrMu.Lock()
	if ownAddrList == nil || time.Since(ownAddrAt) > ownAddrTTL {
		// A fresh slice every time: a caller may still be reading the old one
		// outside the lock.
		fresh := []net.IP{}
		if addrs, err := interfaceAddrs(); err == nil {
			for _, a := range addrs {
				switch v := a.(type) {
				case *net.IPNet:
					fresh = append(fresh, v.IP)
				case *net.IPAddr:
					fresh = append(fresh, v.IP)
				}
			}
		}
		ownAddrList = fresh
		ownAddrAt = time.Now()
	}
	list := ownAddrList
	ownAddrMu.Unlock()
	for _, own := range list {
		if own.Equal(ip) {
			return true
		}
	}
	return false
}

// resetOwnAddrCache forgets the cached addresses (tests).
func resetOwnAddrCache() {
	ownAddrMu.Lock()
	ownAddrList = nil
	ownAddrMu.Unlock()
}

// DialGuardOutbound is the stricter dial guard for requests whose target a
// user typed in and that are sent on the user's behalf (webhooks): on top of
// DialGuardSSRF it refuses multicast and every address of the speaker itself,
// so such a request can never reach the speaker's own services by its LAN
// address. Other devices on the LAN (Home Assistant, a NAS) stay reachable.
func DialGuardOutbound(network, address string, c syscall.RawConn) error {
	if err := DialGuardSSRF(network, address, c); err != nil {
		return err
	}
	ip := dialedIP(address)
	if ip == nil {
		return nil
	}
	if ip.IsMulticast() || IsOwnAddress(ip) {
		return &BlockedTargetError{IP: ip}
	}
	return nil
}

// DialGuardLAN is DialGuardOutbound restricted to the local network: only a
// private unicast address (RFC 1918, IPv6 unique-local) of another device
// passes. For fetches of media on the user's own LAN (a library file the
// agent relays to the speaker), where an internet host or the speaker itself
// is never a legitimate target.
func DialGuardLAN(network, address string, c syscall.RawConn) error {
	if err := DialGuardOutbound(network, address, c); err != nil {
		return err
	}
	ip := dialedIP(address)
	if ip == nil || !ip.IsPrivate() {
		return &BlockedTargetError{IP: ip}
	}
	return nil
}

// OutboundClient returns an *http.Client for user-configured outbound
// requests: DialGuardOutbound at dial time, no proxy from the environment,
// and no redirect followed (the first answer is returned as it is), so a
// target cannot bounce the request to an address the guard would refuse.
func OutboundClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			DialContext: (&net.Dialer{Timeout: timeout, Control: DialGuardOutbound}).DialContext,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}
