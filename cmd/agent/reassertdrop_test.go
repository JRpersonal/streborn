package main

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/presets"
)

// dropRig is a loopRig whose sleeps move a simulated clock, set up like the
// Wave of discussion #2829 (local times of its log): STR's account re-assert
// went out at 11:06:42 while the speaker was in standby and nothing has
// written the keys since.
type dropRig struct {
	*loopRig
	g        *reonboardRig
	userPlay time.Time
	passAt   []time.Time
}

func dropClock(h, m, s int) time.Time { return time.Date(2026, 12, 29, h, m, s, 0, time.UTC) }

func newDropRig(t *testing.T) *dropRig {
	t.Helper()
	d := &dropRig{loopRig: newLoopRig(t).steady(), g: newReonboardRig(t)}
	d.g.sent, d.g.done = dropClock(11, 6, 42), dropClock(11, 6, 43)
	d.g.now = dropClock(11, 6, 49)
	d.src = "STANDBY"
	d.missing = []int{1, 2, 3, 4, 5, 6}
	r := d.r
	r.forceHeld = true // held since the 11:01 session, as in the log
	r.fullPresetWriteAt.Store(dropClock(11, 0, 24).Unix())
	r.keysAllNative = func() bool { return true }
	r.sleep = func(dt time.Duration) { d.g.now = d.g.now.Add(dt) }
	r.pass = func(force bool) bool {
		d.passes = append(d.passes, force)
		d.passAt = append(d.passAt, d.g.now)
		r.fullPresetWriteAt.Store(d.g.now.Unix())
		return true
	}
	// The play stamp lives on the wall clock (sinceLastUserPlay).
	r.setLastUserPlayStart(func() time.Time {
		if d.userPlay.IsZero() {
			return time.Time{}
		}
		return time.Now().Add(-d.g.now.Sub(d.userPlay))
	})
	return d
}

// playing puts the rig at the moment the forced pass first sees the woken
// speaker play, 11:10:50.
func (d *dropRig) playing() *dropRig {
	d.g.now = dropClock(11, 10, 50)
	d.userPlay = dropClock(11, 10, 38)
	d.src, d.loopRig.playing = "LOCAL_INTERNET_RADIO", true
	return d
}

func (d *dropRig) stepUntil(end time.Time) {
	for d.g.now.Before(end) && len(d.passes) == 0 {
		d.r.step()
	}
}

// The reporter's timeline. Asleep, nothing is written (#119). A play wakes the
// speaker, and the keys are back within a minute of it, not at 11:22:22.
func TestReassertDropKeysComeBackSoonAfterTheWake(t *testing.T) {
	d := newDropRig(t)
	d.r.asks.requestUrgent(nil, "paired")
	d.r.step()
	if len(d.passes) != 0 || d.listReads != 0 {
		t.Fatalf("a sleeping speaker must not be written to (passes %v, list reads %d)", d.passes, d.listReads)
	}

	d.playing()
	d.r.asks.request(nil, "standby-exit")
	d.r.step()
	if len(d.passes) != 0 {
		t.Fatal("the first look must not write into a play that has only just started")
	}
	d.stepUntil(dropClock(11, 22, 22))
	if !reflect.DeepEqual(d.passes, []bool{true}) {
		t.Fatalf("passes = %v, want the keys written back", d.passes)
	}
	if limit := dropClock(11, 11, 40); d.passAt[0].After(limit) {
		t.Errorf("keys written back at %s, want by %s", d.passAt[0].Format("15:04:05"), limit.Format("15:04:05"))
	}
}

// A session too short for a steady look writes nothing, and standby in between
// starts the steady time over.
func TestReassertDropShortSessionsStartOver(t *testing.T) {
	d := newDropRig(t).playing()
	d.r.step()
	d.src, d.loopRig.playing = "STANDBY", false
	d.r.step()
	d.src, d.loopRig.playing = "LOCAL_INTERNET_RADIO", true
	d.r.step()
	if len(d.passes) != 0 {
		t.Fatal("the first look after a wake must not count the play from before the standby")
	}
	d.r.step()
	if len(d.passes) != 1 {
		t.Fatalf("passes = %v, want the write on the second look", d.passes)
	}
}

