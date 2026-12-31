package webui

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"regexp"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// STR's own write at the zone join never leaves the speaker louder than what a
// person did last, whenever that was and however it reached the speaker.
func TestTheRestoreNeverEndsLouderThanAPersonsLastLevel(t *testing.T) {
	steps := func(v ...int) func(*testing.T, *joinLevelBox) {
		return func(_ *testing.T, b *joinLevelBox) {
			for _, x := range v {
				b.set(x)
				time.Sleep(50 * time.Millisecond)
			}
		}
	}
	named := func(_ *testing.T, b *joinLevelBox) {
		b.s.NoteBoxVolumeKey("VOLUME_DOWN", false, true, time.Now())
		b.set(8)
		b.set(6)
		b.set(3)
	}
	app := func(v int) func(*testing.T, *joinLevelBox) {
		return func(t *testing.T, b *joinLevelBox) { putBoxVolume(t, b.s, v) }
	}
	ceiling := func(t *testing.T, b *joinLevelBox) {
		if err := os.WriteFile(b.s.maxVolumePath, []byte("3"), 0o644); err != nil {
			t.Error(err)
		}
	}
	for _, tc := range []struct {
		name   string
		client int // set during the wake, 0: nobody did
		act    func(*testing.T, *joinLevelBox)
		want   int
	}{
		{"a key no trace names", 5, steps(8, 6, 4, 3), 3},
		{"a key no trace names, louder client level", 30, steps(8, 6, 4), 4},
		{"a key no trace names, remembered level", 0, steps(8, 6, 3), 3},
		{"a named key", 5, named, 3},
		{"a named key, louder client level", 30, named, 3},
		{"a named key, remembered level", 0, named, 3},
		{"another app on the speaker's own port", 5, steps(3), 3},
		{"another app, louder client level", 30, steps(3), 3},
		{"the app", 5, app(3), 3},
		{"the app, louder client level", 30, app(3), 3},
		{"a lower ceiling", 5, ceiling, 3},
		{"a lower ceiling, louder client level", 30, ceiling, 3},
	} {
		// Before, in and after the write (700 ms each for a read or a write).
		for _, at := range []time.Duration{100, 300, 600, 900, 1300, 1800} {
			t.Run(tc.name+" at "+(at*time.Millisecond).String(), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					s, b := newJoinLevelBox(t, "")
					if tc.client > 0 {
						go func() {
							time.Sleep(800 * time.Millisecond)
							putBoxVolume(t, s, tc.client)
						}()
					}
					b.wakeForGroup(t)
					b.join()
					time.Sleep(at * time.Millisecond)
					tc.act(t, b)
					if strings.HasPrefix(tc.name, "a lower ceiling") {
						go s.applyCeilingRead(b)
					}
					time.Sleep(40 * time.Second)
					_, _, loud := b.now()
					for _, l := range loud {
						if tc.client == 30 && at <= 600 && l.level == 30 && l.at > 3*time.Second {
							t.Fatalf("a level louder than the power-on level was written while the speaker was turned down: %v", loud)
						}
					}
					if lvl, writes, loud := b.now(); lvl > tc.want {
						t.Fatalf("ends at %d, louder than the %d (writes %v, levels %v)", lvl, tc.want, writes, loud)
					}
				})
			})
		}
	}
}

// applyCeilingRead is applyMaxVolumeNow for the simulated speaker.
func (s *Server) applyCeilingRead(b *joinLevelBox) {
	lvl, _, _ := b.now()
	s.enforceMaxVolume(lvl)
}

// A write that fails at the join is not taken for one that worked.
func TestAFailedWriteAtTheJoinIsMadeAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, b := newJoinLevelBox(t, "")
		write, n := s.ownLevelSetFn, 0
		go func() {
			time.Sleep(800 * time.Millisecond)
			putBoxVolume(t, s, 5)
		}()
		b.wakeForGroup(t)
		s.ownLevelSetFn = func(ctx context.Context, v int) error {
			if n++; n == 1 {
				time.Sleep(b.delay())
				return errors.New("context deadline exceeded")
			}
			return write(ctx, v)
		}
		b.loop <- func() { s.NoteBoxZoneState(groupWakeMaster) }
		b.mu.Lock()
		b.level = 10 // and no frame says so
		b.mu.Unlock()
		time.Sleep(20 * time.Second)
		if lvl, writes, _ := b.now(); lvl != 5 {
			t.Fatalf("level %d, want 5 (writes %v)", lvl, writes)
		}
	})
}

