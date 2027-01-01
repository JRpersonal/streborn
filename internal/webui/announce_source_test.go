package webui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/JRpersonal/streborn/internal/netutil"
)

// announceHTTPFor is the production client with the LAN stood in for: a dial to
// lanAddr passes the production guard and then lands on srv. Every other dial,
// loopback included, goes through the production dialer untouched.
func announceHTTPFor(lanAddr string, srv *httptest.Server) *http.Client {
	cl := *announceFetchClient
	prod := announceFetchClient.Transport.(*http.Transport)
	tr := prod.Clone()
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr != lanAddr {
			return prod.DialContext(ctx, network, addr)
		}
		if err := netutil.DialGuardOutbound(network, addr, nil); err != nil {
			return nil, err
		}
		return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
	}
	cl.Transport = tr
	return &cl
}

const announceTestLAN = "192.0.2.5:8123"

// announceSourceServer is a speaker whose clips come from h on announceTestLAN.
func announceSourceServer(t *testing.T, h http.HandlerFunc) *Server {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	s := newAnnounceServer(t, &announceBox{})
	s.boxHost = "speaker.invalid"
	s.announceHTTP = announceHTTPFor(announceTestLAN, srv)
	return s
}

// The production client, no seam: nothing on the speaker itself is ever asked.
func TestAnnounceNeverFetchesFromTheSpeakerItself(t *testing.T) {
	var hits atomic.Int32
	inner := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte("ID3 inner"))
	}))
	t.Cleanup(inner.Close)
	_, port, _ := net.SplitHostPort(inner.Listener.Addr().String())
	s := newAnnounceServer(t, &announceBox{})
	s.boxHost = "speaker.invalid"
	for name, u := range map[string]string{
		"loopback":                       "http://127.0.0.1:" + port + "/a.mp3",
		"IPv4-mapped loopback":           "http://[::ffff:127.0.0.1]:" + port + "/a.mp3",
		"loopback with a zone":           "http://[::1%25lo]:" + port + "/a.mp3",
		"unspecified":                    "http://0.0.0.0:" + port + "/a.mp3",
		"a name that resolves to it":     "http://localhost:" + port + "/a.mp3",
		"link-local":                     "http://169.254.169.254/a.mp3",
		"IPv6 link-local":                "http://[fe80::1]/a.mp3",
		"stick path that climbs out":     "http://127.0.0.1:8888/usb/file/../../api/debug/state",
		"stick path, percent-encoded up": "http://127.0.0.1:8888/usb/file/%2e%2e/%2e%2e/api/debug/state",
	} {
		t.Run(name, func(t *testing.T) {
			code, out := postAnnounce(t, s, `{"url":"`+u+`"}`)
			if code != http.StatusBadGateway || out["detail"] != errAnnounceBlocked.Error() {
				t.Errorf("answer = %d %v, want 502 and the blocked text", code, out)
			}
		})
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("the speaker's own service was asked %d times", n)
	}
}

// The speaker's own LAN address reaches the same services as loopback.
func TestAnnounceNeverFetchesFromTheSpeakersLANAddress(t *testing.T) {
	var own string
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && !n.IP.IsLoopback() && !n.IP.IsLinkLocalUnicast() {
			own = n.IP.String()
			break
		}
	}
	if own == "" {
		t.Skip("no routable IPv4 address on this host")
	}
	s := newAnnounceServer(t, &announceBox{})
	s.boxHost = "speaker.invalid"
	code, out := postAnnounce(t, s, `{"url":"http://`+own+`:8090/info"}`)
	if code != http.StatusBadGateway || out["detail"] != errAnnounceBlocked.Error() {
		t.Errorf("answer = %d %v, want 502 and the blocked text", code, out)
	}
}

