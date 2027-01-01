package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/boxlog"
	"github.com/JRpersonal/streborn/internal/boxws"
	"github.com/JRpersonal/streborn/internal/webui"
	"github.com/gorilla/websocket"
)

// #3016, a SoundTouch 20 short of memory: the key trace showed two quick
// presses each time, but the frames were handled this far apart because the
// one ahead was still being handled. The pair is decided by when the frames
// arrived, whichever way handling stretches or squeezes the gap.
func TestDoublePressIsMeasuredByArrival(t *testing.T) {
	for _, tc := range []struct {
		name             string
		arrived, handled time.Duration
		row2             bool
	}{
		{"key 6, handled 0.67 s apart", 300 * time.Millisecond, 673 * time.Millisecond, true},
		{"key 4, handled 1.1 s apart", 300 * time.Millisecond, 1146 * time.Millisecond, true},
		{"key 4, handled 5.9 s apart", 300 * time.Millisecond, 5937 * time.Millisecond, true},
		{"two single presses handled together", 3 * time.Second, 0, false},
		{"just outside the window", doublePressWindow + time.Millisecond, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newDoublePressRig(t, twoRowStore(t, true))
			// The handling gap is real time, scaled down to keep the test
			// short but never into the window it must not be judged by.
			wait := min(tc.handled, doublePressWindow+100*time.Millisecond)
			t0 := time.Now().Add(-10 * time.Second)
			rig.h.OnPresetSelected(boxws.WithFrameTime(context.Background(), t0), 1, key1Location, "One")
			rig.waitRow1(t) // the first press plays at once
			firstSeq := rig.h.pressSeq.Load()
			time.Sleep(wait)
			rig.h.OnPresetSelected(boxws.WithFrameTime(context.Background(), t0.Add(tc.arrived)), 1, key1Location, "One")
			if !tc.row2 {
				rig.waitRow1(t)
				if _, row2 := rig.counts(); row2 != 0 {
					t.Fatal("two single presses played row 2")
				}
				return
			}
			if got := rig.waitRow2(t); got != 7 {
				t.Fatalf("row 2 played slot %d, want 7", got)
			}
			// Row 1 is running by now. It has to stand down and must not
			// start again.
			if !rig.h.superseded(firstSeq, 0) {
				t.Error("the first press's recall does not stand down")
			}
			time.Sleep(200 * time.Millisecond)
			if row1, row2 := rig.counts(); row1 != 1 || row2 != 1 {
				t.Errorf("row 1 started %d times, row 2 %d times, want once each", row1, row2)
			}
		})
	}
}

// A stop from before the press, handled only after the press came in, must not
// end the press's recall: the stand-down checks use the time a press takes its
// turn, like the stamps they are compared with.
func TestAnOlderStopHandledLateLeavesThePressAlone(t *testing.T) {
	rig := newDoublePressRig(t, twoRowStore(t, true))
	anchor := make(chan time.Time, 1)
	rig.h.recallSlot = func(_ context.Context, _ int, press webui.SlotPress) bool {
		anchor <- press.At
		return true
	}
	rig.h.OnUserStop(context.Background())
	time.Sleep(50 * time.Millisecond) // past the coarse Windows clock
	came := time.Now().Add(-5 * time.Second)
	rig.h.OnPresetSelected(boxws.WithFrameTime(context.Background(), came), 1, key1Location, "One")
	at := <-anchor
	if rig.h.userStoppedSince(at) {
		t.Fatal("the stop from before the press ends its recall")
	}
	time.Sleep(50 * time.Millisecond)
	rig.h.OnUserStop(context.Background())
	if !rig.h.userStoppedSince(at) {
		t.Fatal("a stop after the press has to end its recall")
	}
}

// slowAgent is the agent's own handler behind a real bus connection, with the
// first selection held up the way a speaker short of memory holds it up.
type slowAgent struct {
	*presetWsHandler
	slow    time.Duration
	handled chan time.Time
}

func (s *slowAgent) OnConnected(context.Context) {}

