package main

import (
	"context"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/boxlog"
	"github.com/JRpersonal/streborn/internal/boxws"
	"github.com/JRpersonal/streborn/internal/marge"
	"github.com/JRpersonal/streborn/internal/webui"
)

// traceWith is a key trace that has read these physical presses.
func traceWith(at map[string]time.Time) *boxlog.Reader {
	r := boxlog.New(nil, nil, nil)
	for len(at) > 0 {
		oldest := ""
		for name, t := range at {
			if oldest == "" || t.Before(at[oldest]) {
				oldest = name
			}
		}
		r.Inject(boxlog.KeyEvent{Key: boxlog.KeyNumber(oldest), Name: oldest, Producer: boxlog.ProducerIRRemote,
			State: boxlog.StatePressed, Origin: boxlog.OriginTrace, At: at[oldest]})
		delete(at, oldest)
	}
	return r
}

// Inside a group every press arrives as two frames. Two single presses five
// seconds apart, both handled late, are no double press: by then the trace
// shows both, and only the first lies with the first pair of frames.
func TestGroupedSinglePressesHandledLateStayOnRowOne(t *testing.T) {
	old := doublePressTraceWait
	doublePressTraceWait = 150 * time.Millisecond
	t.Cleanup(func() { doublePressTraceWait = old })
	for _, tc := range []struct {
		name string
		gap  time.Duration
		row2 bool
	}{
		{"five seconds apart", 5 * time.Second, false},
		{"a real double press", 300 * time.Millisecond, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newDoublePressRig(t, twoRowStore(t, true))
			rig.h.group.zone.Store(groupMember)
			t0 := time.Now().Add(-20 * time.Second)
			rig.h.keyTrace = boxlog.New(nil, nil, nil)
			for _, at := range []time.Duration{0, tc.gap} {
				rig.h.keyTrace.Inject(boxlog.KeyEvent{Key: boxlog.KeyNumber("PRESET_1"), Name: "PRESET_1", Producer: boxlog.ProducerConsole,
					State: boxlog.StatePressed, Origin: boxlog.OriginTrace, At: t0.Add(at - 200*time.Millisecond)})
			}
			rig.h.OnPresetSelected(boxws.WithFrameTime(context.Background(), t0), 1, key1Location, "One")
			rig.waitRow1(t)
			rig.h.OnPresetSelected(boxws.WithFrameTime(context.Background(), t0.Add(350*time.Millisecond)), 1, key1Location, "One")
			if tc.row2 {
				rig.waitRow2(t)
				return
			}
			rig.waitRow1(t)
			if _, row2 := rig.counts(); row2 != 0 {
				t.Fatal("a single press played row 2")
			}
		})
	}
}

// A thumbs frame can be decided long after it came in. The key trace is asked
// about the moment of the frame, or the key's own action and the shared legacy
// one both run.
func TestALateThumbsFrameIsExplainedByItsOwnKey(t *testing.T) {
	arrived := time.Now().Add(-12 * time.Second)
	for _, tc := range []struct {
		name   string
		keys   map[string]time.Time
		legacy int32
	}{
		{"the thumbs key beside it", map[string]time.Time{"THUMBS_UP": arrived.Add(-200 * time.Millisecond)}, 0},
		{"with another key since", map[string]time.Time{"THUMBS_UP": arrived.Add(-200 * time.Millisecond), "PRESET_3": arrived.Add(8 * time.Second)}, 0},
		{"only a thumbs key pressed just now", map[string]time.Time{"THUMBS_UP": time.Now()}, 1},
		{"a preset key beside it", map[string]time.Time{"PRESET_3": arrived.Add(-200 * time.Millisecond)}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var legacy atomic.Int32
			h := &presetWsHandler{logger: slog.New(slog.NewTextHandler(io.Discard, nil)), keyTrace: traceWith(tc.keys),
				onThumbFrame: func() { legacy.Add(1) }}
			h.OnThumbActivity(boxws.WithFrameTime(context.Background(), arrived))
			time.Sleep(200 * time.Millisecond)
			if got := legacy.Load(); got != tc.legacy {
				t.Fatalf("the legacy thumb action ran %d times, want %d", got, tc.legacy)
			}
		})
	}
}

