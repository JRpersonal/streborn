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
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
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
	"syscall"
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
	fileServeProbeStep = 1500 * time.Millisecond
	// fileServeProbeBudget bounds the whole probe (both requests). A server
	// slower than that is handed over directly, as before, and asked again
	// after fileServeRetryAfter.
	fileServeProbeBudget = 1500 * time.Millisecond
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
	// ctype and features are the plain answer's Content-Type and
	// contentFeatures.dlna.org: what tells a transcode from the file itself.
	ctype, features string
	at              time.Time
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
var defaultFileServeProbeClient = func() *http.Client { return libraryLANClient(fileServeProbeStep, fileServeProbeStep) }

// speakerFileURL returns the address the speaker is handed for the library
// file at raw: raw itself when its server sends a length (or cannot be asked,
// or names no size that can be trusted), the agent's file relay with a length
// when it does not. didlSize is the res@size the media server listed for the
// file, 0 when unknown; dur its play length, 0 when unknown. May ask the
// server once per URL (fileServeProbeBudget); a caller that holds boxCmdMu
// should have called warmFileServing before taking it.
func (s *Server) speakerFileURL(ctx context.Context, raw, mime string, didlSize int64, dur time.Duration) string {
	if !relayCandidate(raw, mime) {
		return raw
	}
	fs, ok := s.fileServing(ctx, raw)
	if !ok || !fs.answered || fs.length > 0 {
		return raw
	}
	if s.relaySizeWrong.has(raw) {
		s.logger.Info("library file: its size did not match what its server sent last time, handing it to the speaker directly",
			"url", raw)
		return raw
	}
	if didlSize <= 0 {
		didlSize = s.listedSizes.get(raw)
	}
	if dur <= 0 {
		dur = s.trackLens.get(raw)
	}
	size, from := fs.total, "the server's Content-Range total"
	if size <= 0 {
		if why := listedSizeDistrust(fs, mime, didlSize, dur); why != "" {
			s.logger.Warn("library file: its media server sends no length and no size it can be trusted with, handing it to the speaker directly (the memory guard is the backstop)",
				"url", raw, "listedSize", didlSize, "durationSec", int(dur.Seconds()), "why", why)
			return raw
		}
		size, from = didlSize, "the listed size"
	} else if didlSize > 0 && didlSize != size {
		s.logger.Info("library file: the media server's listed size differs from what it serves, using the served one",
			"url", raw, "listedSize", didlSize, "servedSize", size)
	}
	relay := s.fileRelays.register(fileRelayTarget{origin: raw, size: size, ranged: fs.ranged}, mime)
	if !fs.ranged {
		// A jump makes the speaker ask for the file from another byte. A
		// server without ranges makes the relay read up to that byte, which
		// over the speaker's Wi-Fi ran at ~600 KB/s (Portable, 2026-12-16),
		// and the speaker gives up a request after ten seconds: a jump past
		// the first minutes cannot land. So jumping is off for this file (not
		// for its whole server: other files there may well serve ranges): the
		// clients hide the bar, a jump is refused with a reason, and the
		// speaker is not told the file is seekable.
		s.relayNoJump.put(raw)
	}
	s.logger.Info("library file: its media server sends no length, playing it through the agent with one",
		"url", raw, "size", size, "sizeFrom", from, "serverRanges", fs.ranged, "relay", relay)
	return relay
}

// relayCandidate reports whether raw is a library file the serving probe
// applies to: a plain-HTTP file with a MIME on a media server, not a stick
// file, not already the relay.
func relayCandidate(raw, mime string) bool {
	if mime == "" || !isPlainHTTPURL(raw) || isUSBLoopbackFile(raw) || isFileRelayURL(raw) {
		return false
	}
	return libraryURLAllowed(raw)
}

// fileServing returns the cached probe of raw, probing it first when there
// is none. ok is false when no probe could be taken (no client in tests).
func (s *Server) fileServing(ctx context.Context, raw string) (fileServing, bool) {
	if fs, ok := s.fileServeProbes.get(raw, time.Now()); ok {
		return fs, true
	}
	clientFn := s.fileServeClientFn
	if clientFn == nil {
		clientFn = defaultFileServeProbeClient
	}
	cl := clientFn()
	if cl == nil {
		return fileServing{}, false
	}
	ctx, cancel := context.WithTimeout(ctx, fileServeProbeBudget)
	defer cancel()
	fs := s.probeFileServing(ctx, cl, raw)
	s.fileServeProbes.put(raw, fs)
	return fs, true
}

