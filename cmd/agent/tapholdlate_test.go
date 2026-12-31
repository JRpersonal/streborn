package main

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/boxlog"
	"github.com/JRpersonal/streborn/internal/boxurl"
	"github.com/JRpersonal/streborn/internal/oled"
	"github.com/JRpersonal/streborn/internal/presets"
	"github.com/JRpersonal/streborn/internal/webui"
)

// The sm2 SoundTouch 10 logs the press line of a HOLD only after the firmware
// has stored what plays on the key, so at least 1.5 s after the key went down.

var radioBefore = webui.PlayingSnapshot{Kind: "stream", Source: "LOCAL_INTERNET_RADIO",
	Preset: presets.Preset{Name: "Other", Type: "radio", StreamURL: "https://stream.example/other.mp3"}}

// lateRig is a tapHoldRig behind the real marge keeper, over a store whose
// key 4 is a Spotify playlist and whose radio before the tap is on no key.
type lateRig struct {
	*tapHoldRig
	store   *presets.Store
	loading bool
	keep    func(slot int) error
	t0      time.Time
}

func newLateRig(t *testing.T) *lateRig {
	swapShowNotice(t)
	keyWriteBacks.Lock() // another test's round of writes
	keyWriteBacks.bySlot = nil
	keyWriteBacks.Unlock()
	l := &lateRig{tapHoldRig: newTapHoldRig(t), store: holdTestStore(t)}
	l.hs.tapHold.loading = func(int) bool { return l.loading }
	heldGestureSaver.Store(l.hs)
	t.Cleanup(func() { heldGestureSaver.Store(nil) })
	keep := newHeldPresetKeeper(l.store, heldLive{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	loc := webui.OrionStationLocation(boxurl.RawStream("https://stream.example/other.mp3"), "Other", "")
	l.keep = func(slot int) error { return keep(heldRadio(slot, loc, "Other")) }
	l.t0 = l.now
	l.result = webui.HoldSaved{Kind: "spotify", Name: "X"}
	return l
}

// to moves the clock to ms after the start of the test.
func (l *lateRig) to(ms int) { l.now = l.t0.Add(time.Duration(ms) * time.Millisecond) }

// statsPress is an analytics press line read at ms.
func (l *lateRig) statsPress(key string, ms int) {
	l.to(ms)
	l.press(key, boxlog.ProducerConsole, boxlog.OriginStats, 0)
}

// tapKey4 is a tap of key 4 as an ST10 reports it: the frame first, then the
// press line, then the tap verdict.
func (l *lateRig) tapKey4() {
	l.tap(4, 0, radioBefore)
	l.statsPress("PRESET_4", 350)
	l.to(600)
	l.gesture(false, 0)
}

// holdDecides fires the timer the newest press line armed for statsHold.
func (l *lateRig) holdDecides() { l.fireDelay(holdConfirmAfter) }

func (l *lateRig) wantKey4Untouched(t *testing.T) {
	t.Helper()
	if p, _ := l.store.Get(4); p.Name != "Nickelback Radio" || p.Type != "spotify" {
		t.Fatalf("key 4 = %+v, want its playlist untouched", p)
	}
	l.wantNoRowOneWrite(t)
}

// Second press 0.5 s after the tap, held: the firmware's store reaches marge
// 2.3 s after the tap's frame and the press line another 0.7 s later. The key
// went down in time, so it is the gesture, and the store that came before the
// line must not put the radio on the first row.
func TestTapHoldLineAfterTheFirmwaresStore(t *testing.T) {
	l := newLateRig(t)
	l.tapKey4()
	l.to(2300)
	if err := l.keep(4); !errors.Is(err, errTapHoldRowTwo) {
		t.Fatalf("the firmware's store before the hold's line: err = %v, want the tap+hold refusal", err)
	}
	l.statsPress("PRESET_4", 3000)
	l.holdDecides()
	if rowTwo, _, _ := l.got(); len(rowTwo) != 1 || rowTwo[0] != 10 {
		t.Fatalf("row-2 saves %v, want slot 10", rowTwo)
	}
	l.wantKey4Untouched(t)
}

// The firmware's store says the key went down 4 s after the tap, while the
// tapped key's playlist still loads (ST10, 2026-12-30): neither row is
// written, and the key keeps its playlist.
func TestHoldWhileTheTappedKeyLoadsKeepsTheKey(t *testing.T) {
	for _, c := range []struct {
		name                  string
		store, line, loadedAt int
	}{
		{"store before the line", 5500, 5900, 0},
		{"line before the store", 6900, 5600, 0},
		{"loaded before the decision", 5500, 5900, 7000},
	} {
		t.Run(c.name, func(t *testing.T) {
			l := newLateRig(t)
			l.loading = true
			l.tapKey4()
			storeNow := func() {
				l.to(c.store)
				if err := l.keep(4); !errors.Is(err, errTapKeyLoading) {
					t.Fatalf("the firmware's store: err = %v, want it refused while the key loads", err)
				}
			}
			if c.store < c.line {
				storeNow()
			}
			l.statsPress("PRESET_4", c.line)
			if c.store > c.line {
				storeNow()
			}
			if c.loadedAt > 0 {
				l.loading = false
			}
			l.holdDecides()
			if rowTwo, _, _ := l.got(); len(rowTwo) != 0 {
				t.Fatalf("row-2 saves %v, want none for a hold this late", rowTwo)
			}
			l.wantKey4Untouched(t)
			l.notices.only(t, oled.NoticeNotSaved, 4)
			l.wantLog(t, "recallLoading=true")
		})
	}
}

// Once the tapped key has loaded, a hold is what it was before: the firmware's
// store is kept and the hold-to-save runs.
func TestHoldAfterTheTappedKeyLoadedIsAPlainHold(t *testing.T) {
	l := newLateRig(t)
	l.tapKey4()
	l.to(5500)
	if err := l.keep(4); err != nil {
		t.Fatalf("the firmware's store: %v", err)
	}
	l.statsPress("PRESET_4", 5900)
	l.holdDecides()
	if rowTwo, _, _ := l.got(); len(rowTwo) != 0 {
		t.Fatalf("row-2 saves %v, want none", rowTwo)
	}
	if s := l.savedSlots(); len(s) != 1 || s[0] != 4 {
		t.Fatalf("hold-to-save %v, want key 4", s)
	}
	l.wantLog(t, "tapToFirmwareStoreMs=5500")
}

// Nothing bounds how far the line trails the store. However late it comes, it is
// the refused store's hold, and the key keeps its playlist.
func TestTapHoldLineLongAfterTheStore(t *testing.T) {
	for _, loading := range []bool{false, true} {
		for _, lag := range []int{1000, 1001, 2500} {
			t.Run(fmt.Sprintf("loading %v, %d ms", loading, lag), func(t *testing.T) {
				l := newLateRig(t)
				l.loading = loading
				l.tapKey4()
				l.to(2300)
				if err := l.keep(4); !errors.Is(err, errTapHoldRowTwo) {
					t.Fatalf("the firmware's store: err = %v, want the tap+hold refusal", err)
				}
				l.statsPress("PRESET_4", 2300+lag)
				l.holdDecides()
				if rowTwo, _, _ := l.got(); len(rowTwo) != 1 || rowTwo[0] != 10 {
					t.Fatalf("row-2 saves %v, want slot 10", rowTwo)
				}
				l.wantKey4Untouched(t)
				l.notices.only(t, oled.NoticeSavedByKey, 4)
			})
		}
	}
}

// The refused store belongs to one hold: the next hold of the key is its own,
// whether or not the first one ever got its line.
func TestTapHoldRefusedStoreIsUsedOnce(t *testing.T) {
	for _, lineCame := range []bool{true, false} {
		t.Run(fmt.Sprintf("line came %v", lineCame), func(t *testing.T) {
			l := newLateRig(t)
			l.tapKey4()
			l.to(2300)
			_ = l.keep(4)
			if lineCame {
				// STR's own stream plays after the save, so the second
				// hold brings no store.
				l.statsPress("PRESET_4", 2700)
			} else {
				l.to(4600)
				l.hs.NoteFirmwareStore(4)
			}
			l.statsPress("PRESET_4", 5000)
			l.holdDecides()
			if rowTwo, _, _ := l.got(); len(rowTwo) != 0 {
				t.Fatalf("row-2 saves %v, want none for the second hold", rowTwo)
			}
			if s := l.savedSlots(); len(s) != 1 || s[0] != 4 {
				t.Fatalf("hold-to-save %v, want key 4", s)
			}
		})
	}
}

// While STR writes lost keys back, the hold saver is not told of the stores
// that arrive. A tap+hold in that time is one all the same.
func TestTapHoldDuringAKeyWriteBack(t *testing.T) {
	for _, line := range []int{1900, 3000, 4800} { // before the store, after it, long after it
		t.Run(fmt.Sprintf("line at %d ms", line), func(t *testing.T) {
			l := newLateRig(t)
			done := noteKeyWriteBack([]int{4})
			defer done()
			l.tapKey4()
			if line < 2300 {
				l.statsPress("PRESET_4", line)
			}
			l.to(2300)
			if err := l.keep(4); !errors.Is(err, errTapHoldRowTwo) {
				t.Fatalf("the firmware's store: err = %v, want the tap+hold refusal", err)
			}
			if line > 2300 {
				l.statsPress("PRESET_4", line)
			}
			l.holdDecides()
			if rowTwo, _, _ := l.got(); len(rowTwo) != 1 || rowTwo[0] != 10 {
				t.Fatalf("row-2 saves %v, want slot 10", rowTwo)
			}
			l.wantKey4Untouched(t)
		})
	}
}

// Either sign alone keeps the key: the line or the store came while it loaded.
// A second hold once it has loaded is a plain one again.
func TestHoldWhileLoadingIsJudgedPerHold(t *testing.T) {
	for _, c := range []struct {
		name        string
		store, line int // 0: no store
		loaded      int
	}{
		{"only the line while loading", 0, 5600, 5700},
		{"only the store while loading", 5500, 5900, 5600},
		{"only the store while loading, late line", 5500, 8000, 5600},
		{"both, line first", 6900, 5600, 7000},
	} {
		t.Run(c.name, func(t *testing.T) {
			l := newLateRig(t)
			l.loading = true
			l.tapKey4()
			for ms := 5000; ms <= 8000; ms += 100 {
				l.to(ms)
				switch ms {
				case c.loaded:
					l.loading = false
				case c.store:
					if err := l.keep(4); !errors.Is(err, errTapKeyLoading) {
						t.Fatalf("the firmware's store: err = %v, want it refused while the key loads", err)
					}
				case c.line:
					l.statsPress("PRESET_4", ms)
				}
			}
			l.holdDecides()
			l.wantKey4Untouched(t)
			l.notices.only(t, oled.NoticeNotSaved, 4)

			// STR's own stream plays now, so this hold brings no store.
			l.statsPress("PRESET_4", 10500)
			l.holdDecides()
			if s := l.savedSlots(); len(s) != 1 || s[0] != 4 {
				t.Fatalf("second hold: hold-to-save %v, want key 4", s)
			}
		})
	}
}

// A recall that has to try another account takes over a minute. The key is kept
// for as long as it lasts.
func TestHoldKeepsAKeyThatLoadsForOverAMinute(t *testing.T) {
	l := newLateRig(t)
	l.loading = true
	l.tapKey4()
	l.statsPress("PRESET_4", 65000)
	l.holdDecides()
	l.wantKey4Untouched(t)
	l.notices.only(t, oled.NoticeNotSaved, 4)
}

// A key combination is the speaker's own business, also while the key loads:
// no notice on its display.
func TestNoNoticeForACombinationWhileTheKeyLoads(t *testing.T) {
	l := newLateRig(t)
	l.loading = true
	l.tapKey4()
	l.statsPress("PRESET_4", 5600)
	l.during = func() { l.hs.NoteCombination(l.now) }
	l.gesture(true, 1600)
	l.wantKey4Untouched(t)
	l.notices.none(t)
}

// A store too soon after the tap to be a hold neither breaks the tap+hold nor is
// refused, and an earlier store does not hide the hold's own.
func TestTapHoldIgnoresAStoreThatIsNoHold(t *testing.T) {
	for _, c := range []struct {
		name              string
		noise, line, hold int // hold 0: no store of the hold's own
		grouped           bool
	}{
		{"too soon after the tap", 1000, 1500, 0, false},
		{"before the hold's own", 1600, 2800, 3000, false},
		{"before the hold's own, grouped", 1600, 2800, 3000, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			l := newLateRig(t)
			l.grouped, l.presses = c.grouped, 2
			l.tapKey4()
			l.to(c.noise)
			l.hs.NoteFirmwareStore(4)
			l.statsPress("PRESET_4", c.line)
			if c.hold > 0 {
				l.to(c.hold)
				if err := l.keep(4); !errors.Is(err, errTapHoldRowTwo) {
					t.Fatalf("the hold's store: err = %v, want the tap+hold refusal", err)
				}
			}
			l.holdDecides()
			if rowTwo, _, _ := l.got(); len(rowTwo) != 1 || rowTwo[0] != 10 {
				t.Fatalf("row-2 saves %v, want slot 10", rowTwo)
			}
			l.wantKey4Untouched(t)
		})
	}
	l := newLateRig(t)
	l.tapKey4()
	l.to(1000)
	if err := l.keep(4); err != nil {
		t.Fatalf("a store 1 s after the tap: %v, want it let through", err)
	}
}

// A store right after the tap that is no hold (a key re-sync) must not make a
// much later hold look early.
func TestTapHoldOldStoreIsNoKeyDown(t *testing.T) {
	l := newLateRig(t)
	l.tapKey4()
	l.to(1000)
	l.hs.NoteFirmwareStore(4)
	l.statsPress("PRESET_4", 10000)
	l.holdDecides()
	if rowTwo, _, _ := l.got(); len(rowTwo) != 0 {
		t.Fatalf("row-2 saves %v, want none for a hold 10 s after the tap", rowTwo)
	}
}

func TestKeyRecallLoading(t *testing.T) {
	gen := uint64(7)
	h := &presetWsHandler{recallGenFn: func() uint64 { return gen }}
	if h.keyRecallLoading(0) || h.keyRecallLoading(4) {
		t.Fatal("nothing loads yet")
	}
	h.pressSeq.Store(1)
	end := h.keyRecall.begin(4, 1)
	h.keyRecall.setGen(1, gen)
	if !h.keyRecallLoading(4) || h.keyRecallLoading(5) {
		t.Fatal("key 4, and only key 4, loads")
	}
	gen++ // a play from the app
	if h.keyRecallLoading(4) {
		t.Fatal("a newer play took over")
	}
	gen--
	h.pressSeq.Store(2) // a newer press
	if h.keyRecallLoading(4) {
		t.Fatal("a newer press took over")
	}
	end2 := h.keyRecall.begin(5, 2)
	end() // the older recall's end leaves the newer one alone
	if !h.keyRecallLoading(5) {
		t.Fatal("key 5 loads")
	}
	late := h.keyRecall.begin(4, 1) // the older recall starts only now
	if !h.keyRecallLoading(5) {
		t.Fatal("a late older recall took key 5's place")
	}
	late()
	if !h.keyRecallLoading(5) {
		t.Fatal("a late older recall ended key 5's")
	}
	end2()
	if h.keyRecallLoading(5) {
		t.Fatal("key 5 has loaded")
	}
}
