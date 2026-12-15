package webui

// A library file whose media server sends no length (#2563).
//
// Measured on a SoundTouch Portable (FW 27.0.6, 2026-12-14): the speaker
// fetches a file it is handed with one plain GET (no Range, no HEAD,
// User-Agent Bose/7.22.0). When the server answers that GET with
// Transfer-Encoding: chunked and no Content-Length, the firmware's APServer
// reads ahead without bound and never frees what it read: about 270 KB per MB
// of audio, 0.4 MB a minute at 192 kbps, until STR's memory guard restarts the
// speaker. The same file served WITH a Content-Length (with or without byte
// ranges) stays flat. A one-hour MP3 from a router's media server rebooted an
// ST20 after some 40 minutes.
//
// So before STR hands the speaker a library file directly, it asks the server
// once (per URL, cached for the agent run) how it serves that file:
//
//   - a plain GET exactly like the speaker's, headers only: a Content-Length
//     there means the speaker gets one too, and the file is handed over
//     directly as always, no extra hop;
//   - without one, a GET for bytes=0-0, whose 206 names the total size in its
//     Content-Range and shows the server can serve ranges.
//
// A file without a length then goes through the agent's file relay
// (/libfile/...): the speaker fetches it from the agent, which streams it from
// the server and answers WITH a Content-Length. The size is the Content-Range
// total when the server named one (its own byte count for exactly this URL),
// else the res@size the media server listed while browsing (sent by the client
// with the play, or remembered from the agent's own listings). The relay never
// holds more than a copy buffer of the file, follows the speaker's byte ranges
// (by asking the server for the same range, or by reading past the skipped
// part when the server has no ranges), and stops the server's transfer when the
// speaker drops the connection.
//
// A server that names no size anywhere (no Content-Length, no ranges, no
// res@size) keeps the direct path: without a total there is no Content-Length
// to give, and an endless relay would only move the same unbounded read-ahead
// to another address. The memory guard's restart with resume (#2559) stays the
// backstop for that case, and the probe's log line names the server's answer
// so a diagnostic bundle shows which case a household has.

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/JRpersonal/streborn/internal/boxurl"
	"github.com/JRpersonal/streborn/internal/netutil"
)

const (
	// fileRelayPath is the agent route a length-less library file is served
	// from. Deliberately not under /stream/: every check that takes a
	// /stream/ address for a radio station must keep reading this as a file.
	fileRelayPath = "/libfile/"
	// fileServeProbeStep bounds each request of the serving probe. A media
	// server on the LAN answers headers in milliseconds.
	fileServeProbeStep = 3 * time.Second
	// fileServeRetryAfter is how long a probe that got no answer is trusted
	// before the next play asks again. A definite answer is kept for the run.
	fileServeRetryAfter = 10 * time.Minute
	// fileServeProbesCap bounds the per-URL cache; the oldest entry goes first.
	fileServeProbesCap = 128
	// speakerFetchUserAgent is the User-Agent the speaker's own fetch sends
	// (FW 27.0.6). Media servers pick a client profile by it, so the probe
	// asks the way the speaker will, to see the answer the speaker will get.
	speakerFetchUserAgent = "Bose/7.22.0"
	// fileRelayHeaderWait bounds how long the relay waits for the server's
	// answer headers. The body has no deadline: a file plays for an hour.
	fileRelayHeaderWait = 10 * time.Second
	// fileRelaySkipBuffer is the read size while the relay reads past the
	// part of a file a seek skipped on a server without ranges: large reads
	// cost the speaker's CPU far less than io.Discard's small ones.
	fileRelaySkipBuffer = 256 << 10
)

// fileServing is what the probe learned about how a server serves one URL.
type fileServing struct {
	// answered: the plain GET got a 200 (or a 206). false = unreachable or
	// an error status; the play then goes direct, exactly as before.
	answered bool
	// length is the plain GET's Content-Length, 0 when it sent none.
	length int64
	// total is the size from the ranged GET (a 206's Content-Range total, or
	// a 200's Content-Length there), 0 when none.
	total int64
	// ranged: the server answered bytes=0-0 with a 206.
	ranged bool
	at     time.Time
}

