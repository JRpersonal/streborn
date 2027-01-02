package webui

import (
	"cmp"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/JRpersonal/streborn/internal/boxapi"
	"github.com/JRpersonal/streborn/internal/upnp"
)

// announceBox is a fake speaker for the announcement cycle (#1359). It records
// every command in the order the speaker would hear it, and plays along like the
// real firmware: a UPnP push turns the source to UPNP, the announcement clip
// finishes right after its Play, and the STOP key ends a native station.
type announceBox struct {
	mu      sync.Mutex
	events  []string
	np      nowPlayingSnapshot
	volume  int
	soapErr map[string]string // SOAP action -> fault text answered once

	// clipHangs keeps the finished clip in PLAY_STATE, as the Portable does.
	clipHangs bool
	// stopLag delays the effect of a transport Stop by that many reads; it
	// then lands as INVALID_SOURCE whatever the speaker plays by then, the
	// way the clip's teardown overwrote a resumed station live (2026-12-01).
	stopLag  int
	teardown int
	// selectDrops makes that many /select calls fall off to INVALID_SOURCE
	// on the next read.
	selectDrops int
	dropNext    bool
	// phonePlaysOn: a phone on Bluetooth plays on by itself once selected.
	phonePlaysOn bool
	// phoneStartsAt is the PLAY press the phone reacts to, 0 for never;
	// leavesAt is the press after which somebody switched the speaker away.
	phoneStartsAt, leavesAt, playKeys int
	// phoneBuffers is how long the speaker reports BUFFERING_STATE once the
	// phone starts, before afterBuffer (PLAY_STATE when empty).
	phoneBuffers time.Duration
	afterBuffer  string

	// startLag: a pushed stream shows up in now_playing only that many reads
	// after its Play; until then the speaker still names the finished clip.
	startLag int
	pending  *nowPlayingSnapshot
	pendIn   int
	// pushDrops makes that many pushed streams fall off to INVALID_SOURCE
	// after the speaker has shown them once.
	pushDrops int
	dropIn    int
	// failReads makes that many now_playing reads fail, -1 for all of them;
	// volUnreadable makes the volume unreadable. powers counts power toggles.
	failReads     int
	volUnreadable bool
	powers        int
	// switchTo is what the speaker plays from the second read of the running
	// clip on: somebody took it to something else.
	switchTo  *nowPlayingSnapshot
	clipReads int
}

var currentURIRe = regexp.MustCompile(`<CurrentURI>([^<]*)</CurrentURI>`)

func (b *announceBox) record(ev string) {
	b.events = append(b.events, ev)
}

func (b *announceBox) handler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		action := r.Header.Get("SOAPACTION")
		if i := strings.LastIndex(action, "#"); i >= 0 {
			action = strings.Trim(action[i+1:], `"`)
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		if fault, ok := b.soapErr[action]; ok {
			delete(b.soapErr, action)
			b.record("fault:" + action)
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = fmt.Fprintf(w, `<s:Envelope><s:Body><s:Fault><detail>%s</detail></s:Fault></s:Body></s:Envelope>`, fault)
			return
		}
		switch action {
		case "SetAVTransportURI":
			uri := ""
			if m := currentURIRe.FindSubmatch(body); len(m) == 2 {
				uri = strings.ReplaceAll(string(m[1]), "&amp;", "&")
			}
			b.record("seturi:" + uri)
			b.np = nowPlayingSnapshot{Source: "UPNP", Location: uri, PlayStatus: "BUFFERING_STATE"}
		case "Play":
			b.record("play")
			if strings.Contains(b.np.Location, "/announce/audio") && !b.clipHangs {
				// The clip is short: it has played to its end by the next read.
				b.np.PlayStatus = "STOP_STATE"
			} else {
				b.np.PlayStatus = "PLAY_STATE"
			}
			if b.np.Location != "" && !strings.Contains(b.np.Location, "/announce/audio") {
				if b.startLag > 0 {
					next := b.np
					b.pending, b.pendIn = &next, b.startLag
					b.np = nowPlayingSnapshot{Source: "UPNP", Location: announceAudioURL, PlayStatus: "STOP_STATE"}
				}
				if b.pushDrops > 0 {
					b.pushDrops--
					b.np.PlayStatus = "BUFFERING_STATE"
					b.dropIn = 2
				}
			}
		case "Stop":
			b.record("stop")
			if b.stopLag > 0 {
				b.teardown = b.stopLag
			} else if b.np.Source == "UPNP" {
				b.np.PlayStatus = "STOP_STATE"
			}
		default:
			b.record(strings.ToLower(action))
		}
		_, _ = w.Write([]byte(`<?xml version="1.0"?><s:Envelope><s:Body/></s:Envelope>`))
	}
}

func (b *announceBox) now(context.Context) nowPlayingSnapshot {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.teardown > 0 {
		b.teardown--
		if b.teardown == 0 {
			b.record("teardown")
			b.np = nowPlayingSnapshot{Source: "INVALID_SOURCE"}
		}
	}
	if b.pending != nil {
		b.pendIn--
		if b.pendIn == 0 {
			b.np, b.pending = *b.pending, nil
		}
	}
	if b.switchTo != nil && strings.Contains(b.np.Location, "/announce/audio") && b.np.PlayStatus == "PLAY_STATE" {
		if b.clipReads++; b.clipReads > 1 {
			b.np = *b.switchTo
		}
	}
	if b.dropIn > 0 {
		b.dropIn--
		if b.dropIn == 0 {
			b.record("dropped")
			b.np = nowPlayingSnapshot{Source: "INVALID_SOURCE"}
		}
	}
	if b.dropNext {
		b.dropNext = false
		b.record("dropped")
		b.np = nowPlayingSnapshot{Source: "INVALID_SOURCE"}
	}
	return b.np
}

