package dlna

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"time"
)

// ErrLocationRefused is returned by DescribeLANServer for a location, or a
// control URL in the description behind it, that is not on the local network.
var ErrLocationRefused = errors.New("not an address on the local network")

// DescribeLANServer is DescribeServer for a location another device named,
// such as a speaker listing the media servers it sees. Such a URL is not
// trusted: only http and https, only addresses allow accepts (checked on the
// address actually dialled, so a host name cannot point elsewhere), no proxy
// and no redirect. The ContentDirectory the description names has to be on an
// allowed address too, because every later browse goes there. A nil allow
// means private addresses only.
func DescribeLANServer(ctx context.Context, location string, allow func(net.IP) bool) (Server, error) {
	if allow == nil {
		allow = net.IP.IsPrivate
	}
	location = strings.TrimSpace(location)
	if !fetchableLocation(location) {
		return Server{}, ErrLocationRefused
	}
	client := lanOnlyClient(allow)
	s, err := fetchDeviceDescriptionVia(ctx, client, location)
	if err != nil {
		return Server{}, err
	}
	if s.CDSControlURL != "" && !controlURLAllowed(s.CDSControlURL, location, allow) {
		return Server{}, fmt.Errorf("control URL of %s: %w", hostOf(location), ErrLocationRefused)
	}
	return acceptDescribed(ctx, client, s)
}

// controlURLAllowed reports whether a control URL stays on the local network:
// an allowed address, or the very host the description itself came from.
func controlURLAllowed(control, location string, allow func(net.IP) bool) bool {
	if !fetchableLocation(control) {
		return false
	}
	c, err := url.Parse(control)
	if err != nil {
		return false
	}
	if ip := net.ParseIP(c.Hostname()); ip != nil {
		return allow(ip)
	}
	l, err := url.Parse(location)
	return err == nil && strings.EqualFold(c.Hostname(), l.Hostname())
}

// lanOnlyClient refuses to dial an address allow does not accept, uses no
// proxy and follows no redirect.
func lanOnlyClient(allow func(net.IP) bool) *http.Client {
	dialer := &net.Dialer{
		Timeout: 5 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			if ip := net.ParseIP(host); ip == nil || !allow(ip) {
				return ErrLocationRefused
			}
			return nil
		},
	}
	return &http.Client{
		Timeout: 20 * time.Second,
		Transport: &http.Transport{
			DialContext: dialer.DialContext,
			// One request per server and scan: nothing to keep open.
			DisableKeepAlives: true,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return fmt.Errorf("redirected: %w", ErrLocationRefused)
		},
	}
}
