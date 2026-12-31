package main

import (
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/presets"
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

// staysAsleep makes the speaker fall back into standby after each key write, as
// the two sleeping ST10 of the field bundle did.
func (d *dropRig) staysAsleep() {
	d.box.set(func() { d.box.onWrite = func() { d.box.source = "STANDBY" } })
}

func (d *dropRig) writes() int {
	d.box.mu.Lock()
	defer d.box.mu.Unlock()
	return d.box.native + d.box.upnp
}

// The morning's key press must play: many speakers report no press on an empty
// key from standby. So the keys are back on the sleeping speaker minutes after
// one account change, written once, and the rest of the night is quiet.
func TestAccountReadKeysComeBackOnceOnASleepingSpeaker(t *testing.T) {
	d := newAccountReadRig(t)
	d.staysAsleep()
	d.r.step()
	if n := d.writes(); n != 0 {
		t.Fatalf("%d key writes seconds after the account read, want it settled first", n)
	}
	start := d.g.now
	for d.keysListed() < 6 && d.g.now.Sub(start) < time.Hour {
		d.r.step()
	}
	if took := d.g.now.Sub(start); took > 6*time.Minute {
		t.Errorf("the keys came back after %v", took)
	}
	d.steps(8 * 12) // eight hours
	if n := d.writes(); n != 6 {
		t.Errorf("%d key writes over the night, want one per key", n)
	}
}

// The evening of the field bundle, 21 account changes in 37 minutes: two
// rounds of writes at most, and every key there in the morning.
func TestAccountReadKeysSurviveAnEveningOfChanges(t *testing.T) {
	d := newAccountReadRig(t)
	d.staysAsleep()
	start := d.g.now
	for _, at := range []int{634, 687, 691, 1015, 1131, 1429, 1829, 1831, 1905, 1906, 1954, 1955, 2024, 2044, 2073, 2075, 2162, 2165, 2179} {
		for next := start.Add(time.Duration(at) * time.Second); d.g.now.Before(next); {
			d.r.step()
		}
		d.readAccount()
		d.r.step()
	}
	d.steps(12) // an hour
	if d.keysListed() != 6 {
		t.Errorf("%d keys, want 6", d.keysListed())
	}
	if n := d.writes(); n > 12 {
		t.Errorf("%d key writes, want at most two rounds", n)
	}
}

// A firmware that keeps reading its account does not keep the speaker awake:
// the writes end, and the wake brings the keys back.
func TestAccountReadKeyWritesIntoASleepAreBounded(t *testing.T) {
	d := newAccountReadRig(t)
	d.staysAsleep()
	for range 6 { // three hours apart: every pause is over each time
		d.steps(36)
		d.readAccount()
	}
	d.steps(36)
	if n, max := d.writes(), 6*len(asleepWriteQuiet); n != max {
		t.Fatalf("%d key writes into one sleep, want %d", n, max)
	}
	lists := d.listReads()
	d.steps(12)
	if got := d.listReads(); got != lists {
		t.Errorf("%d more list reads after the last write, want none", got-lists)
	}

	d.box.set(func() { d.box.source, d.box.onWrite = "UPNP", nil })
	d.r.asks.request(nil, "standby-exit")
	d.r.step()
	if d.keysListed() != 6 || d.r.keysHeld || d.r.asleepWrites != 0 {
		t.Errorf("after the wake: %d keys, keysHeld=%v, asleepWrites=%d", d.keysListed(), d.r.keysHeld, d.r.asleepWrites)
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
	if d.r.keysHeld || d.r.forceHeld {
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
	if d.r.keysHeld {
		t.Error("nothing is missing, nothing to hold")
	}
}

func (d *dropRig) listReads() int { d.box.mu.Lock(); defer d.box.mu.Unlock(); return d.box.listReads }

// expectHandOver runs the forced hand-over to its end: six keys, one write each.
func (d *dropRig) expectHandOver(t *testing.T) {
	t.Helper()
	for range 10 {
		d.r.step()
	}
	d.expect(t, 6, 0)
	if d.keysListed() != 6 || d.r.keysHeld {
		t.Errorf("%d keys, keysHeld=%v", d.keysListed(), d.r.keysHeld)
	}
}

// The check lands on a speaker that reads idle while something is only just
// starting on it. Nothing is written until that is over, and then it is.
func TestAccountReadCheckLeavesAStartAlone(t *testing.T) {
	t.Run("a play somebody asked for", func(t *testing.T) {
		d := newAccountReadRig(t)
		d.box.set(func() { d.box.source = "INVALID_SOURCE" })
		d.userPlay = d.g.now.Add(-2 * time.Second)
		for d.g.now.Sub(d.userPlay) < userPlayStartWindow-userPlayStartHoldRetry {
			d.r.step()
			d.expect(t, 0, 0)
		}
		d.expectHandOver(t)
	})
	t.Run("a wake for a group", func(t *testing.T) {
		d := newAccountReadRig(t)
		d.box.set(func() { d.box.source = "UPNP" })
		d.r.setQuietWakeEpisodeActive(func() bool { return true })
		d.steps(3)
		d.expect(t, 0, 0)
		d.r.setQuietWakeEpisodeActive(nil)
		d.expectHandOver(t)
	})
	t.Run("a preset key", func(t *testing.T) {
		d := newAccountReadRig(t)
		d.box.set(func() { d.box.source = "INVALID_SOURCE" })
		pressed := d.g.now
		d.r.recallActiveWithin = func(w time.Duration) bool { return d.g.now.Sub(pressed) < w }
		d.box.set(func() {
			d.box.onWrite = func() {
				if d.g.now.Sub(pressed) < 15*time.Second {
					t.Error("a key write into the recall")
				}
			}
		})
		d.expectHandOver(t)
	})
}

// Asleep and still starting: no write, and no busy loop either.
func TestAccountReadCheckAsleepWaitsForTheGroupWake(t *testing.T) {
	d := newAccountReadRig(t)
	d.g.now = d.g.now.Add(time.Hour)
	d.r.setQuietWakeEpisodeActive(func() bool { return true })
	start := d.g.now
	d.steps(3)
	d.expect(t, 0, 0)
	if d.g.now.Sub(start) < 10*time.Minute {
		t.Errorf("three passes took %v, want the maintenance cadence", d.g.now.Sub(start))
	}
}

// One loss, one write: keys the speaker does not keep are not written again
// before it reads its account once more.
func TestALossIsWrittenIntoASleepOnce(t *testing.T) {
	d := newAccountReadRig(t)
	d.staysAsleep()
	d.steps(2)
	if n := d.writes(); n != 6 {
		t.Fatalf("%d key writes, want 6", n)
	}
	d.box.set(func() { clear(d.box.keys) }) // gone again, no account read
	d.steps(4 * 12)
	if n := d.writes(); n != 6 {
		t.Errorf("%d key writes, want no second round without an account read", n)
	}
}

// A placeholder key is lost like any other.
func TestALostPlaceholderFollowsTheSameRule(t *testing.T) {
	d := newAccountReadRig(t)
	d.r.store = presets.New()
	_ = d.r.store.SetSlot(presets.Preset{Slot: presets.Row2Slot(1), Name: "Second", Type: "radio",
		StreamURL: "http://radio.example/2"})
	d.staysAsleep()
	d.r.step()
	if n := d.writes(); n != 0 || !d.r.keysHeld {
		t.Fatalf("%d writes seconds after the account read, keysHeld=%v", n, d.r.keysHeld)
	}
	d.steps(12)
	if n := d.writes(); n != 1 {
		t.Errorf("%d writes, want the placeholder once", n)
	}
}

// An ordinary pass that wrote every key back answers the drop.
func TestAnOrdinaryPassSettlesTheDrop(t *testing.T) {
	d := newAccountReadRig(t)
	d.box.set(func() { d.box.source = "UPNP" })
	if _, pending := d.r.keyDropPending(); !pending {
		t.Fatal("want the drop pending first")
	}
	d.r.step()
	if _, pending := d.r.keyDropPending(); pending || d.keysListed() != 6 {
		t.Errorf("pending=%v with %d keys on the speaker", pending, d.keysListed())
	}
	d.readAccount()
	if _, pending := d.r.keyDropPending(); !pending {
		t.Error("the next account read is a new drop")
	}
}

// The check's outcome reaches the brake.
func TestKeyChecksInARowAreCounted(t *testing.T) {
	d := newAccountReadRig(t)
	d.box.set(func() { d.box.source = "UPNP" })
	d.r.step()
	d.readAccount()
	d.r.step()
	if n := lateChecksGone.Load(); n != 2 {
		t.Errorf("%d checks counted, want 2", n)
	}
	d.r.recheck.Store(true)
	d.r.step()
	if n := lateChecksGone.Load(); n != 0 {
		t.Errorf("%d after a check that found every key", n)
	}
}

// The wake's own pass refills the list before the press is looked at. The press
// still met an empty key: it is played, and never read as a hold.
func TestAPressBeforeTheWritesIsADeadKey(t *testing.T) {
	d := newAccountReadRig(t)
	pressed := d.g.now
	d.box.set(func() { d.box.source = "UPNP" })
	d.r.asks.request(nil, "standby-exit")
	d.r.step()
	d.expect(t, 6, 0)
	verdict := func(slot int, at time.Time) deadKeyVerdict {
		return deadKeyOnBox(d.r.store, fakeDropHost, slot, at)
	}
	if v := verdict(1, pressed); !v.Dead {
		t.Errorf("the press before the writes: %+v", v)
	}
	if v := verdict(1, d.g.now.Add(time.Second)); v.Dead {
		t.Errorf("a press on the refilled key: %+v", v)
	}
	if !ownKeyStore(1) {
		// The firmware PUTs each written key to marge a moment later.
		d.g.now = pressed
		if !ownKeyStore(1) {
			t.Error("the echo of STR's own write reads as a hold on the speaker")
		}
	}
	d.g.now = pressed.Add(time.Hour)
	if ownKeyStore(1) {
		t.Error("an hour later a store is the speaker's own")
	}
}

// Switched off while the music still held the forced pass the wake had asked
// for: the hold ends with the music, and the sleeping speaker gets its lost
// keys like any other.
func TestAHeldPassThatFallsAsleepGetsItsKeysBack(t *testing.T) {
	for _, c := range []struct {
		name, source string
		lostBefore   bool // the account read came while it played
	}{
		{"radio, keys lost asleep", "LOCAL_INTERNET_RADIO", false},
		{"AirPlay, keys lost asleep", "AIRPLAY", false},
		{"AirPlay, keys lost before", "AIRPLAY", true},
		{"UPnP, keys lost before", "UPNP", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := newAccountReadRig(t)
			d.box.play("/station?data=a")
			d.box.set(func() {
				d.box.source = c.source
				if !c.lostBefore {
					for slot := 1; slot <= 6; slot++ {
						d.box.keys[slot] = "/station?data=x"
					}
				}
			})
			if !c.lostBefore {
				lateAccountRead.Store(0)
			}
			d.r.asks.request(nil, "standby-exit")
			d.r.step()
			if !d.r.forceHeld {
				t.Fatal("want the pass held by the music")
			}
			d.expect(t, 0, 0)

			d.box.set(func() { d.box.source = "STANDBY" })
			d.staysAsleep()
			if !c.lostBefore {
				d.r.step()
				d.readAccount()
			}
			for start := d.g.now; d.g.now.Sub(start) < 8*time.Hour; {
				d.r.step()
			}
			if n := d.writes(); n != 6 || d.keysListed() != 6 {
				t.Errorf("%d keys after %d writes, want 6 and one each", d.keysListed(), n)
			}

			passes := len(d.passes)
			d.box.set(func() { d.box.source, d.box.status, d.box.onWrite = "UPNP", "STOP_STATE", nil })
			d.r.asks.request(nil, "standby-exit")
			d.r.step()
			if len(d.passes) != passes+1 || !d.passes[passes] {
				t.Errorf("passes after the wake %v, want a forced one", d.passes[passes:])
			}
		})
	}
}

// A speaker that refuses its keys is still left alone all night.
func TestAFailedPassStaysHeldAsleep(t *testing.T) {
	d := newAccountReadRig(t)
	d.r.fullDone, d.r.forceHeld = false, true
	d.steps(8 * 12)
	d.expect(t, 0, 0)
}

// A press on a key that is already back is answered by the speaker, also while
// the rest of the round is still being written.
func TestAPressOnAKeyAlreadyBackIsNotDead(t *testing.T) {
	d := newAccountReadRig(t)
	d.box.set(func() {
		d.box.source = "UPNP"
		d.box.onWrite = func() { d.g.now = d.g.now.Add(time.Second) }
	})
	start := d.g.now
	d.r.step()
	between := start.Add(3500 * time.Millisecond) // three of six are written
	gone := 0
	for slot := 1; slot <= 6; slot++ {
		if keyWasGoneAt(slot, between) {
			gone++
		}
	}
	if gone != 3 {
		t.Errorf("%d keys count as gone in the middle of the round, want 3", gone)
	}
}

// A service the speaker does not offer is no key lost to an account read.
func TestAServiceKeyTheSpeakerCannotTakeIsNotGone(t *testing.T) {
	d := newAccountReadRig(t)
	d.box.set(func() { d.box.source = "UPNP" })
	_ = d.r.store.SetSlot(presets.Preset{Slot: 6, Name: "Service", Type: presets.TypeNative,
		Native: &presets.NativeItem{Source: "PANDORA", ItemType: "stationurl", Location: "1"}})
	d.r.step()
	d.r.recheck.Store(true)
	d.r.step()
	if d.keysListed() != 5 || d.r.keysGone || lateChecksGone.Load() != 0 {
		t.Errorf("%d keys, keysGone=%v, %d checks counted", d.keysListed(), d.r.keysGone, lateChecksGone.Load())
	}
}

// A key the speaker did not keep natively comes back in the UPnP form at the
// very end of the round. A press until then met an empty key.
func TestAPressBeforeTheLastResortWriteIsADeadKey(t *testing.T) {
	d := newAccountReadRig(t)
	var pressed time.Time
	d.box.set(func() {
		d.box.source, d.box.loseNative = "UPNP", true
		d.box.onWrite = func() {
			d.g.now = d.g.now.Add(time.Second)
			if d.box.upnp == 0 {
				pressed = d.g.now // after the last native try
			}
		}
	})
	d.r.step()
	d.expect(t, 12, 6)
	for slot := 1; slot <= 6; slot++ {
		if !keyWasGoneAt(slot, pressed) {
			t.Errorf("key %d counts as working before its last-resort write", slot)
		}
	}
}
