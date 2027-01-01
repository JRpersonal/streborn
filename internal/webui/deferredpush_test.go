// The speaker goes off while the deferred resume's own push is under way.
// Field sequence (ST10, 2027-01-01), seconds after the switch-on:
//
//	+0.0  STANDBY -> UPNP -> INVALID_SOURCE, its key frame at +0.25
//	+0.9  the resume runs
//	+1.8  the second key
//	+1.9  INVALID_SOURCE -> STANDBY, excused as an answer to STR's own push
//	+4.1  STANDBY -> UPNP: the push switched the speaker back on
//	+4.5  the second key's frame is read
//	+4.5  the push returns, the station plays

package webui

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
	"github.com/JRpersonal/streborn/internal/boxurl"
	"github.com/JRpersonal/streborn/internal/upnp"
)

// pushRig is a deferredRig that is switched on and whose renderer calls can be
// interrupted.
type pushRig struct {
	*deferredRig
	// during runs while the speaker answers the named call.
	duringMu sync.Mutex
	during   map[string]func()
	// failNext is how many calls the speaker answers with an error first.
	failNext atomic.Int32
	// pushed is set once the first push is over. The speaker's hooks are set
	// before it, so what they say afterwards depends on it.
	pushed atomic.Bool
	// keyAt is when the last key frame came.
	keyAt atomic.Pointer[time.Time]
}

// whenPushed runs do in the group read that follows the push, which is the one
// in front of a second push.
func (r *pushRig) whenPushed(do func()) {
	alone := r.s.fetchZoneFn
	r.s.fetchZoneFn = func(ctx context.Context, host string) (boxapi.Zone, error) {
		if r.pushed.Load() {
			do()
		}
		return alone(ctx, host)
	}
}

// joinsAfterPush makes the speaker a group member once the push is over.
func (r *pushRig) joinsAfterPush() {
	alone := r.s.fetchZoneFn
	r.s.fetchZoneFn = func(ctx context.Context, host string) (boxapi.Zone, error) {
		if r.pushed.Load() {
			return boxapi.Zone{Master: "device-id-here"}, nil
		}
		return alone(ctx, host)
	}
}

func newPushRig(t *testing.T) *pushRig {
	t.Helper()
	r := &pushRig{deferredRig: newDeferredRig(t), during: map[string]func(){}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		_, action, _ := strings.Cut(req.Header.Get("SOAPACTION"), "#")
		r.duringMu.Lock()
		do := r.during[strings.Trim(action, `"`)]
		r.duringMu.Unlock()
		if do != nil {
			do()
		}
		if r.failNext.Add(-1) >= 0 {
			http.Error(w, "not now", http.StatusInternalServerError)
			return
		}
		r.rec.ServeHTTP(w, req)
	}))
	t.Cleanup(srv.Close)
	r.s.renderer = &upnp.Renderer{ControlURL: srv.URL, Client: srv.Client()}
	r.s.ownTransportCmdFn = time.Now
	r.s.deferredTimes = &testDeferredTiming
	r.box.item = nowPlayingSnapshot{Source: "INVALID_SOURCE"}
	r.box.awake = true
	// The switch-on's own key.
	r.key(-600 * time.Millisecond)
	r.s.userActivityFn = func() time.Time { return *r.keyAt.Load() }
	return r
}

func (r *pushRig) setAwake(on bool) {
	r.box.mu.Lock()
	r.box.awake = on
	r.box.mu.Unlock()
}

// goesOff is the bus reporting the speaker in standby.
func (r *pushRig) goesOff() {
	r.setAwake(false)
	r.s.NoteBoxSourceChanged("INVALID_SOURCE", "STANDBY")
	r.s.HandleEnterStandby()
}

// comesBack is the speaker leaving standby again.
func (r *pushRig) comesBack() {
	r.setAwake(true)
	r.s.NoteBoxSourceChanged("STANDBY", "UPNP")
}

