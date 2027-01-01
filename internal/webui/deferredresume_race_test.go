// A play that woke the speaker, or came in while it woke, against the deferred
// resume. Field sequence (ST10, 2027-01-01), a radio key started from the app
// on a speaker in standby whose last source was UPNP:
//
//	+0.0 s  the recall wakes the speaker and holds the command lock
//	+2.9 s  source STANDBY -> UPNP, the deferred resume runs and finds nothing newer
//	+5.2 s  the recall starts the station natively, source LOCAL_INTERNET_RADIO
//	+5.5 s  the deferred resume gets the lock and pushes the station over UPnP
//	+10.6 s source INVALID_SOURCE, silence for eight seconds

package webui

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
	"github.com/JRpersonal/streborn/internal/boxurl"
	"github.com/JRpersonal/streborn/internal/presets"
	"github.com/JRpersonal/streborn/internal/upnp"
)

// deferredRig is a sleeping speaker with an armed deferred resume of key 1's
// station.
type deferredRig struct {
	s       *Server
	rec     *uriRecorder
	box     *fakeWakingBox
	selects atomic.Int32
	// zoneReads and boxReads count what the resume (and a recall) asked the
	// speaker.
	zoneReads, boxReads atomic.Int32
	// asked is closed once the resume has read the group, the last thing it
	// does before it waits for the command lock.
	asked    chan struct{}
	askOnce  sync.Once
	finished chan struct{}
}

// A host:port is not a bare host: whatever has no seam fails at once.
func newDeferredRig(t *testing.T) *deferredRig { return newDeferredRigAt(t, "127.0.0.1:1") }

func newDeferredRigAt(t *testing.T, host string) *deferredRig {
	t.Helper()
	r := &deferredRig{rec: &uriRecorder{}, box: &fakeWakingBox{level: 5},
		asked: make(chan struct{}), finished: make(chan struct{})}
	s, _ := newPlayTestServer(t)
	r.s = s
	srv := httptest.NewServer(r.rec)
	t.Cleanup(srv.Close)
	s.renderer = &upnp.Renderer{ControlURL: srv.URL, Client: srv.Client()}
	s.boxHost = host
	// Alone, so a play on record starts no group panel round beside the test.
	s.zoneKnown = true
	if err := s.presets.SetSlot(presets.Preset{Slot: 1, Name: "Station", Type: "radio", StreamURL: "http://radio.example/live.mp3"}); err != nil {
		t.Fatal(err)
	}
	s.boxNowReadFn = func(context.Context) (*boxapi.NowPlaying, error) {
		r.boxReads.Add(1)
		return scriptSnapshot(r.box.state())
	}
	s.quietWakeNowPlayingFn = func(context.Context, string) nowPlayingSnapshot { return r.box.state() }
	s.ownVolumeFn = func(context.Context) (boxapi.Volume, error) { return boxapi.Volume{Target: 5, Actual: 5}, nil }
	s.ownLevelSetFn = func(context.Context, int) error { return nil }
	s.newPlayRestoreT = &newPlayRestoreTiming{wait: 50 * time.Millisecond, poll: 5 * time.Millisecond}
	s.fetchZoneFn = func(context.Context, string) (boxapi.Zone, error) {
		r.zoneReads.Add(1)
		r.askOnce.Do(func() { close(r.asked) })
		return boxapi.Zone{}, nil
	}
	s.nativePresetLocator = func(string, string, string) string { return "/station?data=new" }
	s.selectFn = func(context.Context, string) error {
		r.selects.Add(1)
		r.box.play(nowPlayingSnapshot{Source: "LOCAL_INTERNET_RADIO", Location: "/station?data=new", PlayStatus: "BUFFERING_STATE"})
		return nil
	}
	s.setLastPlay(boxurl.StreamSlot(1), "Station", "", "")
	lp, _ := s.play.snapshot()
	s.armDeferredResume(lp, time.Now())
	time.Sleep(clockTick)
	return r
}

