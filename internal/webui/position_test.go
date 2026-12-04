package webui

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Issue #2253: the playing time the apps show. For STR's Spotify the
// speaker's RelTime is the time since it attached the stream, and for a phone
// over Bluetooth there is no position at all, yet both were shown as a
// running clock.

func getPosition(t *testing.T, s *Server) positionReply {
	t.Helper()
	w := httptest.NewRecorder()
	s.handlePosition(w, httptest.NewRequest(http.MethodGet, "/api/position", nil))
	var out positionReply
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("position answer %q: %v", w.Body.String(), err)
	}
	return out
}

// positionAsked counts the speaker's GetPositionInfo queries.
func positionAsked(b *pausedFileBox) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := 0
	for _, a := range b.actions {
		if a == "GetPositionInfo" {
			n++
		}
	}
	return n
}

const spotifyNowPlaying = `<nowPlaying source="UPNP"><ContentItem source="UPNP" location="http://192.0.2.1:8888/spotify/stream.ogg"><itemName>Song</itemName></ContentItem><playStatus>PLAY_STATE</playStatus></nowPlaying>`

func TestPositionForSTRSpotifyIsTheEnginesSongPosition(t *testing.T) {
	t.Parallel()
	s, box := newPausedFileServer(t, "PLAYING")
	s.cacheStatusBody([]byte(spotifyNowPlaying))
	s.spotifyTrackClock = func(context.Context) (time.Duration, time.Duration, bool) {
		return 85 * time.Second, 236400 * time.Millisecond, true
	}
	out := getPosition(t, s)
	want := positionReply{OK: true, PositionSec: 85, DurationSec: 236, Clock: clockSpotify}
	if out != want {
		t.Fatalf("Spotify answered %+v, want %+v", out, want)
	}
	if n := positionAsked(box); n != 0 {
		t.Errorf("the speaker's RelTime was asked %d times for Spotify; it is the time since the stream attached", n)
	}
}

// An engine that cannot say gives no reading, never the speaker's RelTime
// (15 s here, the time since the box attached the stream).
func TestPositionForSTRSpotifyWithoutTheEngineIsNoReading(t *testing.T) {
	t.Parallel()
	for name, clock := range map[string]func(context.Context) (time.Duration, time.Duration, bool){
		"engine not wired": nil,
		"engine cannot say": func(context.Context) (time.Duration, time.Duration, bool) {
			return 0, 0, false
		},
	} {
		s, _ := newPausedFileServer(t, "PLAYING")
		s.cacheStatusBody([]byte(spotifyNowPlaying))
		s.spotifyTrackClock = clock
		out := getPosition(t, s)
		if out.OK || out.PositionSec != 0 || out.Clock != clockSpotify || out.Seekable {
			t.Errorf("%s: answered %+v, want no reading from the Spotify clock", name, out)
		}
	}
}

// Bluetooth, AUX, AirPlay and a TV input have no position: the answer says
// "none" so the clients hide the time instead of counting one up.
func TestPositionForSourcesWithoutAClockIsNone(t *testing.T) {
	t.Parallel()
	for _, src := range []string{"BLUETOOTH", "AUX", "AIRPLAY", "PRODUCT"} {
		s, box := newPausedFileServer(t, "PLAYING")
		s.cacheStatusBody([]byte(`<nowPlaying source="` + src + `"><ContentItem source="` + src + `"><itemName>Phone</itemName></ContentItem><playStatus>PLAY_STATE</playStatus></nowPlaying>`))
		out := getPosition(t, s)
		if want := (positionReply{Clock: clockNone}); out != want {
			t.Errorf("%s answered %+v, want %+v", src, out, want)
		}
		if n := positionAsked(box); n != 0 {
			t.Errorf("%s: the speaker's RelTime was asked %d times", src, n)
		}
	}
}

// A RelTime the firmware has no value for is no position, and neither is a
// zero while the speaker plays a source of its own.
func TestPositionWithoutARelTimeIsNone(t *testing.T) {
	t.Parallel()
	s, box := newPausedFileServer(t, "PLAYING")
	box.rel = "NOT_IMPLEMENTED"
	if out := getPosition(t, s); out.OK || out.Clock != clockNone {
		t.Fatalf("NOT_IMPLEMENTED answered %+v, want none", out)
	}

	s, box = newPausedFileServer(t, "PLAYING")
	box.rel = "0:00:00"
	s.cacheStatusBody([]byte(`<nowPlaying source="STORED_MUSIC"><playStatus>PLAY_STATE</playStatus></nowPlaying>`))
	if out := getPosition(t, s); out.OK || out.Clock != clockNone {
		t.Fatalf("a zero on the speaker's own source answered %+v, want none", out)
	}
	// The same zero on a UPnP stream is its start.
	s.cacheStatusBody([]byte(`<nowPlaying source="UPNP"><playStatus>PLAY_STATE</playStatus></nowPlaying>`))
	if out := getPosition(t, s); !out.OK || out.PositionSec != 0 || out.DurationSec != 240 || out.Clock != clockSpeaker {
		t.Fatalf("a UPnP stream at its start answered %+v, want a reading at 0", out)
	}
}