// A stop in the app or a power-off after the press wins, however late the press
// takes its turn. One from before the press changes nothing.
func TestAPressOvertakenWhileItWaitedDoesNotPlay(t *testing.T) {
	const waited = 6 * time.Second
	later := func(at time.Time) func(time.Time) bool { return func(since time.Time) bool { return at.After(since) } }
	standby := func(h *presetWsHandler, at time.Time) {
		h.OnBoxPowerEvent(boxlog.PowerEvent{Kind: boxlog.PowerStandby, At: at})
		time.Sleep(50 * time.Millisecond) // the standby handler runs beside it
	}
	// The standby handler reads that one as a person's power-off; the press
	// clears its stamp again.
	readAsPowerOff := func(h *presetWsHandler, at time.Time) {
		var off atomic.Bool
		off.Store(true)
		h.standbyStopAfter = func(time.Time) bool { return off.Load() }
		standby(h, at)
		off.Store(false)
	}
	for _, tc := range []struct {
		name  string
		plays bool
		set   func(h *presetWsHandler, press time.Time)
	}{
		{"nothing happened", true, func(*presetWsHandler, time.Time) {}},
		{"stopped in the app after it", false, func(h *presetWsHandler, p time.Time) { h.appStoppedSince = later(p.Add(time.Second)) }},
		{"stopped in the app before it", true, func(h *presetWsHandler, p time.Time) { h.appStoppedSince = later(p.Add(-time.Second)) }},
		{"switched off in the app after it", false, func(h *presetWsHandler, p time.Time) { h.switchedOffSince = later(p.Add(time.Second)) }},
		{"POWER pressed after it", false, func(h *presetWsHandler, p time.Time) {
			h.keyTrace = traceWith(map[string]time.Time{"PRESET_1": p.Add(-200 * time.Millisecond), "POWER": p.Add(time.Second)})
			standby(h, p.Add(1500*time.Millisecond))
		}},
		{"POWER pressed before it", true, func(h *presetWsHandler, p time.Time) {
			h.keyTrace = traceWith(map[string]time.Time{"POWER": p.Add(-3 * time.Second)})
			standby(h, p.Add(-2*time.Second))
		}},
		{"POWER pressed after it, then on again", true, func(h *presetWsHandler, p time.Time) {
			h.keyTrace = traceWith(map[string]time.Time{"POWER": p.Add(time.Second)})
			standby(h, p.Add(1500*time.Millisecond))
			h.OnBoxPowerEvent(boxlog.PowerEvent{Kind: boxlog.PowerWake, At: p.Add(3 * time.Second)})
		}},
		{"the speaker gave up on the key by itself", true, func(h *presetWsHandler, p time.Time) {
			h.keyTrace = traceWith(map[string]time.Time{"PRESET_1": p.Add(-200 * time.Millisecond)})
			readAsPowerOff(h, p.Add(1500*time.Millisecond))
		}},
		{"switched off, the log names no keys", false, func(h *presetWsHandler, p time.Time) {
			readAsPowerOff(h, p.Add(1500*time.Millisecond))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newDoublePressRig(t, twoRowStore(t, true))
			press := time.Now().Add(-waited)
			tc.set(rig.h, press)
			ctx := boxws.WithFrameTime(context.Background(), press)
			rig.h.OnPresetSelected(ctx, 1, key1Location, "One")
			if tc.plays {
				rig.waitRow1(t)
				return
			}
			// The second half of a double press is overtaken the same way.
			rig.h.OnPresetSelected(boxws.WithFrameTime(ctx, press.Add(300*time.Millisecond)), 1, key1Location, "One")
			time.Sleep(300 * time.Millisecond)
			if row1, row2 := rig.counts(); row1 != 0 || row2 != 0 {
				t.Fatalf("row 1 played %d times, row 2 %d times", row1, row2)
			}
		})
	}
}

