package main

import (
	"crypto/tls"
	"encoding/binary"
	"log/slog"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// console_tls: what a Lifestyle console does when it reaches STR instead of
// the dead Bose cloud (discussion #2091, consolecloud.go).
//
// The one open question of that experiment is whether the console accepts the
// certificate STR's marge-tls listener presents, signed by the speaker's own
// root CA that the console has never seen. So for connections from the
// console's address on the link (and only those) the agent notes:
//
//   - the TLS hello (the name the console asked for, SNI),
//   - the handshake outcome: accepted (seen at the first request of the
//     connection) or the exact error net/http reports ("remote error: tls:
//     unknown certificate authority" is the console refusing the cert),
//   - every request: method, path (ids folded) and the status STR answered.
//
// No body, no header, no query, no token is kept. INFO lines are rate-limited
// like the console recorder's. The diagnostic gets the table as console_tls.

const (
	consoleTLSMaxEvents = 24
	consoleTLSMaxPaths  = 64
	consoleTLSMaxErrors = 16
	consoleTLSMaxConns  = 256
	consoleTLSLogBurst  = 30
	consoleTLSLogRefill = 15 * time.Second
)

// consoleTLSEvent is one handshake of the console with STR.
type consoleTLSEvent struct {
	At      time.Time `json:"at"`
	Outcome string    `json:"outcome"`
	SNI     string    `json:"sni"`
	Version string    `json:"version,omitempty"`
	Error   string    `json:"error,omitempty"`
}

// consolePathRow is one request shape the console sent to STR.
type consolePathRow struct {
	Method    string    `json:"method"`
	Path      string    `json:"path"`
	Status    int       `json:"status"`
	TLS       bool      `json:"tls"`
	SNI       string    `json:"sni,omitempty"`
	Count     int       `json:"count"`
	FirstSeen time.Time `json:"firstSeen"`
	LastSeen  time.Time `json:"lastSeen"`

	seq int
}

// consoleTLSSnapshot is the recorder's part of the console_tls section.
type consoleTLSSnapshot struct {
	Watching        bool              `json:"watching"`
	Hellos          int               `json:"hellos"`
	HandshakesOK    int               `json:"handshakesAccepted"`
	HandshakeErrors int               `json:"handshakeErrors"`
	ErrorKinds      map[string]int    `json:"errorKinds,omitempty"`
	Recent          []consoleTLSEvent `json:"recentHandshakes"`
	Requests        []consolePathRow  `json:"requests"`
	DroppedRows     int               `json:"droppedRows,omitempty"`
}

// consoleTLSRecorder keeps what the console did on STR's listeners.
type consoleTLSRecorder struct {
	mu sync.Mutex

	set              bool
	netw, mask, self uint32

	logger *slog.Logger

	hellos    int
	okCount   int
	errCount  int
	sniByConn map[string]string
	okConns   map[string]bool
	events    []consoleTLSEvent
	errKinds  map[string]int
	paths     map[string]*consolePathRow
	seq       int
	dropped   int

	tokens     float64
	refilledAt time.Time
	suppressed int
}

func newConsoleTLSRecorder() *consoleTLSRecorder {
	return &consoleTLSRecorder{
		sniByConn: map[string]string{},
		okConns:   map[string]bool{},
		errKinds:  map[string]int{},
		paths:     map[string]*consolePathRow{},
		tokens:    consoleTLSLogBurst,
	}
}

// consoleTLSRec is the agent's one TLS recorder; it watches nothing until the
// Lifestyle experiment points it at the console link (watch).
var consoleTLSRec = newConsoleTLSRecorder()

// watch starts recording for peers on link, the module itself excluded.
func (c *consoleTLSRecorder) watch(link linkNet, logger *slog.Logger, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.mask = binary.BigEndian.Uint32(net.IP(link.ipn.Mask).To4())
	c.netw = ip4u(link.ipn.IP) & c.mask
	c.self = ip4u(link.self)
	c.set = true
	c.logger = logger
	c.refilledAt = now
}

// ipOf reads the address part of a "host:port" (or a bare host) as IPv4.
func ipOf(addr string) (uint32, bool) {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	ip := net.ParseIP(strings.TrimPrefix(host, "::ffff:"))
	if ip == nil || ip.To4() == nil {
		return 0, false
	}
	return ip4u(ip), true
}

// peerLocked reports whether addr is the console: on the link, neither the
// module nor the network or broadcast address.
func (c *consoleTLSRecorder) peerLocked(addr string) bool {
	if !c.set {
		return false
	}
	a, ok := ipOf(addr)
	if !ok {
		return false
	}
	bc := c.netw | ^c.mask
	return a&c.mask == c.netw && a != c.self && a != c.netw && a != bc
}

func (c *consoleTLSRecorder) isPeer(addr string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.peerLocked(addr)
}

// isModule reports whether addr is the module's own address on the watched
// link: the firmware's own connections arrive from there once the console
// names point at it, and they are the speaker's, not the console's.
func (c *consoleTLSRecorder) isModule(addr string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.set {
		return false
	}
	a, ok := ipOf(addr)
	return ok && a == c.self
}

// hello notes a ClientHello from the console and the name it asked for.
func (c *consoleTLSRecorder) hello(remote, sni string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.peerLocked(remote) {
		return
	}
	c.hellos++
	if len(c.sniByConn) >= consoleTLSMaxConns {
		clear(c.sniByConn)
	}
	c.sniByConn[remote] = sniLabel(sni)
}

func sniLabel(sni string) string {
	if sni == "" {
		return "(none)"
	}
	if len(sni) > 100 {
		return sni[:100] + "..."
	}
	return strings.ToLower(sni)
}

// noteErrorLine takes one line of the TLS listener's error log. It reports
// whether the line was a handshake error of the console, which it then
// records and logs at INFO itself.
func (c *consoleTLSRecorder) noteErrorLine(line string, now time.Time) bool {
	_, rest, ok := strings.Cut(line, "TLS handshake error from ")
	if !ok {
		return false
	}
	addr, errText, ok := strings.Cut(rest, ": ")
	if !ok {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.peerLocked(addr) {
		return false
	}
	sni, seen := c.sniByConn[addr]
	if !seen {
		sni = "(no hello)"
	}
	delete(c.sniByConn, addr)
	errText = strings.TrimSpace(errText)
	if len(errText) > 160 {
		errText = errText[:160] + "..."
	}
	c.errCount++
	if _, ok := c.errKinds[errText]; ok || len(c.errKinds) < consoleTLSMaxErrors {
		c.errKinds[errText]++
	}
	c.addEvent(consoleTLSEvent{At: now, Outcome: "error", SNI: sni, Error: errText})
	if c.logger != nil && c.allowLog(now) {
		c.logger.Info("console TLS handshake failed", c.logArgs("sni", sni, "err", errText)...)
	}
	return true
}

func (c *consoleTLSRecorder) addEvent(e consoleTLSEvent) {
	if len(c.events) >= consoleTLSMaxEvents {
		copy(c.events, c.events[1:])
		c.events = c.events[:len(c.events)-1]
	}
	c.events = append(c.events, e)
}

// handshakeOK records the first request on a TLS connection of the console:
// it got that far, so the handshake was accepted.
func (c *consoleTLSRecorder) handshakeOK(r *http.Request, now time.Time) {
	if r.TLS == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.peerLocked(r.RemoteAddr) || c.okConns[r.RemoteAddr] {
		return
	}
	if len(c.okConns) >= consoleTLSMaxConns {
		clear(c.okConns)
	}
	c.okConns[r.RemoteAddr] = true
	delete(c.sniByConn, r.RemoteAddr)
	c.okCount++
	sni := sniLabel(r.TLS.ServerName)
	ver := tls.VersionName(r.TLS.Version)
	c.addEvent(consoleTLSEvent{At: now, Outcome: "accepted", SNI: sni, Version: ver})
	if c.logger != nil && c.allowLog(now) {
		c.logger.Info("console TLS handshake accepted", c.logArgs("sni", sni, "version", ver)...)
	}
}

// request records one answered request of the console.
func (c *consoleTLSRecorder) request(r *http.Request, status int, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.peerLocked(r.RemoteAddr) {
		return
	}
	path := consolePathLabel(r.URL.Path)
	method := r.Method
	if len(method) > 10 {
		method = method[:10]
	}
	sni := ""
	if r.TLS != nil {
		sni = sniLabel(r.TLS.ServerName)
	}
	key := method + " " + path + " " + strconv.Itoa(status) + " " + sni
	row := c.paths[key]
	if row == nil {
		if len(c.paths) >= consoleTLSMaxPaths {
			c.dropped++
			return
		}
		c.seq++
		row = &consolePathRow{Method: method, Path: path, Status: status, TLS: r.TLS != nil, SNI: sni, FirstSeen: now, seq: c.seq}
		c.paths[key] = row
		if c.logger != nil && c.allowLog(now) {
			c.logger.Info("console asked STR", c.logArgs("method", method, "path", path, "status", status, "tls", r.TLS != nil, "sni", sni)...)
		}
	}
	row.Count++
	row.LastSeen = now
}

// consolePathLabel is a request path as the table shows it: segments that
// look like an id, an account or a mail address are folded, so the table
// carries no device or account identity.
func consolePathLabel(p string) string {
	if p == "" {
		return "/"
	}
	segs := strings.Split(p, "/")
	for i, s := range segs {
		switch {
		case s == "":
		case strings.Contains(s, "@") || strings.Contains(strings.ToLower(s), "%40"):
			segs[i] = "{email}"
		case len(s) > 40:
			segs[i] = "{long}"
		case looksLikeID(s):
			segs[i] = "{id}"
		}
	}
	out := strings.Join(segs, "/")
	if len(out) > 120 {
		out = out[:120] + "..."
	}
	return out
}

// looksLikeID reports a segment of 6 or more characters made of hex digits,
// dashes, colons and dots with at least one digit in it: a device id, a
// serial, a uuid, an account number.
func looksLikeID(s string) bool {
	if len(s) < 6 {
		return false
	}
	digit := false
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
			digit = true
		case r >= 'a' && r <= 'f', r >= 'A' && r <= 'F', r == '-', r == ':', r == '.', r == '_':
		default:
			return false
		}
	}
	return digit
}

