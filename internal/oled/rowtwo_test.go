package oled

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// A tap followed by a hold saves onto the key's second row; the screens name
// it by the key drawn twice, within the big line's width, and the outcome reaches the held-key session of that key.
func TestRowTwoNotices(t *testing.T) {
	held := KeyHeldRowTwo(1)
	if held.Kind != NoticeKeyHeld || held.Key != 1 || !held.Twice || held.Line1 != "SAVING…" || held.Line2 != "" {
		t.Fatalf("held screen = %+v", held)
	}
	saved := SavedOnRowTwo(6, "Jens Chill")
	if saved.Kind != NoticeSavedByKey || saved.Key != 6 || !saved.Twice || saved.Line1 != "SAVED" || saved.Line2 != "Jens Chill" {
		t.Fatalf("saved notice = %+v", saved)
	}
	dup := AlreadyOnKey(8)
	if dup.Key != 2 || dup.Line1 != "ALREADY ON" || dup.Line2 != "Key 2, twice" {
		t.Fatalf("row-2 duplicate notice = %+v", dup)
	}
	if n := AlreadyOnKey(3); n.Key != 3 || n.Line1 != "ON KEY 3" {
		t.Fatalf("row-1 duplicate notice changed: %+v", n)
	}
	moved := MovedToRowTwo(3, 8, "")
	if moved.Kind != NoticeSwapped || moved.Key != 3 || moved.Line1 != "SAVED" || moved.Line2 != "Key 2, twice: empty" {
		t.Fatalf("moved notice = %+v", moved)
	}
	swapped := MovedToRowTwo(3, 2, "Radio One")
	if swapped.Line2 != "Old one now on 2" {
		t.Fatalf("swapped notice = %+v", swapped)
	}
	if n := MovedToRowTwo(3, 2, ""); n.Line2 != "Key 2 now empty" {
		t.Fatalf("emptied row-1 notice = %+v", n)
	}
	for _, n := range []Notice{held, saved, dup, moved, swapped, MovedToRowTwo(6, 12, "x")} {
		assertNoticeLinesFit(t, n)
	}
	s := &heldSession{key: 6, screen: KeyHeldRowTwo(6)}
	if !s.takes(saved) || !s.takes(NotSaved(6)) || !s.takes(dup) {
		t.Fatal("the row-2 outcomes must reach the held-key session of the key")
	}
}

// The row-2 held screen runs as the same session a plain held key does.
func TestKeyHoldRowTwoSession(t *testing.T) {
	r := newSessionRig()
	r.tick = once(600*time.Millisecond, func() { r.post(SavedOnRowTwo(1, "Jens Chill")) })
	r.holdStartScreen(1, r.now(), KeyHeldRowTwo(1))
	r.drain()
	if r.sessions != 1 || len(r.kinds) != 2 || r.kinds[0] != NoticeKeyHeld || r.kinds[1] != NoticeSavedByKey {
		t.Fatalf("sessions %d, panel showed %v", r.sessions, r.kinds)
	}
	if len(r.shown) != 0 {
		t.Fatalf("the outcome also showed as a separate notice: %v", r.kinds)
	}
}

// Every notice that can be about a second-row slot shows its key twice and
// says no number for it; where the symbol is another key, the small line names
// the slot in words. None says 11 to 66, 7 to 12, "2x" or "×2" (#3042).
func TestRowTwoIsDrawnAsTwoKeys(t *testing.T) {
	old := regexp.MustCompile(`\d{2}|[7-9]|2[xX×]|×2`)
	for key := 1; key <= 6; key++ {
		slot := key + 6
		words := "ey " + strconv.Itoa(key) + ", twice"
		for what, n := range map[string]Notice{
			"held":             KeyHeldRowTwo(key),
			"saved":            SavedOnRowTwo(key, "Radio"),
			"saved by the app": SavedFromApp(slot),
			"already on":       AlreadyOnKey(slot),
			"moved here":       MovedToRowTwo(key, 1, "Radio"),
			"folder moved":     FolderMoved(slot),
			"plays":            PresetPlayingRowTwo(key, "Radio"),
			"plays, no name":   PresetPlayingRowTwo(key, ""),
		} {
			if n.Key != key || !n.Twice {
				t.Errorf("%s on slot %d: the symbol shows key %d, twice %v", what, slot, n.Key, n.Twice)
			}
			if strings.ContainsAny(n.Line1, "0123456789") || old.MatchString(n.Line2+n.Line3) {
				t.Errorf("%s on slot %d: %q / %q says a number the symbol says already", what, slot, n.Line1, n.Line2)
			}
			if n.Kind != NoticePreset {
				assertNoticeLinesFit(t, n)
			}
		}
		if n := AlreadyOnKey(slot); !strings.Contains(n.Line2, words) {
			t.Errorf("already on slot %d: %q does not name it", slot, n.Line2)
		}
		for what, n := range map[string]Notice{
			"moved from":            MovedToRowTwo(1, slot, "Radio"),
			"moved from, emptied":   MovedToRowTwo(1, slot, ""),
			"swapped with":          Swapped(1, slot, "Radio"),
			"swapped with, emptied": Swapped(1, slot, ""),
		} {
			if !strings.Contains(n.Line2, words) || strings.HasSuffix(n.Line2, "…") || old.MatchString(n.Line1+" "+n.Line2) {
				t.Errorf("%s slot %d: %q / %q does not name it", what, slot, n.Line1, n.Line2)
			}
			assertNoticeLinesFit(t, n)
		}
	}
	for _, n := range []Notice{SavedByKey(1, "Radio"), SavedFromApp(6), Swapped(1, 7, "Radio"), PresetPlaying(3, "Radio"), AlreadyOnKey(3), FolderMoved(3)} {
		if n.Twice {
			t.Errorf("%s about a key pressed once shows it twice", n.Kind)
		}
	}
}

