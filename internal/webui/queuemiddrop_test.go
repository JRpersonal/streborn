package webui

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/upnp"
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
	timing.netStableGap = 100 * time.Millisecond
	timing.netLinkQuiet = 300 * time.Millisecond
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

// hookHandOvers puts f in front of the fake speaker: it runs on every
// SetAVTransportURI, with the number of hand-overs so far, before the speaker
// answers it.
func hookHandOvers(t *testing.T, s *Server, box *pausedFileBox, f func(n int32)) {
	t.Helper()
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.Header.Get("SOAPACTION"), "SetAVTransportURI") {
			f(n.Add(1))
		}
		box.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	s.renderer = &upnp.Renderer{ControlURL: srv.URL, Client: srv.Client()}
}

// linkClock is the speaker's Wi-Fi carrier record as the agent binds it
// (SetWifiLinkChange): the last change, zero for none.
type linkClock struct{ at atomic.Int64 }

func (l *linkClock) changed() { l.at.Store(time.Now().UnixNano()) }
func (l *linkClock) last() time.Time {
	if n := l.at.Load(); n != 0 {
		return time.Unix(0, n)
	}
	return time.Time{}
}

func seeksOf(box *pausedFileBox) []string {
	box.mu.Lock()
	defer box.mu.Unlock()
	return append([]string(nil), box.seekTo...)
}

// Field diagnostic, ST20, v1.20.1: three sub-second carrier drops and the
// DHCP lease back 22 s after the first. The media server answered between
// two drops, the track went out again just before the next one, and the
// speaker dropped it once more before it played a note. The watcher read
// that as a track that never started and skipped to the next one. Now the
// track is handed over again once the link holds, and continues at 7:24.
func TestAFolderTrackKeepsItsPlaceThroughAWiFiOutageThatComesAndGoes(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("real-time watcher test")
	}
	s, box, sc, serverUp, logs := midDropServer(t)
	s.resumeTiming.netWaitCap = 5 * time.Second
	sc.jump(449*time.Second, 0)
	var link linkClock
	s.SetWifiLinkChange(link.last)
	var handOvers atomic.Int32
	hookHandOvers(t, s, box, func(n int32) {
		handOvers.Store(n)
		switch n {
		case 1:
			// The next carrier drop comes right after the first hand-over:
			// the server is gone for a moment once more.
			link.changed()
			serverUp.Store(false)
			time.AfterFunc(300*time.Millisecond, func() {
				link.changed()
				serverUp.Store(true)
			})
		case 2:
			sc.jump(444*time.Second, 0) // the speaker plays on from the jump
		}
	})
	var dropped atomic.Bool
	// Dropped until the second hand-over: the first one is dropped again
	// before the speaker ever reports it playing.
	s.nowPlayingTornDownFn = func() bool { return dropped.Load() && handOvers.Load() < 2 }
	s.ensureWatcher()
	t.Cleanup(s.cancelWatcher)

	time.Sleep(600 * time.Millisecond) // a few polls: the track plays
	link.changed()
	dropped.Store(true)
	time.AfterFunc(300*time.Millisecond, func() { serverUp.Store(true) })
	waitForTrackEnd(t, "the track to continue", func() bool {
		return strings.Contains(logs.String(), "queue watcher: the dropped track continues where it was")
	})
	out := logs.String()
	if uris := handedOver(box); len(uris) != 2 || !strings.Contains(uris[0], "01.mp3") || !strings.Contains(uris[1], "01.mp3") {
		t.Fatalf("hand-overs = %d, want the same track twice\n%s", len(uris), out)
	}
	if seeks := seeksOf(box); len(seeks) != 2 || seeks[0] != "0:07:24.000" || seeks[1] != "0:07:24.000" {
		t.Fatalf("seeks = %v, want 0:07:24 twice (five seconds before the first drop)", seeks)
	}
	if n := strings.Count(out, "queue watcher: the dropped track continues where it was"); n != 1 {
		t.Fatalf("the track was said to continue %d times, want once (after the second hand-over)\n%s", n, out)
	}
	if !strings.Contains(out, "the speaker dropped the track again before it played on") {
		t.Fatalf("the second drop was not repaired as such:\n%s", out)
	}
	for _, unwanted := range []string{"never started", "skipping to the next", "stopping the queue", "could not continue this track"} {
		if strings.Contains(out, unwanted) {
			t.Fatalf("log has %q\n%s", unwanted, out)
		}
	}
	if snap := s.queue.snapshot(); !snap.Active || snap.Pos != 0 {
		t.Fatalf("queue = %+v, want still active on the first track", snap)
	}
	if s.seekBlocked.has(midDropFirst) {
		t.Fatal("a drop by the network marked the server as unable to jump")
	}
}

