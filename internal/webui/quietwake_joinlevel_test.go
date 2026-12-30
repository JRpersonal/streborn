package webui

import (
	"context"
	"os"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
)

// joinLevelBox is a SoundTouch 10 woken as a member of a permanent group. Its
// API answers slowly while it wakes and joins, and its frames reach STR one at
// a time, the way the gabbo read loop hands them over: while STR handles the
// zone frame, the volume frame of the same moment waits behind it.
type joinLevelBox struct {
	s     *Server
	start time.Time
	loop  chan func()

	mu     sync.Mutex
	awake  bool
	level  int
	loud   []levelSpan // every level the speaker played at, in order
	writes []int
	// latency of the next API call; the zone join makes it slow.
	latency time.Duration
}

type levelSpan struct {
	at    time.Duration
	level int
}

func newJoinLevelBox(t *testing.T, maxVol string) (*Server, *joinLevelBox) {
	t.Helper()
	b := &joinLevelBox{start: time.Now(), loop: make(chan func(), 64), latency: 90 * time.Millisecond}
	s := newLevelServer(t, &wakeLevelBox{})
	b.s = s
	if maxVol != "" {
		if err := os.WriteFile(s.maxVolumePath, []byte(maxVol), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s.newPlayRestoreT = nil // the production watch after the restore
	s.quietWakeNowPlayingFn = func(context.Context, string) nowPlayingSnapshot {
		b.mu.Lock()
		defer b.mu.Unlock()
		if !b.awake {
			return nowPlayingSnapshot{Source: "STANDBY"}
		}
		return nowPlayingSnapshot{Source: "INVALID_SOURCE"}
	}
	s.ownVolumeFn = func(context.Context) (boxapi.Volume, error) {
		time.Sleep(b.delay())
		b.mu.Lock()
		defer b.mu.Unlock()
		return boxapi.Volume{Target: b.level, Actual: b.level}, nil
	}
	s.ownLevelSetFn = func(_ context.Context, v int) error {
		time.Sleep(b.delay())
		b.mu.Lock()
		b.writes = append(b.writes, v)
		b.mu.Unlock()
		b.set(v)
		return nil
	}
	s.setVolumeFn = s.ownLevelSetFn // the start volume's own watch
	s.playStateDetailFn = func() (standby, busy, buffering bool) {
		b.mu.Lock()
		defer b.mu.Unlock()
		return !b.awake, b.awake, false
	}
	// 19:01:40.755 sys power, .9 the source leaves STANDBY, 41.243 the
	// firmware sets its power-on level 10, 42.8 the wake returns.
	s.quietWakeWakeFn = func(context.Context, bool) error {
		time.Sleep(60 * time.Millisecond)
		b.mu.Lock()
		b.awake = true
		b.mu.Unlock()
		b.loop <- func() { s.NoteBoxSourceChanged("STANDBY", "INVALID_SOURCE") }
		time.Sleep(428 * time.Millisecond)
		b.set(10)
		time.Sleep(1500 * time.Millisecond)
		return nil
	}
	stop := make(chan struct{})
	go func() {
		for {
			select {
			case f := <-b.loop:
				f()
			case <-stop:
				return
			}
		}
	}()
	t.Cleanup(func() { close(stop) })
	s.NoteBoxVolumeLevel(4) // the level it played at before standby
	time.Sleep(time.Minute)
	b.start = time.Now()
	return s, b
}

func (b *joinLevelBox) delay() time.Duration {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.latency
}

// set changes the level and sends its frame.
func (b *joinLevelBox) set(v int) {
	b.mu.Lock()
	b.level = v
	b.loud = append(b.loud, levelSpan{time.Since(b.start), v})
	b.mu.Unlock()
	b.loop <- func() { b.s.NoteBoxVolumeLevel(v) }
}

func (b *joinLevelBox) now() (int, []int, []levelSpan) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.level, append([]int(nil), b.writes...), append([]levelSpan(nil), b.loud...)
}

// join is the zone join: the firmware puts its power-on level back once more
// and the zone frame arrives ahead of the volume frame (19:01:43.963). The
// speaker's API needs 1.4 s for the next answer.
func (b *joinLevelBox) join() {
	b.mu.Lock()
	b.latency = 700 * time.Millisecond
	b.mu.Unlock()
	b.loop <- func() { b.s.NoteBoxZoneState(groupWakeMaster) }
	b.set(10)
}

func (b *joinLevelBox) wakeForGroup(t *testing.T) {
	t.Helper()
	if err := b.s.quietWakeFor(context.Background(), true, time.Time{}); err != nil {
		t.Fatalf("quiet wake: %v", err)
	}
	time.Sleep(490 * time.Millisecond)
	if lvl, writes, _ := b.now(); lvl != 0 {
		t.Fatalf("level %d while the quiet wake holds the speaker, want the mute (writes %v)", lvl, writes)
	}
}

// The log of 2026-12-30 19:01: remembered 4, volume ceiling 5, power-on level
// 10, which the firmware sets again on the zone join.
func TestGroupWakeMemberComesBackAtItsLevelNotThePowerOnLevel(t *testing.T) {
	for name, maxVol := range map[string]string{"with a volume ceiling of 5": "5", "without a volume ceiling": ""} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				_, b := newJoinLevelBox(t, maxVol)
				b.wakeForGroup(t)
				b.join()
				time.Sleep(1500 * time.Millisecond) // one read, one write
				if lvl, writes, _ := b.now(); lvl != 4 {
					t.Fatalf("level %d right after the release, want the remembered 4 (writes %v)", lvl, writes)
				}
				time.Sleep(30 * time.Second)
				lvl, writes, loud := b.now()
				if lvl != 4 {
					t.Fatalf("level %d in the end, want 4 (writes %v)", lvl, writes)
				}
				for _, w := range writes {
					if w != 0 && w != 4 {
						t.Fatalf("STR wrote %v: only the mute and the remembered level belong here", writes)
					}
				}
				if last := loud[len(loud)-1]; last.level != 4 {
					t.Fatalf("levels %v", loud)
				}
				if got := b.s.rememberedAwakeLevel(); got != 4 {
					t.Fatalf("remembered %d after the release, want 4", got)
				}
			})
		})
	}
}