// wake is the speaker leaving standby: it offers its last UPnP selection,
// cannot start it, and the gabbo edge runs the deferred resume. It returns
// once the resume stands in front of the command lock or is through.
func (r *deferredRig) wake() {
	r.box.mu.Lock()
	r.box.awake = true
	r.box.item = nowPlayingSnapshot{Source: "INVALID_SOURCE"}
	r.box.mu.Unlock()
	go func() {
		defer close(r.finished)
		r.s.RunDeferredResume()
	}()
	select {
	case <-r.finished:
	case <-r.asked:
		time.Sleep(50 * time.Millisecond)
	}
}

func (r *deferredRig) wait(t *testing.T) {
	t.Helper()
	select {
	case <-r.finished:
	case <-time.After(10 * time.Second):
		t.Fatal("the deferred resume did not finish")
	}
}

func (r *deferredRig) armed() bool {
	r.s.deferredMu.Lock()
	defer r.s.deferredMu.Unlock()
	return r.s.deferred != nil
}

func (r *deferredRig) playKeyOne(t *testing.T) {
	t.Helper()
	w := httptest.NewRecorder()
	r.s.handlePlaySlot(w, httptest.NewRequest(http.MethodPost, "/api/play/1", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("recall answered %d: %s", w.Code, w.Body.String())
	}
}

func (r *deferredRig) wantOnlyTheNativeStart(t *testing.T) {
	t.Helper()
	if got := pushed(r.rec); len(got) != 0 {
		t.Errorf("the deferred resume pushed %v on top of the station the user started", got)
	}
	if n := r.selects.Load(); n != 1 {
		t.Errorf("%d native starts, want 1", n)
	}
}

// The measured sequence.
func TestDeferredResumeLeavesAnAppKeyThatWokeTheSpeaker(t *testing.T) {
	t.Parallel()
	r := newDeferredRig(t)
	r.s.newPlayWakeFn = func(context.Context) error { r.wake(); return nil }
	r.playKeyOne(t)
	r.wait(t)
	r.wantOnlyTheNativeStart(t)
}

// The same when nothing says the wake was STR's: the speaker did not answer
// before it, so the recall took the plain wake. The recall has recorded its
// play by the time the resume gets the command lock.
func TestDeferredResumeLooksAgainUnderTheCommandLock(t *testing.T) {
	t.Parallel()
	r := newDeferredRig(t)
	read, silent := r.s.boxNowReadFn, scriptNowPlayingUnreadable()
	var answers atomic.Bool
	r.s.boxNowReadFn = func(ctx context.Context) (*boxapi.NowPlaying, error) {
		if answers.Load() {
			return read(ctx)
		}
		return silent(ctx)
	}
	r.s.plainWakeFn = func(context.Context) error {
		answers.Store(true)
		r.wake()
		return nil
	}
	// The speaker itself gives nothing away, so only STR's own record can.
	var readsAtSelect int32
	r.s.selectFn = func(context.Context, string) error {
		r.selects.Add(1)
		readsAtSelect = r.boxReads.Load()
		return nil
	}
	r.playKeyOne(t)
	r.wait(t)
	r.wantOnlyTheNativeStart(t)
	if n := r.boxReads.Load(); n != readsAtSelect {
		t.Errorf("the speaker was read %d times after the station started: the record under the lock did not decide", n-readsAtSelect)
	}
}

// Switched on by hand, nothing else asked for: the station comes back, once.
func TestDeferredResumeStillRunsOnAPlainSwitchOn(t *testing.T) {
	t.Parallel()
	for name, item := range map[string]nowPlayingSnapshot{
		"gave its stream up":      {Source: "INVALID_SOURCE"},
		"still trying its stream": {Source: "UPNP", Location: boxurl.StreamSlot(1), PlayStatus: "BUFFERING_STATE"},
		"its radio source, still": {Source: "LOCAL_INTERNET_RADIO", Location: "/station?data=x", PlayStatus: "STOP_STATE"},
		"another stream, silent":  {Source: "UPNP", Location: "http://192.0.2.50/x.flac", PlayStatus: "STOP_STATE"},
		"does not answer":         {},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newDeferredRig(t)
			r.box.awake, r.box.item = true, item
			r.s.RunDeferredResume()
			if got := pushed(r.rec); len(got) != 1 || got[0] != boxurl.StreamSlot(1) {
				t.Fatalf("pushes %v, want the dropped station once", got)
			}
			r.s.RunDeferredResume()
			if got := pushed(r.rec); len(got) != 1 {
				t.Fatalf("a second wake pushed again: %v", got)
			}
		})
	}
}

