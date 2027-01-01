package main

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/boxlog"
	"github.com/JRpersonal/streborn/internal/presets"
	"github.com/JRpersonal/streborn/internal/webui"
)

// rowTwoOnlyRig is #3016: the store holds a station on key 3 pressed twice and
// nothing on key 3 itself, and the speaker lists the keys in listed. The
// verdict and the play are the agent's own.
type rowTwoOnlyRig struct {
	*holdRig
	notices  *noticeLog
	recalled []int
	asks     *resyncAsks
}

func newRowTwoOnlyRig(t *testing.T, store *presets.Store, listErr error, listed ...int) *rowTwoOnlyRig {
	t.Helper()
	origList, origSrc := fetchBoxPresetsFullFn, boxNowPlayingSourceFn
	t.Cleanup(func() { fetchBoxPresetsFullFn, boxNowPlayingSourceFn = origList, origSrc })
	// What earlier tests wrote back must not read as "the key was gone".
	forget := func() {
		keyWriteBacks.Lock()
		keyWriteBacks.bySlot = nil
		keyWriteBacks.Unlock()
	}
	forget()
	t.Cleanup(forget)
	onBox := map[int]bool{}
	var entries []boxPresetEntry
	for _, s := range listed {
		onBox[s] = true
		entries = append(entries, boxPresetEntry{Slot: s, Location: "x"})
	}
	fetchBoxPresetsFullFn = func(string) ([]boxPresetEntry, error) { return entries, listErr }
	boxNowPlayingSourceFn = func(string) string { return "UPNP" }
	swapShowNotice(t)

	r := &rowTwoOnlyRig{holdRig: newHoldRig(t), notices: &noticeLog{}, asks: newResyncAsks()}
	h := &presetWsHandler{logger: r.hs.logger, resync: r.asks, store: store,
		playSlotFn: func(_ context.Context, slot int) (string, error) {
			r.recalled = append(r.recalled, slot)
			return "x", nil
		}}
	r.hs.notify = r.notices.add
	r.hs.deadKey = func(slot int, at time.Time) deadKeyVerdict { return deadKeyOnBox(store, "192.0.2.1", slot, at) }
	r.hs.playDeadKey = func(slot int, v deadKeyVerdict) { h.playDeadKey(context.Background(), slot, v) }
	r.hs.emptyKey = func(slot int) (bool, bool) {
		_, ok := store.Get(slot)
		return !ok && !onBox[slot], true
	}
	r.hs.rowTwoSet = func(key int) bool { _, ok := store.Get(presets.Row2Slot(key)); return ok }
	return r
}

// tap is a short press in the key trace with the firmware's tap verdict.
func (r *rowTwoOnlyRig) tap(ms int) {
	r.key("PRESET_3", boxlog.StatePressed, ms)
	r.key("PRESET_3", boxlog.StateReleased, ms+60)
	r.gesture(false, ms+65)
}

// A double press of a key whose own station is empty plays its second row
// although the speaker reports no selection at all, asks for the placeholder,
// and the display does not call the key empty.
func TestDoublePressOnAKeyWithOnlyASecondRowPlaysIt(t *testing.T) {
	r := newRowTwoOnlyRig(t, row2OnlyStore(t), nil, 1, 2)
	r.tap(0)
	r.tap(250)
	// The empty-key look comes first, before the play is decided.
	if r.fireDelay(emptyKeyCheckAfter) != 2 {
		t.Fatal("want one empty-key look per press")
	}
	r.fireAfter(holdConfirmAfter)
	if !reflect.DeepEqual(r.recalled, []int{9}) {
		t.Fatalf("recalled %v, want [9]\n%s", r.recalled, r.log.String())
	}
	if !r.asks.ask.Load() {
		t.Fatal("the press must ask for the key's placeholder")
	}
	r.notices.none(t)

	// A chassis with the analytics line only, and no tap verdict: the second
	// press was read as a hold and saved what plays onto key 3.
	r = newRowTwoOnlyRig(t, row2OnlyStore(t), nil, 1, 2)
	r.result = webui.HoldSaved{Kind: "spotify", Name: "Mix"}
	r.press("PRESET_3", boxlog.ProducerIRRemote, boxlog.OriginStats, 0)
	r.press("PRESET_3", boxlog.ProducerIRRemote, boxlog.OriginStats, 250)
	r.fireAfter(holdConfirmAfter)
	if !reflect.DeepEqual(r.recalled, []int{9}) || len(r.savedSlots()) != 0 {
		t.Fatalf("recalled %v saved %v, want [9] and no save\n%s", r.recalled, r.savedSlots(), r.log.String())
	}
}

