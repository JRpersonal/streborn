package main

// #2269: when STR wakes a speaker out of standby, the firmware's own power-on
// resume answers within about a second with 1036 (field bundles 2026-12, ST10:
// 0.2 to 1.4 s after the toggle). That rejection used to arm the urgent
// re-sync with dead-key evidence, and five minutes later the forced pass wrote
// into the music at its hold ceiling without reading the key list: an audible
// break on a library folder key, and six keys rewritten that the speaker still
// held. A 1036 right after STR's own wake now asks for a routine check; every
// other 1036 (a lost Bose session, #435) stays urgent.

import (
	"context"
	"io"
	"log/slog"
	"reflect"
	"testing"
	"time"
)

func TestWakeResume1036Window(t *testing.T) {
	t.Parallel()
	now := time.Now()
	cases := []struct {
		name   string
		wakeAt time.Time
		want   bool
	}{
		{"never woke", time.Time{}, false},
		{"field: 0.2 s after the toggle", now.Add(-183 * time.Millisecond), true},
		{"field: 1.4 s after the toggle", now.Add(-1132 * time.Millisecond), true},
		{"a slow box, at the window's edge", now.Add(-wake1036Window), true},
		{"past the window", now.Add(-wake1036Window - time.Millisecond), false},
		{"minutes later", now.Add(-5 * time.Minute), false},
		{"a toggle stamped after the rejection", now.Add(time.Second), false},
	}
	for _, tc := range cases {
		if got := wakeResume1036(tc.wakeAt, now); got != tc.want {
			t.Errorf("%s: wakeResume1036 = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// wake1036Handler is a handler wired to asks whose last own wake was ago
// before now (ago < 0: no wake seen, the seam returns the zero time).
func wake1036Handler(asks *resyncAsks, ago time.Duration) *presetWsHandler {
	h := &presetWsHandler{
		logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		resync: asks,
	}
	h.lastOwnWake = func() time.Time {
		if ago < 0 {
			return time.Time{}
		}
		return time.Now().Add(-ago)
	}
	return h
}

func TestAWakeTime1036AsksForARoutineCheck(t *testing.T) {
	t.Parallel()
	asks := newResyncAsks()
	h := wake1036Handler(asks, 800*time.Millisecond)
	before := time.Now()

	h.OnSourceRejected(context.Background())

	if !asks.ask.Load() {
		t.Fatal("the wake-time 1036 must still ask for a preset check")
	}
	if asks.keysDead.Load() {
		t.Fatal("the wake-time 1036 armed dead-key evidence; the forced pass would write into the music unread (#2269)")
	}
	if got, _ := asks.asker.Load().(string); got != "1036-wake" {
		t.Errorf("asker = %q, want 1036-wake", got)
	}
	if askerExpectsDeadKeys("1036-wake") {
		t.Error("1036-wake must not count as dead-key evidence")
	}
	if asks.urgentLast.Load() != 0 {
		t.Error("the wake-time 1036 spent the urgent budget a real session loss needs")
	}
	if h.lastSourceRejectTime().Before(before) {
		t.Error("the rejection stamp the recall verify re-points on must be kept on the wake path too")
	}
}

func TestA1036OutsideTheWakeWindowStaysUrgent(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		ago  time.Duration
	}{
		{"wake long ago", 5 * time.Minute},
		{"just past the window", wake1036Window + time.Second},
		{"STR never woke the speaker", -1},
	} {
		asks := newResyncAsks()
		h := wake1036Handler(asks, tc.ago)
		before := time.Now()
		h.OnSourceRejected(context.Background())
		if !asks.ask.Load() || !asks.keysDead.Load() {
			t.Errorf("%s: a 1036 outside the wake window must arm the urgent ask with dead-key evidence (ask %v, keysDead %v)",
				tc.name, asks.ask.Load(), asks.keysDead.Load())
		}
		if got, _ := asks.asker.Load().(string); got != "1036" {
			t.Errorf("%s: asker = %q, want 1036", tc.name, got)
		}
		if h.lastSourceRejectTime().Before(before) {
			t.Errorf("%s: the rejection stamp was not kept", tc.name)
		}
	}

	// A handler without the wake seam (tests of other paths, an agent built
	// without it) behaves exactly as before.
	asks := newResyncAsks()
	h := &presetWsHandler{resync: asks}
	h.OnSourceRejected(context.Background())
	if !asks.keysDead.Load() {
		t.Error("without the wake seam every 1036 stays urgent")
	}
}

// The field timeline through the real loop: the 1036 lands while a key plays,
// the forced pass is held on the music, and the ceiling decides.
func TestAWakeTime1036NeverWritesIntoTheMusicAtTheCeiling(t *testing.T) {
	t.Parallel()
	run := func(t *testing.T, sinceWake time.Duration, missing []int) *loopRig {
		t.Helper()
		rig := newLoopRig(t).steady()
		rig.playing = true
		rig.missing = missing
		h := wake1036Handler(rig.r.asks, sinceWake)

		h.OnSourceRejected(context.Background())
		rig.r.step()
		if len(rig.passes) != 0 || !rig.r.forceHeld {
			t.Fatalf("the asked-for pass must first wait for the music (passes %v, held %v)", rig.passes, rig.r.forceHeld)
		}
		rig.r.forceHeldSince = time.Now().Add(-forcedPlayHoldCeiling - time.Minute)
		rig.r.step()
		return rig
	}

	t.Run("wake-time 1036, every key listed: the pass keeps waiting", func(t *testing.T) {
		t.Parallel()
		rig := run(t, time.Second, nil)
		if len(rig.passes) != 0 {
			t.Fatalf("the forced pass wrote into the music although the speaker lists every key: %v", rig.passes)
		}
		if rig.listReads != 1 {
			t.Errorf("the ceiling reads the key list once, got %d reads", rig.listReads)
		}
		if !rig.r.forceHeld {
			t.Error("the pass must stay held until the music stops")
		}
	})
	t.Run("wake-time 1036, a key really missing: the pass still runs", func(t *testing.T) {
		t.Parallel()
		rig := run(t, time.Second, []int{2})
		if !reflect.DeepEqual(rig.passes, []bool{true}) {
			t.Fatalf("passes = %v, want the forced pass for the missing key", rig.passes)
		}
	})
	t.Run("1036 outside the wake window: the urgent pass runs as before", func(t *testing.T) {
		t.Parallel()
		rig := run(t, 5*time.Minute, nil)
		if !reflect.DeepEqual(rig.passes, []bool{true}) || rig.listReads != 0 {
			t.Fatalf("passes = %v, list reads = %d; a lost-session 1036 runs at the ceiling without reading the list", rig.passes, rig.listReads)
		}
	})
}