// once makes do run on the first call of action only.
func (r *pushRig) once(action string, do func()) {
	var ran atomic.Bool
	r.always(action, func() {
		if !ran.Swap(true) {
			do()
		}
	})
}

func (r *pushRig) always(action string, do func()) {
	r.duringMu.Lock()
	r.during[action] = do
	r.duringMu.Unlock()
}

// key is the frame of a key, ahead of now by d.
func (r *pushRig) key(d time.Duration) {
	at := time.Now().Add(d)
	r.keyAt.Store(&at)
}

func (r *pushRig) plays() int {
	acts, _ := r.rec.snapshot()
	n := 0
	for _, a := range acts {
		if a == "Play" {
			n++
		}
	}
	return n
}

// silenced: the last thing the speaker got is a stop and an empty transport.
func (r *pushRig) silenced() bool {
	acts, _ := r.rec.snapshot()
	return len(acts) >= 2 && slices.Equal(acts[len(acts)-2:], []string{"Stop", "SetAVTransportURI"})
}

// testDeferredTiming has no wait and is short enough to wait for.
var testDeferredTiming = deferredTiming{taken: 300 * time.Millisecond}

// settled outlasts the look after a push.
func settled() { time.Sleep(testDeferredTiming.taken + 200*time.Millisecond) }

// eventually waits for cond on a loaded machine.
func eventually(cond func() bool) {
	for deadline := time.Now().Add(5 * time.Second); !cond() && time.Now().Before(deadline); {
		time.Sleep(5 * time.Millisecond)
	}
}

// An input chosen while the speaker flapped is not stopped.
func TestTheDeferredPushLeavesAnInputChosenDuringIt(t *testing.T) {
	t.Parallel()
	r := newPushRig(t)
	r.once("SetAVTransportURI", func() {
		r.goesOff()
		r.comesBack()
		r.box.play(nowPlayingSnapshot{Source: "AUX"})
	})
	r.s.RunDeferredResume()
	if acts, _ := r.rec.snapshot(); len(acts) != 1 {
		t.Errorf("calls %v, want nothing after the URI", acts)
	}
}

// The speaker is off but the bus has not said so yet.
func TestDeferredPushAsksTheSpeakerBeforePlay(t *testing.T) {
	t.Parallel()
	r := newPushRig(t)
	r.once("SetAVTransportURI", func() { r.setAwake(false) })
	r.s.RunDeferredResume()
	if r.plays() != 0 || !r.silenced() {
		acts, _ := r.rec.snapshot()
		t.Errorf("calls %v, want no Play and an empty transport", acts)
	}
}

// switchesOffDuring is the measured switch-off: the speaker goes to standby while
// it answers action, and the push brings it back.
func (r *pushRig) switchesOffDuring(action string) {
	r.once(action, func() {
		time.Sleep(clockTick)
		r.goesOff()
		r.comesBack()
	})
}

// Switched on and off again, as measured on an ST10 (2027-01-01) with the off
// key 1.5 s after the on key and STANDBY 0.5 s later: no push is on its way, so
// the speaker stays off. A standby without a key keeps the station.
func TestAQuickOffMeetsNoDeferredPush(t *testing.T) {
	t.Parallel()
	for _, key := range []bool{true, false} {
		r := newPushRig(t)
		r.s.deferredTimes = &deferredTiming{hold: 400 * time.Millisecond, taken: time.Second}
		if !key {
			r.key(-time.Minute)
		}
		done := make(chan struct{})
		go func() { defer close(done); r.s.RunDeferredResume() }()
		time.Sleep(200 * time.Millisecond)
		r.goesOff()
		<-done
		if acts, _ := r.rec.snapshot(); slices.Contains(acts, "SetAVTransportURI") {
			t.Errorf("key %v: calls %v", key, acts)
		}
		if key && r.armed() {
			t.Error("still armed after the off key")
		}
	}
}

