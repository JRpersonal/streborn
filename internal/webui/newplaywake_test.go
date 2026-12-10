package webui

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
	"github.com/JRpersonal/streborn/internal/streamproxy"
)

var radioTarget = streamproxy.NewPlayTarget{URLs: []string{"https://radio.example/new.mp3"}}

// fakeWakingBox scripts a speaker for the new-play wake: in standby until the
// wake, then on the station it resumed by itself, until the play moves it on.
type fakeWakingBox struct {
	mu     sync.Mutex
	awake  bool
	item   nowPlayingSnapshot
	level  int
	writes []int
	wakes  int
}

func (f *fakeWakingBox) state() nowPlayingSnapshot {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.awake {
		return nowPlayingSnapshot{Source: "STANDBY"}
	}
	return f.item
}

func (f *fakeWakingBox) play(np nowPlayingSnapshot) {
	f.mu.Lock()
	f.item = np
	f.mu.Unlock()
}

func (f *fakeWakingBox) setLevel(v int) {
	f.mu.Lock()
	f.level = v
	f.mu.Unlock()
}

func (f *fakeWakingBox) levelWrites() []int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]int(nil), f.writes...)
}

var oldStation = nowPlayingSnapshot{
	Source: "LOCAL_INTERNET_RADIO", ItemName: "Old Station", Location: "old-loc", PlayStatus: "PLAY_STATE",
}

func newWakingServer(t *testing.T, box *fakeWakingBox) *Server {
	t.Helper()
	s := &Server{logger: slog.New(slog.NewTextHandler(io.Discard, nil)), boxHost: "192.0.2.10"}
	s.quietWakeNowPlayingFn = func(context.Context, string) nowPlayingSnapshot { return box.state() }
	s.newPlayWakeFn = func(context.Context) error {
		box.mu.Lock()
		box.wakes++
		box.awake = true
		// The firmware resumes its own last station at its own level.
		box.item = oldStation
		box.mu.Unlock()
		return nil
	}
	s.ownVolumeFn = func(context.Context) (boxapi.Volume, error) {
		box.mu.Lock()
		defer box.mu.Unlock()
		return boxapi.Volume{Target: box.level, Actual: box.level}, nil
	}
	s.ownLevelSetFn = func(_ context.Context, v int) error {
		box.mu.Lock()
		box.level = v
		box.writes = append(box.writes, v)
		box.mu.Unlock()
		return nil
	}
	s.newPlayRestoreT = &newPlayRestoreTiming{wait: 600 * time.Millisecond, poll: 10 * time.Millisecond}
	return s
}

func waitForLevel(t *testing.T, box *fakeWakingBox, want int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		box.mu.Lock()
		got := box.level
		box.mu.Unlock()
		if got == want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("level never came back to %d (writes %v)", want, box.levelWrites())
}

// #1557: a sleeping speaker picked for another station resumed its previous
// one, audibly, for the second before STR's play took over. The level must be
// 0 by the time the wake returns, and come back only once the speaker plays
// the new station.
func TestNewPlayWakeKeepsTheResumedStationSilent(t *testing.T) {
	t.Parallel()
	box := &fakeWakingBox{level: 28}
	s := newWakingServer(t, box)

	playSent := s.ensureBoxReadyForNewPlay(context.Background(), nowPlayingSnapshot{Source: "STANDBY"}, radioTarget)
	if box.wakes != 1 {
		t.Fatalf("woke %d times, want once", box.wakes)
	}
	box.mu.Lock()
	lvl := box.level
	box.mu.Unlock()
	if lvl != 0 {
		t.Fatalf("level %d after the wake: the resumed station is audible", lvl)
	}
	// The play takes over, then tells the wake it was sent.
	box.play(nowPlayingSnapshot{Source: "LOCAL_INTERNET_RADIO", ItemName: "SWR3", Location: "new-loc", PlayStatus: "BUFFERING_STATE"})
	playSent(true)
	waitForLevel(t, box, 28)
	for _, w := range box.levelWrites() {
		if w != 0 && w != 28 {
			t.Fatalf("unexpected level write %d (writes %v)", w, box.levelWrites())
		}
	}
}