// fileServeProbes caches the probe per URL. The zero value is ready to use.
type fileServeProbes struct {
	mu    sync.Mutex
	byURL map[string]fileServing
	order []string
}

func (c *fileServeProbes) get(u string, now time.Time) (fileServing, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	fs, ok := c.byURL[u]
	if !ok {
		return fileServing{}, false
	}
	if !fs.answered && now.Sub(fs.at) >= fileServeRetryAfter {
		return fileServing{}, false
	}
	return fs, true
}

func (c *fileServeProbes) put(u string, fs fileServing) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.byURL == nil {
		c.byURL = make(map[string]fileServing)
	}
	if _, have := c.byURL[u]; !have {
		c.order = append(c.order, u)
		if len(c.order) > fileServeProbesCap {
			delete(c.byURL, c.order[0])
			c.order = c.order[1:]
		}
	}
	c.byURL[u] = fs
}

// listedSizeCacheCap bounds the remembered listing sizes, like the object
// ids beside them (libraryRefCacheCap).
const listedSizeCacheCap = 1024

// listedSizeCache maps a track URL the agent listed to the size its media
// server named for it. The zero value is ready to use.
type listedSizeCache struct {
	mu    sync.Mutex
	byURL map[string]int64
	order []string
}

func (c *listedSizeCache) put(u string, size int64) {
	if u == "" || size <= 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.byURL == nil {
		c.byURL = make(map[string]int64)
	}
	if _, have := c.byURL[u]; !have {
		c.order = append(c.order, u)
		if len(c.order) > listedSizeCacheCap {
			delete(c.byURL, c.order[0])
			c.order = c.order[1:]
		}
	}
	c.byURL[u] = size
}

func (c *listedSizeCache) get(u string) int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.byURL[u]
}

// defaultFileServeProbeClient is the client the serving probe asks with when
// a Server sets no fileServeClientFn. The package tests replace it (TestMain)
// with one that returns nil, which skips the probe, so a test with a
// placeholder media server address never dials it.
var defaultFileServeProbeClient = func() *http.Client { return customFileProbeClient() }

// speakerFileURL returns the address the speaker is handed for the library
// file at raw: raw itself when its server sends a length (or cannot be asked),
// the agent's file relay with a length when it does not. didlSize is the
// res@size the media server listed for the file, 0 when unknown. May ask the
// server once per URL; call it where a press may wait a few seconds.
func (s *Server) speakerFileURL(ctx context.Context, raw, mime string, didlSize int64) string {
	if mime == "" || !isPlainHTTPURL(raw) || isUSBLoopbackFile(raw) || isFileRelayURL(raw) {
		return raw
	}
	if netutil.SafeHTTPURL(raw) != nil {
		return raw
	}
	fs, ok := s.fileServeProbes.get(raw, time.Now())
	if !ok {
		clientFn := s.fileServeClientFn
		if clientFn == nil {
			clientFn = defaultFileServeProbeClient
		}
		cl := clientFn()
		if cl == nil {
			return raw
		}
		fs = s.probeFileServing(ctx, cl, raw)
		s.fileServeProbes.put(raw, fs)
	}
	if !fs.answered || fs.length > 0 {
		return raw
	}
	if didlSize <= 0 {
		didlSize = s.listedSizes.get(raw)
	}
	size := fs.total
	if size <= 0 {
		size = didlSize
	} else if didlSize > 0 && didlSize != size {
		s.logger.Info("library file: the media server's listed size differs from what it serves, using the served one",
			"url", raw, "listedSize", didlSize, "servedSize", size)
	}
	if size <= 0 {
		s.logger.Warn("library file: its media server sends no length and names no size, handing it to the speaker directly (the memory guard is the backstop)",
			"url", raw)
		return raw
	}
	relay := fileRelayURL(raw, size, fs.ranged, mime)
	if !fs.ranged {
		// A jump makes the speaker ask for the file from another byte. A
		// server without ranges makes the relay read up to that byte, which
		// over the speaker's Wi-Fi runs at well under a megabyte a second
		// (Portable, 2026-12-16), and the speaker gives up after ten seconds:
		// a jump past the first few minutes cannot land. So the server is
		// taken as one that cannot jump, the way a failed jump marks it
		// (seekfail.go): the clients hide the bar, a jump is refused with a
		// reason, and the speaker is not told the file is seekable.
		if host, fresh := s.seekBlocked.mark(raw); fresh {
			s.logger.Info("library file: its media server serves no byte ranges, jumping is off for its songs",
				"server", host)
		}
	}
	s.logger.Info("library file: its media server sends no length, playing it through the agent with one",
		"url", raw, "size", size, "serverRanges", fs.ranged, "relay", relay)
	return relay
}

