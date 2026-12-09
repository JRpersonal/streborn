package webui

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/presets"
)

// Idea #1745: a key holding a music folder started it from the first track on
// every press, or a random one with shuffle. The same album or audiobook every
// morning meant skipping forward by hand each day. A press now continues at
// the track the folder stopped on.

// placeServer is a play-test server whose speaker plays whatever it is handed,
// with a play mode file of its own (in order, repeat off).
func placeServer(t *testing.T) *Server {
	t.Helper()
	s, _ := folderResumeServer(t)
	s.playModePath = filepath.Join(t.TempDir(), "play-mode")
	return s
}

// pressKey presses a folder key on the speaker, the way a person does.
func pressKey(t *testing.T, s *Server, slot int) {
	t.Helper()
	if !s.RecallSlotPress(context.Background(), slot, SlotPress{At: time.Now(), KeyTrace: keyPressAt(time.Now())}) {
		t.Fatalf("key %d was not claimed", slot)
	}
	if !s.queue.isActive() {
		t.Fatalf("key %d started no folder", slot)
	}
}

// skipTracks moves the running folder n tracks on, through the queue's own
// skip, which hands each track to the speaker.
func skipTracks(t *testing.T, s *Server, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		if _, ok, err := s.queueSkip(true); !ok || err != nil {
			t.Fatalf("skip %d: ok=%v err=%v", i+1, ok, err)
		}
	}
}

func TestFolderKeyContinuesAtTheTrackItStoppedOn(t *testing.T) {
	for _, tc := range []struct {
		name string
		stop func(s *Server)
	}{
		{"a station was played", func(s *Server) { s.stopQueue("a preset that is not a queue was recalled") }},
		{"standby", func(s *Server) { s.stopQueueForStandby("the box went into standby") }},
		{"Spotify took over", func(s *Server) { s.StopQueueForSpotify() }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := placeServer(t)
			seedFolderKey(t, s, 5, "Audiobook", resumeTracks(8))
			pressKey(t, s, 5)
			if got := queueTitle(s); got != "Song 0" {
				t.Fatalf("the first press played %q, want the first track", got)
			}
			skipTracks(t, s, 3)
			tc.stop(s)
			if s.queue.isActive() {
				t.Fatal("the folder still runs after it was stopped")
			}

			pressKey(t, s, 5)
			if got := queueTitle(s); got != "Song 3" {
				t.Fatalf("the key played %q, want the track it stopped on (Song 3)", got)
			}
			// It goes on from there in order.
			skipTracks(t, s, 1)
			if got := queueTitle(s); got != "Song 4" {
				t.Fatalf("after the continued track came %q, want Song 4", got)
			}
		})
	}
}

// Another folder key pressed while this one plays is a stop too.
func TestFolderKeyKeepsItsPlaceWhenAnotherFolderKeyIsPressed(t *testing.T) {
	s := placeServer(t)
	seedFolderKey(t, s, 5, "Audiobook", resumeTracks(8))
	other := make([]queueItem, 0, 3)
	for i := 0; i < 3; i++ {
		other = append(other, queueItem{URL: fmt.Sprintf("http://192.0.2.10:9000/other/%d.mp3", i),
			Title: fmt.Sprintf("Other %d", i), Mime: "audio/mpeg", Duration: 3 * time.Minute})
	}
	seedFolderKey(t, s, 6, "Other album", other)

	pressKey(t, s, 5)
	skipTracks(t, s, 2)
	pressKey(t, s, 6)
	if got := queueTitle(s); got != "Other 0" {
		t.Fatalf("key 6 played %q, want its first track", got)
	}
	pressKey(t, s, 5)
	if got := queueTitle(s); got != "Song 2" {
		t.Fatalf("key 5 played %q, want the track it stopped on (Song 2)", got)
	}
}

// GitKassi in #1745: "if possible the shuffle does not shuffle again on
// resuming". The key continues in the order it played, at the same place.
func TestShuffledFolderKeyContinuesInTheSameOrder(t *testing.T) {
	s := placeServer(t)
	key := seedFolderKey(t, s, 5, "All music", resumeTracks(30))
	key.Shuffle, key.RepeatMode = true, "all"
	if err := s.presets.SetSlot(key); err != nil {
		t.Fatal(err)
	}
	pressKey(t, s, 5)
	skipTracks(t, s, 4)
	before := s.queue.save()
	if !before.shuffle {
		t.Fatal("the key did not play shuffled")
	}
	s.stopQueue("a preset that is not a queue was recalled")

	pressKey(t, s, 5)
	after := s.queue.save()
	if !slices.Equal(after.order, before.order) || after.pos != before.pos {
		t.Fatalf("the key came back at pos %d of another order, want pos %d of the same shuffled order", after.pos, before.pos)
	}
	if !after.shuffle || after.repeat != repeatAll {
		t.Fatalf("shuffle=%v repeat=%s, want the key's shuffle and repeat all", after.shuffle, after.repeat)
	}
}

