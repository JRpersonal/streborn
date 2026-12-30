package spotify

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"
)

type stepRec struct {
	mu    sync.Mutex
	steps [][2]int
}

func (r *stepRec) step(from, to int) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.steps = append(r.steps, [2]int{from, to})
	return 2
}

func (r *stepRec) want(t *testing.T, want ...[2]int) {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.steps) != len(want) {
		t.Fatalf("steps %v, want %v", r.steps, want)
	}
	for i := range want {
		if r.steps[i] != want[i] {
			t.Fatalf("steps %v, want %v", r.steps, want)
		}
	}
}

// The group is given the main speaker's step, not the level. A frame that
// reports an earlier level of the drag late does not falsify the next step.
func TestSpotifyChangeGivesTheGroupTheMainSpeakersStep(t *testing.T) {
	m, _ := newSyncTestManager(10)
	r := &stepRec{}
	m.SetGroupVolumeStepFn(r.step)
	m.handleEngineVolumeEvent(16, 100)
	m.handleEngineVolumeEvent(21, 100)
	m.NoteBoxVolume(16) // the speaker reports the first one only now
	m.vs.boxGet = func(context.Context) (int, error) { return 21, nil }
	m.handleEngineVolumeEvent(22, 100)
	m.NoteBoxVolume(30) // a key on the speaker
	m.handleEngineVolumeEvent(31, 100)
	r.want(t, [2]int{10, 16}, [2]int{16, 21}, [2]int{21, 22}, [2]int{30, 31})
}

// The members move as far as the main speaker did, not as far as was asked.
func TestGroupStepEndsAtTheMainSpeakersCeiling(t *testing.T) {
	m, _ := newSyncTestManager(30)
	r := &stepRec{}
	m.SetGroupVolumeStepFn(r.step)
	m.SetVolumeCapFn(func() (int, bool) { return 40, true })
	m.handleEngineVolumeEvent(70, 100)
	r.want(t, [2]int{30, 40})
}

// Without a known level of the main speaker there is no step to pass on, and
// a level the speaker did not take is none either.
func TestNoGroupStepWithoutAKnownMove(t *testing.T) {
	m, _ := newSyncTestManager(0)
	r := &stepRec{}
	m.SetGroupVolumeStepFn(r.step)
	m.vs.boxGet = func(context.Context) (int, error) { return 0, errors.New("no answer") }
	m.handleEngineVolumeEvent(40, 100)
	r.want(t)

	m, _ = newSyncTestManager(12)
	r = &stepRec{}
	m.SetGroupVolumeStepFn(r.step)
	set := m.vs.boxSet
	m.vs.boxSet = func(context.Context, int) error { return errors.New("no answer") }
	m.handleEngineVolumeEvent(15, 100)
	r.want(t)
	m.vs.boxSet = set
	m.handleEngineVolumeEvent(17, 100)
	r.want(t, [2]int{12, 17})
}

// A lone full volume is one step after the hold, one that is replaced is none.
func TestHeldFullVolumeAndTheGroup(t *testing.T) {
	m, _ := newSyncTestManager(10)
	r := &stepRec{}
	m.SetGroupVolumeStepFn(r.step)
	m.seedEngineVolume(context.Background(), "session-ready")
	m.handleEngineVolumeEvent(100, 100)
	m.handleEngineVolumeEvent(12, 100)
	time.Sleep(maxJumpHold + 200*time.Millisecond)
	r.want(t, [2]int{10, 12})
	m.handleEngineVolumeEvent(100, 100)
	time.Sleep(maxJumpHold + 200*time.Millisecond)
	r.want(t, [2]int{10, 12}, [2]int{12, 100})
}

// The guard against the placeholder full volume needs the speaker's level. When
// that is not known the 100 used to go straight to the speaker.
func TestFullVolumeIsHeldWhenTheSpeakerLevelIsUnknown(t *testing.T) {
	m, r := newSyncTestManager(0)
	m.vs.boxGet = func(context.Context) (int, error) { return 0, errors.New("no answer") }
	m.handleEngineVolumeEvent(100, 100)
	if b := r.boxVals(); len(b) != 0 {
		t.Fatalf("a full volume must be held while the speaker's level is unknown, got %v", b)
	}
	m.handleEngineVolumeEvent(25, 100)
	time.Sleep(maxJumpHold + 200*time.Millisecond)
	if b := r.boxVals(); len(b) != 1 || b[0] != 25 {
		t.Fatalf("only the chosen level may reach the speaker, got %v", b)
	}
}

