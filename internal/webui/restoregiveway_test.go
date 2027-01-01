package webui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"regexp"
	"slices"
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
	const app = 1000 // app+5: a client writes 5
	for name, tc := range map[string]struct {
		frames []int
		settle bool
		seen   bool // a named key was pressed since
		late   int  // a level STR wrote before the restore
		after  time.Duration
		want   int
	}{
		"nobody":                         {frames: []int{0, 10, 5}},
		"turned down":                    {frames: []int{10, 8, 3, 5}, want: 3},
		"turned down and up again":       {frames: []int{3, 8, 5}},
		"the firmware's level after it":  {frames: []int{3, 10, 5}, want: 3},
		"stepped down through it":        {frames: []int{10, 7, 6, 5, 4, 3, 5}, want: 3},
		"stepped down to it":             {frames: []int{10, 7, 6, 5, 5}},
		"the app sets it again":          {frames: []int{5, 3, app + 5, 5}},
		"the app sets a louder level":    {frames: []int{5, 3, app + 8, 5, 8}},
		"the app sets a lower one":       {frames: []int{2, app + 3, 3, 5}, want: 3},
		"its frame behind STR's":         {frames: []int{2, app + 3, 5, 3}},
		"a late frame after the app's":   {frames: []int{app + 5, 3, 5}},
		"while any level can come":       {frames: []int{3, 5}, settle: true},
		"while any level can come, seen": {frames: []int{3, 5}, settle: true, seen: true, want: 3},
		"STR's own earlier write, late":  {frames: []int{4, 5}, late: 4},
		"a named key to that level":      {frames: []int{4, 5}, late: 4, seen: true, want: 4},
		"it, late, after the app's":      {frames: []int{app + 3, 4, 5}, late: 4},
		"long after":                     {frames: []int{3, 5}, after: time.Minute},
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
					if f >= app {
						l.noteClientLevel(f - app)
						continue
					}
					if lower, hit := l.restoreHit(f, f == tc.late); hit {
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

// The same with the whole speaker: slow writes, frames that wait behind the
// zone frame, and keys that go down one step at a time.
func TestAKeyDuringTheJoinWriteWins(t *testing.T) {
	type spot struct{ write, late, at time.Duration }
	for _, sp := range []spot{
		{700, 0, 100}, {700, 0, 300}, {700, 0, 600}, {700, 3000, 300},
		{1900, 1500, 300}, {3176, 0, 100}, {3176, 0, 500}, {3176, 0, 2500}, {3176, 1500, 500},
	} {
		for _, named := range []bool{false, true} {
			for _, client := range []int{0, 5} { // 0: the remembered 4
				for _, keys := range [][]int{{9, 8, 7, 6, 5, 4, 3, 2}, {9, 8, 7, 6, 5, 4, 3}, {8, 6, 3}, {8, 6, 2}} {
					name := fmt.Sprintf("write%d_late%d_at%d_named=%v_client%d_%v", sp.write, sp.late, sp.at, named, client, keys)
					t.Run(name, func(t *testing.T) {
						synctest.Test(t, func(t *testing.T) {
							s, b := newJoinLevelBox(t, "")
							b.wakeForGroupSetTo(t, client)
							b.joinSlowly(sp.write*time.Millisecond, sp.late*time.Millisecond)
							time.Sleep(sp.at * time.Millisecond)
							if named {
								s.NoteBoxVolumeKey("VOLUME_DOWN", false, true, time.Now())
							}
							for _, v := range keys {
								b.set(v)
								time.Sleep(10 * time.Millisecond)
							}
							time.Sleep(40 * time.Second)
							want := keys[len(keys)-1]
							if lvl, writes, loud := b.now(); lvl != want {
								t.Fatalf("ends at %d, want %d (writes %v, levels %v)", lvl, want, writes, loud)
							}
							if r := s.rememberedAwakeLevel(); r != want {
								t.Fatalf("remembers %d, want %d", r, want)
							}
						})
					})
				}
			}
		}
	}
}

// wakeForGroupSetTo is wakeForGroup with a client setting level during the
// wake, 0: none does.
func (b *joinLevelBox) wakeForGroupSetTo(t *testing.T, level int) {
	t.Helper()
	if level > 0 {
		go func() {
			time.Sleep(800 * time.Millisecond)
			putBoxVolume(t, b.s, level)
		}()
	}
	b.wakeForGroup(t)
}

// joinSlowly is join with every API call taking write, and the frames after the
// zone frame late.
func (b *joinLevelBox) joinSlowly(write, late time.Duration) {
	b.mu.Lock()
	b.latency = write
	b.mu.Unlock()
	b.loop <- func() {
		b.s.NoteBoxZoneState(groupWakeMaster)
		time.Sleep(late)
	}
	b.set(10)
}

// STR wrote 4 for a client and then 5: a named key to 4 is still the key's.
func TestANamedKeyToALevelStrWroteBeforeWins(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, b := newJoinLevelBox(t, "")
		go func() {
			time.Sleep(600 * time.Millisecond)
			putBoxVolume(t, s, 4)
			time.Sleep(200 * time.Millisecond)
			putBoxVolume(t, s, 5)
		}()
		b.wakeForGroup(t)
		b.join()
		time.Sleep(300 * time.Millisecond)
		s.NoteBoxVolumeKey("VOLUME_DOWN", false, true, time.Now())
		for _, v := range []int{8, 6, 4} {
			b.set(v)
			time.Sleep(50 * time.Millisecond)
		}
		time.Sleep(40 * time.Second)
		if lvl, writes, _ := b.now(); lvl != 4 {
			t.Fatalf("ends at %d, want the key's 4 (writes %v)", lvl, writes)
		}
	})
}