// A folder whose tracks changed on the server keeps no order, but still
// continues at the same track, the rest shuffled afresh.
func TestShuffledFolderKeyWithChangedTracksContinuesAtTheTrack(t *testing.T) {
	s := placeServer(t)
	items := resumeTracks(20)
	key := seedFolderKey(t, s, 5, "All music", items)
	key.Shuffle, key.RepeatMode = true, "all"
	if err := s.presets.SetSlot(key); err != nil {
		t.Fatal(err)
	}
	pressKey(t, s, 5)
	skipTracks(t, s, 3)
	want := queueTitle(s)
	s.stopQueue("a preset that is not a queue was recalled")

	// The server gained a track at the front.
	key.Items = append([]presets.PresetItem{{URL: "http://192.0.2.10:9000/music/new.mp3", Title: "New song"}}, key.Items...)
	if err := s.presets.SetSlot(key); err != nil {
		t.Fatal(err)
	}
	pressKey(t, s, 5)
	if got := queueTitle(s); got != want {
		t.Fatalf("the key played %q, want the track it stopped on (%q)", got, want)
	}
	if st := s.queue.save(); !st.shuffle || len(st.order) != 21 || st.pos != 0 {
		t.Fatalf("shuffle=%v tracks=%d pos=%d, want the changed folder shuffled from that track", st.shuffle, len(st.order), st.pos)
	}
}

// The media server moved to another address (#977) and the key was put on
// it: the same file is found by its path.
func TestFolderKeyFindsItsTrackOnAServerThatMoved(t *testing.T) {
	s := placeServer(t)
	key := seedFolderKey(t, s, 5, "Audiobook", resumeTracks(6))
	pressKey(t, s, 5)
	skipTracks(t, s, 2)
	s.stopQueue("a preset that is not a queue was recalled")

	for i := range key.Items {
		key.Items[i].URL = fmt.Sprintf("http://192.0.2.77:9000/music/%d.mp3", i)
	}
	if err := s.presets.SetSlot(key); err != nil {
		t.Fatal(err)
	}
	pressKey(t, s, 5)
	if got := queueTitle(s); got != "Song 2" {
		t.Fatalf("the key played %q, want Song 2 on the moved server", got)
	}
}

func TestFolderKeyStartsFromTheTopWhenItsTrackIsGone(t *testing.T) {
	s := placeServer(t)
	key := seedFolderKey(t, s, 5, "Audiobook", resumeTracks(6))
	pressKey(t, s, 5)
	skipTracks(t, s, 2)
	s.stopQueue("a preset that is not a queue was recalled")

	key.Items = append(key.Items[:2:2], key.Items[3:]...) // Song 2 removed on the server
	if err := s.presets.SetSlot(key); err != nil {
		t.Fatal(err)
	}
	pressKey(t, s, 5)
	if got := queueTitle(s); got != "Song 0" {
		t.Fatalf("the key played %q, want the first track", got)
	}
	if _, ok := s.folderPlaceOf(5); ok {
		t.Fatal("the place of a track that is gone was kept")
	}
}

func TestFolderKeyStartsFromTheTopWhenItHoldsAnotherFolder(t *testing.T) {
	s := placeServer(t)
	seedFolderKey(t, s, 5, "Audiobook", resumeTracks(6))
	pressKey(t, s, 5)
	skipTracks(t, s, 2)
	s.stopQueue("a preset that is not a queue was recalled")

	// The same files saved again as another folder (another name, so
	// another folder to the key).
	seedFolderKey(t, s, 5, "Best of", resumeTracks(6))
	pressKey(t, s, 5)
	if got := queueTitle(s); got != "Song 0" {
		t.Fatalf("the key played %q, want the new folder from its first track", got)
	}
}

