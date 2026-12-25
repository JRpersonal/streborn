// knownaddr.go: a station's last working address, for when the name server
// has a bad moment.
//
// #2781: an ST20 behind a Pi-hole got SERVFAIL or no answer at all for about
// every second lookup, for the stations it had been playing minutes before.
// Every one of those ended in AUDIO_ERROR_BAD_URL, so the owner pressed keys
// until a lookup happened to work.
//
// The address a station was last reached on is kept in memory and dialled when
// the household's name server cannot answer. It is only a stand-in for a
// failing server: "no such host" is an answer (an ad-blocker's too) and is
// respected, and no other name server is asked (decided 2026-12-22, #2663).

package streamproxy

import (
	"context"
	"errors"
	"net"
	"sync"
	"time"
)

const (
	// knownAddrFor bounds the age of a remembered address: long enough for the
	// next morning, short enough that a station that moved is not chased.
	knownAddrFor = 24 * time.Hour
	// knownAddrMax bounds the memory. A broadcaster's edge servers take a
	// dozen entries, a household's stations a few more.
	knownAddrMax = 128
	// knownAddrPatience is how long the name server may stay silent before a
	// remembered address is used. The resolver's own timeout (5 s a try) is
	// longer than the speaker waits for a station.
	knownAddrPatience = 1500 * time.Millisecond
	// knownAddrDial bounds the connect to a remembered address that is gone.
	knownAddrDial = 3 * time.Second
)

type dialFunc func(ctx context.Context, network, addr string) (net.Conn, error)

type knownAddr struct {
	ip string
	at time.Time
}

// knownAddrs maps a host name to the address it was last reached on.
type knownAddrs struct {
	mu  sync.Mutex
	m   map[string]knownAddr
	now func() time.Time
	// patience is knownAddrPatience; tests shorten it.
	patience time.Duration
}

func newKnownAddrs() *knownAddrs {
	return &knownAddrs{m: make(map[string]knownAddr), now: time.Now, patience: knownAddrPatience}
}

func (k *knownAddrs) remember(host string, remote net.Addr) {
	tcp, ok := remote.(*net.TCPAddr)
	if !ok || net.ParseIP(host) != nil {
		return
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if _, have := k.m[host]; !have && len(k.m) >= knownAddrMax {
		oldest := ""
		for h, a := range k.m {
			if oldest == "" || a.at.Before(k.m[oldest].at) {
				oldest = h
			}
		}
		delete(k.m, oldest)
	}
	k.m[host] = knownAddr{ip: tcp.IP.String(), at: k.now()}
}

func (k *knownAddrs) lookup(host string) (string, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	a, ok := k.m[host]
	if !ok || k.now().Sub(a.at) > knownAddrFor {
		return "", false
	}
	return a.ip, true
}

type dialResult struct {
	conn net.Conn
	err  error
}

// dial reaches addr through byName. When the name server fails, or says
// nothing for k.patience, a remembered address is dialled through byAddr;
// usedKnown reports that. byAddr must apply the same address guard as byName.
func (k *knownAddrs) dial(ctx context.Context, network, addr string, byName, byAddr dialFunc) (conn net.Conn, usedKnown bool, err error) {
	host, port, serr := net.SplitHostPort(addr)
	if serr != nil {
		conn, err = byName(ctx, network, addr)
		return conn, false, err
	}
	ip, have := k.lookup(host)
	if !have {
		conn, err = byName(ctx, network, addr)
		if err == nil {
			k.remember(host, conn.RemoteAddr())
		}
		return conn, false, err
	}

	nctx, cancel := context.WithCancel(ctx)
	named := make(chan dialResult, 1)
	go func() {
		c, e := byName(nctx, network, addr)
		named <- dialResult{c, e}
	}()
	timer := time.NewTimer(k.patience)
	defer timer.Stop()

	var first *dialResult
	select {
	case r := <-named:
		if r.err == nil {
			// The dial is over, so ending its context leaves the connection alone.
			cancel()
			k.remember(host, r.conn.RemoteAddr())
			return r.conn, false, nil
		}
		if !nameServerFailed(r.err) {
			cancel()
			return nil, false, r.err
		}
		first = &r
	case <-timer.C:
	}

	actx, stop := context.WithTimeout(ctx, knownAddrDial)
	defer stop()
	conn, err = byAddr(actx, network, net.JoinHostPort(ip, port))
	if err == nil {
		cancel()
		if first == nil {
			go func() {
				if r := <-named; r.conn != nil {
					_ = r.conn.Close()
				}
			}()
		}
		return conn, true, nil
	}
	// The remembered address is no help: the name server's word counts.
	if first == nil {
		r := <-named
		first = &r
	}
	cancel()
	if first.err == nil {
		k.remember(host, first.conn.RemoteAddr())
	}
	return first.conn, false, first.err
}

// nameServerFailed reports a lookup the name server could not answer, as
// opposed to one it answered with "no such host".
func nameServerFailed(err error) bool {
	var dnsErr *net.DNSError
	return errors.As(err, &dnsErr) && !dnsErr.IsNotFound
}
