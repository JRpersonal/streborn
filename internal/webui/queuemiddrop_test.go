package webui

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Field report, ST20, v1.20.0: a folder from a USB stick on a router's media
// server. The speaker's Wi-Fi blinked, it dropped the track it was playing
// (INVALID_SOURCE, as the same speaker did with a lone file on 2026-12-15),
// and the folder never came back: the watcher asked the next track's server
// while the Wi-Fi was still down and ended the folder as "server gone". These
// tests pin the repair: wait for the server, hand the same track over again,
// continue five seconds before where it was.

const (
	midDropFirst  = "http://192.0.2.10:55555/content/01.mp3"
	midDropSecond = "http://192.0.2.10:55555/content/02.mp3"
)

// midDropServer is a folder of two one-hour tracks, the first playing at
// 37:15, on a speaker that is awake and idle once it dropped the track. The
// media server answers when serverUp is set.
func midDropServer(t *testing.T) (*Server, *pausedFileBox, *seekScript, *atomic.Bool, *syncBuf) {
	t.Helper()
	sc := &seekScript{length: time.Hour}
	s, box := seekWatchServer(t, sc)
	s.fileResumeTiming.seekDelay = 50 * time.Millisecond
	s.fileResumeTiming.seekRetry = 50 * time.Millisecond
	timing := productionResumeTiming
	timing.netWaitStep = 50 * time.Millisecond
	timing.netWaitCap = time.Second
	s.resumeTiming = &timing
	s.playStateFn = func() (bool, bool) { return false, false }
	var serverUp atomic.Bool
	s.trackProbeFn = func(context.Context, string) (int, error) {
		if serverUp.Load() {
			return http.StatusPartialContent, nil
		}
		return 0, errors.New("connect: network is unreachable")
	}
	logs := &syncBuf{}
	s.logger = slog.New(slog.NewTextHandler(logs, nil))
	s.queue.load([]queueItem{
		{URL: midDropFirst, Title: "01 Concert", Mime: "audio/mpeg", Duration: time.Hour},
		{URL: midDropSecond, Title: "02 Encore", Mime: "audio/mpeg", Duration: time.Hour},
	}, 0, false, repeatOff)
	sc.jump(2235*time.Second, 0)
	s.setQueueTiming(time.Hour)
	return s, box, sc, &serverUp, logs
}

func handedOver(box *pausedFileBox) []string {
	box.mu.Lock()
	defer box.mu.Unlock()
	return append([]string(nil), box.setURIs...)
}

func TestAFolderTrackDroppedInItsMiddleContinuesWhereItWas(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("real-time watcher test")
	}
	s, box, _, serverUp, logs := midDropServer(t)
	var dropped atomic.Bool
	// Dropped until the track is handed over again.
	s.nowPlayingTornDownFn = func() bool { return dropped.Load() && len(handedOver(box)) == 0 }
	s.ensureWatcher()
	t.Cleanup(s.cancelWatcher)

	time.Sleep(600 * time.Millisecond) // a few polls: the track plays
	dropped.Store(true)
	// The Wi-Fi comes back a moment after the drop.
	time.AfterFunc(300*time.Millisecond, func() { serverUp.Store(true) })
	waitForTrackEnd(t, "the track to continue", func() bool {
		return strings.Contains(logs.String(), "queue watcher: the dropped track continues where it was")
	})
	uris := handedOver(box)
	if len(uris) != 1 || !strings.Contains(uris[0], "01.mp3") {
		t.Fatalf("hand-overs = %d, want the same track once", len(uris))
	}
	box.mu.Lock()
	seeks := append([]string(nil), box.seekTo...)
	box.mu.Unlock()
	if len(seeks) != 1 || seeks[0] != "0:37:10.000" {
		t.Fatalf("seeks = %v, want 0:37:10 (five seconds before the drop)", seeks)
	}
	snap := s.queue.snapshot()
	if !snap.Active || snap.Pos != 0 {
		t.Fatalf("queue = %+v, want still active on the first track", snap)
	}
	out := logs.String()
	for _, want := range []string{
		"queue watcher: the media server does not answer yet, waiting for it before continuing the track",
		"queue watcher: the media server answers again",
		"handing it over again to continue where it was",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("log lacks %q:\n%s", want, out)
		}
	}
	for _, unwanted := range []string{"skipping to the next", "stopping the queue", "music server stopped delivering"} {
		if strings.Contains(out, unwanted) {
			t.Fatalf("log has %q: the drop was not repaired\n%s", unwanted, out)
		}
	}
	if s.seekBlocked.has(midDropFirst) {
		t.Fatal("a drop without a jump marked the server as unable to jump")
	}
}

// A server that stays away is a server gone, as before: the folder ends with
// the reason the app shows, after the wait, and nothing is handed over.
func TestAFolderWhoseServerStaysAwayAfterADropStillEnds(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("real-time watcher test")
	}
	s, box, _, _, logs := midDropServer(t)
	var dropped atomic.Bool
	s.nowPlayingTornDownFn = dropped.Load
	s.ensureWatcher()
	t.Cleanup(s.cancelWatcher)

	time.Sleep(600 * time.Millisecond)
	dropped.Store(true)
	waitForTrackEnd(t, "the folder to end", func() bool { return !s.queue.isActive() })
	if uris := handedOver(box); len(uris) != 0 {
		t.Fatalf("handed over %d tracks to a speaker whose server is gone", len(uris))
	}
	if le := s.queueSnapshotWithCard().LastEnd; le == nil || le.Reason != queueLastEndServerGone {
		t.Fatalf("lastEnd = %+v, want the server-gone note", le)
	}
	if !strings.Contains(logs.String(), "the media server did not answer again in time") {
		t.Fatalf("the wait is not in the log:\n%s", logs.String())
	}
}

