package webui

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/alarm"
	"github.com/JRpersonal/streborn/internal/keyactions"
)

// fadeDoc is the weekday alarm at volume 25 with the fade-in on.
func fadeDoc() alarm.Document {
	d := weekdayDoc()
	d.Alarms[0].FadeIn = true
	return d
}

// newFadeHarness is the snooze harness with the level seams of the sleep fade
// (fakeBox) and a fade shrunk to 20 steps of 10 ms. The wake writes the level
// it is given, as wakeForAlarm does on a real speaker, and the speaker plays
// from the start unless a test says otherwise.
func newFadeHarness(t *testing.T, doc alarm.Document) (*alarmHarness, *fakeBox, *snoozeProbe) {
	t.Helper()
	h, p := newSnoozeHarness(t, doc)
	p.live("UPNP", true)
	f := &fakeBox{source: "UPNP", levels: map[string]int{}}
	f.install(h.s)
	h.s.alarmWakeBoxFn = func(_ context.Context, vol int) {
		h.wakes.Add(1)
		f.mu.Lock()
		if vol > 0 {
			f.levels[""] = vol
		}
		f.events = append(f.events, fmt.Sprintf("wake %d", vol))
		f.mu.Unlock()
		select {
		case h.volumes <- vol:
		default:
		}
	}
	times := *h.s.alarmTiming
	times.fadeIn = 200 * time.Millisecond
	times.fadeInTick = 10 * time.Millisecond
	h.s.alarmTiming = &times
	return h, f, p
}

// fadeWrites returns the levels the fade wrote to this speaker, in order.
func fadeWrites(f *fakeBox) []int {
	var out []int
	for _, e := range f.eventList() {
		if !strings.HasPrefix(e, "set ") {
			continue
		}
		var n int
		fields := strings.Fields(e)
		if _, err := fmt.Sscanf(fields[len(fields)-1], "%d", &n); err == nil {
			out = append(out, n)
		}
	}
	return out
}

func fadeHeld(s *Server) int {
	s.newPlayLevel.mu.Lock()
	defer s.newPlayLevel.mu.Unlock()
	return s.newPlayLevel.fading
}

func TestAlarmFadeInStart(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ target, want int }{
		{100, 5}, {25, 5}, {20, 4}, {10, 2}, {5, 1}, {3, 1}, {1, 1},
	} {
		if got := alarmFadeInStart(c.target); got != c.want {
			t.Errorf("alarmFadeInStart(%d) = %d, want %d", c.target, got, c.want)
		}
	}
}

// The feature itself: the alarm wakes quiet, never at 0, and the level rises
// in steps to the alarm's volume. Afterwards that volume is the speaker's own
// level, and the hold on the level state is gone.
func TestAlarmFadesInFromQuietToItsVolume(t *testing.T) {
	t.Parallel()
	h, f, _ := newFadeHarness(t, fadeDoc())
	h.ring(t)
	if v := <-h.volumes; v != 5 {
		t.Errorf("the alarm woke at %d, want the quiet start 5", v)
	}
	if !waitForLong(2*time.Second, func() bool { return f.level("") == 25 }) {
		t.Fatalf("the fade never reached 25; writes: %v", fadeWrites(f))
	}
	writes := fadeWrites(f)
	if len(writes) < 10 {
		t.Errorf("the fade wrote %v, want many small steps", writes)
	}
	for i := 1; i < len(writes); i++ {
		if writes[i] <= writes[i-1] {
			t.Errorf("the fade went down or stood still: %v", writes)
			break
		}
	}
	if len(writes) > 20 {
		t.Errorf("the fade wrote %d times, want at most one write per step (20)", len(writes))
	}
	h.s.alarmBackground.Wait()
	if got := h.s.rememberedAwakeLevel(); got != 25 {
		t.Errorf("remembered level after the fade = %d, want 25", got)
	}
	if n := fadeHeld(h.s); n != 0 {
		t.Errorf("the level state is still held %d times after the fade", n)
	}
}