// Whatever started or asked for something newer, before the resume's decision
// or while it waits for the command lock, the resume leaves it alone.
func TestDeferredResumeStandsDownForAnythingNewer(t *testing.T) {
	t.Parallel()
	newer := map[string]func(s *Server){
		"a key on the speaker, pressed":      (*Server).NoteUserPlay,
		"a play from outside, pushing":       func(s *Server) { s.NoteUserPlay(); s.noteRequestedPlay() },
		"a play on record, the same station": func(s *Server) { s.setLastPlay(boxurl.StreamSlot(1), "Station", "", "") },
		"the Spotify app":                    func(s *Server) { s.NoteSpotifyAppPlay(boxurl.SpotifySlot(0)) },
		"a play without a record (Pandora key)": func(s *Server) {
			s.NoteUserPlay()
			s.bumpRecallGen()
		},
		"switched off again": (*Server).NoteUserStop,
		"a group operation":  func(s *Server) { s.groupWake.noteEpisode(time.Minute) },
	}
	for name, do := range newer {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			t.Run("before the wake", func(t *testing.T) {
				r := newDeferredRig(t)
				do(r.s)
				r.wake()
				r.wait(t)
				if got := pushed(r.rec); len(got) != 0 {
					t.Errorf("pushed %v", got)
				}
				// Known at the door: nothing is asked and nothing is
				// waited for.
				if n := r.zoneReads.Load() + r.boxReads.Load(); n != 0 {
					t.Errorf("asked the speaker %d times first", n)
				}
			})
			t.Run("while it waits for the lock", func(t *testing.T) {
				r := newDeferredRig(t)
				r.s.boxCmdMu.Lock()
				r.wake()
				do(r.s)
				r.s.boxCmdMu.Unlock()
				r.wait(t)
				if got := pushed(r.rec); len(got) != 0 {
					t.Errorf("pushed %v", got)
				}
				if n := r.zoneReads.Load() + r.boxReads.Load(); n != 1 {
					t.Errorf("%d reads, want the one group read from before the lock", n)
				}
			})
			t.Run("while it reads the speaker", func(t *testing.T) {
				r := newDeferredRig(t)
				read := r.s.boxNowReadFn
				r.s.boxNowReadFn = func(ctx context.Context) (*boxapi.NowPlaying, error) {
					do(r.s)
					return read(ctx)
				}
				r.wake()
				r.wait(t)
				if got := pushed(r.rec); len(got) != 0 {
					t.Errorf("pushed %v", got)
				}
			})
		})
	}
}

// The speaker itself says something else was chosen, before the agent heard of
// any key.
func TestDeferredResumeLeavesWhatTheSpeakerWasSwitchedTo(t *testing.T) {
	t.Parallel()
	for name, item := range map[string]nowPlayingSnapshot{
		"AUX":                     {Source: "AUX"},
		"Bluetooth":               {Source: "BLUETOOTH", PlayStatus: "STOP_STATE"},
		"a station of its own":    {Source: "LOCAL_INTERNET_RADIO", Location: "/station?data=x", PlayStatus: "BUFFERING_STATE"},
		"a stream from elsewhere": {Source: "UPNP", Location: "http://192.0.2.50/x.flac", PlayStatus: "PLAY_STATE"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newDeferredRig(t)
			r.box.awake, r.box.item = true, item
			r.s.RunDeferredResume()
			if got := pushed(r.rec); len(got) != 0 {
				t.Errorf("pushed %v over it", got)
			}
		})
	}
}

