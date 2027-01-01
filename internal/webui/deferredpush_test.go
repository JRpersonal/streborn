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
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
	"github.com/JRpersonal/streborn/internal/upnp"
)

// pushRig is a deferredRig that is switched on and whose renderer calls can be
// interrupted.
type pushRig struct {
	*deferredRig
	// during runs while the speaker answers the named call.
	during map[string]func()
	offs   atomic.Int32
}

func newPushRig(t *testing.T) *pushRig {
	t.Helper()
	r := &pushRig{deferredRig: newDeferredRig(t), during: map[string]func(){}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if do := r.during[strings.Trim(req.Header.Get("SOAPACTION")[strings.Index(req.Header.Get("SOAPACTION"), "#")+1:], `"`)]; do != nil {
			do()
		}
		r.rec.ServeHTTP(w, req)
	}))
	t.Cleanup(srv.Close)
	r.s.renderer = &upnp.Renderer{ControlURL: srv.URL, Client: srv.Client()}
	r.s.sleepReadSourceFn = func(context.Context, string) string { return r.box.state().Source }
	r.s.sleepStandbyFn = func(context.Context, string) error {
		r.offs.Add(1)
		r.setAwake(false)
		return nil
	}
	// The switch-on and its key were a moment ago.
	keyAt := time.Now()
	r.s.userActivityFn = func() time.Time { return keyAt }
	r.s.ownTransportCmdFn = time.Now
	r.box.item = nowPlayingSnapshot{Source: "INVALID_SOURCE"}
	r.box.awake = true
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

// comesBack is the push taking effect on the sleeping speaker.
func (r *pushRig) comesBack() {
	r.setAwake(true)
	r.s.NoteBoxSourceChanged("STANDBY", "UPNP")
}

// once makes do run on the first call of action only.
func (r *pushRig) once(action string, do func()) {
	var ran atomic.Bool
	r.during[action] = func() {
		if !ran.Swap(true) {
			do()
		}
	}
}

func (r *pushRig) lateKey() { r.s.NoteUserActivity(time.Now().Add(deferredSwitchOnKeyLag)) }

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

func (r *pushRig) waitOffs(t *testing.T, want int32) {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); r.offs.Load() < want && time.Now().Before(deadline); {
		time.Sleep(5 * time.Millisecond)
	}
	if want == 0 {
		time.Sleep(2 * deferredKeySettle)
	}
	if n := r.offs.Load(); n != want {
		t.Errorf("put to standby %d times, want %d", n, want)
	}
}