// The speaker's own Spotify entry (or a music service it plays itself) is
// not on its AVTransport, whose RelTime is then a zero or the last UPnP
// stream's. Its now_playing names the track's position and length (the #950
// capture), and that is the clock. A radio station's zero length there falls
// through to the rules above.
func TestPositionForTheSpeakersOwnSourceIsItsNowPlayingTime(t *testing.T) {
	t.Parallel()
	s, box := newPausedFileServer(t, "PLAYING")
	box.rel = "0:07:43" // a stale UPnP stream's clock
	s.cacheStatusBody([]byte(`<nowPlaying source="SPOTIFY" sourceAccount="SpotifyConnectUserName"><ContentItem source="SPOTIFY" location="/playback/container/x" sourceAccount="SpotifyConnectUserName"><itemName>Mix</itemName></ContentItem><track>Song</track><time total="236">25</time><playStatus>PLAY_STATE</playStatus></nowPlaying>`))
	if want, out := (positionReply{OK: true, PositionSec: 25, DurationSec: 236, Clock: clockSpeaker}), getPosition(t, s); out != want {
		t.Fatalf("the speaker's own Spotify answered %+v, want %+v", out, want)
	}
	if n := positionAsked(box); n != 0 {
		t.Errorf("the AVTransport was asked %d times for a source it does not play", n)
	}

	s, box = newPausedFileServer(t, "PLAYING")
	box.rel = "0:00:00"
	s.cacheStatusBody([]byte(`<nowPlaying source="TUNEIN"><ContentItem source="TUNEIN" location="/v1/playback/station/s1"><itemName>Station</itemName></ContentItem><time total="0">40</time><playStatus>PLAY_STATE</playStatus></nowPlaying>`))
	if out := getPosition(t, s); out.OK || out.Clock != clockNone {
		t.Fatalf("a radio station with no length answered %+v, want none", out)
	}
}

// Radio and library files STR pushes keep the speaker's clock.
func TestPositionForAUPnPStreamIsTheSpeakersClock(t *testing.T) {
	t.Parallel()
	s, _ := newPausedFileServer(t, "PLAYING")
	s.cacheStatusBody([]byte(`<nowPlaying source="UPNP"><ContentItem source="UPNP" location="http://192.0.2.1:8888/stream/raw?u=x"/><playStatus>PLAY_STATE</playStatus></nowPlaying>`))
	out := getPosition(t, s)
	if want := (positionReply{OK: true, PositionSec: 15, DurationSec: 240, Clock: clockSpeaker}); out != want {
		t.Fatalf("a UPnP stream answered %+v, want %+v", out, want)
	}
	// A speaker whose now_playing cannot be read is asked as before.
	s, _ = newPausedFileServer(t, "PLAYING")
	if out := getPosition(t, s); !out.OK || out.PositionSec != 15 || out.Clock != clockSpeaker {
		t.Fatalf("unknown source answered %+v, want the speaker's clock", out)
	}
}

// The phone page (it ships with the agent) shows a time only once a reading
// arrived for the track, so a "none" answer leaves it hidden, and it follows
// a jump back on the Spotify clock.
func TestPhoneRemoteShowsOnlyAReadClock(t *testing.T) {
	t.Parallel()
	poll := phoneFn(t, "async function pollProg()")
	for _, want := range []string{
		"if (!j.ok) return;",
		"var jumpedBack = j.clock === 'spotify' && j.positionSec + 5 < drifted;",
		"&& !jumpedBack) return;",
	} {
		if !strings.Contains(poll, want) {
			t.Errorf("pollProg lost %q", want)
		}
	}
	render := phoneFn(t, "function renderProg()")
	if !strings.Contains(render, "if (!tp.playing || tp.at === 0) { wrap.style.display = 'none'; return; }") {
		t.Error("renderProg no longer hides the time until a reading arrived")
	}
	if !strings.Contains(indexHTML, "if (key !== tp.key) { tp.key = key; tp.sec = 0; tp.dur = 0; tp.at = 0;") {
		t.Error("a track change no longer drops the clock until the next reading")
	}
}