// read is the box's answer on the Server's now_playing seam.
func (b *announceBox) read(ctx context.Context) (*boxapi.NowPlaying, error) {
	b.mu.Lock()
	fail := b.failReads != 0
	if b.failReads > 0 {
		b.failReads--
	}
	b.mu.Unlock()
	if fail {
		return nil, errors.New("now_playing timed out")
	}
	snap := b.now(ctx)
	np, err := scriptSnapshot(snap)
	if err == nil {
		np.ContentItem.SourceAccount = snap.Account
	}
	return np, err
}

func (b *announceBox) readVolume(context.Context) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.volUnreadable {
		return -1
	}
	return b.volume
}

func (b *announceBox) setVolume(_ context.Context, v int) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.record(fmt.Sprintf("setvolume:%d", v))
	b.volume = v
	return nil
}

func (b *announceBox) stopKey(context.Context) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.record("stopkey")
	if b.np.Source == nativeRadioSource {
		b.np.PlayStatus = "STOP_STATE"
	}
	return true
}

func (b *announceBox) playKey(context.Context) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.record("playkey")
	b.playKeys++
	if b.np.Source == bluetoothSource {
		switch b.playKeys {
		case b.phoneStartsAt:
			b.np.PlayStatus = "PLAY_STATE"
			if b.phoneBuffers > 0 {
				b.np.PlayStatus = "BUFFERING_STATE"
				time.AfterFunc(b.phoneBuffers, func() {
					b.mu.Lock()
					defer b.mu.Unlock()
					b.np.PlayStatus = cmp.Or(b.afterBuffer, "PLAY_STATE")
				})
			}
		case b.leavesAt:
			b.np = nowPlayingSnapshot{Source: "AUX", PlayStatus: "PLAY_STATE"}
		}
	}
	return true
}

var selectLocationRe = regexp.MustCompile(`location="([^"]*)"`)

func (b *announceBox) selectItem(_ context.Context, body string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	loc := ""
	if m := selectLocationRe.FindStringSubmatch(body); len(m) == 2 {
		loc = strings.ReplaceAll(m[1], "&amp;", "&")
	}
	for _, in := range []string{"BLUETOOTH", "AUX", "PRODUCT"} {
		if strings.Contains(body, `source="`+in+`"`) {
			b.record("select:" + body)
			status := "PLAY_STATE"
			if in == "BLUETOOTH" && !b.phonePlaysOn {
				status = "PAUSE_STATE"
			}
			b.np = nowPlayingSnapshot{Source: in, PlayStatus: status}
			return nil
		}
	}
	b.record("select:" + loc)
	b.np = nowPlayingSnapshot{Source: nativeRadioSource, Location: loc, PlayStatus: "PLAY_STATE"}
	if b.selectDrops > 0 {
		b.selectDrops--
		b.dropNext = true
	}
	return nil
}

func (b *announceBox) seen() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.Join(b.events, ",")
}

// fastAnnounceTiming shrinks every announcement wait so a test runs in
// milliseconds. Installed on the server under test, never on a package
// variable, so no cleanup is needed.
func fastAnnounceTiming() *announceTiming {
	return &announceTiming{
		poll:        time.Millisecond,
		startPolls:  3,
		tail:        5 * time.Millisecond,
		unknownWait: 50 * time.Millisecond,
		wakeTimeout: 50 * time.Millisecond,
		leaveWait:   50 * time.Millisecond,
		bufferWait:  5 * time.Second,
		phoneWait:   10 * time.Second,
		verifyWait:  50 * time.Millisecond,
	}
}

func newAnnounceServer(t *testing.T, b *announceBox) *Server {
	t.Helper()
	srv := httptest.NewServer(b.handler())
	t.Cleanup(srv.Close)
	return &Server{
		announceTiming:       fastAnnounceTiming(),
		nativeHandoverTiming: fastHandoverTiming(),
		logger:               slog.New(slog.NewTextHandler(io.Discard, nil)),
		queue:                newPlayQueue(),
		renderer:             &upnp.Renderer{ControlURL: srv.URL, Client: srv.Client()},
		boxNowReadFn:         b.read,
		nativeStopFn:         b.stopKey,
		nativeResumeFn:       b.playKey,
		selectFn:             b.selectItem,
		announceVolumeFn:     b.readVolume,
		announceSetVolumeFn:  b.setVolume,
		announcePowerFn: func(context.Context) error {
			b.mu.Lock()
			defer b.mu.Unlock()
			b.powers++
			return nil
		},
	}
}

// nativeStationLocation is what now_playing reports for a station the speaker
// plays itself: a relative descriptor, not a URL anything can fetch.
func nativeStationLocation() string {
	payload := `{"streamUrl":"http://stream.example/swr3.mp3","name":"SWR3","imageUrl":""}`
	return "/station?data=" + base64.RawURLEncoding.EncodeToString([]byte(payload))
}

const clipEvents = "seturi:" + announceAudioURL + ",setvolume:20,play"

// #1359, part one: the native station must be stopped BEFORE the announcement
// volume is set, or the running radio blasts at that volume until the clip
// takes over.
func TestAnnounceStopsTheNativeStationBeforeRaisingTheVolume(t *testing.T) {
	t.Parallel()
	loc := nativeStationLocation()
	b := &announceBox{volume: 35, np: nowPlayingSnapshot{Source: nativeRadioSource, Location: loc, ItemName: "SWR3", PlayStatus: "PLAY_STATE"}}
	s := newAnnounceServer(t, b)
	s.runAnnouncement(t.Context(), []byte("clip"), "audio/mpeg", "Hallo", 20, 0)

	got := b.seen()
	if !strings.HasPrefix(got, "stopkey,"+clipEvents+",") {
		t.Fatalf("speaker saw %q, want it to start with stopkey,%s", got, clipEvents)
	}
}

