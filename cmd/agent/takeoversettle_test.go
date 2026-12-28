package main

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/JRpersonal/streborn/internal/webui"
)

// nativeKey1 is key 1 in the form the speaker plays by itself.
var nativeKey1 = webui.OrionStationLocation("http://127.0.0.1:8888/stream/1", "One", "")

// shortTakeoverSettle keeps a test that never reports the speaker's give-up
// from waiting out the full cap.
func shortTakeoverSettle(t *testing.T) {
	t.Helper()
	old := takeoverSettleMax
	takeoverSettleMax = 150 * time.Millisecond
	t.Cleanup(func() { takeoverSettleMax = old })
}

// The field case from a Portable (2026-12-14): a Home Assistant automation
// started its stream 0.4 s after the webhook, and the speaker's give-up of the
// refused station took it down 0.2 s later. The webhook must wait for that
// give-up.
func TestTakeoverWebhookWaitsForTheSpeakerToGiveUpItsStart(t *testing.T) {
	rig := newDoublePressRig(t, twoRowStore(t, false))
	wh, hits := webhookHits(t, []int{1}, nil)
	rig.h.webhooks = wh
	ctx := context.Background()
	rig.h.OnPresetSelected(ctx, 1, nativeKey1, "One")
	select {
	case <-hits:
		t.Fatal("the webhook fired while the speaker was still starting the key's station")
	case <-time.After(400 * time.Millisecond):
	}
	// Still starting: a source on the way is no give-up.
	rig.h.OnSourceChanged(ctx, "STANDBY", "LOCAL_INTERNET_RADIO")
	select {
	case <-hits:
		t.Fatal("the webhook fired on the speaker switching to the station, before its give-up")
	case <-time.After(200 * time.Millisecond):
	}
	rig.h.OnSourceChanged(ctx, "LOCAL_INTERNET_RADIO", "INVALID_SOURCE")
	select {
	case <-hits:
	case <-time.After(time.Second):
		t.Fatal("the webhook did not fire once the speaker gave up its start")
	}
}

// A speaker that never reports a give-up still gets the webhook, after the cap.
func TestTakeoverWebhookFiresAfterTheCapWithoutAGiveUp(t *testing.T) {
	shortTakeoverSettle(t)
	rig := newDoublePressRig(t, twoRowStore(t, false))
	wh, hits := webhookHits(t, []int{1}, nil)
	rig.h.webhooks = wh
	start := time.Now()
	rig.h.OnPresetSelected(context.Background(), 1, nativeKey1, "One")
	waitHit(t, hits)
	if waited := time.Since(start); waited < takeoverSettleMax {
		t.Fatalf("webhook after %v, want it held for the cap of %v", waited, takeoverSettleMax)
	}
}

// An additional-mode key plays its station, so its webhook never waits.
func TestAdditionalWebhookDoesNotWaitForTheSpeaker(t *testing.T) {
	rig := newDoublePressRig(t, twoRowStore(t, false))
	wh, hits := webhookHits(t, nil, []int{1})
	rig.h.webhooks = wh
	rig.h.OnPresetSelected(context.Background(), 1, key1Location, "One")
	select {
	case <-hits:
	case <-time.After(takeoverSettleMax / 2):
		t.Fatal("an additional-mode webhook must fire right away")
	}
}

// settleEvent is something the speaker does at a time after the press.
type settleEvent struct {
	at time.Duration
	do func(*takeoverSettle)
}

func src(from, to string) func(*takeoverSettle) {
	return func(s *takeoverSettle) { s.sourceChanged(from, to) }
}
func refuse(slot int) func(*takeoverSettle) {
	return func(s *takeoverSettle) { s.streamRefused(slot) }
}
func boxErr(v string) func(*takeoverSettle) {
	return func(s *takeoverSettle) { s.boxError(v) }
}

