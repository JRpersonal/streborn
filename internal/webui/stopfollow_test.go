package webui

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
	"github.com/JRpersonal/streborn/internal/upnp"
)

// loadingBox is a speaker with a native station on its way. It ignores STOP
// and PAUSE while it buffers, as measured, and takes them once it plays.
type loadingBox struct {
	mu                       sync.Mutex
	source, status, location string
	reads                    int
	keys                     []string
	deaf                     bool        // ignores the keys while playing too
	onRead                   func(n int) // under mu, before the answer, n from 1
}

func (b *loadingBox) read(context.Context) (*boxapi.NowPlaying, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.reads++
	if b.onRead != nil {
		b.onRead(b.reads)
	}
	return boxapi.ParseNowPlaying([]byte(nowPlayingXML(b.source, b.status, b.location, ""))), nil
}

func (b *loadingBox) key(_ context.Context, key string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.keys = append(b.keys, key)
	if b.status == "PLAY_STATE" && !b.deaf {
		b.status = map[string]string{"STOP": "STOP_STATE", "PAUSE": "PAUSE_STATE"}[key]
	}
	return nil
}

func (b *loadingBox) state() (status string, keys []string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.status, append([]string(nil), b.keys...)
}

func newLoadingServer(t *testing.T) (*Server, *loadingBox) {
	t.Helper()
	b := &loadingBox{source: "LOCAL_INTERNET_RADIO", status: "BUFFERING_STATE", location: "/station?data=a"}
	s := &Server{
		logger:               slog.New(slog.NewTextHandler(io.Discard, nil)),
		queue:                newPlayQueue(),
		renderer:             &upnp.Renderer{ControlURL: "http://127.0.0.1:1", Client: http.DefaultClient},
		boxHost:              "127.0.0.1:1", // never reached, the seams answer
		boxNowReadFn:         b.read,
		stopFollowFollowerFn: func() (bool, string) { return false, "" },
		stopFollowTiming:     &stopFollowTiming{step: time.Millisecond, window: 400 * time.Millisecond, bufferGap: time.Hour, recent: 100 * time.Millisecond},
	}
	s.ownBoxKeyFn = b.key
	return s, b
}

// follow runs the watch to its end, as handleStop starts it: a look, the key
// for a station, then the watch.
func follow(s *Server, b *loadingBox, key string) (string, []string) {
	b.mu.Lock()
	now := nowPlayingSnapshot{Source: b.source, PlayStatus: b.status, Location: b.location}
	b.mu.Unlock()
	return followFrom(s, b, key, now)
}

func followFrom(s *Server, b *loadingBox, key string, now nowPlayingSnapshot) (string, []string) {
	s.NoteUserStop()
	s.NoteExplicitStop()
	asked := time.Now()
	if boxOwnedSource(now.Source) {
		_ = b.key(context.Background(), key)
	}
	if w := s.newStopFollow(key, now, asked); w != nil {
		s.runStopFollow(w)
	}
	return b.state()
}

// chosen stamps a play asked for just before the stop that follows.
func chosen(s *Server) {
	s.NoteUserPlay()
	time.Sleep(2 * time.Millisecond)
}

// The measured case end to end: the station is still loading when Stop or Pause
// comes, comes up afterwards, and ends up silent with one more key.
func TestStopWhileTheStationLoadsEndsSilent(t *testing.T) {
	for _, tc := range []struct {
		key, path, want string
		handle          func(*Server, http.ResponseWriter, *http.Request)
	}{
		{"STOP", "/api/stop", "STOP_STATE", (*Server).handleStop},
		{"PAUSE", "/api/pause", "PAUSE_STATE", (*Server).handlePause},
	} {
		t.Run(tc.key, func(t *testing.T) {
			s, b := newLoadingServer(t)
			b.onRead = func(n int) {
				if n == 4 {
					b.status = "PLAY_STATE"
				}
			}
			w := httptest.NewRecorder()
			tc.handle(s, w, httptest.NewRequest(http.MethodPost, tc.path, nil))
			if w.Code != http.StatusOK {
				t.Fatalf("answered %d: %s", w.Code, w.Body.String())
			}
			deadline := time.Now().Add(5 * time.Second)
			for {
				status, keys := b.state()
				if status == tc.want {
					if !reflect.DeepEqual(keys, []string{tc.key, tc.key}) {
						t.Fatalf("keys %v, want the first one and one more", keys)
					}
					return
				}
				if time.Now().After(deadline) {
					t.Fatalf("the speaker is on %s after the keys %v", status, keys)
				}
				time.Sleep(time.Millisecond)
			}
		})
	}
}