// A track that keeps dropping is not repaired forever: within one outage it
// is handed over midDropMaxRepairs times, and when it drops after the last of
// them before it was ever heard, it is a dead track again and the folder
// moves on.
func TestAFolderTrackThatKeepsDroppingMovesOn(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("real-time watcher test")
	}
	s, box, _, serverUp, logs := midDropServer(t)
	s.resumeTiming.netWaitCap = 10 * time.Second
	serverUp.Store(true)
	var link linkClock
	s.SetWifiLinkChange(link.last)
	// Every hand-over of the first track runs into the next carrier drop.
	hookHandOvers(t, s, box, func(int32) {
		if s.queue.snapshot().Pos == 0 {
			link.changed()
		}
	})
	var dropped atomic.Bool
	s.nowPlayingTornDownFn = func() bool { return dropped.Load() && s.queue.snapshot().Pos == 0 }
	s.ensureWatcher()
	t.Cleanup(s.cancelWatcher)

	time.Sleep(600 * time.Millisecond)
	dropped.Store(true)
	waitForTrackEnd(t, "the folder to move on", func() bool {
		return s.queue.snapshot().Pos == 1 && len(handedOver(box)) > midDropMaxRepairs
	})
	uris := handedOver(box)
	for i := range midDropMaxRepairs {
		if !strings.Contains(uris[i], "01.mp3") {
			t.Fatalf("hand-over %d is not the dropped track (%d hand-overs)", i+1, len(uris))
		}
	}
	if !strings.Contains(uris[midDropMaxRepairs], "02.mp3") {
		t.Fatalf("hand-over %d is not the next track", midDropMaxRepairs+1)
	}
	out := logs.String()
	if n := strings.Count(out, "handing it over again to continue where it was"); n != midDropMaxRepairs {
		t.Fatalf("the mid-track repair ran %d times, want %d\n%s", n, midDropMaxRepairs, out)
	}
	if !strings.Contains(out, "keeps dropping, giving up on continuing it") {
		t.Fatalf("the give-up is not in the log:\n%s", out)
	}
	if strings.Contains(out, "the dropped track continues where it was") {
		t.Fatal("a track that never played on was said to continue")
	}
}

// A repaired track dropped right after the repair's jump on a link that held
// and with its server answering is a server that cannot follow a jump
// (seekfail.go), as before: it plays again from its start.
func TestARepairedTrackDroppedOnAHealthyLinkPlaysFromItsStart(t *testing.T) {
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
	// The log line comes just before the hand-over itself, so wait for both:
	// under the race detector the second hand-over can trail the line.
	waitForTrackEnd(t, "the track to play from its start", func() bool {
		return strings.Contains(logs.String(), "could not continue this track from where it was either") &&
			len(handedOver(box)) >= 2
	})
	if uris := handedOver(box); len(uris) < 2 || !strings.Contains(uris[1], "01.mp3") {
		t.Fatalf("hand-overs = %d, want the same track again", len(uris))
	}
	if seeks := seeksOf(box); len(seeks) != 1 {
		t.Fatalf("seeks = %v, want only the repair's own jump", seeks)
	}
	if !s.seekBlocked.has(midDropFirst) {
		t.Fatal("the server that failed the jump is not remembered")
	}
	// It still ends: the track keeps dropping, and the folder moves on.
	waitForTrackEnd(t, "the folder to move on", func() bool { return s.queue.snapshot().Pos == 1 })
}

