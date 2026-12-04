package webui

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// #2253: a SoundTouch 30 playing Spotify from the Spotify app was paused from
// an STR remote and resumed in STR, and the Spotify app resumed at the same
// moment. The resume check's last read caught the speaker mid-handover and its
// repair pushed the play on record, a radio station restored from NAND days
// earlier, over Spotify. These tests replay that and its neighbours.

const (
	testSpotifyBoxURL = "http://127.0.0.1:8888/spotify/stream.ogg"
	testStationBoxURL = "http://127.0.0.1:8888/stream/raw?u=https%3A%2F%2Fradio.example%2Flive.m3u8"
)

// recordStation puts an old radio station on record the way the agent restores
// it from NAND at start-up.
func recordStation(s *Server) {
	s.play.restore(&lastPlayInfo{boxURL: testStationBoxURL, title: "Station One", mime: "audio/mpeg",
		ts: time.Now().Add(-500 * time.Hour)}, 0, time.Time{})
}

// readsByCount answers each now_playing read from pick(n), n counting from 1,
// so a test does not depend on how many reads fit into a sleep-based window.
func readsByCount(s *Server, pick func(n int) nowPlayingSnapshot) {
	var n atomic.Int32
	s.resumeReadNowPlayingFn = func(context.Context, string) nowPlayingSnapshot {
		return pick(int(n.Add(1)))
	}
}

func expectNoRepair(t *testing.T, repaired chan struct{}, why string) {
	t.Helper()
	select {
	case <-repaired:
		t.Fatal(why)
	case <-time.After(400 * time.Millisecond):
	}
}

func expectRepair(t *testing.T, repaired chan struct{}, why string) {
	t.Helper()
	select {
	case <-repaired:
	case <-time.After(3 * time.Second):
		t.Fatal(why)
	}
}

// The reported sequence end to end: Spotify was paused, the record holds an
// old station, and at the verdict the engine is attaching the speaker again
// while now_playing still shows the handover.
func TestResumeDoesNotPushAnOldStationOverSpotifyFromTheApp(t *testing.T) {
	t.Parallel()
	s := newResumeServer()
	recordStation(s)
	var streaming atomic.Bool
	s.spotifyStreaming = streaming.Load

	// The pause: Spotify was streaming and the speaker showed the stream.
	s.notePausedItem(nowPlayingSnapshot{Source: "UPNP", PlayStatus: "PLAY_STATE",
		Location: testSpotifyBoxURL, ItemName: "Spotify"}, true)
	// Right before the Play the speaker still shows the paused Spotify item.
	paused := s.pausedItemFor(nowPlayingSnapshot{Source: "UPNP", PlayStatus: "PAUSE_STATE",
		Location: testSpotifyBoxURL, ItemName: "Spotify"})

	repaired := withResumeSeams(t, s,
		nowPlayingSnapshot{Source: "UPNP", PlayStatus: "PLAY_STATE", Location: testSpotifyBoxURL, ItemName: "Spotify"},
		nowPlayingSnapshot{Source: "UPNP", PlayStatus: "PLAY_STATE", Location: testSpotifyBoxURL, ItemName: "Spotify"},
		nowPlayingSnapshot{Source: "UPNP", PlayStatus: "", ItemName: "Spotify"},
	)
	// The Spotify app's switch attaches the speaker to the engine again.
	streaming.Store(true)
	s.watchResume(paused)
	expectNoRepair(t, repaired, "the resume repair replaced Spotify with the station on record")
}