// Every key and source change starts the wait again, a second report of the
// same wake does not add a second push, and then the station comes.
func TestTheDeferredPushWaitsForQuiet(t *testing.T) {
	t.Parallel()
	const hold = 400 * time.Millisecond
	for name, stir := range map[string]func(r *pushRig){
		"a key":              func(r *pushRig) { r.key(0) },
		"a source change":    func(r *pushRig) { r.s.NoteBoxSourceChanged("UPNP", "INVALID_SOURCE") },
		"off and on, no key": func(r *pushRig) { r.goesOff(); r.comesBack() },
	} {
		r := newPushRig(t)
		r.s.deferredTimes = &deferredTiming{hold: hold, taken: time.Minute}
		r.key(-time.Minute)
		done := make(chan struct{})
		go func() { defer close(done); r.s.RunDeferredResume() }()
		time.Sleep(hold / 2)
		var pushedAt atomic.Pointer[time.Time]
		r.once("SetAVTransportURI", func() { now := time.Now(); pushedAt.Store(&now) })
		stirred := time.Now()
		stir(r)
		r.s.RunDeferredResume()
		<-done
		// Another report's run can be the one that pushes.
		eventually(func() bool { return r.plays() > 0 })
		time.Sleep(50 * time.Millisecond)
		if at := pushedAt.Load(); at == nil || at.Sub(stirred) < hold {
			t.Errorf("%s: pushed at %v, want %v after %v", name, at, hold, stirred)
		}
		if n := r.plays(); n != 1 {
			t.Errorf("%s: %d Play, want the station once", name, n)
		}
	}
}

// Switched off at the very moment of the push and woken by it: silent for good,
// whatever keys come, and STR does not touch the power.
func TestASwitchOffDuringTheDeferredPushEndsSilent(t *testing.T) {
	t.Parallel()
	for _, action := range []string{"SetAVTransportURI", "Play"} {
		for _, backOn := range []bool{true, false} {
			r := newPushRig(t)
			r.once(action, func() {
				time.Sleep(clockTick)
				r.goesOff()
				if backOn {
					r.comesBack()
				}
			})
			r.s.RunDeferredResume()
			if n := r.plays(); action == "SetAVTransportURI" && n != 0 {
				t.Errorf("%s: %d Play", action, n)
			}
			r.comesBack()
			r.s.RunDeferredResume()
			settled()
			if acts, _ := r.rec.snapshot(); !r.silenced() || r.armed() {
				t.Errorf("%s, back on %v: calls %v, armed %v", action, backOn, acts, r.armed())
			}
			if !r.s.standbyStoppedRecently() || !r.s.userStoppedRecently() {
				t.Errorf("%s: another recovery may start the station again", action)
			}
		}
	}
}

// The bus reports the wake 1.1 s after the speaker's log, and the speaker is
// switched off right after that: the wait started again, nothing is pushed.
func TestAnOffKeyRightAfterALateWakeReportIsHeard(t *testing.T) {
	t.Parallel()
	r := newPushRig(t)
	r.s.deferredTimes = &deferredTiming{hold: 400 * time.Millisecond, taken: time.Second}
	r.setAwake(false)
	r.key(-600 * time.Millisecond)
	done := make(chan struct{})
	go func() { defer close(done); r.s.RunDeferredResume() }()
	time.Sleep(200 * time.Millisecond)
	r.comesBack()
	time.Sleep(200 * time.Millisecond)
	r.goesOff()
	r.key(0) // its frame is read after the standby
	<-done
	if acts, uris := r.rec.snapshot(); slices.Contains(uris, boxurl.StreamSlot(1)) || r.armed() {
		t.Errorf("calls %v, armed %v", acts, r.armed())
	}
}