// A track that keeps dropping is not repaired forever: the repair's own jump
// failing plays it from its start (seekfail.go), and a drop after that inside
// the five minutes is a dead track again, so the folder moves on.
func TestAFolderTrackThatKeepsDroppingMovesOn(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("real-time watcher test")
	}
	s, box, _, serverUp, logs := midDropServer(t)
	serverUp.Store(true)
	var dropped atomic.Bool
	s.nowPlayingTornDownFn = func() bool { return dropped.Load() && s.queue.snapshot().Pos == 0 }
	s.ensureWatcher()
	t.Cleanup(s.cancelWatcher)

	time.Sleep(600 * time.Millisecond)
	dropped.Store(true)
	waitForTrackEnd(t, "the folder to move on", func() bool {
		return s.queue.snapshot().Pos == 1 && len(handedOver(box)) >= 3
	})
	uris := handedOver(box)
	for i, want := range []string{"01.mp3", "01.mp3", "02.mp3"} {
		if i >= len(uris) || !strings.Contains(uris[i], want) {
			t.Fatalf("hand-over %d is not %s (%d hand-overs)", i+1, want, len(uris))
		}
	}
	if n := strings.Count(logs.String(), "handing it over again to continue where it was"); n != 1 {
		t.Fatalf("the mid-track repair ran %d times, want once", n)
	}
}

// Near the start of a track a drop is still a dead track, the old rule.
func TestADropNearTheStartOfAFolderTrackIsNotRepaired(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("real-time watcher test")
	}
	s, box, sc, serverUp, logs := midDropServer(t)
	serverUp.Store(true)
	sc.jump(0, 0)
	var dropped atomic.Bool
	s.nowPlayingTornDownFn = func() bool { return dropped.Load() && s.queue.snapshot().Pos == 0 }
	s.ensureWatcher()
	t.Cleanup(s.cancelWatcher)

	time.Sleep(600 * time.Millisecond)
	dropped.Store(true)
	waitForTrackEnd(t, "the folder to move on", func() bool { return s.queue.snapshot().Pos == 1 })
	waitForTrackEnd(t, "the next track to be handed over", func() bool { return len(handedOver(box)) == 1 })
	if uris := handedOver(box); !strings.Contains(uris[0], "02.mp3") {
		t.Fatalf("handed over %.120s, want the next track", uris[0])
	}
	if strings.Contains(logs.String(), "to continue where it was") {
		t.Fatal("a drop near the start was repaired")
	}
}

func TestMidDropRepairAllows(t *testing.T) {
	t.Parallel()
	now := time.Now()
	var none midDropRepair
	if !none.allows(midDropFirst, now) {
		t.Fatal("the first drop is not repaired")
	}
	m := midDropRepair{url: midDropFirst, at: now.Add(-time.Minute)}
	if m.allows(midDropFirst, now) {
		t.Fatal("the same track was repaired twice inside the gap")
	}
	if !m.allows(midDropSecond, now) {
		t.Fatal("another track's drop is blocked by the gap of the first")
	}
	if !m.allows(midDropFirst, now.Add(midFileDropReplayGap)) {
		t.Fatal("the same track is not repaired again after the gap")
	}
}

// A file whose server cannot jump continues from its start: a jump there
// only earns another drop.
func TestDropContinueAt(t *testing.T) {
	t.Parallel()
	s, _ := newPlayTestServer(t)
	if at, why := s.dropContinueAt(midDropFirst, 2235*time.Second); at != 2230*time.Second || why != "" {
		t.Fatalf("dropContinueAt = %v %q, want 37:10 and no reason", at, why)
	}
	s.seekBlocked.mark(midDropFirst)
	if at, why := s.dropContinueAt(midDropFirst, 2235*time.Second); at != 0 || why == "" {
		t.Fatalf("dropContinueAt on a server that failed a jump = %v %q, want its start with a reason", at, why)
	}
}

// The lone file waits for its server as well before it is handed over again.
func TestALoneFileDroppedInItsMiddleWaitsForItsServer(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("real-time watcher test")
	}
	s, box, _, serverUp, logs := midDropServer(t)
	s.queue.clear()
	tr := singleTrack{boxURL: midDropFirst, title: "Concert", mime: "audio/mpeg", dur: time.Hour}
	tr.meta.Duration, tr.meta.Seekable = time.Hour, true
	gen := s.setLastPlay(midDropFirst, "Concert", "", "audio/mpeg")
	var dropped atomic.Bool
	s.nowPlayingTornDownFn = func() bool { return dropped.Load() && len(handedOver(box)) == 0 }
	s.armSingleTrackEnd(tr, gen)
	t.Cleanup(func() { s.bumpRecallGen() })

	time.Sleep(600 * time.Millisecond)
	dropped.Store(true)
	time.AfterFunc(300*time.Millisecond, func() { serverUp.Store(true) })
	waitForTrackEnd(t, "the file to continue", func() bool {
		return strings.Contains(logs.String(), "single track: the dropped file continues where it was")
	})
	if !strings.Contains(logs.String(), "single track: the media server answers again") {
		t.Fatalf("the file was handed over without waiting for its server:\n%s", logs.String())
	}
	if uris := handedOver(box); len(uris) != 1 {
		t.Fatalf("hand-overs = %d, want one", len(uris))
	}
}