// Everything that is no double press of such a key stays what it was.
func TestAKeyWithOnlyASecondRowOtherwiseUnchanged(t *testing.T) {
	// A single tap: nothing plays, the display says the key is empty.
	r := newRowTwoOnlyRig(t, row2OnlyStore(t), nil, 1, 2)
	r.tap(0)
	r.fireAfter(holdConfirmAfter)
	if len(r.recalled) != 0 || r.asks.ask.Load() {
		t.Fatalf("a single tap played %v", r.recalled)
	}
	if !strings.Contains(r.log.String(), "preset key pressed while it holds nothing") {
		t.Fatalf("a single tap lost the empty-key notice:\n%s", r.log.String())
	}

	// Two taps further apart than a double press.
	r = newRowTwoOnlyRig(t, row2OnlyStore(t), nil, 1, 2)
	r.tap(0)
	r.tap(int(doublePressWindow/time.Millisecond) + 100)
	r.fireAfter(holdConfirmAfter)
	if len(r.recalled) != 0 {
		t.Fatalf("two slow taps played %v", r.recalled)
	}

	// A single analytics-line press with nothing after it is still a hold.
	r = newRowTwoOnlyRig(t, row2OnlyStore(t), nil, 1, 2)
	r.result = webui.HoldSaved{Kind: "spotify", Name: "Mix"}
	r.press("PRESET_3", boxlog.ProducerConsole, boxlog.OriginStats, 0)
	r.fireAfter(holdConfirmAfter)
	if got := r.savedSlots(); !reflect.DeepEqual(got, []int{3}) || len(r.recalled) != 0 {
		t.Fatalf("a hold saved %v and played %v, want [3] and nothing", got, r.recalled)
	}

	// A tap, then a hold of the key with its verdict: not played. Nothing is
	// saved either, the tap's verdict rules a plain hold out (confirmAndSave).
	r = newRowTwoOnlyRig(t, row2OnlyStore(t), nil, 1, 2)
	r.result = webui.HoldSaved{Kind: "spotify", Name: "Mix"}
	r.tap(0)
	r.key("PRESET_3", boxlog.StatePressed, 300)
	r.gesture(true, 2000)
	r.fireAfter(holdConfirmAfter)
	if got := r.savedSlots(); len(got) != 0 || len(r.recalled) != 0 {
		t.Fatalf("tap and hold saved %v and played %v, want neither", got, r.recalled)
	}

	// The speaker holds the placeholder and reports the presses itself, or
	// there is nothing on either row.
	for _, c := range []struct {
		name   string
		store  *presets.Store
		listed []int
	}{
		{"the speaker holds the placeholder", row2OnlyStore(t), []int{1, 2, 3}},
		{"both rows empty", presets.New(), []int{1, 2}},
	} {
		r := newRowTwoOnlyRig(t, c.store, nil, c.listed...)
		r.tap(0)
		r.tap(250)
		r.fireAfter(holdConfirmAfter)
		if len(r.recalled) != 0 {
			t.Fatalf("%s: played %v", c.name, r.recalled)
		}
	}
	r = newRowTwoOnlyRig(t, row2OnlyStore(t), errors.New("timeout"))
	r.tap(0)
	r.tap(250)
	r.fireAfter(holdConfirmAfter)
	if len(r.recalled) != 0 {
		t.Fatalf("played %v on an unreadable list", r.recalled)
	}
}