// A wake STR made itself does not use the resume up: the user's own switch-on
// later still brings the station back when nothing played in between.
func TestDeferredResumeOutlastsAWakeOfSTRsOwn(t *testing.T) {
	t.Parallel()
	r := newDeferredRig(t)
	r.box.awake, r.box.item = true, nowPlayingSnapshot{Source: "INVALID_SOURCE"}
	r.s.groupWake.noteEpisode(time.Minute)
	r.s.RunDeferredResume()
	if !r.armed() || len(pushed(r.rec)) != 0 {
		t.Fatalf("armed %v, pushes %v; want the resume kept and nothing pushed", r.armed(), pushed(r.rec))
	}
	r.s.groupWake.noteEpisode(-time.Second)
	r.s.RunDeferredResume()
	if got := pushed(r.rec); len(got) != 1 {
		t.Fatalf("pushes %v, want the station at the user's own switch-on", got)
	}
}

// A play that was asked for long before the switch-on and came to nothing (a
// refused key in the evening), or from before the drop, is not about this wake.
func TestDeferredResumeIgnoresAnOldRequest(t *testing.T) {
	t.Parallel()
	r := newDeferredRig(t)
	r.box.awake, r.box.item = true, nowPlayingSnapshot{Source: "INVALID_SOURCE"}
	old := time.Now().Add(-deferredResumeAskLead - time.Second)
	r.s.requestedPlayAt.Store(&old)
	r.s.deferred.droppedAt = old.Add(-time.Hour)
	r.s.RunDeferredResume()
	if got := pushed(r.rec); len(got) != 1 {
		t.Fatalf("pushes %v, want the station", got)
	}

	r = newDeferredRig(t)
	r.box.awake, r.box.item = true, nowPlayingSnapshot{Source: "INVALID_SOURCE"}
	before := r.s.deferred.droppedAt.Add(-time.Second)
	r.s.requestedPlayAt.Store(&before)
	r.s.RunDeferredResume()
	if got := pushed(r.rec); len(got) != 1 {
		t.Fatalf("pushes %v, want the station: the request was the dropped play itself", got)
	}
}

// switchOn is the user's own switch-on with nothing newer, and its pushes.
func (r *deferredRig) switchOn() []string {
	r.box.mu.Lock()
	r.box.awake, r.box.item = true, nowPlayingSnapshot{Source: "INVALID_SOURCE"}
	r.box.mu.Unlock()
	r.s.RunDeferredResume()
	return pushed(r.rec)
}

// A group that formed while the resume waited for the lock.
func TestDeferredResumeStandsDownForAGroupFormedWhileItWaited(t *testing.T) {
	t.Parallel()
	r := newDeferredRig(t)
	plain := r.s.fetchZoneFn
	r.s.fetchZoneFn = func(ctx context.Context, host string) (boxapi.Zone, error) {
		_, _ = plain(ctx, host)
		if r.zoneReads.Load() > 1 {
			return boxapi.Zone{Master: "device-id-here"}, nil
		}
		return boxapi.Zone{}, nil
	}
	r.s.boxCmdMu.Lock()
	r.wake()
	r.s.boxCmdMu.Unlock()
	r.wait(t)
	if got := pushed(r.rec); len(got) != 0 {
		t.Errorf("pushed %v into a group", got)
	}
}