// A track continued in its middle that stays silent is given the stall time
// from the jump, not from the start the jump implies, and is retried from
// where it was instead of from its start. Field diagnostic, ST20, v1.20.1:
// the stall check fired at once with waitedSec=447 and the retry restarted
// the track from 0:00.
func TestASilentTrackContinuedMidwayIsRetriedFromWhereItWas(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("real-time watcher test")
	}
	s, box, sc, serverUp, logs := midDropServer(t)
	serverUp.Store(true)
	var silent atomic.Bool
	s.nowPlayingFn = func() (string, time.Duration, time.Duration, bool) {
		if silent.Load() {
			return "", 0, 0, false
		}
		return sc.nowPlaying()
	}
	s.ensureWatcher()
	t.Cleanup(s.cancelWatcher)

	time.Sleep(600 * time.Millisecond)
	// The track goes out again and jumps to 7:24, and the speaker falls silent.
	silent.Store(true)
	s.setQueueTiming(time.Hour)
	s.queueMu.Lock()
	gen := s.queueGen
	s.queueMu.Unlock()
	jumped := time.Now()
	s.userSeek.record(userSeekNote{at: jumped, pos: 444 * time.Second, queue: true, queueGen: gen})
	waitForTrackEnd(t, "the start retry", func() bool { return len(handedOver(box)) > 0 })
	stall := s.queueTimes().stallTimeout
	if waited := time.Since(jumped); waited < stall-100*time.Millisecond {
		t.Fatalf("retried %v after the jump, want the stall time (%v) from the jump", waited, stall)
	}
	waitForTrackEnd(t, "the jump back", func() bool { return len(seeksOf(box)) > 0 })
	if seeks := seeksOf(box); seeks[0] != "0:07:24.000" {
		t.Fatalf("seeks = %v, want 0:07:24 (where the track was)", seeks)
	}
	if !strings.Contains(logs.String(), "atSec=444") {
		t.Fatalf("the retry does not say where it continues:\n%s", logs.String())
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
	m := midDropRepair{url: midDropFirst, heardAt: now.Add(-time.Minute)}
	if m.allows(midDropFirst, now) {
		t.Fatal("the same track was repaired twice inside the gap")
	}
	if !m.allows(midDropSecond, now) {
		t.Fatal("another track's drop is blocked by the gap of the first")
	}
	if !m.allows(midDropFirst, now.Add(midFileDropReplayGap)) {
		t.Fatal("the same track is not repaired again after the gap")
	}
	// A repair not heard yet does not start the gap: its repeats are
	// canRepeat's business.
	pending := midDropRepair{url: midDropFirst, pending: true, attempts: 1}
	if !pending.allows(midDropFirst, now) || !pending.pendingFor(midDropFirst) || pending.pendingFor(midDropSecond) {
		t.Fatal("a pending repair blocks or claims the wrong track")
	}
}

