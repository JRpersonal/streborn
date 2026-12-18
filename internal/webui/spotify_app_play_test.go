package webui

import (
	"strings"
	"testing"
	"time"
)

const (
	testAppStream  = "http://127.0.0.1:8888/spotify/stream.ogg"
	testKey9Stream = "http://127.0.0.1:8888/spotify/stream-9.ogg"
	testAlbumTrack = "http://192.0.2.92:9790/minimserver/*/Music/Counterparts/01*20Animate.m4a"
)

// runRePush runs the drop recovery to its end, as a detach would.
func runRePush(t *testing.T, s *Server) {
	t.Helper()
	done := make(chan struct{})
	go func() { s.maybeRePush(); close(done) }()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("maybeRePush did not return")
	}
}

// #1077 Issue 37 (ST10, v1.20.0): Liked Songs started in the Spotify app took
// the speaker over from the Spotify key 9 recalled earlier. Ten minutes in the
// speaker dropped the stream, and the drop recovery recalled key 9, because
// the play on record was still that key's stream. Once the app took over, the
// record is the app's session, which names no key.
func TestSpotifyAppTakeoverReplacesTheKeyOnRecord(t *testing.T) {
	t.Parallel()
	s, _ := newPlayTestServer(t)
	s.setLastPlay(testKey9Stream, "Key 9", "", "audio/ogg")
	if got := s.currentSpotifySlot(); got != 9 {
		t.Fatalf("setup: key on record = %d, want 9", got)
	}
	genBefore := s.play.gen()

	s.NoteSpotifyAppPlay(testAppStream)

	if got := s.play.currentURL(); got != testAppStream {
		t.Fatalf("play on record = %q, want the app's stream", got)
	}
	if got := s.currentSpotifySlot(); got != 0 {
		t.Fatalf("the app's session still reads as key %d", got)
	}
	// A recall of the key still verifying in the background must stand down:
	// the app's play is newer.
	if s.play.gen() == genBefore {
		t.Fatal("the app's play did not supersede the key's recall")
	}
	// What the speaker shows for it is Spotify, not the key's name.
	if lp, ok := s.play.snapshot(); !ok || lp.title != spotifyPanelName || lp.fromBox {
		t.Fatalf("record = %+v, want an STR-side play titled %q", lp, spotifyPanelName)
	}
}

// #1077 Issue 40 (ST10, v1.20.0): the speaker had played a library album in
// the morning, the Spotify app took it over in the afternoon, and removing the
// speaker's only Spotify login ended the app's stream. The drop recovery found
// the album's first track on record and played it. With the app's session on
// record, the recovery leaves the speaker to the Spotify app.
func TestDropOfAnAppSessionDoesNotBringBackTheLibraryTrack(t *testing.T) {
	t.Parallel()
	s, rec := newPlayTestServer(t)
	s.playStateFn = func() (bool, bool) { return false, false } // on, idle
	s.setLastPlay(testAlbumTrack, "Animate", "", "audio/mp4")
	s.NoteSpotifyAppPlay(testAppStream)

	runRePush(t, s)

	if rec.has("SetAVTransportURI") {
		t.Fatalf("the drop of the Spotify app's stream pushed something: %v", rec.list())
	}
}

// The control: the same drop with the library track still on record (no app
// takeover) is a dropped library track and comes back, as before.
func TestDropOfTheLibraryTrackStillRecovers(t *testing.T) {
	t.Parallel()
	s, rec := newPlayTestServer(t)
	s.playStateFn = func() (bool, bool) { return false, false }
	s.setLastPlay(testAlbumTrack, "Animate", "", "audio/mp4")

	runRePush(t, s)

	if !rec.has("SetAVTransportURI") {
		t.Fatalf("a dropped library track was not brought back: %v", rec.list())
	}
}

// The switch itself lives in cmd/agent and needs a live engine and speaker to
// drive, so its wiring is pinned against the source: a takeover by the Spotify
// app records the app's stream, a re-point (an app skip) does not.
func TestAutoSwitchRecordsTheAppsTakeover(t *testing.T) {
	t.Parallel()
	src, err := readSourceFile("../../cmd/agent/agent.go")
	if err != nil {
		t.Fatalf("read agent.go: %v", err)
	}
	i := strings.Index(src, "spotifyMgr.SetOnActivate(")
	if i < 0 {
		t.Fatal("agent.go: the auto-switch callback is gone")
	}
	body := src[i:]
	if j := strings.Index(body, "\n\t})\n"); j > 0 {
		body = body[:j]
	}
	want := "if spotify.AppTookOver(cbCtx) {\n\t\t\t\twebuiSrv.NoteSpotifyAppPlay(spotifyStreamURL)"
	if !strings.Contains(body, want) {
		t.Fatal("agent.go: the auto-switch no longer records a takeover by the Spotify app as the play on record")
	}
}

func TestNoteSpotifyAppPlayWithoutAStreamChangesNothing(t *testing.T) {
	t.Parallel()
	s, _ := newPlayTestServer(t)
	s.setLastPlay(testKey9Stream, "Key 9", "", "audio/ogg")
	s.NoteSpotifyAppPlay("")
	if got := s.play.currentURL(); got != testKey9Stream {
		t.Fatalf("play on record = %q, want it untouched", got)
	}
}
