package dlna

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func lanTestDescription(deviceType, controlURL string) string {
	return `<?xml version="1.0"?><root xmlns="urn:schemas-upnp-org:device-1-0"><device>` +
		`<deviceType>` + deviceType + `</deviceType><friendlyName>NAS</friendlyName>` +
		`<UDN>uuid:nas-1</UDN><serviceList><service><serviceType>urn:schemas-upnp-org:service:ContentDirectory:1</serviceType>` +
		`<controlURL>` + controlURL + `</controlURL></service></serviceList></device></root>`
}

const lanTestServerType = "urn:schemas-upnp-org:device:MediaServer:1"

// countingServer serves h on the loopback address and counts its requests.
func countingServer(t *testing.T, h http.HandlerFunc) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		h(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

func allowLoopback(ip net.IP) bool { return ip.IsLoopback() || ip.IsPrivate() }

func TestDescribeLANServerDescribesAServerOnTheNetwork(t *testing.T) {
	srv, _ := countingServer(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, lanTestDescription(lanTestServerType, "/control"))
	})
	s, err := DescribeLANServer(context.Background(), srv.URL+"/desc.xml", allowLoopback)
	if err != nil || s.UDN != "uuid:nas-1" || s.CDSControlURL != srv.URL+"/control" {
		t.Fatalf("server %+v err %v", s, err)
	}
}

// With the default rule a loopback server is "not a private address" and must
// not even be connected to, whether named by address or by host name.
func TestDescribeLANServerNeverDialsAnAddressOutsideTheNetwork(t *testing.T) {
	srv, hits := countingServer(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, lanTestDescription(lanTestServerType, "/control"))
	})
	_, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	for _, loc := range []string{
		srv.URL + "/desc.xml",
		"http://localhost:" + port + "/desc.xml",
		"http://192.0.2.1/desc.xml",
		"file:///etc/passwd",
		"ftp://192.0.2.1/desc.xml",
		"http://",
		"",
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		_, err := DescribeLANServer(ctx, loc, nil)
		cancel()
		if !errors.Is(err, ErrLocationRefused) {
			t.Errorf("%q: err %v, want ErrLocationRefused", loc, err)
		}
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("the refused address got %d requests", n)
	}
}

func TestDescribeLANServerFollowsNoRedirect(t *testing.T) {
	target, hits := countingServer(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, lanTestDescription(lanTestServerType, "/control"))
	})
	srv, _ := countingServer(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/desc.xml", http.StatusFound)
	})
	_, err := DescribeLANServer(context.Background(), srv.URL+"/desc.xml", allowLoopback)
	if !errors.Is(err, ErrLocationRefused) || hits.Load() != 0 {
		t.Fatalf("err %v, target requests %d", err, hits.Load())
	}
}

func TestDescribeLANServerRefusesAControlURLElsewhere(t *testing.T) {
	for _, control := range []string{"http://192.0.2.1/control", "http://nas.invalid/control", "file:///control"} {
		srv, _ := countingServer(t, func(w http.ResponseWriter, _ *http.Request) {
			_, _ = fmt.Fprint(w, lanTestDescription(lanTestServerType, control))
		})
		if _, err := DescribeLANServer(context.Background(), srv.URL+"/desc.xml", allowLoopback); !errors.Is(err, ErrLocationRefused) {
			t.Errorf("%s: err %v, want ErrLocationRefused", control, err)
		}
	}
}

// A control URL may name the server by host name: what counts is where the
// name leads.
func TestCheckControlURLLooksAHostNameUp(t *testing.T) {
	ctx := context.Background()
	if err := checkControlURL(ctx, "http://localhost:8200/control", allowLoopback); err != nil {
		t.Errorf("a name for an allowed address: %v", err)
	}
	if err := checkControlURL(ctx, "http://localhost:8200/control", net.IP.IsPrivate); !errors.Is(err, ErrLocationRefused) {
		t.Errorf("a name for a refused address: %v", err)
	}
}

// A NAS often has a public IPv6 address under its name next to the private one.
func TestOneAllowedAddressBehindANameIsEnough(t *testing.T) {
	addrs := func(list ...string) (out []net.IPAddr) {
		for _, s := range list {
			out = append(out, net.IPAddr{IP: net.ParseIP(s)})
		}
		return out
	}
	if err := checkAddresses(addrs("2001:db8::1", "10.0.0.1"), net.IP.IsPrivate); err != nil {
		t.Errorf("a private address among others: %v", err)
	}
	for _, list := range [][]net.IPAddr{addrs("2001:db8::1", "192.0.2.1"), nil} {
		if err := checkAddresses(list, net.IP.IsPrivate); !errors.Is(err, ErrLocationRefused) {
			t.Errorf("%v: %v", list, err)
		}
	}
}

// Every scan meets the stale entries in the speakers' lists again: they must
// not write a warning each time.
func TestAStaleListedLocationWarnsNever(t *testing.T) {
	var log bytes.Buffer
	old := Logger
	Logger = slog.New(slog.NewTextHandler(&log, nil))
	t.Cleanup(func() { Logger = old })
	srv := httptest.NewServer(http.NotFoundHandler())
	loc := srv.URL + "/desc.xml"
	srv.Close()
	for range 3 {
		if _, err := DescribeLANServer(context.Background(), loc, allowLoopback); err == nil {
			t.Fatal("described a server that is gone")
		}
	}
	if strings.Contains(log.String(), "level=WARN") || strings.Count(log.String(), "fetch failed") != 1 {
		t.Errorf("log:\n%s", log.String())
	}
}

// The validation browse of a device that is no MediaServer stays under the
// same rules as the description fetch.
func TestDescribeLANServerValidationBrowseFollowsNoRedirect(t *testing.T) {
	target, hits := countingServer(t, func(http.ResponseWriter, *http.Request) {})
	srv, _ := countingServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/control" {
			http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
			return
		}
		_, _ = fmt.Fprint(w, lanTestDescription("urn:schemas-upnp-org:device:NAS:1", "/control"))
	})
	_, err := DescribeLANServer(context.Background(), srv.URL+"/desc.xml", allowLoopback)
	if !errors.Is(err, ErrNotBrowsable) || hits.Load() != 0 {
		t.Fatalf("err %v, target requests %d", err, hits.Load())
	}
}

func TestDescribeLANServerDropsAHugeBody(t *testing.T) {
	srv, _ := countingServer(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `<?xml version="1.0"?><root><!--`)
		chunk := strings.Repeat("x", 64<<10)
		for range 64 {
			if _, err := fmt.Fprint(w, chunk); err != nil {
				return
			}
		}
		_, _ = fmt.Fprint(w, `-->`+lanTestDescription(lanTestServerType, "/control"))
	})
	if s, err := DescribeLANServer(context.Background(), srv.URL+"/desc.xml", allowLoopback); err == nil {
		t.Fatalf("a body past the cap was accepted: %+v", s)
	}
}