// A key starts something while the speaker is asked what it is on after a
// halted push.
func TestAHaltedDeferredPushLeavesAPlayThatStartsInItsRead(t *testing.T) {
	t.Parallel()
	r := newPushRig(t)
	r.switchesOffDuring("Play")
	read := r.s.boxNowReadFn
	r.s.boxNowReadFn = func(ctx context.Context) (*boxapi.NowPlaying, error) {
		if r.plays() > 0 {
			r.s.NoteUserPlay()
		}
		return read(ctx)
	}
	r.s.RunDeferredResume()
	if acts, _ := r.rec.snapshot(); slices.Contains(acts, "Stop") {
		t.Errorf("calls %v, stopped the user's play", acts)
	}
}

// Another recovery has the station playing by the time the wait is over.
func TestTheDeferredResumeLeavesItsStationWhenItPlaysAlready(t *testing.T) {
	t.Parallel()
	r := newPushRig(t)
	r.box.play(nowPlayingSnapshot{Source: "UPNP", Location: boxurl.StreamSlot(1), PlayStatus: "PLAY_STATE"})
	r.s.RunDeferredResume()
	if acts, _ := r.rec.snapshot(); len(acts) != 0 {
		t.Errorf("calls %v", acts)
	}
}

// A stop asked for in the app while the URI is being set.
func TestAStopDuringTheDeferredPushHolds(t *testing.T) {
	t.Parallel()
	r := newPushRig(t)
	r.once("SetAVTransportURI", r.s.NoteExplicitStop)
	r.s.RunDeferredResume()
	if r.plays() != 0 || r.armed() {
		t.Errorf("%d Play, armed %v after the stop", r.plays(), r.armed())
	}
}

// A standby while the speaker is read, before the push: the power-off handling
// takes it as ever, with its stop latches (#197).
func TestAPowerOffBeforeTheDeferredPushIsLatched(t *testing.T) {
	t.Parallel()
	r := newPushRig(t)
	r.s.ownTransportCmdFn = func() time.Time { return time.Time{} }
	read := r.s.boxNowReadFn
	r.s.boxNowReadFn = func(ctx context.Context) (*boxapi.NowPlaying, error) {
		r.goesOff()
		return read(ctx)
	}
	r.s.RunDeferredResume()
	if _, uris := r.rec.snapshot(); slices.Contains(uris, boxurl.StreamSlot(1)) {
		t.Errorf("pushed %v", uris)
	}
	if !r.s.standbyStoppedRecently() {
		t.Error("the power-off was not latched")
	}
}

// A resumed folder goes the same way: no Play, no second try with its track
// alone, no wake of a speaker that went off, and the folder is kept.
func TestDeferredPushOfAFolderIsWithheldToo(t *testing.T) {
	t.Parallel()
	r := newPushRig(t)
	r.s.queueInZoneFn = func() bool { return false }
	playingFolder(r.s, resumeTracks(5), recentCardCtx{key: "queue:srv:1", name: "All music"})
	r.s.stopQueueForStandby("the box went into standby")
	lp, _ := r.s.play.snapshot()
	r.s.armDeferredResume(lp, time.Now())
	time.Sleep(clockTick)
	var wakes atomic.Int32
	wake := func(context.Context) error { wakes.Add(1); return nil }
	r.s.newPlayWakeFn, r.s.plainWakeFn = wake, wake
	// Off right after the last look at the speaker.
	read := r.s.boxNowReadFn
	r.s.boxNowReadFn = func(ctx context.Context) (*boxapi.NowPlaying, error) {
		np, err := read(ctx)
		r.setAwake(false)
		return np, err
	}
	r.s.RunDeferredResume()
	if n := wakes.Load(); n != 0 {
		t.Errorf("woke the speaker %d times", n)
	}
	acts, uris := r.rec.snapshot()
	if !slices.Equal(acts, []string{"SetAVTransportURI", "Stop", "SetAVTransportURI"}) {
		t.Errorf("calls %v %v, want one URI, then a stop and an empty transport", acts, uris)
	}
	if r.s.queue.isActive() {
		t.Error("the folder still runs")
	}
	if r.s.takeQueueResume(lp.boxURL, lp.ts) == nil {
		t.Error("the folder is lost")
	}
}

