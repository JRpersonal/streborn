package webui

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
)

// lateBox is a speaker whose frames tell of the past: only the test sends them.
type lateBox struct {
	mu        sync.Mutex // the test reads the fields after synctest.Wait
	level     int
	writes    []int
	failNext  int  // so many writes run into an error
	lostReply bool // and still reach the speaker
	readErr   bool
	onRead    func()
}

func newLateBox(t *testing.T, ceiling string) (*Server, *lateBox) {
	t.Helper()
	b := &lateBox{}
	s := newLevelServer(t, &wakeLevelBox{})
	if ceiling != "" {
		if err := os.WriteFile(s.maxVolumePath, []byte(ceiling), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s.maxVolumeRecheck = 20 * time.Millisecond
	s.ownVolumeFn = func(context.Context) (boxapi.Volume, error) {
		time.Sleep(50 * time.Millisecond)
		b.mu.Lock()
		f := b.onRead
		b.onRead = nil
		b.mu.Unlock()
		if f != nil {
			f()
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.readErr {
			return boxapi.Volume{}, errors.New("speaker did not answer")
		}
		return boxapi.Volume{Target: b.level, Actual: b.level}, nil
	}
	s.ownLevelSetFn = func(_ context.Context, v int) error {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.writes = append(b.writes, v)
		if b.failNext > 0 {
			b.failNext--
			if b.lostReply {
				b.level = v
			}
			return errors.New("context deadline exceeded")
		}
		b.level = v
		return nil
	}
	return s, b
}

func (b *lateBox) set(level int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.level = level
}

// restored puts the level back as a zone join does and arms the watch.
func (b *lateBox) restored(t *testing.T, s *Server, vol int) {
	t.Helper()
	if err := s.setOwnLevel(context.Background(), vol); err != nil {
		t.Fatal(err)
	}
	s.newPlayLevel.armEcho(vol, 10, 10*time.Second, 0)
	b.writes = nil
	time.Sleep(300 * time.Millisecond)
}

func TestALateFrameAfterARestoreWritesNothingToASpeakerThatHasItsLevel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, b := newLateBox(t, "5")
		b.restored(t, s, 3)
		s.NoteBoxVolumeLevel(10) // from before the restore
		time.Sleep(20 * time.Second)
		synctest.Wait()
		if b.level != 3 || len(b.writes) != 0 {
			t.Fatalf("level %d, writes %v: want the 3 left alone", b.level, b.writes)
		}
	})
}

func TestTheRepeatWriteAfterARestore(t *testing.T) {
	for name, tc := range map[string]struct {
		ceiling string
		at      int // what the speaker really plays at
		setup   func(s *Server, b *lateBox)
		want    int
		writes  []int
	}{
		"the level is really back":               {at: 10, want: 3, writes: []int{3}},
		"the first write fails":                  {at: 10, setup: func(_ *Server, b *lateBox) { b.failNext = 1 }, want: 3, writes: []int{3, 3}},
		"only the answer of the write was lost":  {ceiling: "5", at: 10, setup: func(_ *Server, b *lateBox) { b.failNext, b.lostReply = 1, true }, want: 3, writes: []int{3}},
		"both writes fail, the ceiling still is": {ceiling: "5", at: 10, setup: func(_ *Server, b *lateBox) { b.failNext = 2 }, want: 5, writes: []int{3, 3, 5}},
		"the speaker cannot be read":             {at: 10, setup: func(_ *Server, b *lateBox) { b.readErr = true }, want: 3, writes: []int{3}},
		// No frame confirms the ceiling's write, so it runs all its rounds.
		"nothing answers, the ceiling does not raise": {ceiling: "5", at: 10, setup: func(_ *Server, b *lateBox) {
			b.readErr, b.failNext = true, 2
		}, want: 3, writes: []int{3, 3, 3, 3, 3, 3, 3}},
		"a person changes it meanwhile": {at: 10, setup: func(s *Server, b *lateBox) {
			b.onRead = func() { s.newPlayLevel.noteClientLevel(8); b.set(8) }
		}, want: 8},
		"a person's 10, too": {at: 10, setup: func(s *Server, b *lateBox) {
			b.onRead = func() { s.newPlayLevel.noteUserVolumeAction() }
		}, want: 10},
		"a key no trace names meanwhile": {at: 10, setup: func(_ *Server, b *lateBox) {
			b.onRead = func() { b.set(12) }
		}, want: 12},
		"a person's 12 above the ceiling": {ceiling: "5", at: 10, setup: func(s *Server, b *lateBox) {
			b.onRead = func() { s.newPlayLevel.noteUserVolumeAction(); b.set(12) }
		}, want: 5, writes: []int{5}},
		// A mute of STR's own can be what is found, so a 0 is no reason to stop.
		"at 0": {at: 0, want: 3, writes: []int{3}},
		"switched off meanwhile": {at: 10, setup: func(s *Server, b *lateBox) {
			b.onRead = func() { s.NoteBoxSourceChanged("AUX", "STANDBY") }
		}, want: 10},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, b := newLateBox(t, tc.ceiling)
				b.restored(t, s, 3)
				b.level = tc.at
				if tc.setup != nil {
					tc.setup(s, b)
				}
				s.NoteBoxVolumeLevel(10)
				time.Sleep(30 * time.Second)
				synctest.Wait()
				if b.level != tc.want || !slices.Equal(b.writes, tc.writes) {
					t.Fatalf("level %d writes %v, want %d %v", b.level, b.writes, tc.want, tc.writes)
				}
			})
		})
	}
}

