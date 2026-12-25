package streamproxy

import (
	"context"
	"errors"
	"fmt"
	"net"
	"testing"
	"time"
)

// addrConn is a connection that only knows where it goes.
type addrConn struct {
	net.Conn
	remote net.Addr
}

func (c addrConn) RemoteAddr() net.Addr { return c.remote }
func (c addrConn) Close() error         { return nil }

func connTo(ip string) net.Conn {
	return addrConn{remote: &net.TCPAddr{IP: net.ParseIP(ip), Port: 80}}
}

const knownHost = "radio.example"

func TestKnownAddrStandsInForAFailingNameServer(t *testing.T) {
	refusedConn := errors.New("connection refused")
	cases := []struct {
		name     string
		nameErr  error
		silent   bool
		addrErr  error
		wantAddr bool
		wantErr  bool
	}{
		{name: "the name server answers"},
		{name: "SERVFAIL", nameErr: &net.DNSError{Err: "server misbehaving", IsTemporary: true}, wantAddr: true},
		{name: "lookup timeout", nameErr: &net.DNSError{Err: "i/o timeout", IsTimeout: true}, wantAddr: true},
		{name: "a silent name server", silent: true, wantAddr: true},
		{name: "no such host is an answer", nameErr: &net.DNSError{Err: "no such host", IsNotFound: true}, wantErr: true},
		{name: "the station itself refuses", nameErr: refusedConn, wantErr: true},
		{name: "the remembered address is dead too", nameErr: &net.DNSError{Err: "server misbehaving"}, addrErr: refusedConn, wantErr: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			k := newKnownAddrs()
			k.patience = 20 * time.Millisecond
			k.remember(knownHost, &net.TCPAddr{IP: net.ParseIP("192.0.2.7")})
			dialled := ""
			conn, used, err := k.dial(context.Background(), "tcp", knownHost+":80",
				func(ctx context.Context, _, _ string) (net.Conn, error) {
					if c.silent {
						<-ctx.Done()
						return nil, ctx.Err()
					}
					if c.nameErr != nil {
						return nil, c.nameErr
					}
					return connTo("192.0.2.8"), nil
				},
				func(_ context.Context, _, addr string) (net.Conn, error) {
					dialled = addr
					if c.addrErr != nil {
						return nil, c.addrErr
					}
					return connTo("192.0.2.7"), nil
				})
			if (err != nil) != c.wantErr || used != c.wantAddr || (conn == nil) != c.wantErr {
				t.Fatalf("conn=%v used=%v err=%v", conn, used, err)
			}
			if c.wantErr && !errors.Is(err, c.nameErr) {
				t.Errorf("err = %v, want the name server's own %v", err, c.nameErr)
			}
			if c.wantAddr && dialled != "192.0.2.7:80" {
				t.Errorf("dialled %q", dialled)
			}
		})
	}
}

// A slow name server that does answer still wins when the remembered address
// has died.
func TestKnownAddrWaitsForASlowNameServerWhenTheAddressIsDead(t *testing.T) {
	k := newKnownAddrs()
	k.patience = 5 * time.Millisecond
	k.remember(knownHost, &net.TCPAddr{IP: net.ParseIP("192.0.2.7")})
	conn, used, err := k.dial(context.Background(), "tcp", knownHost+":80",
		func(context.Context, string, string) (net.Conn, error) {
			time.Sleep(40 * time.Millisecond)
			return connTo("192.0.2.8"), nil
		},
		func(context.Context, string, string) (net.Conn, error) { return nil, errors.New("dead") })
	if err != nil || used || conn == nil {
		t.Fatalf("conn=%v used=%v err=%v", conn, used, err)
	}
	if ip, _ := k.lookup(knownHost); ip != "192.0.2.8" {
		t.Errorf("remembered %q, want the new address", ip)
	}
}

func TestKnownAddrIsLearnedForgottenAndBounded(t *testing.T) {
	k := newKnownAddrs()
	now := time.Now()
	k.now = func() time.Time { return now }
	_, _, _ = k.dial(context.Background(), "tcp", knownHost+":80",
		func(context.Context, string, string) (net.Conn, error) { return connTo("192.0.2.9"), nil }, nil)
	if ip, ok := k.lookup(knownHost); !ok || ip != "192.0.2.9" {
		t.Fatalf("learned %q %v", ip, ok)
	}
	k.remember("192.0.2.1", &net.TCPAddr{IP: net.ParseIP("192.0.2.1")})
	if _, ok := k.lookup("192.0.2.1"); ok {
		t.Error("an address is no name to remember")
	}
	now = now.Add(time.Minute)
	for i := range knownAddrMax {
		k.remember(fmt.Sprintf("s%d.example", i), &net.TCPAddr{IP: net.ParseIP("192.0.2.2")})
	}
	if _, ok := k.lookup(knownHost); ok || len(k.m) != knownAddrMax {
		t.Errorf("the oldest entry stayed, %d kept", len(k.m))
	}
	now = now.Add(knownAddrFor + time.Second)
	if _, ok := k.lookup("s1.example"); ok {
		t.Error("an expired address is still used")
	}
}
