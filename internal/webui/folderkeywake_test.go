// A folder key pressed on a sleeping speaker.
//
// Field (Portable, v1.15.0): a preset key holding a music folder, started
// while the speaker was in standby, first played the speaker's previous
// station at its own level for about five seconds, then the folder began. The
// hardware key path woke the speaker with the plain wake; the queue start
// after it found the speaker awake and had nothing left to mute. The key now
// takes the muted wake for a new play (newplaywake.go), the way the app's
// recall of the same key always did.

package webui

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
	"github.com/JRpersonal/streborn/internal/upnp"
)

// levelAtPushRenderer is the speaker's AVTransport: it notes the level the
// speaker was at when each track was handed over, and once the track plays
// the speaker reports it. fail refuses every hand-over.
type levelAtPushRenderer struct {
	box  *fakeWakingBox
	fail bool

	mu     sync.Mutex
	atPush []int
}

func (r *levelAtPushRenderer) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	action := req.Header.Get("SOAPACTION")
	switch {
	case strings.Contains(action, "#SetAVTransportURI"):
		r.box.mu.Lock()
		lvl := r.box.level
		r.box.mu.Unlock()
		r.mu.Lock()
		r.atPush = append(r.atPush, lvl)
		r.mu.Unlock()
		if r.fail {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
	case strings.Contains(action, "#Play") && !r.fail:
		r.box.play(nowPlayingSnapshot{Source: "UPNP", ItemName: "Song 0", Location: "folder-track", PlayStatus: "PLAY_STATE"})
	}
	w.WriteHeader(http.StatusOK)
}

func (r *levelAtPushRenderer) levels() []int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]int(nil), r.atPush...)
}

// folderKeyWakeServer is a server with folder key 5 on a speaker scripted by
// box. The speaker was switched off at level 28, and its firmware comes back
// at its own level 40 when it is woken, the way a preset recall on a sleeping
// speaker brings the speaker's own level back.
func folderKeyWakeServer(t *testing.T, box *fakeWakingBox, rend *levelAtPushRenderer) *Server {
	t.Helper()
	s := newWakingServer(t, box)
	play, _ := newPlayTestServer(t)
	srv := httptest.NewServer(rend)
	t.Cleanup(srv.Close)
	s.queue, s.presets = play.queue, play.presets
	s.renderer = &upnp.Renderer{ControlURL: srv.URL, Client: srv.Client()}
	s.queueHostAnswers = func(context.Context, string) bool { return true }
	t.Cleanup(func() { s.stopQueue("test cleanup") })
	s.queueInZoneFn = func() bool { return false }
	s.nowPlayingFn = func() (string, time.Duration, time.Duration, bool) {
		return "PLAY_STATE", time.Second, 3 * time.Minute, false
	}
	s.boxNowReadFn = func(context.Context) (*boxapi.NowPlaying, error) { return wakingBoxNowPlaying(box.state()), nil }
	s.nativeStopFn = func(context.Context) bool {
		box.play(nowPlayingSnapshot{Source: "UPNP", PlayStatus: "STOP_STATE"})
		return true
	}
	wake := s.newPlayWakeFn
	s.newPlayWakeFn = func(ctx context.Context) error {
		err := wake(ctx)
		box.setLevel(40)
		return err
	}
	// The plain wake the key used to take: the same power-on, with nothing
	// that mutes it, and nothing at all for an awake speaker.
	s.plainWakeFn = func(ctx context.Context) error {
		if box.state().Source != "STANDBY" {
			return nil
		}
		return s.newPlayWakeFn(ctx)
	}
	s.noteAwakeLevel(28)
	seedFolderKey(t, s, 5, "Folder", resumeTracks(2))
	return s
}

func pressFolderKey(t *testing.T, s *Server) {
	t.Helper()
	if !s.RecallSlotPress(context.Background(), 5, SlotPress{At: time.Now()}) {
		t.Fatal("the folder key's press was not claimed")
	}
}

func assertMutedAtPush(t *testing.T, box *fakeWakingBox, rend *levelAtPushRenderer) {
	t.Helper()
	box.mu.Lock()
	wakes := box.wakes
	box.mu.Unlock()
	if wakes != 1 {
		t.Fatalf("woke %d times, want once", wakes)
	}
	at := rend.levels()
	if len(at) == 0 {
		t.Fatal("the folder's first track was never handed to the speaker")
	}
	if at[0] != 0 {
		t.Fatalf("the speaker was at %d when the first track was handed over, want 0: its previous station was heard (writes %v)",
			at[0], box.levelWrites())
	}
}

// The field case: the previous station is not heard, and the level before
// standby comes back once the folder's first track was handed over, not the
// level the firmware woke at.
func TestFolderKeyFromStandbyKeepsThePreviousStationSilent(t *testing.T) {
	t.Parallel()
	box := &fakeWakingBox{level: 28}
	rend := &levelAtPushRenderer{box: box}
	s := folderKeyWakeServer(t, box, rend)

	pressFolderKey(t, s)
	assertMutedAtPush(t, box, rend)
	waitForLevel(t, box, 28)
	if !s.queue.isActive() {
		t.Fatal("the folder's queue is gone after the muted wake")
	}
}

// With a start volume the folder comes back at the start volume, in the
// restore's one write (startvolume.go, #2181).
func TestFolderKeyFromStandbyComesBackAtTheStartVolume(t *testing.T) {
	t.Parallel()
	box := &fakeWakingBox{level: 28}
	rend := &levelAtPushRenderer{box: box}
	s := folderKeyWakeServer(t, box, rend)
	s.startVolumePath = filepath.Join(t.TempDir(), "start-volume")
	if err := os.WriteFile(s.startVolumePath, []byte("12"), 0o644); err != nil {
		t.Fatal(err)
	}

	pressFolderKey(t, s)
	assertMutedAtPush(t, box, rend)
	waitForLevel(t, box, 12)
	for _, w := range box.levelWrites() {
		if w != 0 && w != 12 {
			t.Fatalf("level writes %v, want only the mute and the start volume", box.levelWrites())
		}
	}
}

// A folder that cannot be started still gets its level back: a failed start
// never leaves the speaker muted.
func TestFolderKeyFromStandbyPutsTheLevelBackWhenTheStartFails(t *testing.T) {
	t.Parallel()
	box := &fakeWakingBox{level: 28}
	rend := &levelAtPushRenderer{box: box, fail: true}
	s := folderKeyWakeServer(t, box, rend)

	pressFolderKey(t, s)
	assertMutedAtPush(t, box, rend)
	waitForLevel(t, box, 28)
}

// A key pressed on a speaker that is already playing is not muted and not
// woken: the level is the listener's.
func TestFolderKeyOnAnAwakeSpeakerLeavesTheLevelAlone(t *testing.T) {
	t.Parallel()
	box := &fakeWakingBox{level: 28, awake: true, item: oldStation}
	rend := &levelAtPushRenderer{box: box}
	s := folderKeyWakeServer(t, box, rend)

	pressFolderKey(t, s)
	if box.wakes != 0 {
		t.Fatalf("woke an awake speaker %d times", box.wakes)
	}
	if w := box.levelWrites(); len(w) != 0 {
		t.Fatalf("level writes %v on an awake speaker, want none", w)
	}
	if at := rend.levels(); len(at) == 0 || at[0] != 28 {
		t.Fatalf("levels at the hand-over %v, want the listener's 28", at)
	}
}
