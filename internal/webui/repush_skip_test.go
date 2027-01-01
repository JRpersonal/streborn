package webui

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const (
	logRePushRecall = "recalling the preset cleanly"
	logSkipRecall   = "clean slot recall after a skip"
)

// dropRig is a speaker on Spotify key 4 that reads as on and idle until a test
// says it plays.
type dropRig struct {
	s       *Server
	logs    *syncBuf
	playing atomic.Bool
	reads   atomic.Int32
	// onRead runs after each play-state read was answered, so a test can let
	// something happen between that reading and the recall.
	onRead func(n int32)

	mu       sync.Mutex
	attachAt time.Time
}

func newDropRig(t *testing.T) *dropRig {
	t.Helper()
	r := &dropRig{logs: &syncBuf{}}
	s := spotifyDropServer(t, "http://127.0.0.1:8888/spotify/stream-4.ogg")
	s.logger = slog.New(slog.NewTextHandler(r.logs, nil))
	s.playStateFn = func() (bool, bool) {
		busy := r.playing.Load()
		if n := r.reads.Add(1); r.onRead != nil {
			r.onRead(n)
		}
		return false, busy
	}
	s.spotifyLastAttach = func() (time.Time, bool) {
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.attachAt, !r.attachAt.IsZero()
	}
	s.spotifySkip = func(context.Context, bool) error { return nil }
	s.groupFollowerFn = func() (bool, string) { return false, "" }
	r.s = s
	return r
}

func (r *dropRig) attach(at time.Time) {
	r.mu.Lock()
	r.attachAt = at
	r.mu.Unlock()
}

func (r *dropRig) drop() { r.s.HandleSpotifyStreamDetach((20 * time.Second).Milliseconds()) }

// waitDone waits for the drop recovery to finish.
func (r *dropRig) waitDone(t *testing.T) {
	t.Helper()
	for end := time.Now().Add(40 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if !rePushArmed(r.s) {
			return
		}
	}
	t.Fatalf("the drop recovery did not finish:\n%s", r.logs.String())
}

func (r *dropRig) wantNoRecall(t *testing.T) {
	t.Helper()
	r.waitDone(t)
	if out := r.logs.String(); strings.Contains(out, logRePushRecall) {
		t.Fatalf("the key was recalled over a speaker that came back by itself:\n%s", out)
	}
}

// Live on a Portable, 2027-01-01: the play state was read as idle 20 ms before
// the skip's re-attach, and the recall 1.2 s later replaced the song that had
// just begun.
func TestADropIsNotRecalledOnceTheSpeakerIsAttachedAgain(t *testing.T) {
	t.Parallel()
	r := newDropRig(t)
	r.onRead = func(n int32) {
		if n == 1 {
			r.attach(time.Now())
			r.playing.Store(true)
		}
	}
	r.drop()
	r.wantNoRecall(t)
}

// The engine can take four seconds to fetch the song. Until then the speaker
// holds the stream and reads as idle.
func TestADropIsNotRecalledWhileTheSongIsStillBeingFetched(t *testing.T) {
	t.Parallel()
	r := newDropRig(t)
	r.drop()
	time.AfterFunc(500*time.Millisecond, func() { r.attach(time.Now()) })
	time.AfterFunc(4500*time.Millisecond, func() { r.playing.Store(true) })
	r.wantNoRecall(t)
}

// A skip under way brings the speaker back itself. When it does not, its own
// recovery recalls the key on the song skipped to, and that comes first. A
// speaker still silent after it is the drop recovery's again.
func TestADropLeavesTheSpeakerToASkipUnderWay(t *testing.T) {
	t.Parallel()
	for name, comesBack := range map[string]bool{"the skip plays": true, "the skip leaves it silent": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newDropRig(t)
			r.s.skipRecoverWaits = [2]time.Duration{4 * time.Second, time.Second}
			r.drop()
			if _, err := r.s.HardwareSkip(context.Background(), true); err != nil {
				t.Fatal(err)
			}
			if comesBack {
				time.AfterFunc(4*time.Second, func() { r.playing.Store(true) })
				r.wantNoRecall(t)
				return
			}
			r.waitDone(t)
			out := r.logs.String()
			bySkip, byDrop := strings.Index(out, logSkipRecall), strings.Index(out, logRePushRecall)
			if bySkip < 0 || byDrop < bySkip {
				t.Fatalf("want the skip's own recall, then the drop recovery's:\n%s", out)
			}
		})
	}
}