func (r *deferredRig) pressPandoraKey(t *testing.T, selectErr error) int {
	t.Helper()
	if err := r.s.presets.SetSlot(presets.Preset{Slot: 2, Type: presets.TypeNative, Name: "Jazz Radio", Native: &presets.NativeItem{
		Source: "PANDORA", SourceAccount: "listener@example.com", Location: "111", ItemType: "stationurl",
	}}); err != nil {
		t.Fatal(err)
	}
	r.s.speakerSourcesFn = func(context.Context) ([]byte, error) { return nil, errors.New("timeout") }
	r.s.selectFn = func(context.Context, string) error { return selectErr }
	r.s.newPlayWakeFn = func(context.Context) error { return nil }
	w := httptest.NewRecorder()
	r.s.handlePlaySlot(w, httptest.NewRequest(http.MethodPost, "/api/play/2", nil))
	return w.Code
}

// older moves the stamps of plays and requests out of the wake's lead.
func (r *deferredRig) older() {
	ago := time.Now().Add(-deferredResumeAskLead - time.Second)
	r.s.requestedPlayAt.Store(&ago)
	r.s.standbyStop.mu.Lock()
	r.s.standbyStop.lastUserPlayStart = ago
	r.s.standbyStop.mu.Unlock()
}

// A Pandora key the speaker refused does not cost the station at the next
// switch-on, one it took does.
func TestDeferredResumeOutlastsARefusedKey(t *testing.T) {
	t.Parallel()
	r := newDeferredRig(t)
	if code := r.pressPandoraKey(t, errors.New("select: status 500")); code != http.StatusBadGateway {
		t.Fatalf("answered %d, want the refusal", code)
	}
	r.older()
	for deadline := time.Now().Add(5 * time.Second); r.s.ownWakeForPlay() != "" && time.Now().Before(deadline); {
		time.Sleep(5 * time.Millisecond)
	}
	if got := r.switchOn(); len(got) != 1 {
		t.Errorf("pushes %v, want the station after a key that came to nothing", got)
	}

	r = newDeferredRig(t)
	if code := r.pressPandoraKey(t, nil); code != http.StatusOK {
		t.Fatalf("answered %d, want it started", code)
	}
	if r.armed() {
		t.Error("still armed after Pandora started")
	}
}

// A key refused before it touched the speaker, a moment before the switch-on.
func TestDeferredResumeOutlastsARequestRefusedJustBefore(t *testing.T) {
	t.Parallel()
	r := newDeferredRig(t)
	w := httptest.NewRecorder()
	r.s.handlePlaySlot(w, httptest.NewRequest(http.MethodPost, "/api/play/3", nil))
	if w.Code != http.StatusNotFound {
		t.Fatalf("an empty key answered %d", w.Code)
	}
	time.Sleep(clockTick)
	if got := r.switchOn(); len(got) != 1 {
		t.Errorf("pushes %v, want the station", got)
	}
}

// Every way a user switches the speaker off or stops it ends a kept resume.
func TestADeliberateOffOrStopEndsTheDeferredResume(t *testing.T) {
	t.Parallel()
	for name, off := range map[string]func(t *testing.T, s *Server){
		"power key, STR's source":   func(_ *testing.T, s *Server) { s.noteStandbyStop() },
		"power key, another source": func(_ *testing.T, s *Server) { s.NoteBoxSourceChanged("BLUETOOTH", "STANDBY") },
		"stop in the app":           func(_ *testing.T, s *Server) { s.NoteExplicitStop() },
		"sleep timer": func(t *testing.T, s *Server) {
			s.sleepReadSourceFn = func(context.Context, string) string { return "UPNP" }
			s.sleepStandbyFn = func(context.Context, string) error { return nil }
			if !s.fireSleep(s.sleep.gen) {
				t.Error("the sleep timer did not fire")
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newDeferredRig(t)
			r.s.userActivityFn = time.Now
			off(t, r.s)
			if r.armed() {
				t.Error("still armed")
			}
			// Long enough ago for the 6 s stop guards to have run out.
			r.s.ClearUserStop()
			r.s.standbyStop.noteUserPlay()
			r.older()
			if got := r.switchOn(); len(got) != 0 {
				t.Errorf("pushed %v at the next switch-on", got)
			}
		})
	}
}

