package main

import (
	"testing"
	"time"
)

// newAccountReadRig is a speaker in the steady state, long after its boot, that
// has just read its account because a music server was added on another speaker
// of the home: its key list is empty and the key check is due.
func newAccountReadRig(t *testing.T) *dropRig {
	t.Helper()
	d := newDropRig(t)
	d.g.sent, d.g.done = time.Time{}, time.Time{}
	d.r.forceHeld = false
	d.r.started = d.g.now.Add(-92 * time.Minute)
	d.r.fullPresetWriteAt.Store(d.g.now.Add(-90 * time.Minute).Unix())
	d.readAccount()
	return d
}

// readAccount is one account read of the firmware with the check it arms.
func (d *dropRig) readAccount() {
	d.box.set(func() { clear(d.box.keys) })
	lateAccountRead.Store(d.g.now.UnixNano())
	d.g.now = d.g.now.Add(accountResyncDelay)
	d.r.recheck.Store(true)
}

func (d *dropRig) keysListed() int {
	d.box.mu.Lock()
	defer d.box.mu.Unlock()
	return len(d.box.keys)
}

// Awake and idle: the check writes the keys back.
func TestAccountReadKeysComeBackOnAnIdleSpeaker(t *testing.T) {
	d := newAccountReadRig(t)
	d.box.set(func() { d.box.source = "UPNP" })
	d.r.step()
	d.expect(t, 6, 0)
	d.steps(3)
	d.expect(t, 6, 0)
}

// Asleep: nothing is written however often the account changes and however
// long the night is, and the speaker is asked for no more than its state. The
// wake brings the keys back.
func TestAccountReadKeysWaitForTheWake(t *testing.T) {
	d := newAccountReadRig(t)
	d.r.step()
	lists := d.listReads()
	for range 5 {
		d.readAccount()
		d.steps(3)
	}
	d.expect(t, 0, 0)
	if got := d.listReads(); got != lists {
		t.Errorf("%d more list reads while asleep, want none", got-lists)
	}

	d.box.set(func() { d.box.source = "UPNP" })
	d.r.asks.request(nil, "standby-exit")
	d.r.step()
	d.expect(t, 6, 0)
	if d.keysListed() != 6 || d.r.heldAsleep {
		t.Errorf("%d keys, heldAsleep=%v after the wake", d.keysListed(), d.r.heldAsleep)
	}
}

// A wake nobody reported is found at the next maintenance pass.
func TestAccountReadKeysComeBackWithoutAWakeSignal(t *testing.T) {
	d := newAccountReadRig(t)
	d.r.step()
	d.box.set(func() { d.box.source = "UPNP" })
	d.r.step()
	d.expect(t, 6, 0)
}

// Woken for a group: writing the keys would start music (#900), so they wait
// until the wake has settled, and are not forgotten.
func TestAccountReadKeysWaitOutAGroupWake(t *testing.T) {
	d := newAccountReadRig(t)
	d.r.step()
	d.box.set(func() { d.box.source = "UPNP" })
	d.r.setQuietWakeEpisodeActive(func() bool { return true })
	d.r.asks.request(nil, "standby-exit")
	d.steps(3)
	d.expect(t, 0, 0)
	d.r.setQuietWakeEpisodeActive(nil)
	d.r.step()
	d.expect(t, 6, 0)
}

// Woken by a play: the keys follow once the station has settled.
func TestAccountReadKeysComeBackIntoTheStationThatWokeIt(t *testing.T) {
	d := newAccountReadRig(t)
	d.r.step()
	d.box.play("/station?data=a")
	d.r.asks.noteSourceChange()
	d.r.asks.request(nil, "standby-exit")
	d.r.step()
	d.expect(t, 0, 0)
	d.r.step()
	d.expect(t, 6, 0)
	d.steps(4)
	d.expect(t, 6, 0)
	if d.r.heldAsleep || d.r.forceHeld {
		t.Error("the writes answer the held pass")
	}
}

// While a station plays, the keys come back into it as after STR's own
// re-assert, also when a wake has just used the ask budget up.
func TestAccountReadKeysComeBackIntoARunningStation(t *testing.T) {
	d := newAccountReadRig(t)
	d.box.play("/station?data=a")
	d.r.asks.last.Store(time.Now().Unix())
	d.r.step() // the check: missing, held for the music
	d.expect(t, 0, 0)
	start := d.g.now
	d.steps(2)
	d.expect(t, 6, 0)
	if took := d.g.now.Sub(start); took > time.Minute {
		t.Errorf("took %v", took)
	}
	if len(d.passes) != 1 {
		t.Errorf("passes %v, want no full pass into the station", d.passes)
	}
}

// What the early writes leave alone keeps waiting here too.
func TestAccountReadKeysNeverInterrupt(t *testing.T) {
	for name, set := range map[string]func(d *dropRig){
		"AirPlay":       func(d *dropRig) { d.box.source = "AIRPLAY" },
		"UPnP stream":   func(d *dropRig) { d.box.source = "UPNP" },
		"a Spotify key": func(d *dropRig) { d.setKey(4, "spotify") },
		"in a group":    func(d *dropRig) { d.r.setGrouped(func() bool { return true }) },
	} {
		t.Run(name, func(t *testing.T) {
			d := newAccountReadRig(t)
			d.box.play("/station?data=a")
			set(d)
			d.steps(6)
			d.expect(t, 0, 0)
			if !d.r.forceHeld {
				t.Error("want the pass held")
			}
		})
	}
}

// A speaker that has just booted reads STANDBY before its first press and gets
// its keys then (#4), also after a second account read of the boot.
func TestAccountReadKeysAreWrittenDuringTheBoot(t *testing.T) {
	d := newAccountReadRig(t)
	d.r.started = d.g.now.Add(-30 * time.Second)
	d.r.step()
	if d.keysListed() != 6 {
		t.Errorf("%d keys on the freshly booted speaker, want 6", d.keysListed())
	}
}

// Asleep with every key listed, a pass still runs in full.
func TestSleepingSpeakerWithEveryKeyIsNotHeld(t *testing.T) {
	d := newAccountReadRig(t)
	d.box.set(func() {
		for slot := 1; slot <= 6; slot++ {
			d.box.keys[slot] = "/station?data=x"
		}
	})
	d.r.step()
	if d.r.heldAsleep {
		t.Error("nothing is missing, nothing to hold")
	}
}

func (d *dropRig) listReads() int { d.box.mu.Lock(); defer d.box.mu.Unlock(); return d.box.listReads }