// probeFileServing asks the server how it serves raw and logs the answer
// with the headers that tell it.
func (s *Server) probeFileServing(ctx context.Context, cl *http.Client, raw string) fileServing {
	start := time.Now()
	fs := fileServing{at: start}
	attrs := []any{"url", raw}
	plain, err := fileServeStep(ctx, cl, raw, false)
	if err != nil {
		s.logger.Info("library file: how its media server serves it", append(attrs,
			"answered", false, "err", err.Error(), "probeMs", time.Since(start).Milliseconds())...)
		fs.at = time.Now()
		return fs
	}
	fs.answered = plain.status == http.StatusOK || plain.status == http.StatusPartialContent
	if fs.answered && plain.length > 0 {
		fs.length = plain.length
	}
	attrs = append(attrs, plain.attrs("")...)
	if fs.answered && fs.length <= 0 {
		if ranged, err := fileServeStep(ctx, cl, raw, true); err == nil {
			switch ranged.status {
			case http.StatusPartialContent:
				fs.ranged = true
				fs.total = contentRangeTotal(ranged.contentRange)
			case http.StatusOK:
				fs.total = ranged.length
			}
			attrs = append(attrs, ranged.attrs("range")...)
		} else {
			attrs = append(attrs, "rangeErr", err.Error())
		}
	}
	verdict := "sends a length, direct"
	switch {
	case !fs.answered:
		verdict = "no usable answer, direct"
	case fs.length <= 0 && fs.total > 0:
		verdict = "no length, relay with the served size"
	case fs.length <= 0:
		verdict = "no length, no size from a range"
	}
	s.logger.Info("library file: how its media server serves it", append(attrs,
		"verdict", verdict, "probeMs", time.Since(start).Milliseconds())...)
	fs.at = time.Now()
	return fs
}

// fileServeAnswer is the part of one probe answer that matters.
type fileServeAnswer struct {
	status                                   int
	length                                   int64
	transferEncoding, acceptRanges, ctype    string
	contentRange, transferMode, contentFeats string
}

func (a fileServeAnswer) attrs(prefix string) []any {
	k := func(name string) string {
		if prefix == "" {
			return name
		}
		return prefix + strings.ToUpper(name[:1]) + name[1:]
	}
	out := []any{k("status"), a.status, k("contentLength"), a.length,
		k("transferEncoding"), a.transferEncoding, k("acceptRanges"), a.acceptRanges,
		k("contentType"), a.ctype}
	if a.contentRange != "" {
		out = append(out, k("contentRange"), a.contentRange)
	}
	if a.transferMode != "" {
		out = append(out, k("transferMode"), a.transferMode)
	}
	if a.contentFeats != "" {
		out = append(out, k("contentFeatures"), a.contentFeats)
	}
	return out
}

// fileServeStep runs one request of the probe: a plain GET like the speaker's,
// or one for bytes=0-0. Only the headers are read; the body is closed unread.
func fileServeStep(ctx context.Context, cl *http.Client, raw string, ranged bool) (fileServeAnswer, error) {
	ctx, cancel := context.WithTimeout(ctx, fileServeProbeStep)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return fileServeAnswer{}, err
	}
	req.Header.Set("User-Agent", speakerFetchUserAgent)
	// The speaker asks for no compression; naming identity also keeps Go's
	// transport from asking for gzip and hiding the server's Content-Length.
	req.Header.Set("Accept-Encoding", "identity")
	if ranged {
		req.Header.Set("Range", "bytes=0-0")
	}
	resp, err := cl.Do(req)
	if err != nil {
		return fileServeAnswer{}, err
	}
	defer resp.Body.Close()
	a := fileServeAnswer{
		status:           resp.StatusCode,
		length:           resp.ContentLength,
		transferEncoding: strings.Join(resp.TransferEncoding, ","),
		acceptRanges:     resp.Header.Get("Accept-Ranges"),
		ctype:            resp.Header.Get("Content-Type"),
		contentRange:     resp.Header.Get("Content-Range"),
		transferMode:     resp.Header.Get("transferMode.dlna.org"),
		contentFeats:     resp.Header.Get("contentFeatures.dlna.org"),
	}
	if a.length < 0 {
		a.length = 0
	}
	return a, nil
}

