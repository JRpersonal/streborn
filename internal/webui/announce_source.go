package webui

// Where announcement audio may come from, and what may be served back.
//
// POST /api/announce fetches an address the caller names, and the result is
// then served from the speaker's own origin (/announce/audio) for its player.
// Both halves need a limit: the fetch must not reach the speaker's own
// services, and what is served must be audio whatever the source called it.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/JRpersonal/streborn/internal/netutil"
)

// announceMaxRedirects is how many redirects a clip's address may take. A
// download link behind a CDN needs one or two.
const announceMaxRedirects = 5

// announceFetchTimeout bounds one fetch, the body included.
const announceFetchTimeout = 25 * time.Second

// The reasons a caller is told when a clip could not be fetched. They are fixed
// texts on purpose: an answer status, a resolved address or a redirect target
// would describe a service the caller may not be able to see. The agent log
// has the details.
var (
	errAnnounceScheme    = errors.New("url must be http(s)")
	errAnnounceBlocked   = errors.New("this address cannot be used: it leads to the speaker itself or is not a usable network address")
	errAnnounceRedirects = errors.New("the address redirects too often")
	errAnnounceTooLarge  = errors.New("announcement too large")
	errAnnounceNotAudio  = errors.New("the address did not return an audio file")
	errAnnounceNoAnswer  = errors.New("the audio source could not be reached")
)

// announceFetchReason is the fixed text for a fetch error.
func announceFetchReason(err error) string {
	var blocked *netutil.BlockedTargetError
	if errors.As(err, &blocked) {
		return errAnnounceBlocked.Error()
	}
	for _, e := range []error{errAnnounceScheme, errAnnounceRedirects, errAnnounceTooLarge, errAnnounceNotAudio,
		errAnnounceWAVFormat, errAnnounceWAVTooLong} {
		if errors.Is(err, e) {
			return e.Error()
		}
	}
	return errAnnounceNoAnswer.Error()
}

// announceFetchClient fetches announcement audio. DialGuardOutbound checks the
// resolved address of every connection, so a name that resolves inwards and
// each hop of a redirect are covered too: loopback, link-local, multicast and
// the speaker's own addresses are refused, every other device on the LAN (Home
// Assistant, a NAS) and the internet stay reachable.
var announceFetchClient = &http.Client{
	Timeout: announceFetchTimeout,
	Transport: &http.Transport{
		DialContext:         (&net.Dialer{Timeout: 10 * time.Second, Control: netutil.DialGuardOutbound}).DialContext,
		TLSHandshakeTimeout: 10 * time.Second,
		MaxIdleConns:        4,
		IdleConnTimeout:     30 * time.Second,
	},
	CheckRedirect: func(_ *http.Request, via []*http.Request) error {
		if len(via) > announceMaxRedirects {
			return errAnnounceRedirects
		}
		return nil
	},
}

