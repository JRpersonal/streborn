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
	// standbys counts the requests to switch the speaker off.
	standbys atomic.Int32
	wokeAt   time.Time
	// pushed is set once the first push is over. The speaker's hooks are set
	// before it, so what they say afterwards depends on it.
	pushed atomic.Bool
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
		r.rec.ServeHTTP(w, req)
	}))
	t.Cleanup(srv.Close)
	r.s.renderer = &upnp.Renderer{ControlURL: srv.URL, Client: srv.Client()}
	r.s.sleepStandbyFn = func(context.Context, string) error { r.standbys.Add(1); return nil }
	r.s.ownTransportCmdFn = time.Now
	r.s.deferredTimes = &testDeferredTiming
	r.box.item = nowPlayingSnapshot{Source: "INVALID_SOURCE"}
	r.box.awake = true
	// The switch-on's own key came just before.
	r.wokeAt = time.Now()
	switchOnKey := r.wokeAt.Add(-600 * time.Millisecond)
	r.s.userActivityFn = func() time.Time { return switchOnKey }
	r.s.NoteUserActivity(switchOnKey)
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

// secondKey is the frame of another key, as late as the measured one.
func (r *pushRig) secondKey() { r.s.NoteUserActivity(r.wokeAt.Add(2500 * time.Millisecond)) }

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

// testDeferredTiming is short enough to wait for.
var testDeferredTiming = deferredTiming{lateKey: 300 * time.Millisecond, settle: 100 * time.Millisecond, taken: 300 * time.Millisecond}

// settled outlasts the decision after a halted push, and a second one.
func settled() { time.Sleep(testDeferredTiming.lateKey + 200*time.Millisecond) }

// eventually waits for cond on a loaded machine.
func eventually(cond func() bool) {
	for deadline := time.Now().Add(5 * time.Second); !cond() && time.Now().Before(deadline); {
		time.Sleep(5 * time.Millisecond)
	}
}

// longStandby makes the last standby one that took longer than a flap.
func (r *pushRig) longStandby() {
	r.s.deferredMu.Lock()
	r.s.deferredLeftAt = r.s.deferredLeftAt.Add(2 * time.Second)
	r.s.deferredMu.Unlock()
}

// Off and back on by the push, in every order the second key's frame can come
// in: the speaker ends silent and stays silent. As short as a flap, the standby
// is not proof enough to switch it off.
func TestASwitchOffDuringTheDeferredPushEndsSilent(t *testing.T) {
	t.Parallel()
	for _, action := range []string{"SetAVTransportURI", "Play"} {
		for name, order := range map[string]func(r *pushRig) (during, after func()){
			"key frame during the push": func(r *pushRig) (func(), func()) {
				return func() { r.goesOff(); r.comesBack(); r.secondKey() }, func() {}
			},
			"key frame before the standby": func(r *pushRig) (func(), func()) {
				return func() { r.secondKey(); r.goesOff(); r.comesBack() }, func() {}
			},
			"key frame after the push": func(r *pushRig) (func(), func()) {
				return func() { r.goesOff(); r.comesBack() }, r.secondKey
			},
			"back on after the push, then the key frame": func(r *pushRig) (func(), func()) {
				return r.goesOff, func() { r.comesBack(); r.s.RunDeferredResume(); r.secondKey() }
			},
			"no key frame, back on after two seconds": func(r *pushRig) (func(), func()) {
				return func() {
					r.goesOff()
					r.comesBack()
					r.longStandby()
				}, func() {}
			},
			"no key frame, stays off": func(r *pushRig) (func(), func()) {
				return r.goesOff, func() {}
			},
		} {
			r := newPushRig(t)
			during, after := order(r)
			r.once(action, during)
			r.s.RunDeferredResume()
			plays := r.plays()
			if action == "SetAVTransportURI" && plays != 0 {
				t.Errorf("%s, %s: Play was sent", action, name)
			}
			after()
			if strings.HasSuffix(name, "key frame") && r.armed() {
				t.Errorf("%s, %s: the key did not end the resume at once", action, name)
			}
			settled()
			if !r.silenced() || r.plays() != plays || r.armed() {
				acts, _ := r.rec.snapshot()
				t.Errorf("%s, %s: calls %v, armed %v, want it silent for good", action, name, acts, r.armed())
			}
			if !r.s.standbyStoppedRecently() || !r.s.userStoppedRecently() {
				t.Errorf("%s, %s: another recovery may start the station again", action, name)
			}
			if r.standbys.Load() != 0 {
				t.Errorf("%s, %s: STR switched the speaker off", action, name)
			}
		}
	}
}