// Before the speaker answers, the engine is not started at full volume.
func TestEngineDoesNotStartAtFullVolumeWhenTheSpeakerIsSilent(t *testing.T) {
	m, _ := newSyncTestManager(0)
	if _, vol := m.boxNameAndVolume(context.Background()); vol >= maxJumpMinRise {
		t.Fatalf("the engine would announce %d %% for a speaker whose level is not known", vol)
	}
}

// The line that settles a jump from a bundle: rate-limited, but never for a
// jump, and it says when STR itself had sent the same value to the engine.
func TestSpotifyChangeLogLine(t *testing.T) {
	m, _ := newSyncTestManager(10)
	var buf bytes.Buffer
	m.logger = slog.New(slog.NewTextHandler(&buf, nil))
	m.SetGroupVolumeStepFn((&stepRec{}).step)
	m.vs.pushedAt = map[int]time.Time{60: time.Now().Add(-5 * time.Second)}
	m.handleEngineVolumeEvent(11, 100)
	m.handleEngineVolumeEvent(12, 100)
	m.handleEngineVolumeEvent(13, 100)
	m.handleEngineVolumeEvent(60, 100)
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("want the first change and the jump, got:\n%s", buf.String())
	}
	for _, want := range []string{"from=13", "pct=60", "origin=spotify-app", "sliderWas=13", "sameValuePushedAgoMs=50", "groupMembers=2", "unloggedChangesBefore=2"} {
		if !strings.Contains(lines[1], want) {
			t.Errorf("the jump's line lacks %q: %s", want, lines[1])
		}
	}
}

// Somebody turns the speaker back to a level the Spotify app had set a moment
// ago. The frame looks like that write reported late; the speaker settles it.
func TestLevelTurnedBackToAPassedOneIsTheBaseOfTheNextStep(t *testing.T) {
	for _, answers := range []bool{true, false} {
		m, _ := newSyncTestManager(40)
		r := &stepRec{}
		m.SetGroupVolumeStepFn(r.step)
		m.handleEngineVolumeEvent(35, 100)
		m.handleEngineVolumeEvent(20, 100)
		m.NoteBoxVolume(35)
		m.NoteBoxVolume(20)
		m.NoteBoxVolume(35) // the slider in STR
		m.vs.boxGet = func(context.Context) (int, error) {
			if !answers {
				return 0, errors.New("no answer")
			}
			return 35, nil
		}
		m.handleEngineVolumeEvent(36, 100)
		r.want(t, [2]int{40, 35}, [2]int{35, 20}, [2]int{35, 36})
	}
}

// 0 always reaches the members: the main speaker may not have answered, or its
// level may not be known.
func TestZeroAlwaysReachesTheGroup(t *testing.T) {
	m, _ := newSyncTestManager(12)
	r := &stepRec{}
	m.SetGroupVolumeStepFn(r.step)
	m.vs.boxSet = func(context.Context, int) error { return errors.New("timed out") }
	m.handleEngineVolumeEvent(0, 100)
	r.want(t, [2]int{12, 0})

	m, _ = newSyncTestManager(12)
	r = &stepRec{}
	m.SetGroupVolumeStepFn(r.step)
	m.vs.boxGet = func(context.Context) (int, error) { return 0, errors.New("no answer") }
	m.handleEngineVolumeEvent(0, 100)
	r.want(t, [2]int{-1, 0})
}

// The level and whether STR holds it belong together: a hold that ends while
// the speaker is being asked still makes its 0 no base for a step. A 0 the
// drag remembers is asked for again, it can be such a mute.
func TestAHeldLevelIsNoBaseForAStep(t *testing.T) {
	m, _ := newSyncTestManager(0)
	r := &stepRec{}
	m.SetGroupVolumeStepFn(r.step)
	held := true
	m.SetVolumeHeldFn(func() bool { h := held; held = false; return h })
	m.handleEngineVolumeEvent(40, 100)
	r.want(t)

	held = false
	m, _ = newSyncTestManager(0)
	r = &stepRec{}
	m.SetGroupVolumeStepFn(r.step)
	m.SetVolumeHeldFn(func() bool { return held })
	m.vs.boxGet = func(context.Context) (int, error) { held = true; return 0, nil }
	m.handleEngineVolumeEvent(40, 100) // the hold begins during the read
	r.want(t)

	held = false
	m, _ = newSyncTestManager(9)
	r = &stepRec{}
	m.SetGroupVolumeStepFn(r.step)
	m.NoteBoxVolume(0) // muted; the frame of the restored 9 is not here yet
	m.vs.lastApplyAt = time.Now()
	m.handleEngineVolumeEvent(20, 100)
	r.want(t, [2]int{9, 20})
}
