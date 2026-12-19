package webui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/dlna"
	"github.com/JRpersonal/streborn/internal/presets"
)

// #2563: a library file whose media server answers the speaker's plain GET
// without a Content-Length (chunked) fills the speaker's memory. These tests
// pin the routing decision, the length the speaker gets, the probe cache, and
// the relay's byte ranges.

// lengthlessMedia is a media server for one file. chunked: the plain GET is
// answered without a Content-Length. ranges: byte ranges are served (206).
type lengthlessMedia struct {
	body    []byte
	chunked bool
	ranges  bool
	// ctype and features override the Content-Type and set
	// contentFeatures.dlna.org (a transcoding server's answer).
	ctype, features string
	// short and extra make the plain answer end early or run on past body.
	short, extra int

	mu     sync.Mutex
	ranged []string // the Range header of every GET, "" for a plain one
	gone   chan struct{}
}

func (m *lengthlessMedia) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	m.ranged = append(m.ranged, r.Header.Get("Range"))
	m.mu.Unlock()
	w.Header().Set("Content-Type", "audio/mpeg")
	if m.ctype != "" {
		w.Header().Set("Content-Type", m.ctype)
	}
	if m.features != "" {
		w.Header().Set("contentFeatures.dlna.org", m.features)
	}
	if m.ranges {
		w.Header().Set("Accept-Ranges", "bytes")
		if span, ok, err := parseSingleRange(r.Header.Get("Range"), int64(len(m.body))); err == nil && ok {
			part := m.body[span.from : span.to+1]
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", span.from, span.to, len(m.body)))
			w.Header().Set("Content-Length", strconv.Itoa(len(part)))
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(part)
			return
		}
	}
	if !m.chunked {
		w.Header().Set("Content-Length", strconv.Itoa(len(m.body)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(m.body)
		return
	}
	// Flushing before the body makes Go's server answer chunked, without a
	// Content-Length, the way the measured server did.
	w.WriteHeader(http.StatusOK)
	w.(http.Flusher).Flush()
	body := m.body[:len(m.body)-m.short]
	if m.extra > 0 {
		body = append(append([]byte(nil), body...), make([]byte, m.extra)...)
	}
	for off := 0; off < len(body); off += 4096 {
		end := min(off+4096, len(body))
		if _, err := w.Write(body[off:end]); err != nil || r.Context().Err() != nil {
			// The client went away: the transfer stops here.
			if m.gone != nil {
				close(m.gone)
			}
			return
		}
		w.(http.Flusher).Flush()
	}
}

func (m *lengthlessMedia) requests() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.ranged...)
}

func testAudio(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i * 7)
	}
	return b
}

// relayTestServer is a play server whose probe and relay reach loopback test
// servers.
func relayTestServer(t *testing.T) (*Server, *lockedBuffer) {
	t.Helper()
	s, _ := newPlayTestServer(t)
	var logs lockedBuffer
	s.logger = slog.New(slog.NewTextHandler(&logs, nil))
	s.fileServeClientFn = func() *http.Client { return &http.Client{Timeout: fileServeProbeStep} }
	prev, prevHost := fileRelayClient, libraryHostAllowed
	fileRelayClient = &http.Client{}
	libraryHostAllowed = func(string) bool { return true }
	t.Cleanup(func() { fileRelayClient, libraryHostAllowed = prev, prevHost })
	return s, &logs
}

// fetchRelay asks the agent's relay for boxURL the way the speaker does.
func fetchRelay(t *testing.T, s *Server, boxURL, rangeHdr string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, boxURL, nil)
	req.Header.Set("User-Agent", speakerFetchUserAgent)
	if rangeHdr != "" {
		req.Header.Set("Range", rangeHdr)
	}
	w := httptest.NewRecorder()
	s.handleFileRelay(w, req)
	return w
}