// The firmware's own flap into standby, without a key, keeps it (#487), and so
// does a speaker that goes back to sleep after an announcement.
func TestAStandbyNobodyPressedKeepsTheDeferredResume(t *testing.T) {
	t.Parallel()
	r := newDeferredRig(t)
	r.s.userActivityFn = func() time.Time { return time.Now().Add(-time.Minute) }
	r.s.NoteBoxSourceChanged("INVALID_SOURCE", "STANDBY")
	if !r.armed() {
		t.Error("dropped without a key press")
	}
	r.s.userActivityFn = time.Now
	release := r.s.holdGroupKickForClip(nowPlayingSnapshot{Source: "STANDBY"})
	r.s.NoteBoxSourceChanged("UPNP", "STANDBY")
	release()
	if !r.armed() {
		t.Error("dropped by the announcement's own standby")
	}
}

// A wake of STR's own that begins after the resume was taken puts it back,
// unless the speaker was switched off meanwhile.
func TestDeferredResumeIsPutBackForAnOwnWakeThatBeginsLate(t *testing.T) {
	t.Parallel()
	for _, switchedOff := range []bool{false, true} {
		r := newDeferredRig(t)
		r.s.boxCmdMu.Lock()
		r.wake()
		r.s.groupWake.noteEpisode(time.Minute)
		if switchedOff {
			r.s.dropDeferredResume("switched off")
		}
		r.s.boxCmdMu.Unlock()
		r.wait(t)
		if got := pushed(r.rec); len(got) != 0 {
			t.Errorf("pushed %v", got)
		}
		if r.armed() == switchedOff {
			t.Errorf("switched off %v: armed %v", switchedOff, r.armed())
		}
	}
}