// Field diagnostic, ST20, v1.20.4: three carrier drops in 40 s. The first
// repair played on for 12 s, then the third drop took the track again. Inside
// the five-minute gap that read as a dead track, and the folder ended because
// the next track's server did not answer yet either. A drop in the same
// outage is continued once more instead.
func TestAFolderTrackHeardAgainThenDroppedInTheSameOutageContinues(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("real-time watcher test")
	}
	s, box, _, serverUp, logs := midDropServer(t)
	s.resumeTiming.netWaitCap = 5 * time.Second
	var link linkClock
	s.SetWifiLinkChange(link.last)
	var drop1, drop2 atomic.Bool
	s.nowPlayingTornDownFn = func() bool {
		n := len(handedOver(box))
		return (drop1.Load() && n == 0) || (drop2.Load() && n == 1)
	}
	s.ensureWatcher()
	t.Cleanup(s.cancelWatcher)
	t.Cleanup(func() {
		if t.Failed() {
			t.Log(logs.String())
		}
	})

	time.Sleep(600 * time.Millisecond) // a few polls: the track plays
	link.changed()
	drop1.Store(true)
	time.AfterFunc(300*time.Millisecond, func() { serverUp.Store(true) })
	waitForTrackEnd(t, "the track to continue", func() bool {
		return strings.Contains(logs.String(), "queue watcher: the dropped track continues where it was")
	})
	time.Sleep(600 * time.Millisecond) // heard playing on for a few polls
	// The next carrier drop of the same outage.
	serverUp.Store(false)
	link.changed()
	drop2.Store(true)
	time.AfterFunc(300*time.Millisecond, func() {
		link.changed()
		serverUp.Store(true)
	})
	waitForTrackEnd(t, "the track to continue a second time", func() bool {
		return strings.Count(logs.String(), "queue watcher: the dropped track continues where it was") == 2
	})
	out := logs.String()
	if uris := handedOver(box); len(uris) != 2 || !strings.Contains(uris[0], "01.mp3") || !strings.Contains(uris[1], "01.mp3") {
		t.Fatalf("hand-overs = %v, want the same track twice\n%s", uris, out)
	}
	if !strings.Contains(out, "dropped again in the same Wi-Fi outage, continuing it once more") {
		t.Fatalf("the second drop was not read as the same outage:\n%s", out)
	}
	for _, unwanted := range []string{"skipping to the next", "stopping the queue", "never started"} {
		if strings.Contains(out, unwanted) {
			t.Fatalf("log has %q\n%s", unwanted, out)
		}
	}
	if snap := s.queue.snapshot(); !snap.Active || snap.Pos != 0 {
		t.Fatalf("queue = %+v, want still active on the first track", snap)
	}
}

// The same second drop right after the repair's jump, on a link that held
// and with its server answering, stays a server that cannot follow a jump
// (seekfail.go): it is not read as the same outage.
func TestAFolderTrackHeardAgainThenDroppedOnAHealthyLinkIsNoOutage(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("real-time watcher test")
	}
	s, box, _, serverUp, logs := midDropServer(t)
	var drop1, drop2 atomic.Bool
	s.nowPlayingTornDownFn = func() bool {
		n := len(handedOver(box))
		return (drop1.Load() && n == 0) || (drop2.Load() && n == 1)
	}
	s.ensureWatcher()
	t.Cleanup(s.cancelWatcher)
	t.Cleanup(func() {
		if t.Failed() {
			t.Log(logs.String())
		}
	})

	time.Sleep(600 * time.Millisecond)
	drop1.Store(true)
	time.AfterFunc(300*time.Millisecond, func() { serverUp.Store(true) })
	waitForTrackEnd(t, "the track to continue", func() bool {
		return strings.Contains(logs.String(), "queue watcher: the dropped track continues where it was")
	})
	time.Sleep(600 * time.Millisecond)
	drop2.Store(true)
	waitForTrackEnd(t, "the old rule for a drop after a jump", func() bool {
		return strings.Contains(logs.String(), "could not continue this track from where it was either")
	})
	if out := logs.String(); strings.Contains(out, "same Wi-Fi outage") {
		t.Fatalf("a drop on a healthy link was read as an outage:\n%s", out)
	}
}