// The level must not come back while the speaker still plays what it resumed:
// the play is sent, but the speaker has not switched yet.
func TestNewPlayWakeWaitsForTheSpeakerToLeaveTheResumedStation(t *testing.T) {
	t.Parallel()
	box := &fakeWakingBox{level: 30}
	s := newWakingServer(t, box)
	s.newPlayRestoreT = &newPlayRestoreTiming{wait: 2 * time.Second, poll: 10 * time.Millisecond}

	playSent := s.ensureBoxReadyForNewPlay(context.Background(), nowPlayingSnapshot{Source: "STANDBY"}, radioTarget)
	playSent(true)
	time.Sleep(150 * time.Millisecond)
	box.mu.Lock()
	lvl := box.level
	box.mu.Unlock()
	if lvl != 0 {
		t.Fatalf("level back to %d while the resumed station still plays", lvl)
	}
	box.play(nowPlayingSnapshot{Source: "UPNP", ItemName: "Track", Location: "http://192.0.2.10:8888/x", PlayStatus: "PLAY_STATE"})
	waitForLevel(t, box, 30)
}

// The same station picked again never "moves on": the bounded wait still
// brings the level back.
func TestNewPlayWakeRestoresAfterTheBoundedWait(t *testing.T) {
	t.Parallel()
	box := &fakeWakingBox{level: 22}
	s := newWakingServer(t, box)
	start := time.Now()
	s.ensureBoxReadyForNewPlay(context.Background(), nowPlayingSnapshot{Source: "STANDBY"}, radioTarget)(true)
	waitForLevel(t, box, 22)
	if el := time.Since(start); el < 500*time.Millisecond {
		t.Fatalf("restored after %s, before the wait was up", el)
	}
}

// A level somebody set during the play (the volume key, the start volume) is
// theirs: the restore must not overwrite it.
func TestNewPlayWakeLeavesALevelSetMeanwhile(t *testing.T) {
	t.Parallel()
	box := &fakeWakingBox{level: 25}
	s := newWakingServer(t, box)
	s.newPlayRestoreT = &newPlayRestoreTiming{wait: 50 * time.Millisecond, poll: 5 * time.Millisecond}
	playSent := s.ensureBoxReadyForNewPlay(context.Background(), nowPlayingSnapshot{Source: "STANDBY"}, radioTarget)
	box.setLevel(12)
	playSent(true)
	time.Sleep(300 * time.Millisecond)
	box.mu.Lock()
	lvl := box.level
	box.mu.Unlock()
	if lvl != 12 {
		t.Fatalf("level %d, the user's 12 was overwritten", lvl)
	}
}

// An awake speaker has no resume to hide. The play must not be delayed by a
// wake, a read or a level write: a normal play costs what it did before.
func TestNewPlayWakeLeavesAnAwakeSpeakerAlone(t *testing.T) {
	t.Parallel()
	box := &fakeWakingBox{awake: true, item: oldStation, level: 20}
	s := newWakingServer(t, box)
	reads := 0
	s.quietWakeNowPlayingFn = func(context.Context, string) nowPlayingSnapshot { reads++; return box.state() }
	start := time.Now()
	s.ensureBoxReadyForNewPlay(context.Background(), oldStation, radioTarget)(true)
	if el := time.Since(start); el > 200*time.Millisecond {
		t.Fatalf("took %s on an awake speaker", el)
	}
	time.Sleep(50 * time.Millisecond)
	if box.wakes != 0 || reads != 0 || len(box.levelWrites()) != 0 {
		t.Fatalf("touched an awake speaker: wakes=%d reads=%d writes=%v", box.wakes, reads, box.levelWrites())
	}
}

