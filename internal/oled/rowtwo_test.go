package oled

import (
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// A tap followed by a hold saves onto the key's second row; the screens name
// the slot 11 to 66, within the big line's width, and the
// outcome reaches the held-key session of that key.
func TestRowTwoNotices(t *testing.T) {
	held := KeyHeldRowTwo(1)
	if held.Kind != NoticeKeyHeld || held.Key != 1 || held.Line1 != "KEY 11" || held.Line2 != "Saving…" {
		t.Fatalf("held screen = %+v", held)
	}
	saved := SavedOnRowTwo(6, "Jens Chill")
	if saved.Kind != NoticeSavedByKey || saved.Key != 6 || saved.Line1 != "SAVED 66" || saved.Line2 != "Jens Chill" {
		t.Fatalf("saved notice = %+v", saved)
	}
	dup := AlreadyOnKey(8)
	if dup.Key != 2 || dup.Line1 != "ON 22" {
		t.Fatalf("row-2 duplicate notice = %+v", dup)
	}
	if n := AlreadyOnKey(3); n.Key != 3 || n.Line1 != "ON KEY 3" {
		t.Fatalf("row-1 duplicate notice changed: %+v", n)
	}
	moved := MovedToRowTwo(3, 8, "")
	if moved.Kind != NoticeSwapped || moved.Key != 3 || moved.Line1 != "SAVED 33" || moved.Line2 != "22 now empty" {
		t.Fatalf("moved notice = %+v", moved)
	}
	swapped := MovedToRowTwo(3, 2, "Radio One")
	if swapped.Line2 != "Old one on 2" {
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

// Every notice that can be about a second-row slot names it 11 to 66, with the
// key to press on the icon, and none says 7 to 12, "2x" or "×2" (#3042).
func TestRowTwoIsNamedElevenToSixtySix(t *testing.T) {
	old := regexp.MustCompile(`\b([7-9]|1[02])\b|2[xX×]|×2`)
	for key := 1; key <= 6; key++ {
		name, slot := strconv.Itoa(key*11), key+6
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
			if n.Key != key {
				t.Errorf("%s on slot %d: the icon shows %d, want key %d", what, slot, n.Key, key)
			}
			if !strings.Contains(n.Line1, name) {
				t.Errorf("%s on slot %d: %q does not name %s", what, slot, n.Line1, name)
			}
			if n.Kind != NoticePreset {
				assertNoticeLinesFit(t, n)
			}
		}
		for what, n := range map[string]Notice{
			"moved from":            MovedToRowTwo(1, slot, "Radio"),
			"moved from, emptied":   MovedToRowTwo(1, slot, ""),
			"swapped with":          Swapped(1, slot, "Radio"),
			"swapped with, emptied": Swapped(1, slot, ""),
		} {
			if !strings.Contains(n.Line2, name) || old.MatchString(n.Line1+" "+n.Line2) {
				t.Errorf("%s slot %d: %q / %q does not name %s", what, slot, n.Line1, n.Line2, name)
			}
			assertNoticeLinesFit(t, n)
		}
	}
	if n := PresetPlayingRowTwo(1, "WDR 2"); n.Line1 != "11: WDR 2" {
		t.Errorf("playing line = %q", n.Line1)
	}
}