func (c *consoleTLSRecorder) allowLog(now time.Time) bool {
	if el := now.Sub(c.refilledAt); el > 0 {
		c.tokens += float64(el) / float64(consoleTLSLogRefill)
		if c.tokens > consoleTLSLogBurst {
			c.tokens = consoleTLSLogBurst
		}
		c.refilledAt = now
	}
	if c.tokens < 1 {
		c.suppressed++
		return false
	}
	c.tokens--
	return true
}

func (c *consoleTLSRecorder) logArgs(args ...any) []any {
	if c.suppressed > 0 {
		args = append(args, "suppressed", c.suppressed)
		c.suppressed = 0
	}
	return args
}

func (c *consoleTLSRecorder) snapshot() consoleTLSSnapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := consoleTLSSnapshot{
		Watching:        c.set,
		Hellos:          c.hellos,
		HandshakesOK:    c.okCount,
		HandshakeErrors: c.errCount,
		Recent:          append([]consoleTLSEvent{}, c.events...),
		Requests:        make([]consolePathRow, 0, len(c.paths)),
		DroppedRows:     c.dropped,
	}
	if len(c.errKinds) > 0 {
		s.ErrorKinds = make(map[string]int, len(c.errKinds))
		for k, v := range c.errKinds {
			s.ErrorKinds[k] = v
		}
	}
	for _, row := range c.paths {
		s.Requests = append(s.Requests, *row)
	}
	sort.Slice(s.Requests, func(i, j int) bool { return s.Requests[i].seq < s.Requests[j].seq })
	return s
}

