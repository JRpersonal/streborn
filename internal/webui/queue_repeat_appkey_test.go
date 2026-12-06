package webui

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/JRpersonal/streborn/internal/presets"
)

// The app's recall of a folder key starts with the sticky play mode, the same
// as the hardware key; it used to start with repeat off every time (#1765).
func TestAppRecallOfAFolderKeyKeepsTheStickyRepeat(t *testing.T) {
	o := &offProbes{serves: true, hostAnswers: true}
	s, _ := offPlayServer(t, o)
	withPlayMode(t, s, "shuffle=0 repeat=all\n")
	key := offFolderKey(5, "MinimServer")
	if err := s.presets.SetSlot(key); err != nil {
		t.Fatal(err)
	}
	if _, ref := s.playSlot(context.Background(), 5); ref != nil {
		t.Fatalf("the folder key was refused: %+v", ref)
	}
	snap := s.queue.snapshot()
	if snap.Repeat != "all" || snap.Shuffle {
		t.Fatalf("repeat=%s shuffle=%v, want the sticky repeat all and shuffle off", snap.Repeat, snap.Shuffle)
	}
}

// Without a sticky mode the key's stored shuffle and repeat off still apply.
func TestAppRecallOfAFolderKeyWithoutStickyModeUsesTheKey(t *testing.T) {
	o := &offProbes{serves: true, hostAnswers: true}
	s, _ := offPlayServer(t, o)
	s.playModePath = filepath.Join(t.TempDir(), "play-mode") // never written
	key := offFolderKey(5, "MinimServer")
	key.Shuffle = true
	if err := s.presets.SetSlot(key); err != nil {
		t.Fatal(err)
	}
	if _, ref := s.playSlot(context.Background(), 5); ref != nil {
		t.Fatalf("the folder key was refused: %+v", ref)
	}
	snap := s.queue.snapshot()
	if snap.Repeat != "off" || !snap.Shuffle {
		t.Fatalf("repeat=%s shuffle=%v, want the key's shuffle and repeat off", snap.Repeat, snap.Shuffle)
	}
}

// The folder key's play mode helper is the one place both recalls ask.
func TestFolderKeyPlayModePrefersTheStickyMode(t *testing.T) {
	s := &Server{playModePath: filepath.Join(t.TempDir(), "play-mode")}
	if sh, rep := s.folderKeyPlayMode(presets.Preset{Shuffle: true}); !sh || rep != repeatOff {
		t.Fatalf("no sticky mode: shuffle=%v repeat=%s", sh, rep)
	}
	withPlayMode(t, s, "shuffle=1 repeat=all\n")
	if sh, rep := s.folderKeyPlayMode(presets.Preset{}); !sh || rep != repeatAll {
		t.Fatalf("sticky mode: shuffle=%v repeat=%s", sh, rep)
	}
}

// #2269: Repeat-one chosen in the Library, then "+ Save to key" on a folder of
// 93 albums. The key stores no repeat, yet every press played the folder's
// first song on a loop, because the sticky Repeat-one carried over. A key that
// holds a folder starts with repeat off instead; a one-track key keeps it.
func TestFolderKeyPlayModeDropsRepeatOneForAFolder(t *testing.T) {
	s := &Server{playModePath: filepath.Join(t.TempDir(), "play-mode")}
	withPlayMode(t, s, "shuffle=1 repeat=one\n")
	folder := presets.Preset{Type: "queue", Items: []presets.PresetItem{{URL: "http://192.0.2.10/1.mp3"}, {URL: "http://192.0.2.10/2.mp3"}}}
	if sh, rep := s.folderKeyPlayMode(folder); !sh || rep != repeatOff {
		t.Fatalf("folder key: shuffle=%v repeat=%s, want the sticky shuffle and repeat off", sh, rep)
	}
	one := presets.Preset{Type: "queue", Items: folder.Items[:1]}
	if _, rep := s.folderKeyPlayMode(one); rep != repeatOne {
		t.Fatalf("one-track key: repeat=%s, want one", rep)
	}
}

// The same through the app's recall of the key: the live queue, which the
// key's "..." view shows, runs the folder with repeat off, and the sticky mode
// the Library toggles show stays Repeat-one for the next Play folder.
func TestAppRecallOfAFolderKeyDoesNotRepeatOneSong(t *testing.T) {
	o := &offProbes{serves: true, hostAnswers: true}
	s, _ := offPlayServer(t, o)
	withPlayMode(t, s, "shuffle=0 repeat=one\n")
	key := offFolderKey(5, "MinimServer")
	if len(key.Items) < 2 {
		t.Fatalf("the test key needs a folder of several tracks, has %d", len(key.Items))
	}
	if err := s.presets.SetSlot(key); err != nil {
		t.Fatal(err)
	}
	if _, ref := s.playSlot(context.Background(), 5); ref != nil {
		t.Fatalf("the folder key was refused: %+v", ref)
	}
	if snap := s.queue.snapshot(); snap.Repeat != "off" {
		t.Fatalf("repeat=%s, want off for a folder key", snap.Repeat)
	}
	if _, rep, _ := s.loadPlayMode(); rep != repeatOne {
		t.Fatalf("sticky repeat=%s, want the Library's Repeat-one kept", rep)
	}
}