func TestALengthlessLibraryFileReachesTheSpeakerWithALength(t *testing.T) {
	audio := testAudio(300_000)
	for name, tc := range map[string]struct {
		ranges   bool
		size     int64 // the size the play request names (DIDL res@size)
		wantSize int64
		wantR    bool
	}{
		"a server that serves ranges names its size":       {ranges: true, wantSize: int64(len(audio)), wantR: true},
		"a server without ranges, the listed size is used": {size: int64(len(audio)), wantSize: int64(len(audio))},
	} {
		t.Run(name, func(t *testing.T) {
			s, logs := relayTestServer(t)
			media := &lengthlessMedia{body: audio, chunked: true, ranges: tc.ranges}
			srv := httptest.NewServer(media)
			defer srv.Close()
			fileURL := srv.URL + "/content/concert.mp3"

			body := `{"url":"` + fileURL + `","title":"Concert","mime":"audio/mpeg","duration_sec":10`
			if tc.size > 0 {
				body += `,"size":` + strconv.FormatInt(tc.size, 10)
			}
			if w := postPlayBody(t, s, body+`}`); w.Code != http.StatusOK {
				t.Fatalf("play: status %d (%s)", w.Code, w.Body.String())
			}
			tr := activeFileTrack(t, s)
			target, ok := parseFileRelayURL(tr.boxURL)
			if !ok {
				t.Fatalf("the speaker was handed %q, want the agent's file relay", tr.boxURL)
			}
			if target.origin != fileURL || target.size != tc.wantSize || target.ranged != tc.wantR {
				t.Errorf("relay target = %+v, want %s size %d ranged %v", target, fileURL, tc.wantSize, tc.wantR)
			}
			// A server without ranges cannot follow a jump through the relay
			// in time, so jumping is off for it; one with ranges keeps it.
			if got := s.announceSeekable(fileURL); got != tc.wantR {
				t.Errorf("announceSeekable = %v, want %v", got, tc.wantR)
			}
			if tr.meta.Seekable != tc.wantR {
				t.Errorf("the speaker was told seekable=%v, want %v", tr.meta.Seekable, tc.wantR)
			}
			if !strings.HasPrefix(tr.boxURL, "http://127.0.0.1:8888/libfile/concert.mp3?") {
				t.Errorf("relay address %q does not keep the file's name on the agent's loopback", tr.boxURL)
			}
			// The library identity stays the file's own address.
			if got := s.loneFileInfo(); got == nil || got.URL != fileURL {
				t.Errorf("GET /api/queue names %+v, want the media server address", got)
			}
			if !strings.Contains(logs.String(), "how its media server serves it") ||
				!strings.Contains(logs.String(), "transferEncoding=chunked") {
				t.Errorf("the probe did not log the server's answer:\n%s", logs.String())
			}

			// The speaker's single plain GET gets the whole file with a length.
			w := fetchRelay(t, s, tr.boxURL, "")
			if w.Code != http.StatusOK {
				t.Fatalf("relay: status %d", w.Code)
			}
			if cl := w.Header().Get("Content-Length"); cl != strconv.Itoa(len(audio)) {
				t.Errorf("Content-Length = %q, want %d", cl, len(audio))
			}
			wantAR := "none"
			if tc.ranges {
				wantAR = "bytes"
			}
			if w.Header().Get("Accept-Ranges") != wantAR {
				t.Errorf("Accept-Ranges = %q, want %s", w.Header().Get("Accept-Ranges"), wantAR)
			}
			if !bytes.Equal(w.Body.Bytes(), audio) {
				t.Errorf("relay body differs from the file (%d bytes, want %d)", w.Body.Len(), len(audio))
			}
		})
	}
}

func TestAFileWithALengthIsStillHandedOverDirectlyAndAskedOnlyOnce(t *testing.T) {
	s, _ := relayTestServer(t)
	media := &lengthlessMedia{body: testAudio(50_000), ranges: true}
	srv := httptest.NewServer(media)
	defer srv.Close()
	fileURL := srv.URL + "/a.mp3"

	for i := 0; i < 3; i++ {
		if w := postPlayBody(t, s, `{"url":"`+fileURL+`","title":"A","mime":"audio/mpeg","duration_sec":60}`); w.Code != http.StatusOK {
			t.Fatalf("play %d: status %d", i, w.Code)
		}
		if got := activeFileTrack(t, s).boxURL; got != fileURL {
			t.Fatalf("play %d handed the speaker %q, want the file itself", i, got)
		}
	}
	// One plain GET, no ranged one (a length was there), and nothing more for
	// the next two plays: the answer is cached.
	if reqs := media.requests(); len(reqs) != 1 || reqs[0] != "" {
		t.Errorf("media server saw %q, want one plain GET", reqs)
	}
}

