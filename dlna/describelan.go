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
// such as a speaker listing the media servers it sees. The requests made HERE,
// the description and the validation browse, go over http or https only, to
// addresses allow accepts (checked on the address dialled), without a proxy
// and without following a redirect. A nil allow means private addresses only.
//
// The ContentDirectory the description names must be on an allowed address
// too, a host name being looked up once for that. This is a check at this
// moment, not a lasting guarantee: Browse and Search on the returned Server,
// and a later DescribeServer of its Location, are ordinary requests that look
// a name up again and follow redirects, as for a server found over SSDP.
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
	if s.CDSControlURL != "" {
		if err := checkControlURL(ctx, s.CDSControlURL, allow); err != nil {
			if logLimiter.allow("control|" + location) {
				Logger.Info("dlna: ignoring a listed server, its control URL is not usable on the local network",
					"location", location, "name", s.FriendlyName, "controlURL", s.CDSControlURL, "err", err.Error())
			}
			return Server{}, fmt.Errorf("control URL of %s: %w", hostOf(location), err)
		}
	}
	return acceptDescribed(ctx, client, s)
}

// checkControlURL returns an error unless every address behind the control URL
// is one allow accepts. A host name is looked up.
func checkControlURL(ctx context.Context, control string, allow func(net.IP) bool) error {
	if !fetchableLocation(control) {
		return ErrLocationRefused
	}
	u, err := url.Parse(control)
	if err != nil {
		return ErrLocationRefused
	}
	// An address comes back from the lookup as it is.
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, u.Hostname())
	if err != nil {
		return fmt.Errorf("%w: %w", ErrLocationRefused, err)
	}
	for _, a := range addrs {
		if !allow(a.IP) {
			return fmt.Errorf("%w: %s", ErrLocationRefused, a.IP)
		}
	}
	return nil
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
