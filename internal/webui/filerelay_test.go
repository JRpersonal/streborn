package webui

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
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

	mu     sync.Mutex
	ranged []string // the Range header of every GET, "" for a plain one
	gone   chan struct{}
}

func (m *lengthlessMedia) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	m.ranged = append(m.ranged, r.Header.Get("Range"))
	m.mu.Unlock()
	w.Header().Set("Content-Type", "audio/mpeg")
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
	for off := 0; off < len(m.body); off += 4096 {
		end := min(off+4096, len(m.body))
		if _, err := w.Write(m.body[off:end]); err != nil || r.Context().Err() != nil {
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
	prev := fileRelayClient
	fileRelayClient = &http.Client{}
	t.Cleanup(func() { fileRelayClient = prev })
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

			body := `{"url":"` + fileURL + `","title":"Concert","mime":"audio/mpeg","duration_sec":3600`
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
			if w.Header().Get("Accept-Ranges") != "bytes" {
				t.Errorf("Accept-Ranges = %q, want bytes", w.Header().Get("Accept-Ranges"))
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
	if !strings.Contains(logs.String(), "names no size") {
		t.Errorf("no warning for a server without any size:\n%s", logs.String())
	}
}

func TestAQueueTrackWithoutALengthUsesItsListedSize(t *testing.T) {
	s, _ := relayTestServer(t)
	audio := testAudio(64_000)
	srv := httptest.NewServer(&lengthlessMedia{body: audio, chunked: true})
	defer srv.Close()
	it := queueItem{URL: srv.URL + "/c.flac", Title: "C", Mime: "audio/flac", Duration: time.Minute, Size: int64(len(audio))}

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
			boxURL := fileRelayURL(srv.URL+"/d.mp3", int64(len(audio)), ranges, "audio/mpeg")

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
	boxURL := fileRelayURL(srv.URL+"/e.mp3", 50<<20, false, "audio/mpeg")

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