// A key on the speaker starts something while the stream is being handed over:
// no Play on top of it when there is still time, and never a stop.
func TestDeferredPushLeavesAPlayThatStartsDuringIt(t *testing.T) {
	t.Parallel()
	for action, plays := range map[string]int{"SetAVTransportURI": 0, "Play": 1} {
		r := newPushRig(t)
		r.once(action, func() {
			time.Sleep(clockTick)
			r.s.NoteUserPlay()
			if action == "Play" {
				r.s.dropDeferredResume("a native station was started")
			}
		})
		r.s.RunDeferredResume()
		acts, _ := r.rec.snapshot()
		if r.plays() != plays || slices.Contains(acts, "Stop") {
			t.Errorf("during %s: calls %v, want %d Play and no Stop", action, acts, plays)
		}
		if r.s.userStoppedRecently() {
			t.Errorf("during %s: the user's play counts as stopped", action)
		}
	}
}

// A standby the bus reports after the last look, before the URI: nothing is sent.
func TestDeferredPushSendsNothingToASpeakerThatJustWentOff(t *testing.T) {
	t.Parallel()
	r := newPushRig(t)
	readAt := time.Now()
	r.s.NoteBoxSourceChanged("INVALID_SOURCE", "STANDBY")
	r.s.boxCmdMu.Lock()
	lp, _ := r.s.play.snapshot()
	r.s.pushDeferredLocked(&deferredResume{boxURL: lp.boxURL}, deferredWake{at: time.Now(), drops: r.s.deferredDropsNow()}, readAt, false)
	r.s.boxCmdMu.Unlock()
	if acts, _ := r.rec.snapshot(); len(acts) != 0 {
		t.Errorf("sent %v", acts)
	}
}

// The speaker answered both calls and never took the stream (ST10, 2027-01-01):
// it is handed over once more, and only when nothing else happened.
func TestAStreamTheSpeakerNeverTookIsHandedOverOnceMore(t *testing.T) {
	t.Parallel()
	playing := nowPlayingSnapshot{Source: "UPNP", Location: boxurl.StreamSlot(1), PlayStatus: "PLAY_STATE"}
	for name, tc := range map[string]struct {
		hooks func(r *pushRig) // before the push
		after func(r *pushRig)
		want  int
	}{
		"never taken":          {want: 2},
		"standing still":       {after: func(r *pushRig) { r.box.play(nowPlayingSnapshot{Source: "UPNP", PlayStatus: "STOP_STATE"}) }, want: 2},
		"playing":              {after: func(r *pushRig) { r.box.play(playing) }, want: 1},
		"AUX chosen":           {after: func(r *pushRig) { r.box.play(nowPlayingSnapshot{Source: "AUX"}) }, want: 1},
		"no answer":            {after: func(r *pushRig) { r.box.play(nowPlayingSnapshot{}) }, want: 1},
		"a key was pressed":    {after: func(r *pushRig) { r.key(0) }, want: 1},
		"a play was asked for": {after: func(r *pushRig) { r.s.noteRequestedPlay() }, want: 1},
		"stopped":              {after: func(r *pushRig) { r.s.NoteExplicitStop() }, want: 1},
		"went to standby":      {after: func(r *pushRig) { r.goesOff() }, want: 1},
		"paused by a group":    {after: func(r *pushRig) { r.s.NoteUserStop() }, want: 1},
		"flapped":              {hooks: func(r *pushRig) { r.key(-time.Minute) }, after: func(r *pushRig) { r.goesOff(); r.comesBack() }, want: 1},
		"a start was claimed":  {after: func(r *pushRig) { r.s.bumpRecallGen() }, want: 1},
		"another station is on record": {after: func(r *pushRig) {
			r.s.play.mu.Lock()
			lp := *r.s.play.last
			lp.ts = time.Now()
			r.s.play.last = &lp
			r.s.play.mu.Unlock()
		}, want: 1},
		"it starts while the group is read": {hooks: func(r *pushRig) {
			r.whenPushed(func() { r.box.play(playing) })
		}, want: 1},
		"it fetches while the group is read": {hooks: func(r *pushRig) {
			var fetched atomic.Pointer[time.Time]
			r.s.streamActivityFn = func() (time.Time, time.Time) {
				if at := fetched.Load(); at != nil {
					return *at, *at
				}
				return time.Time{}, time.Time{}
			}
			r.whenPushed(func() { now := time.Now(); fetched.Store(&now) })
		}, want: 1},
		"taken and dropped again": {hooks: func(r *pushRig) {
			r.s.streamActivityFn = func() (time.Time, time.Time) {
				if !r.pushed.Load() {
					return time.Time{}, time.Time{}
				}
				return time.Now(), time.Now()
			}
		}, want: 1},
		"in a group": {hooks: (*pushRig).joinsAfterPush, want: 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newPushRig(t)
			if tc.hooks != nil {
				tc.hooks(r)
			}
			r.s.RunDeferredResume()
			if r.plays() != 1 {
				t.Fatalf("%d Play", r.plays())
			}
			time.Sleep(clockTick)
			r.pushed.Store(true)
			if tc.after != nil {
				tc.after(r)
			}
			eventually(func() bool { return r.plays() == tc.want })
			settled()
			settled()
			if n := r.plays(); n != tc.want {
				t.Errorf("%d Play, want %d", n, tc.want)
			}
		})
	}
}