func TestAnnounceRedirects(t *testing.T) {
	var innerHits atomic.Int32
	inner := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		innerHits.Add(1)
		_, _ = w.Write([]byte("ID3 inner"))
	}))
	t.Cleanup(inner.Close)
	s := announceSourceServer(t, func(w http.ResponseWriter, r *http.Request) {
		var n int
		if _, err := fmt.Sscanf(r.URL.Path, "/hop/%d", &n); err == nil && n > 0 {
			http.Redirect(w, r, fmt.Sprintf("/hop/%d", n-1), http.StatusFound)
			return
		}
		if r.URL.Path == "/inwards" {
			http.Redirect(w, r, inner.URL+"/a.mp3", http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte("ID3 clip"))
	})
	for _, c := range []struct {
		path, detail string
		code         int
	}{
		{"/inwards", errAnnounceBlocked.Error(), http.StatusBadGateway},
		{fmt.Sprintf("/hop/%d", announceMaxRedirects), "", http.StatusOK},
		{fmt.Sprintf("/hop/%d", announceMaxRedirects+1), errAnnounceRedirects.Error(), http.StatusBadGateway},
	} {
		code, out := postAnnounce(t, s, `{"url":"http://`+announceTestLAN+c.path+`"}`)
		detail, _ := out["detail"].(string)
		if code != c.code || detail != c.detail {
			t.Errorf("%s: answer = %d %v, want %d %q", c.path, code, out, c.code, c.detail)
		}
	}
	if n := innerHits.Load(); n != 0 {
		t.Errorf("the redirect reached the speaker's own service %d times", n)
	}
}

// A plain http file on a LAN device with a port, which is what Home Assistant
// hands out, plays and is served to the speaker's player as audio.
func TestAnnounceFetchesFromTheLANAndServesAudio(t *testing.T) {
	s := announceSourceServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "audio/x-wav; codecs=1")
		_, _ = w.Write(pcmWAV(1, 44100, 1, 16, make([]byte, 88200)))
	})
	if code, out := postAnnounce(t, s, `{"url":"http://`+announceTestLAN+`/api/tts_proxy/x.wav"}`); code != http.StatusOK {
		t.Fatalf("answer = %d %v, want 200", code, out)
	}
	w := readAnnouncement(s, "127.0.0.1:41000")
	for deadline := time.Now().Add(3 * time.Second); w.Code == http.StatusNotFound && time.Now().Before(deadline); {
		time.Sleep(5 * time.Millisecond)
		w = readAnnouncement(s, "127.0.0.1:41000")
	}
	if w.Code != http.StatusOK || !bytes.Equal(w.Body.Bytes(), pcmWAV(1, 44100, 1, 16, make([]byte, 88200))) {
		t.Fatalf("served %d, %d bytes", w.Code, w.Body.Len())
	}
	if ct := w.Header().Get("Content-Type"); ct != "audio/wav" {
		t.Errorf("Content-Type = %q, want audio/wav", ct)
	}
	if w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Error("nosniff missing")
	}
}

func readAnnouncement(s *Server, from string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, "/announce/audio", nil)
	r.RemoteAddr = from
	w := httptest.NewRecorder()
	s.handleAnnounceAudio(w, r)
	return w
}

func TestAnnounceAudioIsReadOnlyByTheSpeaker(t *testing.T) {
	s := &Server{announceAudio: []byte("x"), announceMime: "audio/mpeg"}
	for from, want := range map[string]int{
		"127.0.0.1:41000": http.StatusOK,
		"[::1]:41000":     http.StatusOK,
		"10.0.0.7:41000":  http.StatusForbidden,
		"192.0.2.7:41000": http.StatusForbidden,
	} {
		if got := readAnnouncement(s, from).Code; got != want {
			t.Errorf("from %s: %d, want %d", from, got, want)
		}
	}
}

// Whatever got stored, the speaker's origin answers with an audio type.
func TestAnnounceAudioNeverServesADocumentType(t *testing.T) {
	for _, stored := range []string{"text/html", "image/svg+xml", "application/json", "text/xml", "nonsense", ""} {
		s := &Server{announceAudio: []byte("<html>"), announceMime: stored}
		if ct := readAnnouncement(s, "127.0.0.1:1").Header().Get("Content-Type"); ct != "audio/mpeg" {
			t.Errorf("stored %q is served as %q", stored, ct)
		}
	}
}

