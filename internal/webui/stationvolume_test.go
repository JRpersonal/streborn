package webui

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
	"github.com/JRpersonal/streborn/internal/boxurl"
	"github.com/JRpersonal/streborn/internal/presets"
	"github.com/JRpersonal/streborn/internal/zones"
)

func TestLearnStationOffset(t *testing.T) {
	cases := []struct {
		name                 string
		old                  int
		had                  bool
		share, before, after int
		want                 int
		ok                   bool
	}{
		{name: "first correction is taken as it is", before: 30, after: 36, want: 6, ok: true},
		{name: "first correction down", before: 30, after: 22, want: -8, ok: true},
		{name: "later correction moves halfway", old: 6, had: true, share: 6, before: 36, after: 40, want: 8, ok: true},
		{name: "halfway rounds away from zero up", old: 6, had: true, share: 6, before: 36, after: 37, want: 7, ok: true},
		{name: "halfway rounds away from zero down", old: 6, had: true, share: 6, before: 36, after: 35, want: 5, ok: true},
		{name: "correction back towards zero", old: 8, had: true, share: 8, before: 38, after: 30, want: 4, ok: true},
		{name: "offset not applied, correction against the listener level", old: 6, had: true, share: 0, before: 30, after: 34, want: 5, ok: true},
		{name: "first correction on top of a share clamps up", share: 6, before: 36, after: 44, want: stationVolumeMaxOffset, ok: true},
		{name: "first correction on top of a share clamps down", share: -6, before: 24, after: 16, want: -stationVolumeMaxOffset, ok: true},
		{name: "smoothing clamps", old: 7, had: true, share: 7, before: 37, after: 45, want: stationVolumeMaxOffset, ok: true},
		{name: "the largest correction still counts", before: 30, after: 38, want: 8, ok: true},
		{name: "a correction of 9 is about the room", before: 30, after: 39, want: 0, ok: false},
		{name: "the field case: woken at 30, held at 2", before: 30, after: 2, want: 0, ok: false},
		{name: "a large correction leaves an offset alone", old: 5, had: true, share: 5, before: 35, after: 20, want: 5, ok: false},
		{name: "a previous station's share is not this station's", share: 6, before: 36, after: 30, want: 0, ok: true},
		{name: "turned to 0 is a mute", before: 30, after: 0, want: 0, ok: false},
		{name: "unknown level before", before: 0, after: 30, want: 0, ok: false},
		{name: "ended where it started", old: 4, had: true, share: 4, before: 34, after: 34, want: 4, ok: false},
		{name: "stored offset already matches", old: 6, had: true, share: 6, before: 36, after: 36, want: 6, ok: false},
		{name: "tiny correction of an existing offset still moves", old: 0, had: true, before: 30, after: 31, want: 1, ok: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok, reason := learnStationOffset(c.old, c.had, c.share, c.before, c.after)
			if got != c.want || ok != c.ok {
				t.Errorf("learnStationOffset(%d,%v,%d,%d,%d) = %d,%v (%s), want %d,%v",
					c.old, c.had, c.share, c.before, c.after, got, ok, reason, c.want, c.ok)
			}
			if !ok && reason == "" {
				t.Error("a refusal must say why")
			}
		})
	}
}

// Repeated corrections converge on what the listener wants and never leave
// the clamp.
func TestLearnStationOffsetConverges(t *testing.T) {
	off, had := 0, false
	for i := 0; i < 8; i++ {
		listener := 30
		before := listener + off
		next, ok, _ := learnStationOffset(off, had, off, before, listener+7)
		if ok {
			off, had = next, true
		}
	}
	if off != 7 {
		t.Errorf("offset = %d after repeated +7 corrections, want 7", off)
	}
}

func TestStationApplyTarget(t *testing.T) {
	capAt := func(limit int) func(int) int {
		return func(v int) int {
			if v > limit {
				return limit
			}
			return v
		}
	}
	cases := []struct {
		name                           string
		level, preStart, share, offset int
		capVol                         func(int) int
		target, listener               int
		held                           bool
	}{
		{name: "offset on the listener level", level: 30, preStart: 30, offset: 6, target: 36, listener: 30},
		{name: "negative offset", level: 30, preStart: 30, offset: -8, target: 22, listener: 30},
		{name: "previous station's share removed", level: 36, preStart: 36, share: 6, target: 30, listener: 30},
		{name: "share swapped for the new offset", level: 36, preStart: 36, share: 6, offset: -4, target: 26, listener: 30},
		{name: "turning down is never held", level: 40, preStart: 40, share: 6, offset: -8, target: 26, listener: 34},
		{name: "a raise is held to 6", level: 30, preStart: 30, share: -4, offset: 8, target: 36, listener: 34, held: true},
		{name: "a raise is held to 6 above the level before the start", level: 33, preStart: 25, offset: 8, target: 33, listener: 33, held: true},
		{name: "unknown level before the start", level: 30, offset: 8, share: -2, target: 36, listener: 32, held: true},
		{name: "the field case: a share of -8 at 2", level: 2, preStart: 2, share: -8, target: 8, listener: 10, held: true},
		{name: "held to the ceiling", level: 70, preStart: 70, offset: 6, capVol: capAt(75), target: 75, listener: 70, held: true},
		{name: "already at the ceiling", level: 75, preStart: 75, offset: 6, capVol: capAt(75), target: 75, listener: 75, held: true},
		{name: "never below 1", level: 5, preStart: 5, offset: -8, target: 1, listener: 5},
		{name: "never above 100", level: 97, preStart: 97, offset: 6, target: 100, listener: 97},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			target, listener, held := stationApplyTarget(c.level, c.preStart, c.share, c.offset, c.capVol)
			if target != c.target || listener != c.listener || (held != "") != c.held {
				t.Errorf("got %d/%d/%q, want %d/%d/held=%v", target, listener, held, c.target, c.listener, c.held)
			}
		})
	}
}