// After the join nothing is left that takes back what the app sets.
func TestTheAppSetsALevelAfterTheJoin(t *testing.T) {
	for _, write := range []time.Duration{700, 3176} {
		for _, level := range []int{2, 4, 9} {
			t.Run(fmt.Sprintf("write%d_app%d", write, level), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					s, b := newJoinLevelBox(t, "")
					b.wakeForGroup(t)
					b.joinSlowly(write*time.Millisecond, 0)
					time.Sleep(5 * time.Second)
					b.mu.Lock()
					b.latency = 90 * time.Millisecond
					b.mu.Unlock()
					s.NoteBoxVolumeKey("VOLUME_DOWN", false, true, time.Now())
					b.set(3)
					b.set(2)
					time.Sleep(2 * time.Second)
					putBoxVolume(t, s, level)
					time.Sleep(40 * time.Second)
					if lvl, writes, _ := b.now(); lvl != level {
						t.Fatalf("ends at %d, want the app's %d (writes %v)", lvl, level, writes)
					}
				})
			})
		}
	}
}

// The firmware raising the level once more after STR gave way is undone to the
// lower level.
func TestASecondJumpAfterGivingWayIsUndone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, b := newJoinLevelBox(t, "")
		b.wakeForGroupSetTo(t, 5)
		b.join()
		time.Sleep(300 * time.Millisecond)
		for _, v := range []int{8, 6, 3} {
			b.set(v)
			time.Sleep(50 * time.Millisecond)
		}
		time.Sleep(4 * time.Second)
		b.set(10)
		time.Sleep(40 * time.Second)
		if lvl, writes, _ := b.now(); lvl != 3 {
			t.Fatalf("ends at %d, want 3 (writes %v)", lvl, writes)
		}
	})
}

// The new play's restore, turned down while it is written. Slow frames of the
// lower level must not be taken for the speaker's own in the settle window.
func TestTheNewPlayRestoreGivesWay(t *testing.T) {
	for _, write := range []time.Duration{200, 3176} {
		for _, start := range []string{"", "30"} {
			t.Run(fmt.Sprintf("write%d_start%s", write, start), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					s, b := newJoinLevelBox(t, "")
					if start != "" {
						writeStartVolume(t, s, start)
					}
					b.mu.Lock()
					b.awake, b.latency = true, write*time.Millisecond
					b.mu.Unlock()
					go func() {
						for len(b.loop) > 0 || !s.newPlayLevel.restoring() {
							time.Sleep(10 * time.Millisecond)
						}
						time.Sleep(50 * time.Millisecond)
						s.NoteBoxVolumeKey("VOLUME_DOWN", false, true, time.Now())
						b.set(10)
						b.set(8)
					}()
					s.restoreAfterNewPlay(wakeLevelInputs{remembered: 30, forPlay: true}, nowPlayingSnapshot{})
					time.Sleep(40 * time.Second)
					if lvl, writes, _ := b.now(); lvl != 8 {
						t.Fatalf("ends at %d, want the key's 8 (writes %v)", lvl, writes)
					}
				})
			})
		}
	}
}