func TestAServerThatNamesNoSizeAnywhereKeepsTheDirectPath(t *testing.T) {
	s, logs := relayTestServer(t)
	srv := httptest.NewServer(&lengthlessMedia{body: testAudio(20_000), chunked: true})
	defer srv.Close()
	fileURL := srv.URL + "/b.mp3"
	if w := postPlayBody(t, s, `{"url":"`+fileURL+`","title":"B","mime":"audio/mpeg"}`); w.Code != http.StatusOK {
		t.Fatalf("play: status %d", w.Code)
	}
	if got := s.play.current().boxURL; got != fileURL {
		t.Errorf("handed %q, want the file itself (no length to give)", got)
	}
	if !strings.Contains(logs.String(), "no size it can be trusted with") {
		t.Errorf("no warning for a server without any size:\n%s", logs.String())
	}
}

func TestAQueueTrackWithoutALengthUsesItsListedSize(t *testing.T) {
	s, _ := relayTestServer(t)
	audio := testAudio(64_000)
	srv := httptest.NewServer(&lengthlessMedia{body: audio, chunked: true, ctype: "audio/flac"})
	defer srv.Close()
	it := queueItem{URL: srv.URL + "/c.flac", Title: "C", Mime: "audio/flac", Duration: time.Second, Size: int64(len(audio))}

	s.boxCmdMu.Lock()
	err := s.pushQueueItem(t.Context(), it)
	s.boxCmdMu.Unlock()
	if err != nil {
		t.Fatalf("pushQueueItem: %v", err)
	}
	boxURL := s.play.current().boxURL
	target, ok := parseFileRelayURL(boxURL)
	if !ok || target.size != int64(len(audio)) || target.ranged {
		t.Fatalf("queue track handed as %q (%+v), want the relay with the listed size", boxURL, target)
	}
	if !queueBoxURLIs(boxURL, it.URL, it.Mime) {
		t.Errorf("queueBoxURLIs does not recognise the relay of its own track")
	}
	if queueBoxURLIs(boxURL, srv.URL+"/other.flac", it.Mime) {
		t.Errorf("queueBoxURLIs matched another track")
	}
}

func TestTheRelayFollowsTheSpeakersRange(t *testing.T) {
	audio := testAudio(200_000)
	for name, ranges := range map[string]bool{"server with ranges": true, "server without ranges": false} {
		t.Run(name, func(t *testing.T) {
			s, _ := relayTestServer(t)
			media := &lengthlessMedia{body: audio, chunked: true, ranges: ranges}
			srv := httptest.NewServer(media)
			defer srv.Close()
			boxURL := s.fileRelays.register(fileRelayTarget{origin: srv.URL + "/d.mp3", size: int64(len(audio)), ranged: ranges}, "audio/mpeg")

			w := fetchRelay(t, s, boxURL, "bytes=150000-")
			if w.Code != http.StatusPartialContent {
				t.Fatalf("status %d, want 206", w.Code)
			}
			if got, want := w.Header().Get("Content-Range"), fmt.Sprintf("bytes 150000-%d/%d", len(audio)-1, len(audio)); got != want {
				t.Errorf("Content-Range = %q, want %q", got, want)
			}
			if got := w.Header().Get("Content-Length"); got != "50000" {
				t.Errorf("Content-Length = %q, want 50000", got)
			}
			if !bytes.Equal(w.Body.Bytes(), audio[150000:]) {
				t.Errorf("body is not the file from byte 150000")
			}
			reqs := media.requests()
			wantUp := ""
			if ranges {
				wantUp = fmt.Sprintf("bytes=150000-%d", len(audio)-1)
			}
			if len(reqs) != 1 || reqs[0] != wantUp {
				t.Errorf("upstream got Range %q, want %q", reqs, wantUp)
			}

			// A range past the end is refused like a file server refuses it.
			if w := fetchRelay(t, s, boxURL, "bytes=999999-"); w.Code != http.StatusRequestedRangeNotSatisfiable {
				t.Errorf("range past the end: status %d, want 416", w.Code)
			}
		})
	}
}

