package spotify

// pausekeep_test.go replays the 2026-12-04 Portable case (pausekeep.go): a
// Spotify preset paused from STR at about 27 s into the song came back at
// about 66 s. The fake engine below answers the local API the way go-librespot
// did there; the drain is the real one.

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const pauseKeepTestURI = "spotify:track:pausekeeptest"

// pauseKeepEngine is a fake go-librespot API. hangPause makes /player/pause
// wait until the caller gives up, the "context deadline exceeded" of the field.
type pauseKeepEngine struct {
	hangPause atomic.Bool
	release   chan struct{}
	pauses    atomic.Int32
	resumes   atomic.Int32
	posMs     atomic.Int64
	// song is the track /status names; empty: pauseKeepTestURI.
	song atomic.Value

	mu    sync.Mutex
	seeks []int64
}

func (e *pauseKeepEngine) uri() string {
	if u, _ := e.song.Load().(string); u != "" {
		return u
	}
	return pauseKeepTestURI
}

func (e *pauseKeepEngine) handler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/status":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"track": map[string]any{"uri": e.uri(), "position": e.posMs.Load()},
			})
		case "/player/pause":
			e.pauses.Add(1)
			if e.hangPause.Load() {
				select {
				case <-r.Context().Done():
				case <-e.release:
				}
				return
			}
			w.WriteHeader(http.StatusNoContent)
		case "/player/seek":
			var body struct {
				Position int64 `json:"position"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			e.mu.Lock()
			e.seeks = append(e.seeks, body.Position)
			e.mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		case "/player/resume":
			e.resumes.Add(1)
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}
}

func (e *pauseKeepEngine) seekList() []int64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]int64(nil), e.seeks...)
}

// pauseKeepHarness is a manager on the fake engine with a real drain, a box
// attached and short deadlines. The drain forwards every page at once and
// does not pace, so the tests read what the box got straight off the sink.
func pauseKeepHarness(t *testing.T) (*Manager, *oggDrain, *pauseKeepEngine, *fakeSink) {
	t.Helper()
	eng := &pauseKeepEngine{release: make(chan struct{})}
	ts := httptest.NewServer(eng.handler())
	t.Cleanup(ts.Close)
	// Runs before ts.Close (cleanups run last-in first-out): a pause still
	// hanging in the fake engine must not hold the server's shutdown up.
	t.Cleanup(func() { close(eng.release) })
	m := newTestManagerAt(t, ts.URL)
	m.pauseKeepTimes = &pauseKeepTiming{
		status: 500 * time.Millisecond, pause: 150 * time.Millisecond, command: 500 * time.Millisecond,
		firstAudio: 2 * time.Second, gate: 5 * time.Second, hold: time.Minute,
	}
	m.SetOnActivate(func(context.Context) { t.Error("the speaker was re-pointed at the stream behind the resume's back") })
	chain := newTestChain(t, 1<<40, nil)
	holdSeams(chain)
	d := m.newOggDrain(1, 0, chain)
	fakeDrainClock(d)
	fs := &fakeSink{}
	m.mu.Lock()
	m.sink = fs
	m.mu.Unlock()
	return m, d, eng, fs
}

// songPages is one song's header pages and its audio pages placed so the first
// audio page sits at about atSec into the song.
func songPages(atSec float64) (hdr, audio [][]byte) {
	track := synthVorbisTrack(7, 400, false)
	return track[:3], shiftGranules(track[3:], int64(atSec*vorbisRate))
}

// playThrough has the box receive the song's header and audio up to about
// deliveredSec, then sets the attachment's measured lag, as on the Portable
// (13 s in flight).
func playThrough(t *testing.T, m *Manager, d *oggDrain, deliveredSec, lagSec float64) {
	t.Helper()
	hdr, audio := songPages(deliveredSec - 1.5)
	feed(d, hdr)
	for _, p := range audio {
		feed(d, [][]byte{p})
		if granDuration(pageGranule(p)) >= time.Duration(deliveredSec*float64(time.Second)) {
			break
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.lagRebase = false
	m.lagBaseAt = time.Now().Add(-20 * time.Second)
	m.lagBaseSeq = 1
	m.lastLag = boxLagMeasurement{At: time.Now(), Reason: boxLagReasonSettled,
		DeliveredSec: 25, BoxRelSec: 25 - lagSec, DiffSec: lagSec}
	m.lastLagSeq = 2
	if got := granDuration(m.deliveredTrackGran).Seconds(); got < deliveredSec-0.5 || got > deliveredSec+0.5 {
		t.Fatalf("delivered %.1f s of the song, want about %.1f", got, deliveredSec)
	}
}

func detach(m *Manager) {
	m.mu.Lock()
	m.sink = nil
	m.mu.Unlock()
}

func attach(m *Manager, s *fakeSink) {
	m.mu.Lock()
	m.sink = s
	m.mu.Unlock()
}

// firstAudioSec is the song position of the first audio page in what a box
// received, -1 when it received none.
func firstAudioSec(t *testing.T, b []byte) float64 {
	t.Helper()
	for len(b) >= 27 {
		n := int(b[26])
		size := 27 + n
		for _, l := range b[27 : 27+n] {
			size += int(l)
		}
		if g := pageGranule(b); g > 0 {
			return granDuration(g).Seconds()
		}
		b = b[size:]
	}
	return -1
}

// The field: the engine's pause timed out, and with no speaker on the stream
// the engine ran on through the song. A pause the engine does not take now
// holds the drain, so the engine cannot run on past what the pipe holds.
func TestAPauseTheEngineDoesNotTakeHoldsItsStream(t *testing.T) {
	m, d, eng, _ := pauseKeepHarness(t)
	playThrough(t, m, d, 38, 13)
	eng.hangPause.Store(true)

	m.PauseForUser(context.Background())
	if got := eng.pauses.Load(); got != 2 {
		t.Fatalf("pause attempts = %d, want 2 (one retry)", got)
	}
	detach(m)
	m.SpeakerPaused(time.Now())

	// What the engine goes on writing to the pipe after the speaker let go.
	_, stale := songPages(38)
	var read atomic.Int32
	done := make(chan struct{})
	go func() {
		defer close(done)
		for _, p := range stale[:20] {
			d.page(context.Background(), append([]byte(nil), p...))
			read.Add(1)
		}
	}()
	time.Sleep(400 * time.Millisecond)
	if n := read.Load(); n > 0 {
		t.Fatalf("the drain read %d pages of the song with no speaker after a pause the engine did not take", n)
	}

	// The resume releases the hold.
	eng.hangPause.Store(false)
	if !m.ResumeForUser(context.Background()) {
		t.Fatal("the resume did not find the pause from STR")
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("the drain stayed held after the resume")
	}
}

// The other half of the field timeout: the drain's own pause for want of a
// speaker went out from inside the drain loop, so nothing read the pipe the
// engine's pause was waiting on. It goes out in the background now.
func TestTheDrainKeepsReadingWhileTheEnginesPauseIsOnItsWay(t *testing.T) {
	m, d, eng, _ := pauseKeepHarness(t)
	playThrough(t, m, d, 10, 5)
	eng.hangPause.Store(true)
	detach(m)
	m.mu.Lock()
	m.engineHotUntil = time.Time{}
	m.mu.Unlock()
	_, more := songPages(10)
	start := time.Now()
	feed(d, more[:40])
	if took := time.Since(start); took > time.Second {
		t.Fatalf("the drain stopped reading for %v while the engine's pause was on its way", took)
	}
	deadline := time.Now().Add(2 * time.Second)
	for eng.pauses.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if eng.pauses.Load() == 0 {
		t.Fatal("the drain never asked the engine to pause with no speaker attached")
	}
}

// Pause at 38 s delivered with 13 s in flight: the room heard about 25 s, and
// the speaker played on from its buffer for two more seconds before it took
// the pause. The engine itself stood at 52 s. The resume must go back to
// where the room stopped, not carry on from the engine's 52 s.
func TestResumeGoesBackToWhereTheRoomStoppedHearing(t *testing.T) {
	m, d, eng, _ := pauseKeepHarness(t)
	playThrough(t, m, d, 38, 13)
	eng.posMs.Store(52_200)

	m.PauseForUser(context.Background())
	m.mu.Lock()
	at := m.pauseMark.at
	m.mu.Unlock()
	m.SpeakerPaused(at.Add(2 * time.Second))
	detach(m)

	heard := 25.0 + 2.0
	resumed := make(chan bool, 1)
	go func() { resumed <- m.ResumeForUser(context.Background()) }()
	seek := waitSeek(t, eng)
	got := float64(seek) / 1000
	if got > heard || heard-got > 3 {
		t.Fatalf("the engine was sent to %.1f s, want within 3 s before %.1f s (where the room stopped)", got, heard)
	}

	// The engine serves the song from the jump.
	_, after := songPages(got)
	feed(d, after[:10])
	if !<-resumed {
		t.Fatal("the resume did not find the pause from STR")
	}
	box := &fakeSink{}
	attach(m, box)
	feed(d, after[10:12])
	if first := firstAudioSec(t, box.buf.Bytes()); first < got-0.5 || first > got+1 {
		t.Fatalf("the speaker's first audio after the resume is at %.1f s of the song, want %.1f s", first, got)
	}
}

// One attach, and the audio is already there: the engine's audio from the
// jump on is collected until the speaker takes the stream, what the pipe
// still held from before the jump is dropped, and nothing re-points the
// speaker on its own.
func TestResumeHandsTheSpeakerTheAudioFromTheJumpOnly(t *testing.T) {
	m, d, eng, _ := pauseKeepHarness(t)
	rec := &recHandler{}
	m.logger = slog.New(rec)
	playThrough(t, m, d, 38, 13)
	eng.posMs.Store(52_200)
	m.PauseForUser(context.Background())
	m.SpeakerPaused(time.Now())
	detach(m)

	resumed := make(chan bool, 1)
	go func() { resumed <- m.ResumeForUser(context.Background()) }()
	seek := float64(waitSeek(t, eng)) / 1000

	// The pipe's leftovers from before the jump, then the song from the jump.
	_, stale := songPages(38.5)
	feed(d, stale[:8])
	_, after := songPages(seek)
	feed(d, after[:6])
	if !<-resumed {
		t.Fatal("the resume did not find the pause from STR")
	}
	if got := eng.resumes.Load(); got != 1 {
		t.Fatalf("engine resumes = %d, want 1", got)
	}

	box := &fakeSink{}
	m.mu.Lock()
	m.sinkHeaders = m.headerPages // ServeOgg sends them ahead of the live pages
	m.mu.Unlock()
	attach(m, box)
	feed(d, after[6:7])
	got := box.buf.Bytes()
	want := bytes.Join(after[:7], nil)
	if !bytes.Equal(got, want) {
		t.Fatalf("the speaker got %d bytes, want exactly the %d bytes from the jump on (first audio at %.1f s)",
			len(got), len(want), firstAudioSec(t, got))
	}
	m.mu.Lock()
	gate := m.resumeGate
	m.mu.Unlock()
	if gate != nil {
		t.Error("the resume gate stayed open after the speaker attached")
	}
	// The jump happened before the speaker attached: read as a seek inside the
	// attachment it would re-point the speaker that has just taken the stream.
	if r := rec.withMsg("seek inside the track"); len(r) > 0 {
		t.Errorf("the resume's jump was taken for a seek inside the attachment: %q", r[0].Message)
	}
}

// Back pressed during the pause restarted the song (the engine stands at 0,
// paused), or the Spotify app moved it: the resume plays from there and does
// not send the song back to where the pause left it. Both the exact 0 of a
// restart and a move forward count.
func TestResumeKeepsAMoveMadeDuringThePause(t *testing.T) {
	for _, movedTo := range []int64{0, 120_000} {
		m, d, eng, _ := pauseKeepHarness(t)
		playThrough(t, m, d, 38, 13)
		eng.posMs.Store(40_000)
		m.PauseForUser(context.Background())
		m.SpeakerPaused(time.Now())
		detach(m)
		eng.posMs.Store(movedTo)
		if !m.ResumeForUser(context.Background()) {
			t.Fatal("the resume did not find the pause from STR")
		}
		if s := eng.seekList(); len(s) != 0 {
			t.Fatalf("moved to %d ms during the pause, the resume still sent the engine to %d ms", movedTo, s[0])
		}
		if eng.resumes.Load() != 1 {
			t.Fatalf("engine resumes = %d, want 1", eng.resumes.Load())
		}
	}
}

// No pause from STR on record (the Spotify app or the speaker's own key
// paused): the resume is not this path's.
func TestResumeWithoutAPauseFromSTRIsNotHandled(t *testing.T) {
	m, _, eng, _ := pauseKeepHarness(t)
	if m.ResumeForUser(context.Background()) {
		t.Fatal("a resume with no pause from STR on record was handled")
	}
	if eng.resumes.Load() != 0 || len(eng.seekList()) != 0 {
		t.Fatal("the engine was driven for a pause STR never made")
	}
}

// A preset recalled after the pause is something else playing: the place is
// not resumed into it.
func TestANewPlayDropsThePlaceThePauseKept(t *testing.T) {
	m, d, _, _ := pauseKeepHarness(t)
	playThrough(t, m, d, 38, 13)
	m.PauseForUser(context.Background())
	m.SetRecalling()
	if m.ResumeForUser(context.Background()) {
		t.Fatal("the place kept by the pause survived a preset recall")
	}
}

func waitSeek(t *testing.T, eng *pauseKeepEngine) int64 {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if s := eng.seekList(); len(s) > 0 {
			return s[0]
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("the resume never sent the engine back to where the room stopped")
	return 0
}

// STR's pause and resume right after a song began, while its start is kept for a
// speaker that fetches again (skipstart.go): the resumed speaker goes on where
// the room was and does not get the song's start in front of that.
func TestAPauseRightAfterTheStartResumesWithoutTheStart(t *testing.T) {
	m, d, eng, _ := pauseKeepHarness(t)
	playThrough(t, m, d, 2, 0.5)
	if !d.start.active {
		t.Fatal("no kept start, the test proves nothing")
	}
	eng.posMs.Store(2_000)
	m.PauseForUser(context.Background())
	m.mu.Lock()
	at := m.pauseMark.at
	m.mu.Unlock()
	m.SpeakerPaused(at)
	detach(m)
	resumed := make(chan bool, 1)
	go func() { resumed <- m.ResumeForUser(context.Background()) }()
	got := float64(waitSeek(t, eng)) / 1000
	_, after := songPages(got)
	feed(d, after[:10])
	if !<-resumed {
		t.Fatal("the resume did not find the pause from STR")
	}
	box := &fakeSink{}
	m.mu.Lock()
	m.attachSinkLocked(box, time.Now())
	m.mu.Unlock()
	feed(d, after[10:12])
	if first := firstAudioSec(t, box.buf.Bytes()); first < got-0.1 || first > got+1 {
		t.Fatalf("the speaker's first audio after the resume is at %.1f s of the song, want %.1f s", first, got)
	}
}