// A level the speaker sets of its own while the start volume is written is
// nobody's wish.
func TestTheNewPlayRestoreKeepsTheStartVolume(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, b := newJoinLevelBox(t, "")
		writeStartVolume(t, s, "30")
		b.mu.Lock()
		b.awake, b.latency = true, 200*time.Millisecond
		b.mu.Unlock()
		go func() {
			for !s.newPlayLevel.restoring() {
				time.Sleep(10 * time.Millisecond)
			}
			b.set(12)
		}()
		s.restoreAfterNewPlay(wakeLevelInputs{remembered: 42, forPlay: true}, nowPlayingSnapshot{})
		time.Sleep(20 * time.Second)
		if lvl, writes, _ := b.now(); lvl != 30 {
			t.Fatalf("ends at %d, want the start volume 30 (writes %v)", lvl, writes)
		}
	})
}

// Nothing is put back into a speaker that was switched off.
func TestStandbyEndsTheRestoreWatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newLevelServer(t, &wakeLevelBox{})
		s.newPlayLevel.noteRestoreWrite(5, 10, false)
		s.NoteBoxSourceChanged("UPNP", "STANDBY")
		if s.newPlayLevel.restoring() {
			t.Fatal("the restore is still watched in standby")
		}
	})
}

func (l *newPlayLevelState) restoring() bool { return !l.restoreAt().IsZero() }

// The fast write goes no higher than a ceiling set since the client's level.
func TestTheJoinWriteKeepsANewCeiling(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, b := newJoinLevelBox(t, "")
		b.wakeForGroupSetTo(t, 5)
		if err := os.WriteFile(s.maxVolumePath, []byte("3"), 0o644); err != nil {
			t.Fatal(err)
		}
		_, before, _ := b.now()
		b.join()
		time.Sleep(20 * time.Second)
		lvl, writes, _ := b.now()
		if lvl != 3 || slices.Contains(writes[len(before):], 5) {
			t.Fatalf("level %d, writes %v, want 3 and never 5", lvl, writes[len(before):])
		}
	})
}

// A client's 0 from before the wake is old, also when the wake told no power-on
// level.
func TestAnOldZeroIsNotWrittenAtTheJoin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, b := newJoinLevelBox(t, "")
		s.newPlayLevel.noteClientLevel(0)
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
		_, before, _ := b.now()
		b.join()
		time.Sleep(20 * time.Second)
		if lvl, writes, _ := b.now(); lvl != 4 || slices.Contains(writes[len(before):], 0) {
			t.Fatalf("level %d, writes %v, want 4 and no mute", lvl, writes[len(before):])
		}
	})
}

// The jump from the mute counts within one hold only.
func TestAHoldForgetsTheLastLevelOfTheOneBefore(t *testing.T) {
	var q quietWakeState
	for range 2 {
		q.begin()
		q.beginMuting()
		q.endMuting()
		q.end()
		q.arm(wakeLevelInputs{}, time.Minute)
		q.noteLevel(10, false)
		if q.levelAskedFor() {
			t.Fatal("the firmware's jump to 10 was taken for a person's level")
		}
		q.release(false)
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

// The app's level that comes while STR waits to give way to a key, or looks
// first, is the newest.
func TestGivingWayToAKeyLeavesTheAppsNewerLevel(t *testing.T) {
	for _, app := range []int{2, 8} {
		for _, at := range []time.Duration{710, 1000, 1390} { // the speaker is read from 700 to 1400
			t.Run(fmt.Sprintf("app%d_at%d", app, at), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					s, b := newJoinLevelBox(t, "")
					b.mu.Lock()
					b.awake, b.latency = true, 700*time.Millisecond
					b.mu.Unlock()
					b.set(5)
					time.Sleep(10 * time.Millisecond)
					s.wokenLevelTurn.lock()
					go s.giveWayToLower(5, 3)
					time.Sleep(700 * time.Millisecond)
					s.wokenLevelTurn.unlock()
					time.Sleep((at - 700) * time.Millisecond)
					_, before, _ := b.now()
					putBoxVolume(t, s, app)
					time.Sleep(20 * time.Second)
					if lvl, writes, _ := b.now(); lvl != app || slices.Contains(writes[len(before):], 3) {
						t.Fatalf("ends at %d, want the app's %d and no 3 (writes %v)", lvl, app, writes)
					}
				})
			})
		}
	}
}