func TestTheRelayStopsTheServerWhenTheSpeakerDrops(t *testing.T) {
	s, _ := relayTestServer(t)
	media := &lengthlessMedia{body: testAudio(50 << 20), chunked: true, gone: make(chan struct{})}
	srv := httptest.NewServer(media)
	defer srv.Close()
	boxURL := s.fileRelays.register(fileRelayTarget{origin: srv.URL + "/e.mp3", size: 50 << 20}, "audio/mpeg")

	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest(http.MethodGet, boxURL, nil).WithContext(ctx)
	pr, pw := io.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.handleFileRelay(&pipeWriter{h: http.Header{}, w: pw}, req)
		_ = pw.Close()
	}()
	// Read a little, as a speaker fills its first buffer, then go away.
	if _, err := io.ReadFull(pr, make([]byte, 64*1024)); err != nil {
		t.Fatalf("read: %v", err)
	}
	cancel()
	_ = pr.Close()
	select {
	case <-media.gone:
	case <-time.After(5 * time.Second):
		t.Fatal("the media server was still sending 5 s after the speaker went away")
	}
	<-done
}

// pipeWriter is a ResponseWriter whose body goes into a pipe, so the test
// reads it as a speaker would and can stop reading.
type pipeWriter struct {
	h http.Header
	w *io.PipeWriter
}

func (p *pipeWriter) Header() http.Header         { return p.h }
func (p *pipeWriter) WriteHeader(int)             {}
func (p *pipeWriter) Write(b []byte) (int, error) { return p.w.Write(b) }

func TestParseSingleRange(t *testing.T) {
	const size = 1000
	for _, c := range []struct {
		h       string
		want    byteSpan
		ok, bad bool
	}{
		{h: ""},
		{h: "bytes=0-", want: byteSpan{0, 999}, ok: true},
		{h: "bytes=100-199", want: byteSpan{100, 199}, ok: true},
		{h: "bytes=900-5000", want: byteSpan{900, 999}, ok: true},
		{h: "bytes=-100", want: byteSpan{900, 999}, ok: true},
		{h: "bytes=1000-", bad: true},
		{h: "bytes=0-1,5-6"},
		{h: "items=0-1"},
	} {
		got, ok, err := parseSingleRange(c.h, size)
		if (err != nil) != c.bad || ok != c.ok || (ok && got != c.want) {
			t.Errorf("parseSingleRange(%q) = %+v %v %v, want %+v %v bad=%v", c.h, got, ok, err, c.want, c.ok, c.bad)
		}
	}
}

func TestTheRelayAddressUnwindsToTheFile(t *testing.T) {
	const file = "http://192.0.2.10:55555/content/01%20Song.mp3"
	relay := fileRelayURL(file, 12345, true, "audio/mpeg")
	if got := fileRelayOrigin(relay); got != file {
		t.Errorf("fileRelayOrigin = %q, want %q", got, file)
	}
	if got := unwrapRawStreamProxy(relay); got != file {
		t.Errorf("unwrapRawStreamProxy = %q, want %q", got, file)
	}
	if got := mediaHostKey(relay); got != "192.0.2.10:55555" {
		t.Errorf("mediaHostKey = %q, want the media server", got)
	}
	// A group member is handed the master's LAN address of the same path.
	member := strings.Replace(relay, "127.0.0.1:8888", "192.0.2.20:17008", 1)
	if got := fileRelayOrigin(member); got != file {
		t.Errorf("member address unwinds to %q, want %q", got, file)
	}
	if fileRelayOrigin(file) != file || isFileRelayURL(file) {
		t.Errorf("a plain file address is not left alone")
	}
	if name := fileRelayName("http://x/MediaItems/42", "audio/flac"); name != "42.flac" {
		t.Errorf("fileRelayName = %q, want 42.flac", name)
	}
}