// The record check on its own: Spotify was paused, the record is a station, the
// engine is not streaming and the speaker collapsed. Putting the station back
// would play something the listener never paused.
func TestResumeRepairRefusesARecordThatIsNotWhatWasPaused(t *testing.T) {
	t.Parallel()
	s := newResumeServer()
	recordStation(s)
	s.notePausedItem(nowPlayingSnapshot{Source: "UPNP", PlayStatus: "PLAY_STATE", Location: testSpotifyBoxURL}, true)
	paused := s.pausedItemFor(nowPlayingSnapshot{Source: "INVALID_SOURCE"})
	if !paused.known || !paused.spotify {
		t.Fatalf("paused item = %+v, want the Spotify pause note", paused)
	}
	repaired := withResumeSeams(t, s, nowPlayingSnapshot{Source: "INVALID_SOURCE"})
	s.watchResume(paused)
	expectNoRepair(t, repaired, "a station was pushed back although Spotify was what had been paused")
}

// The streaming check on its own: nothing tells what was paused, but the engine
// feeds the speaker at the verdict, so Spotify owns it.
func TestResumeRepairStandsDownWhileSpotifyStreams(t *testing.T) {
	t.Parallel()
	s := newResumeServer()
	recordStation(s)
	s.spotifyStreaming = func() bool { return true }
	repaired := withResumeSeams(t, s, nowPlayingSnapshot{Source: "UPNP", PlayStatus: "STOP_STATE"})
	s.watchResume(pausedItem{})
	expectNoRepair(t, repaired, "the repair pushed over a speaker the Spotify engine is streaming to")
}

// A speaker caught between two items is given time to finish: a read with a
// source and no play state is not a failed resume.
func TestResumeWaitsOutAHandoverRead(t *testing.T) {
	t.Parallel()
	s := newResumeServer()
	recordStation(s)
	repaired := withResumeSeams(t, s)
	timing := *s.resumeTiming
	timing.handoverGrace = 2 * time.Second
	s.resumeTiming = &timing
	// The settle window holds at most six reads; the handover lasts eight.
	readsByCount(s, func(n int) nowPlayingSnapshot {
		if n <= 8 {
			return nowPlayingSnapshot{Source: "UPNP", PlayStatus: "", Location: testStationBoxURL}
		}
		return nowPlayingSnapshot{Source: "UPNP", PlayStatus: "PLAY_STATE", Location: testStationBoxURL}
	})
	s.watchResume(pausedItem{known: true, location: testStationBoxURL})
	expectNoRepair(t, repaired, "a speaker that was still switching items was repaired anyway")
}

// The grace is not a pass: a handover that ends in a dead speaker still gets
// its matching content back.
func TestResumeRepairsAHandoverThatCollapses(t *testing.T) {
	t.Parallel()
	s := newResumeServer()
	recordStation(s)
	repaired := withResumeSeams(t, s)
	readsByCount(s, func(n int) nowPlayingSnapshot {
		if n <= 6 {
			return nowPlayingSnapshot{Source: "UPNP", PlayStatus: "", Location: testStationBoxURL}
		}
		return nowPlayingSnapshot{Source: "INVALID_SOURCE"}
	})
	s.watchResume(pausedItem{known: true, location: testStationBoxURL})
	expectRepair(t, repaired, "a resume that collapsed after the handover was not repaired")
}

// What the repair was built for keeps working for Spotify: a paused Spotify
// preset whose resume collapsed is recalled again.
func TestResumeStillRepairsAPausedSpotifyPreset(t *testing.T) {
	t.Parallel()
	s := newResumeServer()
	s.play.restore(&lastPlayInfo{boxURL: "http://127.0.0.1:8888/spotify/stream.ogg?slot=2", title: "A Playlist",
		mime: "audio/ogg", ts: time.Now()}, 0, time.Time{})
	s.spotifyStreaming = func() bool { return false }
	paused := s.pausedItemFor(nowPlayingSnapshot{Source: "UPNP", PlayStatus: "PAUSE_STATE",
		Location: "http://127.0.0.1:8888/spotify/stream.ogg?slot=2", ItemName: "A Playlist"})
	repaired := withResumeSeams(t, s, nowPlayingSnapshot{Source: "INVALID_SOURCE"})
	s.watchResume(paused)
	expectRepair(t, repaired, "a paused Spotify preset that did not come back was not repaired")
}