// The pair is the single key's own shape two times, a dark column apart and
// centred on the panel, and the badge sits at the second key's corner.
func TestThePairIsTheKeyDrawnTwice(t *testing.T) {
	for key := 1; key <= 6; key++ {
		one, two := make([]byte, FrameSize), make([]byte, FrameSize)
		newNoticeRenderer(PresetPlaying(key, "Radio")).frame(1, one)
		newNoticeRenderer(PresetPlayingRowTwo(key, "Radio")).frame(1, two)
		left := (Width - 2*keySize - keyGap) / 2
		for y := iconY + 3; y < iconY+3+keySize; y++ {
			for x := 0; x < keySize; x++ {
				want := one[y*Width+iconX+3+x]
				if a, b := two[y*Width+left+x], two[y*Width+left+keySize+keyGap+x]; a != want || b != want {
					t.Fatalf("key %d at %d,%d: %d and %d, the single key has %d", key, x, y, a, b, want)
				}
			}
			if two[y*Width+left+keySize] != 0 {
				t.Fatalf("key %d: the keys touch at row %d", key, y)
			}
		}
	}
	shift := (keySize + keyGap) / 2
	for _, n := range []Notice{SavedOnRowTwo(1, "Radio"), AlreadyOnKey(7), FolderMoved(7), KeyHeldRowTwo(1)} {
		buf := make([]byte, FrameSize)
		newNoticeRenderer(n).frame(1, buf)
		if levelAt(buf, badgeCX+shift+6, badgeCY) != 15 {
			t.Errorf("%s: no badge at the second key's corner", n.Kind)
		}
	}
}

// Renders every screen about a key pressed twice, next to the single key's, as
// PNGs at the panel's resolution:
//
//	STR_DISPLAY_PNG_DIR=$PWD/docs/images/display/keys go test ./internal/oled -run KeyCapsDisplayPNG
func TestRenderKeyCapsDisplayPNG(t *testing.T) {
	dir := os.Getenv("STR_DISPLAY_PNG_DIR")
	if dir == "" {
		t.Skip("STR_DISPLAY_PNG_DIR not set")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, n := range map[string]Notice{
		"held-once":     KeyHeld(1),
		"held":          KeyHeldRowTwo(1),
		"saved-once":    SavedByKey(1, "Radio One"),
		"saved":         SavedOnRowTwo(1, "Radio One"),
		"app-once":      SavedFromApp(6),
		"app":           SavedFromApp(12),
		"plays-once":    PresetPlaying(4, "Radio One"),
		"plays":         PresetPlayingRowTwo(4, "Radio One"),
		"plays-long":    PresetPlayingRowTwo(1, "Classical mornings with live concerts"),
		"already-once":  AlreadyOnKey(4),
		"already":       AlreadyOnKey(10),
		"swapped":       Swapped(5, 10, "Radio Two"),
		"swapped-empty": Swapped(5, 10, ""),
		"moved":         MovedToRowTwo(1, 2, "Radio Two"),
		"moved-row2":    MovedToRowTwo(1, 8, "Radio Two"),
		"folder-once":   FolderMoved(4),
		"folder":        FolderMoved(10),
	} {
		buf := make([]byte, FrameSize)
		newNoticeRenderer(n).frame(0.6, buf)
		writePNG(t, filepath.Join(dir, name+".png"), buf, 4)
	}
}
