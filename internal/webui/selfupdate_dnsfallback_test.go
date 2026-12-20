package webui

import (
	"context"
	"errors"
	"net"
	"strings"
	"syscall"
	"testing"
)

// fakeDial answers by address: a *net.DNSError for names in noHost, a
// connection refused for addresses in refused, and a pipe for everything else.
// It records every address it was asked for.
type fakeDial struct {
	noHost  map[string]bool
	refused map[string]bool
	asked   []string
}

func (f *fakeDial) dial(_ context.Context, _, addr string) (net.Conn, error) {
	f.asked = append(f.asked, addr)
	host, _, _ := net.SplitHostPort(addr)
	if f.noHost[host] {
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}}
	}
	if f.refused[addr] {
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
	}
	a, b := net.Pipe()
	_ = b.Close()
	return a, nil
}

func TestDialWithDNSFallbackLeavesAWorkingLookupAlone(t *testing.T) {
	f := &fakeDial{}
	lookups := 0
	lookup := func(context.Context, string) ([]string, error) { lookups++; return []string{"203.0.113.7"}, nil }
	c, err := dialWithDNSFallback(context.Background(), "tcp", "github.com:443", f.dial, lookup, nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	_ = c.Close()
	if lookups != 0 {
		t.Fatalf("the fallback was asked %d times although the speaker's own lookup worked", lookups)
	}
}

// #2663: the router answered "no such host" for github.com while the speaker
// played a station from the internet.
func TestDialWithDNSFallbackReachesTheHostTheRouterCannotFind(t *testing.T) {
	f := &fakeDial{noHost: map[string]bool{"github.com": true}}
	var looked string
	lookup := func(_ context.Context, host string) ([]string, error) {
		looked = host
		return []string{"203.0.113.7", "203.0.113.8"}, nil
	}
	c, err := dialWithDNSFallback(context.Background(), "tcp", "github.com:443", f.dial, lookup, nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	_ = c.Close()
	if looked != "github.com" {
		t.Fatalf("fallback looked up %q, want github.com", looked)
	}
	if got := strings.Join(f.asked, ","); got != "github.com:443,203.0.113.7:443" {
		t.Fatalf("dialled %s", got)
	}
}

func TestDialWithDNSFallbackTriesTheNextAddress(t *testing.T) {
	f := &fakeDial{noHost: map[string]bool{"github.com": true}, refused: map[string]bool{"203.0.113.7:443": true}}
	lookup := func(context.Context, string) ([]string, error) { return []string{"203.0.113.7", "203.0.113.8"}, nil }
	c, err := dialWithDNSFallback(context.Background(), "tcp", "github.com:443", f.dial, lookup, nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	_ = c.Close()
	if f.asked[len(f.asked)-1] != "203.0.113.8:443" {
		t.Fatalf("dialled %v, want the second address last", f.asked)
	}
}

func TestDialWithDNSFallbackKeepsOtherFailures(t *testing.T) {
	f := &fakeDial{refused: map[string]bool{"github.com:443": true}}
	lookups := 0
	lookup := func(context.Context, string) ([]string, error) { lookups++; return []string{"203.0.113.7"}, nil }
	_, err := dialWithDNSFallback(context.Background(), "tcp", "github.com:443", f.dial, lookup, nil)
	if !errors.Is(err, syscall.ECONNREFUSED) {
		t.Fatalf("err = %v, want the original connection refused", err)
	}
	if lookups != 0 {
		t.Fatal("a refused connection is not a lookup failure and must not ask the fallback")
	}
}

func TestDialWithDNSFallbackReturnsTheOriginalErrorWhenTheFallbackFails(t *testing.T) {
	f := &fakeDial{noHost: map[string]bool{"github.com": true}}
	lookup := func(context.Context, string) ([]string, error) { return nil, errors.New("fallback timed out") }
	_, err := dialWithDNSFallback(context.Background(), "tcp", "github.com:443", f.dial, lookup, nil)
	var dnsErr *net.DNSError
	if !errors.As(err, &dnsErr) || dnsErr.Name != "github.com" {
		t.Fatalf("err = %v, want the speaker's own lookup error", err)
	}
}

func TestPublicAddress(t *testing.T) {
	for addr, want := range map[string]bool{
		"140.82.121.4": true, "2606:50c0:8000::154": true,
		"127.0.0.1": false, "0.0.0.0": false, "192.168.1.10": false, "10.0.0.1": false,
		"169.254.1.1": false, "::1": false, "fe80::1": false,
	} {
		if got := publicAddress(net.ParseIP(addr)); got != want {
			t.Errorf("publicAddress(%s) = %v, want %v", addr, got, want)
		}
	}
}