// The edge comes while the URI is being set: no Play. What was sent still wakes
// the speaker, and the key frame, read late, puts it back.
func TestDeferredPushWithholdsPlayWhenTheSpeakerWentOff(t *testing.T) {
	t.Parallel()
	r := newPushRig(t)
	r.once("SetAVTransportURI", func() { r.goesOff(); r.comesBack() })
	r.s.RunDeferredResume()
	if r.plays() != 0 || !r.silenced() {
		acts, _ := r.rec.snapshot()
		t.Errorf("calls %v, want no Play and an empty transport", acts)
	}
	if r.armed() || !r.s.standbyStoppedRecently() {
		t.Error("another recovery may still start the station again")
	}
	r.waitOffs(t, 0)
	r.lateKey()
	r.waitOffs(t, 1)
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

// The edge comes while Play is under way: the measured order.
func TestDeferredPushIsUndoneWhenTheSpeakerWentOffDuringPlay(t *testing.T) {
	t.Parallel()
	for _, key := range []bool{true, false} {
		r := newPushRig(t)
		r.once("Play", func() {
			r.goesOff()
			r.comesBack()
			if key {
				r.lateKey()
			}
		})
		r.s.RunDeferredResume()
		if !r.silenced() {
			acts, _ := r.rec.snapshot()
			t.Errorf("key %v: calls %v, want it silenced", key, acts)
		}
		want := int32(0)
		if key {
			want = 1
		}
		r.waitOffs(t, want)
	}
}

// A switch-off right after the push, its key frame before or after the edge.
func TestASwitchOffRightAfterTheDeferredPushHolds(t *testing.T) {
	t.Parallel()
	for _, keyFirst := range []bool{true, false} {
		r := newPushRig(t)
		r.s.RunDeferredResume()
		if keyFirst {
			r.lateKey()
		}
		r.goesOff()
		r.comesBack()
		if !keyFirst {
			r.lateKey()
		}
		r.waitOffs(t, 1)
		if !r.silenced() {
			t.Errorf("key first %v: not silenced", keyFirst)
		}
	}
}

// The speaker reads standby when the switch-off is recognised, and the push
// wakes it only then: once more off, and no third time.
func TestASpeakerThePushWakesAfterTheSwitchOffGoesBack(t *testing.T) {
	t.Parallel()
	r := newPushRig(t)
	r.once("SetAVTransportURI", func() {
		r.goesOff()
		r.lateKey()
		r.comesBack() // before the look: does not use the second try up
		r.setAwake(false)
	})
	r.s.RunDeferredResume()
	r.waitOffs(t, 0)
	r.comesBack()
	r.waitOffs(t, 1)
	r.comesBack()
	time.Sleep(2 * deferredKeySettle)
	r.waitOffs(t, 1)
}

// The firmware's own flap right after the push, with no key but the one that
// switched the speaker on, leaves the station alone.
func TestAFlapAfterTheDeferredPushIsNoSwitchOff(t *testing.T) {
	t.Parallel()
	r := newPushRig(t)
	r.s.RunDeferredResume()
	r.s.NoteUserActivity(time.Now()) // the switch-on's own frame, read late
	r.goesOff()
	r.comesBack()
	r.waitOffs(t, 0)
	if r.plays() != 1 || r.silenced() {
		acts, _ := r.rec.snapshot()
		t.Errorf("calls %v, want the station left playing", acts)
	}
}

// A preset key after a flap: its frame looks like the power key's.
func TestAPlayAfterTheFlapIsNotSwitchedOff(t *testing.T) {
	t.Parallel()
	r := newPushRig(t)
	r.s.RunDeferredResume()
	r.goesOff()
	r.comesBack()
	r.lateKey()
	time.Sleep(clockTick)
	r.s.NoteUserPlay()
	r.waitOffs(t, 0)
	if r.silenced() {
		t.Error("the user's play was stopped")
	}
}

// A stop asked for in the app while the URI is being set.
func TestAStopDuringTheDeferredPushHolds(t *testing.T) {
	t.Parallel()
	r := newPushRig(t)
	r.once("SetAVTransportURI", r.s.NoteExplicitStop)
	r.s.RunDeferredResume()
	if r.plays() != 0 {
		t.Error("played after the stop")
	}
}

// The watch ends with the push: a later switch-off and any other push are read
// as before.
func TestTheDeferredPushWatchEnds(t *testing.T) {
	t.Parallel()
	r := newPushRig(t)
	if r.s.deferredPushStandby() {
		t.Error("watching without a push")
	}
	r.s.RunDeferredResume()
	r.s.deferredPush.mu.Lock()
	r.s.deferredPush.returned = time.Now().Add(-ownPushFlipWindow - time.Second)
	r.s.deferredPush.mu.Unlock()
	if r.s.deferredPushStandby() {
		t.Error("still watching after the push has settled")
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

// The standby is known from the speaker's log alone, the bus said nothing.
func TestDeferredPushCountsAStandbyOnlyTheLogReported(t *testing.T) {
	t.Parallel()
	r := newPushRig(t)
	r.once("SetAVTransportURI", r.s.HandleEnterStandby)
	r.s.RunDeferredResume()
	if r.plays() != 0 {
		t.Error("played after the standby")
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