// warmFileServing asks the server of a library file how it serves it, so the
// push that follows (under boxCmdMu, or at the next track change) reads the
// answer from the cache instead of waiting on the network.
func (s *Server) warmFileServing(ctx context.Context, raw, mime string) {
	if relayCandidate(raw, mime) {
		_, _ = s.fileServing(ctx, raw)
	}
}

// listedSizeDistrust says why the res@size a media server listed cannot be
// used as the length of what it serves, "" when it can. A server that
// transcodes (FLAC to LPCM, say) streams without a length and without ranges
// and lists the SOURCE file's size: a Content-Length from it would cut the
// song short or leave the speaker waiting for bytes that never come.
func listedSizeDistrust(fs fileServing, mime string, size int64, dur time.Duration) string {
	if size <= 0 {
		return "no size listed"
	}
	if strings.Contains(strings.ToUpper(fs.features), "DLNA.ORG_CI=1") {
		return "the server says it converts the file (DLNA.ORG_CI=1)"
	}
	served := strings.ToLower(strings.TrimSpace(strings.SplitN(fs.ctype, ";", 2)[0]))
	listed := strings.ToLower(strings.TrimSpace(strings.SplitN(mime, ";", 2)[0]))
	if strings.HasPrefix(served, "audio/") && listed != "" && extForMime(served) != extForMime(listed) {
		return "the server sends " + served + " for a file listed as " + listed
	}
	kind := served
	if !strings.HasPrefix(kind, "audio/") {
		kind = listed
	}
	pcm := isPCMMime(kind)
	if dur <= 0 {
		if pcm {
			// Uncompressed audio is what a transcode produces; without a
			// length there is no way to tell its size from the source's.
			return "uncompressed audio of unknown length"
		}
		return ""
	}
	bps := float64(size) * 8 / dur.Seconds()
	if pcm {
		if !nearPCMRate(bps) {
			return fmt.Sprintf("%.0f kbit/s is no uncompressed rate", bps/1000)
		}
		return ""
	}
	lo, hi := plausibleBitrate(kind)
	if bps < lo || bps > hi {
		return fmt.Sprintf("%.0f kbit/s is implausible for %s", bps/1000, kind)
	}
	return ""
}

// isPCMMime reports an uncompressed audio MIME.
func isPCMMime(m string) bool {
	switch m {
	case "audio/wav", "audio/x-wav", "audio/wave", "audio/l16", "audio/l24", "audio/aiff", "audio/x-aiff":
		return true
	}
	return false
}

// nearPCMRate reports whether bps lies within 3 % of a common uncompressed
// rate (sample rate x 16 or 24 bit x 1 or 2 channels).
func nearPCMRate(bps float64) bool {
	for _, rate := range []float64{22050, 32000, 44100, 48000, 88200, 96000, 176400, 192000} {
		for _, bits := range []float64{16, 24} {
			for _, ch := range []float64{1, 2} {
				want := rate * bits * ch
				if bps >= want*0.97 && bps <= want*1.03 {
					return true
				}
			}
		}
	}
	return false
}