// #1359, part two: the native station comes back through the speaker's own
// /select, with the descriptor it reported, never as a UPnP push of a relative
// location the speaker cannot fetch. The volume goes back first.
func TestAnnounceResumesTheNativeStationThroughSelect(t *testing.T) {
	t.Parallel()
	loc := nativeStationLocation()
	b := &announceBox{volume: 35, np: nowPlayingSnapshot{Source: nativeRadioSource, Location: loc, ItemName: "SWR3", PlayStatus: "PLAY_STATE"}}
	s := newAnnounceServer(t, b)
	s.runAnnouncement(t.Context(), []byte("clip"), "audio/mpeg", "Hallo", 20, 0)

	want := "stopkey," + clipEvents + ",stop,setvolume:35,select:" + loc
	if got := b.seen(); got != want {
		t.Errorf("speaker saw\n  %q\nwant\n  %q", got, want)
	}
	if strings.Contains(b.seen(), "seturi:/station") {
		t.Error("the relative station descriptor was pushed over UPnP")
	}
}

// Live on a Portable (2026-12-01): the speaker sat on the finished clip, the
// transport Stop took effect only after the /select of the radio station, and
// its teardown left the speaker silent on INVALID_SOURCE. The station must be
// selected only once the speaker has let go of the clip.
func TestAnnounceResumesTheStationOnlyAfterTheClipIsReleased(t *testing.T) {
	t.Parallel()
	loc := nativeStationLocation()
	b := &announceBox{volume: 35, clipHangs: true, stopLag: 3,
		np: nowPlayingSnapshot{Source: nativeRadioSource, Location: loc, ItemName: "SWR3", PlayStatus: "PLAY_STATE"}}
	s := newAnnounceServer(t, b)
	// The fake releases the clip on its third read after the stop. The fast
	// clock's 50 ms leave wait does not always fit three reads on a loaded
	// machine (a 1 ms sleep can take 15 ms on Windows), and the resume then
	// went out "anyway" before the teardown. The wait ends at the release, so
	// a long bound costs nothing here.
	s.announceTiming.leaveWait = 10 * time.Second
	s.runAnnouncement(t.Context(), []byte("clip"), "audio/mpeg", "Hallo", 20, 0)

	if got, want := b.seen(), "stop,teardown,setvolume:35,select:"+loc; !strings.HasSuffix(got, want) {
		t.Errorf("speaker saw %q, want it to end with %q", got, want)
	}
	if np := b.now(t.Context()); np.Source != nativeRadioSource || np.PlayStatus != "PLAY_STATE" {
		t.Errorf("speaker ended on %+v, want the station playing", np)
	}
}

// A station the speaker takes and drops again right away is selected once
// more, not reported as resumed while the speaker is silent.
func TestAnnounceSelectsAStationThatFellOffAgain(t *testing.T) {
	t.Parallel()
	loc := nativeStationLocation()
	b := &announceBox{volume: 35, selectDrops: 1,
		np: nowPlayingSnapshot{Source: nativeRadioSource, Location: loc, ItemName: "SWR3", PlayStatus: "PLAY_STATE"}}
	s := newAnnounceServer(t, b)
	s.runAnnouncement(t.Context(), []byte("clip"), "audio/mpeg", "Hallo", 20, 0)

	if got, want := b.seen(), "select:"+loc+",dropped,select:"+loc; !strings.HasSuffix(got, want) {
		t.Errorf("speaker saw %q, want it to end with %q", got, want)
	}
	if np := b.now(t.Context()); np.Source != nativeRadioSource || np.PlayStatus != "PLAY_STATE" {
		t.Errorf("speaker ended on %+v, want the station playing", np)
	}
}

// A station the speaker refuses to /select falls back to the stream the
// descriptor names, pushed over UPnP.
func TestAnnounceFallsBackToTheDescribedStream(t *testing.T) {
	t.Parallel()
	loc := nativeStationLocation()
	b := &announceBox{volume: 35, np: nowPlayingSnapshot{Source: nativeRadioSource, Location: loc, ItemName: "SWR3", PlayStatus: "PLAY_STATE"}}
	s := newAnnounceServer(t, b)
	s.selectFn = func(context.Context, string) error { return fmt.Errorf("select: box refused") }
	s.runAnnouncement(t.Context(), []byte("clip"), "audio/mpeg", "Hallo", 20, 0)

	if got := b.seen(); !strings.HasSuffix(got, ",stop,setvolume:35,seturi:http://stream.example/swr3.mp3,play") {
		t.Errorf("speaker saw %q, want the described stream pushed after the volume restore", got)
	}
}

// A UPnP stream STR was playing is stopped before the volume changes, and comes
// back through the wrong-state repair: a first push the box refuses in the
// wrong transport state is cleared and pushed again.
func TestAnnounceResumesAUPnPStreamWithTheWrongStateRepair(t *testing.T) {
	t.Parallel()
	radio := "http://stream.example/nova.mp3"
	b := &announceBox{volume: 35, np: nowPlayingSnapshot{Source: "UPNP", Location: radio, ItemName: "Nova", PlayStatus: "PLAY_STATE"}}
	s := newAnnounceServer(t, b)
	s.play.last = &lastPlayInfo{boxURL: radio, title: "Nova", art: "http://art.example/nova.png", mime: "audio/mpeg"}
	// Arm the fault only for the resume: the clip has played by then.
	s.announceSetVolumeFn = func(ctx context.Context, v int) error {
		if v == 35 {
			b.mu.Lock()
			b.soapErr = map[string]string{"Play": "Action request came in wrong state"}
			b.mu.Unlock()
		}
		return b.setVolume(ctx, v)
	}
	s.runAnnouncement(t.Context(), []byte("clip"), "audio/mpeg", "Hallo", 20, 0)

	want := "stop," + clipEvents + ",stop,setvolume:35," +
		"seturi:" + radio + ",fault:Play,stop,seturi:,seturi:" + radio + ",play"
	if got := b.seen(); got != want {
		t.Errorf("speaker saw\n  %q\nwant\n  %q", got, want)
	}
}