func TestTakeoverSettleSignals(t *testing.T) {
	const ms = time.Millisecond
	const foreign = "/v1/playback/station/s1234"
	awake := func(source string) func(*takeoverSettle) {
		return func(s *takeoverSettle) {
			s.sourceChanged("AUX", source)
			time.Sleep(time.Minute)
		}
	}
	// The selection frame of a press changes the source just before the press.
	pressedFrom := func(source string) func(*takeoverSettle) {
		return func(s *takeoverSettle) {
			awake(source)(s)
			s.sourceChanged(source, srcRadio)
		}
	}
	for _, tc := range []struct {
		name     string
		location string
		before   func(*takeoverSettle)
		events   []settleEvent
		want     time.Duration
		by       string
	}{
		{"source edge while playing", nativeKey1, awake(srcRadio),
			[]settleEvent{{900 * ms, refuse(1)}, {1079 * ms, src(srcRadio, srcInvalid)}}, 1079 * ms, settledBySource},
		{"already INVALID_SOURCE, fetch refused, no edge", nativeKey1, pressedFrom(srcInvalid),
			[]settleEvent{{800 * ms, refuse(1)}}, 1400 * ms, settledByRefusal},
		{"refusal then the speaker's error", nativeKey1, pressedFrom(srcInvalid),
			[]settleEvent{{800 * ms, refuse(1)}, {900 * ms, boxErr("3101")}}, 1200 * ms, settledByBoxError},
		{"a repeated fetch restarts the margin", nativeKey1, awake(srcRadio),
			[]settleEvent{{800 * ms, refuse(1)}, {1200 * ms, refuse(1)}}, 1800 * ms, settledByRefusal},
		{"already INVALID_SOURCE, nothing tried", nativeKey1, pressedFrom(srcInvalid),
			nil, takeoverIdleInvalid, settledByIdle},
		{"key without a station, speaker idle", key1Location, awake(srcInvalid),
			nil, takeoverIdleUPnP, settledByIdle},
		{"key without a station, music keeps playing", key1Location, awake("UPNP"),
			nil, takeoverIdleUPnP, settledByIdle},
		{"key without a station the speaker does fetch", key1Location, awake("UPNP"),
			[]settleEvent{{900 * ms, refuse(1)}}, 1500 * ms, settledByRefusal},
		{"another slot's refusal and errors without one do not count", nativeKey1, awake(srcRadio),
			[]settleEvent{{100 * ms, refuse(2)}, {200 * ms, boxErr("3101")}, {300 * ms, boxErr("1036")}}, takeoverSettleMax, settledByCap},
		{"1036 after a refusal is not the give-up", nativeKey1, awake(srcRadio),
			[]settleEvent{{800 * ms, refuse(1)}, {900 * ms, boxErr("1036")}}, 1400 * ms, settledByRefusal},
		{"out of standby, late give-up", nativeKey1, pressedFrom("STANDBY"),
			[]settleEvent{{2900 * ms, refuse(1)}, {3000 * ms, src(srcRadio, srcInvalid)}}, 3000 * ms, settledBySource},
		{"out of standby, key without a station", key1Location, pressedFrom("STANDBY"),
			nil, takeoverSettleMax, settledByCap},
		{"still in standby at the press", key1Location, awake("STANDBY"),
			nil, takeoverSettleMax, settledByCap},
		{"standby left only after the press", key1Location, nil,
			[]settleEvent{{600 * ms, src("STANDBY", "UPNP")}, {2500 * ms, src("UPNP", srcInvalid)}}, 2500 * ms, settledBySource},
		{"the speaker's own preset", foreign, pressedFrom(srcInvalid),
			nil, takeoverSettleMax, settledByCap},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var s takeoverSettle
				if tc.before != nil {
					tc.before(&s)
				}
				w := s.arm(1, tc.location)
				for _, e := range tc.events {
					time.AfterFunc(e.at, func() { e.do(&s) })
				}
				waited, by := s.waitSettled(w, nil)
				if waited != tc.want || by != tc.by {
					t.Fatalf("released after %v by %q, want %v by %q", waited, by, tc.want, tc.by)
				}
				// Whatever still arrives finds nothing to release.
				time.Sleep(2 * takeoverSettleMax)
				if s.release("late") {
					t.Fatal("the waiter was left behind")
				}
			})
		})
	}
}

func TestTakeoverSettleSecondPressReleasesTheFirst(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var s takeoverSettle
		first := s.arm(1, key1Location)
		time.Sleep(400 * time.Millisecond)
		second := s.arm(1, key1Location)
		if waited, by := s.waitSettled(first, nil); waited != 0 || by != settledByNewPress {
			t.Fatalf("first press released after %v by %q", waited, by)
		}
		// The first press's own deadline must not release the second.
		if waited, by := s.waitSettled(second, nil); waited != takeoverIdleUPnP || by != settledByIdle {
			t.Fatalf("second press released after %v by %q", waited, by)
		}
	})
}

// A double press plays the key's second row; the webhook of its first half
// goes out then instead of waiting for a start that no longer happens.
func TestTakeoverWebhookGoesOutWhenTheDoublePressPlaysRowTwo(t *testing.T) {
	rig := newDoublePressRig(t, twoRowStore(t, true))
	wh, hits := webhookHits(t, []int{1}, nil)
	rig.h.webhooks = wh
	ctx := context.Background()
	start := time.Now()
	rig.h.OnPresetSelected(ctx, 1, nativeKey1, "One")
	rig.h.OnPresetSelected(ctx, 1, nativeKey1, "One")
	rig.waitRow2(t)
	waitHit(t, hits)
	if waited := time.Since(start); waited > 2*time.Second {
		t.Fatalf("webhook only after %v", waited)
	}
	select {
	case <-hits:
		t.Fatal("a double press must fire the webhook once")
	case <-time.After(200 * time.Millisecond):
	}
}
