package webui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
)

const selfHost = "192.0.2.10"

func (f *fakeBox) eventList() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.events...)
}

func (f *fakeBox) level(host string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.levels[host]
}

// setsFor returns the levels written to host, in order, split at its
// switch-off: before and after.
func setsFor(events []string, host string) (before, after []int, off bool) {
	for _, e := range events {
		if e == "off "+host {
			off = true
			continue
		}
		var h string
		var n int
		if _, err := fmt.Sscanf(e, "set %s %d", &h, &n); err != nil || h != host {
			continue
		}
		if off {
			after = append(after, n)
		} else {
			before = append(before, n)
		}
	}
	return before, after, off
}

func TestSleepFadeFor(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ d, want time.Duration }{
		{15 * time.Minute, 2 * time.Minute},
		{4 * time.Minute, 2 * time.Minute},
		{time.Minute, 30 * time.Second},
		{10 * time.Millisecond, 5 * time.Millisecond},
	} {
		if got := sleepFadeFor(c.d); got != c.want {
			t.Errorf("sleepFadeFor(%v) = %v, want %v", c.d, got, c.want)
		}
	}
}

// The feature itself: the level goes down step by step to 0, the speaker
// switches off only then, and afterwards the level is back where it was, so
// the next power-on is not silent.
func TestSleepFadesOutThenSwitchesOffThenPutsTheLevelBack(t *testing.T) {
	t.Parallel()
	f := &fakeBox{source: "UPNP", levels: map[string]int{selfHost: 20}}
	s := newSleepServer()
	f.install(s)

	s.armSleep(200*time.Millisecond, false)
	if !waitFor(func() bool { _, after, _ := setsFor(f.eventList(), selfHost); return len(after) > 0 }) {
		t.Fatalf("the level was never put back; events: %v", f.eventList())
	}
	before, after, off := setsFor(f.eventList(), selfHost)
	if !off {
		t.Fatalf("the speaker was never switched off; events: %v", f.eventList())
	}
	if len(before) < 3 {
		t.Errorf("the fade wrote %v, want several steps down", before)
	}
	for i := 1; i < len(before); i++ {
		if before[i] >= before[i-1] {
			t.Errorf("the fade went up or stood still: %v", before)
			break
		}
	}
	if len(before) == 0 || before[len(before)-1] != 0 {
		t.Errorf("the fade ended at %v, want 0 before the switch-off", before)
	}
	if len(after) != 1 || after[0] != 20 {
		t.Errorf("after the switch-off the level was set to %v, want just 20", after)
	}
}

// Somebody turning the volume up during the fade is still listening: the
// speaker stays on and keeps the level they chose.
func TestSleepFadeStopsWhenTheVolumeIsTurnedUp(t *testing.T) {
	t.Parallel()
	f := &fakeBox{source: "UPNP", levels: map[string]int{selfHost: 20}}
	// The person's volume key, right after the fade's second step. Counted,
	// not matched on a level: the fade steps by elapsed time and can skip
	// any given level on a busy machine (see the turned-down test below).
	steps := 0
	f.onSet = func(f *fakeBox, host string, level int) {
		if host != selfHost {
			return
		}
		steps++
		if steps == 2 {
			f.levels[host] = 25
		}
	}
	s := newSleepServer()
	f.install(s)

	s.armSleep(2*time.Second, false) // fade from 1 s to 2 s
	time.Sleep(2500 * time.Millisecond)
	if got := f.offList(); len(got) != 0 {
		t.Errorf("the speaker was switched off although the volume was turned up: %v", got)
	}
	if sleepGet(t, s)["active"] != false {
		t.Error("the timer is still armed after the volume was turned up")
	}
	if got := f.level(selfHost); got != 25 {
		t.Errorf("level = %d, want the 25 the person set", got)
	}
}

// Turning it down only speeds the fade up: the speaker still goes off.
func TestSleepFadeCarriesOnWhenTheVolumeIsTurnedDown(t *testing.T) {
	t.Parallel()
	f := &fakeBox{source: "UPNP", levels: map[string]int{selfHost: 40}}
	// The person turns it down right after the fade's SECOND step. Counted,
	// not matched on a level: the fade steps by elapsed time, so on a busy
	// machine it skips levels, and a trigger on "38" never fired when the
	// second step happened to be 36 (about 1 run in 10).
	steps := 0
	f.onSet = func(f *fakeBox, host string, level int) {
		if host != selfHost {
			return
		}
		steps++
		if steps == 2 {
			f.levels[host] = 10
		}
	}
	s := newSleepServer()
	f.install(s)

	s.armSleep(400*time.Millisecond, false)
	if !waitFor(func() bool { return len(f.offList()) == 1 }) {
		t.Fatalf("the speaker was not switched off; events: %v", f.eventList())
	}
	before, _, _ := setsFor(f.eventList(), selfHost)
	if len(before) < 2 {
		t.Fatalf("the fade wrote %v, want at least the two steps before the person's change", before)
	}
	for _, n := range before[2:] { // two fade steps, then the person's 10
		if n > 10 {
			t.Errorf("after the person turned it down to 10 the fade wrote %d: %v", n, before)
			break
		}
	}
	if !waitFor(func() bool { return f.level(selfHost) == 40 }) {
		t.Errorf("level after the switch-off = %d, want the 40 from before the fade", f.level(selfHost))
	}
}

