package webui

// The invitation to the ST Reborn mobile app beta on the phone page.
//
// The phone page shows a card that invites people to the beta of STR's own
// iPhone and Android app, but only once the beta is open: the links live in a
// small file on the website (package mobilebeta), so the card appears on
// launch day without an STR release (discussion #1123). The page cannot read
// that file itself, a page served from the speaker has no CORS pass to
// st-reborn.de, so the speaker reads it for the page and hands it on at
// /api/mobile-beta.
//
// Read only when a phone page asks, and then kept for hours: no polling, and a
// speaker nobody looks at never asks at all. A failure is kept for a shorter
// while, so a speaker that booted before its network was up tries again soon.
// Whatever goes wrong, the answer is {"state":"off"} and the card stays away.

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/JRpersonal/streborn/internal/streamproxy"
	"github.com/JRpersonal/streborn/mobilebeta"
)

const (
	mobileBetaTTL     = 6 * time.Hour
	mobileBetaFailTTL = 30 * time.Minute
	mobileBetaTimeout = 8 * time.Second
)

var mobileBetaCache struct {
	mu   sync.Mutex
	cfg  mobilebeta.Config
	at   time.Time
	ttl  time.Duration
	busy bool
}

// mobileBetaFetch reads the switch. A seam for tests.
var mobileBetaFetch = func(ctx context.Context, s *Server) (mobilebeta.Config, error) {
	return mobilebeta.Fetch(ctx, s.mobileBetaClient(), "STReborn-Agent/"+agentVersion())
}

// mobileBetaNow is the clock. A seam for tests.
var mobileBetaNow = time.Now

// mobileBetaClient verifies the website's certificate the clock-tolerant way
// the self-update does (a speaker boots into 2015). Accepting an issuer a thin
// trust store does not know is fine here: the file only carries links, and
// mobilebeta.Parse lets each one through only on the store host it belongs to.
func (s *Server) mobileBetaClient() *http.Client {
	logger := s.logger
	dialer := &net.Dialer{Timeout: mobileBetaTimeout}
	return &http.Client{
		Timeout: mobileBetaTimeout,
		Transport: &http.Transport{
			DialTLSContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				host, _, err := net.SplitHostPort(addr)
				if err != nil {
					return nil, err
				}
				raw, err := dialer.DialContext(ctx, network, addr)
				if err != nil {
					return nil, err
				}
				cfg := streamproxy.ClockTolerantTLSConfigSigned(host, logger)
				cfg.NextProtos = []string{"http/1.1"}
				conn := tls.Client(raw, cfg)
				if err := conn.HandshakeContext(ctx); err != nil {
					_ = raw.Close()
					return nil, err
				}
				return conn, nil
			},
			ResponseHeaderTimeout: mobileBetaTimeout,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// mobileBeta answers the cached switch, reading it first when the cache is
// empty or old. One read at a time; a second page asking meanwhile gets what
// is there.
func (s *Server) mobileBeta(ctx context.Context) mobilebeta.Config {
	c := &mobileBetaCache
	c.mu.Lock()
	fresh := !c.at.IsZero() && mobileBetaNow().Sub(c.at) < c.ttl
	if fresh || c.busy {
		cfg := c.cfg
		c.mu.Unlock()
		if cfg.State == "" {
			return mobilebeta.Off()
		}
		return cfg
	}
	c.busy = true
	c.mu.Unlock()

	fctx, cancel := context.WithTimeout(ctx, mobileBetaTimeout)
	cfg, err := mobileBetaFetch(fctx, s)
	cancel()
	ttl := mobileBetaTTL
	if err != nil {
		ttl = mobileBetaFailTTL
		if s.logger != nil {
			s.logger.Info("mobile app beta: could not read the switch from the website", "err", err)
		}
	}
	c.mu.Lock()
	c.cfg, c.at, c.ttl, c.busy = cfg, mobileBetaNow(), ttl, false
	c.mu.Unlock()
	return cfg
}

// handleMobileBeta answers GET /api/mobile-beta.
func (s *Server) handleMobileBeta(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Cache-Control", "no-cache")
	writeJSON(w, http.StatusOK, s.mobileBeta(r.Context()))
}