// A client that sets 0 while the speaker wakes gets a silent speaker, not the
// level from before standby.
func TestGroupWakeKeepsAClientsZero(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, b := newJoinLevelBox(t, "")
		go func() {
			time.Sleep(800 * time.Millisecond)
			putBoxVolume(t, s, 0)
		}()
		b.wakeForGroup(t)
		b.join()
		time.Sleep(30 * time.Second)
		if lvl, writes, _ := b.now(); lvl != 0 {
			t.Fatalf("level %d, want the client's 0 (writes %v)", lvl, writes)
		}
	})
}

// A client's level from before the wake is history when the speaker was turned
// down since.
func TestGroupWakeIgnoresAClientLevelFromBeforeTheWake(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, b := newJoinLevelBox(t, "")
		b.mu.Lock()
		b.awake = true
		b.mu.Unlock()
		putBoxVolume(t, s, 7)
		time.Sleep(time.Minute)
		b.set(3)
		b.mu.Lock()
		b.awake = false
		b.mu.Unlock()
		time.Sleep(time.Minute)
		b.wakeForGroup(t)
		b.join()
		time.Sleep(30 * time.Second)
		if lvl, writes, _ := b.now(); lvl != 3 {
			t.Fatalf("level %d, want the 3 from before standby (writes %v)", lvl, writes)
		}
	})
}

// Only the zone join is in a hurry: every other end of a hold reads first, and
// the log names the way and the time.
func TestTheRestoreNamesItsWayAndTime(t *testing.T) {
	for name, tc := range map[string]struct {
		why   string
		level int
		want  string
		reads int
	}{
		"zone join":      {zoneJoined, 10, `"wake: level restored after a quiet wake" .*vol=5 .*way="at once" waitedMs=0 tookMs=700`, 0},
		"timeout":        {"timeout", 0, `"wake: level restored after a quiet wake" .*vol=5 .*way="read first" waitedMs=0 tookMs=1400`, 1},
		"timeout, moved": {"timeout", 8, `"wake: level released after a quiet wake" .*vol=8 .*way="read first" waitedMs=0 tookMs=700`, 1},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, b := newJoinLevelBox(t, "")
				var out bytes.Buffer
				s.logger = slog.New(slog.NewTextHandler(&out, nil))
				s.groupWake.begin()
				s.groupWake.end()
				time.Sleep(time.Millisecond)
				s.newPlayLevel.noteClientLevel(5)
				time.Sleep(time.Millisecond)
				b.mu.Lock()
				b.latency, b.level, b.reads = 700*time.Millisecond, tc.level, 0
				b.mu.Unlock()
				s.restoreWokenLevel("quiet wake", tc.why, wakeLevelInputs{remembered: 4, forGroup: true}, 10)
				synctest.Wait()
				if !regexp.MustCompile(tc.want).MatchString(out.String()) {
					t.Fatalf("no line %s in\n%s", tc.want, out.String())
				}
				if b.reads != tc.reads {
					t.Fatalf("%d reads, want %d", b.reads, tc.reads)
				}
			})
		})
	}
}

// The app's level that lands ahead of STR's slower write is the newer wish,
// also when it is the louder one.
func TestTheRestoreGivesWayToTheAppAheadOfItsWrite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, b := newJoinLevelBox(t, "")
		b.wakeForGroup(t)
		b.join()
		time.Sleep(300 * time.Millisecond)
		b.mu.Lock()
		b.latency = 50 * time.Millisecond
		b.mu.Unlock()
		putBoxVolume(t, s, 8)
		time.Sleep(30 * time.Second)
		if lvl, writes, _ := b.now(); lvl != 8 {
			t.Fatalf("level %d, want the app's 8 (writes %v)", lvl, writes)
		}
	})
}

func TestRestoreHit(t *testing.T) {
	type frame struct {
		level int
		own   bool
	}
	for name, tc := range map[string]struct {
		frames []frame
		settle bool
		seen   bool // a person was seen changing the volume
		late   int  // a level STR wrote before the restore
		after  time.Duration
		want   int
	}{
		"nobody":                         {frames: []frame{{0, true}, {10, false}, {5, true}}},
		"turned down":                    {frames: []frame{{10, false}, {8, false}, {3, false}, {5, true}}, want: 3},
		"turned down and up again":       {frames: []frame{{3, false}, {8, false}, {5, true}}},
		"the firmware's level after it":  {frames: []frame{{3, false}, {10, false}, {5, true}}, want: 3},
		"turned down after the write":    {frames: []frame{{5, true}, {3, false}, {5, true}}},
		"while any level can come":       {frames: []frame{{3, false}, {5, true}}, settle: true},
		"while any level can come, seen": {frames: []frame{{3, false}, {5, true}}, settle: true, seen: true, want: 3},
		"STR's own earlier write, late":  {frames: []frame{{4, false}, {5, true}}, late: 4},
		"long after":                     {frames: []frame{{3, false}, {5, true}}, after: time.Minute},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var l newPlayLevelState
				l.noteRestoreWrite(5, 10, tc.settle)
				time.Sleep(time.Millisecond + tc.after)
				if tc.seen {
					l.noteUserVolumeAction()
				}
				got := 0
				for _, f := range tc.frames {
					if lower, hit := l.restoreHit(f.level, f.own, f.level == tc.late); hit {
						got = lower
					}
				}
				if got != tc.want {
					t.Fatalf("gives way to %d, want %d", got, tc.want)
				}
			})
		})
	}
}