// What the listener does between the press and the play wins, on the key's own
// station as on its second row: STR neither wakes a speaker just switched off
// nor takes it from what was chosen since. The volume keys choose nothing.
func TestALostKeyStandsDownForWhatCameAfterThePress(t *testing.T) {
	rowOne := presets.New()
	_ = rowOne.SetSlot(presets.Preset{Slot: 3, Name: "Three", StreamURL: "http://radio.example/three", Type: "radio"})
	pressed := func(names ...string) func(*rowTwoOnlyRig) {
		return func(r *rowTwoOnlyRig) {
			for i, name := range names {
				r.key(name, boxlog.StatePressed, 1500+300*i)
				r.key(name, boxlog.StateReleased, 1560+300*i)
			}
		}
	}
	for _, c := range []struct {
		name  string
		then  func(*rowTwoOnlyRig)
		plays bool
	}{
		{"nothing", func(*rowTwoOnlyRig) {}, true},
		{"volume and mute", pressed("VOLUME_UP", "VOLUME_DOWN", "MUTE"), true},
		{"POWER", pressed("POWER"), false},
		{"AUX", pressed("AUX_INPUT"), false},
		{"AUX, then volume", pressed("AUX_INPUT", "VOLUME_UP"), false},
		{"stopped in the app", func(r *rowTwoOnlyRig) {
			stopped := r.at(1500)
			r.hs.overtakenBy = (&presetWsHandler{appStoppedSince: stopped.After}).overtakenBy
		}, false},
		{"played in the app", func(r *rowTwoOnlyRig) {
			started := r.at(1500)
			r.hs.userPlayedSince = started.After
		}, false},
		{"played in the app before the press", func(r *rowTwoOnlyRig) {
			started := r.at(-500)
			r.hs.userPlayedSince = started.After
		}, true},
	} {
		for _, row := range []struct {
			name  string
			store *presets.Store
			taps  []int
			slot  int
		}{
			{"own station", rowOne, []int{0}, 3},
			{"second row", row2OnlyStore(t), []int{0, 250}, 9},
		} {
			t.Run(c.name+", "+row.name, func(t *testing.T) {
				r := newRowTwoOnlyRig(t, row.store, nil, 1, 2)
				for _, ms := range row.taps {
					r.tap(ms)
				}
				c.then(r)
				r.fireAfter(holdConfirmAfter)
				want := []int(nil)
				if c.plays {
					want = []int{row.slot}
				}
				if !reflect.DeepEqual(r.recalled, want) || r.asks.ask.Load() != c.plays {
					t.Fatalf("recalled %v, want %v (asked %v)\n%s", r.recalled, want, r.asks.ask.Load(), r.log.String())
				}
				if len(r.savedSlots()) != 0 {
					t.Fatalf("saved %v", r.savedSlots())
				}
			})
		}
	}

	// During the wait itself.
	r := newRowTwoOnlyRig(t, rowOne, nil, 1, 2)
	r.during = func() { r.key("POWER", boxlog.StatePressed, 500) }
	r.tap(0)
	r.fireAfter(holdConfirmAfter)
	if len(r.recalled) != 0 {
		t.Fatalf("POWER during the wait still played %v", r.recalled)
	}
}

// Only a double press the firmware called a tap plays without the wait for a
// store of the firmware's own.
func TestOnlyAClearDoubleTapSkipsTheWait(t *testing.T) {
	for _, c := range []struct {
		name  string
		press func(*rowTwoOnlyRig)
		quick bool
	}{
		{"two taps", func(r *rowTwoOnlyRig) { r.tap(0); r.tap(250) }, true},
		{"the second has no verdict", func(r *rowTwoOnlyRig) {
			r.tap(0)
			r.key("PRESET_3", boxlog.StatePressed, 250)
		}, false},
		{"a frame still waits", func(r *rowTwoOnlyRig) {
			r.hs.framesWaiting = func(time.Time) bool { return true }
			r.tap(0)
			r.tap(250)
		}, false},
	} {
		r := newRowTwoOnlyRig(t, row2OnlyStore(t), nil, 1, 2)
		start := r.now
		c.press(r)
		r.fireAfter(holdConfirmAfter)
		want := 250*time.Millisecond + deadKeyDecideAfter
		if c.quick {
			want = holdConfirmAfter
		}
		if got := r.now.Sub(start); got != want || !reflect.DeepEqual(r.recalled, []int{9}) {
			t.Errorf("%s: played %v after %v, want [9] after %v", c.name, r.recalled, got, want)
		}
	}
}

// The consent of a dead-key press ends when the speaker goes to a source the
// listener chose after it, and not on the change the key's own play makes.
func TestDeadKeyConsentEndsWithANewSource(t *testing.T) {
	for _, c := range []struct {
		to   string
		keep bool
	}{{"UPNP", true}, {"LOCAL_INTERNET_RADIO", true}, {"INVALID_SOURCE", true}, {"BLUETOOTH", false}, {"AIRPLAY", false}} {
		h := &presetWsHandler{resync: newResyncAsks()}
		h.resync.requestDeadKey(nil, 3, "PANDORA")
		h.resync.deadKeyAt.Add(-int64(time.Second))
		h.OnSourceChanged(context.Background(), "PANDORA", c.to)
		if ok, _ := h.resync.deadKeyConsent(time.Now()); ok != c.keep {
			t.Errorf("to %s: consent %v, want %v", c.to, ok, c.keep)
		}
	}
	a := newResyncAsks()
	a.requestDeadKey(nil, 3, "BLUETOOTH")
	a.endDeadKeyConsent(time.Now().Add(-time.Second))
	if ok, _ := a.deadKeyConsent(time.Now()); !ok {
		t.Error("a source frame from before the press ended its consent")
	}
}