func TestAnnounceOnlyFromTheLAN(t *testing.T) {
	s := announceSourceServer(t, func(w http.ResponseWriter, _ *http.Request) {
		t.Error("the source was asked for a refused request")
	})
	post := func(from string, hdr map[string]string) int {
		r := httptest.NewRequest(http.MethodPost, "/api/announce", strings.NewReader(`{"url":"http://`+announceTestLAN+`/a.mp3"}`))
		r.RemoteAddr = from
		for k, v := range hdr {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		s.handleAnnounce(w, r)
		return w.Code
	}
	if got := post("203.0.113.9:5000", nil); got != http.StatusForbidden {
		t.Errorf("from the internet: %d, want 403", got)
	}
	if got := post("10.0.0.7:5000", map[string]string{"X-Forwarded-For": "203.0.113.9"}); got != http.StatusForbidden {
		t.Errorf("through a proxy: %d, want 403", got)
	}
}

func TestAnnounceSourceMime(t *testing.T) {
	const (
		clip  = "\xff\xfb\x90\x00"
		adts  = "\xff\xf1\x50\x80\x00\x1f\xfc"
		words = "no audio here"
	)
	mp3 := strings.Repeat(clip+strings.Repeat("\x00", 413), 2) // 128 kbit/s, 44.1 kHz: 417 bytes a frame
	for _, c := range []struct {
		name, ct, url, body, want string
	}{
		{"audio as named", "audio/mpeg", "http://h/a", clip, "audio/mpeg"},
		{"parameters dropped", "Audio/OGG; codecs=opus", "http://h/a", "OggS", "audio/ogg"},
		{"octet-stream, .mp3", "application/octet-stream", "http://h/a.mp3", clip, "audio/mpeg"},
		{"octet-stream, .aac", "application/octet-stream", "http://h/a.aac?x=.wav", "xxxx", "audio/aac"},
		{"octet-stream, bytes beat the name", "application/octet-stream", "http://h/a.mp3", "OggS", "audio/ogg"},
		{"no type, .wav", "", "http://h/a.wav", "xxxx", "audio/wav"},
		{"no type, no name", "", "http://h/a", clip, "audio/mpeg"},
		{"m4a called video", "video/mp4", "http://h/a", "\x00\x00\x00\x20ftypM4A ", "audio/mp4"},
		{"mp3 called text/plain", "text/plain", "http://h/a.mp3", clip, "audio/mpeg"},
		{"unknown audio type", "audio/whatever", "http://h/a.flac", "xxxx", "audio/flac"},
		{"ADTS, no type", "", "http://h/a", adts, "audio/aac"},
		{"ADTS MPEG-2 called HTML", "text/html", "http://h/say.php", "\xff\xf9\x50\x80\x00\x1f\xfc", "audio/aac"},
		{"ADTS called HTML", "text/html", "http://h/say.php", adts, "audio/aac"},
		{"MP3 called HTML", "text/html; charset=UTF-8", "http://h/say.php", mp3, "audio/mpeg"},
		{"MP3 with a tag called HTML", "text/html", "http://h/say.php", "ID3\x03\x00\x00\x00\x00\x00\x0a" + strings.Repeat("\x00", 10) + mp3, "audio/mpeg"},
		{"WAV called HTML", "text/html", "http://h/say.php", "RIFF\x24\x00\x00\x00WAVEfmt ", "audio/wav"},
		{"Ogg called HTML", "text/html", "http://h/say.php", "OggS\x00", "audio/ogg"},
		{"M4A called HTML", "text/html", "http://h/say.php", "\x00\x00\x00\x20ftypM4A ", "audio/mp4"},
		{"RIFF that is no WAVE called HTML", "text/html", "http://h/a.mp3", "RIFF\x24\x00\x00\x00WEBPVP8 ", ""},
		{"one MP3 header by chance called HTML", "text/html", "http://h/a.mp3", clip + strings.Repeat("words ", 200), ""},
		{"UTF-16 page called HTML", "text/html", "http://h/a.mp3", "\xff\xfe<\x00h\x00t\x00m\x00l\x00", ""},
		{"UTF-16 page called audio", "audio/mpeg", "http://h/a.mp3", "\xff\xfe<\x00h\x00t\x00m\x00l\x00", ""},
		{"UTF-16 BE page, no type", "", "http://h/a.mp3", "\xfe\xff\x00<\x00h", ""},
		{"UTF-16 BE page without a mark", "", "http://h/a.mp3", "\x00<\x00h", ""},
		{"picture in the MP4 container", "image/avif", "http://h/a.mp3", "\x00\x00\x00\x20ftypavif", ""},
		{"HTML type", "text/html; charset=utf-8", "http://h/a.mp3", words, ""},
		{"HTML type, broken parameters", "text/html; =", "http://h/a.mp3", words, ""},
		{"HTML body called audio", "audio/mpeg", "http://h/a.mp3", "\xef\xbb\xbf \r\n<!doctype html>", ""},
		{"HTML body, no type", "", "http://h/a.mp3", "<html>", ""},
		{"SVG type", "image/svg+xml", "http://h/a.mp3", clip, ""},
		{"XML type", "application/xml", "http://h/a.mp3", words, ""},
		{"XML body", "application/octet-stream", "http://h/a.mp3", "<?xml version=\"1.0\"?>", ""},
		{"JSON type", "application/json", "http://h/a.mp3", words, ""},
		{"JSON body", "application/octet-stream", "http://h/a.mp3", `{"a":1}`, ""},
		{"script type", "application/javascript", "http://h/a.mp3", words, ""},
		{"empty", "audio/mpeg", "http://h/a.mp3", "", ""},
	} {
		got, ok := announceSourceMime(c.ct, c.url, []byte(c.body))
		if got != c.want || ok != (c.want != "") {
			t.Errorf("%s: %q %v, want %q", c.name, got, ok, c.want)
		}
	}
}

// The answer says what went wrong, never what the other service said.
func TestAnnounceRefusalKeepsTheSourcesAnswerToItself(t *testing.T) {
	s := announceSourceServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/page.mp3" {
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<html>inside</html>"))
			return
		}
		http.Error(w, "inside", http.StatusTeapot)
	})
	for _, p := range []string{"/page.mp3", "/missing.mp3"} {
		code, out := postAnnounce(t, s, `{"url":"http://`+announceTestLAN+p+`"}`)
		if code != http.StatusBadGateway || out["detail"] != errAnnounceNotAudio.Error() {
			t.Errorf("%s: answer = %d %v, want 502 and only the fixed text", p, code, out)
		}
	}
	if w := readAnnouncement(s, "127.0.0.1:1"); w.Code != http.StatusNotFound {
		t.Errorf("something was stored: %d %q", w.Code, w.Body.String())
	}
}