// Without a speaker configured there is nothing to wake or mute.
func TestNewPlayWakeWithoutABox(t *testing.T) {
	s := &Server{logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	s.newPlayWakeFn = func(context.Context) error { t.Fatal("woke without a speaker"); return nil }
	s.ensureBoxReadyForNewPlay(context.Background(), nowPlayingSnapshot{Source: "STANDBY"}, radioTarget)(true)
	s.ensureBoxReadyForNewPlayRead(context.Background(), radioTarget)(true)
}

// A read taken the instant the speaker came up may carry the source but not
// the station yet; the station's name arriving later is not "moved on".
func TestMovedOnFromOnlyCountsWhatTheResumedReadCarried(t *testing.T) {
	t.Parallel()
	partial := nowPlayingSnapshot{Source: "LOCAL_INTERNET_RADIO"}
	cases := []struct {
		name        string
		np, resumed nowPlayingSnapshot
		want        bool
	}{
		{"same station", oldStation, oldStation, false},
		{"other station same source", nowPlayingSnapshot{Source: "LOCAL_INTERNET_RADIO", ItemName: "SWR3", Location: "new"}, oldStation, true},
		{"other source", nowPlayingSnapshot{Source: "UPNP"}, oldStation, true},
		{"name filled in later", oldStation, partial, false},
		{"other source after a partial read", nowPlayingSnapshot{Source: "UPNP"}, partial, true},
	}
	for _, c := range cases {
		if got := movedOnFrom(c.np, c.resumed); got != c.want {
			t.Errorf("%s: movedOnFrom = %v, want %v", c.name, got, c.want)
		}
	}
}

// Every play that starts something new from standby takes the muted wake: the
// station URL play (Recently played, radio search, a library file), a preset
// recall and a library folder, and the speaker's own keys for a folder or a
// single library track. Spotify has its own (WakeSilentlyForPlay).
func TestNewPlayEntryPointsUseTheMutedWake(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ file, fn string }{
		{"playback.go", "func (s *Server) handlePlay("},
		{"playback.go", "func (s *Server) playSlot("},
		{"queueplay.go", "func (s *Server) runQueueStartLocked("},
		{"queueplay.go", "func (s *Server) RecallSlotPress("},
		{"librarykey.go", "func (s *Server) recallLibraryFileSlot("},
	} {
		src, err := readSourceFile(c.file)
		if err != nil {
			t.Fatalf("read %s: %v", c.file, err)
		}
		i := strings.Index(src, c.fn)
		if i < 0 {
			t.Fatalf("%s not found in %s", c.fn, c.file)
		}
		body := src[i:]
		body = body[:strings.Index(body, "\n}\n")]
		if !strings.Contains(body, "ensureBoxReadyForNewPlay") {
			t.Errorf("%s wakes without the mute: the speaker's last station is heard first (#1557)", c.fn)
		}
		if strings.Contains(body, "s.ensureBoxReady(") {
			t.Errorf("%s still takes the plain wake", c.fn)
		}
	}
}

// wakeWithPowerOnLevel runs a muted wake for a new play on a speaker that
// comes up at its own level 60, while the level from before standby STR puts
// back is 30, and returns once the restore wrote it.
func wakeWithPowerOnLevel(t *testing.T, echo time.Duration) (*Server, *fakeWakingBox) {
	t.Helper()
	box := &fakeWakingBox{level: 60}
	s := newWakingServer(t, box)
	s.newPlayRestoreT = &newPlayRestoreTiming{wait: 50 * time.Millisecond, poll: 5 * time.Millisecond, echo: echo}
	s.noteAwakeLevel(30)
	playSent := s.ensureBoxReadyForNewPlay(context.Background(), nowPlayingSnapshot{Source: "STANDBY"}, radioTarget)
	// The level the speaker woke at, as its frame during the mute records it
	// (set directly: the frame would also start a re-mute that races the
	// restore in a test).
	s.newPlayLevel.mu.Lock()
	s.newPlayLevel.powerOn = 60
	s.newPlayLevel.mu.Unlock()
	box.play(nowPlayingSnapshot{Source: "LOCAL_INTERNET_RADIO", ItemName: "Gold", Location: "new-loc", PlayStatus: "BUFFERING_STATE"})
	playSent(true)
	waitForLevel(t, box, 30)
	// The frame of STR's own restore.
	s.NoteBoxVolumeLevel(30)
	return s, box
}

func countWrites(box *fakeWakingBox, v int) int {
	n := 0
	for _, w := range box.levelWrites() {
		if w == v {
			n++
		}
	}
	return n
}

// #2181, bundle of 2026-12-01: a SoundTouch 20 woke at 60, STR restored the
// start volume 30 while the station still buffered, and once the station
// played the speaker was back at 60. That jump is the speaker's own, and STR
// sets its level again.
func TestNewPlayWakeUndoesTheSpeakerPuttingItsOwnLevelBack(t *testing.T) {
	t.Parallel()
	s, box := wakeWithPowerOnLevel(t, 2*time.Second)
	box.setLevel(60)
	s.NoteBoxVolumeLevel(60)
	waitForLevel(t, box, 30)
	if got := countWrites(box, 30); got != 2 {
		t.Fatalf("30 written %d times, want the restore and once more (writes %v)", got, box.levelWrites())
	}
}

// A person turning the volume up moves in steps. Their level is never undone,
// also when it ends at the speaker's power-on level.
func TestNewPlayWakeLeavesAPersonsVolumeStepsAlone(t *testing.T) {
	t.Parallel()
	s, box := wakeWithPowerOnLevel(t, 2*time.Second)
	for _, v := range []int{32, 40, 52, 60} {
		box.setLevel(v)
		s.NoteBoxVolumeLevel(v)
	}
	time.Sleep(100 * time.Millisecond)
	if got := countWrites(box, 30); got != 1 {
		t.Fatalf("30 written %d times, the person's level was undone (writes %v)", got, box.levelWrites())
	}
}

