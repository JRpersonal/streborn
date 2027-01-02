package main

import (
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/boxlog"
	"github.com/JRpersonal/streborn/internal/boxurl"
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
		{"something else started", func(r *swapRig) {
			r.hs.userPlayedSince = func(time.Time) bool { return true }
		}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newSwapRig(t)
			var restored []int
			r.hs.restoreKey = func(slot int) bool { restored = append(restored, slot); return true }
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
