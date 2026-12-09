package webui

import (
	"context"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/JRpersonal/streborn/internal/presets"
)

// #2269: the "Rush favorites" playlist was saved on key 8 with Repeat-one on
// in the Library. Pressing the key played it with repeat off (a folder key
// stored no repeat and dropped a sticky Repeat-one), while its Recently-played
// card looped. Decided: the key keeps the mode it was saved with.

func twoTrackFolderKey(slot int) presets.Preset {
	return presets.Preset{Slot: slot, Type: "queue", Name: "Rush favorites",
		Items: []presets.PresetItem{{URL: "http://192.0.2.10/1.mp3"}, {URL: "http://192.0.2.10/2.mp3"}}}
}

func TestFolderKeyPlayModeKeepsTheModeTheKeyWasSavedWith(t *testing.T) {
	s := &Server{playModePath: filepath.Join(t.TempDir(), "play-mode")}
	// The Library has moved on since the save: shuffle on, repeat all.
	withPlayMode(t, s, "shuffle=1 repeat=all\n")
	for _, tc := range []struct {
		shuffle bool
		mode    string
		want    repeatMode
	}{
		{false, "off", repeatOff},
		{true, "all", repeatAll},
	} {
		key := twoTrackFolderKey(8)
		key.Shuffle, key.RepeatMode = tc.shuffle, tc.mode
		sh, rep := s.folderKeyPlayMode(key)
		if sh != tc.shuffle || rep != tc.want {
			t.Errorf("saved with shuffle=%v repeat=%q: plays shuffle=%v repeat=%s, want shuffle=%v repeat=%s",
				tc.shuffle, tc.mode, sh, rep, tc.shuffle, tc.want)
		}
	}
}

// Jens on #2403: a folder or playlist key saved with Repeat-one plays the
// whole folder on a loop, not its first song over and over. A one-track key
// keeps Repeat-one, where it means the song itself.
func TestFolderKeySavedWithRepeatOnePlaysTheFolderOnALoop(t *testing.T) {
	s := &Server{playModePath: filepath.Join(t.TempDir(), "play-mode")}
	withPlayMode(t, s, "shuffle=0 repeat=off\n")
	for _, mode := range []string{"one", "ONE "} {
		key := twoTrackFolderKey(8)
		key.Shuffle, key.RepeatMode = true, mode
		if sh, rep := s.folderKeyPlayMode(key); !sh || rep != repeatAll {
			t.Errorf("folder key saved with %q: shuffle=%v repeat=%s, want shuffle and all", mode, sh, rep)
		}
	}
	one := twoTrackFolderKey(8)
	one.Items, one.RepeatMode = one.Items[:1], "one"
	if _, rep := s.folderKeyPlayMode(one); rep != repeatOne {
		t.Fatalf("one-track key saved with one: repeat=%s, want one", rep)
	}
}

// A key saved before keys kept a mode, or with a value nobody knows, plays
// as it always did: the sticky mode, without Repeat-one for a folder.
func TestFolderKeyWithoutAModeOfItsOwnFollowsTheStickyMode(t *testing.T) {
	s := &Server{playModePath: filepath.Join(t.TempDir(), "play-mode")}
	withPlayMode(t, s, "shuffle=1 repeat=one\n")
	for _, mode := range []string{"", "sometimes"} {
		key := twoTrackFolderKey(8)
		key.RepeatMode = mode
		if sh, rep := s.folderKeyPlayMode(key); !sh || rep != repeatOff {
			t.Errorf("repeat_mode %q: shuffle=%v repeat=%s, want the sticky shuffle and repeat off", mode, sh, rep)
		}
	}
}