func (s *slowAgent) OnPresetSelected(ctx context.Context, slot int, location, title string) {
	s.handled <- time.Now()
	s.presetWsHandler.OnPresetSelected(ctx, slot, location, title)
	time.Sleep(s.slow)
	s.slow = 0
}

// The whole way from the socket: the second press waits behind the first one's
// slow handler and still makes a double press; two presses a second and a half
// apart, handled back to back, do not.
func TestDoublePressThroughASlowBus(t *testing.T) {
	for _, tc := range []struct {
		name string
		gap  time.Duration
		row2 bool
	}{
		{"two quick presses", 250 * time.Millisecond, true},
		{"two single presses", 1500 * time.Millisecond, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			up := websocket.Upgrader{Subprotocols: []string{"gabbo"}, CheckOrigin: func(*http.Request) bool { return true }}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, err := up.Upgrade(w, r, nil)
				if err != nil {
					return
				}
				defer conn.Close()
				frame := []byte(fmt.Sprintf(`<updates deviceID="AA"><nowSelectionUpdated><preset id="1"><ContentItem source="UPNP" location="%s"><itemName>One</itemName></ContentItem></preset></nowSelectionUpdated></updates>`, key1Location))
				_ = conn.WriteMessage(websocket.TextMessage, frame)
				time.Sleep(tc.gap)
				_ = conn.WriteMessage(websocket.TextMessage, frame)
				_, _, _ = conn.ReadMessage()
			}))
			defer srv.Close()
			rig := newDoublePressRig(t, twoRowStore(t, true))
			h := &slowAgent{presetWsHandler: rig.h, slow: 2 * time.Second, handled: make(chan time.Time, 4)}
			client := boxws.New(slog.New(slog.NewTextHandler(io.Discard, nil)), "ws"+strings.TrimPrefix(srv.URL, "http"), h)
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan struct{})
			go func() { client.Run(ctx); close(done) }()
			defer func() { cancel(); <-done }()
			rig.waitRow1(t)
			if tc.row2 {
				if got := rig.waitRow2(t); got != 7 {
					t.Fatalf("row 2 played slot %d, want 7", got)
				}
			} else {
				rig.waitRow1(t)
				if _, row2 := rig.counts(); row2 != 0 {
					t.Fatal("two single presses played row 2")
				}
			}
			if d := (<-h.handled).Sub(<-h.handled); d > -2*time.Second {
				t.Fatalf("the second press was handled %v after the first, the test needs it held up", -d)
			}
		})
	}
}

// Tap, then hold: the hold belongs to the tap by when the tap's frame came in,
// so a tap handled late still saves onto the second row.
func TestTapHoldIsMeasuredByArrival(t *testing.T) {
	r := newTapHoldRig(t)
	rig := newDoublePressRig(t, twoRowStore(t, false))
	rig.h.holdSaver = r.hs
	rig.h.snapshotFn = func([]byte) webui.PlayingSnapshot { return spotifyBefore }
	rig.h.OnPresetSelected(boxws.WithFrameTime(context.Background(), r.at(0)), 1, key1Location, "One")
	r.press("PRESET_1", boxlog.ProducerConsole, boxlog.OriginTrace, 500)
	r.gesture(true, 2100)
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.rowTwo) != 1 || r.rowTwo[0] != 7 || len(r.saves) != 0 {
		t.Fatalf("row 2 saves %v, row 1 saves %v, want slot 7 on row 2 only", r.rowTwo, r.saves)
	}
}

// A hold alone brings no selection frame and is no press pair.
func TestAHoldAfterASinglePressIsNoDoublePress(t *testing.T) {
	r := newHoldRig(t)
	rig := newDoublePressRig(t, twoRowStore(t, true))
	rig.h.holdSaver = r.hs
	r.press("PRESET_1", boxlog.ProducerConsole, boxlog.OriginTrace, 0)
	r.gesture(true, 1600)
	if got := r.savedSlots(); len(got) != 1 || got[0] != 1 {
		t.Fatalf("saved %v, want key 1", got)
	}
	// The next tap is a first press.
	if plan, _, _ := rig.h.planPress(1, r.at(2500)); plan != planSingle {
		t.Fatal("the tap after a hold paired with it")
	}
}
