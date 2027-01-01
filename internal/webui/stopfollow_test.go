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
		stopFollowTiming:     &stopFollowTiming{step: time.Millisecond, window: 400 * time.Millisecond, bufferGap: time.Hour},
	}
	s.ownBoxKeyFn = b.key
	return s, b
}

// follow runs the watch to its end, as handleStop starts it.
func follow(s *Server, b *loadingBox, key string) (string, []string) {
	s.NoteUserStop()
	s.NoteExplicitStop()
	asked := time.Now()
	_ = b.key(context.Background(), key)
	s.runStopFollow(key, asked)
	return b.state()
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

// The station chosen just before the stop may show up after it, in place of
// the one that played until then. That is still the play that was stopped.
func TestStopFollowStopsTheStationChosenBeforeTheStop(t *testing.T) {
	s, b := newLoadingServer(t)
	s.NoteUserPlay()
	time.Sleep(2 * time.Millisecond)
	b.onRead = func(n int) {
		if n == 2 {
			b.location, b.status = "/station?data=b", "PLAY_STATE"
		}
	}
	if status, keys := follow(s, b, "STOP"); status != "STOP_STATE" || len(keys) != 2 {
		t.Errorf("%s after %v, want the new station stopped", status, keys)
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
	if _, keys := follow(s, b, "STOP"); len(keys) < 2 || len(keys) > 1+stopFollowMaxKeys {
		t.Errorf("keys %v, want it tried again a few times", keys)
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
		s.followStop("STOP", src, time.Now())
	}
	time.Sleep(30 * time.Millisecond)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.reads != 0 {
		t.Errorf("%d looks at the speaker, want none", b.reads)
	}
}