// A station paused and resumed keeps its repair, so the guards do not turn the
// original fix (#202 follow-up, 2026-08-11) off for radio.
func TestResumeStillRepairsAPausedStation(t *testing.T) {
	t.Parallel()
	s := newResumeServer()
	recordStation(s)
	paused := s.pausedItemFor(nowPlayingSnapshot{Source: "UPNP", PlayStatus: "PAUSE_STATE",
		Location: testStationBoxURL, ItemName: "Station One"})
	repaired := withResumeSeams(t, s, nowPlayingSnapshot{Source: "INVALID_SOURCE"})
	s.watchResume(paused)
	expectRepair(t, repaired, "a paused station that did not come back was not repaired")
}

// The other repair path: the speaker answers the Play with the wrong-state
// fault, so the resume re-pushes the record straight away. It must not do that
// when the record is not what was paused.
func TestResumeWrongStateFallbackDoesNotPushAnOldStationOverSpotify(t *testing.T) {
	t.Parallel()
	s, rec := newIdleBoxServer(t, wrongStateFault)
	recordStation(s)
	s.notePausedItem(nowPlayingSnapshot{Source: "UPNP", PlayStatus: "PLAY_STATE", Location: testSpotifyBoxURL}, true)

	w := httptest.NewRecorder()
	s.handleResume(w, httptest.NewRequest(http.MethodPost, "/api/resume", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	for _, a := range rec.seen() {
		if a == "SetAVTransportURI" {
			t.Fatalf("the station on record was pushed although Spotify was paused; actions %v", rec.seen())
		}
	}
}

// The same fallback still re-pushes a record that matches the pause.
func TestResumeWrongStateFallbackRepushesAMatchingRecord(t *testing.T) {
	t.Parallel()
	s, rec := newIdleBoxServer(t, wrongStateFault)
	recordStation(s)
	s.notePausedItem(nowPlayingSnapshot{Source: "UPNP", PlayStatus: "PLAY_STATE", Location: testStationBoxURL}, false)

	w := httptest.NewRecorder()
	s.handleResume(w, httptest.NewRequest(http.MethodPost, "/api/resume", nil))
	pushed := false
	for _, a := range rec.seen() {
		if a == "SetAVTransportURI" {
			pushed = true
		}
	}
	if !pushed {
		t.Fatalf("the matching station was not re-pushed; actions %v", rec.seen())
	}
}

// The pause note gives way to a later play. Spotify paused two hours ago, then
// a station started from the app and stopped by a means that leaves no note
// (Stop, the remote): resuming that station must re-push it, not refuse it
// because of the older Spotify pause.
func TestResumePauseNoteGivesWayToALaterPlay(t *testing.T) {
	t.Parallel()
	s, rec := newIdleBoxServer(t, wrongStateFault)
	s.notePausedItem(nowPlayingSnapshot{Source: "UPNP", PlayStatus: "PLAY_STATE", Location: testSpotifyBoxURL}, true)
	s.pausePosMu.Lock()
	s.pausedNote.at = time.Now().Add(-2 * time.Hour)
	s.pausePosMu.Unlock()
	s.play.restore(&lastPlayInfo{boxURL: testStationBoxURL, title: "Station One", mime: "audio/mpeg",
		ts: time.Now().Add(-time.Hour)}, 0, time.Time{})

	if p := s.pausedItemFor(nowPlayingSnapshot{Source: "UPNP", PlayStatus: "STOP_STATE"}); p.known {
		t.Fatalf("paused item = %+v, want unknown: the station was played after the Spotify pause", p)
	}
	w := httptest.NewRecorder()
	s.handleResume(w, httptest.NewRequest(http.MethodPost, "/api/resume", nil))
	pushed := false
	for _, a := range rec.seen() {
		if a == "SetAVTransportURI" {
			pushed = true
		}
	}
	if !pushed {
		t.Fatalf("the station played after the Spotify pause was not re-pushed; actions %v", rec.seen())
	}
}
