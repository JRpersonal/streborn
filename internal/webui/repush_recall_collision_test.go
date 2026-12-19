package webui

import (
	"log/slog"
	"strings"
	"testing"
	"time"
)

// The auto-re-push (box-dropped-the-stream recovery) and a recall's own verify
// used to push at the same time. A Wave diagnostic showed the result: switching
// preset tore down the previous stream, the disconnect armed the re-push, and
// four stream starts plus two re-pushes landed inside 1.7 s, 680 ms apart
// despite the 2 s backoff, because each push tore down the other's stream.

// TestUserPlayedRecently_OwnsRetryAfterAPress: right after a preset press or an
// app play, the recall owns the retry and the re-push must stand down.
func TestUserPlayedRecently_OwnsRetryAfterAPress(t *testing.T) {
	t.Parallel()
	s := &Server{}
	if s.userPlayedRecently() {
		t.Fatal("no play recorded yet, want false")
	}

	s.NoteUserPlay()
	if !s.userPlayedRecently() {
		t.Fatal("a play the user just started must own the retry")
	}
}

// TestUserPlayedRecently_ExpiresSoTheDropRecoveryResumes: once the recall's
// verify has run its course, an ordinary mid-playback dropout must be resumed
// by the re-push again.
func TestUserPlayedRecently_ExpiresSoTheDropRecoveryResumes(t *testing.T) {
	t.Parallel()
	s := &Server{}
	s.standbyStop.mu.Lock()
	s.standbyStop.lastUserPlayStart = time.Now().Add(-(recallOwnsRetryWindow + time.Second))
	s.standbyStop.mu.Unlock()

	if s.userPlayedRecently() {
		t.Fatal("past the window the drop recovery must take over again")
	}
}

// TestRecallWindowOutlivesTheVerifyStorm pins the window against the two things
// it has to span: the wrong-state re-push and the first verify ticks. If the
// verify's early pushes fell outside it, the collision this guard exists for
// would come straight back.
func TestRecallWindowOutlivesTheVerifyStorm(t *testing.T) {
	t.Parallel()
	// cmd/agent: the wrong-state re-push fires at 1.5 s and the verify ticks
	// every 5 s. Two ticks plus the fast re-push must fit inside the window.
	const fastRePush = 1500 * time.Millisecond
	const twoVerifyTicks = 10 * time.Second
	if recallOwnsRetryWindow < fastRePush+time.Second {
		t.Fatalf("window %v must outlast the wrong-state re-push at %v", recallOwnsRetryWindow, fastRePush)
	}
	if recallOwnsRetryWindow < twoVerifyTicks {
		t.Fatalf("window %v must span the verify's first two ticks (%v)", recallOwnsRetryWindow, twoVerifyTicks)
	}
}

// TestMaybeRePushRearmsAfterRecallOwnsRetryWindow reproduces the orphaned-drop
// field signature: a stream drop ~6s after a user play fell into the recall's
// ownership window, the verify had already exited on its first success, and
// maybeRePush returned permanently - the box sat silent with a clean log. The
// re-push must wait out the window and then resume.
func TestMaybeRePushRearmsAfterRecallOwnsRetryWindow(t *testing.T) {
	t.Parallel()
	s, rec := newPlayTestServer(t)
	s.playStateFn = func() (bool, bool) { return false, false } // box on, idle
	s.setLastPlay("http://127.0.0.1:8888/stream/6", "Antenne", "", "")
	s.standbyStop.mu.Lock()
	// The drop lands inside the recall's window: after the re-push's own 2 s
	// backoff there is still half a second of ownership to wait out. (The
	// field case was 6 s into the recall; the shape is the same, the wait
	// shorter.)
	s.standbyStop.lastUserPlayStart = time.Now().Add(-(recallOwnsRetryWindow - 2500*time.Millisecond))
	s.standbyStop.mu.Unlock()

	done := make(chan struct{})
	go func() { s.maybeRePush(); close(done) }()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("maybeRePush did not return")
	}
	if !rec.has("SetAVTransportURI") {
		t.Fatalf("an orphaned drop must be re-pushed once the ownership window ends, got %v", rec.list())
	}
}

// TestMaybeRePushHonorsStopDuringOwnershipWait: a deliberate stop that arrives
// WHILE maybeRePush waits out the ownership window must hold - compared via
// absolute stamps, so it cannot expire out of the rolling 6s window during the
// wait.
func TestMaybeRePushHonorsStopDuringOwnershipWait(t *testing.T) {
	t.Parallel()
	s, rec := newPlayTestServer(t)
	s.playStateFn = func() (bool, bool) { return false, false }
	s.setLastPlay("http://127.0.0.1:8888/stream/2", "NDR", "", "")
	s.standbyStop.mu.Lock()
	// As above: the ownership wait runs from ~2 s (after the backoff) to
	// ~3.5 s, and the stop lands in the middle of it.
	s.standbyStop.lastUserPlayStart = time.Now().Add(-(recallOwnsRetryWindow - 2500*time.Millisecond))
	s.standbyStop.mu.Unlock()
	stopTimer := time.AfterFunc(2700*time.Millisecond, s.NoteUserStop)
	defer stopTimer.Stop()

	done := make(chan struct{})
	go func() { s.maybeRePush(); close(done) }()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("maybeRePush did not return")
	}
	if rec.has("SetAVTransportURI") {
		t.Fatalf("a stop during the ownership wait must hold, got %v", rec.list())
	}
}

