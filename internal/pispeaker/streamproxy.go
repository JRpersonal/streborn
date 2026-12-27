package pispeaker

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/JRpersonal/streborn/internal/netutil"
)

const (
	streamProxyPrefix        = "/stream/"
	streamProxyProbeTimeout  = 10 * time.Second
	streamProxyDialTimeout   = 10 * time.Second
	streamProxyHeaderTimeout = 15 * time.Second
)

// GuardedPlayer wraps another Player so the audio player never connects to an
// arbitrary URL directly. Play validates the URL, probes it through the SSRF
// guard, then gives the inner player a tokenized URL on a loopback-only proxy
// in this process. The proxy refetches the stream through the same dial guard
// (which refuses loopback, link-local and metadata addresses, including after
// redirects). mpv and ffplay have their own network stacks, so without the
// rewrite a station URL could point them at the Pi's own services.
type GuardedPlayer struct {
	inner        Player
	logger       *slog.Logger
	probeClient  *http.Client
	streamClient *http.Client
	baseURL      string
	srv          *http.Server

	mu     sync.Mutex
	token  string
	target string
	closed bool
}

// NewGuardedPlayer starts the loopback stream proxy and returns inner wrapped
// with URL validation, preflight and SSRF dialing.
func NewGuardedPlayer(inner Player, logger *slog.Logger) (*GuardedPlayer, error) {
	if inner == nil {
		return nil, errors.New("pispeaker: guarded player needs an inner player")
	}
	if logger == nil {
		logger = slog.Default()
	}
	probe := netutil.GuardedClient(streamProxyProbeTimeout)
	stream := netutil.GuardedClient(0)
	if tr, ok := stream.Transport.(*http.Transport); ok {
		tr = tr.Clone()
		tr.DialContext = (&net.Dialer{Timeout: streamProxyDialTimeout, Control: netutil.DialGuardSSRF}).DialContext
		tr.ResponseHeaderTimeout = streamProxyHeaderTimeout
		stream.Transport = tr
	}
	return newGuardedPlayerWithClients(inner, logger, probe, stream)
}

// newGuardedPlayerWithClients is the test seam: tests can supply clients that
// reach a loopback httptest server while production always installs the SSRF
// guard above.
func newGuardedPlayerWithClients(inner Player, logger *slog.Logger, probe, stream *http.Client) (*GuardedPlayer, error) {
	if inner == nil {
		return nil, errors.New("pispeaker: guarded player needs an inner player")
	}
	if logger == nil {
		logger = slog.Default()
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("start stream proxy: %w", err)
	}
	p := &GuardedPlayer{
		inner:        inner,
		logger:       logger,
		probeClient:  probe,
		streamClient: stream,
		baseURL:      "http://" + ln.Addr().String(),
	}
	p.srv = &http.Server{Handler: http.HandlerFunc(p.serveStream), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		if serr := p.srv.Serve(ln); serr != nil && !errors.Is(serr, http.ErrServerClosed) {
			logger.Warn("stream proxy stopped", "err", serr)
		}
	}()
	return p, nil
}

func (p *GuardedPlayer) Play(ctx context.Context, rawURL string) error {
	if err := netutil.SafeHTTPURL(rawURL); err != nil {
		return fmt.Errorf("stream target refused: %w", err)
	}
	probeCtx, cancel := context.WithTimeout(ctx, streamProxyProbeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		return fmt.Errorf("stream target invalid: %w", err)
	}
	req.Header.Set("User-Agent", "STR-Pi/1.0")
	resp, err := p.probeClient.Do(req)
	if err != nil {
		return fmt.Errorf("stream target cannot be reached: %w", err)
	}
	code := resp.StatusCode
	_ = resp.Body.Close()
	if code < http.StatusOK || code >= http.StatusMultipleChoices {
		return fmt.Errorf("stream target answered HTTP %d", code)
	}

	token, err := randomStreamToken()
	if err != nil {
		return fmt.Errorf("stream proxy token: %w", err)
	}
	proxyURL := p.baseURL + streamProxyPrefix + token
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return errors.New("player is closed")
	}
	p.token = token
	p.target = rawURL
	p.mu.Unlock()

	if err := p.inner.Play(ctx, proxyURL); err != nil {
		p.mu.Lock()
		if p.token == token {
			p.token, p.target = "", ""
		}
		p.mu.Unlock()
		return err
	}
	return nil
}

func (p *GuardedPlayer) serveStream(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	token, ok := strings.CutPrefix(r.URL.Path, streamProxyPrefix)
	if !ok || token == "" || strings.Contains(token, "/") {
		http.NotFound(w, r)
		return
	}
	p.mu.Lock()
	if p.closed || p.token == "" || token != p.token {
		p.mu.Unlock()
		http.NotFound(w, r)
		return
	}
	target := p.target
	client := p.streamClient
	p.mu.Unlock()

	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, target, nil)
	if err != nil {
		http.Error(w, "stream unavailable", http.StatusBadGateway)
		return
	}
	req.Header.Set("User-Agent", "STR-Pi/1.0")
	resp, err := client.Do(req)
	if err != nil {
		p.logger.Warn("stream proxy: upstream failed", "err", err)
		http.Error(w, "stream unavailable", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		p.logger.Warn("stream proxy: upstream rejected the stream", "status", resp.StatusCode)
		http.Error(w, "stream unavailable", http.StatusBadGateway)
		return
	}
	copyStreamHeaders(w.Header(), resp.Header)
	w.WriteHeader(resp.StatusCode)
	if _, err := io.Copy(w, resp.Body); err != nil {
		p.logger.Debug("stream proxy: stream ended", "err", err)
	}
}

func copyStreamHeaders(dst, src http.Header) {
	for k, vals := range src {
		lk := strings.ToLower(k)
		if lk != "content-type" && lk != "content-length" && lk != "content-range" &&
			lk != "accept-ranges" && lk != "cache-control" && lk != "ice-audio-info" &&
			!strings.HasPrefix(lk, "icy-") {
			continue
		}
		for _, v := range vals {
			dst.Add(k, v)
		}
	}
}

func randomStreamToken() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func (p *GuardedPlayer) Stop() error           { return p.inner.Stop() }
func (p *GuardedPlayer) Pause() error          { return p.inner.Pause() }
func (p *GuardedPlayer) Resume() error         { return p.inner.Resume() }
func (p *GuardedPlayer) SetVolume(v int) error { return p.inner.SetVolume(v) }
func (p *GuardedPlayer) SetMuted(m bool) error { return p.inner.SetMuted(m) }
func (p *GuardedPlayer) Position() (time.Duration, time.Duration, bool) {
	return p.inner.Position()
}

// Close stops the proxy before closing the inner player, so no stream
// connection stays open after shutdown.
func (p *GuardedPlayer) Close() error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	p.closed = true
	p.token, p.target = "", ""
	srv := p.srv
	p.mu.Unlock()
	var firstErr error
	if srv != nil {
		if err := srv.Close(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			firstErr = err
		}
	}
	if err := p.inner.Close(); err != nil && firstErr == nil {
		firstErr = err
	}
	return firstErr
}