// A second join right after the first (log of 2026-12-31 22:34): this wake
// reported no power-on level, and the firmware's 10 at the zone join was taken
// for a person's.
func TestGroupWakeWithoutAPowerOnFrameStillKnowsTheFirmwaresLevel(t *testing.T) {
	for name, tc := range map[string]struct {
		remembered int
		known      bool // an earlier wake told the power-on level
		frame      bool // the 10 is reported before the zone frame
		held       func(t *testing.T, b *joinLevelBox)
		want       int
	}{
		"louder level remembered":        {remembered: 21, known: true, want: 21},
		"louder, reported before":        {remembered: 21, known: true, frame: true, want: 21},
		"quieter level remembered":       {remembered: 4, known: true, want: 4},
		"quieter, reported before":       {remembered: 4, known: true, frame: true, want: 4},
		"quieter, never known":           {remembered: 4, want: 4},
		"quieter, never known, reported": {remembered: 4, frame: true, want: 4},
		"never known, louder: left":      {remembered: 21, want: 10},
		"a named key": {remembered: 4, known: true, held: func(_ *testing.T, b *joinLevelBox) {
			b.s.NoteBoxVolumeKey("VOLUME_UP", false, true, time.Now())
		}, want: 10},
		"a named key, never known": {remembered: 4, held: func(_ *testing.T, b *joinLevelBox) {
			b.s.NoteBoxVolumeKey("VOLUME_UP", false, true, time.Now())
		}, want: 10},
		"steps of a key, never known": {remembered: 4, held: func(_ *testing.T, b *joinLevelBox) {
			for v := 2; v <= 10; v += 2 {
				b.set(v)
				time.Sleep(50 * time.Millisecond)
			}
		}, want: 10},
		"the app": {remembered: 4, known: true, held: func(t *testing.T, b *joinLevelBox) { putBoxVolume(t, b.s, 10) }, want: 10},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, b := newJoinLevelBox(t, "")
				if tc.known {
					b.wakeForGroup(t)
					b.join()
					time.Sleep(20 * time.Second)
					b.mu.Lock()
					b.awake, b.latency = false, 90*time.Millisecond
					b.mu.Unlock()
					b.loop <- func() { s.NoteBoxSourceChanged("UPNP", "STANDBY") }
				}
				s.noteAwakeLevel(tc.remembered)
				time.Sleep(time.Minute)
				s.quietWakeWakeFn = func(context.Context, bool) error {
					b.mu.Lock()
					b.awake = true
					b.mu.Unlock()
					b.loop <- func() { s.NoteBoxSourceChanged("STANDBY", "UPNP") }
					time.Sleep(1900 * time.Millisecond)
					return nil
				}
				b.wakeForGroup(t)
				if tc.held != nil {
					tc.held(t, b)
				}
				b.mu.Lock()
				b.level = 10
				b.mu.Unlock()
				if tc.frame {
					b.loop <- func() { s.NoteBoxVolumeLevel(10) }
				}
				b.loop <- func() { s.NoteBoxZoneState(groupWakeMaster) }
				time.Sleep(30 * time.Second)
				if lvl, writes, _ := b.now(); lvl != tc.want {
					t.Fatalf("level %d, want %d (writes %v)", lvl, tc.want, writes)
				}
			})
		})
	}
}

// Which levels STR wrote before a moment, and which it wrote again since.
func TestWroteBefore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newLevelServer(t, &wakeLevelBox{})
		s.noteOwnVolumeWrite(9)
		time.Sleep(lateFrameWindow)
		for _, v := range []int{4, 12, 3} {
			s.noteOwnVolumeWrite(v)
			time.Sleep(time.Second)
		}
		at := time.Now()
		s.noteOwnVolumeWrite(14)
		s.noteOwnVolumeWrite(3) // asked for once more: a new wish
		for level, want := range map[int]bool{4: true, 12: true, 3: false, 14: false, 9: false, 7: false} {
			if got := s.wroteBefore(level, at); got != want {
				t.Errorf("wroteBefore(%d) = %v, want %v", level, got, want)
			}
		}
		if l, recent := s.lastOwnWrite(); l != 3 || !recent {
			t.Errorf("last write %d recent=%v, want 3", l, recent)
		}
	})
}