// The firmware sets its level only after the release wrote the remembered one.
func TestGroupWakeUndoesAPowerOnLevelAfterTheRelease(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, b := newJoinLevelBox(t, "5")
		b.wakeForGroup(t)
		b.loop <- func() { b.s.NoteBoxZoneState(groupWakeMaster) }
		time.Sleep(time.Second)
		b.set(10)
		time.Sleep(10 * time.Second)
		if lvl, writes, _ := b.now(); lvl != 4 || writes[len(writes)-1] != 4 {
			t.Fatalf("level %d, want 4 (writes %v)", lvl, writes)
		}
	})
}

// The power-on level arrives while the hold is still waiting for the join:
// the ceiling mutes the speaker again instead of making it audible at 5.
func TestMaxVolumeKeepsAHeldQuietWakeMuted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, b := newJoinLevelBox(t, "5")
		b.wakeForGroup(t)
		b.set(10)
		time.Sleep(time.Second)
		if lvl, writes, _ := b.now(); lvl != 0 {
			t.Fatalf("level %d during the hold, want the mute (writes %v)", lvl, writes)
		}
		// The turn-down is still in its write when the join releases the hold.
		b.set(10)
		b.join()
		time.Sleep(30 * time.Second)
		if lvl, writes, _ := b.now(); lvl != 4 {
			t.Fatalf("level %d after the join, want 4 (writes %v)", lvl, writes)
		}
	})
}

// A level somebody asked for during the hold wins, also when it is the
// power-on level.
func TestGroupWakeKeepsAnAskedForPowerOnLevel(t *testing.T) {
	for _, tc := range []struct {
		name, maxVol string
		during       func(t *testing.T, b *joinLevelBox)
		joinSets10   bool
		want         int
	}{
		{"a person set 10 with the volume key", "", func(_ *testing.T, b *joinLevelBox) {
			b.s.NoteBoxVolumeKey("VOLUME_UP", false, true, time.Now())
			b.set(10)
		}, false, 10},
		{"a person set 10 with a key no trace names", "", func(_ *testing.T, b *joinLevelBox) {
			for v := 2; v <= 10; v += 2 {
				b.set(v)
				time.Sleep(50 * time.Millisecond)
			}
		}, false, 10},
		{"a person turned it above the ceiling", "5", func(_ *testing.T, b *joinLevelBox) {
			b.s.NoteBoxVolumeKey("VOLUME_UP", false, true, time.Now())
			b.set(10)
		}, false, 5},
		{"a client set 10", "", func(t *testing.T, b *joinLevelBox) { putBoxVolume(t, b.s, 10) }, false, 10},
		{"a client set 10 under a ceiling of 5", "5", func(t *testing.T, b *joinLevelBox) { putBoxVolume(t, b.s, 10) }, false, 5},
		{"a client set 7 and the join set 10", "", func(t *testing.T, b *joinLevelBox) { putBoxVolume(t, b.s, 7) }, true, 7},
		{"a client set 3 under a ceiling and the join set 10", "5", func(t *testing.T, b *joinLevelBox) { putBoxVolume(t, b.s, 3) }, true, 3},
		{"another part of the agent wrote 10", "", func(_ *testing.T, b *joinLevelBox) {
			b.s.NoteOwnVolumeWrite(10)
			b.set(10)
		}, false, 10},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				_, b := newJoinLevelBox(t, tc.maxVol)
				b.wakeForGroup(t)
				tc.during(t, b)
				time.Sleep(300 * time.Millisecond)
				if tc.joinSets10 {
					b.join()
				} else {
					b.loop <- func() { b.s.NoteBoxZoneState(groupWakeMaster) }
				}
				time.Sleep(30 * time.Second)
				if lvl, writes, _ := b.now(); lvl != tc.want {
					t.Fatalf("level %d, want %d (writes %v)", lvl, tc.want, writes)
				}
			})
		})
	}
}

// A client's level that the wake's own mute wrote over comes back at the
// release, not the one from before standby.
func TestGroupWakeRestoresAClientLevelSetDuringTheWake(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, b := newJoinLevelBox(t, "")
		go func() {
			time.Sleep(800 * time.Millisecond)
			putBoxVolume(t, b.s, 12)
		}()
		b.wakeForGroup(t)
		b.join()
		time.Sleep(30 * time.Second)
		if lvl, writes, _ := b.now(); lvl != 12 {
			t.Fatalf("level %d, want the client's 12 (writes %v)", lvl, writes)
		}
	})
}