const spotifyKeyStream = "http://127.0.0.1:8888/spotify/stream-4.ogg"

func spotifyKeyPlaying() nowPlayingSnapshot {
	return nowPlayingSnapshot{Source: "UPNP", Location: spotifyKeyStream, ItemName: "Morning Mix", PlayStatus: "PLAY_STATE"}
}

// Spotify through STR's engine comes back after two announcements in a row
// (#2389). The speaker names the resumed stream only a moment after the Play,
// and the second announcement starts right after the first: it must not find
// the finished clip and take that for "nothing was playing".
func TestAnnounceTwiceInARowKeepsSpotify(t *testing.T) {
	t.Parallel()
	b := &announceBox{volume: 35, startLag: 3, np: spotifyKeyPlaying()}
	s := newAnnounceServer(t, b)
	s.announceTiming.verifyWait = 10 * time.Second // ends as soon as it plays
	s.runAnnouncement(t.Context(), []byte("clip"), "audio/mpeg", "One", 20, 0)
	s.runAnnouncement(t.Context(), []byte("clip"), "audio/mpeg", "Two", 20, 0)

	if got := strings.Count(b.seen(), "seturi:"+spotifyKeyStream+",play"); got != 2 {
		t.Errorf("Spotify was resumed %d times after two announcements, want 2 (%s)", got, b.seen())
	}
	if np := b.now(t.Context()); np.Location != spotifyKeyStream || np.PlayStatus != "PLAY_STATE" {
		t.Errorf("speaker ended on %+v, want Spotify playing", np)
	}
}

// A stream the speaker takes and drops again is pushed once more, like a
// native station, not reported as resumed while the speaker is silent.
func TestAnnouncePushesAStreamThatFellOffAgain(t *testing.T) {
	t.Parallel()
	b := &announceBox{volume: 35, pushDrops: 1, np: spotifyKeyPlaying()}
	s := newAnnounceServer(t, b)
	s.announceTiming.verifyWait = 10 * time.Second
	s.runAnnouncement(t.Context(), []byte("clip"), "audio/mpeg", "Hallo", 20, 0)

	push := "seturi:" + spotifyKeyStream + ",play"
	if got, want := b.seen(), push+",dropped,"+push; !strings.HasSuffix(got, want) {
		t.Errorf("speaker saw %q, want it to end with %q", got, want)
	}
}

// Stop or Pause pressed while the announcement speaks means silence: the
// music from before the announcement stays off, the volume still goes back.
func TestAnnounceStoppedByTheListenerBringsNothingBack(t *testing.T) {
	t.Parallel()
	b := &announceBox{volume: 35, np: spotifyKeyPlaying()}
	s := newAnnounceServer(t, b)
	s.announceSetVolumeFn = func(ctx context.Context, v int) error {
		if v == 20 {
			// Windows' clock moves in steps, so without the pause the stop can
			// carry the very time the announcement began at.
			time.Sleep(20 * time.Millisecond)
			s.NoteExplicitStop() // what POST /api/stop and /api/pause record
		}
		return b.setVolume(ctx, v)
	}
	s.runAnnouncement(t.Context(), []byte("clip"), "audio/mpeg", "Hallo", 20, 0)

	if got := b.seen(); !strings.HasSuffix(got, ",stop,setvolume:35") {
		t.Errorf("speaker saw %q, want nothing after the volume restore", got)
	}
}

// A now_playing read that fails says nothing about the speaker. It must not
// read as standby: the power toggle after the clip then switched a playing
// speaker off (#2389). A short failure is read again and the music comes back.
func TestAnnounceReadsTheSpeakerAgainWhenAReadFails(t *testing.T) {
	t.Parallel()
	b := &announceBox{volume: 35, failReads: 2, np: spotifyKeyPlaying()}
	s := newAnnounceServer(t, b)
	s.runAnnouncement(t.Context(), []byte("clip"), "audio/mpeg", "Hallo", 20, 0)

	if b.powers != 0 {
		t.Errorf("%d power toggles for a speaker that was playing", b.powers)
	}
	if got, want := b.seen(), ",setvolume:35,seturi:"+spotifyKeyStream+",play"; !strings.HasSuffix(got, want) {
		t.Errorf("speaker saw %q, want it to end with %q", got, want)
	}
}

// A speaker that cannot be read at all: the clip plays, the volume goes back,
// and the power toggle is never sent.
func TestAnnounceNeverPowersASpeakerItCannotRead(t *testing.T) {
	t.Parallel()
	b := &announceBox{volume: 35, failReads: -1, np: spotifyKeyPlaying()}
	s := newAnnounceServer(t, b)
	s.runAnnouncement(t.Context(), []byte("clip"), "audio/mpeg", "Hallo", 20, 0)

	if b.powers != 0 {
		t.Errorf("%d power toggles for a speaker whose state is unknown", b.powers)
	}
	if got := b.seen(); !strings.Contains(got, clipEvents) || !strings.HasSuffix(got, ",setvolume:35") {
		t.Errorf("speaker saw %q, want the clip and then the volume back", got)
	}
}

// A volume that cannot be read cannot be put back, so it is not changed.
func TestAnnounceLeavesAVolumeItCannotReadAlone(t *testing.T) {
	t.Parallel()
	b := &announceBox{volume: 35, volUnreadable: true, np: spotifyKeyPlaying()}
	s := newAnnounceServer(t, b)
	s.runAnnouncement(t.Context(), []byte("clip"), "audio/mpeg", "Hallo", 20, 0)

	if got := b.seen(); strings.Contains(got, "setvolume") {
		t.Errorf("speaker saw %q, want no volume write", got)
	}
}