func TestALibraryKeyOfALengthlessFilePlaysThroughTheRelayAndKeepsItsAddress(t *testing.T) {
	s, _ := relayTestServer(t)
	audio := testAudio(80_000)
	srv := httptest.NewServer(&lengthlessMedia{body: audio, chunked: true, ranges: true})
	defer srv.Close()
	p := presets.Preset{Slot: 2, Name: "Key song", Type: "radio", Source: "Music server", StreamURL: srv.URL + "/k.mp3"}

	s.boxCmdMu.Lock()
	err := s.playLibraryFilePresetLocked(t.Context(), p, "audio/mpeg", recallLength{d: time.Minute}, time.Now())
	s.boxCmdMu.Unlock()
	if err != nil {
		t.Fatalf("playLibraryFilePresetLocked: %v", err)
	}
	tr := activeFileTrack(t, s)
	if target, ok := parseFileRelayURL(tr.boxURL); !ok || target.origin != p.StreamURL || target.size != int64(len(audio)) {
		t.Fatalf("key handed the speaker %q, want the relay of %s with size %d", tr.boxURL, p.StreamURL, len(audio))
	}
	// Saving what plays onto a key keeps the file's own address.
	got, ok := s.liveLibraryFilePreset(3, tr.boxURL)
	if !ok || got.StreamURL != p.StreamURL {
		t.Errorf("save of the playing file = %+v %v, want StreamURL %s", got, ok, p.StreamURL)
	}
}

func TestASizeFromTheAgentsOwnListingIsUsedWhenThePlayNamesNone(t *testing.T) {
	s, _ := relayTestServer(t)
	audio := testAudio(40_000)
	srv := httptest.NewServer(&lengthlessMedia{body: audio, chunked: true})
	defer srv.Close()
	fileURL := srv.URL + "/listed.mp3"
	s.noteLibraryItems("uuid:media", []dlna.Item{{ID: "7", StreamURL: fileURL, SizeBytes: int64(len(audio))}})

	if w := postPlayBody(t, s, `{"url":"`+fileURL+`","title":"Listed","mime":"audio/mpeg"}`); w.Code != http.StatusOK {
		t.Fatalf("play: status %d", w.Code)
	}
	if target, ok := parseFileRelayURL(s.play.current().boxURL); !ok || target.size != int64(len(audio)) {
		t.Fatalf("handed %q, want the relay with the listed size", s.play.current().boxURL)
	}
}

func TestAListedSizeThatCannotBeTheServedFileKeepsTheDirectPath(t *testing.T) {
	audio := testAudio(100_000)
	for name, tc := range map[string]struct {
		ctype     string
		features  string
		mime      string
		durSec    int
		wantRelay bool
	}{
		"the server says it converts (DLNA.ORG_CI=1)": {
			features: "DLNA.ORG_PN=LPCM;DLNA.ORG_OP=00;DLNA.ORG_CI=1", mime: "audio/mpeg", durSec: 5},
		"FLAC listed, LPCM sent": {
			ctype: "audio/L16;rate=44100;channels=2", mime: "audio/flac", durSec: 1},
		"WAV whose listed size is no PCM rate": {
			ctype: "audio/wav", mime: "audio/wav", durSec: 1}, // 800 kbit/s
		"WAV of unknown length": {
			ctype: "audio/wav", mime: "audio/wav"},
		"MP3 far too small for its length": {
			mime: "audio/mpeg", durSec: 3600},
		"MP3 at a plausible rate": {
			mime: "audio/mpeg", durSec: 4, wantRelay: true}, // 200 kbit/s
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := relayTestServer(t)
			m := &lengthlessMedia{body: audio, chunked: true, ctype: tc.ctype, features: tc.features}
			srv := httptest.NewServer(m)
			defer srv.Close()
			fileURL := srv.URL + "/x"
			body := fmt.Sprintf(`{"url":%q,"title":"X","mime":%q,"duration_sec":%d,"size":%d}`, fileURL, tc.mime, tc.durSec, len(audio))
			if w := postPlayBody(t, s, body); w.Code != http.StatusOK {
				t.Fatalf("play: status %d", w.Code)
			}
			_, relayed := parseFileRelayURL(s.play.current().boxURL)
			if relayed != tc.wantRelay {
				t.Errorf("relayed = %v, want %v (handed %s)", relayed, tc.wantRelay, s.play.current().boxURL)
			}
		})
	}
	if why := listedSizeDistrust(fileServing{ctype: "audio/wav"}, "audio/wav", 176400*10, 10*time.Second); why != "" {
		t.Errorf("a 44.1 kHz 16 bit stereo WAV of the right size was distrusted: %s", why)
	}
}

