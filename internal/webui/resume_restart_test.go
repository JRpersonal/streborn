// Tests for carrying on with the music after the memory guard restarted the
// speaker (resume_restart.go): what the marker records before the restart,
// and what the agent after it does with it.

package webui

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/upnp"
)

const restartFileURL = "http://192.0.2.10:55555/content/01.mp3"

// playingFile is the speaker's now_playing for a lone concert file 37:15 into
// its hour, as in the field bundle behind this resume.
func playingFile() nowPlayingSnapshot {
	return nowPlayingSnapshot{Source: "UPNP", Location: restartFileURL, PlayStatus: "PLAY_STATE",
		Position: 2235 * time.Second, Total: time.Hour}
}

// withFileOnRecord puts the lone file on the play record, as /api/play does.
func withFileOnRecord(s *Server, box *fakeUpdateResumeBox) {
	s.play.last = &lastPlayInfo{boxURL: restartFileURL, title: "Live at the Session.mp3", mime: "audio/mpeg",
		ts: box.t.Add(-40 * time.Minute)}
}

func readMarker(t *testing.T, box *fakeUpdateResumeBox) updateResumeMarker {
	t.Helper()
	b, err := os.ReadFile(box.path)
	if err != nil {
		t.Fatalf("no marker on the NAND: %v", err)
	}
	var m updateResumeMarker
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestRestartFilePosition(t *testing.T) {
	t.Parallel()
	file := lastPlayInfo{boxURL: restartFileURL, mime: "audio/mpeg"}
	tests := []struct {
		name  string
		np    nowPlayingSnapshot
		last  lastPlayInfo
		queue bool
		want  time.Duration
	}{
		{name: "lone file in its middle", np: playingFile(), last: file, want: 2235 * time.Second},
		{name: "buffering counts as playing", np: func() nowPlayingSnapshot {
			np := playingFile()
			np.PlayStatus = "BUFFERING_STATE"
			return np
		}(), last: file, want: 2235 * time.Second},
		{name: "a folder runs", np: playingFile(), last: file, queue: true},
		{name: "a station has no length", np: nowPlayingSnapshot{Source: "UPNP", Location: restartFileURL,
			PlayStatus: "PLAY_STATE", Position: 90 * time.Second}, last: file},
		{name: "STR's own stream proxy", np: playingFile(),
			last: lastPlayInfo{boxURL: "http://127.0.0.1:8888/stream/2"}},
		{name: "the speaker plays another file", np: func() nowPlayingSnapshot {
			np := playingFile()
			np.Location = "http://192.0.2.10:55555/content/02.mp3"
			return np
		}(), last: file},
		{name: "position not past the rewind", np: func() nowPlayingSnapshot {
			np := playingFile()
			np.Position = 3 * time.Second
			return np
		}(), last: file},
		{name: "no position reported", np: func() nowPlayingSnapshot {
			np := playingFile()
			np.Position = 0
			return np
		}(), last: file},
		{name: "paused", np: func() nowPlayingSnapshot {
			np := playingFile()
			np.PlayStatus = "PAUSE_STATE"
			return np
		}(), last: file},
		{name: "native radio", np: nowPlayingSnapshot{Source: nativeRadioSource, PlayStatus: "PLAY_STATE"}, last: file},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pos, dur, ok := restartFilePosition(tt.np, tt.last, tt.queue)
			if tt.want == 0 {
				if ok {
					t.Fatalf("got a position %v of %v, want none", pos, dur)
				}
				return
			}
			if !ok || pos != tt.want || dur != time.Hour {
				t.Fatalf("got %v of %v (ok %v), want %v of 1h", pos, dur, ok, tt.want)
			}
		})
	}
}

func TestRestartSeekTarget(t *testing.T) {
	t.Parallel()
	if got := restartSeekTarget(2235); got != 2230*time.Second {
		t.Fatalf("2235 s continues at %v, want 2230 s", got)
	}
	if got := restartSeekTarget(3); got != 0 {
		t.Fatalf("3 s continues at %v, want the start", got)
	}
}