// An alarm saved before the option existed rings at its volume at once.
func TestAlarmWithoutFadeInWakesAtItsVolume(t *testing.T) {
	t.Parallel()
	h, f, _ := newFadeHarness(t, weekdayDoc())
	h.ring(t)
	if v := <-h.volumes; v != 25 {
		t.Errorf("the alarm woke at %d, want its 25", v)
	}
	h.s.alarmBackground.Wait()
	if w := fadeWrites(f); len(w) != 0 {
		t.Errorf("an alarm without the fade-in stepped the level: %v", w)
	}
}

// Without a volume there is nothing to rise to: the speaker keeps its level.
func TestAlarmFadeInWithoutAVolumeKeepsTheLevel(t *testing.T) {
	t.Parallel()
	doc := fadeDoc()
	doc.Alarms[0].Volume = 0
	h, f, _ := newFadeHarness(t, doc)
	h.ring(t)
	if v := <-h.volumes; v != 0 {
		t.Errorf("the alarm woke at %d, want 0 (leave the level)", v)
	}
	h.s.alarmBackground.Wait()
	if w := fadeWrites(f); len(w) != 0 {
		t.Errorf("an alarm without a volume stepped the level: %v", w)
	}
	if n := fadeHeld(h.s); n != 0 {
		t.Errorf("the level state is held %d times without a fade", n)
	}
}

// A person turning the volume up or down during the fade has the last word:
// the fade stops and their level stays.
func TestAlarmFadeInStopsWhenThePersonChangesTheVolume(t *testing.T) {
	t.Parallel()
	for _, mine := range []int{40, 3} {
		t.Run(fmt.Sprint(mine), func(t *testing.T) {
			t.Parallel()
			h, f, _ := newFadeHarness(t, fadeDoc())
			f.onSet = func(f *fakeBox, host string, level int) {
				if level == 10 {
					f.levels[host] = mine // the person's key, right after a step
				}
			}
			h.ring(t)
			if !waitForLong(2*time.Second, func() bool { return f.level("") == mine }) {
				t.Fatalf("the person's level never landed; writes: %v", fadeWrites(f))
			}
			h.s.alarmBackground.Wait()
			if got := f.level(""); got != mine {
				t.Errorf("level = %d after the fade, want the person's %d", got, mine)
			}
			w := fadeWrites(f)
			if w[len(w)-1] != 10 {
				t.Errorf("the fade wrote on after the person's change: %v", w)
			}
			if got := h.s.rememberedAwakeLevel(); got != mine {
				t.Errorf("remembered level = %d, want the person's %d", got, mine)
			}
		})
	}
}

// A snooze silences the alarm: the fade stops, and nothing is turned up
// during the snooze.
func TestAlarmFadeInStopsOnSnooze(t *testing.T) {
	t.Parallel()
	h, f, _ := newFadeHarness(t, fadeDoc())
	h.s.snoozeTiming.unit = time.Minute // no re-fire inside the test
	h.ring(t)
	if !waitForLong(2*time.Second, func() bool { return len(fadeWrites(f)) >= 3 }) {
		t.Fatalf("the fade never started; writes: %v", fadeWrites(f))
	}
	h.s.AlarmSnoozePress(keyactions.KeyThumbsUp)
	if !h.snoozed() {
		t.Fatalf("the press did not snooze: %+v", h.s.ringView())
	}
	n := len(fadeWrites(f))
	time.Sleep(100 * time.Millisecond)
	if w := fadeWrites(f); len(w) > n+1 {
		t.Errorf("the fade went on after the snooze: %v (had %d writes at the press)", w, n)
	}
	if got := f.level(""); got >= 25 {
		t.Errorf("level = %d, the fade ran to the end through a snooze", got)
	}
}

// Standby (the power key) and a stop in the app end the fade.
func TestAlarmFadeInStopsOnStandbyAndStop(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		end  func(h *alarmHarness, p *snoozeProbe)
	}{
		{"standby", func(_ *alarmHarness, p *snoozeProbe) { p.live("STANDBY", false) }},
		{"power key", func(h *alarmHarness, _ *snoozeProbe) { h.s.AlarmSourceChanged("UPNP", "STANDBY") }},
		{"stop in the app", func(h *alarmHarness, _ *snoozeProbe) { h.s.NoteExplicitStop() }},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			h, f, p := newFadeHarness(t, fadeDoc())
			h.ring(t)
			if !waitForLong(2*time.Second, func() bool { return len(fadeWrites(f)) >= 3 }) {
				t.Fatalf("the fade never started; writes: %v", fadeWrites(f))
			}
			c.end(h, p)
			n := len(fadeWrites(f))
			h.s.alarmBackground.Wait()
			if w := fadeWrites(f); len(w) > n+1 {
				t.Errorf("the fade went on after the %s: %v (had %d writes)", c.name, w, n)
			}
			if got := f.level(""); got >= 25 {
				t.Errorf("level = %d, the fade ran to the end", got)
			}
			if n := fadeHeld(h.s); n != 0 {
				t.Errorf("the level state is still held %d times", n)
			}
		})
	}
}