// The log says "restored" only once the speaker plays.
func TestRestoredIsLoggedOnlyWhenTheSpeakerPlays(t *testing.T) {
	t.Parallel()
	for _, source := range []string{"UPNP", "INVALID_SOURCE", "AUX"} {
		plays := source == "UPNP"
		r := newPushRig(t)
		var buf lockedBuffer
		r.s.logger = slog.New(slog.NewTextHandler(&buf, nil))
		r.s.RunDeferredResume()
		if strings.Contains(buf.String(), "restored the stream") {
			t.Error("restored before the speaker was asked")
		}
		if plays {
			r.box.play(nowPlayingSnapshot{Source: "UPNP", Location: boxurl.StreamSlot(1), PlayStatus: "PLAY_STATE"})
		} else {
			r.box.play(nowPlayingSnapshot{Source: source})
		}
		eventually(func() bool {
			return strings.Contains(buf.String(), "restored the stream") || strings.Contains(buf.String(), "does not play the stream")
		})
		if got := strings.Contains(buf.String(), "restored the stream"); got != plays {
			t.Errorf("plays %v: restored %v", plays, got)
		}
		if got := strings.Contains(buf.String(), "does not play the stream it was handed"); got == plays {
			t.Errorf("plays %v: failure logged %v", plays, got)
		}
	}
}

// powerOn is both resumes running on one power-on, as the agent starts them.
func (r *pushRig) powerOn(hold time.Duration) {
	r.powerOnWith(hold, func(context.Context, string) (bool, string) { return true, "" })
}

func (r *pushRig) powerOnWith(hold time.Duration, network func(context.Context, string) (bool, string)) {
	timing := productionResumeTiming
	timing.wakeSettle = hold
	r.s.resumeTiming = &timing
	r.s.deferredTimes = &deferredTiming{hold: hold, taken: time.Minute}
	r.s.boxHost = "" // no wake call
	r.s.resumeNetProbeFn = network
	r.s.playStateFn = func() (standby, busy bool) {
		np := r.box.state()
		return np.Source == "STANDBY", false
	}
	r.key(-time.Minute)
	go r.s.RunDeferredResume()
	r.s.ResumeLastPlay()
}