// What somebody starts while the clip speaks wins over the resume: the speaker
// gets its volume back and nothing else, no stop and no old stream. A key frame
// that is only the echo of STR's own selection, or a key that plays nothing (a
// webhook key), is no such play.
func TestAnnounceLeavesANewerPlayAlone(t *testing.T) {
	t.Parallel()
	key := func(s *Server) { s.NoteKeyPress(3); s.NoteUserPlay() }
	cases := []struct {
		name     string
		during   func(*Server)
		echo     bool
		switchTo *nowPlayingSnapshot
		resumes  bool
	}{
		{name: "preset key", during: key},
		{name: "play from the app", during: (*Server).noteRequestedPlay},
		{name: "Spotify app takes the speaker", during: func(s *Server) { s.NoteSpotifyAppPlay("http://127.0.0.1:8888/spotify/stream.ogg") }},
		{name: "AUX picked on the speaker", switchTo: &nowPlayingSnapshot{Source: "AUX"}},
		{name: "another stream on the speaker", switchTo: &nowPlayingSnapshot{Source: "UPNP", Location: "http://127.0.0.1:8888/stream/3", PlayStatus: "PLAY_STATE"}},
		{name: "echo of STR's own selection", during: key, echo: true, resumes: true},
		{name: "webhook key", during: func(s *Server) { s.NoteKeyPress(3) }, resumes: true},
		{name: "the clip ends in INVALID_SOURCE", switchTo: &nowPlayingSnapshot{Source: "INVALID_SOURCE"}, resumes: true},
		{name: "nobody does anything", resumes: true},
	}
	for _, c := range cases {
		b := &announceBox{volume: 35, clipHangs: true, switchTo: c.switchTo, np: spotifyKeyPlaying()}
		s := newAnnounceServer(t, b)
		s.ownSelectionFn = func(int) bool { return c.echo }
		s.announceSetVolumeFn = func(ctx context.Context, v int) error {
			if v == 20 && c.during != nil {
				// Windows' clock moves in steps, so without the pause the play
				// can carry the very time the announcement began at.
				time.Sleep(20 * time.Millisecond)
				c.during(s)
			}
			return b.setVolume(ctx, v)
		}
		s.announceTiming.unknownWait = 300 * time.Millisecond
		s.runAnnouncement(t.Context(), []byte("clip"), "audio/mpeg", "Hallo", 20, 0)

		want := clipEvents + ",setvolume:35"
		if c.resumes {
			want = clipEvents + ",stop,setvolume:35,seturi:" + spotifyKeyStream + ",play"
		}
		if got := b.seen(); !strings.HasSuffix(got, want) {
			t.Errorf("%s: speaker saw %q, want it to end with %q", c.name, got, want)
		}
	}
}

// A speaker woken for the announcement resumes its last station by itself, and
// its firmware reports that exactly like a key press. Only a play asked for
// from outside the speaker keeps it from going back to standby.
func TestAnnounceTellsAWakeFromAKeyPress(t *testing.T) {
	t.Parallel()
	b := &announceBox{}
	s := newAnnounceServer(t, b)
	s.ownSelectionFn = func(int) bool { return false }
	run := announceRun{began: time.Now().Add(-time.Second)}
	s.NoteKeyPress(3)
	s.NoteUserPlay()
	if why := s.newerPlayDuringAnnounce(run, true); why != "" {
		t.Errorf("the firmware's own start on a woken speaker counts as a newer play: %s", why)
	}
	s.noteRequestedPlay()
	if s.newerPlayDuringAnnounce(run, true) == "" {
		t.Error("a play from the app on a woken speaker does not count")
	}
}

// A speaker switched off while the clip speaks stays off: its volume goes back
// (a volume write does not wake it), nothing is resumed and no power toggle is
// sent. A single standby read in between is no switch-off.
func TestAnnounceLeavesASpeakerSwitchedOffDuringTheClipOff(t *testing.T) {
	t.Parallel()
	b := &announceBox{volume: 35, clipHangs: true, np: spotifyKeyPlaying(), switchTo: &nowPlayingSnapshot{Source: "STANDBY"}}
	s := newAnnounceServer(t, b)
	s.announceTiming.unknownWait = 300 * time.Millisecond
	s.runAnnouncement(t.Context(), []byte("clip"), "audio/mpeg", "Hallo", 20, 0)

	if got := b.seen(); !strings.HasSuffix(got, clipEvents+",setvolume:35") {
		t.Errorf("speaker saw %q, want only the volume back after the clip", got)
	}
	if b.powers != 0 {
		t.Errorf("%d power toggles for a speaker somebody switched off", b.powers)
	}
	if got := s.rememberedAwakeLevel(); got != 35 {
		t.Errorf("the next wake would come back at %d, want the 35 from before the clip", got)
	}

	reads := 0
	s.boxNowReadFn = func(context.Context) (*boxapi.NowPlaying, error) {
		reads++
		if reads == 1 {
			return scriptSnapshot(nowPlayingSnapshot{Source: "STANDBY"})
		}
		return scriptSnapshot(spotifyKeyPlaying())
	}
	if s.switchedOffNow(t.Context()) {
		t.Error("one standby read counts as switched off")
	}
}