// The thread of #1745: a folder that ran to its end starts from the top again.
func TestFolderKeyPlayedToItsEndStartsFromTheTop(t *testing.T) {
	s := placeServer(t)
	seedFolderKey(t, s, 5, "Album", resumeTracks(3))
	pressKey(t, s, 5)
	skipTracks(t, s, 2)
	if _, ok, _ := s.queueSkip(true); ok {
		t.Fatal("a skip past the last track of a folder without repeat went on")
	}
	s.stopQueue("a preset that is not a queue was recalled")
	if _, ok := s.folderPlaceOf(5); ok {
		t.Fatal("a folder that ran to its end kept a place")
	}
	pressKey(t, s, 5)
	if got := queueTitle(s); got != "Song 0" {
		t.Fatalf("the key played %q, want the first track", got)
	}
}

// A natural end of the last track clears the place the same way.
func TestFolderKeyNaturalEndOfTheLastTrackClearsThePlace(t *testing.T) {
	s := placeServer(t)
	seedFolderKey(t, s, 5, "Album", resumeTracks(2))
	pressKey(t, s, 5)
	s.noteFolderPlace("test: a place from an earlier stop")
	if _, ok := s.folderPlaceOf(5); !ok {
		t.Fatal("no place to clear")
	}
	skipTracks(t, s, 1)
	s.queueMu.Lock()
	gen := s.queueGen
	s.queueMu.Unlock()
	s.advanceAndPlay(true, gen, "test: the last track ended")
	if s.queue.isActive() {
		t.Fatal("the folder runs on past its last track")
	}
	if _, ok := s.folderPlaceOf(5); ok {
		t.Fatal("the folder played to its end and kept a place")
	}
}

// The places survive an agent restart.
func TestFolderPlacesAreKeptOnNAND(t *testing.T) {
	s := placeServer(t)
	dir := t.TempDir()
	s.lastPlayPath = filepath.Join(dir, "last-play.json")
	seedFolderKey(t, s, 5, "Audiobook", resumeTracks(6))
	pressKey(t, s, 5)
	skipTracks(t, s, 4)
	s.stopQueue("a preset that is not a queue was recalled")

	again := &Server{lastPlayPath: s.lastPlayPath, logger: s.logger}
	again.loadFolderPlaces()
	pl, ok := again.folderPlaceOf(5)
	if !ok || pl.Index != 4 || pl.Title != "Song 4" {
		t.Fatalf("place after restart = %+v ok=%v, want Song 4", pl, ok)
	}
}

// A press in the app while the key's folder plays starts it from the top, as
// it always did; any other press continues it.
func TestAppPressOfTheFolderThatPlaysStartsItFromTheTop(t *testing.T) {
	s := placeServer(t)
	seedFolderKey(t, s, 5, "Album", resumeTracks(6))
	if _, ref := s.playSlot(context.Background(), 5); ref != nil {
		t.Fatalf("the key was refused: %+v", ref)
	}
	skipTracks(t, s, 3)
	if _, ref := s.playSlot(context.Background(), 5); ref != nil {
		t.Fatalf("the key was refused: %+v", ref)
	}
	if got := queueTitle(s); got != "Song 0" {
		t.Fatalf("the app press of the playing folder played %q, want the first track", got)
	}
	skipTracks(t, s, 2)
	s.stopQueue("a preset that is not a queue was recalled")
	if _, ref := s.playSlot(context.Background(), 5); ref != nil {
		t.Fatalf("the key was refused: %+v", ref)
	}
	if got := queueTitle(s); got != "Song 2" {
		t.Fatalf("the app press played %q, want the track it stopped on (Song 2)", got)
	}
}

func TestFolderPlaceIndex(t *testing.T) {
	items := resumeTracks(4)
	items[3].Title = "Song 1" // two tracks of that name
	for _, tc := range []struct {
		name string
		pl   folderPlace
		want int
		ok   bool
	}{
		{"same index", folderPlace{URL: items[2].URL, Index: 2}, 2, true},
		{"moved in the list", folderPlace{URL: items[2].URL, Index: 0}, 2, true},
		{"server moved", folderPlace{URL: "http://192.0.2.99:9000/music/2.mp3", Index: 9}, 2, true},
		{"renamed file, unique title", folderPlace{URL: "http://192.0.2.10:9000/x.mp3", Title: "song 2"}, 2, true},
		{"renamed file, title twice", folderPlace{URL: "http://192.0.2.10:9000/x.mp3", Title: "Song 1"}, 0, false},
		{"gone", folderPlace{URL: "http://192.0.2.10:9000/x.mp3", Title: "Gone"}, 0, false},
	} {
		got, ok := folderPlaceIndex(items, tc.pl)
		if got != tc.want || ok != tc.ok {
			t.Errorf("%s: got %d,%v want %d,%v", tc.name, got, ok, tc.want, tc.ok)
		}
	}
}