// fileRelayURL is the agent address the speaker fetches raw from with a
// Content-Length of size. ranged says the server serves byte ranges. The
// path ends in the file's own name, so the speaker and every log still see
// which file and which format it is.
func fileRelayURL(raw string, size int64, ranged bool, mime string) string {
	q := url.Values{}
	q.Set("u", base64.RawURLEncoding.EncodeToString([]byte(raw)))
	q.Set("n", strconv.FormatInt(size, 10))
	if ranged {
		q.Set("r", "1")
	}
	return "http://" + boxurl.Authority + fileRelayPath + url.PathEscape(fileRelayName(raw, mime)) + "?" + q.Encode()
}

// fileRelayName is the last path segment of raw, reduced to plain characters,
// with an extension that matches mime when it has none.
func fileRelayName(raw, mime string) string {
	name := ""
	if u, err := url.Parse(raw); err == nil {
		name = path.Base(u.Path)
	}
	var b strings.Builder
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
		if b.Len() >= 80 {
			break
		}
	}
	name = strings.Trim(b.String(), "._")
	if name == "" {
		name = "track"
	}
	if mimeFromURL(name) == "" {
		if ext := extForMime(mime); ext != "" {
			name += ext
		}
	}
	return name
}

// extForMime is the file extension of an audio MIME, "" when unknown.
func extForMime(mime string) string {
	m := strings.ToLower(strings.TrimSpace(mime))
	if i := strings.IndexByte(m, ';'); i >= 0 {
		m = strings.TrimSpace(m[:i])
	}
	switch m {
	case "audio/mpeg", "audio/mp3", "audio/x-mpeg":
		return ".mp3"
	case "audio/flac", "audio/x-flac":
		return ".flac"
	case "audio/wav", "audio/x-wav", "audio/wave", "audio/l16":
		return ".wav"
	case "audio/mp4", "audio/m4a", "audio/x-m4a", "audio/aac":
		return ".m4a"
	case "audio/ogg", "application/ogg":
		return ".ogg"
	case "audio/aiff", "audio/x-aiff":
		return ".aiff"
	}
	return ""
}

// fileRelayTarget is what a relay address carries.
type fileRelayTarget struct {
	origin string
	size   int64
	ranged bool
}

// parseFileRelayURL reads a relay address, on any host (a group member is
// handed the master's LAN address of the same path). ok is false for anything
// else.
func parseFileRelayURL(raw string) (fileRelayTarget, bool) {
	if !strings.Contains(raw, fileRelayPath) {
		return fileRelayTarget{}, false
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || !strings.HasPrefix(u.Path, fileRelayPath) {
		return fileRelayTarget{}, false
	}
	return fileRelayTargetFromQuery(u.Query())
}

func fileRelayTargetFromQuery(q url.Values) (fileRelayTarget, bool) {
	b, err := base64.RawURLEncoding.DecodeString(q.Get("u"))
	if err != nil {
		return fileRelayTarget{}, false
	}
	origin := string(b)
	if !isPlainHTTPURL(origin) || netutil.SafeHTTPURL(origin) != nil {
		return fileRelayTarget{}, false
	}
	size, err := strconv.ParseInt(q.Get("n"), 10, 64)
	if err != nil || size <= 0 {
		return fileRelayTarget{}, false
	}
	return fileRelayTarget{origin: origin, size: size, ranged: q.Get("r") == "1"}, true
}

// isFileRelayURL reports whether raw is a file relay address.
func isFileRelayURL(raw string) bool {
	_, ok := parseFileRelayURL(raw)
	return ok
}

// fileRelayOrigin returns the media server address behind a relay address,
// and any other address unchanged. Everything that keys a library file by
// its address (lengths learned, keys saved, the Library row the app marks,
// the server that failed a jump) keys it by this one.
func fileRelayOrigin(raw string) string {
	if t, ok := parseFileRelayURL(raw); ok {
		return t.origin
	}
	return raw
}

// fileRelayClient fetches the file for the relay: the SSRF dial guard of every
// other upstream fetch, a bound on the wait for headers, none on the body.
var fileRelayClient = func() *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			DialContext:           (&net.Dialer{Timeout: fileRelayHeaderWait, Control: netutil.DialGuardSSRF}).DialContext,
			ResponseHeaderTimeout: fileRelayHeaderWait,
			DisableCompression:    true,
			MaxIdleConns:          2,
			IdleConnTimeout:       30 * time.Second,
		},
	}
}()