// Cancelling during the fade (the phone, the sleep key) gives the music back
// at the level it had.
func TestSleepFadeCancelledPutsTheLevelBackAtOnce(t *testing.T) {
	t.Parallel()
	f := &fakeBox{source: "UPNP", levels: map[string]int{selfHost: 20}}
	s := newSleepServer()
	f.install(s)

	s.armSleep(2*time.Second, false)
	if !waitForLong(3*time.Second, func() bool { return f.level(selfHost) < 18 }) {
		t.Fatalf("the fade never started; events: %v", f.eventList())
	}
	s.cancelSleep("user")
	if !waitFor(func() bool { return f.level(selfHost) == 20 }) {
		t.Errorf("level after the cancel = %d, want 20 back", f.level(selfHost))
	}
	time.Sleep(100 * time.Millisecond)
	if got := f.offList(); len(got) != 0 {
		t.Errorf("a timer cancelled during the fade switched the speaker off: %v", got)
	}
}

// A speaker that did not go to standby is not turned up again: the timer was
// set so it would go quiet.
func TestSleepFadeLeavesASpeakerThatStayedOnQuiet(t *testing.T) {
	t.Parallel()
	f := &fakeBox{source: "UPNP", levels: map[string]int{selfHost: 20}, fail: map[string]bool{selfHost: true}}
	s := newSleepServer()
	f.install(s)

	s.armSleep(100*time.Millisecond, false)
	time.Sleep(400 * time.Millisecond)
	if got := f.level(selfHost); got != 0 {
		t.Errorf("level = %d on a speaker that stayed on, want the faded 0", got)
	}
}

// The levels the fade steps through are STR's: a volume frame during the fade
// must not become the level the next wake puts back.
func TestSleepFadeLevelsAreNotRememberedAsTheUsersLevel(t *testing.T) {
	t.Parallel()
	f := &fakeBox{source: "UPNP", levels: map[string]int{selfHost: 20}}
	s := newSleepServer()
	s.noteAwakeLevel(20)
	f.onSet = func(_ *fakeBox, host string, level int) {
		if host == selfHost && level > 0 {
			go s.NoteBoxVolumeLevel(level) // the gabbo frame of the write
		}
	}
	f.install(s)

	s.armSleep(200*time.Millisecond, false)
	if !waitFor(func() bool { _, after, _ := setsFor(f.eventList(), selfHost); return len(after) > 0 }) {
		t.Fatalf("the fade did not finish; events: %v", f.eventList())
	}
	time.Sleep(50 * time.Millisecond)
	if got := s.rememberedAwakeLevel(); got != 20 {
		t.Errorf("remembered level = %d after the fade, want 20", got)
	}
}

// A group timer fades the members with it and gives each its level back.
func TestSleepGroupFadeTurnsEveryMemberDownAndBack(t *testing.T) {
	t.Parallel()
	f := &fakeBox{source: "UPNP", levels: map[string]int{selfHost: 20, "192.0.2.20": 30, "192.0.2.30": 12}}
	s := newSleepServer()
	f.install(s)
	s.zones = fakeZoneStore(t, "192.0.2.20", "192.0.2.30")
	withSpeakers(s,
		map[string]boxapi.Zone{selfHost: {Master: "DEV-SELF", Members: []boxapi.ZoneMember{
			{DeviceID: "DEV-192.0.2.20", IP: "192.0.2.20"}, {DeviceID: "DEV-192.0.2.30", IP: "192.0.2.30"}}}},
		map[string]string{selfHost: "DEV-SELF"})

	s.armSleep(300*time.Millisecond, true)
	if !waitForLong(3*time.Second, func() bool {
		return len(f.offList()) == 3 && f.level(selfHost) == 20 && f.level("192.0.2.20") == 30 && f.level("192.0.2.30") == 12
	}) {
		t.Fatalf("not every speaker went off and came back to its level; events: %v", f.eventList())
	}
	for host, start := range map[string]int{selfHost: 20, "192.0.2.20": 30, "192.0.2.30": 12} {
		before, _, _ := setsFor(f.eventList(), host)
		if len(before) == 0 || before[len(before)-1] != 0 {
			t.Errorf("%s (from %d) faded through %v, want down to 0", host, start, before)
		}
	}
}

// A speaker at level 0 or 1 has nothing to fade: it is switched off as before
// and nothing is written.
func TestSleepFadeSkipsASilentSpeaker(t *testing.T) {
	t.Parallel()
	f := &fakeBox{source: "UPNP", levels: map[string]int{selfHost: 1}}
	s := newSleepServer()
	f.install(s)

	s.armSleep(50*time.Millisecond, false)
	if !waitFor(func() bool { return len(f.offList()) == 1 }) {
		t.Fatalf("the speaker was not switched off")
	}
	for _, e := range f.eventList() {
		if strings.HasPrefix(e, "set ") {
			t.Errorf("a level was written to a speaker at 1: %v", f.eventList())
			break
		}
	}
}

func waitForLong(d time.Duration, cond func() bool) bool {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(5 * time.Millisecond)
	}
	return cond()
}