func TestNormaliseStationURL(t *testing.T) {
	cases := []struct{ in, want string }{
		{"http://Stream.Example.org/live.mp3", "stream.example.org/live.mp3"},
		{"https://stream.example.org/live.mp3", "stream.example.org/live.mp3"},
		{"http://stream.example.org:80/live/", "stream.example.org/live"},
		{"https://stream.example.org:443/live", "stream.example.org/live"},
		{"http://stream.example.org:8000/live", "stream.example.org:8000/live"},
		{"http://stream.example.org/live?b=2&a=1", "stream.example.org/live?a=1&b=2"},
		{"http://stream.example.org/live#frag", "stream.example.org/live"},
		{"ftp://stream.example.org/live", ""},
		{"spotify:playlist:abc", ""},
		{"", ""},
		{"http://stream.example.org/" + strings.Repeat("x", stationVolumeMaxKey), ""},
	}
	for _, c := range cases {
		if got := normaliseStationURL(c.in); got != c.want {
			t.Errorf("normaliseStationURL(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func nativeDescriptor(streamURL, name string) string {
	payload, _ := json.Marshal(map[string]string{"streamUrl": streamURL, "name": name})
	return "http://127.0.0.1:8888/station?data=" + base64.RawURLEncoding.EncodeToString(payload)
}

func stationKeyServer(t *testing.T) *Server {
	t.Helper()
	ps, err := presets.Load(filepath.Join(t.TempDir(), "presets.json"))
	if err != nil {
		t.Fatalf("presets: %v", err)
	}
	for _, p := range []presets.Preset{
		{Slot: 1, Name: "Radio One", StreamURL: "https://one.example.org/live.mp3", Type: "radio"},
		{Slot: 2, Name: "Mix", Type: "spotify", URI: "spotify:playlist:abc"},
		{Slot: 3, Name: "Folder", Type: "queue"},
		{Slot: 4, Name: "Song", StreamURL: "http://192.0.2.10:8200/song.flac", Type: "radio", Source: "NAS"},
		{Slot: 5, Name: "Radio One again", StreamURL: boxurl.RawStream("http://ONE.example.org/live.mp3"), Type: "radio"},
	} {
		if err := ps.SetSlot(p); err != nil {
			t.Fatalf("preset %d: %v", p.Slot, err)
		}
	}
	return &Server{logger: slog.New(slog.NewTextHandler(io.Discard, nil)), presets: ps}
}

// The key is the station's own stream, however the speaker was handed it, so
// a station saved on another key or played from the search is the same one.
func TestStationVolumeKey(t *testing.T) {
	s := stationKeyServer(t)
	const one = "one.example.org/live.mp3"
	cases := []struct{ name, loc, want string }{
		{"slot proxy resolves through the store", boxurl.StreamSlot(1), one},
		{"the same station on another key", boxurl.StreamSlot(5), one},
		{"raw proxy of an app play", boxurl.RawStream("https://one.example.org/live.mp3"), one},
		{"native descriptor around a slot proxy", nativeDescriptor(boxurl.StreamSlot(1), "Radio One"), one},
		{"native descriptor around a raw proxy", nativeDescriptor(boxurl.RawStream("http://one.example.org/live.mp3"), "Radio One"), one},
		{"plain URL a radio key holds", "https://one.example.org/live.mp3", one},
		{"plain URL nobody holds is a library file", "http://192.0.2.10:8200/other.mp3", ""},
		{"spotify key", boxurl.SpotifySlot(2), ""},
		{"spotify slot through the stream proxy", boxurl.StreamSlot(2), ""},
		{"queue key", boxurl.StreamSlot(3), ""},
		{"library track on a key", boxurl.StreamSlot(4), ""},
		{"empty key", boxurl.StreamSlot(9), ""},
		{"own spotify stream", boxurl.SpotifyDefault(), ""},
		{"nothing", "", ""},
	}
	for _, c := range cases {
		if got := s.stationVolumeKey(c.loc); got != c.want {
			t.Errorf("%s: stationVolumeKey(%q) = %q, want %q", c.name, c.loc, got, c.want)
		}
	}
}

// svHarness drives the station volume machinery with a fake speaker.
type svHarness struct {
	t      *testing.T
	s      *Server
	mu     sync.Mutex
	writes []int
	vol    int
}

func newSVHarness(t *testing.T) *svHarness {
	t.Helper()
	// Not t.TempDir: the store's debounced save writes after the lock is
	// released, and a write that lands while TempDir's cleanup is removing the
	// folder failed the test on Windows ("directory not empty") although every
	// assertion had passed. Removal is retried here and never fails the test.
	dir, err := os.MkdirTemp("", "svharness-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for i := 0; i < 40; i++ {
			if os.RemoveAll(dir) == nil {
				return
			}
			time.Sleep(25 * time.Millisecond)
		}
	})
	h := &svHarness{t: t, vol: 30}
	h.s = &Server{
		logger:            slog.New(slog.NewTextHandler(io.Discard, nil)),
		stationVolumePath: filepath.Join(dir, "station-volume.json"),
		startVolumePath:   filepath.Join(dir, "start-volume"),
		maxVolumePath:     filepath.Join(dir, "max-volume"),
		stationVolT: &stationVolumeTiming{
			applyDelay:    time.Millisecond,
			window:        300 * time.Millisecond,
			startWait:     2 * time.Second,
			saveDebounce:  time.Millisecond,
			standbySettle: 10 * time.Second,
		},
	}
	h.s.ownLevelSetFn = func(_ context.Context, v int) error {
		h.mu.Lock()
		h.writes = append(h.writes, v)
		h.vol = v
		h.mu.Unlock()
		return nil
	}
	h.s.ownVolumeFn = func(context.Context) (boxapi.Volume, error) {
		h.mu.Lock()
		defer h.mu.Unlock()
		return boxapi.Volume{Actual: h.vol, Target: h.vol}, nil
	}
	return h
}

func (h *svHarness) writesNow() []int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]int(nil), h.writes...)
}