// A stop that took needs nothing more: a few looks, no key, no long watch.
func TestStopThatTookSendsNoFurtherKey(t *testing.T) {
	s, b := newLoadingServer(t)
	b.status = "PLAY_STATE"
	_, keys := follow(s, b, "STOP")
	if len(keys) != 1 || b.reads != stopFollowQuietLooks {
		t.Errorf("keys %v, %d looks, want one key and %d looks", keys, b.reads, stopFollowQuietLooks)
	}
}

// Whatever the user did after the stop wins, and nothing is sent into it.
func TestStopFollowLeavesNewerThingsAlone(t *testing.T) {
	for name, newer := range map[string]func(s *Server, b *loadingBox){
		"a play from the app":  func(s *Server, _ *loadingBox) { s.NoteUserPlay(); s.noteRequestedPlay() },
		"a preset key":         func(s *Server, _ *loadingBox) { s.NoteUserPlay() },
		"another stop":         func(s *Server, _ *loadingBox) { s.NoteExplicitStop() },
		"switched off":         func(s *Server, _ *loadingBox) { s.standbyStop.noteSwitchedOff(time.Now()) },
		"Bluetooth":            func(_ *Server, b *loadingBox) { b.source = "BLUETOOTH" },
		"STR's own stream":     func(_ *Server, b *loadingBox) { b.source = "UPNP" },
		"standby":              func(_ *Server, b *loadingBox) { b.source, b.status = "STANDBY", "" },
		"another station":      func(_ *Server, b *loadingBox) { b.location = "/station?data=b" },
		"a group it now joins": func(s *Server, _ *loadingBox) { s.stopFollowFollowerFn = func() (bool, string) { return true, "" } },
	} {
		t.Run(name, func(t *testing.T) {
			s, b := newLoadingServer(t)
			b.onRead = func(n int) {
				if n == 2 { // it still buffered at the look before
					time.Sleep(time.Millisecond)
					b.status = "PLAY_STATE"
					newer(s, b)
				}
			}
			if _, keys := follow(s, b, "STOP"); len(keys) != 1 {
				t.Errorf("keys %v, want only the user's own", keys)
			}
		})
	}
}

// The key took, and the same station plays again: PLAY on the remote, /select
// by another app. That is newer, whether or not the station was chosen only
// just before the stop.
func TestStopFollowLeavesAStationStartedAgainAlone(t *testing.T) {
	for _, recent := range []bool{false, true} {
		s, b := newLoadingServer(t)
		b.status = "PLAY_STATE"
		if recent {
			chosen(s)
		}
		b.onRead = func(n int) {
			if n == 2 {
				b.status = "PLAY_STATE"
			}
		}
		if status, keys := follow(s, b, "STOP"); status != "PLAY_STATE" || len(keys) != 1 {
			t.Errorf("chosen just before=%v: %s after %v, want it left playing", recent, status, keys)
		}
	}
}

// Another station that starts right after the stop is newer too, already at the
// first look and also after a silent one.
func TestStopFollowLeavesAnotherStationAlone(t *testing.T) {
	for _, at := range []int{1, 2} {
		s, b := newLoadingServer(t)
		b.status = "PLAY_STATE"
		b.onRead = func(n int) {
			if n == at {
				b.location, b.status = "/station?data=b", "PLAY_STATE"
			}
		}
		if status, keys := follow(s, b, "STOP"); status != "PLAY_STATE" || len(keys) != 1 {
			t.Errorf("at look %d: %s after %v, want it left playing", at, status, keys)
		}
	}
}

// PLAY on the remote reaches STR only through the key trace. A preset key in the
// trace says nothing: its line may trail a press from before the stop.
func TestStopFollowListensToTheKeyTrace(t *testing.T) {
	for key, want := range map[string]int{"PLAY": 1, "PLAY_PAUSE": 1, "PRESET_3": 2, "STOP": 2, "": 2} {
		s, b := newLoadingServer(t)
		s.keySinceFn = func(time.Time) (string, bool) { return key, true }
		b.onRead = func(n int) { b.status = map[bool]string{true: "PLAY_STATE", false: b.status}[n == 1] }
		if _, keys := follow(s, b, "STOP"); len(keys) != want {
			t.Errorf("%q in the trace: keys %v, want %d", key, keys, want)
		}
	}
}

