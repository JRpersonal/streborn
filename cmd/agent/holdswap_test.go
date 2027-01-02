package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/boxlog"
	"github.com/JRpersonal/streborn/internal/boxurl"
	"github.com/JRpersonal/streborn/internal/marge"
	"github.com/JRpersonal/streborn/internal/oled"
	"github.com/JRpersonal/streborn/internal/presets"
	"github.com/JRpersonal/streborn/internal/webui"
)

// swapRig is a hold saver and the real keeper over one store. What the
// speaker plays at the swap is playing; the keys it is written are not.
type swapRig struct {
	*holdRig
	t       *testing.T
	store   *presets.Store
	notices *noticeLog
	keep    marge.PresetKeeper
	swaps   int
	moved   int // what the web server knows about the key that plays
	swapErr error
}

func newSwapRig(t *testing.T) *swapRig {
	keyWriteBacks.Lock()
	keyWriteBacks.bySlot = nil
	keyWriteBacks.Unlock()
	r := &swapRig{holdRig: newHoldRig(t), t: t, store: holdTestStore(t), notices: swapShowNotice(t)}
	r.err = fmt.Errorf("%w (source LOCAL_INTERNET_RADIO)", webui.ErrHoldNotUPnP)
	r.hs.notify = r.notices.add
	r.hs.swapHeld = func(_ context.Context, slot int, held presets.Preset, _, _ string) (webui.HoldSaved, error) {
		if r.swapErr != nil {
			return webui.HoldSaved{}, r.swapErr
		}
		r.swaps++
		old, _ := r.store.Get(slot)
		if err := r.store.SwapSlots(slot, held.Slot); err != nil {
			t.Fatal(err)
		}
		r.moved = slot
		return webui.HoldSaved{Slot: slot, Kind: "stream", Name: held.Name, SwappedWith: held.Slot, SwappedName: old.Name}, nil
	}
	heldGestureSaver.Store(r.hs)
	t.Cleanup(func() { heldGestureSaver.Store(nil) })
	r.keep = newHeldPresetKeeper(r.store, heldLive{movedTo: func(string) int { return r.moved }},
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	return r
}

// key1Radio is what the speaker stores while key 1's own station plays.
func key1Radio(slot int) marge.HeldItem {
	return heldRadio(slot, webui.OrionStationLocation(boxurl.StreamSlot(1), "1LIVE", ""), "1LIVE")
}

func (r *swapRig) wantKeys(want map[int]string) {
	r.t.Helper()
	got := map[int]string{}
	for _, p := range r.store.All() {
		got[p.Slot] = p.Name
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		r.t.Fatalf("keys = %v, want %v\n%s", got, want, r.log.String())
	}
}

// wantRefused stores item and expects the loss-free refusal.
func (r *swapRig) wantRefused(item marge.HeldItem) {
	r.t.Helper()
	if err := r.keep(item); err == nil {
		r.t.Fatal("the speaker's own store must be refused")
	}
}

// The three orders in which a hold's line, its verdict and the speaker's store
// reach STR. Each swaps once, and the store sent again changes nothing.
func TestHeldRadioOnAnotherKeySwaps(t *testing.T) {
	for _, tc := range []struct {
		name string
		hold func(r *swapRig, slot int)
	}{
		{"store between verdict and decision", func(r *swapRig, slot int) {
			r.during = func() {
				r.during = nil
				r.wantRefused(key1Radio(slot))
			}
			r.press(fmt.Sprintf("PRESET_%d", slot), boxlog.ProducerConsole, boxlog.OriginTrace, 0)
			r.gesture(true, 1600)
		}},
		{"store after the decision", func(r *swapRig, slot int) {
			r.press(fmt.Sprintf("PRESET_%d", slot), boxlog.ProducerConsole, boxlog.OriginTrace, 0)
			r.gesture(true, 1600)
			r.now = r.at(1000)
			r.wantRefused(key1Radio(slot))
		}},
		{"store before the line", func(r *swapRig, slot int) {
			r.wantRefused(key1Radio(slot))
			r.now = r.at(700)
			r.press(fmt.Sprintf("PRESET_%d", slot), boxlog.ProducerConsole, boxlog.OriginStats, 0)
			r.fireAfter(holdConfirmAfter)
		}},
	} {
		for _, slot := range []int{4, 3} { // a full and an empty key
			t.Run(fmt.Sprintf("%s, key %d", tc.name, slot), func(t *testing.T) {
				r := newSwapRig(t)
				tc.hold(r, slot)
				want := map[int]string{1: "Nickelback Radio", 4: "1LIVE"}
				if slot == 3 {
					want = map[int]string{3: "1LIVE", 4: "Nickelback Radio"}
				}
				r.wantKeys(want)
				n := r.notices.only(t, oled.NoticeSwapped, slot)
				if n != oled.Swapped(slot, 1, want[1]) {
					t.Fatalf("notice %+v", n)
				}

				// The store once more, and the speaker's echo of both writes.
				if err := r.keep(key1Radio(slot)); !errors.Is(err, marge.ErrHeldStoreHandled) {
					t.Fatalf("repeated store: %v", err)
				}
				own := webui.OrionStationLocation(boxurl.StreamSlot(slot), "1LIVE", "")
				if err := r.keep(heldRadio(slot, own, "1LIVE")); err != nil {
					t.Fatalf("echo of key %d: %v", slot, err)
				}
				r.now = r.at(20000)
				_ = r.keep(key1Radio(slot))
				_ = r.keep(key1Radio(1))
				r.wantKeys(want)
				if r.swaps != 1 {
					t.Fatalf("%d swaps, want 1", r.swaps)
				}
				r.notices.only(t, oled.NoticeSwapped, slot)
			})
		}
	}
}

// Holding the old key again brings the station back: it still plays under the
// name of the key it was started from.
func TestHeldRadioSwapsBackOnASecondHold(t *testing.T) {
	r := newSwapRig(t)
	hold := func(slot int) {
		r.press(fmt.Sprintf("PRESET_%d", slot), boxlog.ProducerConsole, boxlog.OriginTrace, 0)
		r.gesture(true, 1600)
		r.now = r.at(500)
		r.wantRefused(key1Radio(slot))
		r.now = r.at(4000)
	}
	// A radio station, so that key 1 answers for its own number afterwards.
	if err := r.store.SetSlot(presets.Preset{Slot: 4, Name: "Rock", Type: "radio", StreamURL: "http://radio.example/rock"}); err != nil {
		t.Fatal(err)
	}
	hold(4)
	r.wantKeys(map[int]string{1: "Rock", 4: "1LIVE"})
	hold(1)
	r.wantKeys(map[int]string{1: "1LIVE", 4: "Rock"})
	if r.swaps != 2 {
		t.Fatalf("%d swaps, want 2", r.swaps)
	}
}

// What reaches the keeper without a hold, or with a doubtful one, stays the
// refusal it was.
func TestHeldRadioSwapNeedsACertainHold(t *testing.T) {
	trace := func(r *swapRig, slot int) {
		r.press(fmt.Sprintf("PRESET_%d", slot), boxlog.ProducerConsole, boxlog.OriginTrace, 0)
	}
	for _, tc := range []struct {
		name string
		run  func(r *swapRig)
	}{
		{"a sync, no key pressed", func(r *swapRig) { r.wantRefused(key1Radio(4)) }},
		{"a tap", func(r *swapRig) {
			trace(r, 4)
			r.gesture(false, 200)
			r.now = r.at(3000)
			r.wantRefused(key1Radio(4))
			r.fireAfter(holdConfirmAfter)
		}},
		{"another key held", func(r *swapRig) {
			trace(r, 2)
			r.gesture(true, 1600)
			r.wantRefused(key1Radio(4))
		}},
		{"a combination", func(r *swapRig) {
			r.during = func() {
				r.wantRefused(key1Radio(4))
				r.key("VOLUME_DOWN", boxlog.StatePressed, 0)
			}
			trace(r, 4)
			r.gesture(true, 1600)
		}},
		{"an activation after the press", func(r *swapRig) {
			r.during = func() {
				r.wantRefused(key1Radio(4))
				r.hs.NoteSelection()
			}
			trace(r, 4)
			r.gesture(true, 1600)
		}},
		{"a key sent over the network", func(r *swapRig) {
			r.press("PRESET_4", boxlog.ProducerGabbo, boxlog.OriginWeb, 0)
			r.gesture(true, 1600)
			r.wantRefused(key1Radio(4))
		}},
		{"a store long before the hold", func(r *swapRig) {
			r.wantRefused(key1Radio(4))
			r.now = r.at(6000)
			r.press("PRESET_4", boxlog.ProducerConsole, boxlog.OriginStats, 0)
			r.fireAfter(holdConfirmAfter)
		}},
		{"STR writes lost keys back", func(r *swapRig) {
			done := noteKeyWriteBack([]int{4})
			trace(r, 4)
			r.gesture(true, 1600)
			r.wantRefused(key1Radio(4))
			done()
		}},
		{"the main speaker's remote press", func(r *swapRig) {
			r.masterNoticeAt(r.now)
			r.press("PRESET_4", boxlog.ProducerIRRemote, boxlog.OriginTrace, 0)
			r.gesture(true, 1600)
			r.wantRefused(key1Radio(4))
		}},
		{"a list from before key 1 changed", func(r *swapRig) {
			trace(r, 4)
			r.gesture(true, 1600)
			stale := webui.OrionStationLocation(boxurl.StreamSlot(1), "Old Name", "")
			r.wantRefused(heldRadio(4, stale, "Old Name"))
		}},
		{"something else plays by now", func(r *swapRig) {
			r.hs.userPlayedSince = func(time.Time) bool { return r.swaps == 0 && len(r.savedSlots()) > 0 }
			trace(r, 4)
			r.gesture(true, 1600)
			r.wantRefused(key1Radio(4))
		}},
		{"the web server refuses", func(r *swapRig) {
			r.swapErr = &webui.HoldSaveError{Code: "already-on-slot", OtherSlot: 1, OtherName: "1LIVE"}
			trace(r, 4)
			r.gesture(true, 1600)
			r.wantRefused(key1Radio(4))
			r.notices.only(r.t, oled.NoticeAlreadyOnKey, 1)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newSwapRig(t)
			tc.run(r)
			r.wantKeys(map[int]string{1: "1LIVE", 4: "Nickelback Radio"})
			if r.swaps != 0 {
				t.Fatalf("%d swaps, want none\n%s", r.swaps, r.log.String())
			}
		})
	}
}

// Inside a pair or zone one hold can arrive twice: as two lines and two stores.
func TestHeldRadioDoubleFrameSwapsOnce(t *testing.T) {
	r := newSwapRig(t)
	for i := 0; i < 2; i++ {
		_ = r.keep(key1Radio(4))
		r.press("PRESET_4", boxlog.ProducerConsole, boxlog.OriginStats, 300)
		r.fireAfter(holdConfirmAfter)
		_ = r.keep(key1Radio(4))
	}
	r.wantKeys(map[int]string{1: "Nickelback Radio", 4: "1LIVE"})
	if r.swaps != 1 {
		t.Fatalf("%d swaps, want 1\n%s", r.swaps, r.log.String())
	}
}

// A station of a music service and a folder key started by the speaker.
func TestHeldNativeAndFolderSwap(t *testing.T) {
	r := newSwapRig(t)
	pandora := heldPandora(2, "4071226281950183516", "Little Big Town Radio")
	if err := r.keep(pandora); err != nil {
		t.Fatal(err)
	}
	folder := heldFolder(3)
	if err := r.store.SetSlot(folder); err != nil {
		t.Fatal(err)
	}
	pandora.Slot, pandora.SourceAccount = 1, ""
	r.press("PRESET_1", boxlog.ProducerConsole, boxlog.OriginTrace, 0)
	r.gesture(true, 1600)
	r.wantRefused(pandora)
	r.wantKeys(map[int]string{1: "Little Big Town Radio", 2: "1LIVE", 3: folder.Name, 4: "Nickelback Radio"})
	// The speaker's echo of the write names the very same item.
	if err := r.keep(pandora); err != nil {
		t.Fatalf("echo: %v", err)
	}
	r.notices.only(t, oled.NoticeSwapped, 1)

	r.now, r.moved = r.at(20000), 0
	r.press("PRESET_6", boxlog.ProducerConsole, boxlog.OriginTrace, 0)
	r.gesture(true, 1600)
	r.wantRefused(heldRadio(6, webui.OrionStationLocation(boxurl.StreamSlot(3), folder.Name, ""), folder.Name))
	r.wantKeys(map[int]string{1: "Little Big Town Radio", 2: "1LIVE", 4: "Nickelback Radio", 6: folder.Name})
}

// The speaker lost power after the store was written and before its own keys
// were: it then sends its old list. Nothing may move back.
func TestHeldRadioSwapSurvivesTheOldListAfterPowerLoss(t *testing.T) {
	store := holdTestStore(t)
	if err := store.SwapSlots(3, 1); err != nil {
		t.Fatal(err)
	}
	pandora := heldPandora(5, "4071226281950183516", "Little Big Town Radio")
	heldGestureSaver.Store(newHoldRig(t).hs)
	t.Cleanup(func() { heldGestureSaver.Store(nil) })
	keep := newHeldPresetKeeper(store, heldLive{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err := keep(pandora); err != nil {
		t.Fatal(err)
	}
	if err := store.SwapSlots(4, 5); err != nil {
		t.Fatal(err)
	}
	before := fmt.Sprint(store.All())
	_ = keep(key1Radio(1))
	_ = keep(pandora)
	if after := fmt.Sprint(store.All()); after != before {
		t.Fatalf("the old list changed the keys:\n%s\n%s", before, after)
	}
}

// A second hold of the key that took over is answered too, in either order.
func TestHeldRadioSecondHoldOfTheSameKeyIsAnswered(t *testing.T) {
	for _, late := range []bool{false, true} {
		r := newSwapRig(t)
		hold := func() {
			if late {
				_ = r.keep(key1Radio(4))
				r.now = r.at(700)
				r.press("PRESET_4", boxlog.ProducerConsole, boxlog.OriginStats, 0)
				r.fireAfter(holdConfirmAfter)
				return
			}
			r.press("PRESET_4", boxlog.ProducerConsole, boxlog.OriginTrace, 0)
			r.gesture(true, 1600)
			_ = r.keep(key1Radio(4))
		}
		hold()
		r.now = r.at(3000)
		hold()
		got := r.notices.get()
		if len(got) != 2 || got[0].Kind != oled.NoticeSwapped || got[1] != oled.SavedByKey(4, "1LIVE") || r.swaps != 1 {
			t.Fatalf("late %v: notices %+v, %d swaps\n%s", late, got, r.swaps, r.log.String())
		}
	}
}

// The store may come between the key's line and its verdict. The display waits
// for the outcome, and still answers when no verdict ever comes.
func TestHeldRadioStoreBeforeTheVerdictShowsOnlyTheOutcome(t *testing.T) {
	for _, verdict := range []bool{true, false} {
		r := newSwapRig(t)
		r.press("PRESET_4", boxlog.ProducerConsole, boxlog.OriginTrace, 0)
		r.now = r.at(1500)
		r.wantRefused(key1Radio(4))
		if got := r.notices.get(); len(got) != 0 {
			t.Fatalf("shown before the verdict: %+v", got)
		}
		if verdict {
			r.gesture(true, 1600)
			r.notices.only(t, oled.NoticeSwapped, 4)
			continue
		}
		r.fireAfter(holdUnpairedCheckAfter)
		r.notices.only(t, oled.NoticeAlreadyOnKey, 1)
		if r.swaps != 0 {
			t.Fatal("swapped without a verdict")
		}
	}
}

// Swapped back, the key answers for its own number again: a second hold of it
// re-states the key and is confirmed on the display.
func TestHeldRadioSecondHoldThatRestatesTheKeyIsAnswered(t *testing.T) {
	r := newSwapRig(t)
	own := heldRadio(4, webui.OrionStationLocation(boxurl.StreamSlot(4), "1LIVE", ""), "1LIVE")
	hold := func(item marge.HeldItem) {
		r.press("PRESET_4", boxlog.ProducerConsole, boxlog.OriginTrace, 0)
		r.gesture(true, 1600)
		_ = r.keep(item)
	}
	hold(key1Radio(4))
	_ = r.keep(own) // the speaker's echo of STR's write
	r.notices.only(t, oled.NoticeSwapped, 4)
	r.now = r.at(3000)
	hold(own)
	if got := r.notices.get(); len(got) != 2 || got[1] != oled.SavedByKey(4, "1LIVE") {
		t.Fatalf("notices %+v", got)
	}
}