// The guard's restart of a speaker playing a lone file: the marker carries
// the position, the length and the level, and is marked as the guard's.
func TestPlanRestartResumeRecordsTheFilePosition(t *testing.T) {
	t.Parallel()
	s, box := newUpdateResumeServer(t)
	withFileOnRecord(s, box)
	box.np, box.vol = playingFile(), 30
	if !s.PlanRestartResume() {
		t.Fatal("a speaker playing a file got no marker")
	}
	m := readMarker(t, box)
	if m.Why != restartWhyMemory || m.BoxURL != restartFileURL || m.PosSec != 2235 || m.DurSec != 3600 || m.Volume != 30 {
		t.Fatalf("marker = %+v", m)
	}
}

// A station has no position: the marker brings it back the way an update
// does.
func TestPlanRestartResumeStationHasNoPosition(t *testing.T) {
	t.Parallel()
	s, box := newUpdateResumeServer(t)
	box.np = nowPlayingSnapshot{Source: "UPNP", Location: updateResumeTestURL, PlayStatus: "PLAY_STATE"}
	if !s.PlanRestartResume() {
		t.Fatal("a speaker playing a station got no marker")
	}
	if m := readMarker(t, box); m.Why != restartWhyMemory || m.PosSec != 0 || m.BoxURL != updateResumeTestURL {
		t.Fatalf("marker = %+v", m)
	}
}

func TestPlanRestartResumeWritesNothingItShouldNot(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		np    nowPlayingSnapshot
		setup func(s *Server, box *fakeUpdateResumeBox)
	}{
		{name: "not playing", np: nowPlayingSnapshot{Source: "STANDBY"}},
		{name: "Bluetooth", np: nowPlayingSnapshot{Source: "BLUETOOTH", PlayStatus: "PLAY_STATE"}},
		{name: "a file STR did not start", np: playingFile(),
			setup: func(s *Server, box *fakeUpdateResumeBox) {
				s.play.last = &lastPlayInfo{boxURL: "http://192.0.2.10:55555/content/09.mp3", ts: box.t}
			}},
		{name: "Spotify", np: nowPlayingSnapshot{Source: "UPNP", PlayStatus: "PLAY_STATE"},
			setup: func(s *Server, box *fakeUpdateResumeBox) {
				s.play.last = &lastPlayInfo{boxURL: "http://127.0.0.1:8888/spotify/stream.ogg", ts: box.t}
			}},
		{name: "nothing on record", np: playingFile(),
			setup: func(s *Server, _ *fakeUpdateResumeBox) { s.play.restore(nil, 0, time.Time{}) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s, box := newUpdateResumeServer(t)
			withFileOnRecord(s, box)
			box.np = tt.np
			if tt.setup != nil {
				tt.setup(s, box)
			}
			// A marker an earlier attempt left behind goes as well.
			if err := os.WriteFile(box.path, []byte(`{"boxURL":"x","at":"2026-12-15T14:00:00Z"}`), 0o644); err != nil {
				t.Fatal(err)
			}
			if s.PlanRestartResume() || markerExists(box) {
				t.Fatal("a marker was left for a speaker that must stay silent after the restart")
			}
		})
	}
}

// The firmware plays on until the reboot reaches it (a minute in the field
// bundle). A stop or a power-off in that minute is the listener's choice.
func TestRestartResumeCalledOffByAStopBeforeTheRestart(t *testing.T) {
	t.Parallel()
	for _, how := range []string{"explicit stop", "power-off", "restart failed"} {
		t.Run(how, func(t *testing.T) {
			t.Parallel()
			s, box := newUpdateResumeServer(t)
			withFileOnRecord(s, box)
			box.np = playingFile()
			if !s.PlanRestartResume() {
				t.Fatal("no marker")
			}
			switch how {
			case "explicit stop":
				s.NoteExplicitStop()
			case "power-off":
				s.noteStandbyStop()
			default:
				s.CancelRestartResume("the restart failed")
			}
			if markerExists(box) {
				t.Fatal("the marker survived a stop before the restart")
			}
		})
	}
	// A stop with no marker planned by this agent leaves an update's marker
	// alone.
	s, box := newUpdateResumeServer(t)
	armUpdateResume(t, s, box, time.Minute, 20)
	s.NoteExplicitStop()
	if !markerExists(box) {
		t.Fatal("a stop removed a marker this agent did not plan")
	}
}

