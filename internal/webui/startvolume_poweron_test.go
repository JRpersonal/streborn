package webui

import (
	"context"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
)

// keyWokenBox is a speaker switched on by a key or the power button: the
// firmware resumes a station by itself at its own level.
type keyWokenBox struct {
	mu      sync.Mutex
	playing bool
	level   int
	writes  []int
	looks   int // play-state reads by the power-on watch
	reads   int // level reads
}

func (b *keyWokenBox) set(v int) error {
	b.mu.Lock()
	b.level = v
	b.writes = append(b.writes, v)
	b.mu.Unlock()
	return nil
}

func (b *keyWokenBox) snapshot() (writes []int, looks, reads int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.writes), b.looks, b.reads
}

// keyWokenServer has a start volume of 5 and a speaker that wakes at 30. The
// power-on watch polls only every two seconds, so a write within a few hundred
// milliseconds can only come from the power-on event or a source edge.
func keyWokenServer(t *testing.T, playing bool) (*Server, *keyWokenBox) {
	t.Helper()
	s := startVolServer(t)
	if err := os.WriteFile(s.startVolumePath, []byte("5"), 0o644); err != nil {
		t.Fatal(err)
	}
	b := &keyWokenBox{playing: playing, level: 30}
	s.playStateFn = func() (bool, bool) {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.looks++
		return !b.playing, b.playing
	}
	s.setVolumeFn = func(_ context.Context, v int) error { return b.set(v) }
	s.ownLevelSetFn = func(_ context.Context, v int) error { return b.set(v) }
	s.ownVolumeFn = func(context.Context) (boxapi.Volume, error) {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.reads++
		return boxapi.Volume{Target: b.level, Actual: b.level}, nil
	}
	s.startVolumeTiming = &startVolumeTiming{watchFor: 3 * time.Second, watchPoll: 2 * time.Second, recheck: time.Minute}
	s.newPlayRestoreT = &newPlayRestoreTiming{echo: 5 * time.Second}
	return s, b
}

func waitWrites(t *testing.T, b *keyWokenBox, want []int, within time.Duration) {
	t.Helper()
	if !waitForStartVol(func() bool { w, _, _ := b.snapshot(); return slices.Equal(w, want) }, within) {
		w, _, _ := b.snapshot()
		t.Fatalf("level writes %v, want %v", w, want)
	}
}

// Live 2026-12-10, Portable with a start volume of 5: switched on with a
// preset key, it played at its own 30 for about three seconds before the start
// volume came. The power-on now writes it the moment the speaker plays.
func TestStartVolumeLandsTheMomentAPoweredOnSpeakerPlays(t *testing.T) {
	t.Parallel()
	s, b := keyWokenServer(t, true)
	start := time.Now()
	s.RunDeferredResume()
	waitWrites(t, b, []int{5}, time.Second)
	if took := time.Since(start); took > 300*time.Millisecond {
		t.Fatalf("start volume written %v after the power-on, want at once", took)
	}
}

// The speaker reports the power-on before it plays: the gabbo source edge
// makes the watch look again at once instead of at its next poll.
func TestStartVolumeLandsOnTheSourceEdgeNotTheNextPoll(t *testing.T) {
	t.Parallel()
	s, b := keyWokenServer(t, false)
	s.RunDeferredResume()
	if !waitForStartVol(func() bool { _, looks, _ := b.snapshot(); return looks >= 1 }, time.Second) {
		t.Fatal("the power-on watch never looked")
	}
	b.mu.Lock()
	b.playing = true
	b.mu.Unlock()
	start := time.Now()
	s.NoteBoxSourceChanged("STANDBY", "LOCAL_INTERNET_RADIO")
	waitWrites(t, b, []int{5}, time.Second)
	if took := time.Since(start); took > 300*time.Millisecond {
		t.Fatalf("start volume written %v after the source edge, want at once", took)
	}
}

// Written that early, the firmware can still put its own level back as the
// station comes up. That jump is undone.
func TestStartVolumeSetAgainWhenTheSpeakerPutsItsOwnLevelBack(t *testing.T) {
	t.Parallel()
	s, b := keyWokenServer(t, true)
	s.RunDeferredResume()
	waitWrites(t, b, []int{5}, time.Second)
	s.NoteBoxVolumeLevel(5) // the frame of the write
	_ = b.set(30)           // the firmware's own restore
	s.NoteBoxVolumeLevel(30)
	waitWrites(t, b, []int{5, 30, 5}, time.Second)
}