func TestMidDropRepairInOutageBurst(t *testing.T) {
	t.Parallel()
	budget := 90 * time.Second
	heard := time.Now().Add(-10 * time.Second)
	for _, c := range []struct {
		name string
		m    midDropRepair
		url  string
		want bool
	}{
		{"heard once, same track", midDropRepair{url: midDropFirst, heardAt: heard, attempts: 1, waited: 11 * time.Second}, midDropFirst, true},
		{"another track", midDropRepair{url: midDropFirst, heardAt: heard, attempts: 1}, midDropSecond, false},
		{"never heard", midDropRepair{url: midDropFirst, attempts: 1}, midDropFirst, false},
		{"still pending", midDropRepair{url: midDropFirst, heardAt: heard, pending: true, attempts: 1}, midDropFirst, false},
		{"hand-overs used up", midDropRepair{url: midDropFirst, heardAt: heard, attempts: midDropMaxRepairs}, midDropFirst, false},
		{"wait budget used up", midDropRepair{url: midDropFirst, heardAt: heard, attempts: 1, waited: budget}, midDropFirst, false},
	} {
		if got := c.m.inOutageBurst(c.url, budget); got != c.want {
			t.Errorf("%s: inOutageBurst = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestMidDropRepairCanRepeat(t *testing.T) {
	t.Parallel()
	budget := 90 * time.Second
	for _, c := range []struct {
		name string
		m    midDropRepair
		want bool
	}{
		{"first repeat", midDropRepair{pending: true, attempts: 1, waited: 10 * time.Second}, true},
		{"last repeat", midDropRepair{pending: true, attempts: midDropMaxRepairs - 1}, true},
		{"too many hand-overs", midDropRepair{pending: true, attempts: midDropMaxRepairs}, false},
		{"wait budget used up", midDropRepair{pending: true, attempts: 1, waited: budget}, false},
		{"nothing pending", midDropRepair{attempts: 1}, false},
	} {
		if got := c.m.canRepeat(budget); got != c.want {
			t.Errorf("%s: canRepeat = %v, want %v", c.name, got, c.want)
		}
	}
}

// One answer between two carrier drops is not a network that holds: the
// hand-over waits for the link to stay quiet and for a second answer.
func TestWaitTrackServerWantsALinkThatHolds(t *testing.T) {
	t.Parallel()
	s, _, _, serverUp, logs := midDropServer(t)
	serverUp.Store(true)
	var link linkClock
	link.changed()
	s.SetWifiLinkChange(link.last)
	var probes atomic.Int32
	s.trackProbeFn = func(context.Context, string) (int, error) {
		probes.Add(1)
		return http.StatusPartialContent, nil
	}
	start := time.Now()
	up, _ := s.waitTrackServer("queue watcher", "01 Concert", midDropFirst, 5*time.Second, func() bool { return true })
	if !up {
		t.Fatalf("the server was not found back:\n%s", logs.String())
	}
	quiet, gap := s.resumeTiming.netLinkQuiet, s.resumeTiming.netStableGap
	if took := time.Since(start); took < quiet+gap-50*time.Millisecond {
		t.Fatalf("handed over after %v, want the link quiet (%v) and a second answer (%v)", took, quiet, gap)
	}
	if probes.Load() < 2 {
		t.Fatalf("probes = %d, want two answers at least", probes.Load())
	}
	if !strings.Contains(logs.String(), "the Wi-Fi link changed moments ago") {
		t.Fatalf("the wait for the link is not in the log:\n%s", logs.String())
	}
}

func TestLibraryQueueBusy(t *testing.T) {
	t.Parallel()
	s, _ := newPlayTestServer(t)
	if s.LibraryQueueBusy() {
		t.Fatal("an idle library is busy")
	}
	s.noteQueueDrop()
	if !s.LibraryQueueBusy() {
		t.Fatal("a queue drop a moment ago does not count")
	}
	s.queueDropAt.Store(time.Now().Add(-libraryQueueDropHold).UnixNano())
	if s.LibraryQueueBusy() {
		t.Fatal("a queue drop past the hold still counts")
	}
	s.queue.load([]queueItem{{URL: midDropFirst, Title: "01", Mime: "audio/mpeg"}}, 0, false, repeatOff)
	if !s.LibraryQueueBusy() {
		t.Fatal("an active folder does not count")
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