// armRestartResume writes a memory-guard marker for the record, written ago
// before the fake clock's now, and loads it as the starting agent does.
func armRestartResume(t *testing.T, s *Server, box *fakeUpdateResumeBox, ago time.Duration, posSec int) {
	t.Helper()
	m := updateResumeMarker{BoxURL: s.play.last.boxURL, PlayTS: s.play.last.ts, Volume: 30, At: box.t.Add(-ago),
		Why: restartWhyMemory, PosSec: posSec, DurSec: 3600}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(box.path, b, 0o644); err != nil {
		t.Fatal(err)
	}
	s.loadUpdateResume()
}

func TestRestartResumeDecisionsAfterRestart(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		ago    time.Duration
		posSec int
		setup  func(s *Server, box *fakeUpdateResumeBox)
		pushes int
	}{
		{name: "fresh, speaker came back in standby", ago: 2 * time.Minute, posSec: 2235, pushes: 1},
		{name: "fresh, no position (a station)", ago: 2 * time.Minute, pushes: 1},
		{name: "stale", ago: restartResumeMaxAge + time.Minute, posSec: 2235},
		{name: "the speaker plays something else", ago: 2 * time.Minute, posSec: 2235,
			setup: func(_ *Server, box *fakeUpdateResumeBox) {
				box.np = nowPlayingSnapshot{Source: "BLUETOOTH", PlayStatus: "PLAY_STATE"}
			}},
		{name: "another file was started", ago: 2 * time.Minute, posSec: 2235,
			setup: func(s *Server, _ *fakeUpdateResumeBox) {
				s.play.record(&lastPlayInfo{boxURL: "http://192.0.2.10:55555/content/02.mp3", ts: time.Now()})
			}},
		{name: "switched off after the restart", ago: 2 * time.Minute, posSec: 2235,
			setup: func(s *Server, _ *fakeUpdateResumeBox) { s.standbyStop.noteStop() }},
		{name: "stopped in the app after the restart", ago: 2 * time.Minute, posSec: 2235,
			setup: func(s *Server, _ *fakeUpdateResumeBox) { s.NoteExplicitStop() }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s, box := newUpdateResumeServer(t)
			withFileOnRecord(s, box)
			armRestartResume(t, s, box, tt.ago, tt.posSec)
			if tt.setup != nil {
				tt.setup(s, box)
			}
			if !s.ResumeAfterUpdate() {
				t.Fatal("the marker was not loaded")
			}
			waitUpdateResume(t, s)
			if got := box.pushCount(); got != tt.pushes {
				t.Fatalf("pushes = %d, want %d", got, tt.pushes)
			}
			if markerExists(box) {
				t.Fatal("the marker must be used up whatever the decision")
			}
		})
	}
}

// The age bound is the restart's own, shorter than an update's: a marker an
// update would still use is too old after a memory restart.
func TestRestartResumeAgeBound(t *testing.T) {
	t.Parallel()
	age := restartResumeMaxAge + time.Minute
	if age >= updateResumeMaxAge {
		t.Skip("the bounds no longer differ")
	}
	now := time.Now()
	if updateResumeStaleReason(updateResumeMarker{At: now.Add(-age)}, now) != "" {
		t.Fatal("an update marker of this age must still be used")
	}
	if updateResumeStaleReason(updateResumeMarker{At: now.Add(-age), Why: restartWhyMemory}, now) == "" {
		t.Fatal("a memory-restart marker of this age must be too old")
	}
}