// frame is the speaker reporting level, from a person unless own.
func (h *svHarness) frame(level int, own bool) {
	h.mu.Lock()
	h.vol = level
	h.mu.Unlock()
	h.s.noteStationVolumeFrame(level, own, false)
}

// play starts station url and reports it playing.
func (h *svHarness) play(url, name string) {
	h.s.noteStationVolumePlay(&lastPlayInfo{boxURL: boxurl.RawStream(url), title: name})
	h.s.noteStationVolumeNowPlaying(playingFrame(url))
}

// playingFrame is the speaker's bus reporting station url as playing.
func playingFrame(url string) []byte {
	return []byte(fmt.Sprintf(`<nowPlaying deviceID="device-id-here" source="UPNP"><ContentItem source="UPNP" location="%s"><itemName>Station</itemName></ContentItem><playStatus>PLAY_STATE</playStatus></nowPlaying>`, boxurl.RawStream(url)))
}

// A frame that still shows the previous station, or names nothing, is not
// the new station's start.
func TestStationVolumeWaitsForItsOwnPlayState(t *testing.T) {
	h := newSVHarness(t)
	h.seed(stationQuiet, 6)
	h.frame(30, false)
	h.s.noteStationVolumePlay(&lastPlayInfo{boxURL: boxurl.RawStream(stationQuiet), title: "Quiet FM"})
	h.s.noteStationVolumeNowPlaying(playingFrame(stationLoud))
	h.s.noteStationVolumeNowPlaying([]byte(`<nowPlaying source="UPNP"><playStatus>PLAY_STATE</playStatus></nowPlaying>`))
	h.s.noteStationVolumeNowPlaying([]byte(strings.Replace(string(playingFrame(stationQuiet)), "PLAY_STATE", "BUFFERING_STATE", 1)))
	h.settle()
	if w := h.writesNow(); len(w) != 0 {
		t.Fatalf("no write before the station itself plays, got %v", w)
	}
	h.s.noteStationVolumeNowPlaying(playingFrame(stationQuiet))
	h.settle()
	if w := h.writesNow(); len(w) != 1 || w[0] != 36 {
		t.Fatalf("want one write of 36 once it plays, got %v", w)
	}
}

// settle waits for the one write of a start (or for none).
func (h *svHarness) settle() {
	time.Sleep(30 * time.Millisecond)
}

func (h *svHarness) offset(url string) (int, bool) {
	st := &h.s.stationVol
	st.mu.Lock()
	defer st.mu.Unlock()
	h.s.stationVolumeLoadLocked()
	e, ok := st.entries[normaliseStationURL(url)]
	if !ok {
		return 0, false
	}
	return e.Offset, true
}