// The firmware's own flap during the push, with no key but the one that
// switched the speaker on: the station comes back, once, and not before a late
// key frame would have come.
func TestAFlapDuringTheDeferredPushBringsTheStationBack(t *testing.T) {
	t.Parallel()
	r := newPushRig(t)
	flap := func() { r.goesOff(); r.comesBack() }
	r.once("SetAVTransportURI", flap)
	r.s.RunDeferredResume()
	r.s.RunDeferredResume() // the syslog's report of the same wake
	if r.plays() != 0 || !r.armed() {
		t.Fatalf("%d Play, armed %v; want it to wait", r.plays(), r.armed())
	}
	r.once("SetAVTransportURI", func() {})
	for deadline := time.Now().Add(3 * time.Second); r.plays() == 0 && time.Now().Before(deadline); {
		time.Sleep(5 * time.Millisecond)
	}
	if r.plays() != 1 || r.silenced() {
		acts, _ := r.rec.snapshot()
		t.Errorf("calls %v, want the station back", acts)
	}

	// One that flaps every time is let go.
	r = newPushRig(t)
	r.always("Play", func() { r.goesOff(); r.comesBack() })
	r.s.RunDeferredResume()
	eventually(func() bool { return r.plays() == 2 })
	settled()
	if r.plays() != 2 || r.armed() || !r.silenced() {
		t.Errorf("%d Play, armed %v; want two tries and silence", r.plays(), r.armed())
	}
}

// Without any key signal a standby cannot be told from a switch-off.
func TestAStandbyDuringTheDeferredPushWithoutKeySignalEndsIt(t *testing.T) {
	t.Parallel()
	r := newPushRig(t)
	r.s.userActivityFn = func() time.Time { return time.Time{} }
	r.once("Play", func() {
		r.setAwake(false)
		r.s.NoteBoxSourceChanged("INVALID_SOURCE", "STANDBY")
		r.comesBack()
	})
	r.s.RunDeferredResume()
	// The power-off handling empties the transport beside it, in any order.
	if acts, _ := r.rec.snapshot(); r.armed() || !slices.Contains(acts, "Stop") || acts[len(acts)-1] == "Play" {
		t.Errorf("armed %v, calls %v", r.armed(), acts)
	}
}

// A key only the speaker's log named counts as the second one too.
func TestAKeyOnlyTheLogNamedEndsTheFlapsResume(t *testing.T) {
	t.Parallel()
	r := newPushRig(t)
	var key atomic.Pointer[time.Time]
	key.Store(&r.wokeAt)
	r.s.userActivityFn = func() time.Time { return *key.Load() }
	r.once("Play", func() { r.goesOff(); r.comesBack() })
	r.s.RunDeferredResume()
	late := r.wokeAt.Add(2500 * time.Millisecond)
	key.Store(&late)
	settled()
	if r.plays() != 1 || r.armed() {
		t.Errorf("%d Play, armed %v; want it ended", r.plays(), r.armed())
	}
}