// "Resume last station on power-on" turned off promises silence.
func TestDeferredResumeHonoursThePowerOnSetting(t *testing.T) {
	t.Parallel()
	r := newDeferredRig(t)
	r.s.resumeOnPowerOnPath = filepath.Join(t.TempDir(), "resume")
	if err := os.WriteFile(r.s.resumeOnPowerOnPath, []byte("0"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := r.switchOn(); len(got) != 0 {
		t.Errorf("pushed %v with the setting off", got)
	}
}

// The power-on resume stands down for a newer play without a record too.
func TestPowerOnResumeLeavesAPlayWithoutARecord(t *testing.T) {
	t.Parallel()
	for _, newer := range []bool{false, true} {
		r := newDeferredRigAt(t, "")
		timing := productionResumeTiming
		timing.wakeSettle = time.Millisecond
		r.s.resumeTiming = &timing
		r.s.resumeNetProbeFn = func(context.Context, string) (bool, string) { return true, "" }
		r.s.playStateFn = func() (standby, busy bool) { return false, false }
		r.box.awake, r.box.item = true, nowPlayingSnapshot{Source: "INVALID_SOURCE"}
		r.s.boxCmdMu.Lock()
		r.s.ResumeLastPlay()
		if newer {
			r.s.bumpRecallGen()
		}
		time.Sleep(200 * time.Millisecond)
		r.s.boxCmdMu.Unlock()
		want := 1
		if newer {
			want = 0
		}
		for deadline := time.Now().Add(3 * time.Second); len(pushed(r.rec)) < want && time.Now().Before(deadline); {
			time.Sleep(5 * time.Millisecond)
		}
		time.Sleep(50 * time.Millisecond)
		if got := pushed(r.rec); len(got) != want {
			t.Errorf("newer play %v: pushes %v, want %d", newer, got, want)
		}
	}
}

// Off from the app or the phone page, and only when the speaker took it. Not
// parallel: standbyAnswers replaces the default transport.
func TestAnAppSwitchOffEndsTheDeferredResume(t *testing.T) {
	for status, kept := range map[int]bool{http.StatusOK: false, http.StatusInternalServerError: true} {
		standbyAnswers(t, status)
		r := newDeferredRigAt(t, "192.0.2.1")
		r.s.boxStandby(nil, "power")
		if r.armed() != kept {
			t.Errorf("standby answered %d: armed %v, want %v", status, r.armed(), kept)
		}
	}
}

// A start that so far only claimed its generation, since this wake.
func TestDeferredResumeStandsDownForAStartClaimedSinceTheWake(t *testing.T) {
	t.Parallel()
	r := newDeferredRig(t)
	r.s.boxCmdMu.Lock()
	r.wake()
	r.s.bumpRecallGen()
	r.s.boxCmdMu.Unlock()
	r.wait(t)
	if got := pushed(r.rec); len(got) != 0 {
		t.Errorf("pushed %v", got)
	}
}

// off is the speaker going back to standby, with or without a key.
func (r *deferredRig) off(key bool) {
	at := time.Now()
	if !key {
		at = at.Add(-time.Minute)
	}
	r.s.userActivityFn = func() time.Time { return at }
	r.box.mu.Lock()
	r.box.awake = false
	r.box.mu.Unlock()
	r.s.NoteBoxSourceChanged("INVALID_SOURCE", "STANDBY")
}

// On and off again while the resume is on its way: nothing is pushed, a push
// can switch the speaker back on. A key ends the resume, a flap nobody pressed
// keeps it.
func TestDeferredResumeNeverPushesToASpeakerBackInStandby(t *testing.T) {
	t.Parallel()
	for _, key := range []bool{true, false} {
		check := func(t *testing.T, r *deferredRig) {
			t.Helper()
			r.wait(t)
			if got := pushed(r.rec); len(got) != 0 {
				t.Errorf("key %v: pushed %v to a speaker in standby", key, got)
			}
			if r.armed() == key {
				t.Errorf("key %v: armed %v", key, r.armed())
			}
			// STR's own record of the key is enough, without the speaker.
			if n := r.boxReads.Load(); key && n != 0 {
				t.Errorf("read the speaker %d times after the key", n)
			}
		}
		t.Run("while it waits for the lock", func(t *testing.T) {
			r := newDeferredRig(t)
			r.s.boxCmdMu.Lock()
			r.wake()
			r.off(key)
			r.s.boxCmdMu.Unlock()
			check(t, r)
		})
		t.Run("while it reads the group", func(t *testing.T) {
			r := newDeferredRig(t)
			plain := r.s.fetchZoneFn
			r.s.fetchZoneFn = func(ctx context.Context, host string) (boxapi.Zone, error) {
				r.off(key)
				return plain(ctx, host)
			}
			r.wake()
			check(t, r)
		})
	}
}

// The key that switched it off is announced only after the speaker was read.
func TestAKeyOffAnnouncedLateEndsTheKeptResume(t *testing.T) {
	t.Parallel()
	r := newDeferredRig(t)
	r.s.RunDeferredResume()
	if got := pushed(r.rec); len(got) != 0 || !r.armed() {
		t.Fatalf("pushes %v, armed %v; want none and kept", got, r.armed())
	}
	r.off(true)
	if r.armed() {
		t.Error("still armed after the key")
	}
}

// The syslog ring reported the wake before the speaker was through: the bus
// report, dropped as the duplicate by the agent, still brings the station.
func TestDeferredResumeRunsWhenTheSpeakerLeavesStandbyLate(t *testing.T) {
	t.Parallel()
	r := newDeferredRig(t)
	r.s.RunDeferredResume()
	r.box.mu.Lock()
	r.box.awake, r.box.item = true, nowPlayingSnapshot{Source: "INVALID_SOURCE"}
	r.box.mu.Unlock()
	r.s.NoteBoxSourceChanged("STANDBY", "INVALID_SOURCE")
	for deadline := time.Now().Add(5 * time.Second); len(pushed(r.rec)) == 0 && time.Now().Before(deadline); {
		time.Sleep(5 * time.Millisecond)
	}
	if got := pushed(r.rec); len(got) != 1 {
		t.Errorf("pushes %v, want the station once", got)
	}
}