// One power-on, one Play, whichever resume it is for.
func TestOnePowerOnStartsTheStationOnce(t *testing.T) {
	t.Parallel()
	for name, prepare := range map[string]func(s *Server){
		"armed":     func(*Server) {},
		"not armed": func(s *Server) { s.dropDeferredResume("test") },
		"armed too long ago": func(s *Server) {
			s.deferred.armedAt = time.Now().Add(-deferredResumeTTL - time.Hour)
		},
		"armed for an older play": func(s *Server) { s.deferred.capturedTS = s.deferred.capturedTS.Add(-time.Hour) },
	} {
		r := newPushRig(t)
		prepare(r.s)
		r.powerOn(100 * time.Millisecond)
		eventually(func() bool { return r.plays() > 0 })
		time.Sleep(300 * time.Millisecond)
		if n := r.plays(); n != 1 {
			t.Errorf("%s: %d Play", name, n)
		}
	}
}

// Switched on and 1.5 s later off again with nothing armed: the power-on resume
// waits like the other one, and a push that meets the standby ends.
func TestAQuickOffMeetsNoPowerOnResume(t *testing.T) {
	t.Parallel()
	r := newPushRig(t)
	r.s.dropDeferredResume("test")
	r.powerOn(500 * time.Millisecond)
	time.Sleep(300 * time.Millisecond)
	r.s.NoteBoxSourceChanged("UPNP", "INVALID_SOURCE") // the wait starts again
	time.Sleep(350 * time.Millisecond)
	r.goesOff() // past a wait that had not
	time.Sleep(800 * time.Millisecond)
	if acts, _ := r.rec.snapshot(); slices.Contains(acts, "SetAVTransportURI") {
		t.Errorf("calls %v", acts)
	}

	r = newPushRig(t)
	r.s.dropDeferredResume("test")
	r.once("SetAVTransportURI", func() { time.Sleep(clockTick); r.goesOff(); r.comesBack() })
	r.powerOn(50 * time.Millisecond)
	eventually(r.silenced)
	time.Sleep(200 * time.Millisecond)
	if acts, _ := r.rec.snapshot(); !r.silenced() || r.plays() != 0 {
		t.Errorf("calls %v, want no Play and an empty transport", acts)
	}
}

// The speaker fetches the station already, buffering and not yet playing. Bare
// buffering can be the firmware stuck on its last selection.
func TestTheDeferredResumeLeavesAStationThatIsBeingFetched(t *testing.T) {
	t.Parallel()
	buffering := nowPlayingSnapshot{Source: "UPNP", Location: boxurl.StreamSlot(1), PlayStatus: "BUFFERING_STATE"}
	for _, tc := range []struct {
		fetched bool
		on      nowPlayingSnapshot
		plays   int
	}{
		{true, buffering, 0},
		{false, buffering, 1},
		{true, nowPlayingSnapshot{Source: "INVALID_SOURCE"}, 1}, // fetched and closed again
		{true, nowPlayingSnapshot{Source: "UPNP", PlayStatus: "STOP_STATE"}, 1},
	} {
		r := newPushRig(t)
		r.box.play(tc.on)
		at := time.Now().Add(-time.Hour)
		if tc.fetched {
			at = time.Now().Add(time.Minute)
		}
		r.s.streamActivityFn = func() (time.Time, time.Time) { return at, time.Time{} }
		r.s.RunDeferredResume()
		if n := r.plays(); n != tc.plays {
			t.Errorf("fetched %v, on %s: %d Play, want %d", tc.fetched, tc.on.Source, n, tc.plays)
		}
	}
}

