package pispeaker

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/JRpersonal/streborn/internal/netutil"
	"github.com/JRpersonal/streborn/internal/streamproxy"
)

const (
	streamProxyPrefix        = "/stream/"
	streamProxyProbeTimeout  = 10 * time.Second
	streamProxyDialTimeout   = 10 * time.Second
	streamProxyHeaderTimeout = 15 * time.Second
	maxPlaylistBytes         = 4 << 20
)

// GuardedPlayer wraps another Player so the audio player never connects to an
// arbitrary URL directly. Play validates the URL, probes it through the SSRF
// guard, then gives the inner player a signed URL on a loopback-only proxy in
// this process. The proxy refetches the stream through the same dial guard
// (which refuses loopback, link-local and metadata addresses, including after
// redirects). Playlists are rewritten so every variant, segment and key URL
// also goes through this proxy and the guarded client.
type GuardedPlayer struct {
	inner        Player
	logger       *slog.Logger
	probeClient  *http.Client
	streamClient *http.Client
	baseURL      string
	srv          *http.Server
	key          [32]byte

	mu      sync.Mutex
	session string
	closed  bool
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
	if tr, ok := probe.Transport.(*http.Transport); ok {
		tr = tr.Clone()
		tr.DialContext = withICY(tr.DialContext)
		probe.Transport = tr
	}
	stream := netutil.GuardedClient(0)
	if tr, ok := stream.Transport.(*http.Transport); ok {
		tr = tr.Clone()
		tr.DialContext = withICY((&net.Dialer{Timeout: streamProxyDialTimeout, Control: netutil.DialGuardSSRF}).DialContext)
		tr.ResponseHeaderTimeout = streamProxyHeaderTimeout
		stream.Transport = tr
	}
	return newGuardedPlayerWithClients(inner, logger, probe, stream)
}

// withICY wraps a dialer so plain HTTP connections pass through the same
// legacy SHOUTcast status-line rewrite the speaker proxy uses.
func withICY(dial func(context.Context, string, string) (net.Conn, error)) func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := dial(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		return streamproxy.NewICYConn(conn), nil
	}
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
	if _, err := rand.Read(p.key[:]); err != nil {
		_ = ln.Close()
		return nil, fmt.Errorf("stream proxy key: %w", err)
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
	rawURL = strings.TrimSpace(rawURL)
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

	session, err := randomHex(16)
	if err != nil {
		return fmt.Errorf("stream proxy session: %w", err)
	}
	proxyURL := p.proxyURL(session, rawURL)
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return errors.New("player is closed")
	}
	p.session = session
	p.mu.Unlock()

	if err := p.inner.Play(ctx, proxyURL); err != nil {
		p.mu.Lock()
		if p.session == session {
			p.session = ""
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
	target, ok := p.targetFromPath(r.URL.Path)
	if !ok {
		http.NotFound(w, r)
		return
	}

	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, target, nil)
	if err != nil {
		http.Error(w, "stream unavailable", http.StatusBadGateway)
		return
	}
	req.Header.Set("User-Agent", "STR-Pi/1.0")
	for _, name := range []string{"Range", "If-Range"} {
		if v := r.Header.Get(name); v != "" {
			req.Header.Set(name, v)
		}
	}
	resp, err := p.streamClient.Do(req)
	if err != nil {
		p.logger.Warn("stream proxy: upstream failed", "err", err)
		http.Error(w, "stream unavailable", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK, http.StatusPartialContent, http.StatusRequestedRangeNotSatisfiable:
	default:
		p.logger.Warn("stream proxy: upstream rejected the stream", "status", resp.StatusCode)
		http.Error(w, "stream unavailable", http.StatusBadGateway)
		return
	}

	finalURL := resp.Request.URL
	if (resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusPartialContent) && isPlaylistResponse(resp, finalURL) {
		p.servePlaylist(w, resp, finalURL)
		return
	}
	copyStreamHeaders(w.Header(), resp.Header)
	w.WriteHeader(resp.StatusCode)
	if _, err := io.Copy(w, resp.Body); err != nil {
		p.logger.Debug("stream proxy: stream ended", "err", err)
	}
}

func (p *GuardedPlayer) servePlaylist(w http.ResponseWriter, resp *http.Response, finalURL *url.URL) {
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxPlaylistBytes+1))
	if err != nil || len(body) > maxPlaylistBytes {
		p.logger.Warn("stream proxy: playlist read failed", "url", finalURL.String(), "err", err)
		http.Error(w, "stream unavailable", http.StatusBadGateway)
		return
	}
	p.mu.Lock()
	session := p.session
	closed := p.closed
	p.mu.Unlock()
	if closed || session == "" {
		http.Error(w, "stream unavailable", http.StatusBadGateway)
		return
	}
	out := rewritePlaylist(body, finalURL.String(), func(target string) string {
		return p.proxyURL(session, target)
	})
	ct := playlistContentType(resp.Header.Get("Content-Type"), string(body))
	copyStreamHeaders(w.Header(), resp.Header)
	w.Header().Del("Content-Range")
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Content-Length", strconv.Itoa(len(out)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(out)
}