// Within half a second of the press the OLD station may still be the one that
// plays or stops, and the new one loads after it. That is still the play that
// was stopped.
func TestStopFollowStopsTheStationChosenBeforeTheStop(t *testing.T) {
	for name, oldStops := range map[string]bool{"the old one plays on": false, "the old one stops": true} {
		t.Run(name, func(t *testing.T) {
			s, b := newLoadingServer(t)
			chosen(s)
			if oldStops {
				b.status = "PLAY_STATE" // takes the key
			}
			b.onRead = func(n int) {
				switch n {
				case 2:
					b.location, b.status = "/station?data=b", "BUFFERING_STATE"
				case 4:
					b.status = "PLAY_STATE"
				}
			}
			if status, keys := follow(s, b, "STOP"); status != "STOP_STATE" || len(keys) != 2 {
				t.Errorf("%s after %v, want the new station stopped", status, keys)
			}
		})
	}
}

// A stop that finds the speaker still on what it was on before: asleep, between
// sources, on STR's own stream or unreadable. The station that comes up is
// stopped, and nothing is sent before it does.
func TestStopFollowWaitsForAStationOnItsWay(t *testing.T) {
	for _, src := range []string{"STANDBY", "INVALID_SOURCE", "UPNP", ""} {
		t.Run(src, func(t *testing.T) {
			s, b := newLoadingServer(t)
			chosen(s)
			b.source, b.status = src, ""
			if src == "" {
				b.source = "STANDBY"
			}
			b.onRead = func(n int) {
				switch n {
				case 5:
					if len(b.keys) != 0 {
						t.Errorf("keys %v before there is a station", b.keys)
					}
					b.source, b.status = "LOCAL_INTERNET_RADIO", "BUFFERING_STATE"
				case 7:
					b.status = "PLAY_STATE"
				}
			}
			status, keys := followFrom(s, b, "STOP", nowPlayingSnapshot{Source: src})
			if status != "STOP_STATE" || len(keys) != 1 {
				t.Errorf("%s after %v, want the station stopped with one key", status, keys)
			}
		})
	}
}

// A speaker that is really asleep, was switched off meanwhile, or has no play on
// its way gets no key.
func TestStopFollowSendsNothingToASleepingSpeaker(t *testing.T) {
	s, b := newLoadingServer(t)
	b.source, b.status = "STANDBY", ""
	if _, keys := follow(s, b, "STOP"); len(keys) != 0 || b.reads != 0 {
		t.Errorf("nothing was asked for: keys %v, %d looks", keys, b.reads)
	}
	s.stopFollowTiming.recent = 20 * time.Millisecond
	chosen(s)
	b.onRead = func(n int) { b.source = "STANDBY" }
	if _, keys := follow(s, b, "STOP"); len(keys) != 0 || b.reads == 0 {
		t.Errorf("the play never came: keys %v, %d looks", keys, b.reads)
	}

	// On its way, then off: what plays after that was switched on anew.
	s, b = newLoadingServer(t)
	chosen(s)
	b.source, b.status = "INVALID_SOURCE", ""
	b.onRead = func(n int) {
		switch n {
		case 2:
			b.source = "STANDBY"
		case 3:
			b.source, b.status = "LOCAL_INTERNET_RADIO", "PLAY_STATE"
		}
	}
	if _, keys := follow(s, b, "STOP"); len(keys) != 0 {
		t.Errorf("switched off on the way: keys %v", keys)
	}
}

// A second stop whose own look fails ends the first one's watch, so it has to
// watch itself, also long after the play.
func TestASecondStopThatCannotReadStillWatches(t *testing.T) {
	s, b := newLoadingServer(t)
	b.onRead = func(n int) {
		if n == 2 {
			b.status = "PLAY_STATE"
		}
	}
	if status, keys := followFrom(s, b, "STOP", nowPlayingSnapshot{}); status != "STOP_STATE" || len(keys) != 1 {
		t.Errorf("%s after %v, want the station stopped", status, keys)
	}
}

// The group check can take seconds. The speaker is read after it, so a station
// that fell silent or changed meanwhile gets no key.
func TestStopFollowReadsAfterTheGroupCheck(t *testing.T) {
	for name, change := range map[string]func(b *loadingBox){
		"fell silent": func(b *loadingBox) { b.status = "STOP_STATE" },
		"changed":     func(b *loadingBox) { b.location = "/station?data=b" },
	} {
		s, b := newLoadingServer(t)
		b.onRead = func(n int) {
			if n == 1 {
				b.status = "PLAY_STATE"
			}
		}
		s.stopFollowFollowerFn = func() (bool, string) {
			b.mu.Lock()
			defer b.mu.Unlock()
			change(b)
			return false, ""
		}
		if _, keys := follow(s, b, "STOP"); len(keys) != 1 {
			t.Errorf("%s: keys %v, want only the user's own", name, keys)
		}
	}
}