// Only a source that was playing is resumed: a paused or stopped one stays as
// it was, and a source STR cannot bring back (AirPlay) is left alone.
// The volume goes back in every case.
func TestAnnounceResumesOnlyWhatWasPlaying(t *testing.T) {
	t.Parallel()
	cases := []nowPlayingSnapshot{
		{Source: "UPNP", Location: "http://stream.example/a.mp3", PlayStatus: "STOP_STATE"},
		{Source: "UPNP", Location: "http://stream.example/a.mp3", PlayStatus: "PAUSE_STATE"},
		{Source: nativeRadioSource, Location: nativeStationLocation(), PlayStatus: "STOP_STATE"},
		{Source: "BLUETOOTH", Location: "", PlayStatus: "PAUSE_STATE"},
		{Source: "AIRPLAY", Location: "", PlayStatus: "PLAY_STATE"},
	}
	for _, prev := range cases {
		b := &announceBox{volume: 35, np: prev}
		s := newAnnounceServer(t, b)
		s.runAnnouncement(t.Context(), []byte("clip"), "audio/mpeg", "Hallo", 20, 0)
		got := b.seen()
		if !strings.HasSuffix(got, "play,stop,setvolume:35") {
			t.Errorf("%s/%s: speaker saw %q, want it to end with the clip, a stop and the volume restore", prev.Source, prev.PlayStatus, got)
		}
		if strings.Contains(got, "select:") || strings.Count(got, "seturi:") != 1 {
			t.Errorf("%s/%s: speaker saw %q, want no resume", prev.Source, prev.PlayStatus, got)
		}
	}
}

// The interrupted input comes back (#2389): a socket with the switch alone, and
// on the socket that played; Bluetooth with the PLAY key when the phone stayed
// paused, without it when the phone already plays on.
func TestAnnounceSwitchesBackToTheInput(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name         string
		prev         nowPlayingSnapshot
		phonePlaysOn bool
		want         string
	}{
		{"bluetooth, phone paused", nowPlayingSnapshot{Source: "BLUETOOTH", PlayStatus: "PLAY_STATE"}, false,
			`select:<ContentItem source="BLUETOOTH"></ContentItem>,playkey`},
		{"bluetooth, phone plays on", nowPlayingSnapshot{Source: "BLUETOOTH", PlayStatus: "PLAY_STATE"}, true,
			`select:<ContentItem source="BLUETOOTH"></ContentItem>`},
		{"second aux socket", nowPlayingSnapshot{Source: "AUX", Account: "AUX2", PlayStatus: "PLAY_STATE"}, false,
			`select:<ContentItem source="AUX" sourceAccount="AUX2"></ContentItem>`},
		{"a socket the speaker does not list", nowPlayingSnapshot{Source: "PRODUCT", Account: "TV", PlayStatus: "PLAY_STATE"}, false,
			"setvolume:35"},
	}
	for _, c := range cases {
		b := &announceBox{volume: 35, np: c.prev, phonePlaysOn: c.phonePlaysOn, phoneStartsAt: 1}
		s := newAnnounceServer(t, b)
		s.boxSettingsFn = func(context.Context) (boxapi.Settings, error) {
			return boxapi.Settings{Sources: []boxapi.Source{
				{Source: "BLUETOOTH"}, {Source: "AUX", SourceAccount: "AUX1"}, {Source: "AUX", SourceAccount: "AUX2"},
			}}, nil
		}
		s.runAnnouncement(t.Context(), []byte("clip"), "audio/mpeg", "Hallo", 20, 0)
		if got := b.seen(); !strings.HasSuffix(got, ","+c.want) {
			t.Errorf("%s: speaker saw %q, want it to end with %q", c.name, got, c.want)
		}
	}
}

// A phone that misses the first PLAY press is asked again (#2389), at most
// bluetoothPlayPresses times, and never once the speaker is on another source.
func TestAnnounceAsksThePhoneAgain(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name               string
		startsAt, leavesAt int
		want               int
	}{
		{"plays at the third press", 3, 0, 3},
		{"never plays", 0, 0, bluetoothPlayPresses},
		{"somebody switched the speaker away", 0, 2, 2},
	}
	for _, c := range cases {
		b := &announceBox{volume: 35, np: nowPlayingSnapshot{Source: bluetoothSource, PlayStatus: "PLAY_STATE"},
			phoneStartsAt: c.startsAt, leavesAt: c.leavesAt}
		s := newAnnounceServer(t, b)
		s.boxSettingsFn = func(context.Context) (boxapi.Settings, error) {
			return boxapi.Settings{Sources: []boxapi.Source{{Source: bluetoothSource}}}, nil
		}
		s.runAnnouncement(t.Context(), []byte("clip"), "audio/mpeg", "Hallo", 20, 0)
		if got := strings.Count(b.seen(), "playkey"); got != c.want {
			t.Errorf("%s: %d PLAY presses, want %d (%s)", c.name, got, c.want, b.seen())
		}
	}
}

// A phone whose stream is starting gets no further PLAY press while the speaker
// buffers (#2389). A start that falls back to a pause, or that never gets past
// buffering, is asked again.
func TestAnnounceLeavesAStartingPhoneAlone(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name        string
		buffers     time.Duration
		afterBuffer string
		bufferWait  time.Duration
		want        int
	}{
		{"buffers longer than one look", 250 * time.Millisecond, "", 5 * time.Second, 2},
		{"falls back to a pause", 100 * time.Millisecond, "PAUSE_STATE", 5 * time.Second, bluetoothPlayPresses},
		{"never gets past buffering", time.Hour, "", 200 * time.Millisecond, bluetoothPlayPresses},
	}
	for _, c := range cases {
		b := &announceBox{volume: 35, np: nowPlayingSnapshot{Source: bluetoothSource, PlayStatus: "PLAY_STATE"},
			phoneStartsAt: 2, phoneBuffers: c.buffers, afterBuffer: c.afterBuffer}
		s := newAnnounceServer(t, b)
		s.announceTiming.bufferWait = c.bufferWait
		s.boxSettingsFn = func(context.Context) (boxapi.Settings, error) {
			return boxapi.Settings{Sources: []boxapi.Source{{Source: bluetoothSource}}}, nil
		}
		s.runAnnouncement(t.Context(), []byte("clip"), "audio/mpeg", "Hallo", 20, 0)
		if got := strings.Count(b.seen(), "playkey"); got != c.want {
			t.Errorf("%s: %d PLAY presses, want %d (%s)", c.name, got, c.want, b.seen())
		}
	}
}