// After the watch, the power-on level is a level like any other.
func TestNewPlayWakeEchoWatchEnds(t *testing.T) {
	t.Parallel()
	s, box := wakeWithPowerOnLevel(t, 20*time.Millisecond)
	time.Sleep(60 * time.Millisecond)
	box.setLevel(60)
	s.NoteBoxVolumeLevel(60)
	time.Sleep(100 * time.Millisecond)
	if got := countWrites(box, 30); got != 1 {
		t.Fatalf("30 written %d times after the watch ended (writes %v)", got, box.levelWrites())
	}
}

// startVolumeWake runs a muted wake for a new play with a start volume of 25 on
// a speaker whose level before standby was 50, and returns before the play is
// handed over, so a test can move the level in the gap.
func startVolumeWake(t *testing.T) (*Server, *fakeWakingBox, func(bool)) {
	t.Helper()
	box := &fakeWakingBox{level: 50}
	s := newWakingServer(t, box)
	s.startVolumePath = filepath.Join(t.TempDir(), "start-volume")
	if err := os.WriteFile(s.startVolumePath, []byte("25"), 0o644); err != nil {
		t.Fatal(err)
	}
	s.newPlayRestoreT = &newPlayRestoreTiming{wait: 50 * time.Millisecond, poll: 5 * time.Millisecond, echo: 2 * time.Second}
	s.noteAwakeLevel(50)
	playSent := s.ensureBoxReadyForNewPlay(context.Background(), nowPlayingSnapshot{Source: "STANDBY"}, radioTarget)
	return s, box, playSent
}

// #2181, bundle of 2026-12-05 10:53: a SoundTouch 20 put its level from before
// standby (50) back BEFORE the restore, while the station still connected, and
// the restore took it for the user's and left it. With a start volume the
// restore sets the start volume over it.
func TestNewPlayWakeSetsTheStartVolumeOverTheSpeakersOwnLevel(t *testing.T) {
	t.Parallel()
	_, box, playSent := startVolumeWake(t)
	box.setLevel(50)
	playSent(true)
	waitForLevel(t, box, 25)
}

// A level a person set in the gap is still theirs, start volume or not.
func TestNewPlayWakeLeavesAPersonsLevelWithAStartVolume(t *testing.T) {
	t.Parallel()
	_, box, playSent := startVolumeWake(t)
	box.setLevel(12)
	playSent(true)
	time.Sleep(300 * time.Millisecond)
	box.mu.Lock()
	lvl := box.level
	box.mu.Unlock()
	if lvl != 12 {
		t.Fatalf("level %d, the person's 12 was overwritten", lvl)
	}
}

// A muted wake's restore to the start volume (a preset picked in the app, a
// folder key that switched the speaker on, #2425) can be followed by the level
// stored with the preset, which is neither the level the speaker woke at nor
// a person's: live on a Portable 2026-12-10, a preset's 30 replaced the start
// volume for good. In the settle window it is undone too.
func TestNewPlayWakeUndoesAPresetsOwnLevelAfterAStartVolumeRestore(t *testing.T) {
	t.Parallel()
	box := &fakeWakingBox{level: 50}
	s := newWakingServer(t, box)
	s.startVolumePath = filepath.Join(t.TempDir(), "start-volume")
	if err := os.WriteFile(s.startVolumePath, []byte("25"), 0o644); err != nil {
		t.Fatal(err)
	}
	s.newPlayRestoreT = &newPlayRestoreTiming{wait: 50 * time.Millisecond, poll: 5 * time.Millisecond,
		echo: 2 * time.Second, settle: 2 * time.Second}
	s.noteAwakeLevel(50)
	playSent := s.ensureBoxReadyForNewPlay(context.Background(), nowPlayingSnapshot{Source: "STANDBY"}, radioTarget)
	box.play(nowPlayingSnapshot{Source: "LOCAL_INTERNET_RADIO", ItemName: "Gold", Location: "new-loc", PlayStatus: "PLAY_STATE"})
	playSent(true)
	waitForLevel(t, box, 25)
	s.NoteBoxVolumeLevel(25) // the frame of the restore
	box.setLevel(30)         // the preset's own stored level
	s.NoteBoxVolumeLevel(30)
	waitForLevel(t, box, 25)
	if got := countWrites(box, 25); got != 2 {
		t.Fatalf("25 written %d times, want the restore and once more (writes %v)", got, box.levelWrites())
	}
}
