package webui

import (
	"context"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"
)

// Fleet run 2026-10-04: a SoundTouch 10 needed about ten seconds out of
// standby, the wake and the STOP shared one 10 s context, and the read before
// the STOP failed on the expired deadline. The STOP was never sent and the
// firmware's resumed station became audible on the zone join. Each step after
// the wake now gets a deadline of its own.
func TestQuietWakeStopGetsItsOwnDeadline(t *testing.T) {
	t.Parallel()
	s := &Server{logger: slog.New(slog.NewTextHandler(io.Discard, nil)), boxHost: "192.0.2.10"}
	stops := 0
	s.quietWakeNowPlayingFn = func(ctx context.Context, _ string) nowPlayingSnapshot {
		if ctx.Err() != nil {
			return nowPlayingSnapshot{}
		}
		if stops > 0 {
			return nowPlayingSnapshot{Source: "LOCAL_INTERNET_RADIO", PlayStatus: "STOP_STATE"}
		}
		return nowPlayingSnapshot{Source: "LOCAL_INTERNET_RADIO", PlayStatus: "PLAY_STATE"}
	}
	var stopLeft time.Duration
	s.quietWakeStopFn = func(ctx context.Context, _ string) error {
		stops++
		if dl, ok := ctx.Deadline(); ok {
			stopLeft = time.Until(dl)
		}
		return ctx.Err()
	}
	s.stopQuietWakeResume()
	if stops != 1 {
		t.Fatalf("STOP sent %d times, want once for a speaker that resumed", stops)
	}
	if stopLeft < quietWakeStepBudget/2 {
		t.Fatalf("STOP ran with %s left; it must not inherit a used-up deadline", stopLeft)
	}
}

// Field case 2026-11-26, 11:29 (Küche ST10, woken for its permanent group):
// the speaker resumed a station and kept BUFFERING through three STOPs, and
// the main speaker's setZone followed the wake 0.3 s after the watch ended.
// The member then sat in the zone on INVALID_SOURCE. Not a late STOP of the
// wake racing the join: the watch sends every STOP before it returns, and the
// wake answers the main speaker only after it returned (quietWake, then
// handleBoxWake), so nothing of the wake reaches the speaker after the join.
// (The silence was the main speaker's own: its stream had died with its agent
// update; see TestUpdateResumeStartsAgainWhatOnlyTheOldAgentsBufferPlays.)
func TestQuietWakeSendsNoStopAfterItReturns(t *testing.T) {
	t.Parallel()
	s := &Server{logger: slog.New(slog.NewTextHandler(io.Discard, nil)), boxHost: "192.0.2.10"}
	var stops atomic.Int32
	s.quietWakeNowPlayingFn = func(context.Context, string) nowPlayingSnapshot {
		// The member's own proxy serves silence for a key it does not hold,
		// so the resumed station never leaves BUFFERING_STATE.
		return nowPlayingSnapshot{Source: "LOCAL_INTERNET_RADIO", PlayStatus: "BUFFERING_STATE"}
	}
	s.quietWakeStopFn = func(context.Context, string) error {
		stops.Add(1)
		return nil
	}
	s.stopQuietWakeResume()
	atReturn := stops.Load()
	if atReturn != quietWakeMaxStops {
		t.Fatalf("STOP sent %d times before the watch returned, want the cap of %d", atReturn, quietWakeMaxStops)
	}
	time.Sleep(2 * quietWakeRestopGap)
	if got := stops.Load(); got != atReturn {
		t.Fatalf("a STOP went out after the watch returned (%d, then %d): it would land after the zone join", atReturn, got)
	}
}

func TestQuietWakeStopLeavesAnIdleSpeakerAlone(t *testing.T) {
	t.Parallel()
	for _, np := range []nowPlayingSnapshot{
		{},
		{Source: "STANDBY"},
		{Source: "INVALID_SOURCE"},
	} {
		s := &Server{logger: slog.New(slog.NewTextHandler(io.Discard, nil)), boxHost: "192.0.2.10"}
		s.quietWakeNowPlayingFn = func(context.Context, string) nowPlayingSnapshot { return np }
		s.quietWakeStopFn = func(context.Context, string) error {
			t.Fatalf("STOP sent for %+v", np)
			return nil
		}
		s.stopQuietWakeResume()
	}
}