func TestOneRangelessFileDoesNotTurnJumpingOffForItsWholeServer(t *testing.T) {
	s, _ := relayTestServer(t)
	srv := httptest.NewServer(&lengthlessMedia{body: testAudio(50_000), chunked: true})
	defer srv.Close()
	a, b := srv.URL+"/a.mp3", srv.URL+"/b.mp3"
	if w := postPlayBody(t, s, fmt.Sprintf(`{"url":%q,"title":"A","mime":"audio/mpeg","size":50000}`, a)); w.Code != http.StatusOK {
		t.Fatalf("play: %d", w.Code)
	}
	if s.announceSeekable(a) || s.jumpRefusal(a) != relayNoJumpWhy {
		t.Errorf("the rangeless relayed file still offers jumps")
	}
	if !s.announceSeekable(b) || s.jumpRefusal(b) != "" {
		t.Errorf("another file on the same server lost jumping: %q", s.jumpRefusal(b))
	}
	// And the relay does not invite the speaker to ask for ranges.
	w := fetchRelay(t, s, s.play.current().boxURL, "")
	if got := w.Header().Get("Accept-Ranges"); got != "none" {
		t.Errorf("Accept-Ranges = %q, want none for a server without ranges", got)
	}
}

func TestASizeThatDoesNotMatchTheServedBytesIsNotUsedAgain(t *testing.T) {
	for name, m := range map[string]*lengthlessMedia{
		"fewer bytes": {short: 1000},
		"more bytes":  {extra: 1000},
	} {
		t.Run(name, func(t *testing.T) {
			s, logs := relayTestServer(t)
			m.body, m.chunked = testAudio(40_000), true
			srv := httptest.NewServer(m)
			defer srv.Close()
			fileURL := srv.URL + "/m.mp3"
			play := fmt.Sprintf(`{"url":%q,"title":"M","mime":"audio/mpeg","size":40000}`, fileURL)
			if w := postPlayBody(t, s, play); w.Code != http.StatusOK {
				t.Fatalf("play: %d", w.Code)
			}
			w := fetchRelay(t, s, s.play.current().boxURL, "")
			if w.Body.Len() > 40000 {
				t.Errorf("the relay sent %d bytes, more than the %d it promised", w.Body.Len(), 40000)
			}
			if !strings.Contains(logs.String(), "library file relay: end") || !s.relaySizeWrong.has(fileURL) {
				t.Fatalf("the mismatch was not noted:\n%s", logs.String())
			}
			if w := postPlayBody(t, s, play); w.Code != http.StatusOK {
				t.Fatalf("second play: %d", w.Code)
			}
			if got := s.play.current().boxURL; got != fileURL {
				t.Errorf("second play handed %q, want the file itself", got)
			}
		})
	}
}

func TestTheRelayServesOnlyFilesTheAgentRegistered(t *testing.T) {
	s, _ := relayTestServer(t)
	srv := httptest.NewServer(&lengthlessMedia{body: testAudio(1000), chunked: true})
	defer srv.Close()
	// A well-formed address the agent never handed out names nothing.
	forged := fileRelayURL(srv.URL+"/secret", 1000, false, "audio/mpeg")
	if w := fetchRelay(t, s, forged, ""); w.Code != http.StatusNotFound {
		t.Errorf("unregistered relay address: status %d, want 404", w.Code)
	}
	// A persisted play of the agent's own is adopted after a restart...
	s.adoptFileRelay(forged)
	if w := fetchRelay(t, s, forged, ""); w.Code != http.StatusOK {
		t.Errorf("adopted relay address: status %d, want 200", w.Code)
	}
	// ...but not one whose token does not match what it names.
	fresh, _ := relayTestServer(t)
	tampered := strings.Replace(forged, "n=1000", "n=999", 1)
	fresh.adoptFileRelay(tampered)
	if w := fetchRelay(t, fresh, tampered, ""); w.Code != http.StatusNotFound {
		t.Errorf("tampered relay address: status %d, want 404", w.Code)
	}
}