// A station that takes its time to start is not turned up while silent, but
// the alarm still reaches its volume: a slow start never leaves it quiet.
func TestAlarmFadeInReachesItsVolumeAfterASlowStart(t *testing.T) {
	t.Parallel()
	h, f, p := newFadeHarness(t, fadeDoc())
	p.live("UPNP", false)
	h.ring(t)
	h.s.alarmBackground.Wait()
	if got := f.level(""); got != 25 {
		t.Errorf("level after a fade that never saw the station play = %d, want 25", got)
	}
	if w := fadeWrites(f); len(w) != 1 {
		t.Errorf("a silent speaker was stepped up: %v, want only the last step", w)
	}
}

// Some speakers put their own remembered level back once the station starts
// (#2181). That jump is the speaker, not a person: the fade carries on.
func TestAlarmFadeInCarriesOnOverTheSpeakersOwnLevel(t *testing.T) {
	t.Parallel()
	h, f, _ := newFadeHarness(t, fadeDoc())
	h.s.noteAwakeLevel(40) // what the speaker played at before standby
	echoed := false
	f.onSet = func(f *fakeBox, host string, level int) {
		if level == 7 && !echoed {
			echoed = true
			f.levels[host] = 40
		}
	}
	h.ring(t)
	h.s.alarmBackground.Wait()
	if got := f.level(""); got != 25 {
		t.Errorf("level after the fade = %d, want 25 (the jump to 40 was the speaker's)", got)
	}
}

// The steps are STR's: their frames are not recorded as the speaker's level,
// so a step never becomes the level a later wake puts back.
func TestAlarmFadeInStepsAreNotRememberedAsTheUsersLevel(t *testing.T) {
	t.Parallel()
	h, f, _ := newFadeHarness(t, fadeDoc())
	h.s.noteAwakeLevel(30)
	f.onSet = func(_ *fakeBox, _ string, level int) {
		go h.s.NoteBoxVolumeLevel(level) // the gabbo frame of the write
	}
	h.ring(t)
	if !waitForLong(2*time.Second, func() bool { return len(fadeWrites(f)) >= 3 }) {
		t.Fatalf("the fade never started; writes: %v", fadeWrites(f))
	}
	time.Sleep(20 * time.Millisecond)
	if got := h.s.rememberedAwakeLevel(); got != 30 {
		t.Errorf("remembered level during the fade = %d, want the 30 from before", got)
	}
	h.s.alarmBackground.Wait()
}

// The retry of a fire that did not play wakes the speaker again: the first
// fade stops and the retry fades in afresh from the quiet start.
func TestAlarmFadeInRestartsWithTheRetry(t *testing.T) {
	t.Parallel()
	h, f, _ := newFadeHarness(t, fadeDoc())
	times := *h.s.alarmTiming
	times.verifyDelay = 60 * time.Millisecond
	h.s.alarmTiming = &times
	calls := 0
	h.s.alarmPlayingCheckFn = func(int, time.Time) bool {
		calls++
		return calls > 1 // the first check finds nothing playing
	}
	h.ring(t)
	h.s.alarmBackground.Wait()
	var wakes []string
	for _, e := range f.eventList() {
		if strings.HasPrefix(e, "wake ") {
			wakes = append(wakes, e)
		}
	}
	if len(wakes) != 2 || wakes[1] != "wake 5" {
		t.Errorf("wakes = %v, want two quiet wakes at 5", wakes)
	}
	if got := f.level(""); got != 25 {
		t.Errorf("level after the retry's fade = %d, want 25", got)
	}
	if n := fadeHeld(h.s); n != 0 {
		t.Errorf("the level state is still held %d times", n)
	}
}