// The speaker's log reports the wake long before the bus: the resume has looked
// and found standby by then, and runs once more on the bus's report.
func TestTheDeferredResumeRunsOnALateBusReport(t *testing.T) {
	t.Parallel()
	r := newPushRig(t)
	r.setAwake(false)
	r.s.RunDeferredResume()
	if r.plays() != 0 || !r.armed() {
		t.Fatalf("%d Play, armed %v; want it kept", r.plays(), r.armed())
	}
	r.comesBack()
	eventually(func() bool { return r.plays() > 0 })
	settled()
	if n := r.plays(); n == 0 || r.armed() {
		t.Errorf("%d Play, armed %v; want the station", n, r.armed())
	}
}

// Switched off while the network is checked, which can take seconds on its own.
func TestPowerOnResumeHearsASwitchOffDuringTheNetworkCheck(t *testing.T) {
	t.Parallel()
	r := newPushRig(t)
	r.s.dropDeferredResume("test")
	r.powerOnWith(20*time.Millisecond, func(context.Context, string) (bool, string) {
		time.Sleep(clockTick)
		r.goesOff()
		r.s.NoteUserStop()
		r.comesBack() // whatever the speaker reads afterwards
		return true, ""
	})
	time.Sleep(500 * time.Millisecond)
	if acts, _ := r.rec.snapshot(); len(acts) != 0 || !r.s.userStoppedRecently() {
		t.Errorf("calls %v, stop still known %v", acts, r.s.userStoppedRecently())
	}
}

// A stop right before the wake is the power-off bounce, also when the wait
// outlasts the window the stop guards look back.
func TestPowerOnResumeRemembersAStopFromBeforeItsWait(t *testing.T) {
	t.Parallel()
	var almostOver time.Time
	for name, stop := range map[string]func(s *Server){
		"standby": func(s *Server) {
			s.standbyStop.mu.Lock()
			s.standbyStop.lastStop = almostOver
			s.standbyStop.mu.Unlock()
		},
		"stop": func(s *Server) { s.lastUserStopMu.Lock(); s.lastUserStop = almostOver; s.lastUserStopMu.Unlock() },
	} {
		r := newPushRig(t)
		r.s.dropDeferredResume("test")
		almostOver = time.Now().Add(-5700 * time.Millisecond)
		stop(r.s)
		r.powerOn(500 * time.Millisecond)
		time.Sleep(900 * time.Millisecond)
		if acts, _ := r.rec.snapshot(); len(acts) != 0 {
			t.Errorf("%s: calls %v", name, acts)
		}
	}
}

// The bus reconnects during the wake: the reconnect recovery and the other
// resumes start the station once, whichever of them is first.
func TestAReconnectDuringTheWakeStartsTheStationOnce(t *testing.T) {
	t.Parallel()
	aheadOfTheClock := func(r *pushRig) {
		r.s.play.mu.Lock()
		r.s.play.lastResumeAt = time.Now().Add(time.Hour)
		r.s.play.mu.Unlock()
	}
	firstPushFails := func(r *pushRig) { r.failNext.Store(1) }
	const before, after = 1500 * time.Millisecond, 2500 * time.Millisecond // the recovery looks after 2 s
	for name, tc := range map[string]struct {
		armed   bool
		hold    time.Duration
		prepare func(r *pushRig)
	}{
		"armed":                        {armed: true, hold: 200 * time.Millisecond},
		"the power-on resume first":    {hold: before},
		"the reconnect recovery first": {hold: after},
		// Saved before a power cut, and the clock starts in the past.
		"the last resume's saved stamp is ahead of the clock": {hold: before, prepare: aheadOfTheClock},
		"the power-on resume fails":                           {hold: before, prepare: firstPushFails},
		"the reconnect recovery fails":                        {hold: after, prepare: firstPushFails},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newPushRig(t)
			if !tc.armed {
				r.s.dropDeferredResume("test")
			}
			if tc.prepare != nil {
				tc.prepare(r)
			}
			r.powerOn(tc.hold)
			r.s.RecoverAfterReconnect()
			time.Sleep(3500 * time.Millisecond)
			if n := r.plays(); n != 1 {
				t.Errorf("%d Play", n)
			}
		})
	}
}