// The ceiling outside any group: it only ever turns down.
func TestTheCeilingNeverRaisesALevel(t *testing.T) {
	for name, tc := range map[string]struct {
		wrote   int           // STR's last write
		ago     time.Duration // before the frame
		at      int
		readErr bool
		newer   int // a frame that comes while the speaker is read
		then    int // and the level the speaker has then, 0: unchanged
		want    int
		writes  []int
	}{
		"a late frame after a write of 3":    {wrote: 3, at: 3, want: 3},
		"a person went down after the 5":     {wrote: 5, at: 2, want: 2},
		"really above it after a write":      {wrote: 3, at: 10, want: 5, writes: []int{5}},
		"no answer, STR last wrote 3":        {wrote: 3, at: 3, readErr: true, want: 3, writes: []int{3, 3, 3, 3, 3}},
		"a key press while it was read":      {wrote: 3, at: 3, newer: 9, want: 5, writes: []int{5}},
		"turned down while it was read":      {wrote: 3, at: 10, newer: 2, then: 2, want: 2},
		"a lower frame while it was read":    {wrote: 3, at: 2, newer: 2, then: 2, want: 2},
		"the same, no answer":                {wrote: 3, at: 2, newer: 2, then: 2, readErr: true, want: 2},
		"long after a write it does not ask": {wrote: 3, ago: time.Minute, at: 10, readErr: true, want: 5, writes: []int{5, 5, 5, 5, 5}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, b := newLateBox(t, "5")
				_ = s.setOwnLevel(context.Background(), tc.wrote)
				b.writes = nil
				time.Sleep(tc.ago)
				b.level, b.readErr = tc.at, tc.readErr
				if tc.newer > 0 {
					// Pressed after the level was read, reported before it arrives.
					b.onRead = func() {
						s.NoteBoxVolumeLevel(tc.newer)
						if tc.then > 0 {
							time.AfterFunc(time.Millisecond, func() { b.set(tc.then) })
						}
					}
				}
				s.NoteBoxVolumeLevel(10)
				time.Sleep(30 * time.Second)
				synctest.Wait()
				if b.level != tc.want || !slices.Equal(b.writes, tc.writes) {
					t.Fatalf("level %d writes %v, want %d %v", b.level, b.writes, tc.want, tc.writes)
				}
			})
		})
	}
}

// What can change between the look and the repeat write, or right after it.
func TestTheRepeatWriteGivesWay(t *testing.T) {
	for name, tc := range map[string]struct {
		settle time.Duration
		setup  func(s *Server, b *lateBox)
		at     int
		want   int
		writes []int
	}{
		"the ceiling was lowered since": {at: 10, setup: func(s *Server, _ *lateBox) {
			_ = os.WriteFile(s.maxVolumePath, []byte("2"), 0o644)
		}, want: 2, writes: []int{2}},
		"a client's level crossed it": {at: 10, setup: func(s *Server, b *lateBox) {
			write, first := s.ownLevelSetFn, true
			s.ownLevelSetFn = func(ctx context.Context, v int) error {
				if first {
					first = false
					time.Sleep(time.Millisecond)
					s.newPlayLevel.noteClientLevel(1)
				}
				return write(ctx, v)
			}
		}, want: 1, writes: []int{3, 1}},
		"a level nobody was seen setting, while any is undone": {at: 12, settle: 4 * time.Second, want: 3, writes: []int{3}},
		"it has the level, any other would be undone":          {at: 3, settle: 4 * time.Second, want: 3},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, b := newLateBox(t, "5")
				b.restored(t, s, 3)
				s.newPlayLevel.armEcho(3, 10, 10*time.Second, tc.settle)
				time.Sleep(time.Millisecond)
				b.level = tc.at
				if tc.setup != nil {
					tc.setup(s, b)
				}
				s.NoteBoxVolumeLevel(10)
				time.Sleep(30 * time.Second)
				synctest.Wait()
				if b.level != tc.want || !slices.Equal(b.writes, tc.writes) {
					t.Fatalf("level %d writes %v, want %d %v", b.level, b.writes, tc.want, tc.writes)
				}
			})
		})
	}
}

