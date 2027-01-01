package main

import (
	"context"
	"testing"
	"time"
)

// newNetworkHoldRig is the office measurement of 2027-01-01: key 1 plays, a
// hold of key 3 over the speaker's own API made the firmware move the station
// from key 1 to key 3, STR refused it, and the speaker was switched off moments
// later, 28 s after the play was started.
func newNetworkHoldRig(t *testing.T) (d *dropRig, good map[int]string) {
	t.Helper()
	d = newAccountReadRig(t)
	lateAccountRead.Store(0)
	d.r.recheck.Store(false)
	good = map[int]string{}
	for slot := 1; slot <= 6; slot++ {
		p, _ := d.r.store.Get(slot)
		good[slot] = nativePresetLocation(context.Background(), fakeDropHost, p)
	}
	d.userPlay = d.g.now.Add(-28 * time.Second)
	d.box.set(func() {
		for slot, loc := range good {
			d.box.keys[slot] = loc
		}
		delete(d.box.keys, 1)
		d.box.keys[3] = good[1]
	})
	d.staysAsleep()
	return d, good
}

// Both keys are back about a minute after the speaker was switched off, not at
// the next five-minute check, with one write each and none later.
func TestKeysTheSpeakerMovedItselfComeBackSoonAfterStandby(t *testing.T) {
	d, good := newNetworkHoldRig(t)
	start := d.g.now
	d.r.step()
	if n := d.writes(); n != 0 {
		t.Fatalf("%d key writes while a play may still be starting", n)
	}
	d.r.step()
	d.box.set(func() {
		if d.box.keys[1] != good[1] || d.box.keys[3] != good[3] {
			t.Error("the keys are not back after the second look")
		}
	})
	if took := d.r.asleepWriteAt.Sub(start); took > time.Minute {
		t.Errorf("the keys came back after %v", took)
	}
	d.steps(8 * 12) // eight hours
	if n := d.writes(); n != 2 {
		t.Errorf("%d key writes over the night, want one per key", n)
	}
}

// A play that is on its way out of standby still holds the early look.
func TestTheEarlyLookStillWaitsForAPlayOutOfStandby(t *testing.T) {
	d, _ := newNetworkHoldRig(t)
	d.r.step()
	d.userPlay = d.g.now.Add(-5 * time.Second)
	d.r.step()
	if n := d.writes(); n != 0 {
		t.Errorf("%d key writes into a play that wakes the speaker", n)
	}
	recall := true
	d.userPlay = time.Time{}
	d.r.recallActiveWithin = func(time.Duration) bool { return recall }
	d.r.step()
	if n := d.writes(); n != 0 {
		t.Errorf("%d key writes into a key recall", n)
	}
	recall = false
	d.r.step()
	if n := d.writes(); n != 2 {
		t.Errorf("%d key writes once nothing starts any more, want 2", n)
	}
}
