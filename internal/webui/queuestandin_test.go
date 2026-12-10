package webui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// The key's own station as the firmware selects it when the key switches the
// speaker on: STR's stand-in for the folder.
var folderStandIn = nowPlayingSnapshot{
	Source: "LOCAL_INTERNET_RADIO", ItemName: "Folder", Location: "http://127.0.0.1:8888/stream/5", PlayStatus: "PLAY_STATE",
}

// selfWokenFolderKeyServer is folderKeyWakeServer on a speaker the folder
// key's own selection switched on a moment ago, at its own level 30.
func selfWokenFolderKeyServer(t *testing.T, rend *levelAtPushRenderer) (*Server, *fakeWakingBox) {
	t.Helper()
	box := &fakeWakingBox{level: 30, awake: true, item: folderStandIn}
	rend.box = box
	s := folderKeyWakeServer(t, box, rend)
	s.noteGroupFollowSource("STANDBY", "LOCAL_INTERNET_RADIO")
	return s, box
}

func withStartVolume(t *testing.T, s *Server, v string) {
	t.Helper()
	s.startVolumePath = filepath.Join(t.TempDir(), "start-volume")
	if err := os.WriteFile(s.startVolumePath, []byte(v), 0o644); err != nil {
		t.Fatal(err)
	}
}

func onlyWrites(t *testing.T, box *fakeWakingBox, allowed ...int) {
	t.Helper()
	for _, w := range box.levelWrites() {
		ok := false
		for _, a := range allowed {
			ok = ok || w == a
		}
		if !ok {
			t.Fatalf("level writes %v, want only %v", box.levelWrites(), allowed)
		}
	}
}

// Live on a Portable (2026-12-10): the folder key pressed on the sleeping
// speaker made the firmware switch it on at its own level 30 before STR did
// anything, so the muted wake never ran and the start volume 5 came only
// after a second of the folder's first song. The speaker is now muted where
// it stands, its own station is a silent stand-in until the hand-over, and
// the level comes back at the start volume.
func TestFolderKeyTheSpeakerSwitchedOnForIsMutedUntilTheFirstSong(t *testing.T) {
	t.Parallel()
	rend := &levelAtPushRenderer{}
	s, box := selfWokenFolderKeyServer(t, rend)
	withStartVolume(t, s, "12")
	var silentAtStop atomic.Bool
	stop := s.nativeStopFn
	s.nativeStopFn = func(ctx context.Context) bool {
		silentAtStop.Store(s.QueueStandInSilence(5) != nil)
		return stop(ctx)
	}

	pressFolderKey(t, s)
	if box.wakes != 0 {
		t.Fatalf("woke an awake speaker %d times", box.wakes)
	}
	if at := rend.levels(); len(at) == 0 || at[0] != 0 {
		t.Fatalf("levels at the hand-over %v, want 0 (writes %v)", at, box.levelWrites())
	}
	if !silentAtStop.Load() {
		t.Fatal("the key's own station was not a silent stand-in while the folder started")
	}
	if s.QueueStandInSilence(5) != nil {
		t.Fatal("the stand-in is still silent after the hand-over")
	}
	waitForLevel(t, box, 12)
	onlyWrites(t, box, 0, 12)
	if !s.queue.isActive() {
		t.Fatal("the folder's queue is gone")
	}
}

// Without a start volume the level from before standby comes back.
func TestFolderKeyTheSpeakerSwitchedOnForGetsItsLevelBack(t *testing.T) {
	t.Parallel()
	rend := &levelAtPushRenderer{}
	s, box := selfWokenFolderKeyServer(t, rend)

	pressFolderKey(t, s)
	if at := rend.levels(); len(at) == 0 || at[0] != 0 {
		t.Fatalf("levels at the hand-over %v, want 0", at)
	}
	waitForLevel(t, box, 28)
	onlyWrites(t, box, 0, 28)
}

// A folder that cannot be started never leaves the speaker muted.
func TestFolderKeyTheSpeakerSwitchedOnForGetsItsLevelBackWhenTheStartFails(t *testing.T) {
	t.Parallel()
	rend := &levelAtPushRenderer{fail: true}
	s, box := selfWokenFolderKeyServer(t, rend)
	withStartVolume(t, s, "12")

	pressFolderKey(t, s)
	if at := rend.levels(); len(at) == 0 || at[0] != 0 {
		t.Fatalf("levels at the hand-over %v, want 0", at)
	}
	waitForLevel(t, box, 12)
	if s.QueueStandInSilence(5) != nil {
		t.Fatal("the stand-in is still silent after the failed start")
	}
}

// A speaker that has been on for a while is the listener's: a folder key
// pressed on it is not muted.
func TestFolderKeyOnASpeakerOnForAWhileLeavesTheLevelAlone(t *testing.T) {
	t.Parallel()
	rend := &levelAtPushRenderer{}
	s, box := selfWokenFolderKeyServer(t, rend)
	s.groupFollow.mu.Lock()
	s.groupFollow.leftStandbyAt = time.Now().Add(-time.Minute)
	s.groupFollow.mu.Unlock()

	pressFolderKey(t, s)
	if w := box.levelWrites(); len(w) != 0 {
		t.Fatalf("level writes %v on a speaker on for a minute, want none", w)
	}
	if at := rend.levels(); len(at) == 0 || at[0] != 30 {
		t.Fatalf("levels at the hand-over %v, want the speaker's 30", at)
	}
}

// The stand-in silence belongs to one folder start: armed with the recall,
// only for its slot, replaced by the next one, and over when the start ends.
func TestQueueStandInFollowsTheFolderStart(t *testing.T) {
	t.Parallel()
	s, _ := newPlayTestServer(t)
	if s.QueueStandInSilence(5) != nil {
		t.Fatal("silent before any folder start")
	}
	s.armQueueRecall(5)
	first := s.QueueStandInSilence(5)
	if first == nil {
		t.Fatal("the recall did not silence the key's own station")
	}
	if s.QueueStandInSilence(4) != nil {
		t.Fatal("another key's station is silenced")
	}
	s.armQueueRecall(4)
	select {
	case <-first:
	default:
		t.Fatal("a newer folder start left the older stand-in silent")
	}
	if s.QueueStandInSilence(5) != nil || s.QueueStandInSilence(4) == nil {
		t.Fatal("the silence did not move to the newer start's key")
	}
	s.releaseQueueStandIn("test")
	if s.QueueStandInSilence(4) != nil {
		t.Fatal("still silent after the release")
	}
}

// A speaker that refuses the hand-over gets its own station back, and for a
// folder key that station plays the folder: it must not stay silent.
func TestRefusedHandoverEndsTheStandInSilence(t *testing.T) {
	t.Parallel()
	b := &handoverBox{source: nativeRadioSource}
	s := newHandoverServer(t, b)
	s.hushQueueStandIn(5)
	var silentAtPlay atomic.Bool
	s.nativeResumeFn = func(ctx context.Context) bool {
		silentAtPlay.Store(s.QueueStandInSilence(5) != nil)
		return b.playKey(ctx)
	}
	err := s.pushOverNativeStation(t.Context(), "Folder", func() error {
		return s.renderer.PlayURL(t.Context(), "http://192.0.2.20/song.mp3", "Song", "")
	})
	if !errors.Is(err, errNativeStationKept) {
		t.Fatalf("err = %v, want errNativeStationKept", err)
	}
	if got := joined(b.seen()); got != "stop,push,stop,push,play" {
		t.Fatalf("speaker saw %q", got)
	}
	if silentAtPlay.Load() {
		t.Fatal("the station put back was still a silent stand-in")
	}
}