// Giving way to a lower level looks first: the level can have moved on.
func TestGivingWayLeavesANewerLevel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, b := newLateBox(t, "")
		b.level = 8
		s.giveWayToLower(5, 3)
		if b.level != 8 {
			t.Fatalf("level %d, want the newer 8", b.level)
		}
		b.level = 5
		s.giveWayToLower(5, 3)
		if b.level != 3 {
			t.Fatalf("level %d, want 3", b.level)
		}
	})
}

// The repeat write is followed like the first one: turned down while it is on
// its way, the lower level stays.
func TestTheRepeatWriteIsFollowed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, b := newLateBox(t, "")
		b.restored(t, s, 5)
		b.level = 10
		write, first := s.ownLevelSetFn, true
		s.ownLevelSetFn = func(ctx context.Context, v int) error {
			if first {
				first = false
				b.set(3)
				s.NoteBoxVolumeLevel(3)
				time.Sleep(100 * time.Millisecond)
			}
			err := write(ctx, v)
			s.NoteBoxVolumeLevel(v)
			return err
		}
		s.NoteBoxVolumeLevel(10)
		time.Sleep(30 * time.Second)
		synctest.Wait()
		if b.level != 3 || !slices.Equal(b.writes, []int{5, 3}) {
			t.Fatalf("level %d writes %v, want 3 [5 3]", b.level, b.writes)
		}
	})
}

// Both write a level back in turn with the other writers.
func TestTheLevelWritersTakeTurns(t *testing.T) {
	for name, run := range map[string]func(*Server, *lateBox){
		"repeat write": func(s *Server, _ *lateBox) { s.restoreOverEcho(10, 5) },
		"giving way":   func(s *Server, _ *lateBox) { s.giveWayToLower(10, 5) },
		"new play": func(s *Server, b *lateBox) {
			b.set(0)
			s.restoreAfterNewPlay(wakeLevelInputs{remembered: 5}, nowPlayingSnapshot{})
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, b := newLateBox(t, "")
				b.level = 10
				s.wokenLevelTurn.lock()
				go run(s, b)
				time.Sleep(20 * time.Second)
				synctest.Wait()
				if len(b.writes) != 0 {
					t.Fatalf("wrote %v out of turn", b.writes)
				}
				s.wokenLevelTurn.unlock()
				time.Sleep(20 * time.Second)
				synctest.Wait()
				if b.level != 5 {
					t.Fatalf("level %d, want 5", b.level)
				}
			})
		})
	}
}

// A client's level that crosses the write of a lower one is the newer wish.
func TestGivingWayLeavesAClientsLevel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, b := newLateBox(t, "")
		b.level = 5
		write, first := s.ownLevelSetFn, true
		s.ownLevelSetFn = func(ctx context.Context, v int) error {
			if first {
				first = false
				time.Sleep(time.Millisecond)
				s.newPlayLevel.noteClientLevel(8)
			}
			return write(ctx, v)
		}
		s.giveWayToLower(5, 3)
		if b.level != 8 {
			t.Fatalf("level %d, want the client's 8", b.level)
		}
	})
}

// A give-way write that fails would leave the speaker too loud.
func TestGivingWayTriesTwice(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, b := newLateBox(t, "")
		b.level, b.failNext = 5, 1
		s.giveWayToLower(5, 3)
		if b.level != 3 {
			t.Fatalf("level %d, want 3 (writes %v)", b.level, b.writes)
		}
	})
}

func TestTheRepeatWriteLogsItsTimes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, b := newLateBox(t, "")
		b.restored(t, s, 3) // 300 ms ago
		b.level = 10
		var out bytes.Buffer
		s.logger = slog.New(slog.NewTextHandler(&out, nil))
		s.NoteBoxVolumeLevel(10)
		time.Sleep(20 * time.Second)
		synctest.Wait()
		if want := "speakerLevel=10 vol=3 tries=1 afterRestoreMs=300 tookMs=50"; !strings.Contains(out.String(), want) {
			t.Fatalf("no %q in\n%s", want, out.String())
		}
	})
}

// A member that joins with its power-on level reported ahead of the zone frame:
// the ceiling writes the client's level without a look, one call and not two.
func TestTheCeilingDoesNotReadWhileTheLevelIsHeld(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, b := newJoinLevelBox(t, "5")
		b.wakeForGroupSetTo(t, 5)
		b.mu.Lock()
		b.latency = 700 * time.Millisecond
		b.mu.Unlock()
		b.set(10)
		time.Sleep(50 * time.Millisecond)
		b.loop <- func() { s.NoteBoxZoneState(groupWakeMaster) }
		time.Sleep(700 * time.Millisecond)
		if lvl, writes, _ := b.now(); lvl != 5 {
			t.Fatalf("level %d after one call, want 5 (writes %v)", lvl, writes)
		}
		time.Sleep(20 * time.Second)
		if lvl, writes, _ := b.now(); lvl != 5 {
			t.Fatalf("level %d in the end, want 5 (writes %v)", lvl, writes)
		}
	})
}