// The press and the key's Recently-played card (which recalls the key) start
// the folder with the key's mode, and the Library's sticky mode is left as
// it was.
func TestAppRecallOfAFolderKeyPlaysWithTheKeysMode(t *testing.T) {
	o := &offProbes{serves: true, hostAnswers: true}
	s, _ := offPlayServer(t, o)
	withPlayMode(t, s, "shuffle=1 repeat=all\n")
	key := offFolderKey(8, "MinimServer")
	key.Shuffle, key.RepeatMode = false, "one"
	if len(key.Items) < 2 {
		t.Fatalf("the test key needs a folder of several tracks, has %d", len(key.Items))
	}
	if err := s.presets.SetSlot(key); err != nil {
		t.Fatal(err)
	}
	if _, ref := s.playSlot(context.Background(), 8); ref != nil {
		t.Fatalf("the folder key was refused: %+v", ref)
	}
	// Saved with Repeat-one, the folder plays on a loop as a whole, in order.
	if snap := s.queue.snapshot(); snap.Repeat != "all" || snap.Shuffle {
		t.Fatalf("repeat=%s shuffle=%v, want the whole folder on a loop in order", snap.Repeat, snap.Shuffle)
	}
	if sh, rep, _ := s.loadPlayMode(); !sh || rep != repeatAll {
		t.Fatalf("sticky mode = shuffle %v repeat %s, want the Library's own mode untouched", sh, rep)
	}
}

// "Save to key" sends the Library's mode; the store keeps it in its stored
// form, and a value it does not know as none.
func TestFolderKeySaveStoresItsRepeatMode(t *testing.T) {
	for _, tc := range []struct{ sent, want string }{
		{`,"repeat_mode":"one"`, "one"},
		{`,"repeat_mode":"All"`, "all"},
		{`,"repeat_mode":"sometimes"`, ""},
		{``, ""},
	} {
		s := newSaveGateServer(t)
		body := `{"name":"Rush favorites","type":"queue","shuffle":true` + tc.sent + `,"items":[{"url":"http://192.0.2.10/1.mp3"}]}`
		if w := putPreset(t, s, 8, body); w.Code != http.StatusOK {
			t.Fatalf("%s: status %d (%s)", tc.sent, w.Code, w.Body.String())
		}
		p, ok := s.presets.Get(8)
		if !ok || p.RepeatMode != tc.want || !p.Shuffle {
			t.Errorf("sent %q: stored %+v, want repeat_mode %q with shuffle", tc.sent, p, tc.want)
		}
	}
}

// Saving the folder that plays (a hold on a key, the app's hold-to-save)
// keeps the mode it plays with.
func TestLiveFolderSaveKeepsTheModeItPlaysWith(t *testing.T) {
	s := queueSaveTestServer(t)
	s.queue.load(queueSaveTracks, 0, true, repeatOne)
	s.queueFolder = recentCardCtx{key: "queue:uuid:abc:64$1", name: "Abbey Road"}
	p, ok := s.LiveQueuePreset(4)
	if !ok || !p.Shuffle || p.RepeatMode != "one" {
		t.Fatalf("live folder preset = shuffle %v repeat_mode %q ok=%v, want shuffle and one", p.Shuffle, p.RepeatMode, ok)
	}

	// The folder a key started, saved onto another key, carries the mode it
	// plays with now, not the one the first key was saved with.
	key := seedFolderKey(t, s, 2, "Abbey Road", queueSaveTracks)
	key.RepeatMode = "all"
	if err := s.presets.SetSlot(key); err != nil {
		t.Fatal(err)
	}
	s.queueFolder = slotQueueCard(2, key)
	s.queue.setRepeat(repeatOff)
	p, ok = s.LiveQueuePreset(4)
	if !ok || p.RepeatMode != "off" {
		t.Fatalf("copy of key 2 = repeat_mode %q ok=%v, want the live off", p.RepeatMode, ok)
	}
}

// A hold on the key of the folder that plays, saved before keys kept a mode,
// is a save that gives the key its mode, not "already on this key".
func TestHoldOnAKeyWithoutAModeStampsIt(t *testing.T) {
	a := twoTrackFolderKey(3)
	b := a
	b.RepeatMode = "all"
	if samePresetItems(a, b) {
		t.Fatal("a key without a mode and one with repeat all count as the same save")
	}
	a.RepeatMode = "ALL"
	if !samePresetItems(a, b) {
		t.Fatal("the same mode in another spelling counts as a change")
	}
}
