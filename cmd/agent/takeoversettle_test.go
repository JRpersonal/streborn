package main

import (
	"context"
	"testing"
	"time"
)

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
	rig.h.OnPresetSelected(ctx, 1, key1Location, "One")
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
	rig.h.OnPresetSelected(context.Background(), 1, key1Location, "One")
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

func TestTakeoverSettleSources(t *testing.T) {
	var s takeoverSettle
	if s.sourceChanged("INVALID_SOURCE") {
		t.Fatal("nothing armed, nothing to release")
	}
	first := s.arm()
	for _, src := range []string{"LOCAL_INTERNET_RADIO", "UPNP", "AUX", "SPOTIFY"} {
		if s.sourceChanged(src) {
			t.Fatalf("%s released the waiter, want only a give-up or standby to", src)
		}
	}
	// A newer press releases the older one's webhook.
	second := s.arm()
	select {
	case <-first:
	default:
		t.Fatal("a second takeover press must release the first one's webhook")
	}
	if !s.sourceChanged("STANDBY") {
		t.Fatal("standby must release the waiter")
	}
	select {
	case <-second:
	default:
		t.Fatal("the second waiter was not released")
	}
	if s.sourceChanged("INVALID_SOURCE") {
		t.Fatal("a released waiter must not be released twice")
	}
}