func TestLibraryURLAllowed(t *testing.T) {
	for raw, want := range map[string]bool{
		"http://192.168.1.10:8200/MediaItems/1.mp3":       true,
		"http://10.0.0.5/a.flac":                          true,
		"http://nas.local:9000/a.mp3":                     true, // the dial guard checks what it resolves to
		"http://93.184.216.34/a.mp3":                      false,
		"http://127.0.0.1:8090/now_playing":               false,
		"http://169.254.169.254/latest/meta-data":         false,
		"https://192.168.1.10/a.mp3":                      false,
		"http://192.168.1.10:8888/libfile/x.mp3?t=1":      false,
		"http://192.168.1.10:8888/a/../libfile/x.mp3?t=1": false,
		"http://user:pw@192.168.1.10/a.mp3":               false,
		"file:///etc/passwd":                              false,
	} {
		if got := libraryURLAllowed(raw); got != want {
			t.Errorf("libraryURLAllowed(%q) = %v, want %v", raw, got, want)
		}
	}
}

func TestThePlayAsksTheServerBeforeTakingTheBoxLock(t *testing.T) {
	s, _ := relayTestServer(t)
	asked := make(chan struct{}, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked <- struct{}{}
		w.Header().Set("Content-Length", "10")
		_, _ = w.Write(make([]byte, 10))
	}))
	defer srv.Close()
	s.boxCmdMu.Lock() // another press is busy with the speaker
	done := make(chan struct{})
	go func() {
		defer close(done)
		postPlayBody(t, s, fmt.Sprintf(`{"url":%q,"title":"L","mime":"audio/mpeg"}`, srv.URL+"/l.mp3"))
	}()
	select {
	case <-asked:
	case <-time.After(3 * time.Second):
		s.boxCmdMu.Unlock()
		t.Fatal("the media server was not asked while the box lock was held")
	}
	s.boxCmdMu.Unlock()
	<-done
}

func TestASlowServerIsHandedOverDirectlyWithinTheProbeBudget(t *testing.T) {
	s, _ := relayTestServer(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	defer srv.Close()
	start := time.Now()
	got := s.speakerFileURL(t.Context(), srv.URL+"/slow.mp3", "audio/mpeg", 1000, time.Second)
	if took := time.Since(start); took > fileServeProbeBudget+500*time.Millisecond {
		t.Errorf("the probe took %v, budget %v", took, fileServeProbeBudget)
	}
	if got != srv.URL+"/slow.mp3" {
		t.Errorf("handed %q, want the file itself", got)
	}
}

func TestTheNextFolderTrackIsAskedAheadOfItsPush(t *testing.T) {
	s, _ := relayTestServer(t)
	media := &lengthlessMedia{body: testAudio(1000), chunked: true}
	srv := httptest.NewServer(media)
	defer srv.Close()
	s.queue.load([]queueItem{
		{URL: srv.URL + "/1.mp3", Title: "1", Mime: "audio/mpeg", Duration: time.Minute},
		{URL: srv.URL + "/2.mp3", Title: "2", Mime: "audio/mpeg", Duration: time.Minute},
	}, 0, false, repeatOff)
	s.prearmNextLength()
	// The probe runs in the background with a 1.5 s budget of its own; the
	// wait ends as soon as it is cached, so the bound is generous for a
	// loaded machine rather than tight.
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, ok := s.fileServeProbes.get(srv.URL+"/2.mp3", time.Now()); ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the next track's server was not asked ahead")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, ok := s.fileServeProbes.get(srv.URL+"/1.mp3", time.Now()); ok {
		t.Error("the playing track was asked again by the pre-arm")
	}
}

// dialFlaky is a transport that cannot reach the media server for its first
// fails requests, the way a speaker in a DHCP gap cannot, and then can.
type dialFlaky struct {
	fails int32
	err   error
	tries atomic.Int32
}

func (d *dialFlaky) RoundTrip(r *http.Request) (*http.Response, error) {
	if d.tries.Add(1) <= d.fails {
		return nil, d.err
	}
	return http.DefaultTransport.RoundTrip(r)
}