// A recovery armed by the previous play's teardown waits out the key's
// ownership window. A remote key pressed as that wait ends drops the stream a
// few hundred milliseconds before STR hears of the key: that drop is a new one
// and gets its own wait (2027-01-01, recalled 0.7 s after the drop; v1.20.1
// release test, a skip that took 27 s).
func TestAnOldDropDoesNotActOnANewerOne(t *testing.T) {
	t.Parallel()
	r := newDropRig(t)
	r.s.skipRecoverWaits = [2]time.Duration{3 * time.Second, time.Second}
	r.s.standbyStop.mu.Lock()
	r.s.standbyStop.lastUserPlayStart = time.Now().Add(-(recallOwnsRetryWindow - 2500*time.Millisecond))
	r.s.standbyStop.mu.Unlock()
	r.drop() // the wait ends 3.5 s from here
	time.AfterFunc(3300*time.Millisecond, r.drop)
	time.AfterFunc(3800*time.Millisecond, func() { _, _ = r.s.HardwareSkip(context.Background(), true) })
	time.AfterFunc(6*time.Second, func() { r.playing.Store(true) })
	r.wantNoRecall(t)
}

// What the listener does while the speaker is being read counts too.
func TestADropIsNotRecalledOverSomethingNewer(t *testing.T) {
	t.Parallel()
	for name, act := range map[string]func(*Server){
		"stop":               (*Server).NoteUserStop,
		"power-off":          (*Server).noteStandbyStop,
		"key press":          (*Server).noteSlotPress,
		"hardware key press": (*Server).NoteUserPlay,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newDropRig(t)
			r.onRead = func(int32) {
				time.Sleep(50 * time.Millisecond) // past the clock step of a Windows test PC
				act(r.s)
			}
			r.drop()
			r.wantNoRecall(t)
		})
	}
}

// Next during STR's pause keeps the pause, long after the pause itself has left
// the window of a recent stop.
func TestADropDuringSTRsPauseIsNotRecalled(t *testing.T) {
	t.Parallel()
	r := newDropRig(t)
	r.s.spotifyPauseStands = func() bool { return true }
	r.drop()
	r.wantNoRecall(t)
}

// The recovery itself: a speaker that let go and stays silent gets its key
// back, also one that holds the stream again and plays nothing.
func TestARealDropIsStillRecalled(t *testing.T) {
	t.Parallel()
	for name, attached := range map[string]bool{"gone": false, "attached but silent": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newDropRig(t)
			r.s.spotifyPauseStands = func() bool { return false }
			if attached {
				r.attach(time.Now().Add(-6 * time.Second))
			}
			r.drop()
			r.waitDone(t)
			if out := r.logs.String(); !strings.Contains(out, logRePushRecall) {
				t.Fatalf("a silent speaker was not brought back:\n%s", out)
			}
		})
	}
}

// A skip makes the speaker buffer, which is not the stuck state the rescue is
// for: the rescue judges what the skip leaves behind.
func TestTheStuckBufferRescueWaitsForASkip(t *testing.T) {
	t.Parallel()
	r := newDropRig(t)
	r.s.stuckBufWait = 50 * time.Millisecond
	r.s.skipRecoverWaits = [2]time.Duration{time.Second, 500 * time.Millisecond}
	r.s.playStateDetailFn = func() (bool, bool, bool) { return false, true, !r.playing.Load() }
	if _, err := r.s.HardwareSkip(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(700*time.Millisecond, func() { r.playing.Store(true) })
	r.s.rescueStuckSpotifyBuffering()
	if out := r.logs.String(); strings.Contains(out, "recalling the preset once") {
		t.Fatalf("the rescue recalled the key over a skip:\n%s", out)
	}
}