// Keys after the push has gone through, and a standby then, are nothing of the
// resume's: volume, AUX, off and on again.
func TestTheDeferredPushIsOverWhenItReturns(t *testing.T) {
	t.Parallel()
	r := newPushRig(t)
	r.s.RunDeferredResume()
	before, _ := r.rec.snapshot()
	r.secondKey()
	r.s.NoteBoxSourceChanged("UPNP", "STANDBY")
	r.secondKey()
	r.s.NoteBoxSourceChanged("STANDBY", "UPNP")
	r.secondKey()
	time.Sleep(200 * time.Millisecond)
	if after, _ := r.rec.snapshot(); !slices.Equal(before, after) || r.standbys.Load() != 0 {
		t.Errorf("calls %v, standbys %d; want nothing after %v", after, r.standbys.Load(), before)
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

// A stop in the app is no switch-off, whatever standby came before the push.
func TestAStopDuringTheDeferredPushSwitchesNothingOff(t *testing.T) {
	t.Parallel()
	r := newPushRig(t)
	r.s.userActivityFn = func() time.Time { return r.wokeAt.Add(-time.Minute) }
	r.s.NoteBoxSourceChanged("UPNP", "STANDBY")
	r.s.NoteBoxSourceChanged("STANDBY", "INVALID_SOURCE")
	r.longStandby()
	time.Sleep(clockTick)
	r.once("SetAVTransportURI", func() { r.s.NoteExplicitStop(); r.secondKey() })
	r.s.RunDeferredResume()
	settled()
	if n := r.standbys.Load(); n != 0 {
		t.Errorf("switched off %d times", n)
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

// The second measured order: the URI alone woke the speaker 2.5 s after it went
// to standby, and the second key's frame came with it. It is put back.
func TestASpeakerTheDeferredPushWokeIsPutBackToStandby(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		hooks func(r *pushRig) // before the push
		spoil func(r *pushRig) // after the push
		want  int32
	}{
		"the measured order":          {want: 1},
		"the log names the power key": {hooks: func(r *pushRig) { r.s.keySinceFn = func(time.Time) (string, bool) { return "POWER", true } }, want: 1},
		"the log names another key":   {hooks: func(r *pushRig) { r.s.keySinceFn = func(time.Time) (string, bool) { return "VOLUME_UP", true } }},
		"on again, or any third key":  {spoil: func(r *pushRig) { r.s.NoteUserActivity(r.wokeAt.Add(3500 * time.Millisecond)) }},
		"a frame still waits":         {hooks: func(r *pushRig) { r.s.framesWaitingFn = func(time.Time) bool { return true } }},
		"a key played something":      {spoil: func(r *pushRig) { r.s.NoteUserPlay() }},
		"a play was asked for":        {spoil: func(r *pushRig) { r.s.noteRequestedPlay() }},
		"on AUX":                      {spoil: func(r *pushRig) { r.box.play(nowPlayingSnapshot{Source: "AUX"}) }},
		"on a station of its own": {spoil: func(r *pushRig) {
			r.box.play(nowPlayingSnapshot{Source: "LOCAL_INTERNET_RADIO", PlayStatus: "PLAY_STATE"})
		}},
		"off again by itself": {spoil: func(r *pushRig) { r.setAwake(false) }},
		"in a group":          {hooks: (*pushRig).joinsAfterPush},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newPushRig(t)
			if tc.hooks != nil {
				tc.hooks(r)
			}
			r.once("SetAVTransportURI", func() {
				r.goesOff()
				r.comesBack()
				r.longStandby()
				r.secondKey()
			})
			r.s.RunDeferredResume()
			time.Sleep(clockTick)
			r.pushed.Store(true)
			if tc.spoil != nil {
				tc.spoil(r)
			}
			if tc.want > 0 {
				eventually(func() bool { return r.standbys.Load() == tc.want })
			}
			settled()
			if n := r.standbys.Load(); n != tc.want {
				t.Errorf("switched off %d times, want %d", n, tc.want)
			}
			if r.plays() != 0 || r.armed() {
				t.Errorf("%d Play, armed %v", r.plays(), r.armed())
			}
		})
	}
}

// A key long after the standby is not the one behind it: the decision was made.
func TestAKeyAfterTheLateKeyWindowSwitchesNothingOff(t *testing.T) {
	t.Parallel()
	r := newPushRig(t)
	r.once("SetAVTransportURI", func() { r.goesOff(); r.comesBack(); r.longStandby() })
	r.s.RunDeferredResume()
	settled()
	r.secondKey()
	settled()
	if r.standbys.Load() != 0 || r.plays() != 0 {
		t.Errorf("standbys %d, %d Play; want it left silent", r.standbys.Load(), r.plays())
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
	r.s.pushDeferredLocked(&deferredResume{boxURL: lp.boxURL}, deferredWake{at: r.wokeAt, drops: r.s.deferredDropsNow()}, readAt, false)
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
		"a key was pressed":    {after: (*pushRig).secondKey, want: 1},
		"a play was asked for": {after: func(r *pushRig) { r.s.noteRequestedPlay() }, want: 1},
		"stopped":              {after: func(r *pushRig) { r.s.NoteExplicitStop() }, want: 1},
		"went to standby":      {after: func(r *pushRig) { r.goesOff() }, want: 1},
		"paused by a group":    {after: func(r *pushRig) { r.s.NoteUserStop() }, want: 1},
		"flapped": {func(r *pushRig) {
			// Its key is long ago: nothing but the standby itself speaks.
			r.s.userActivityFn = func() time.Time { return r.wokeAt.Add(-time.Minute) }
		}, func(r *pushRig) { r.goesOff(); r.comesBack() }, 1},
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
