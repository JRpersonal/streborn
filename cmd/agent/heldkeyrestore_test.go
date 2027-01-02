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
			r.hs.restoreKey = func(item marge.HeldItem) bool { restored = append(restored, item.Slot); return true }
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
	r := newSwapRig(t)
	n := 0
	r.hs.restoreKey = func(marge.HeldItem) bool { n++; return true }
	r.hs.masterNear = func(time.Time, time.Duration) (time.Duration, string, string, bool) {
		return 0, "PRESET_4", "main", true
	}
	r.press("PRESET_4", boxlog.ProducerIRRemote, boxlog.OriginTrace, -1500)
	if err := r.keep(key1Radio(4)); !errors.Is(err, errMainSpeakerOverrides) || n != 1 {
		t.Fatalf("err %v, %d repairs", err, n)
	}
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

func TestSpeakerKeyIsForeign(t *testing.T) {
	orig := fetchBoxPresetsFullFn
	t.Cleanup(func() { fetchBoxPresetsFullFn = orig })
	loc := func(slot int) string { return webui.OrionStationLocation(boxurl.StreamSlot(slot), "1LIVE", "") }
	fetchBoxPresetsFullFn = func(string) ([]boxPresetEntry, error) {
		return []boxPresetEntry{{Slot: 1, Location: loc(1)}, {Slot: 2, Location: loc(1)},
			{Slot: 4, Location: "http://127.0.0.1:8888/spotify/stream-4.ogg"}}, nil
	}
	for slot, want := range map[int]bool{1: false, 2: true, 3: false, 4: false} {
		if got := speakerKeyIsForeign("box", slot); got != want {
			t.Errorf("key %d: %v, want %v", slot, got, want)
		}
	}
}