// byteSpan is one byte range of a file, both ends inclusive.
type byteSpan struct{ from, to int64 }

// errRangeUnsatisfiable is a Range header that names no byte of the file.
var errRangeUnsatisfiable = errors.New("range not satisfiable")

// parseSingleRange reads a Range header against a file of size bytes. ok is
// false when there is none, or one the relay does not serve (several ranges,
// another unit): the whole file is then sent, as RFC 9110 allows.
func parseSingleRange(h string, size int64) (byteSpan, bool, error) {
	h = strings.TrimSpace(h)
	if h == "" || !strings.HasPrefix(strings.ToLower(h), "bytes=") {
		return byteSpan{}, false, nil
	}
	spec := strings.TrimSpace(h[len("bytes="):])
	if strings.Contains(spec, ",") {
		return byteSpan{}, false, nil
	}
	dash := strings.IndexByte(spec, '-')
	if dash < 0 {
		return byteSpan{}, false, nil
	}
	first, last := strings.TrimSpace(spec[:dash]), strings.TrimSpace(spec[dash+1:])
	if first == "" {
		// The last n bytes.
		n, err := strconv.ParseInt(last, 10, 64)
		if err != nil || n <= 0 {
			return byteSpan{}, false, errRangeUnsatisfiable
		}
		if n > size {
			n = size
		}
		return byteSpan{from: size - n, to: size - 1}, true, nil
	}
	from, err := strconv.ParseInt(first, 10, 64)
	if err != nil || from < 0 {
		return byteSpan{}, false, nil
	}
	if from >= size {
		return byteSpan{}, false, errRangeUnsatisfiable
	}
	to := size - 1
	if last != "" {
		t, err := strconv.ParseInt(last, 10, 64)
		if err != nil || t < from {
			return byteSpan{}, false, nil
		}
		if t < to {
			to = t
		}
	}
	return byteSpan{from: from, to: to}, true, nil
}