// Field diagnostic, ST20, v1.20.1: the speaker's fetch of a relayed file in
// the middle of a DHCP gap got "network is unreachable" and the relay
// answered 502 at once, which the speaker takes as a file that cannot be
// played. The relay now asks again for a few seconds first.
func TestTheRelayWaitsOutAShortNetworkGap(t *testing.T) {
	audio := testAudio(100_000)
	s, logs := relayTestServer(t)
	s.relayDialStep = 20 * time.Millisecond
	media := &lengthlessMedia{body: audio, chunked: true}
	srv := httptest.NewServer(media)
	defer srv.Close()
	unreachable := &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", syscall.ENETUNREACH)}
	flaky := &dialFlaky{fails: 3, err: unreachable}
	fileRelayClient = &http.Client{Transport: flaky}
	boxURL := s.fileRelays.register(fileRelayTarget{origin: srv.URL + "/gap.mp3", size: int64(len(audio))}, "audio/mpeg")

	w := fetchRelay(t, s, boxURL, "")
	if w.Code != http.StatusOK || !bytes.Equal(w.Body.Bytes(), audio) {
		t.Fatalf("status %d with %d bytes, want the whole file after the gap\n%s", w.Code, w.Body.Len(), logs.String())
	}
	if got := flaky.tries.Load(); got != 4 {
		t.Fatalf("upstream tries = %d, want 4", got)
	}
	if !strings.Contains(logs.String(), "the media server answers again") {
		t.Fatalf("the recovered fetch is not in the log:\n%s", logs.String())
	}
}

// A server that stays unreachable still gets its 502, within the window; an
// error that is not about reaching the server gets it at once.
func TestTheRelayGivesUpOnAServerThatStaysAway(t *testing.T) {
	s, _ := relayTestServer(t)
	s.relayDialWindow, s.relayDialStep = 200*time.Millisecond, 20*time.Millisecond
	refused := &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}
	flaky := &dialFlaky{fails: 1 << 20, err: refused}
	fileRelayClient = &http.Client{Transport: flaky}
	boxURL := s.fileRelays.register(fileRelayTarget{origin: "http://192.0.2.10:9000/away.mp3", size: 1000}, "audio/mpeg")
	start := time.Now()
	if w := fetchRelay(t, s, boxURL, ""); w.Code != http.StatusBadGateway {
		t.Fatalf("status %d, want 502", w.Code)
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Fatalf("gave up after %v, want within the window", took)
	}
	if got := flaky.tries.Load(); got < 3 {
		t.Fatalf("upstream tries = %d, want a few", got)
	}

	other := &dialFlaky{fails: 1 << 20, err: errors.New("tls: handshake failure")}
	fileRelayClient = &http.Client{Transport: other}
	if w := fetchRelay(t, s, boxURL, ""); w.Code != http.StatusBadGateway {
		t.Fatalf("status %d, want 502", w.Code)
	}
	if got := other.tries.Load(); got != 1 {
		t.Fatalf("upstream tries = %d for an error that is not about reaching the server, want 1", got)
	}
}

func TestRelayDialFailed(t *testing.T) {
	for _, c := range []struct {
		err  error
		want bool
	}{
		{&net.OpError{Op: "dial", Err: os.NewSyscallError("connect", syscall.ENETUNREACH)}, true},
		{&net.OpError{Op: "dial", Err: os.NewSyscallError("connect", syscall.EHOSTUNREACH)}, true},
		{&net.OpError{Op: "dial", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}, true},
		{&net.OpError{Op: "dial", Err: dialTimeout{}}, true},
		{&net.OpError{Op: "read", Err: dialTimeout{}}, false},
		{errors.New("redirect refused: not a media server on the LAN"), false},
	} {
		if got := relayDialFailed(fmt.Errorf("Get: %w", c.err)); got != c.want {
			t.Errorf("relayDialFailed(%v) = %v, want %v", c.err, got, c.want)
		}
	}
}

type dialTimeout struct{}

func (dialTimeout) Error() string   { return "i/o timeout" }
func (dialTimeout) Timeout() bool   { return true }
func (dialTimeout) Temporary() bool { return true }