// bufferingPhone is a speaker whose phone starts at the first PLAY press and
// then buffers for good.
func bufferingPhone(t *testing.T) (*announceBox, *Server) {
	t.Helper()
	b := &announceBox{volume: 35, np: nowPlayingSnapshot{Source: bluetoothSource, PlayStatus: "PLAY_STATE"},
		phoneStartsAt: 1, phoneBuffers: time.Hour}
	s := newAnnounceServer(t, b)
	s.boxSettingsFn = func(context.Context) (boxapi.Settings, error) {
		return boxapi.Settings{Sources: []boxapi.Source{{Source: bluetoothSource}}}, nil
	}
	return b, s
}

// The wait for a phone ends as soon as somebody asks for something else: a play
// waits behind the announcement's lock (#2389), a stop must not be undone by
// the next PLAY press. The plays come in through their real handlers, which
// have to say so before they wait for that lock.
func TestAnnouncePhoneWaitGivesWay(t *testing.T) {
	t.Parallel()
	cases := map[string]func(*Server){
		"stop or pause": (*Server).NoteExplicitStop,
		"preset key":    func(s *Server) { s.NoteKeyPress(3); s.NoteUserPlay() },
		"station from the app": func(s *Server) {
			s.handlePlay(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/api/play",
				strings.NewReader(`{"url":"http://stream.example/nova.mp3","title":"Nova"}`)))
		},
		"spotify over the api": func(s *Server) {
			s.startSpotifyForAPI(context.Background(), "spotify:album:x", "x", "", false, false)
		},
	}
	for name, ask := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b, s := bufferingPhone(t)
			s.ownSelectionFn = func(int) bool { return false }
			s.boxCmdMu.Lock() // as startAnnouncement does
			done := make(chan struct{})
			go func() {
				defer close(done)
				s.runAnnouncement(t.Context(), []byte("clip"), "audio/mpeg", "Hallo", 0, 0)
			}()
			for i := 0; i < 2000 && !strings.Contains(b.seen(), "playkey"); i++ {
				time.Sleep(time.Millisecond)
			}
			asked := make(chan struct{})
			go func() { defer close(asked); ask(s) }() // its play then runs or is refused, either is fine
			select {
			case <-done:
			case <-time.After(2 * time.Second):
				t.Error("the announcement still waits for the phone")
			}
			if got := strings.Count(b.seen(), "playkey"); got != 1 {
				t.Errorf("%d PLAY presses, want 1 (%s)", got, b.seen())
			}
			s.boxCmdMu.Unlock()
			<-asked
			<-done
		})
	}
}

// What somebody asks for while the speaker is switched back to Bluetooth counts
// like during the wait (#2389): no PLAY press follows it. Without anything, one
// does, so neither the select nor STR's own stop passes for a person.
func TestAnnouncePhoneWaitSeesWhatCameDuringTheSelect(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		ask  func(*Server)
		want int
	}{
		{"nothing", func(*Server) {}, 1},
		{"pause", (*Server).NoteExplicitStop, 0},
		{"play", (*Server).notePlayWaiting, 0},
	}
	for _, c := range cases {
		b, s := bufferingPhone(t)
		s.announceTiming.phoneWait = 200 * time.Millisecond
		s.selectFn = func(ctx context.Context, body string) error {
			c.ask(s)
			time.Sleep(20 * time.Millisecond) // past the clock's step on Windows
			return b.selectItem(ctx, body)
		}
		s.runAnnouncement(t.Context(), []byte("clip"), "audio/mpeg", "Hallo", 0, 0)
		if got := strings.Count(b.seen(), "playkey"); got != c.want {
			t.Errorf("%s: %d PLAY presses, want %d (%s)", c.name, got, c.want, b.seen())
		}
	}
}

// A play that arrives during the clip and is refused once its turn comes is no
// newer play: the radio comes back.
func TestAnnounceRefusedPlayDuringTheClipBringsTheRadioBack(t *testing.T) {
	t.Parallel()
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close() // a music server that is off
	cases := map[string]func(*Server) int{
		"library file, its server is off": func(s *Server) int {
			w := httptest.NewRecorder()
			s.handlePlay(w, httptest.NewRequest(http.MethodPost, "/api/play",
				strings.NewReader(`{"url":"`+gone.URL+`/a.mp3","title":"a","mime":"audio/mpeg"}`)))
			return w.Code
		},
		"spotify without a login": func(s *Server) int {
			if ref := s.startSpotifyForAPI(context.Background(), "spotify:album:x", "x", "", false, false); ref != nil {
				return ref.Status
			}
			return http.StatusOK
		},
	}
	for name, ask := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			radio := "http://stream.example/nova.mp3"
			b := &announceBox{volume: 35, np: nowPlayingSnapshot{Source: "UPNP", Location: radio, PlayStatus: "PLAY_STATE"}, clipHangs: true}
			s := newAnnounceServer(t, b)
			s.announceTiming.unknownWait = 300 * time.Millisecond
			s.boxCmdMu.Lock() // as startAnnouncement does
			code := make(chan int, 1)
			began := time.Now()
			go func() {
				for !strings.Contains(b.seen(), "announce/audio") {
					time.Sleep(time.Millisecond)
				}
				code <- ask(s)
			}()
			s.runAnnouncement(t.Context(), []byte("clip"), "audio/mpeg", "Hallo", 0, 0)
			if got := b.seen(); !strings.HasSuffix(got, "seturi:"+radio+",play") {
				t.Errorf("speaker saw %q, want the radio back", got)
			}
			if !s.playWaitingSince(began) {
				t.Error("the play did not arrive during the announcement, the test proves nothing")
			}
			s.boxCmdMu.Unlock()
			if c := <-code; c < 400 {
				t.Errorf("the play was answered %d, the test needs a refused one", c)
			}
		})
	}
}