// TestStreamDropCoalescingSurvivesNewPlay pins the drop-coalescing latch to the
// Server, not the per-play struct: setLastPlay replaces the lastPlayInfo struct
// on every fresh play, and a per-play latch let a drop of the NEW stream spawn
// a second concurrent re-pusher while the first was still alive - the box got
// double SetURI+Play (two audible re-buffers), and the first goroutine's
// deferred release then cleared the latch the second one owned.
func TestStreamDropCoalescingSurvivesNewPlay(t *testing.T) {
	t.Parallel()
	s, rec := newPlayTestServer(t)
	s.playStateFn = func() (bool, bool) { return false, false } // box on, idle
	s.setLastPlay("http://127.0.0.1:8888/stream/6", "First", "", "")

	s.HandleStreamDisconnect(nil) // arms the latch, spawns re-pusher #1 (2s backoff)
	s.setLastPlay("http://127.0.0.1:8888/stream/2", "Second", "", "")
	s.HandleStreamDisconnect(nil) // drop of the NEW stream must coalesce, not stack

	// #1 wakes after its backoff and re-pushes exactly once.
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) && !rec.has("SetAVTransportURI") {
		time.Sleep(50 * time.Millisecond)
	}
	time.Sleep(500 * time.Millisecond) // let a mistaken second pusher surface
	pushes := 0
	for _, a := range rec.list() {
		if a == "SetAVTransportURI" {
			pushes++
		}
	}
	if pushes != 1 {
		t.Fatalf("one drop episode must produce exactly one re-push, got %d (%v)", pushes, rec.list())
	}
	// The deferred release must free the SERVER latch even though lastPlay was
	// swapped mid-run, so a later genuine drop can re-arm.
	s.play.mu.Lock()
	latched := s.play.rePushInFlight
	s.play.mu.Unlock()
	if latched {
		t.Fatal("the coalescing latch must be released after the re-pusher exits")
	}
}

// TestMaybeRePushStandsDownForARemoteSkipDuringOwnershipWait: the drop that
// armed the re-push was the previous play being torn down by a Spotify key
// press. While it waited out the key's ownership window, a remote Next came in
// and put the speaker into its INVALID_SOURCE flap, which looks like an idle
// speaker. The skip re-attaches the speaker itself; a re-push on top recalled
// the key mid-skip and stretched the skip to 27 s (v1.20.1 release test).
func TestMaybeRePushStandsDownForARemoteSkipDuringOwnershipWait(t *testing.T) {
	t.Parallel()
	s, rec := newPlayTestServer(t)
	logs := &syncBuf{}
	s.logger = slog.New(slog.NewTextHandler(logs, nil))
	s.playStateFn = func() (bool, bool) { return false, false } // the skip's flap: on, idle
	s.setLastPlay("http://127.0.0.1:8888/spotify/stream-4.ogg", "Nickelback Radio", "", "")
	s.standbyStop.mu.Lock()
	s.standbyStop.lastUserPlayStart = time.Now().Add(-(recallOwnsRetryWindow - 2500*time.Millisecond))
	s.standbyStop.mu.Unlock()
	skipTimer := time.AfterFunc(2700*time.Millisecond, func() {
		s.skipRepushMu.Lock()
		s.hwSkipAt = time.Now()
		s.skipRepushMu.Unlock()
	})
	defer skipTimer.Stop()

	done := make(chan struct{})
	go func() { s.maybeRePush(); close(done) }()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("maybeRePush did not return")
	}
	if rec.has("SetAVTransportURI") || rec.has("Play") {
		t.Fatalf("a remote skip during the ownership wait owns the re-attach, got %v", rec.list())
	}
	out := logs.String()
	if strings.Contains(out, "recalling the preset cleanly") {
		t.Fatalf("the re-push recalled the key on top of the remote skip:\n%s", out)
	}
	if !strings.Contains(out, "a remote skip started while waiting") {
		t.Fatalf("the stand-down was not logged:\n%s", out)
	}
}

// TestHardwareSkipAfterComparesAgainstTheWaitStart pins the helper: only a skip
// newer than the wait counts.
func TestHardwareSkipAfterComparesAgainstTheWaitStart(t *testing.T) {
	t.Parallel()
	s := &Server{}
	now := time.Now()
	if s.hardwareSkipAfter(now) {
		t.Fatal("no skip recorded, want false")
	}
	s.hwSkipAt = now.Add(-time.Second)
	if s.hardwareSkipAfter(now) {
		t.Fatal("a skip before the wait started must not count")
	}
	s.hwSkipAt = now.Add(time.Second)
	if !s.hardwareSkipAfter(now) {
		t.Fatal("a skip after the wait started must count")
	}
}