// Everything that could interrupt the music, or is not this case, keeps the
// ordinary hold.
func TestReassertDropKeepsTheHold(t *testing.T) {
	for name, tc := range map[string]struct {
		set       func(d *dropRig)
		listReads int
	}{
		"STR's own UPnP stream":        {func(d *dropRig) { d.src = "UPNP" }, 0},
		"a paused station":             {func(d *dropRig) { d.loopRig.playing, d.paused = false, true }, 0},
		"AirPlay":                      {func(d *dropRig) { d.src = "AIRPLAY" }, 0},
		"a key in another form":        {func(d *dropRig) { d.r.keysAllNative = func() bool { return false } }, 0},
		"no re-assert in this process": {func(d *dropRig) { d.g.sent, d.g.done = time.Time{}, time.Time{} }, 0},
		"already written since":        {func(d *dropRig) { d.r.fullPresetWriteAt.Store(dropClock(11, 7, 0).Unix()) }, 0},
		"another station just picked": {func(d *dropRig) {
			d.r.setLastUserPlayStart(func() time.Time { return time.Now().Add(-5 * time.Second) })
		}, 0},
		// Settled by one read, however long the play goes on.
		"every key listed": {func(d *dropRig) { d.missing = nil }, 1},
	} {
		t.Run(name, func(t *testing.T) {
			d := newDropRig(t).playing()
			tc.set(d)
			for range 6 {
				d.r.step()
			}
			if len(d.passes) != 0 || !d.r.forceHeld {
				t.Fatalf("passes = %v, held = %v, want the pass held", d.passes, d.r.forceHeld)
			}
			if d.listReads != tc.listReads {
				t.Errorf("list reads = %d, want %d", d.listReads, tc.listReads)
			}
		})
	}
}

// An unreadable list says nothing: hold, and look again at the next retry.
func TestReassertDropUnreadableListIsAskedAgain(t *testing.T) {
	d := newDropRig(t).playing()
	d.listErr = errors.New("presets unreadable")
	d.r.step()
	d.r.step()
	if len(d.passes) != 0 {
		t.Fatal("an unreadable list must not release the pass")
	}
	d.listErr = nil
	d.r.step()
	if len(d.passes) != 1 {
		t.Fatalf("passes = %v, want the write once the list is readable", d.passes)
	}
}

// Which keys go out in a form that leaves a running station alone.
func TestAllKeysWriteNatively(t *testing.T) {
	nativeReady.Lock()
	prevChecked, prevOK, prevDisabled := nativeReady.checked, nativeReady.ok, nativeReady.disabled
	nativeReady.checked, nativeReady.ok, nativeReady.disabled = time.Now(), true, false
	nativeReady.Unlock()
	t.Cleanup(func() {
		nativeReady.Lock()
		nativeReady.checked, nativeReady.ok, nativeReady.disabled = prevChecked, prevOK, prevDisabled
		nativeReady.Unlock()
	})
	radio := presets.Preset{Slot: 1, Name: "A", Type: "radio", StreamURL: "http://radio.example/a"}
	for name, tc := range map[string]struct {
		extra []presets.Preset
		want  bool
	}{
		"radio only":                {nil, true},
		"a Spotify key":             {[]presets.Preset{{Slot: 2, Name: "B", Type: "spotify", URI: "spotify:playlist:x"}}, false},
		"a double press on row two": {[]presets.Preset{{Slot: 9, Name: "C", Type: "radio", StreamURL: "http://radio.example/c"}}, false},
	} {
		t.Run(name, func(t *testing.T) {
			store := presets.New()
			for _, p := range append([]presets.Preset{radio}, tc.extra...) {
				_ = store.SetSlot(p) // pathless: kept in memory, only the save is refused
			}
			r := newTestReconciler(t)
			r.store = store
			if got := r.allKeysWriteNatively(); got != tc.want {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}