// handleFileRelay serves a length-less library file to the speaker with a
// Content-Length (GET/HEAD /libfile/<name>?u=<base64 url>&n=<size>[&r=1]).
func (s *Server) handleFileRelay(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodGet, http.MethodHead) {
		return
	}
	t, ok := fileRelayTargetFromQuery(r.URL.Query())
	if !ok {
		http.Error(w, "bad file relay address", http.StatusBadRequest)
		return
	}
	span, partial, err := parseSingleRange(r.Header.Get("Range"), t.size)
	if err != nil {
		w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", t.size))
		http.Error(w, "range not satisfiable", http.StatusRequestedRangeNotSatisfiable)
		return
	}
	if !partial {
		span = byteSpan{from: 0, to: t.size - 1}
	}
	want := span.to - span.from + 1
	mime := mimeFromURL(r.URL.Path)
	writeHead := func(ctype string) {
		h := w.Header()
		if ctype == "" {
			ctype = mime
		}
		if ctype == "" {
			ctype = "application/octet-stream"
		}
		h.Set("Content-Type", ctype)
		h.Set("Content-Length", strconv.FormatInt(want, 10))
		h.Set("Accept-Ranges", "bytes")
		if partial {
			h.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", span.from, span.to, t.size))
			w.WriteHeader(http.StatusPartialContent)
			return
		}
		w.WriteHeader(http.StatusOK)
	}
	if r.Method == http.MethodHead {
		writeHead("")
		return
	}
	start := time.Now()
	ctx := r.Context()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, t.origin, nil)
	if err != nil {
		http.Error(w, "bad upstream address", http.StatusBadGateway)
		return
	}
	ua := r.UserAgent()
	if ua == "" {
		ua = speakerFetchUserAgent
	}
	req.Header.Set("User-Agent", ua)
	req.Header.Set("Accept-Encoding", "identity")
	askedRange := t.ranged && span.from > 0
	if askedRange {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", span.from, span.to))
	}
	resp, err := fileRelayClient.Do(req)
	if err != nil {
		s.logger.Warn("library file relay: the media server did not answer", "url", t.origin, "err", err)
		http.Error(w, "media server unreachable", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	skip := int64(0)
	switch {
	case askedRange && resp.StatusCode == http.StatusPartialContent:
		got, _, ok := parseContentRangeSpan(resp.Header.Get("Content-Range"))
		if !ok || got != span.from {
			s.logger.Warn("library file relay: the media server answered another range than asked",
				"url", t.origin, "asked", span.from, "contentRange", resp.Header.Get("Content-Range"))
			http.Error(w, "upstream range mismatch", http.StatusBadGateway)
			return
		}
	case resp.StatusCode == http.StatusOK:
		// The whole file: a plain fetch, or a server that ignored the range.
		// Read past what the speaker did not ask for.
		skip = span.from
	default:
		s.logger.Warn("library file relay: the media server refused the file", "url", t.origin, "status", resp.StatusCode)
		http.Error(w, "upstream status: "+resp.Status, http.StatusBadGateway)
		return
	}
	ctype := resp.Header.Get("Content-Type")
	if !strings.HasPrefix(strings.ToLower(ctype), "audio/") {
		ctype = ""
	}
	// The headers go out before any skip: the speaker gives a request about
	// ten seconds to answer, and reading past a large part of a file on a
	// server without ranges takes longer than that over its Wi-Fi.
	writeHead(ctype)
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
	s.logger.Info("library file relay: start", "url", t.origin, "size", t.size,
		"range", r.Header.Get("Range"), "from", span.from, "bytes", want,
		"upstreamStatus", resp.StatusCode, "skip", skip,
		"upstreamLength", resp.ContentLength, "upstreamTransferEncoding", strings.Join(resp.TransferEncoding, ","),
		"waitMs", time.Since(start).Milliseconds())
	if skip > 0 {
		skipStart := time.Now()
		n, err := io.CopyBuffer(io.Discard, io.LimitReader(resp.Body, skip), make([]byte, fileRelaySkipBuffer))
		if err == nil && n < skip {
			err = io.ErrUnexpectedEOF
		}
		if err != nil {
			s.logger.Warn("library file relay: could not read up to the requested position",
				"url", t.origin, "from", span.from, "read", n, "err", err,
				"skipMs", time.Since(skipStart).Milliseconds())
			return
		}
		s.logger.Info("library file relay: read up to the requested position (the server has no ranges)",
			"url", t.origin, "from", span.from, "skipMs", time.Since(skipStart).Milliseconds())
	}
	sent, err := io.CopyN(w, resp.Body, want)
	why := "complete"
	switch {
	case ctx.Err() != nil:
		why = "speaker closed the connection"
	case errors.Is(err, io.EOF):
		why = "the media server ended early"
	case err != nil:
		why = "copy error: " + err.Error()
	}
	s.logger.Info("library file relay: end", "url", t.origin, "from", span.from, "sent", sent, "of", want,
		"why", why, "elapsedSec", int(time.Since(start).Seconds()))
}

// parseContentRangeSpan reads "bytes a-b/total": the first byte, the total
// (0 when "*"), and whether it parsed.
func parseContentRangeSpan(h string) (first, total int64, ok bool) {
	h = strings.TrimSpace(h)
	if !strings.HasPrefix(strings.ToLower(h), "bytes ") {
		return 0, 0, false
	}
	spec := strings.TrimSpace(h[len("bytes "):])
	slash := strings.IndexByte(spec, '/')
	dash := strings.IndexByte(spec, '-')
	if slash < 0 || dash < 0 || dash > slash {
		return 0, 0, false
	}
	f, err := strconv.ParseInt(strings.TrimSpace(spec[:dash]), 10, 64)
	if err != nil || f < 0 {
		return 0, 0, false
	}
	return f, contentRangeTotal(h), true
}
