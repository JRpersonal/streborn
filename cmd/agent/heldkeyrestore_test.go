package main

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/boxlog"
	"github.com/JRpersonal/streborn/internal/boxurl"
	"github.com/JRpersonal/streborn/internal/marge"
	"github.com/JRpersonal/streborn/internal/oled"
	"github.com/JRpersonal/streborn/internal/webui"
)

// A refused store leaves the playing station on the speaker's own key. The key
// is put back once, without another word on the display, unless something newer
// was pressed or started.
func TestRefusedStorePutsTheSpeakersKeyBack(t *testing.T) {
	for _, tc := range []struct {
		name string
		prep func(r *swapRig)
		want int
	}{
		{"nothing newer", func(*swapRig) {}, 1},
		{"another key pressed", func(r *swapRig) {
			r.during = func() {
				r.during = nil
				r.press("PRESET_2", boxlog.ProducerConsole, boxlog.OriginTrace, 1000)
			}
		}, 0},
		{"the hold's own line after its store", func(r *swapRig) {
			r.during = func() {
				r.during = nil
				r.press("PRESET_4", boxlog.ProducerConsole, boxlog.OriginStats, 700)
			}
		}, 1},
		{"something else started", func(r *swapRig) {
			r.hs.userPlayedSince = func(time.Time) bool { return true }
		}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newSwapRig(t)
			var restored []int
			r.hs.restoreKeys = func(item marge.HeldItem) []int { restored = append(restored, item.Slot); return restored }
			r.press("PRESET_4", boxlog.ProducerConsole, boxlog.OriginTrace, -1500)
			tc.prep(r)
			r.wantRefused(key1Radio(4))
			if len(restored) != tc.want {
				t.Fatalf("restored %v, want %d", restored, tc.want)
			}
			if tc.want == 0 {
				return
			}
			own := webui.OrionStationLocation(boxurl.StreamSlot(4), "Nickelback Radio", "")
			if err := r.keep(heldRadio(4, own, "Nickelback Radio")); err != nil {
				t.Fatal(err)
			}
			for _, n := range r.notices.get() {
				if n.Kind == oled.NoticeSavedByKey {
					t.Fatalf("the write-back was shown as a save: %+v", n)
				}
			}
			if len(restored) != 1 {
				t.Fatalf("the echo asked for another write: %v", restored)
			}
		})
	}
}

// The other two refusals leave the item on the speaker's key as well.
func TestEveryRefusalPutsTheSpeakersKeyBack(t *testing.T) {
	t.Run("main speaker", func(t *testing.T) {
		r := newSwapRig(t)
		n := 0
		r.hs.restoreKeys = func(marge.HeldItem) []int { n++; return nil }
		r.hs.masterNear = func(time.Time, time.Duration) (time.Duration, string, string, bool) {
			return 0, "PRESET_4", "main", true
		}
		r.press("PRESET_4", boxlog.ProducerIRRemote, boxlog.OriginTrace, -1500)
		if err := r.keep(key1Radio(4)); !errors.Is(err, errMainSpeakerOverrides) || n != 1 {
			t.Fatalf("err %v, %d repairs", err, n)
		}
	})
	t.Run("tap and hold", func(t *testing.T) {
		l := newLateRig(t)
		var restored []int
		l.hs.restoreKeys = func(item marge.HeldItem) []int { restored = append(restored, item.Slot); return nil }
		l.tapKey4()
		l.to(2300)
		if err := l.keep(4); !errors.Is(err, errTapHoldRowTwo) || fmt.Sprint(restored) != "[4]" {
			t.Fatalf("err %v, repaired %v, want key 4 once", err, restored)
		}
	})
}

// A key under its own number that still names another station missed a write.
func TestReconcileRewritesAKeyWithAnotherStationsName(t *testing.T) {
	d := newDropRig(t)
	d.box.set(func() {
		d.box.source, d.box.status = "INVALID_SOURCE", ""
		for slot := 1; slot <= 6; slot++ {
			name := fmt.Sprint("Key ", slot)
			if slot == 2 {
				name = "Key 5"
			}
			d.box.keys[slot] = webui.OrionStationLocation(boxurl.StreamSlot(slot), name, "")
		}
	})
	d.r.reconcileOnce(false)
	d.expect(t, 1, 0)
	d.r.reconcileOnce(false)
	d.expect(t, 1, 0)
}

func TestSpeakerKeysToRestore(t *testing.T) {
	orig := fetchBoxPresetsFullFn
	t.Cleanup(func() { fetchBoxPresetsFullFn = orig })
	loc := func(slot int) string { return webui.OrionStationLocation(boxurl.StreamSlot(slot), "1LIVE", "") }
	all := []boxPresetEntry{{Slot: 1, Location: loc(1)}, {Slot: 2, Location: loc(1)}, {Slot: 3, Location: loc(3)},
		{Slot: 4, Location: "http://127.0.0.1:8888/spotify/stream-4.ogg"}}
	// Key 1 and another key were swapped while 1LIVE played from key 1.
	swapped := holdTestStore(t)
	if err := swapped.SwapSlots(1, 4); err != nil {
		t.Fatal(err)
	}
	same := holdTestStore(t)
	for _, tc := range []struct {
		name  string
		list  []boxPresetEntry
		held  int
		moved bool
		want  string
	}{
		{"the held key has the station", all, 2, false, "[2]"},
		{"and its own key lost it", all[1:], 2, false, "[2 1]"},
		{"only its own key is wrong", all[2:], 3, false, "[1]"},
		{"nothing wrong", all, 3, false, "[]"},
		{"its own key held", all, 1, false, "[]"},
		{"its old key held after a swap", all, 1, true, "[1]"},
		{"a Spotify key kept", all, 4, false, "[]"},
		{"an empty list", nil, 2, false, "[]"},
	} {
		fetchBoxPresetsFullFn = func(string) ([]boxPresetEntry, error) { return tc.list, nil }
		store := same
		if tc.moved {
			store = swapped
		}
		if got := fmt.Sprint(speakerKeysToRestore("box", store, key1Radio(tc.held))); got != tc.want {
			t.Errorf("%s: %s, want %s", tc.name, got, tc.want)
		}
	}
}

// The list is read once; every wrong key is written with the refused item, and
// only the keys that were written are named.
func TestSpeakerKeyRestorer(t *testing.T) {
	orig := fetchBoxPresetsFullFn
	t.Cleanup(func() { fetchBoxPresetsFullFn = orig })
	reads := 0
	fetchBoxPresetsFullFn = func(host string) ([]boxPresetEntry, error) {
		if reads++; host != "box" {
			t.Errorf("asked %q", host)
		}
		return []boxPresetEntry{{Slot: 2, Location: key1Radio(2).Location}}, nil
	}
	item := key1Radio(2)
	var asked []int
	restore := speakerKeyRestorer("box", holdTestStore(t), func(slot int, source, location string) bool {
		if source != item.Source || location != item.Location {
			t.Errorf("key %d: wrote for %q %q", slot, source, location)
		}
		asked = append(asked, slot)
		return slot == 1
	})
	if got := restore(item); fmt.Sprint(asked, got, reads) != "[2 1] [1] 1" {
		t.Fatalf("asked %v, written %v, %d reads", asked, got, reads)
	}
}