// consoleStatusWriter remembers the status a handler answered with. Write is
// the embedded writer's own: a handler that writes without WriteHeader
// answered 200, which is what withConsoleTLS assumes for status 0.
type consoleStatusWriter struct {
	http.ResponseWriter
	status int
}

func (w *consoleStatusWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

// Unwrap lets http.ResponseController reach the real writer.
func (w *consoleStatusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *consoleStatusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// withConsoleTLS wraps a marge handler: a request from the console is
// recorded (handshake accepted, method, path, status); every other request
// passes untouched.
func withConsoleTLS(rec *consoleTLSRecorder, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !rec.isPeer(r.RemoteAddr) {
			next.ServeHTTP(w, r)
			return
		}
		rec.handshakeOK(r, time.Now())
		sw := &consoleStatusWriter{ResponseWriter: w}
		next.ServeHTTP(sw, r)
		status := sw.status
		if status == 0 {
			status = http.StatusOK
		}
		rec.request(r, status, time.Now())
	})
}

// withConsoleHello returns cfg with a GetConfigForClient hook that notes the
// console's ClientHello. The hook returns no config of its own, so the
// handshake goes on with cfg unchanged.
func withConsoleHello(rec *consoleTLSRecorder, cfg *tls.Config) *tls.Config {
	cfg.GetConfigForClient = func(hi *tls.ClientHelloInfo) (*tls.Config, error) {
		if hi != nil && hi.Conn != nil {
			rec.hello(hi.Conn.RemoteAddr().String(), hi.ServerName)
		}
		return nil, nil
	}
	return cfg
}