// A file on the speaker's own music stick keeps working, by either address.
func TestAnnounceSourceTakesAFileOnTheOwnStick(t *testing.T) {
	prev := usbOwnIPsFn
	usbOwnIPsFn = func() []net.IP { return []net.IP{net.ParseIP("192.0.2.10")} }
	t.Cleanup(func() { usbOwnIPsFn = prev })
	s := &Server{}
	const want = "http://127.0.0.1:8888/usb/file/chime.mp3"
	for _, raw := range []string{want, "http://192.0.2.10:17008/usb/file/chime.mp3"} {
		u, cl := s.announceSource(raw)
		if u != want || cl != announceStickClient {
			t.Errorf("%s: fetched as %s, stick client %v", raw, u, cl == announceStickClient)
		}
	}
	for _, raw := range []string{"http://192.0.2.10:8888/api/debug/state", "http://192.0.2.11:8888/usb/file/chime.mp3"} {
		if u, cl := s.announceSource(raw); u != raw || cl != announceFetchClient {
			t.Errorf("%s: left the guarded client (%s)", raw, u)
		}
	}
}

// Speech still comes from the speech service, piece by piece, as MP3.
func TestAnnounceSpeechIsFetchedPieceByPiece(t *testing.T) {
	var asked []string
	s := &Server{announceHTTP: &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		asked = append(asked, r.URL.Hostname())
		w := httptest.NewRecorder()
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte("\xff\xfb"))
		return w.Result(), nil
	})}}
	b, ct, err := s.fetchAnnounceAudio(context.Background(), strings.Repeat("word ", 60), "en", "")
	if err != nil || ct != "audio/mpeg" || len(asked) < 2 || len(b) != 2*len(asked) {
		t.Fatalf("got %d bytes, %q, %v from %v", len(b), ct, err, asked)
	}
	if u, _ := url.Parse(googleTTSURL("a", "en")); asked[0] != u.Hostname() {
		t.Errorf("asked %s", asked[0])
	}
}