// announceStickClient fetches a clip from this speaker's own music stick, and
// nothing else: it has no dial guard, so announceSource hands it out only for
// what isUSBLoopbackFile accepts, and it follows no redirect away from there.
// Not usbProbeClient, whose 5 s are meant for a length probe: a large file on a
// slow stick takes longer.
var announceStickClient = &http.Client{
	Timeout:       announceFetchTimeout,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// announceSource is the address a clip is fetched from and the client for it.
// A file on this speaker's own music stick is the one thing allowed over
// loopback, by the same narrow rule its length probe uses (isUSBLoopbackFile).
func (s *Server) announceSource(raw string) (string, *http.Client) {
	if u := usbLoopbackURL(raw); isUSBLoopbackFile(u) {
		return u, announceStickClient
	}
	if s.announceHTTP != nil {
		return raw, s.announceHTTP
	}
	return raw, announceFetchClient
}

// fetchAnnounceAudio resolves the announcement to raw audio bytes and the MIME
// they are played and served with: a caller URL is fetched as-is; otherwise
// text is spoken via Google Translate TTS, chunked to its length limit and the
// MP3 parts concatenated. A WAV comes back in a format the speaker plays.
func (s *Server) fetchAnnounceAudio(ctx context.Context, text, lang, rawURL string) ([]byte, string, error) {
	urls := []string{rawURL}
	if rawURL == "" {
		urls = urls[:0]
		for _, chunk := range chunkText(text, ttsChunkLimit) {
			urls = append(urls, googleTTSURL(chunk, lang))
		}
	} else if !isAbsoluteHTTP(rawURL) {
		return nil, "", errAnnounceScheme
	}
	var all []byte
	clipMime := "audio/mpeg"
	for _, u := range urls {
		src, cl := s.announceSource(u)
		b, ct, err := fetchAudioURL(ctx, cl, src, maxAnnounceBytes-len(all))
		if err != nil {
			return nil, "", err
		}
		all = append(all, b...)
		if rawURL != "" {
			clipMime = ct
		}
	}
	return playableAnnounceClip(s.logger, all, clipMime)
}

// googleTTSURL builds a keyless Google Translate TTS request for one text chunk.
func googleTTSURL(text, lang string) string {
	q := url.Values{}
	q.Set("ie", "UTF-8")
	q.Set("client", "tw-ob")
	q.Set("tl", lang)
	q.Set("q", text)
	return "https://translate.google.com/translate_tts?" + q.Encode()
}

// fetchAudioURL GETs an audio URL with a browser-ish User-Agent (Google Translate
// rejects some clients) and a size cap. The MIME it returns is always one of
// announceAudioTypes.
func fetchAudioURL(ctx context.Context, cl *http.Client, u string, limit int) ([]byte, string, error) {
	if limit <= 0 {
		return nil, "", errAnnounceTooLarge
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (STR announcement)")
	resp, err := cl.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("%w (status %d)", errAnnounceNotAudio, resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
	if err != nil {
		return nil, "", err
	}
	if len(b) > limit {
		return nil, "", errAnnounceTooLarge
	}
	ct := resp.Header.Get("Content-Type")
	clipMime, ok := announceSourceMime(ct, u, b)
	if !ok {
		return nil, "", fmt.Errorf("%w (content type %q, %d bytes)", errAnnounceNotAudio, truncateLoc(ct), len(b))
	}
	return b, clipMime, nil
}

// announceAudioTypes are the types an announcement is played and served with.
var announceAudioTypes = map[string]bool{
	"audio/mpeg": true, "audio/mp3": true, "audio/mpeg3": true, "audio/mpg": true,
	"audio/x-mpeg": true, "audio/x-mpeg-3": true, "audio/x-mp3": true, "audio/x-mpg": true,
	"audio/wav": true, "audio/x-wav": true, "audio/wave": true, "audio/vnd.wave": true, "audio/x-pn-wav": true,
	"audio/ogg": true, "audio/x-ogg": true, "application/ogg": true, "audio/opus": true, "audio/vorbis": true,
	"audio/flac": true, "audio/x-flac": true,
	"audio/aac": true, "audio/aacp": true, "audio/x-aac": true,
	"audio/mp4": true, "audio/m4a": true, "audio/x-m4a": true,
	"audio/aiff": true, "audio/x-aiff": true, "audio/x-ms-wma": true, "audio/webm": true,
}

// announceAudioType returns the bare audio type ct names, or "" when it is not
// on the list.
func announceAudioType(ct string) string {
	mt, _, err := mime.ParseMediaType(ct)
	if err != nil && !errors.Is(err, mime.ErrInvalidMediaParameter) {
		return ""
	}
	if !announceAudioTypes[mt] {
		return ""
	}
	return mt
}

// announceSourceMime decides what a fetched clip is played as. ok is false for
// an empty answer and for anything that is a document instead of audio: a web
// page, XML, SVG, JSON, a script or a picture, by its type or by its first
// bytes. A source that names no usable type (application/octet-stream, none at
// all) is common for plain file servers, so there the bytes and then the file
// name decide. A small TTS script often sends its audio as text/html, PHP's
// default: a document type is overruled when the bytes are clearly audio. A
// picture type is not, since HEIC and AVIF share the MP4 container's start.
func announceSourceMime(ct, rawURL string, body []byte) (string, bool) {
	if len(body) == 0 || looksLikeDocument(body) {
		return "", false
	}
	fromBytes := audioTypeFromBytes(body)
	if isPictureType(ct) || (isDocumentType(ct) && fromBytes == "") {
		return "", false
	}
	if mt := announceAudioType(ct); mt != "" {
		return mt, true
	}
	if fromBytes != "" {
		return fromBytes, true
	}
	name := ""
	if u, err := url.Parse(rawURL); err == nil {
		name = u.Path
	}
	return guessAudioMime(name), true
}

// audioTypeFromBytes is the audio type body clearly starts as, or "".
func audioTypeFromBytes(body []byte) string {
	switch {
	case id3v2Len(body) > 0:
		return "audio/mpeg"
	case len(body) >= 12 && string(body[:4]) == "RIFF" && string(body[8:12]) == "WAVE":
		return "audio/wav"
	case bytes.HasPrefix(body, []byte("OggS")):
		return "audio/ogg"
	case bytes.HasPrefix(body, []byte("fLaC")):
		return "audio/flac"
	case len(body) >= 8 && string(body[4:8]) == "ftyp":
		return "audio/mp4"
	// ADTS: the sync word with layer 0 and a real sample rate index.
	case len(body) >= 7 && body[0] == 0xFF && (body[1] == 0xF1 || body[1] == 0xF9) && (body[2]>>2)&0x0F < 13:
		return "audio/aac"
	}
	// One MP3 header is four bytes and can be chance, so the next frame has to
	// follow where the first one ends.
	if f, ok := parseMP3Frame(body); ok {
		if len(body) < f.length+4 {
			return "audio/mpeg"
		}
		if _, ok := parseMP3Frame(body[f.length:]); ok {
			return "audio/mpeg"
		}
	}
	return ""
}

func isPictureType(ct string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(ct)), "image/")
}

// isDocumentType reports whether ct names something a browser would show or
// run, or plain data. text/plain is left to the bytes: a server without a type
// for .mp3 may call the file that.
func isDocumentType(ct string) bool {
	mt, _, _ := strings.Cut(strings.ToLower(ct), ";")
	mt = strings.TrimSpace(mt)
	if strings.HasPrefix(mt, "text/") && mt != "text/plain" {
		return true
	}
	return strings.Contains(mt, "xml") || strings.Contains(mt, "html") ||
		strings.Contains(mt, "json") || strings.Contains(mt, "script")
}

// looksLikeDocument reports whether body starts like markup or JSON, past a
// byte order mark and white space, or is UTF-16 text. No audio format starts
// with these; the UTF-16 mark FF FE only resembles an MP3 sync word.
func looksLikeDocument(body []byte) bool {
	for _, p := range []string{"\xff\xfe", "\xfe\xff", "\x00<"} {
		if bytes.HasPrefix(body, []byte(p)) {
			return true
		}
	}
	head := body[:min(len(body), 512)]
	head = bytes.TrimLeft(bytes.TrimPrefix(head, []byte("\xef\xbb\xbf")), " \t\r\n\f")
	return len(head) > 0 && (head[0] == '<' || head[0] == '{' || head[0] == '[')
}
