// icy.go: ICY (Icecast/SHOUTcast) protocol support — the legacy "ICY 200 OK"
// status-line rewrite, metadata de-interleaving, StreamTitle parsing, and the
// live-title accessors and endpoint.

package streamproxy

import (
	"bufio"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// SetOnTitle registers a callback invoked when the live ICY StreamTitle of
// the proxied stream changes to a non-empty value. Set once at wiring time.
func (s *Server) SetOnTitle(fn func(title string)) { s.onTitle = fn }

// SetOnTitleEnd registers a callback invoked when the stream the current
// title belongs to has ended for good (no successor handler for the same
// stream within titleEndGrace). Set once at wiring time.
func (s *Server) SetOnTitleEnd(fn func()) { s.onTitleEnd = fn }

// SpotifyTitleMeta is the live Spotify song the fallback provider returns: the
// combined "Artist - Title" string the box display and existing readers use,
// plus the components a companion app needs to render the real cover art on its
// own. Track is the song name alone, Artist the performer alone, Art the album
// cover image URL. Any component the engine did not supply is left empty.
type SpotifyTitleMeta struct {
	Title  string
	Track  string
	Artist string
	Art    string
}

// SetSpotifyTitleProvider registers the fallback /api/stream/title consults
// when the radio StreamTitle is empty: it returns the live Spotify song and
// true while a Spotify stream is the speaker's current playback. Set once at
// wiring time. A func value rather than an import keeps streamproxy clear of
// internal/webui, which depends on streamproxy.
func (s *Server) SetSpotifyTitleProvider(fn func() (SpotifyTitleMeta, bool)) {
	s.titleMu.Lock()
	s.spotifyTitle = fn
	s.titleMu.Unlock()
}

// CurrentTitle returns the live ICY StreamTitle of the stream being proxied
// right now, or "" if the station sends no metadata or none has arrived yet.
func (s *Server) CurrentTitle() string {
	s.titleMu.Lock()
	defer s.titleMu.Unlock()
	return s.curTitle
}

// setTitle records a freshly parsed StreamTitle for url and fires onTitle when
// it changed to a new non-empty value. Empty titles (StreamTitle=”) clear the
// current title but never fire the push, so a station that briefly sends an
// empty title does not blank the box display with a spurious update.
func (s *Server) setTitle(url, title string) {
	title = strings.TrimRight(title, "\x00")
	title = strings.TrimSpace(title)
	// A title that is not UTF-8 is read in the station's code page
	// (titlecharset.go), never left as bytes: json.Marshal would turn each
	// into U+FFFD on the way to the apps.
	title, charset := s.charsets.toUTF8(url, title)
	// Some stations URL-encode their title, or part of it: Radio Vest sends
	// "Du%20h%C3%B6rst%3A%20MICHAEL SCHULTE - COVER YOU". Decoded only when the
	// title is clearly percent-encoded (titlepercent.go), so "100% Hits" stays.
	title = strings.TrimSpace(unescapePercentTitle(title))
	// Some stations encode their non-ASCII letters as HTML character references
	// in the StreamTitle instead of sending the bytes: Rádio pohádka sends
	// "Náro&#382;ný" for "Nárožný" and "ob&#283;&#357;" for "oběť" (#1982).
	// Decode them to the real characters, numeric (&#382; / &#x17e;) and named
	// (&amp;) alike. A bare ampersand that opens no entity, as in
	// "Macourek & Nárožný", is left as it is, so a normal title is untouched.
	title = html.UnescapeString(title)
	// An ad-insertion cue is not a title. It is dropped whole, so the display
	// keeps what it showed before the break.
	if isAdMarkerTitle(title) {
		s.logger.Debug("stream proxy ICY title: ad marker ignored", "raw", title)
		return
	}
	// A playout system's record number is not a title either (#1855).
	if isRecordNumberTitle(title) {
		s.logger.Debug("stream proxy ICY title: record number ignored", "raw", title)
		return
	}
	title = stripRecordSuffix(title)
	// A station the listener flagged as sending "Title - Artist" is turned
	// round here, before anything reads it (titleswap.go).
	raw := title
	title = s.shownTitle(url, raw)
	s.titleMu.Lock()
	changed := title != s.curTitle || url != s.curTitleURL
	s.curTitle = title
	s.curRawTitle = raw
	s.curTitleURL = url
	fire := changed && title != "" && s.onTitle != nil
	cb := s.onTitle
	s.titleMu.Unlock()
	if changed {
		attrs := []any{"title", title}
		if raw != title {
			attrs = append(attrs, "raw", raw)
		}
		if charset != "" {
			// not UTF-8: which code page it was read in
			attrs = append(attrs, "charset", charset)
		}
		s.logger.Info("stream proxy ICY title", attrs...)
	}
	if fire {
		cb(title)
	}
}

// isAdMarkerTitle reports whether an ICY StreamTitle is an ad-insertion cue
// rather than something a listener should read. Some ad servers put their
// cues into the title field: Bel RTL sends "adbreak_start_length_90000" and
// "adbreak_end" around every break (issue #1838), another ad server sends
// "ADINJECT_LENGTH_180000" (issue #1853), and the speaker printed them under
// the station name. Only the machine form is matched: the bare word
// "adbreak", or one unbroken token that starts with "ad" and joins letters
// and digits with underscores. A song called "Adbreak Blues" has a space and
// still shows.
func isAdMarkerTitle(title string) bool {
	t := strings.ToLower(strings.TrimSpace(title))
	if t == "adbreak" || t == "adinject" || t == "ad" {
		return true
	}
	return adCueToken.MatchString(t)
}

// isRecordNumberTitle reports whether a StreamTitle is a playout system's
// record number sent on both sides of the dash, with no song in it: Nostalgie
// sends "9999999 - 9999999", "755 - 755", "1991 - 1991" for every track
// (#1855), and the speaker printed the digits under the station name. Only the
// doubled form is matched, so a year or a number as a real title still shows.
func isRecordNumberTitle(title string) bool {
	a, b, ok := strings.Cut(strings.TrimSpace(title), " - ")
	if !ok || a != b || a == "" {
		return false
	}
	for _, c := range a {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// recordSuffix is the record number some stations append behind the song:
// Skyrock sends "The Weeknd - Blinding Lights §6164181" (#1855).
var recordSuffix = regexp.MustCompile(`\s*§\d{4,}$`)

// stripRecordSuffix removes that appended number and leaves the song.
func stripRecordSuffix(title string) string {
	return strings.TrimSpace(recordSuffix.ReplaceAllString(title, ""))
}

// adCueToken is the machine form of an ad cue: "ad", optional letters, then
// at least one "_part" of letters or digits, and nothing else.
var adCueToken = regexp.MustCompile(`^ad[a-z]*(_[a-z0-9]+)+$`)

// clearTitleForNewURL drops a stale title when the proxied stream changes, so
// the brief window before the new station's first metadata block does not show
// the old station's track. A reconnect to the same url keeps the title.
func (s *Server) clearTitleForNewURL(url string) {
	s.titleMu.Lock()
	if url != s.curTitleURL {
		s.curTitle = ""
		s.curRawTitle = ""
		s.curTitleURL = url
	}
	s.titleMu.Unlock()
}

// ForgetTitle drops the live title at once, for a caller that knows the
// speaker has moved on to something that is not this radio stream (a music
// library file). The end-of-stream wipe waits titleEndGrace for a takeover,
// and a station connection held for the box's return outlives the switch, so
// for those seconds /api/stream/title still answered with the radio song and
// the phone remote printed it under the library track (#1394). The station
// URL is kept so the delayed end-of-stream wipe still recognises its stream
// and tells the panel; the next metadata block of a station the box returns
// to fills the title again.
func (s *Server) ForgetTitle() {
	s.titleMu.Lock()
	had := s.curTitle != ""
	s.curTitle = ""
	s.curRawTitle = ""
	s.titleMu.Unlock()
	if had {
		s.logger.Info("stream proxy ICY title dropped: the speaker plays something else now")
	}
}

// titleEndGrace is how long after a handler ends the title survives while a
// successor handler of the SAME stream may still take over. An immediate wipe
// fed a self-sustaining stutter loop with the on-display track push enabled
// (v0.9.53, #119): the push re-issues the URI, the box drops and re-fetches
// the same stream, the OLD handler's wipe then emptied the title, and the
// next (unchanged) metadata block counted as a change and re-fired the push,
// re-buffering the box once per throttle window. A takeover bumps the url's
// generation and cancels the pending wipe; a stream that truly ended has no
// successor and goes blank after the grace, so #274 stays fixed.
const titleEndGrace = 5 * time.Second

// noteStreamStart marks a handler taking (over) url and returns the generation
// it was given; called at every proxy handler start so a pending end-of-stream
// title wipe knows it is stale.
//
// The caller keeps that number and hands it back to clearTitleOnEnd, which is
// what makes the takeover test work. See the comment there for what reading it
// at the end instead did to a mirror group.
func (s *Server) noteStreamStart(url string) uint64 {
	s.titleMu.Lock()
	if s.titleGens == nil {
		s.titleGens = make(map[string]uint64)
	}
	s.titleGens[url]++
	gen := s.titleGens[url]
	s.titleMu.Unlock()
	// The health section hangs off the same moment: this is the one hook every
	// proxy path already goes through, so recording the station here is what
	// stops a perfectly healthy stream reporting an empty radio_stream_health.
	s.noteHealthStart(url)
	return gen
}

// clearTitleOnEnd drops the title when the proxy stops carrying url. Without
// it CurrentTitle kept reporting the LAST stream's song forever, and a client
// that cannot tell radio-via-proxy from other playback showed it under
// whatever came next: the phone remote's source gate cured the line inputs,
// but a NAS track plays over the same UPnP source as proxied radio, so the
// old radio song sat under it (SA-5, #274, still with v0.9.52). Guarded by
// URL so a handler that outlived a station switch cannot wipe the successor's
// title, and DELAYED by titleEndGrace so a box re-fetch of the same stream
// (display push, brief flap) keeps the title instead of re-firing it.
//
// gen is the generation this handler was given at its START. Reading it here
// instead defeated the takeover test in the one case it exists for: a successor
// has already bumped the counter by the time a handler ends, so the ending
// handler matched the successor's value and wiped a title that was still
// playing. In a mirror group every member fetches the same proxy URL, so one
// member leaving blanked the track on all the others.
func (s *Server) clearTitleOnEnd(url string, gen uint64) {
	time.AfterFunc(titleEndGrace, func() { s.wipeTitleIfUnclaimed(url, gen) })
}

// wipeTitleIfUnclaimed is clearTitleOnEnd's delayed half: it wipes only when
// no successor handler for url has started since the snapshot was taken.
func (s *Server) wipeTitleIfUnclaimed(url string, gen uint64) {
	s.titleMu.Lock()
	if s.titleGens[url] != gen {
		s.titleMu.Unlock()
		return
	}
	delete(s.titleGens, url)
	ended := url == s.curTitleURL
	if ended {
		s.curTitle = ""
		s.curRawTitle = ""
	}
	cb := s.onTitleEnd
	s.titleMu.Unlock()
	if ended && cb != nil {
		cb()
	}
}

// NewICYConn wraps a plain TCP connection so a legacy SHOUTcast "ICY 200 OK"
// response line is rewritten to "HTTP/1.0 200 OK" before Go's net/http parses
// it. The speaker proxy and the Raspberry Pi stream proxy share this transport
// hook, so both accept old SHOUTcast stations.
func NewICYConn(c net.Conn) net.Conn {
	if c == nil {
		return nil
	}
	return &icyConn{Conn: c, br: bufio.NewReader(c)}
}

// icyConn wraps a net.Conn so a legacy SHOUTcast "ICY 200 OK" response line is
// rewritten to "HTTP/1.0 200 OK" on the first read, letting Go's net/http parse
// the response instead of rejecting it. All bytes after the status line (headers,
// the ICY-interleaved audio) pass through unchanged. Only the very first line is
// inspected; a normal "HTTP/1.x ..." response is left exactly as received.
type icyConn struct {
	net.Conn
	br        *bufio.Reader
	inspected bool
	prefix    []byte // rewritten status-line bytes not yet handed to the caller
}

func (c *icyConn) Read(p []byte) (int, error) {
	if !c.inspected {
		c.inspected = true
		// Peek only as far as the protocol token; blocks until the response
		// arrives, which is exactly when http.Transport issues its first read.
		if head, err := c.br.Peek(4); err == nil && string(head[:3]) == "ICY" && (head[3] == ' ' || head[3] == '\t') {
			if line, err := c.br.ReadString('\n'); err == nil {
				// "ICY 200 OK\r\n" -> "HTTP/1.0 200 OK\r\n" (keep the rest verbatim).
				c.prefix = append([]byte("HTTP/1.0"), line[3:]...)
			} else {
				// No full line yet: hand back what we consumed unchanged so we
				// never lose bytes; the transport will keep reading.
				c.prefix = []byte(line)
			}
		}
	}
	if len(c.prefix) > 0 {
		n := copy(p, c.prefix)
		c.prefix = c.prefix[n:]
		return n, nil
	}
	return c.br.Read(p)
}

// icyMetaint returns the byte spacing between interleaved ICY metadata blocks
// from the upstream icy-metaint response header, or 0 if the station sends no
// metadata. With a non-zero value the stream is: metaint audio bytes, then one
// length byte L, then L*16 bytes of metadata, repeating.
func icyMetaint(h http.Header) int {
	v := h.Get("icy-metaint")
	if v == "" {
		return 0
	}
	if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n > 0 {
		return n
	}
	return 0
}

// parseStreamTitle pulls the track text out of an ICY metadata block, which
// looks like `StreamTitle='Artist - Song';StreamUrl='...';` padded to a 16-byte
// boundary with NULs. Returns ok=false when there is no StreamTitle field.
func parseStreamTitle(meta string) (string, bool) {
	const key = "StreamTitle='"
	i := strings.Index(meta, key)
	if i < 0 {
		return "", false
	}
	rest := meta[i+len(key):]
	// Closing delimiter is `';`; fall back to a lone quote if the station omits
	// the semicolon, and to the whole remainder (NUL-trimmed) as a last resort.
	if j := strings.Index(rest, "';"); j >= 0 {
		return rest[:j], true
	}
	if j := strings.IndexByte(rest, '\''); j >= 0 {
		return rest[:j], true
	}
	return strings.TrimRight(rest, "\x00"), true
}

// icyReader wraps an upstream stream that carries interleaved ICY metadata and
// presents only the audio bytes to the caller. Each metadata block is handed
// to onMeta as it is read, so the proxy can extract StreamTitle without ever
// forwarding the metadata (or the icy-metaint contract) to the box.
type icyReader struct {
	src     io.Reader
	metaint int
	remain  int // audio bytes left before the next metadata block
	onMeta  func(meta string)
}

func newICYReader(src io.Reader, metaint int, onMeta func(meta string)) *icyReader {
	return &icyReader{src: src, metaint: metaint, remain: metaint, onMeta: onMeta}
}

func (r *icyReader) Read(p []byte) (int, error) {
	// At a metadata boundary: read the length byte and, if non-zero, the block.
	if r.remain == 0 {
		var lb [1]byte
		if _, err := io.ReadFull(r.src, lb[:]); err != nil {
			return 0, err
		}
		if mlen := int(lb[0]) * 16; mlen > 0 {
			meta := make([]byte, mlen)
			if _, err := io.ReadFull(r.src, meta); err != nil {
				return 0, err
			}
			if r.onMeta != nil {
				r.onMeta(string(meta))
			}
		}
		r.remain = r.metaint
	}
	// Read at most up to the next metadata boundary so the length byte is never
	// mistaken for audio.
	n := len(p)
	if n > r.remain {
		n = r.remain
	}
	read, err := r.src.Read(p[:n])
	r.remain -= read
	return read, err
}

// handleTitle returns the live ICY StreamTitle of the stream currently
// proxied, or "" when the station sends no metadata. Cheap: a single guarded
// string read. The desktop app polls this on a slow cadence to show the live
// radio track next to the station name, the same way it shows the bitrate.
func (s *Server) handleTitle(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	s.titleMu.Lock()
	title, station := s.curTitle, s.curTitleURL
	spotify := s.spotifyTitle
	s.titleMu.Unlock()
	swapped := s.swap.has(station)
	// track, artist and art stay empty for a radio stream and ride along only
	// when the Spotify fallback fires, so an existing reader of title/swapped
	// is unaffected (the three fields are omitempty).
	var track, artist, art string
	// Fallback for a Spotify preset key: the Spotify stream runs through the
	// proxy as a /spotify/ URL with no ICY StreamTitle, so curTitle is empty.
	// The agent does know the live Spotify song, so when the radio title is
	// empty and Spotify is the current playback, show that instead. The swap
	// toggle is a per-radio-station setting and never applies here. The
	// components let a companion app render the live cover art itself; they are
	// present only in this one case, under the same gate as the title.
	if title == "" && spotify != nil {
		if meta, ok := spotify(); ok && meta.Title != "" {
			title, swapped = meta.Title, false
			track, artist, art = meta.Track, meta.Artist, meta.Art
		}
	}
	// swapped tells the app which way its "artist and title are the wrong way
	// round" toggle stands for this station (titleswap.go). json.Marshal
	// escapes every control character, so a hostile StreamTitle cannot break
	// the reply.
	b, _ := json.Marshal(struct {
		Title   string `json:"title"`
		Swapped bool   `json:"swapped"`
		Track   string `json:"track,omitempty"`
		Artist  string `json:"artist,omitempty"`
		Art     string `json:"art,omitempty"`
	}{title, swapped, track, artist, art})
	_, _ = w.Write(b)
}

// writeJSONString emits {"<key>":"<value>"} with value JSON-escaped via
// encoding/json, so a StreamTitle containing quotes, backslashes, or raw
// control characters (a garbled or hostile ICY metadata block) cannot break
// the response. The hand-rolled replacer used before covered only \ " \n \r
// \t and leaked the remaining U+0000..U+001F bytes into the output as-is,
// which is invalid JSON and blanked the live title in the app.
func writeJSONString(w io.Writer, key, value string) {
	// json.Marshal of a string cannot fail; invalid UTF-8 is replaced with
	// U+FFFD, the same policy the rest of the app applies.
	k, _ := json.Marshal(key)
	v, _ := json.Marshal(value)
	fmt.Fprintf(w, "{%s:%s}", k, v)
}