// plausibleBitrate is the range of average bit rates a file of the compressed
// format m can have, in bit/s; generous, it only catches a size that belongs
// to another file.
func plausibleBitrate(m string) (lo, hi float64) {
	switch m {
	case "audio/mpeg", "audio/mp3", "audio/x-mpeg":
		return 7_000, 340_000
	case "audio/ogg", "application/ogg":
		return 20_000, 520_000
	case "audio/flac", "audio/x-flac":
		return 90_000, 5_000_000
	}
	return 7_000, 5_000_000 // AAC/ALAC in MP4 and the rest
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
	fs.ctype, fs.features = plain.ctype, plain.contentFeats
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
	q.Set("t", fileRelayToken(raw, size, ranged))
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
	case "audio/wav", "audio/x-wav", "audio/wave":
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

// libraryURLAllowed is the address half of the relay's and the probe's guard
// (the dial half is netutil.DialGuardLAN): plain http with a host, never the
// agent's own relay path, and a LAN address when the host is an IP literal.
// A library file lives on a media server in the household; the speaker's own
// services, the agent itself and the internet are never one.
func libraryURLAllowed(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || !strings.EqualFold(u.Scheme, "http") || u.Hostname() == "" || u.User != nil {
		return false
	}
	if strings.HasPrefix(path.Clean("/"+u.Path), strings.TrimSuffix(fileRelayPath, "/")) {
		return false
	}
	if net.ParseIP(u.Hostname()) != nil && !libraryHostAllowed(u.Hostname()) {
		return false
	}
	return true
}

// libraryHostAllowed decides an IP-literal media server host: a private LAN
// address (RFC 1918, IPv6 unique-local), the same rule netutil.DialGuardLAN
// applies at dial time; isLANPeer's link-local addresses are left out, the
// cloud metadata address lives there. A seam for the tests, whose media
// servers are loopback.
var libraryHostAllowed = func(host string) bool {
	ip := net.ParseIP(host)
	return ip != nil && ip.IsPrivate()
}

// libraryLANClient is the HTTP client of the probe and the relay: every dial
// goes through netutil.DialGuardLAN (another device on the LAN, never the
// speaker itself), a redirect is followed only to an address
// libraryURLAllowed accepts, and headerWait bounds the wait for an answer.
// total bounds the whole request; 0 leaves the body unbounded (a relayed file
// plays for an hour).
func libraryLANClient(headerWait, total time.Duration) *http.Client {
	return &http.Client{
		Timeout: total,
		Transport: &http.Transport{
			DialContext:           (&net.Dialer{Timeout: headerWait, Control: netutil.DialGuardLAN}).DialContext,
			ResponseHeaderTimeout: headerWait,
			DisableCompression:    true,
			MaxIdleConns:          2,
			IdleConnTimeout:       30 * time.Second,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 || !libraryURLAllowed(req.URL.String()) {
				return errors.New("redirect refused: not a media server on the LAN")
			}
			return nil
		},
	}
}

// fileRelayClient fetches the file for the relay. A seam for the tests, whose
// media servers are loopback.
var fileRelayClient = libraryLANClient(fileRelayHeaderWait, 0)

// fileRelayToken names one relayed file (its address, size and range
// support). The relay serves only files the agent registered under their
// token itself, never an address taken from the request.
func fileRelayToken(origin string, size int64, ranged bool) string {
	sum := sha256.Sum256([]byte(origin + "\x00" + strconv.FormatInt(size, 10) + "\x00" + strconv.FormatBool(ranged)))
	return hex.EncodeToString(sum[:12])
}

// fileRelayTableCap bounds the registered files; the oldest goes first. A
// relay address only lives as long as something may still fetch it: the
// current play, a resume, the next tracks of a folder.
const fileRelayTableCap = 256

// fileRelayTable holds the files the relay may serve, by token. The zero
// value is ready to use.
type fileRelayTable struct {
	mu      sync.Mutex
	byToken map[string]fileRelayTarget
	order   []string
}

// register makes t servable and returns its relay address.
func (ft *fileRelayTable) register(t fileRelayTarget, mime string) string {
	token := fileRelayToken(t.origin, t.size, t.ranged)
	ft.mu.Lock()
	defer ft.mu.Unlock()
	if ft.byToken == nil {
		ft.byToken = make(map[string]fileRelayTarget)
	}
	if _, have := ft.byToken[token]; !have {
		ft.order = append(ft.order, token)
		if len(ft.order) > fileRelayTableCap {
			delete(ft.byToken, ft.order[0])
			ft.order = ft.order[1:]
		}
	}
	ft.byToken[token] = t
	return fileRelayURL(t.origin, t.size, t.ranged, mime)
}

func (ft *fileRelayTable) get(token string) (fileRelayTarget, bool) {
	ft.mu.Lock()
	defer ft.mu.Unlock()
	t, ok := ft.byToken[token]
	return t, ok
}

// adoptFileRelay registers the file behind a relay address the agent itself
// recorded earlier (the persisted last play or folder position), so a resume
// after an agent restart can still be served. Anything else is ignored.
func (s *Server) adoptFileRelay(boxURL string) {
	t, ok := parseFileRelayURL(boxURL)
	if !ok || !libraryURLAllowed(t.origin) {
		return
	}
	u, err := url.Parse(boxURL)
	if err != nil || u.Query().Get("t") != fileRelayToken(t.origin, t.size, t.ranged) {
		return
	}
	s.fileRelays.register(t, mimeFromURL(u.Path))
	if !t.ranged {
		s.relayNoJump.put(t.origin)
	}
}

// urlSet is a capped set of URLs. The zero value is ready to use.
type urlSet struct {
	mu    sync.Mutex
	set   map[string]struct{}
	order []string
}

func (u *urlSet) put(v string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.set == nil {
		u.set = make(map[string]struct{})
	}
	if _, have := u.set[v]; have {
		return
	}
	u.set[v] = struct{}{}
	u.order = append(u.order, v)
	if len(u.order) > fileRelayTableCap {
		delete(u.set, u.order[0])
		u.order = u.order[1:]
	}
}

func (u *urlSet) has(v string) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	_, ok := u.set[v]
	return ok
}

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

