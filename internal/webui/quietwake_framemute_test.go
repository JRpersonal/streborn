package webui

import (
	"context"
	"testing"
	"time"
)

// #2477: on every quiet wake of the 2026-12-12 field tests the firmware's
// power-on level (ST10: 10) stood for 0.1 to 0.7 s before the mute landed.
// The mute waited for the poll to see the source leave STANDBY, while the
// frame carrying the power-on level had already arrived. These speakers report
// the level before the source: the poll still reads STANDBY when the level is
// up, and the mute has to come from the frame.

// slowSourceWake is a wake whose speaker sets its power-on level (and sends
// the frame for it) while its source still reads STANDBY, and only reports
// awake after hold. It returns the level the speaker was at just before it
// reported awake.
func slowSourceWake(b *wakeLevelBox, hold time.Duration, before *int) func(context.Context, bool) error {
	return func(context.Context, bool) error {
		b.mu.Lock()
		b.level = b.fwLevel
		lvl := b.level
		b.mu.Unlock()
		b.frame(lvl)
		time.Sleep(hold)
		*before = b.current()
		b.mu.Lock()
		b.awake, b.stopped = true, false
		b.mu.Unlock()
		return nil
	}
}

func TestQuietWakeMutesOnThePowerOnLevelFrame(t *testing.T) {
	t.Parallel()
	b := &wakeLevelBox{level: 0, fwLevel: 10}
	s := newLevelServer(t, b)
	var before int
	s.quietWakeWakeFn = slowSourceWake(b, 300*time.Millisecond, &before)

	quietWakeOrFail(t, s, "wake")
	if before != 0 {
		t.Fatalf("the speaker sat at its power-on level %d until it reported awake: the mute waited for the poll instead of the level frame", before)
	}
	if got := b.current(); got != 0 {
		t.Fatalf("level %d after the quiet wake, want the mute", got)
	}
	// The restore still knows the power-on level the frame carried.
	if _, powerOn, ok := s.groupWake.armed(); !ok || powerOn != 10 {
		t.Fatalf("hold armed %v with power-on level %d, want 10 kept for the restore", ok, powerOn)
	}
}

// The source edge out of STANDBY mutes too, for a speaker whose volume frame
// is late or missing.
func TestQuietWakeMutesOnTheSourceEdge(t *testing.T) {
	t.Parallel()
	b := &wakeLevelBox{level: 0, fwLevel: 10, noFrames: true}
	s := newLevelServer(t, b)
	var before int
	s.quietWakeWakeFn = func(context.Context, bool) error {
		b.mu.Lock()
		b.level = b.fwLevel
		b.mu.Unlock()
		s.NoteBoxSourceChanged("STANDBY", "LOCAL_INTERNET_RADIO")
		time.Sleep(300 * time.Millisecond)
		before = b.current()
		b.mu.Lock()
		b.awake = true
		b.mu.Unlock()
		return nil
	}

	quietWakeOrFail(t, s, "wake")
	if before != 0 {
		t.Fatalf("level %d after the source left STANDBY, want the edge to mute it", before)
	}
}

// Once the wake phase is over, a level somebody sets (the group volume of the
// pair being formed) is theirs: the frames no longer mute anything.
func TestQuietWakeFrameMuteEndsWithTheWakePhase(t *testing.T) {
	t.Parallel()
	b := &wakeLevelBox{level: 0, fwLevel: 10}
	s := newLevelServer(t, b)

	quietWakeOrFail(t, s, "wake")
	writes := len(b.levelWrites())
	b.userSet(25)
	time.Sleep(100 * time.Millisecond)
	if got := b.current(); got != 25 {
		t.Fatalf("level %d after the group set 25 behind the wake, want it left alone", got)
	}
	if got := b.levelWrites(); len(got) != writes {
		t.Fatalf("STR wrote %v after the wake phase, want nothing more than the %d writes of the wake", got[writes:], writes)
	}
}

// Outside any quiet wake a level frame writes nothing.
func TestLevelFrameOutsideAQuietWakeWritesNothing(t *testing.T) {
	t.Parallel()
	b := &wakeLevelBox{level: 20, fwLevel: 10, awake: true}
	s := newLevelServer(t, b)
	b.userSet(30)
	s.NoteBoxSourceChanged("STANDBY", "LOCAL_INTERNET_RADIO")
	time.Sleep(100 * time.Millisecond)
	if got := b.levelWrites(); len(got) != 0 {
		t.Fatalf("STR wrote %v on frames outside a quiet wake", got)
	}
}

// A speaker that keeps raising its level is muted a bounded number of times
// per wake phase, not for ever.
func TestQuietWakeFrameMutesAreCapped(t *testing.T) {
	t.Parallel()
	var q quietWakeState
	if mute, _ := q.takeFrameMute(10); mute {
		t.Fatal("a frame outside a wake phase asked for a mute")
	}
	q.beginMuting()
	if mute, _ := q.takeFrameMute(0); mute {
		t.Fatal("a frame at 0 (STR's own mute) asked for another mute")
	}
	for i := 0; i < quietWakeMaxFrameMutes; i++ {
		if mute, since := q.takeFrameMute(10); !mute || since.IsZero() {
			t.Fatalf("mute %d refused inside the cap", i+1)
		}
	}
	if mute, _ := q.takeFrameMute(10); mute {
		t.Fatal("a mute past the cap was granted")
	}
	q.endMuting()
	q.beginMuting()
	if mute, _ := q.takeFrameMute(-1); !mute {
		t.Fatal("a new wake phase did not get its own mutes")
	}
	q.endMuting()
	if mute, _ := q.takeFrameMute(10); mute {
		t.Fatal("a frame after the wake phase asked for a mute")
	}
}