// A speaker that puts its level back without a volume frame is caught by the
// one read after the write.
func TestStartVolumeRecheckCatchesARestoreWithoutAFrame(t *testing.T) {
	t.Parallel()
	s, b := keyWokenServer(t, true)
	s.startVolumeTiming.recheck = 200 * time.Millisecond
	s.RunDeferredResume()
	waitWrites(t, b, []int{5}, time.Second)
	b.mu.Lock()
	b.level = 30 // silently, no frame
	b.mu.Unlock()
	waitWrites(t, b, []int{5, 5}, 2*time.Second)
}

// A volume key pressed after the write is the user's: neither a later jump to
// the firmware's level nor the read after the write sets the start level again.
func TestStartVolumeDoesNotFightTheUserAfterTheWrite(t *testing.T) {
	t.Parallel()
	s, b := keyWokenServer(t, true)
	s.startVolumeTiming.recheck = 100 * time.Millisecond
	s.RunDeferredResume()
	waitWrites(t, b, []int{5}, time.Second)
	s.NoteBoxVolumeLevel(5)
	b.mu.Lock()
	b.level = 6 // the volume key
	b.mu.Unlock()
	s.NoteBoxVolumeLevel(6)
	b.mu.Lock()
	b.level = 30 // and up again, to the level the speaker woke at
	b.mu.Unlock()
	s.NoteBoxVolumeLevel(30)
	// The read before the write and the recheck after it.
	if !waitForStartVol(func() bool { _, _, reads := b.snapshot(); return reads >= 2 }, 2*time.Second) {
		t.Fatal("the read after the write never came")
	}
	if w, _, _ := b.snapshot(); !slices.Equal(w, []int{5}) {
		t.Fatalf("level writes %v, the user's level must be left alone", w)
	}
}

// STR's own resume and the power-on watch see the same start, and a second
// report of the same power-on starts no second watch: one write.
func TestStartVolumeAtPowerOnOncePerPowerOn(t *testing.T) {
	t.Parallel()
	s, b := keyWokenServer(t, true)
	s.RunDeferredResume()
	s.RunDeferredResume()
	waitWrites(t, b, []int{5}, time.Second)
	s.applyStartVolume("wake resume")
	if s.startVolumeSetAt().IsZero() {
		t.Fatal("the once-per-power-on window was not taken")
	}
	if w, _, _ := b.snapshot(); !slices.Equal(w, []int{5}) {
		t.Fatalf("level writes %v, want the start level once", w)
	}
}

// The wakes that set their own level keep the power-on watch away entirely:
// a new play STR woke the speaker for, a group (or a member woken for one),
// and an alarm with its own volume. The decision is made on the power-on
// itself, so no watch is even started.
func TestStartVolumeAtPowerOnLeavesOwnWakesAlone(t *testing.T) {
	t.Parallel()
	for name, mark := range map[string]func(s *Server){
		"new play": func(s *Server) { s.newPlayLevel.arm() },
		"group":    func(s *Server) { s.groupWake.noteEpisode(time.Minute) },
		"alarm": func(s *Server) {
			s.ring.mu.Lock()
			s.ring.active, s.ring.since = true, time.Now()
			s.ring.mu.Unlock()
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s, b := keyWokenServer(t, true)
			mark(s)
			s.RunDeferredResume()
			s.startVolumeMu.Lock()
			watching := s.startVolumeWatching
			s.startVolumeMu.Unlock()
			if watching {
				t.Fatal("a power-on watch started for a wake that sets its own level")
			}
			if w, looks, _ := b.snapshot(); len(w) != 0 || looks != 0 {
				t.Fatalf("writes %v, looks %d; want the speaker left alone", w, looks)
			}
		})
	}
}

// An alarm that rang long ago is no reason to skip a later power-on.
func TestStartVolumeAtPowerOnAfterAnOldAlarm(t *testing.T) {
	t.Parallel()
	s, b := keyWokenServer(t, true)
	s.ring.mu.Lock()
	s.ring.active, s.ring.since = true, time.Now().Add(-time.Hour)
	s.ring.mu.Unlock()
	s.RunDeferredResume()
	waitWrites(t, b, []int{5}, time.Second)
}