// slowBody delivers after wait, unless the request is given up before.
type slowBody struct {
	ctx  context.Context
	wait time.Duration
	r    io.Reader
}

func (b *slowBody) Read(p []byte) (int, error) {
	select {
	case <-time.After(b.wait):
		b.wait = 0
		return b.r.Read(p)
	case <-b.ctx.Done():
		return 0, b.ctx.Err()
	}
}

func (b *slowBody) Close() error { return nil }

// A large file on a slow stick may take longer than a length probe's 5 s.
func TestAnnounceWaitsForASlowStick(t *testing.T) {
	for wait, ok := range map[time.Duration]bool{20 * time.Second: true, 30 * time.Second: false} {
		synctest.Test(t, func(t *testing.T) {
			_, cl := (&Server{}).announceSource("http://127.0.0.1:8888/usb/file/chime.mp3")
			slow := *cl
			slow.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"audio/mpeg"}},
					Body: &slowBody{ctx: r.Context(), wait: wait, r: strings.NewReader("clip")}, Request: r}, nil
			})
			_, _, err := fetchAudioURL(context.Background(), &slow, "http://127.0.0.1:8888/usb/file/chime.mp3", maxAnnounceBytes)
			if (err == nil) != ok {
				t.Errorf("body after %v: %v, want success %v", wait, err, ok)
			}
		})
	}
}

func TestAnnounceStickClientFollowsNoRedirect(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/away.mp3" {
			http.Redirect(w, r, "/away.mp3", http.StatusFound)
			return
		}
		hits.Add(1)
		_, _ = w.Write([]byte("clip"))
	}))
	t.Cleanup(srv.Close)
	_, _, err := fetchAudioURL(context.Background(), announceStickClient, srv.URL+"/chime.mp3", maxAnnounceBytes)
	if !errors.Is(err, errAnnounceNotAudio) || hits.Load() != 0 {
		t.Errorf("err = %v, %d hits behind the redirect; want a refusal and none", err, hits.Load())
	}
}

// A proxy would make the connection itself, past the dial guard.
func TestAnnounceFetchUsesNoProxy(t *testing.T) {
	if announceFetchClient.Transport.(*http.Transport).Proxy != nil {
		t.Error("the announcement fetch takes a proxy from the environment")
	}
}

func TestAnnounceClipSizeLimit(t *testing.T) {
	size := maxAnnounceBytes
	s := announceSourceServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write(make([]byte, size))
	})
	fetch := func() error {
		_, _, err := s.fetchAnnounceAudio(context.Background(), "", "en", "http://"+announceTestLAN+"/a.mp3")
		return err
	}
	if err := fetch(); err != nil {
		t.Errorf("a clip of exactly the limit: %v", err)
	}
	size++
	if err := fetch(); !errors.Is(err, errAnnounceTooLarge) {
		t.Errorf("one byte more: %v, want %v", err, errAnnounceTooLarge)
	}
}

// The source chooses its Content-Type, so its length in the log is bounded.
func TestAnnounceLogsALongContentTypeShortened(t *testing.T) {
	s := announceSourceServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; x="+strings.Repeat("a", 5000))
		_, _ = w.Write([]byte("<html>"))
	})
	_, _, err := s.fetchAnnounceAudio(context.Background(), "", "en", "http://"+announceTestLAN+"/a.mp3")
	if err == nil || len(err.Error()) > 300 {
		t.Errorf("error is %d bytes long", len(fmt.Sprint(err)))
	}
}