func (h *svHarness) waitOffset(url string, want int) {
	h.t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		if got, ok := h.offset(url); ok && got == want {
			return
		}
		if time.Now().After(deadline) {
			got, ok := h.offset(url)
			h.t.Fatalf("offset for %s = %d (stored %v), want %d", url, got, ok, want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

const (
	stationLoud  = "http://loud.example.org/live.mp3"
	stationQuiet = "https://quiet.example.org/stream"
)

// The whole loop: a correction inside the window is learned, and the next
// start of the station applies it exactly once.
func TestStationVolumeLearnsAndAppliesOnce(t *testing.T) {
	h := newSVHarness(t)
	h.frame(30, false) // the level before anything, known to the agent
	h.play(stationQuiet, "Quiet FM")
	h.settle()
	if w := h.writesNow(); len(w) != 0 {
		t.Fatalf("a station with nothing learned must not be written, got %v", w)
	}
	// The listener turns it up by 6 with the keys.
	for _, l := range []int{32, 34, 36} {
		h.frame(l, false)
	}
	h.waitOffset(stationQuiet, 6)

	// Another station: the share of 6 the quiet one left must not stay.
	h.play(stationLoud, "Loud FM")
	h.settle()
	if w := h.writesNow(); len(w) != 1 || w[0] != 30 {
		t.Fatalf("the next station must go back to the listener's level 30, writes %v", w)
	}
	h.frame(30, true) // the echo of that write

	// The quiet station again: 30 + 6, once.
	h.play(stationQuiet, "Quiet FM")
	h.settle()
	h.frame(36, true)
	// A second PLAY_STATE frame for the same start changes nothing.
	h.s.noteStationVolumeNowPlaying(playingFrame(stationQuiet))
	h.settle()
	if w := h.writesNow(); len(w) != 2 || w[1] != 36 {
		t.Fatalf("want exactly one more write of 36, got %v", w)
	}
	// The file holds it. The save is debounced (saveDebounce) and runs on a
	// timer, so under a loaded CI runner it can land a moment after settle:
	// wait for it instead of reading once (main build 2026-12-10 failed here).
	var b []byte
	var err error
	deadline := time.Now().Add(3 * time.Second)
	for {
		b, err = os.ReadFile(h.s.stationVolumePath)
		if err == nil && strings.Contains(string(b), `"offset":6`) {
			break
		}
		if time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("the offsets were not written: %v", err)
	}
	if !strings.Contains(string(b), `"offset":6`) {
		t.Errorf("file %s does not hold the offset", b)
	}
}

// A change long after the start is the listener's mood: not learned, and it
// moves the listener's level, so the next station starts from there.
func TestStationVolumeIgnoresLateChange(t *testing.T) {
	h := newSVHarness(t)
	h.frame(30, false)
	h.play(stationQuiet, "Quiet FM")
	time.Sleep(400 * time.Millisecond) // past the 300 ms window
	h.frame(40, false)
	h.settle()
	if _, ok := h.offset(stationQuiet); ok {
		t.Fatal("a late change must not be learned")
	}
	if d := h.s.StationVolumeSnapshot(); !strings.Contains(d.LastDecision, "mood") {
		t.Errorf("the decision must say why, got %q", d.LastDecision)
	}
}

// A level STR wrote itself (the start volume, a wake, the ceiling, an alarm)
// never teaches a station anything.
func TestStationVolumeIgnoresOwnWrites(t *testing.T) {
	h := newSVHarness(t)
	h.frame(30, false)
	h.play(stationQuiet, "Quiet FM")
	h.frame(45, true)
	h.s.noteStationVolumeFrame(20, false, true) // held for a wake
	time.Sleep(400 * time.Millisecond)
	if _, ok := h.offset(stationQuiet); ok {
		t.Fatal("own writes and held levels must not be learned")
	}
}

// The full frame path: a level marked as STR's own is recognised by the
// echo and not taken for the listener's hand.
func TestStationVolumeOwnMarkThroughTheFramePath(t *testing.T) {
	h := newSVHarness(t)
	h.s.NoteBoxVolumeLevel(30)
	h.play(stationQuiet, "Quiet FM")
	h.s.noteOwnVolumeWrite(42)
	h.s.NoteBoxVolumeLevel(42)
	time.Sleep(400 * time.Millisecond)
	if _, ok := h.offset(stationQuiet); ok {
		t.Fatal("an own write reported back by the speaker must not be learned")
	}
	h.play(stationLoud, "Loud FM")
	h.s.NoteBoxVolumeLevel(36) // a key press: no mark
	h.waitOffset(stationLoud, -6)
}

// The app's slider reaches the speaker through the agent, so its frame is an
// own write, but the slider itself is a person's hand. A group's write from
// another agent is not.
func TestStationVolumeSliderTeachesPeerDoesNot(t *testing.T) {
	h := newSVHarness(t)
	h.frame(30, false)
	h.play(stationQuiet, "Quiet FM")
	peer := httptest.NewRequest(http.MethodPut, "/api/box/volume", nil)
	peer.Header.Set(stationVolumePeerHeader, "group")
	h.s.noteStationVolumeUser(peer, 50)
	time.Sleep(400 * time.Millisecond)
	if _, ok := h.offset(stationQuiet); ok {
		t.Fatal("a peer agent's group write must not be learned")
	}
	h.play(stationLoud, "Loud FM")
	h.settle()
	app := httptest.NewRequest(http.MethodPut, "/api/box/volume", nil)
	h.s.noteStationVolumeUser(app, 44)
	h.waitOffset(stationLoud, -6)
}

// A turn to 0 or back from it is a mute, not a station level.
func TestStationVolumeIgnoresMuteToZero(t *testing.T) {
	h := newSVHarness(t)
	h.frame(30, false)
	h.play(stationQuiet, "Quiet FM")
	h.frame(0, false)
	h.frame(30, false)
	time.Sleep(400 * time.Millisecond)
	if _, ok := h.offset(stationQuiet); ok {
		t.Fatal("a mute must not be learned")
	}
}

func (h *svHarness) seed(url string, offset int) {
	st := &h.s.stationVol
	st.mu.Lock()
	h.s.stationVolumeLoadLocked()
	st.entries[normaliseStationURL(url)] = &stationVolumeEntry{Key: normaliseStationURL(url), Offset: offset, Learned: 1, Used: time.Now()}
	st.mu.Unlock()
}

// A start that switched the speaker on keeps the start volume.
func TestStationVolumeStartVolumeWinsOnPowerOn(t *testing.T) {
	h := newSVHarness(t)
	h.seed(stationQuiet, 6)
	if err := os.WriteFile(h.s.startVolumePath, []byte("25"), 0o644); err != nil {
		t.Fatal(err)
	}
	h.frame(25, true)
	h.s.noteGroupFollowSource("STANDBY", "UPNP") // just switched on
	h.play(stationQuiet, "Quiet FM")
	h.settle()
	if w := h.writesNow(); len(w) != 0 {
		t.Fatalf("the start volume must win on a power-on, got writes %v", w)
	}
	if d := h.s.StationVolumeSnapshot(); !strings.Contains(d.LastDecision, "not applying") || !strings.Contains(d.NotApplying, "start volume") {
		t.Errorf("the skip must be logged with its reason, got %q / %q", d.LastDecision, d.NotApplying)
	}
}

// Without a start volume a power-on comes up at the listener's own level, and
// the offset applies on top of it.
func TestStationVolumeAppliesOnPowerOnWithoutStartVolume(t *testing.T) {
	h := newSVHarness(t)
	h.seed(stationQuiet, 6)
	h.frame(30, false)
	h.s.noteGroupFollowSource("STANDBY", "UPNP")
	h.play(stationQuiet, "Quiet FM")
	h.settle()
	if w := h.writesNow(); len(w) != 1 || w[0] != 36 {
		t.Fatalf("want one write of 36, got %v", w)
	}
}

// The offset never takes the speaker past its maximum volume.
func TestStationVolumeRespectsTheCeiling(t *testing.T) {
	h := newSVHarness(t)
	h.seed(stationQuiet, 6)
	if err := os.WriteFile(h.s.maxVolumePath, []byte("75"), 0o644); err != nil {
		t.Fatal(err)
	}
	h.frame(70, false)
	h.play(stationQuiet, "Quiet FM")
	h.settle()
	if w := h.writesNow(); len(w) != 1 || w[0] != 75 {
		t.Fatalf("want one write held to the ceiling of 75, got %v", w)
	}
}

// A listener who reaches for the volume before the write wins.
func TestStationVolumeStandsDownForAnEarlyHand(t *testing.T) {
	h := newSVHarness(t)
	h.s.stationVolT.applyDelay = 100 * time.Millisecond
	h.seed(stationQuiet, 6)
	h.frame(30, false)
	h.play(stationQuiet, "Quiet FM")
	h.frame(28, false)
	time.Sleep(150 * time.Millisecond)
	if w := h.writesNow(); len(w) != 0 {
		t.Fatalf("an early hand must stop the write, got %v", w)
	}
}

// Groups and stereo pairs are left alone in v1: nothing applied, nothing
// learned.
func TestStationVolumeSkipsGroups(t *testing.T) {
	for _, stereo := range []bool{false, true} {
		h := newSVHarness(t)
		store, err := zones.Load(filepath.Join(t.TempDir(), "zones.json"))
		if err != nil {
			t.Fatal(err)
		}
		if err := store.Set(zones.Zone{Master: "device-id-here", Stereo: stereo,
			Slaves: []zones.Member{{DeviceID: "other-device", IP: "192.0.2.2"}}}); err != nil {
			t.Fatal(err)
		}
		h.s.zones = store
		h.seed(stationQuiet, 6)
		h.frame(30, false)
		h.play(stationQuiet, "Quiet FM")
		h.settle()
		h.frame(34, false)
		time.Sleep(400 * time.Millisecond)
		if w := h.writesNow(); len(w) != 0 {
			t.Errorf("stereo=%v: a group must get no write, got %v", stereo, w)
		}
		if off, _ := h.offset(stationQuiet); off != 6 {
			t.Errorf("stereo=%v: a group must not teach, offset now %d", stereo, off)
		}
	}
	// A live zone the bus reported counts too.
	h := newSVHarness(t)
	h.seed(stationQuiet, 6)
	h.s.noteStationVolumeZone("master-device")
	h.frame(30, false)
	h.play(stationQuiet, "Quiet FM")
	h.settle()
	if w := h.writesNow(); len(w) != 0 {
		t.Errorf("a live zone must get no write, got %v", w)
	}
}

// The muted wake for a new play carries the offset in its own single write
// when it puts back the level from before standby, and leaves the start
// volume alone when one is set.
func TestStationVolumeWakeTarget(t *testing.T) {
	h := newSVHarness(t)
	h.seed(stationQuiet, 6)
	h.s.noteStationVolumePlay(&lastPlayInfo{boxURL: boxurl.RawStream(stationQuiet), title: "Quiet FM"})
	vol, from, done := h.s.stationVolumeWakeTarget(wakeLevelInputs{remembered: 30, forPlay: true}, 30, "the level before standby")
	if vol != 36 || !strings.Contains(from, "offset") {
		t.Fatalf("want 36 with the offset named, got %d %q", vol, from)
	}
	done()
	// The PLAY_STATE after the restore does not write a second time.
	h.s.noteStationVolumeNowPlaying(playingFrame(stationQuiet))
	h.settle()
	if w := h.writesNow(); len(w) != 0 {
		t.Fatalf("the wake's write was the one write, got more %v", w)
	}

	h2 := newSVHarness(t)
	h2.seed(stationQuiet, 6)
	if err := os.WriteFile(h2.s.startVolumePath, []byte("25"), 0o644); err != nil {
		t.Fatal(err)
	}
	h2.s.noteStationVolumePlay(&lastPlayInfo{boxURL: boxurl.RawStream(stationQuiet), title: "Quiet FM"})
	vol, _, done = h2.s.stationVolumeWakeTarget(wakeLevelInputs{remembered: 30, forPlay: true}, 25, "the start volume")
	if vol != 25 {
		t.Fatalf("the start volume must win on the wake, got %d", vol)
	}
	done()
	if d := h2.s.StationVolumeSnapshot(); !strings.Contains(d.NotApplying, "start volume") {
		t.Errorf("the skip must say the start volume won, got %q", d.NotApplying)
	}
}

// The store is bounded: the least recently used station goes first.
func TestStationVolumeStoreIsBounded(t *testing.T) {
	h := newSVHarness(t)
	st := &h.s.stationVol
	st.mu.Lock()
	h.s.stationVolumeLoadLocked()
	base := time.Now().Add(-time.Hour)
	for i := 0; i < stationVolumeMaxStations; i++ {
		k := fmt.Sprintf("s%03d.example.org/live", i)
		st.entries[k] = &stationVolumeEntry{Key: k, Offset: 1, Used: base.Add(time.Duration(i) * time.Second)}
	}
	st.mu.Unlock()
	h.frame(30, false)
	h.play(stationQuiet, "Quiet FM")
	h.frame(34, false)
	h.waitOffset(stationQuiet, 4)
	st.mu.Lock()
	n := len(st.entries)
	_, oldest := st.entries["s000.example.org/live"]
	st.mu.Unlock()
	if n != stationVolumeMaxStations || oldest {
		t.Errorf("entries = %d, oldest kept = %v; want %d and the oldest dropped", n, oldest, stationVolumeMaxStations)
	}
}

// What was saved comes back after an agent restart, and a damaged file is
// an empty store.
func TestStationVolumePersists(t *testing.T) {
	h := newSVHarness(t)
	h.frame(30, false)
	h.play(stationQuiet, "Quiet FM")
	h.frame(38, false)
	h.waitOffset(stationQuiet, 8)
	deadline := time.Now().Add(2 * time.Second)
	for {
		if b, err := os.ReadFile(h.s.stationVolumePath); err == nil && strings.Contains(string(b), `"offset":8`) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the offset was never written")
		}
		time.Sleep(5 * time.Millisecond)
	}
	again := &Server{logger: h.s.logger, stationVolumePath: h.s.stationVolumePath}
	if d := again.StationVolumeSnapshot(); len(d.Stations) != 1 || d.Stations[0].Offset != 8 || d.Stations[0].Host != "quiet.example.org" {
		t.Errorf("reloaded %+v", d.Stations)
	}
	if err := os.WriteFile(h.s.stationVolumePath, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	broken := &Server{logger: h.s.logger, stationVolumePath: h.s.stationVolumePath}
	if d := broken.StationVolumeSnapshot(); len(d.Stations) != 0 {
		t.Errorf("a damaged file must read as empty, got %+v", d.Stations)
	}
}

// The support door: LAN only, GET reads, DELETE clears and writes once.
func TestStationVolumeEndpoint(t *testing.T) {
	h := newSVHarness(t)
	h.seed(stationQuiet, 6)
	h.seed(stationLoud, -4)

	r := httptest.NewRequest(http.MethodDelete, "/api/box/station-volume", nil)
	r.RemoteAddr = "203.0.113.9:5555"
	w := httptest.NewRecorder()
	h.s.handleStationVolume(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("off-LAN must be refused, got %d", w.Code)
	}

	r = httptest.NewRequest(http.MethodGet, "/api/box/station-volume", nil)
	r.RemoteAddr = "192.168.1.20:5555"
	w = httptest.NewRecorder()
	h.s.handleStationVolume(w, r)
	var got StationVolumeDebug
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || len(got.Stations) != 2 {
		t.Fatalf("GET = %d %s", w.Code, w.Body.String())
	}

	r = httptest.NewRequest(http.MethodDelete, "/api/box/station-volume", nil)
	r.RemoteAddr = "192.168.1.20:5555"
	w = httptest.NewRecorder()
	h.s.handleStationVolume(w, r)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"cleared":2`) {
		t.Fatalf("DELETE = %d %s", w.Code, w.Body.String())
	}
	if d := h.s.StationVolumeSnapshot(); len(d.Stations) != 0 {
		t.Errorf("still stored after the clear: %+v", d.Stations)
	}
	b, err := os.ReadFile(h.s.stationVolumePath)
	if err != nil || strings.Contains(string(b), "example") {
		t.Errorf("the cleared store must be on disk at once, got %q %v", b, err)
	}

	r = httptest.NewRequest(http.MethodPut, "/api/box/station-volume", nil)
	r.RemoteAddr = "192.168.1.20:5555"
	w = httptest.NewRecorder()
	h.s.handleStationVolume(w, r)
	if w.Code != http.StatusMethodNotAllowed {
		t.Errorf("PUT = %d", w.Code)
	}
}

// Nothing is written to NAND when nothing changed.
func TestStationVolumeNoWriteWithoutChange(t *testing.T) {
	h := newSVHarness(t)
	h.frame(30, false)
	h.play(stationQuiet, "Quiet FM")
	h.frame(31, false)
	h.frame(30, false) // back where it started
	time.Sleep(400 * time.Millisecond)
	if _, err := os.Stat(h.s.stationVolumePath); !os.IsNotExist(err) {
		t.Errorf("no offset changed, the file must not be written (err=%v)", err)
	}
}

// Library files and queues are no stations.
func TestStationVolumeLeavesLibraryAlone(t *testing.T) {
	h := newSVHarness(t)
	h.s.noteStationVolumePlay(&lastPlayInfo{boxURL: boxurl.RawStream("https://nas.example.org/a.flac"), title: "Song", artist: "Someone"})
	h.s.stationVol.mu.Lock()
	sess := h.s.stationVol.sess
	h.s.stationVol.mu.Unlock()
	if sess != nil {
		t.Error("a labelled library file must open no station session")
	}
}

func (h *svHarness) share() int {
	h.s.stationVol.mu.Lock()
	defer h.s.stationVol.mu.Unlock()
	return h.s.stationVol.share
}

func (h *svHarness) waitShare(want int) {
	h.t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for h.share() != want {
		if time.Now().After(deadline) {
			h.t.Fatalf("share = %d, want %d", h.share(), want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// The field sequence from PR #2194: a play wakes the speaker from standby,
// the wake brings it up at 30, the listener holds it at 2 two seconds later.
// Nothing is learned, no share is left, and the next station is not written.
func TestStationVolumeFieldWakeThenHoldAtTwo(t *testing.T) {
	h := newSVHarness(t)
	h.frame(30, false)
	h.s.NoteBoxSourceChanged("UPNP", "STANDBY")
	h.s.NoteBoxSourceChanged("STANDBY", "UPNP") // the play's wake
	h.s.noteStationVolumePlay(&lastPlayInfo{boxURL: boxurl.RawStream(stationQuiet), title: "Key 3"})
	vol, _, done := h.s.stationVolumeWakeTarget(wakeLevelInputs{remembered: 30, forPlay: true}, 30, "the level before standby")
	done()
	h.frame(vol, true) // the restore's echo
	h.s.noteStationVolumeNowPlaying(playingFrame(stationQuiet))
	time.Sleep(20 * time.Millisecond)
	h.s.noteStationVolumeUser(httptest.NewRequest(http.MethodPut, "/api/box/volume", nil), 2)
	h.frame(2, true)
	time.Sleep(400 * time.Millisecond)
	d := h.s.StationVolumeSnapshot()
	if _, ok := h.offset(stationQuiet); ok || d.Learned != 0 {
		t.Fatalf("a correction right after a wake must not be learned (learned=%d)", d.Learned)
	}
	if h.share() != 0 {
		t.Fatalf("share = %d after a wake, want 0", h.share())
	}
	h.play(stationLoud, "Next")
	h.settle()
	if w := h.writesNow(); len(w) != 0 {
		t.Fatalf("the next station must not be written, got %v", w)
	}
}

// Any wake teaches nothing, also a hardware key whose standby edge only
// arrives after the play was recorded, and the firmware's own power-on.
func TestStationVolumeNoLearningAfterAnyWake(t *testing.T) {
	for _, order := range []string{"edge first", "edge after the play"} {
		h := newSVHarness(t)
		h.frame(30, false)
		h.s.NoteBoxSourceChanged("UPNP", "STANDBY")
		if order == "edge first" {
			h.s.NoteBoxSourceChanged("STANDBY", "UPNP")
		}
		h.s.noteStationVolumePlay(&lastPlayInfo{boxURL: boxurl.RawStream(stationQuiet), title: "Quiet FM"})
		if order != "edge first" {
			h.s.NoteBoxSourceChanged("STANDBY", "UPNP")
		}
		h.s.noteStationVolumeNowPlaying(playingFrame(stationQuiet))
		// The settle window would drop key frames, so use the slider.
		h.s.noteStationVolumeUser(nil, 34)
		time.Sleep(400 * time.Millisecond)
		if _, ok := h.offset(stationQuiet); ok {
			t.Errorf("%s: a power-on start must not teach", order)
		}
	}
	// A level a wake restore set, or STR held, makes the start teach nothing.
	for _, how := range []string{"restore", "held"} {
		h := newSVHarness(t)
		h.frame(30, false)
		h.play(stationQuiet, "Quiet FM")
		if how == "restore" {
			h.s.stationVolumeListenerLevelSet("the level came from a wake restore")
		} else {
			h.s.noteStationVolumeFrame(30, false, true)
		}
		h.frame(34, false)
		time.Sleep(400 * time.Millisecond)
		if _, ok := h.offset(stationQuiet); ok {
			t.Errorf("%s: must not teach", how)
		}
	}
}

// More than 8 steps at once is about the room, not the station: not learned,
// and the level it set is the listener's, so the next start does not undo it.
func TestStationVolumeIgnoresLargeCorrection(t *testing.T) {
	h := newSVHarness(t)
	h.frame(30, false)
	h.play(stationQuiet, "Quiet FM")
	h.frame(40, false)
	time.Sleep(400 * time.Millisecond)
	if _, ok := h.offset(stationQuiet); ok {
		t.Fatal("a 10-step correction must not be learned")
	}
	if d := h.s.StationVolumeSnapshot(); !strings.Contains(d.LastDecision, "nothing to learn") {
		t.Errorf("the refusal must be logged, got %q", d.LastDecision)
	}
	h.play(stationLoud, "Loud FM")
	h.settle()
	if w := h.writesNow(); len(w) != 0 || h.share() != 0 {
		t.Fatalf("the next start must keep 40, got writes %v share %d", w, h.share())
	}
}

// The clear forgets everything: offsets, the share in the level and the
// running start. The next start writes nothing.
func TestStationVolumeClearResetsEverything(t *testing.T) {
	h := newSVHarness(t)
	h.frame(30, false)
	h.play(stationQuiet, "Quiet FM")
	h.frame(36, false)
	h.waitOffset(stationQuiet, 6)
	h.waitShare(6)
	h.play(stationLoud, "Loud FM") // a running start with a pending write
	h.frame(33, false)             // and a pending correction
	if _, err := h.s.clearStationVolume(); err != nil {
		t.Fatal(err)
	}
	if d := h.s.StationVolumeSnapshot(); d.Share != 0 || d.CurrentStation != "" || len(d.Stations) != 0 {
		t.Fatalf("after the clear: %+v", d)
	}
	time.Sleep(400 * time.Millisecond)
	if _, ok := h.offset(stationLoud); ok {
		t.Fatal("the cleared start's correction must not be learned")
	}
	h.play(stationQuiet, "Quiet FM")
	h.settle()
	h.play(stationLoud, "Loud FM")
	h.settle()
	if w := h.writesNow(); len(w) != 0 {
		t.Fatalf("no write after a clear, got %v", w)
	}
}

// A start never turns the speaker up by more than 6, whatever the share and
// the offset add up to.
func TestStationVolumeRaiseIsHeldToSix(t *testing.T) {
	h := newSVHarness(t)
	h.frame(30, false)
	h.play(stationLoud, "Loud FM")
	h.frame(26, false) // loud station: -4, share -4
	h.waitOffset(stationLoud, -4)
	h.waitShare(-4)
	h.seed(stationQuiet, 8)
	h.play(stationQuiet, "Quiet FM") // listener 30 + 8 = 38, held to 26 + 6
	h.settle()
	if w := h.writesNow(); len(w) != 1 || w[0] != 32 {
		t.Fatalf("want one write held to 32, got %v", w)
	}
	if d := h.s.StationVolumeSnapshot(); d.LastDecision != "applied the learned offset" {
		t.Errorf("decision %q", d.LastDecision)
	}
}

// A share does not survive a stop or standby: what plays after it starts from
// the level the speaker has.
func TestStationVolumeShareEndsWithStopAndStandby(t *testing.T) {
	for _, end := range []string{"stop", "standby"} {
		h := newSVHarness(t)
		h.frame(30, false)
		h.play(stationQuiet, "Quiet FM")
		h.frame(36, false)
		h.waitShare(6)
		if end == "stop" {
			h.s.NoteUserStop()
		} else {
			h.s.NoteBoxSourceChanged("UPNP", "STANDBY")
		}
		if h.share() != 0 {
			t.Fatalf("%s: share = %d, want 0", end, h.share())
		}
		h.play(stationLoud, "Loud FM")
		h.settle()
		if w := h.writesNow(); len(w) != 0 {
			t.Errorf("%s: the next start must not be written, got %v", end, w)
		}
	}
}