// When a repeated key is due: spaced on a station that plays, and with keys
// kept back for it while it only buffers.
func TestStopFollowKeySpacing(t *testing.T) {
	w := &stopFollow{times: productionStopFollowTiming}
	for _, c := range []struct {
		buffering bool
		sent      int
		since     time.Duration
		want      bool
	}{
		{false, 0, 700 * time.Millisecond, true},
		{false, 1, 700 * time.Millisecond, false},
		{false, 1, 1500 * time.Millisecond, true},
		{false, stopFollowBufferKeys, 2 * time.Second, true},
		{false, stopFollowMaxKeys, time.Hour, false},
		{true, 0, 3 * time.Second, false},
		{true, 0, 4 * time.Second, true},
		{true, stopFollowBufferKeys, time.Hour, false},
	} {
		if got := w.keyDue(c.buffering, c.sent, c.since); got != c.want {
			t.Errorf("buffering=%v sent=%d since=%v: %v, want %v", c.buffering, c.sent, c.since, got, c.want)
		}
	}
}

// A switch-off found right before the key keeps the stop mark: without it the
// auto re-push could switch the speaker on again.
func TestStopFollowKeepsTheStopMarkOnASwitchOff(t *testing.T) {
	s, b := newLoadingServer(t)
	np, _ := b.read(context.Background())
	asked := time.Now()
	time.Sleep(time.Millisecond)
	s.standbyStop.noteSwitchedOff(time.Now())
	if s.resendStopKey("STOP", asked, np) || !s.userStoppedRecently() {
		t.Error("want no key and the stop mark kept")
	}
}

// A speaker that never acts on the key gets a bounded number of them, and the
// toggle is never one of them.
func TestStopFollowIsBounded(t *testing.T) {
	s, b := newLoadingServer(t)
	b.status, b.deaf = "PLAY_STATE", true
	start := time.Now()
	_, keys := follow(s, b, "PAUSE")
	if len(keys) != 1+stopFollowMaxKeys {
		t.Errorf("%d keys, want %d", len(keys), 1+stopFollowMaxKeys)
	}
	for _, k := range keys {
		if k != "PAUSE" {
			t.Errorf("sent %s", k)
		}
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("watched for %v", took)
	}
	// A look and a check before each key, then the last looks.
	if want := 2*stopFollowMaxKeys + stopFollowLastLooks; b.reads != want {
		t.Errorf("%d looks, want %d: the watch ends soon after the last key", b.reads, want)
	}
}

// A station that only buffers is tried again after the buffer gap, not at every
// look.
func TestStopFollowOnAStationThatKeepsBuffering(t *testing.T) {
	s, b := newLoadingServer(t)
	if _, keys := follow(s, b, "STOP"); len(keys) != 1 {
		t.Errorf("keys %v inside the gap, want none more", keys)
	}
	s, b = newLoadingServer(t)
	s.stopFollowTiming.bufferGap = 10 * time.Millisecond
	if _, keys := follow(s, b, "STOP"); len(keys) != 1+stopFollowBufferKeys {
		t.Errorf("keys %v, want %d more", keys, stopFollowBufferKeys)
	}
}

// A play that holds the speaker is never cut into, and the key sent later keeps
// the auto re-push from undoing the stop.
func TestStopFollowWaitsForThePlayLockAndRenewsTheStop(t *testing.T) {
	s, b := newLoadingServer(t)
	b.status = "PLAY_STATE"
	np, _ := b.read(context.Background())
	asked := time.Now()
	s.boxCmdMu.Lock()
	if s.resendStopKey("STOP", asked, np) {
		t.Error("sent a key while a play holds the speaker")
	}
	s.boxCmdMu.Unlock()
	if !s.resendStopKey("STOP", asked, np) || !s.userStoppedRecently() {
		t.Error("want the key sent and the stop fresh")
	}
	time.Sleep(time.Millisecond)
	s.NoteUserPlay()
	if s.resendStopKey("STOP", asked, np) || s.userStoppedRecently() {
		t.Error("a newer play must get neither the key nor a stop latch")
	}
}

// Only a station is followed: a phone on Bluetooth may start again at any time.
func TestOnlyAStationIsFollowed(t *testing.T) {
	s, b := newLoadingServer(t)
	for _, src := range []string{"BLUETOOTH", "AIRPLAY", "AUX", "SPOTIFY", "UPNP"} {
		s.followStop("STOP", nowPlayingSnapshot{Source: src}, time.Now())
	}
	time.Sleep(30 * time.Millisecond)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.reads != 0 {
		t.Errorf("%d looks at the speaker, want none", b.reads)
	}
}
