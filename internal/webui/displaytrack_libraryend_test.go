package webui

import (
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// Field case (SoundTouch 20, agent v1.19.0, three of three runs): a library
// album played to its end, STR stopped the speaker and the panel let go. About
// 20 s later STR's own preset re-sync made the speaker announce
// INVALID_SOURCE -> LOCAL_INTERNET_RADIO, the agent read that as STR's source
// coming back and redrew the panel, and the library model, never marked
// ended, put the album's last song and the clock back until standby. These pin
// the model side: once the library has played out, no redraw shows it again.

// libraryEndServer is newTrackServer with the clock on, as in the field case,
// and a fixed clock setting so a draw never asks a speaker.
func libraryEndServer(t *testing.T) (*Server, *fakeTrackPanel) {
	t.Helper()
	s, fp, _ := newTrackServer(t, true)
	if err := writeFlagFile(clockPathFor(s.displayTrackPath), "1"); err != nil {
		t.Fatal(err)
	}
	s.clockRead = func() (speakerClockSetting, bool) { return speakerClockSetting{}, true }
	s.playModePath = filepath.Join(t.TempDir(), "play-mode") // repeat off unless a test says so
	return s, fp
}

// redrawShowsNothing is the agent's redraw after a source frame it took for
// STR's source coming back (RefreshTrackPanel): it must not draw anything.
func redrawShowsNothing(t *testing.T, s *Server, fp *fakeTrackPanel, what string) {
	t.Helper()
	before, _ := fp.snapshot()
	s.RefreshTrackPanel()
	if shown, _ := fp.snapshot(); len(shown) != len(before) {
		t.Fatalf("%s: the redraw put the song back on the panel: %+v", what, shown[len(before):])
	}
}

func TestPanelLibraryQueueEndKeepsTheLastSongOff(t *testing.T) {
	s, fp := libraryEndServer(t)
	s.queue.load([]queueItem{
		{URL: "http://192.0.2.10:50002/last.mp3", Title: "Take On Me", Mime: "audio/mpeg"},
	}, 0, false, repeatOff)
	s.panelLibraryTrack("Best of 80s", "a-ha", "Take On Me")
	if shown, _ := fp.snapshot(); len(shown) != 1 || shown[0].Title != "Take On Me" || !shown[0].Clock {
		t.Fatalf("the library song is not on the panel: %+v", shown)
	}

	s.queueMu.Lock()
	gen := s.queueGen
	s.queueMu.Unlock()
	s.advanceAndPlay(true, gen, "test: the last track ended")
	if s.queue.isActive() {
		t.Fatal("the queue runs on past its last track")
	}
	if _, cleared := fp.snapshot(); !slices.Contains(cleared, "queue ended") {
		t.Fatalf("the queue end did not let the panel go: %v", cleared)
	}
	redrawShowsNothing(t, s, fp, "after the queue end")

	// The next library song is a new model and shows again.
	s.panelLibraryTrack("Best of 90s", "Oasis", "Wonderwall")
	if shown, _ := fp.snapshot(); shown[len(shown)-1].Title != "Wonderwall" {
		t.Fatalf("a new library song after the end is not shown: %+v", shown[len(shown)-1])
	}
}

func TestPanelLibrarySkipPastTheEndKeepsTheLastSongOff(t *testing.T) {
	s, fp := libraryEndServer(t)
	s.queue.load([]queueItem{
		{URL: "http://192.0.2.10:50002/last.mp3", Title: "Take On Me", Mime: "audio/mpeg"},
	}, 0, false, repeatOff)
	s.panelLibraryTrack("Best of 80s", "a-ha", "Take On Me")
	s.queueMu.Lock()
	gen := s.queueGen
	s.queueMu.Unlock()
	// natural=false: the box was already stopped by the skip
	s.advanceAndPlay(false, gen, "test: skipped past the last track")
	redrawShowsNothing(t, s, fp, "after a skip past the end")
}

func TestPanelLibrarySingleTrackEndKeepsTheSongOff(t *testing.T) {
	s, fp := libraryEndServer(t)
	s.panelLibraryTrack("", "a-ha", "Take On Me")
	if shown, _ := fp.snapshot(); len(shown) != 1 {
		t.Fatalf("the single library song is not on the panel: %+v", shown)
	}
	s.endSingleTrack("Take On Me", "test: the track ended", 225*time.Second, 225*time.Second)
	if _, cleared := fp.snapshot(); !slices.Contains(cleared, "single track ended") {
		t.Fatalf("the single track's end did not let the panel go: %v", cleared)
	}
	redrawShowsNothing(t, s, fp, "after the single track ended")
}

// A single track that repeats is not over: its song stays on the panel.
func TestPanelLibrarySingleTrackRepeatKeepsTheSong(t *testing.T) {
	s, fp := libraryEndServer(t)
	s.savePlayMode(false, repeatOne)
	s.panelLibraryTrack("", "a-ha", "Take On Me")
	if again := s.finishSingleTrack("Take On Me", "test: the track ended", 225*time.Second, 225*time.Second); !again {
		t.Fatal("repeat is on and the track was not played again")
	}
	if _, cleared := fp.snapshot(); len(cleared) != 0 {
		t.Fatalf("a repeating track let the panel go: %v", cleared)
	}
	before, _ := fp.snapshot()
	s.RefreshTrackPanel()
	if shown, _ := fp.snapshot(); len(shown) != len(before)+1 || shown[len(shown)-1].Title != "Take On Me" {
		t.Fatalf("a repeating library song no longer redraws: %+v", shown)
	}
}

// Radio is untouched: a library end that comes after a station started (the
// model is radio now) neither ends nor clears the station's screen, and the
// station still ends the way it always did, through the stream proxy.
func TestPanelLibraryEndLeavesRadioAlone(t *testing.T) {
	s, fp := libraryEndServer(t)
	s.HandleStreamTitle("Queen - Under Pressure")
	if shown, _ := fp.snapshot(); len(shown) != 1 || shown[0].Title != "Under Pressure" {
		t.Fatalf("the radio song is not on the panel: %+v", shown)
	}
	s.panelLibraryEnded("queue ended")
	if _, cleared := fp.snapshot(); len(cleared) != 0 {
		t.Fatalf("a library end cleared the radio screen: %v", cleared)
	}
	s.RefreshTrackPanel()
	if shown, _ := fp.snapshot(); len(shown) != 2 || shown[1].Title != "Under Pressure" {
		t.Fatalf("the radio song no longer redraws after a library end: %+v", shown)
	}
	s.HandleStreamEnded()
	if _, cleared := fp.snapshot(); !slices.Equal(cleared, []string{"stream ended"}) {
		t.Fatalf("the radio stream's end: %v", cleared)
	}
	redrawShowsNothing(t, s, fp, "after the radio stream ended")
}