// A quieter level STR sets of its own right after a new play, and the old one
// back: nobody turned the speaker down.
func TestStrsOwnQuieterLevelIsNoTurnDown(t *testing.T) {
	ctx := context.Background()
	for name, set := range map[string]func(*Server, int) error{
		"station offset": func(s *Server, v int) error { return s.setOwnLevel(ctx, v) },
		"announcement":   func(s *Server, v int) error { return s.announceSetVolume(ctx, v) },
		"start volume":   func(s *Server, v int) error { return s.writeStartVolume(ctx, v) },
		"every other":    func(s *Server, v int) error { s.noteStrLevelWrite(v); return s.writeOwnLevel(ctx, v) },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, b := newJoinLevelBox(t, "")
				s.announceSetVolumeFn = s.ownLevelSetFn
				b.mu.Lock()
				b.awake = true
				b.mu.Unlock()
				s.restoreAfterNewPlay(wakeLevelInputs{remembered: 30, forPlay: true}, nowPlayingSnapshot{})
				time.Sleep(3 * time.Second)
				for _, v := range []int{25, 30} {
					if err := set(s, v); err != nil {
						t.Fatal(err)
					}
					time.Sleep(2 * time.Second)
				}
				time.Sleep(20 * time.Second)
				if lvl, writes, _ := b.now(); lvl != 30 {
					t.Fatalf("ends at %d, want 30 (writes %v)", lvl, writes)
				}
			})
		})
	}
}

// Keys during the join's write, then the app: the frames of the keys come
// after both and are older than the app's level.
func TestTheAppAfterAKeyDuringTheJoinWriteWins(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, b := newJoinLevelBox(t, "")
		b.wakeForGroupSetTo(t, 5)
		b.join()
		time.Sleep(200 * time.Millisecond)
		for _, v := range []int{8, 6, 3} {
			b.set(v)
			time.Sleep(10 * time.Millisecond)
		}
		b.mu.Lock()
		b.latency = 50 * time.Millisecond
		b.mu.Unlock()
		putBoxVolume(t, s, 8)
		time.Sleep(40 * time.Second)
		if lvl, writes, _ := b.now(); lvl != 8 {
			t.Fatalf("ends at %d, want the app's 8 (writes %v)", lvl, writes)
		}
	})
}

// A person turns the speaker down while the new play's restore waits for its
// turn.
func TestTheNewPlayRestoreSeesWhatWasSetWhileItWaited(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, b := newJoinLevelBox(t, "")
		b.mu.Lock()
		b.awake = true
		b.mu.Unlock()
		b.set(0)
		s.wokenLevelTurn.lock()
		go s.restoreAfterNewPlay(wakeLevelInputs{remembered: 30, forPlay: true}, nowPlayingSnapshot{})
		time.Sleep(3 * time.Second)
		b.set(8)
		time.Sleep(time.Second)
		s.wokenLevelTurn.unlock()
		time.Sleep(20 * time.Second)
		if lvl, writes, _ := b.now(); lvl != 8 || slices.Contains(writes, 30) {
			t.Fatalf("ends at %d, want 8 and never 30 (writes %v)", lvl, writes)
		}
	})
}

// Down and up again with named keys, back to the restored level.
func TestANamedKeyUpKeepsTheRestoredLevel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, b := newJoinLevelBox(t, "")
		b.wakeForGroupSetTo(t, 5)
		b.join()
		time.Sleep(3 * time.Second)
		s.NoteBoxVolumeKey("VOLUME_DOWN", false, true, time.Now())
		b.set(4)
		time.Sleep(time.Second)
		s.NoteBoxVolumeKey("VOLUME_UP", false, true, time.Now())
		b.set(5)
		time.Sleep(20 * time.Second)
		if lvl, writes, _ := b.now(); lvl != 5 {
			t.Fatalf("ends at %d, want 5 (writes %v)", lvl, writes)
		}
	})
}