// proxyURL signs one target for the current play session. The target is
// carried in the URL itself, so live HLS playlists do not grow server state.
func (p *GuardedPlayer) proxyURL(session, target string) string {
	enc := base64.RawURLEncoding.EncodeToString([]byte(target))
	return p.baseURL + streamProxyPrefix + session + "/" + p.signTarget(session, target) + "/" + enc
}

func (p *GuardedPlayer) signTarget(session, target string) string {
	mac := hmac.New(sha256.New, p.key[:])
	_, _ = mac.Write([]byte(session))
	_, _ = mac.Write([]byte{'\n'})
	_, _ = mac.Write([]byte(target))
	return hex.EncodeToString(mac.Sum(nil)[:16])
}

func (p *GuardedPlayer) targetFromPath(path string) (string, bool) {
	rest, ok := strings.CutPrefix(path, streamProxyPrefix)
	if !ok || len(rest) > 8192 {
		return "", false
	}
	parts := strings.SplitN(rest, "/", 3)
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
		return "", false
	}
	session, sig, enc := parts[0], parts[1], parts[2]
	raw, err := base64.RawURLEncoding.DecodeString(enc)
	if err != nil {
		return "", false
	}
	target := string(raw)
	want := p.signTarget(session, target)
	if !hmac.Equal([]byte(sig), []byte(want)) {
		return "", false
	}
	p.mu.Lock()
	active := !p.closed && p.session != "" && session == p.session
	p.mu.Unlock()
	if !active {
		return "", false
	}
	if err := netutil.SafeHTTPURL(target); err != nil {
		return "", false
	}
	return target, true
}

// isPlaylistResponse reports whether an upstream body must be rewritten so its
// variant, segment and key URLs go through the proxy too.
func isPlaylistResponse(resp *http.Response, finalURL *url.URL) bool {
	ct := strings.ToLower(strings.TrimSpace(strings.Split(resp.Header.Get("Content-Type"), ";")[0]))
	switch ct {
	case "application/vnd.apple.mpegurl", "application/x-mpegurl", "audio/mpegurl",
		"audio/x-mpegurl", "application/mpegurl", "audio/x-scpls", "audio/pls",
		"application/pls+xml":
		return true
	}
	if finalURL != nil {
		path := strings.ToLower(finalURL.Path)
		if strings.HasSuffix(path, ".m3u8") || strings.HasSuffix(path, ".m3u") || strings.HasSuffix(path, ".pls") {
			return true
		}
	}
	return false
}

// rewritePlaylist resolves every playlist, segment and key URI against the
// final upstream URL, then replaces it with a signed local proxy URL. In a PLS
// file only the FileN= entries point at audio; the [playlist] header and the
// metadata lines (NumberOfEntries=, TitleN=, LengthN=) must stay unchanged or
// the player will not recognise the list.
func rewritePlaylist(body []byte, baseURL string, proxyFor func(string) string) []byte {
	text := strings.TrimPrefix(string(body), "\ufeff")
	lines := strings.Split(text, "\n")
	pls := isPLSPlaylist(text)
	for i, raw := range lines {
		line := raw
		cr := ""
		if strings.HasSuffix(line, "\r") {
			line = strings.TrimSuffix(line, "\r")
			cr = "\r"
		}
		trimmed := strings.TrimSpace(line)
		if pls {
			if isPLSFileLine(trimmed) {
				lines[i] = rewritePLSFileLine(line, baseURL, proxyFor) + cr
			}
			continue
		}
		if trimmed == "" {
			continue
		}
		switch {
		case strings.HasPrefix(trimmed, "#"):
			lines[i] = rewriteURIAttributes(line, baseURL, proxyFor) + cr
		default:
			lines[i] = proxyFor(resolvePlaylistURL(baseURL, trimmed)) + cr
		}
	}
	return []byte(strings.Join(lines, "\n"))
}