// Without anybody asking, the wait for a phone that never plays is bounded as a
// whole, and on a real speaker below what the app waits for a play.
func TestAnnouncePhoneWaitIsBounded(t *testing.T) {
	t.Parallel()
	const appPlayTimeout = 20 * time.Second // playCallTimeout in desktop-app
	if p := productionAnnounceTiming; p.leaveWait+p.phoneWait >= appPlayTimeout {
		t.Errorf("clip release %v and phone wait %v reach the app's %v", p.leaveWait, p.phoneWait, appPlayTimeout)
	}
	b, s := bufferingPhone(t)
	// Wide enough that a busy machine cannot end the wait before its first
	// read of the speaker, and far below bufferWait, which must not be what
	// ends it.
	s.announceTiming.leaveWait = 500 * time.Millisecond
	s.announceTiming.phoneWait = 2 * time.Second
	s.announceTiming.bufferWait = time.Minute
	began := time.Now()
	s.runAnnouncement(t.Context(), []byte("clip"), "audio/mpeg", "Hallo", 0, 0)
	if d := time.Since(began); d > 30*time.Second {
		t.Errorf("the announcement took %v", d)
	}
	if got := strings.Count(b.seen(), "playkey"); got != 1 {
		t.Errorf("%d PLAY presses, want 1 (%s)", got, b.seen())
	}
}

// Without a volume in the request nothing touches the volume at all.
func TestAnnounceWithoutVolumeLeavesTheVolumeAlone(t *testing.T) {
	t.Parallel()
	radio := "http://stream.example/nova.mp3"
	b := &announceBox{volume: 35, np: nowPlayingSnapshot{Source: "UPNP", Location: radio, PlayStatus: "PLAY_STATE"}}
	s := newAnnounceServer(t, b)
	s.runAnnouncement(t.Context(), []byte("clip"), "audio/mpeg", "Hallo", 0, 0)
	if got := b.seen(); strings.Contains(got, "setvolume") {
		t.Errorf("speaker saw %q, want no volume write", got)
	}
}

// A clip the speaker refuses puts the volume back and the previous stream on.
func TestAnnounceUndoesAClipThatDidNotStart(t *testing.T) {
	t.Parallel()
	radio := "http://stream.example/nova.mp3"
	b := &announceBox{volume: 35, np: nowPlayingSnapshot{Source: "UPNP", Location: radio, PlayStatus: "PLAY_STATE"},
		soapErr: map[string]string{"SetAVTransportURI": "Transition not available"}}
	s := newAnnounceServer(t, b)
	s.runAnnouncement(t.Context(), []byte("clip"), "audio/mpeg", "Hallo", 20, 0)
	got := b.seen()
	if strings.Contains(got, "setvolume:20") {
		t.Errorf("speaker saw %q, the announcement volume was set for a clip that never started", got)
	}
	if !strings.HasSuffix(got, "seturi:"+radio+",play") {
		t.Errorf("speaker saw %q, want the previous stream back", got)
	}
}

func TestChunkText(t *testing.T) {
	t.Parallel()
	if got := chunkText("   ", 10); got != nil {
		t.Errorf("blank text = %q, want nil", got)
	}
	if got := chunkText(" kurz ", 10); len(got) != 1 || got[0] != "kurz" {
		t.Errorf("short text = %q, want [kurz]", got)
	}
	got := chunkText("eins zwei drei vier fuenf", 10)
	want := []string{"eins zwei", "drei vier", "fuenf"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("chunks = %q, want %q", got, want)
	}
	for _, c := range chunkText("ab "+strings.Repeat("x", 25)+" cd", 10) {
		if len(c) > 10 {
			t.Errorf("chunk %q is longer than the limit", c)
		}
	}
	if got := chunkText("ab "+strings.Repeat("x", 25)+" cd", 10); strings.ReplaceAll(strings.Join(got, ""), " ", "") != "ab"+strings.Repeat("x", 25)+"cd" {
		t.Errorf("hard-cut chunks %q lost text", got)
	}
}

func TestMP3DurationSec(t *testing.T) {
	t.Parallel()
	// MPEG-1 Layer III, 128 kbit/s: 16000 bytes per second.
	clip := make([]byte, 32000)
	copy(clip[10:], []byte{0xFF, 0xFB, 0x90, 0x64})
	if got := mp3DurationSec(clip); got < 1.99 || got > 2.01 {
		t.Errorf("MPEG-1 128k: %.3f s, want 2", got)
	}
	// MPEG-2 Layer III, 32 kbit/s (Google TTS): 4000 bytes per second.
	clip = make([]byte, 12000)
	copy(clip, []byte{0xFF, 0xF3, 0x40, 0xC4})
	if got := mp3DurationSec(clip); got < 2.99 || got > 3.01 {
		t.Errorf("MPEG-2 32k: %.3f s, want 3", got)
	}
	if got := mp3DurationSec([]byte("not audio at all")); got != 0 {
		t.Errorf("garbage: %.3f s, want 0", got)
	}
	if got := mp3DurationSec(nil); got != 0 {
		t.Errorf("empty: %.3f s, want 0", got)
	}
}

// The title an announcement is played under is cut between characters: a
// Czech or German text must not end in half a letter (#1982).
func TestAnnounceTitleIsCutBetweenCharacters(t *testing.T) {
	for _, text := range []string{
		"Dinner is ready",
		strings.Repeat("ž", 40),
		strings.Repeat("a", 63) + "ž and more",
		strings.Repeat("a", 61) + "€ and more",
		"Příliš žluťoučký kůň úpěl ďábelské ódy, příliš žluťoučký kůň úpěl",
	} {
		got := announceTitle(text)
		if len(got) > announceTitleMax || !utf8.ValidString(got) || !strings.HasPrefix(text, got) {
			t.Errorf("announceTitle(%q) = %q (%d bytes)", text, got, len(got))
		}
		if len(text) <= announceTitleMax && got != text {
			t.Errorf("a short text was changed: %q -> %q", text, got)
		}
	}
}