// The whole quiet wake must fit inside the wake handler's deadline, and the
// wake part alone must cover a measured ten-second standby wake.
func TestQuietWakeBudgetsCoverASlowWake(t *testing.T) {
	if quietWakeWakeBudget < 12*time.Second {
		t.Fatalf("wake budget %s does not cover the ~10 s a SoundTouch 10 needs out of standby", quietWakeWakeBudget)
	}
	if quietWakeBudget < quietWakeWakeBudget+2*quietWakeStepBudget {
		t.Fatalf("quietWakeBudget %s leaves no room for the mute and STOP after the wake", quietWakeBudget)
	}
}

// The power-on resume stands down for the whole time STR is waking the speaker
// for a group, not only once the restore is armed at the end of the wake.
func TestPowerOnResumeStandsDownWhileTheGroupWakeRuns(t *testing.T) {
	s := &Server{}
	if s.wokenForGroup() {
		t.Fatal("a speaker nobody woke reports a group wake")
	}
	s.noteQuietWakeEpisode() // stamped before the wake starts
	if s.quietWakeActive() {
		t.Fatal("test premise: nothing is armed yet in the middle of the wake")
	}
	if !s.wokenForGroup() {
		t.Fatal("a power-on frame in the middle of STR's own group wake would resume the last station")
	}
}

// The station starts a moment after the wake reports the speaker awake. A
// speaker that shows its source selected but not yet playing is watched, and
// the STOP goes out once it plays (fleet run 2026-10-04).
func TestQuietWakeStopCatchesALateResume(t *testing.T) {
	t.Parallel()
	s := &Server{logger: slog.New(slog.NewTextHandler(io.Discard, nil)), boxHost: "192.0.2.10"}
	reads := 0
	stops := 0
	s.quietWakeNowPlayingFn = func(context.Context, string) nowPlayingSnapshot {
		reads++
		if reads < 3 || stops > 0 {
			return nowPlayingSnapshot{Source: "LOCAL_INTERNET_RADIO", PlayStatus: "STOP_STATE"}
		}
		return nowPlayingSnapshot{Source: "LOCAL_INTERNET_RADIO", PlayStatus: "PLAY_STATE"}
	}
	s.quietWakeStopFn = func(context.Context, string) error { stops++; return nil }
	s.stopQuietWakeResume()
	if stops != 1 {
		t.Fatalf("STOP sent %d times after a late resume, want once", stops)
	}
}

// #1495: the first STOP landed while the resumed station was still connecting
// (BUFFERING), the firmware accepted it and played on. The watch sends it again
// once the speaker still plays after the gap, and is done when it stops.
func TestQuietWakeStopIsSentAgainWhenTheSpeakerIgnoresIt(t *testing.T) {
	t.Parallel()
	s := &Server{logger: slog.New(slog.NewTextHandler(io.Discard, nil)), boxHost: "192.0.2.10"}
	stops := 0
	var firstStop time.Time
	s.quietWakeNowPlayingFn = func(context.Context, string) nowPlayingSnapshot {
		switch stops {
		case 0:
			return nowPlayingSnapshot{Source: "LOCAL_INTERNET_RADIO", PlayStatus: "BUFFERING_STATE"}
		case 1:
			// The first STOP was swallowed: the station starts anyway.
			return nowPlayingSnapshot{Source: "LOCAL_INTERNET_RADIO", PlayStatus: "PLAY_STATE"}
		}
		return nowPlayingSnapshot{Source: "LOCAL_INTERNET_RADIO", PlayStatus: "STOP_STATE"}
	}
	s.quietWakeStopFn = func(context.Context, string) error {
		stops++
		if stops == 1 {
			firstStop = time.Now()
		} else if gap := time.Since(firstStop); gap < quietWakeRestopGap {
			t.Errorf("second STOP %s after the first, want at least %s", gap, quietWakeRestopGap)
		}
		return nil
	}
	s.stopQuietWakeResume()
	if stops != 2 {
		t.Fatalf("STOP sent %d times for a speaker that ignored the first, want 2", stops)
	}
}

// A speaker that ignores every STOP gets a bounded number of keys, not one
// every poll.
func TestQuietWakeStopsAreCapped(t *testing.T) {
	t.Parallel()
	s := &Server{logger: slog.New(slog.NewTextHandler(io.Discard, nil)), boxHost: "192.0.2.10"}
	s.quietWakeNowPlayingFn = func(context.Context, string) nowPlayingSnapshot {
		return nowPlayingSnapshot{Source: "LOCAL_INTERNET_RADIO", PlayStatus: "PLAY_STATE"}
	}
	stops := 0
	s.quietWakeStopFn = func(context.Context, string) error { stops++; return nil }
	start := time.Now()
	s.stopQuietWakeResume()
	if stops < 2 || stops > quietWakeMaxStops {
		t.Fatalf("STOP sent %d times to a speaker that never stops, want 2..%d", stops, quietWakeMaxStops)
	}
	if el := time.Since(start); el > quietWakeResumeWatch+2*quietWakeResumePoll {
		t.Fatalf("watched for %s, longer than the bound", el)
	}
}