// isPLSPlaylist reports whether the body is a PLS list, recognised by its
// [playlist] header on the first non-empty line.
func isPLSPlaylist(text string) bool {
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		return strings.EqualFold(line, "[playlist]")
	}
	return false
}

func rewriteURIAttributes(line, baseURL string, proxyFor func(string) string) string {
	colon := strings.IndexByte(line, ':')
	if colon < 0 {
		return line
	}
	var b strings.Builder
	b.WriteString(line[:colon+1])
	rest := line[colon+1:]
	for {
		i := indexURIAttr(rest)
		if i < 0 {
			b.WriteString(rest)
			break
		}
		b.WriteString(rest[:i])
		after := rest[i+len("URI="):]
		if strings.HasPrefix(after, "\"") {
			end := strings.IndexByte(after[1:], '"')
			if end < 0 {
				b.WriteString(rest[i:])
				break
			}
			uri := after[1 : 1+end]
			b.WriteString(`URI="`)
			b.WriteString(proxyFor(resolvePlaylistURL(baseURL, uri)))
			b.WriteString(`"`)
			rest = after[2+end:]
			continue
		}
		end := strings.IndexByte(after, ',')
		var uri, tail string
		if end < 0 {
			uri, tail = strings.TrimSpace(after), ""
		} else {
			uri, tail = strings.TrimSpace(after[:end]), after[end:]
		}
		if uri == "" {
			b.WriteString("URI=")
			rest = after
			continue
		}
		b.WriteString("URI=")
		b.WriteString(proxyFor(resolvePlaylistURL(baseURL, uri)))
		rest = tail
	}
	return b.String()
}

func indexURIAttr(s string) int {
	for off := 0; off < len(s); {
		upper := strings.ToUpper(s[off:])
		idx := strings.Index(upper, "URI=")
		if idx < 0 {
			return -1
		}
		i := off + idx
		if i == 0 || s[i-1] == ',' || s[i-1] == ' ' || s[i-1] == '\t' {
			return i
		}
		off = i + 1
	}
	return -1
}

func isPLSFileLine(trimmed string) bool {
	eq := strings.IndexByte(trimmed, '=')
	if eq <= 0 {
		return false
	}
	key := strings.ToLower(strings.TrimSpace(trimmed[:eq]))
	if !strings.HasPrefix(key, "file") || len(key) == len("file") {
		return false
	}
	for _, c := range key[len("file"):] {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func rewritePLSFileLine(line, baseURL string, proxyFor func(string) string) string {
	eq := strings.IndexByte(line, '=')
	if eq < 0 {
		return line
	}
	val := strings.TrimSpace(line[eq+1:])
	if val == "" {
		return line
	}
	return line[:eq+1] + proxyFor(resolvePlaylistURL(baseURL, val))
}

func resolvePlaylistURL(base, ref string) string {
	b, err := url.Parse(base)
	if err != nil {
		return ref
	}
	r, err := url.Parse(ref)
	if err != nil {
		return ref
	}
	return b.ResolveReference(r).String()
}

func playlistContentType(upstream, body string) string {
	if strings.Contains(body, "#EXT-X-") {
		return "application/vnd.apple.mpegurl"
	}
	if strings.Contains(strings.ToLower(body), "[playlist]") {
		return "audio/x-scpls"
	}
	if ct := strings.TrimSpace(upstream); ct != "" {
		return ct
	}
	return "audio/x-mpegurl"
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

func randomHex(n int) (string, error) {
	b := make([]byte, n)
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
	p.session = ""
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