func TestMidFileDrop(t *testing.T) {
	t.Parallel()
	tests := []struct {
		pos, end time.Duration
		want     bool
	}{
		{pos: 2235 * time.Second, end: time.Hour, want: true},
		{pos: 2235 * time.Second, end: 0},                 // length unknown
		{pos: 10 * time.Second, end: time.Hour},           // near the start
		{pos: time.Hour - 10*time.Second, end: time.Hour}, // near the end
		{pos: 45 * time.Second, end: 90 * time.Second, want: true},
	}
	for _, tt := range tests {
		if got := midFileDrop(tt.pos, tt.end); got != tt.want {
			t.Errorf("midFileDrop(%v, %v) = %v, want %v", tt.pos, tt.end, got, tt.want)
		}
	}
}

// Field bundle, ST20, 2026-12-15: a 3 s Wi-Fi outage made the speaker drop a
// concert file at 37:15 (INVALID_SOURCE), the end watch ended, and Play
// started the concert from its beginning. The file is now handed over again
// once and continues a few seconds before where it was; the server is not
// taken for one that cannot jump.
func TestALoneFileDroppedInItsMiddleContinuesWhereItWas(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("real-time watcher test")
	}
	sc := &seekScript{length: time.Hour}
	s, box := seekWatchServer(t, sc)
	s.fileResumeTiming.seekDelay = 50 * time.Millisecond
	s.fileResumeTiming.seekRetry = 50 * time.Millisecond
	s.playStateFn = func() (bool, bool) { return false, false } // awake, idle
	// The media server answers: the repair does not wait for it.
	s.trackProbeFn = func(context.Context, string) (int, error) { return http.StatusPartialContent, nil }
	// It still makes sure the link holds, on a shorter clock.
	timing := productionResumeTiming
	timing.netStableGap = 50 * time.Millisecond
	s.resumeTiming = &timing
	logs := &syncBuf{}
	s.logger = slog.New(slog.NewTextHandler(logs, nil))
	tr := singleTrack{boxURL: restartFileURL, title: "Concert", mime: "audio/mpeg",
		meta: upnp.TrackMeta{Duration: time.Hour, Seekable: true}, dur: time.Hour}
	gen := s.setLastPlay(restartFileURL, "Concert", "", "audio/mpeg")
	var dropped atomic.Bool
	handedOver := func() int {
		box.mu.Lock()
		defer box.mu.Unlock()
		return len(box.setURIs)
	}
	// Dropped until the file is handed over again.
	s.nowPlayingTornDownFn = func() bool { return dropped.Load() && handedOver() == 0 }
	sc.jump(2235*time.Second, 0)
	s.armSingleTrackEnd(tr, gen)
	t.Cleanup(func() { s.bumpRecallGen() }) // ends the watch

	time.Sleep(600 * time.Millisecond) // a few polls: the file plays
	dropped.Store(true)
	waitForTrackEnd(t, "the file to continue", func() bool {
		return strings.Contains(logs.String(), "single track: the dropped file continues where it was")
	})
	box.mu.Lock()
	uris := append([]string(nil), box.setURIs...)
	seeks := append([]string(nil), box.seekTo...)
	box.mu.Unlock()
	if len(uris) != 1 || !strings.Contains(uris[0], "01.mp3") {
		t.Fatalf("hand-overs = %d, want the same file once", len(uris))
	}
	if len(seeks) != 1 || seeks[0] != "0:37:10.000" {
		t.Fatalf("seeks = %v, want 0:37:10 (five seconds before the drop)", seeks)
	}
	if s.seekBlocked.has(restartFileURL) {
		t.Fatal("a drop without a jump marked the server as unable to jump")
	}
	if strings.Contains(logs.String(), "ending the watch") {
		t.Fatal("the watch ended on a drop it repaired")
	}
}
