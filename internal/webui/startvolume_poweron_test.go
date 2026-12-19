package webui

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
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
	// looks and reads made before the first write
	looksBefore, readsBefore int
}

func (b *keyWokenBox) set(v int) error {
	b.mu.Lock()
	if len(b.writes) == 0 {
		b.looksBefore, b.readsBefore = b.looks, b.reads
	}
	b.level = v
	b.writes = append(b.writes, v)
	b.mu.Unlock()
	return nil
}

// setSilently moves the level the way the firmware or a key does: no write
// through STR.
func (b *keyWokenBox) setSilently(v int) {
	b.mu.Lock()
	b.level = v
	b.mu.Unlock()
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
	// A settle window of at least 4 s, as in production; the speaker counts
	// as settled after 100 ms of play once that has passed.
	s.startVolumeTiming = &startVolumeTiming{
		watchFor: 3 * time.Second, watchPoll: 2 * time.Second,
		settleMin: 4 * time.Second, settlePlaying: 100 * time.Millisecond,
		settleMax: 8 * time.Second, settlePoll: 50 * time.Millisecond,
	}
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

// A speaker that moves its level without a volume frame is caught by the one
// read when the settle window closes.
func TestStartVolumeSettleReadCatchesARestoreWithoutAFrame(t *testing.T) {
	t.Parallel()
	s, b := keyWokenServer(t, true)
	s.startVolumeTiming.settleMin = 200 * time.Millisecond
	s.RunDeferredResume()
	waitWrites(t, b, []int{5}, time.Second)
	b.setSilently(30)
	waitWrites(t, b, []int{5, 5}, 2*time.Second)
}

// A volume key the key trace names, pressed after the write, is the user's:
// no later level is undone, not even a jump to the level the speaker woke at,
// and not by the read when the window closes.
func TestStartVolumeDoesNotFightAVolumeKeyAfterTheWrite(t *testing.T) {
	t.Parallel()
	s, b := keyWokenServer(t, true)
	s.startVolumeTiming.settleMin = 100 * time.Millisecond
	s.RunDeferredResume()
	waitWrites(t, b, []int{5}, time.Second)
	s.NoteBoxVolumeLevel(5)
	s.NoteBoxVolumeKey("VOLUME_UP", false, true, time.Time{})
	b.setSilently(6)
	s.NoteBoxVolumeLevel(6)
	b.setSilently(30)
	s.NoteBoxVolumeLevel(30)
	time.Sleep(400 * time.Millisecond) // past the window and its closing read
	if w, _, _ := b.snapshot(); !slices.Equal(w, []int{5}) {
		t.Fatalf("level writes %v, the user's level must be left alone", w)
	}
}

// keyWokenEdge is the live retest that lost the start volume: level 5 before
// standby, start volume 3, the preset key's station on the box ws edge.
func keyWokenEdge(t *testing.T) (*Server, *keyWokenBox) {
	t.Helper()
	s, b := keyWokenServer(t, true)
	if err := os.WriteFile(s.startVolumePath, []byte("3"), 0o644); err != nil {
		t.Fatal(err)
	}
	b.setSilently(5)
	s.NoteBoxVolumeLevel(5) // the level the speaker last reported
	s.NoteBoxSourceChanged("STANDBY", "LOCAL_INTERNET_RADIO")
	waitWrites(t, b, []int{3}, time.Second)
	s.NoteBoxVolumeLevel(3) // the frame of the write
	return s, b
}

// Live 2026-12-10, Portable: start volume 3 written 188 ms after the edge,
// then the speaker put the level stored with preset 2 (30) over it about two
// seconds after the key and stayed there, because the watch only knew the
// level it woke at (5). Any level in the settle window that is neither STR's
// own nor a person's seen change is the speaker's.
func TestStartVolumeSurvivesThePresetKeysOwnLevel(t *testing.T) {
	t.Parallel()
	s, b := keyWokenEdge(t)
	time.Sleep(1800 * time.Millisecond) // the preset's level came at about +1.8 s
	b.setSilently(30)
	s.NoteBoxVolumeLevel(30)
	waitWrites(t, b, []int{3, 3}, time.Second)
}

// The same sequence with the app's slider at +2 s: a change through STR's own
// volume API is a person's, and the speaker keeps it.
func TestStartVolumeLeavesALevelSetThroughTheAPIInTheWindow(t *testing.T) {
	t.Parallel()
	s, b := keyWokenEdge(t)
	time.Sleep(2 * time.Second)
	r := httptest.NewRequest(http.MethodPut, "/api/box/volume", strings.NewReader(`{"value":12}`))
	r.RemoteAddr = "192.168.1.20:5555"
	w := httptest.NewRecorder()
	s.handleBoxVolume(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("volume PUT: %d %s", w.Code, w.Body.String())
	}
	s.NoteBoxVolumeLevel(12)
	// And the speaker's own level after it is no reason to fight either.
	b.setSilently(30)
	s.NoteBoxVolumeLevel(30)
	time.Sleep(300 * time.Millisecond)
	if wr, _, _ := b.snapshot(); !slices.Equal(wr, []int{3, 12}) {
		t.Fatalf("level writes %v, want the start volume and the slider's 12 only", wr)
	}
}

// After the settle window a level change STR cannot see the cause of is a
// person's again (a remote's volume key on a speaker without a key trace).
func TestStartVolumeLeavesALevelChangeAfterTheWindow(t *testing.T) {
	t.Parallel()
	s, b := keyWokenServer(t, true)
	s.startVolumeTiming.settleMin = 100 * time.Millisecond
	s.RunDeferredResume()
	waitWrites(t, b, []int{5}, time.Second)
	s.NoteBoxVolumeLevel(5)
	if !waitForStartVol(func() bool {
		s.newPlayLevel.mu.Lock()
		defer s.newPlayLevel.mu.Unlock()
		return s.newPlayLevel.echoSettleUntil.IsZero()
	}, 2*time.Second) {
		t.Fatal("the settle window never closed")
	}
	b.setSilently(7)
	s.NoteBoxVolumeLevel(7)
	time.Sleep(100 * time.Millisecond)
	if w, _, _ := b.snapshot(); !slices.Equal(w, []int{5}) {
		t.Fatalf("level writes %v, a change after the window must stay", w)
	}
}

// The re-asserts are bounded: a speaker that keeps raising its level wins
// after three.
func TestStartVolumeReassertsAtMostThreeTimes(t *testing.T) {
	t.Parallel()
	s, b := keyWokenEdge(t)
	for range 5 {
		b.setSilently(30)
		s.NoteBoxVolumeLevel(30)
		time.Sleep(50 * time.Millisecond)
		s.NoteBoxVolumeLevel(3)
	}
	time.Sleep(100 * time.Millisecond)
	if w, _, _ := b.snapshot(); !slices.Equal(w, []int{3, 3, 3, 3}) {
		t.Fatalf("level writes %v, want the start volume and three re-asserts", w)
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

// Live retest 2026-12-10, Portable: the box ws edge STANDBY -> station came
// 1.3 s before the syslog power event and 2.1 s before the write, which only
// the later power-on report started. The edge alone writes it now, and the
// later report does not write it again.
func TestStartVolumeWrittenOnTheBoxWsEdgeAlone(t *testing.T) {
	t.Parallel()
	s, b := keyWokenServer(t, true)
	s.NoteBoxVolumeLevel(30) // the level the speaker last reported
	start := time.Now()
	s.NoteBoxSourceChanged("STANDBY", "LOCAL_INTERNET_RADIO")
	waitWrites(t, b, []int{5}, time.Second)
	// Nothing on this path waits or reads the speaker (checked below); the
	// bound only leaves room for a loaded test machine.
	if took := time.Since(start); took > 300*time.Millisecond {
		t.Fatalf("start volume written %v after the box ws edge, want at once", took)
	}
	b.mu.Lock()
	looks, reads := b.looksBefore, b.readsBefore
	b.mu.Unlock()
	if looks != 0 || reads != 0 {
		t.Fatalf("the edge write read the speaker first (play state %d, level %d), want it straight away", looks, reads)
	}
	// The power-on report of the same wake, from gabbo or the syslog.
	s.RunDeferredResume()
	s.startVolumeMu.Lock()
	watching := s.startVolumeWatching
	s.startVolumeMu.Unlock()
	if watching {
		t.Fatal("the power-on report started a watch for a start level already set")
	}
	if w, _, _ := b.snapshot(); !slices.Equal(w, []int{5}) {
		t.Fatalf("level writes %v, want the start level once", w)
	}
	// The echo watch is armed from the level the frame reported.
	s.NoteBoxVolumeLevel(5)
	_ = b.set(30)
	s.NoteBoxVolumeLevel(30)
	waitWrites(t, b, []int{5, 30, 5}, time.Second)
}

// The same edge onto STR's own source can be a sleeping speaker answering
// STR's transport commands (phantomwake.go), and Bluetooth may stay silent:
// those are left to the power-on watch, which asks the speaker first.
func TestStartVolumeBoxWsEdgeLeavesUncertainSourcesToTheWatch(t *testing.T) {
	t.Parallel()
	for _, src := range []string{"UPNP", "BLUETOOTH", "INVALID_SOURCE"} {
		s, b := keyWokenServer(t, false)
		s.NoteBoxSourceChanged("STANDBY", src)
		if s.startVolumeClaimed() {
			t.Fatalf("%s: the edge took the start level", src)
		}
		if w, _, _ := b.snapshot(); len(w) != 0 {
			t.Fatalf("%s: level writes %v on the edge, want none", src, w)
		}
	}
}

// The wakes that set their own level keep the box ws edge away too.
func TestStartVolumeBoxWsEdgeLeavesOwnWakesAlone(t *testing.T) {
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
		s, b := keyWokenServer(t, true)
		mark(s)
		s.NoteBoxSourceChanged("STANDBY", "LOCAL_INTERNET_RADIO")
		if s.startVolumeClaimed() {
			t.Fatalf("%s: the edge took the start level", name)
		}
		if w, _, _ := b.snapshot(); len(w) != 0 {
			t.Fatalf("%s: level writes %v, want none", name, w)
		}
	}
}

// Off, on, off and on again: each power-on gets its start level on its edge.
func TestStartVolumeBoxWsEdgeOncePerPowerOn(t *testing.T) {
	t.Parallel()
	s, b := keyWokenServer(t, true)
	s.NoteBoxSourceChanged("STANDBY", "LOCAL_INTERNET_RADIO")
	waitWrites(t, b, []int{5}, time.Second)
	s.NoteBoxSourceChanged("LOCAL_INTERNET_RADIO", "TUNEIN")  // a source change while on
	s.NoteBoxSourceChanged("STANDBY", "LOCAL_INTERNET_RADIO") // a repeated frame of the same wake
	s.NoteBoxSourceChanged("LOCAL_INTERNET_RADIO", "STANDBY")
	_ = b.set(30)
	s.NoteBoxSourceChanged("STANDBY", "LOCAL_INTERNET_RADIO")
	waitWrites(t, b, []int{5, 30, 5}, time.Second)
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

// #2591, CineMate 120: the television switches the console on into its own
// input (STANDBY -> LOCAL), and every such power-on was set to the start
// volume, with a TV-remote change put back for ten seconds after it. A
// console woken into LOCAL or PRODUCT keeps the level the TV gave it: no
// write on the edge, none from the later power-on report, and a level change
// after it is left alone.
func TestStartVolumeLeavesAConsoleWokenByTheTelevision(t *testing.T) {
	t.Parallel()
	for _, src := range []string{"LOCAL", "PRODUCT"} {
		s, b := keyWokenServer(t, true)
		s.NoteBoxVolumeLevel(32)
		s.NoteBoxSourceChanged("STANDBY", src)
		s.RunDeferredResume() // the power-on report of the same wake
		b.setSilently(28)     // the TV remote, invisible to STR
		s.NoteBoxVolumeLevel(28)
		time.Sleep(300 * time.Millisecond)
		if w, _, _ := b.snapshot(); len(w) != 0 {
			t.Fatalf("%s: level writes %v, want none", src, w)
		}
		if s.startVolumeClaimed() {
			t.Fatalf("%s: the TV power-on took the start level", src)
		}
		s.startVolumeMu.Lock()
		watching := s.startVolumeWatching
		s.startVolumeMu.Unlock()
		if watching {
			t.Fatalf("%s: a power-on watch runs for a TV power-on", src)
		}
	}
}

// #2591, CineMate 120 asleep: STR wrote its presets back and the firmware
// answered with STANDBY -> LOCAL_INTERNET_RADIO. The start level went into
// the sleeping console (the phantom-wake check found it never left standby),
// and the next TV power-on came up at 20 instead of the 7 set with the TV.
// An edge right after STR's own preset write writes nothing; the power-on
// watch, which asks the speaker first, still covers a real power-on.
func TestStartVolumeEdgeLeavesTheAnswerToAnOwnPresetWrite(t *testing.T) {
	t.Parallel()
	s, b := keyWokenServer(t, false)
	s.ownPresetWriteFn = func() bool { return true }
	var logs strings.Builder
	var mu sync.Mutex
	s.logger = slog.New(slog.NewTextHandler(lockedWriter{&mu, &logs}, nil))
	s.NoteBoxSourceChanged("STANDBY", "LOCAL_INTERNET_RADIO")
	time.Sleep(100 * time.Millisecond)
	if w, _, _ := b.snapshot(); len(w) != 0 {
		t.Fatalf("level writes %v on the answer to STR's own preset write, want none", w)
	}
	if s.startVolumeClaimed() {
		t.Fatal("the own write's answer took this power-on's start level")
	}
	mu.Lock()
	defer mu.Unlock()
	if !strings.Contains(logs.String(), "answers STR's own preset write") {
		t.Fatalf("the skip is not logged:\n%s", logs.String())
	}
}

type lockedWriter struct {
	mu *sync.Mutex
	b  *strings.Builder
}

func (w lockedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.b.Write(p)
}

// Without the box ws edge (the socket between its recycles), the power-on
// watch asks the speaker once before writing: a console on its TV input is
// left alone, STR's own source still gets its start level.
func TestStartVolumeWatchAsksBeforeWritingWithoutAnEdge(t *testing.T) {
	t.Parallel()
	s, b := keyWokenServer(t, true)
	s.boxNowReadFn = scriptNowPlaying("LOCAL", "PLAY_STATE", "")
	s.RunDeferredResume()
	if !waitForStartVol(func() bool {
		s.startVolumeMu.Lock()
		defer s.startVolumeMu.Unlock()
		return !s.startVolumeWatching
	}, 2*time.Second) {
		t.Fatal("the watch did not end")
	}
	if w, _, _ := b.snapshot(); len(w) != 0 {
		t.Fatalf("level writes %v on a console woken into LOCAL, want none", w)
	}

	s, b = keyWokenServer(t, true)
	s.boxNowReadFn = scriptNowPlaying("LOCAL_INTERNET_RADIO", "PLAY_STATE", "")
	s.RunDeferredResume()
	waitWrites(t, b, []int{5}, time.Second)
}

// The television's power-on does not use up the next one: switched off and
// on again with a preset key, the speaker gets its start level as before.
func TestStartVolumeAfterATelevisionPowerOnStillSetsTheNextOne(t *testing.T) {
	t.Parallel()
	s, b := keyWokenServer(t, true)
	s.NoteBoxSourceChanged("STANDBY", "LOCAL")
	s.NoteBoxSourceChanged("LOCAL", "STANDBY")
	s.NoteBoxSourceChanged("STANDBY", "LOCAL_INTERNET_RADIO")
	waitWrites(t, b, []int{5}, time.Second)
}