// waitingTap puts the tap of a tap+hold behind a slow frame: it is handled only
// after the hold has been waited for that long.
func waitingTap(r *tapHoldRig, after time.Duration) {
	came, due, done := r.at(0), r.at(0).Add(after), false
	r.hs.framesWaiting = func(until time.Time) bool {
		if !done && !r.now.Before(due) {
			done = true
			r.hs.NoteSelection()
			r.hs.NoteTap(1, came, false, func() webui.PlayingSnapshot { return spotifyBefore })
		}
		return !done && !came.After(until)
	}
}

// The tap's frame is still waiting when the hold is there: the hold is the
// second half of a tap+hold all the same, and key 1 keeps its preset.
func TestTapHoldWithTheTapStillWaiting(t *testing.T) {
	for _, tc := range []struct {
		name   string
		origin boxlog.Origin
		due    time.Duration
		rowTwo int
	}{
		{"hold verdict", boxlog.OriginTrace, 6 * time.Second, 1},
		{"analytics line only", boxlog.OriginStats, 6 * time.Second, 1},
		{"hold verdict, the frame never comes through", boxlog.OriginTrace, time.Hour, 0},
		{"analytics line, the frame never comes through", boxlog.OriginStats, time.Hour, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newTapHoldRig(t)
			waitingTap(r, tc.due)
			r.press("PRESET_1", boxlog.ProducerConsole, tc.origin, 400)
			if tc.origin == boxlog.OriginTrace {
				r.gesture(true, 2000)
			} else {
				r.now = r.at(400).Add(holdConfirmAfter)
				r.hs.statsHold(r.hs.press)
			}
			r.wantNoRowOneWrite(t)
			if rowTwo, _, _ := r.got(); len(rowTwo) != tc.rowTwo {
				t.Fatalf("row 2 saves %v, want %d", rowTwo, tc.rowTwo)
			}
		})
	}
}

// The firmware's own store of the same hold waits for the tap as well. A store
// nobody held a key for does not.
func TestTheFirmwareStoreWaitsForTheTap(t *testing.T) {
	item := marge.HeldItem{Slot: 1, Source: "LOCAL_INTERNET_RADIO", ItemName: "Other",
		Location: "http://127.0.0.1:8888/core02/svc-bmx-adapter-orion/prod/orion/station?data=eyJuYW1lIjoiT3RoZXIiLCJzdHJlYW1VcmwiOiJodHRwOi8vcmFkaW8uZXhhbXBsZS9vdGhlciJ9"}
	for _, tc := range []struct {
		name    string
		pressed bool
		due     time.Duration
		kept    bool
	}{
		{"the tap is handled in time", true, 3 * time.Second, false},
		{"the tap is not handled in time", true, time.Hour, false},
		{"no key was pressed", false, time.Hour, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newTapHoldRig(t)
			heldGestureSaver.Store(r.hs)
			t.Cleanup(func() { heldGestureSaver.Store(nil) })
			if tc.pressed {
				r.press("PRESET_1", boxlog.ProducerConsole, boxlog.OriginStats, -250)
			}
			waitingTap(r, tc.due)
			r.now = r.at(1900)
			store := twoRowStore(t, false)
			_ = newHeldPresetKeeper(store, heldLive{}, r.hs.logger)(item)
			p, _ := store.Get(1)
			if kept := p.Name != "One"; kept != tc.kept {
				t.Fatalf("key 1 holds %q after the speaker's store\n%s", p.Name, r.log.String())
			}
		})
	}
}

// The webui hears when the frame came in, so STR's own selection stays one.
func TestTheWebuiHearsWhenTheKeyFrameArrived(t *testing.T) {
	rig := newDoublePressRig(t, twoRowStore(t, false))
	var got time.Time
	rig.h.noteKeyPress = func(_ int, at time.Time) { got = at }
	came := time.Now().Add(-5 * time.Second)
	rig.h.OnPresetSelected(boxws.WithFrameTime(context.Background(), came), 1, key1Location, "One")
	if !got.Equal(came) {
		t.Fatalf("heard %v, want the arrival %v", got, came)
	}
	rig.waitRow1(t)
}