// Production values of the relay's retry of a media server it cannot reach
// (relayUpstream). The speaker gives a request about ten seconds to answer.
const (
	fileRelayDialWindow = 8 * time.Second
	fileRelayDialStep   = time.Second
)

// relayDialFailed reports whether err is the media server not being reached
// at all: no route (the speaker's Wi-Fi or its address is gone), a refused
// connection, or a connect that timed out. A guard refusal or an answer that
// came and went wrong is not.
func relayDialFailed(err error) bool {
	if errors.Is(err, syscall.ENETUNREACH) || errors.Is(err, syscall.EHOSTUNREACH) || errors.Is(err, syscall.ECONNREFUSED) {
		return true
	}
	var op *net.OpError
	return errors.As(err, &op) && op.Op == "dial" && op.Timeout()
}

// relayUpstream asks the media server for the file. A server it cannot
// reach is asked again every second for up to eight seconds while the
// speaker's request is still open, before the relay answers 502. Field
// diagnostic, ST20, v1.20.1: three sub-second Wi-Fi drops and a DHCP lease
// back 22 s after the first; the speaker's fetch in that gap got "network is
// unreachable" at once, and a speaker treats the 502 that follows as a track
// that cannot be played (AUDIO_ERROR_BAD_URL). A few seconds later the same
// fetch would have worked.
func (s *Server) relayUpstream(req *http.Request, origin string) (*http.Response, error) {
	window, step := s.relayDialWindow, s.relayDialStep
	if window <= 0 {
		window = fileRelayDialWindow
	}
	if step <= 0 {
		step = fileRelayDialStep
	}
	start := time.Now()
	for attempt := 1; ; attempt++ {
		resp, err := fileRelayClient.Do(req.Clone(req.Context()))
		if err == nil {
			if attempt > 1 {
				s.logger.Info("library file relay: the media server answers again",
					"url", origin, "attempts", attempt, "waitMs", time.Since(start).Milliseconds())
			}
			return resp, nil
		}
		if !relayDialFailed(err) || time.Since(start)+step > window {
			return nil, err
		}
		if attempt == 1 {
			s.logger.Info("library file relay: the media server cannot be reached, trying again for a few seconds",
				"url", origin, "err", err, "maxWait", window.String())
		}
		select {
		case <-req.Context().Done():
			return nil, err
		case <-time.After(step):
		}
	}
}

// handleFileRelay serves a length-less library file to the speaker with a
// Content-Length (GET/HEAD /libfile/<name>?u=<base64 url>&n=<size>[&r=1]).
func (s *Server) handleFileRelay(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodGet, http.MethodHead) {
		return
	}
	// Only a file the agent registered itself is served: the address in the
	// request names it by token, and nothing else in the request is fetched.
	t, ok := s.fileRelays.get(r.URL.Query().Get("t"))
	if !ok {
		http.Error(w, "unknown file", http.StatusNotFound)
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
		// A server without ranges cannot follow a jump in time (see
		// speakerFileURL), so the speaker is not invited to ask for one. A
		// Range it sends anyway (a resume after a pause) is still served.
		if t.ranged {
			h.Set("Accept-Ranges", "bytes")
		} else {
			h.Set("Accept-Ranges", "none")
		}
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
	resp, err := s.relayUpstream(req, t.origin)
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
		// Fewer bytes than the length the speaker was promised. The answer
		// cannot be completed; returning ends the connection, which the
		// speaker reads as the end of the file. The size is not used again.
		why = "the media server ended early"
		s.relaySizeWrong.put(t.origin)
	case err != nil:
		why = "copy error: " + err.Error()
	case span.to == t.size-1 && upstreamHasMore(resp.Body):
		// More bytes than promised: the speaker got exactly the length it
		// was told and the rest of the file is cut. Not used again either.
		why = "the media server had more than the size, the rest was cut"
		s.relaySizeWrong.put(t.origin)
	}
	s.logger.Info("library file relay: end", "url", t.origin, "from", span.from, "sent", sent, "of", want,
		"why", why, "elapsedSec", int(time.Since(start).Seconds()))
}

// upstreamHasMore reports whether body still yields a byte after the length
// the relay promised. An honest server ends there at once; the read is bounded
// so a stalled one cannot hold the handler.
func upstreamHasMore(body io.ReadCloser) bool {
	got := make(chan bool, 1)
	go func() {
		var b [1]byte
		n, _ := body.Read(b[:])
		got <- n > 0
	}()
	select {
	case more := <-got:
		return more
	case <-time.After(2 * time.Second):
		_ = body.Close()
		return false
	}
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
