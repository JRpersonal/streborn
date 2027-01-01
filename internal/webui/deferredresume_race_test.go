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
	"net/http"
	"net/http/httptest"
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
	// asked is closed once the resume has read the group, the last thing it
	// does before it waits for the command lock.
	asked    chan struct{}
	askOnce  sync.Once
	finished chan struct{}
}

func newDeferredRig(t *testing.T) *deferredRig {
	t.Helper()
	r := &deferredRig{rec: &uriRecorder{}, box: &fakeWakingBox{level: 5},
		asked: make(chan struct{}), finished: make(chan struct{})}
	s, _ := newPlayTestServer(t)
	r.s = s
	srv := httptest.NewServer(r.rec)
	t.Cleanup(srv.Close)
	s.renderer = &upnp.Renderer{ControlURL: srv.URL, Client: srv.Client()}
	// A host:port is not a bare host: whatever has no seam fails at once.
	s.boxHost = "127.0.0.1:1"
	if err := s.presets.SetSlot(presets.Preset{Slot: 1, Name: "Station", Type: "radio", StreamURL: "http://radio.example/live.mp3"}); err != nil {
		t.Fatal(err)
	}
	s.boxNowReadFn = func(context.Context) (*boxapi.NowPlaying, error) { return scriptSnapshot(r.box.state()) }
	s.quietWakeNowPlayingFn = func(context.Context, string) nowPlayingSnapshot { return r.box.state() }
	s.ownVolumeFn = func(context.Context) (boxapi.Volume, error) { return boxapi.Volume{Target: 5, Actual: 5}, nil }
	s.ownLevelSetFn = func(context.Context, int) error { return nil }
	s.newPlayRestoreT = &newPlayRestoreTiming{wait: 50 * time.Millisecond, poll: 5 * time.Millisecond}
	s.fetchZoneFn = func(context.Context, string) (boxapi.Zone, error) {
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
	lp, gen, _ := s.play.snapshotGen()
	s.armDeferredResume(lp, gen, time.Now())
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
	r.playKeyOne(t)
	r.wait(t)
	r.wantOnlyTheNativeStart(t)
}

// Switched on by hand, nothing else asked for: the station comes back, once.
func TestDeferredResumeStillRunsOnAPlainSwitchOn(t *testing.T) {
	t.Parallel()
	for name, item := range map[string]nowPlayingSnapshot{
		"gave its stream up":      {Source: "INVALID_SOURCE"},
		"still trying its stream": {Source: "UPNP", Location: boxurl.StreamSlot(1), PlayStatus: "BUFFERING_STATE"},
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
		"a key on the speaker, pressed":         (*Server).NoteUserPlay,
		"a play from outside, asked for":        (*Server).noteRequestedPlay,
		"a play on record, the same station":    func(s *Server) { s.setLastPlay(boxurl.StreamSlot(1), "Station", "", "") },
		"the Spotify app":                       func(s *Server) { s.NoteSpotifyAppPlay(boxurl.SpotifySlot(0)) },
		"a play without a record (Pandora key)": (*Server).bumpRecallGen,
		"switched off again":                    (*Server).NoteUserStop,
		"a group operation":                     func(s *Server) { s.groupWake.noteEpisode(time.Minute) },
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