// A speaker that stays selected but idle is watched for a bounded time only.
func TestQuietWakeResumeWatchIsBounded(t *testing.T) {
	t.Parallel()
	s := &Server{logger: slog.New(slog.NewTextHandler(io.Discard, nil)), boxHost: "192.0.2.10"}
	s.quietWakeNowPlayingFn = func(context.Context, string) nowPlayingSnapshot {
		return nowPlayingSnapshot{Source: "LOCAL_INTERNET_RADIO", PlayStatus: "STOP_STATE"}
	}
	s.quietWakeStopFn = func(context.Context, string) error { t.Fatal("STOP for an idle speaker"); return nil }
	start := time.Now()
	s.stopQuietWakeResume()
	if el := time.Since(start); el > quietWakeResumeWatch+2*quietWakeResumePoll {
		t.Fatalf("watched for %s, longer than the bound", el)
	}
}

// A native station the firmware activated by itself is not the user's play: a
// group wake's power-on resume arrives as exactly that frame.
func TestNativeActivationIsNotAUserPlay(t *testing.T) {
	s := quietServer("")
	before := time.Now().Add(-time.Second)
	s.play.last = &lastPlayInfo{boxURL: "http://127.0.0.1:8888/stream/2", ts: time.Now(), fromBox: true}
	if s.userPlayedSince(before) {
		t.Fatal("the firmware's own native activation counted as a user play")
	}
	s.play.last = &lastPlayInfo{boxURL: "http://127.0.0.1:8888/stream/3", ts: time.Now()}
	if !s.userPlayedSince(before) {
		t.Fatal("a play STR pushed must still count")
	}
}

// #2385 (2026-12-09, ST30 woken by the app for a group): the app sends its
// group form a few seconds into the wake, while the member's resume watch
// still runs. The member resumed its own station, took two STOPs, then joined
// the group and played the main speaker's BLUETOOTH, and the third STOP went
// to that. A speaker that moved on from what it resumed is left playing.
func TestQuietWakeLeavesASpeakerThatMovedOnToItsGroupPlaying(t *testing.T) {
	t.Parallel()
	s := &Server{logger: slog.New(slog.NewTextHandler(io.Discard, nil)), boxHost: "192.0.2.10"}
	var stops atomic.Int32
	s.quietWakeNowPlayingFn = func(context.Context, string) nowPlayingSnapshot {
		if stops.Load() >= 2 {
			return nowPlayingSnapshot{Source: "BLUETOOTH", PlayStatus: "PLAY_STATE"}
		}
		return nowPlayingSnapshot{Source: "LOCAL_INTERNET_RADIO", Location: "http://192.0.2.10:8888/stream/a", PlayStatus: "BUFFERING_STATE"}
	}
	s.quietWakeStopFn = func(context.Context, string) error {
		stops.Add(1)
		return nil
	}
	np, n := s.watchQuietWakeResume(quietWakeResumeWatch)
	if n != 2 || stops.Load() != 2 {
		t.Fatalf("STOP sent %d times (watch says %d), want 2: none to the group's audio", stops.Load(), n)
	}
	if np.Source != "BLUETOOTH" {
		t.Fatalf("watch ended on %q, want the group's BLUETOOTH", np.Source)
	}
}

// Same rule for a join onto a station: same source, another station.
func TestQuietWakeLeavesASpeakerThatMovedOnToAnotherStation(t *testing.T) {
	t.Parallel()
	s := &Server{logger: slog.New(slog.NewTextHandler(io.Discard, nil)), boxHost: "192.0.2.10"}
	var stops atomic.Int32
	s.quietWakeNowPlayingFn = func(context.Context, string) nowPlayingSnapshot {
		if stops.Load() >= 1 {
			return nowPlayingSnapshot{Source: "LOCAL_INTERNET_RADIO", Location: "http://192.0.2.20:8888/stream/b", PlayStatus: "PLAY_STATE"}
		}
		return nowPlayingSnapshot{Source: "LOCAL_INTERNET_RADIO", Location: "http://192.0.2.10:8888/stream/a", PlayStatus: "BUFFERING_STATE"}
	}
	s.quietWakeStopFn = func(context.Context, string) error {
		stops.Add(1)
		return nil
	}
	if _, n := s.watchQuietWakeResume(quietWakeResumeWatch); n != 1 {
		t.Fatalf("STOP sent %d times, want 1: the second read is the group's station", n)
	}
}
