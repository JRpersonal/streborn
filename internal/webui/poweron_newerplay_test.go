// The app's power button and then a key, pressed while the speaker wakes.
//
// Field (#2550, ST10, v1.18.0): the app's power button switched a sleeping
// speaker on, and key 3 was clicked two seconds later. Key 3 pushed its
// Spotify stream while the power-on was still waiting out the wake; the
// power-on then pushed the last station, key 1's stream, over it. The speaker
// played key 3's playlist under key 1's name and art, and the app lit key 1:
//
//	CAudioInterface::Select(url), URL = http://127.0.0.1:8888/spotify/stream-3.ogg
//	CAudioInterface::Select(url), URL = http://127.0.0.1:8888/spotify/stream-1.ogg

package webui

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/boxurl"
	"github.com/JRpersonal/streborn/internal/upnp"
)

// clockTick outlasts one tick of the coarsest monotonic clock Go runs on
// (Windows, 15.6 ms), so two stamps this far apart compare as ordered.
const clockTick = 20 * time.Millisecond

// powerOnRaceServer is a sleeping speaker whose last play was key 1's Spotify
// stream. duringWake runs while the power-on wakes it.
func powerOnRaceServer(t *testing.T, duringWake func(s *Server)) (*Server, *uriRecorder) {
	t.Helper()
	rec := &uriRecorder{}
	srv := httptest.NewServer(rec)
	t.Cleanup(srv.Close)
	s := &Server{logger: slog.New(slog.NewTextHandler(io.Discard, nil)), boxHost: "192.0.2.10"}
	s.renderer = &upnp.Renderer{ControlURL: srv.URL, Client: srv.Client()}
	s.setLastPlay(boxurl.SpotifySlot(1), "Key one", "", "audio/ogg")
	s.plainWakeFn = func(context.Context) error {
		// A real wake takes seconds. A moment is enough here, and it is
		// needed: Go's clock on Windows ticks coarsely, and a stamp taken
		// in the same tick as the power-on's own would not count as newer.
		time.Sleep(clockTick)
		if duringWake != nil {
			duringWake(s)
		}
		return nil
	}
	return s, rec
}

func pressPowerOn(t *testing.T, s *Server) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/box/power", strings.NewReader(`{"on":true}`))
	w := httptest.NewRecorder()
	s.handleBoxPower(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("power on answered %d: %s", w.Code, w.Body.String())
	}
}

// pressKeyThree is what the app's click on key 3 does, reduced to its order:
// handlePlaySlot stamps the requested play as it arrives, then playSlot
// pushes and records the stream under the box command lock.
func pressKeyThree(s *Server, holdBeforePush time.Duration) {
	s.noteRequestedPlay()
	s.boxCmdMu.Lock()
	defer s.boxCmdMu.Unlock()
	time.Sleep(holdBeforePush)
	_ = s.renderer.PlayURLMime(context.Background(), boxurl.SpotifySlot(3), "Key three", "", "audio/ogg")
	s.setLastPlay(boxurl.SpotifySlot(3), "Key three", "", "audio/ogg")
}

// pushed is every stream the speaker was handed, in order.
func pushed(rec *uriRecorder) []string {
	_, uris := rec.snapshot()
	return uris
}

func assertNotPushed(t *testing.T, rec *uriRecorder, url string) {
	t.Helper()
	for _, u := range pushed(rec) {
		if u == url {
			t.Fatalf("pushed %s over the newer play (pushes %v)", url, pushed(rec))
		}
	}
}

// The field case: key 3's push landed while the power-on waited for the wake.
func TestPowerOnLeavesAKeyPressedDuringTheWake(t *testing.T) {
	t.Parallel()
	s, rec := powerOnRaceServer(t, func(s *Server) { pressKeyThree(s, 0) })
	pressPowerOn(t, s)
	assertNotPushed(t, rec, boxurl.SpotifySlot(1))
	if got := s.play.currentURL(); got != boxurl.SpotifySlot(3) {
		t.Fatalf("record %q, want key 3's stream", got)
	}
}

// The press arrived during the wake and still holds the command lock when the
// wake ends: the power-on waits for it and then leaves it alone.
func TestPowerOnWaitsForAKeyStillPushing(t *testing.T) {
	t.Parallel()
	s, rec := powerOnRaceServer(t, func(s *Server) {
		locked := make(chan struct{})
		go func() {
			s.noteRequestedPlay()
			s.boxCmdMu.Lock()
			close(locked)
			time.Sleep(50 * time.Millisecond)
			_ = s.renderer.PlayURLMime(context.Background(), boxurl.SpotifySlot(3), "Key three", "", "audio/ogg")
			s.setLastPlay(boxurl.SpotifySlot(3), "Key three", "", "audio/ogg")
			s.boxCmdMu.Unlock()
		}()
		<-locked
	})
	pressPowerOn(t, s)
	assertNotPushed(t, rec, boxurl.SpotifySlot(1))
	if got := pushed(rec); len(got) != 1 || got[0] != boxurl.SpotifySlot(3) {
		t.Fatalf("pushes %v, want only key 3's stream", got)
	}
}

// A hardware key on the speaker during the wake records its own stream (the
// record NoteLastPlay makes) without passing playSlot: still newer.
func TestPowerOnLeavesAHardwareKeyPlayedDuringTheWake(t *testing.T) {
	t.Parallel()
	s, rec := powerOnRaceServer(t, func(s *Server) {
		s.setLastPlay(boxurl.SpotifySlot(4), "Key four", "", "audio/ogg")
	})
	pressPowerOn(t, s)
	assertNotPushed(t, rec, boxurl.SpotifySlot(1))
}

// Nothing newer: the power-on brings the last station back, as before.
func TestPowerOnStillBringsTheLastStationBack(t *testing.T) {
	t.Parallel()
	s, rec := powerOnRaceServer(t, nil)
	pressPowerOn(t, s)
	if got := pushed(rec); len(got) != 1 || got[0] != boxurl.SpotifySlot(1) {
		t.Fatalf("pushes %v, want the last station once", got)
	}
}

// The firmware's own resume of the same station during the wake is not a
// newer play: the power-on still pushes it (the group-wake case the re-push
// mark exists for).
func TestPowerOnPushesOverTheFirmwaresOwnResume(t *testing.T) {
	t.Parallel()
	s, rec := powerOnRaceServer(t, func(s *Server) {
		gen := s.setLastPlay(boxurl.SpotifySlot(1), "Key one", "", "audio/ogg")
		s.play.markFromBoxIfGen(gen)
	})
	pressPowerOn(t, s)
	if got := pushed(rec); len(got) != 1 || got[0] != boxurl.SpotifySlot(1) {
		t.Fatalf("pushes %v, want the last station once", got)
	}
}

// The field test of #2554 (Portable, 2026-12-15): a plain power-on, no key
// pressed. The firmware resumed its preset station by itself and announced
// it with a preset frame, which the agent's key handler takes like a key on
// the speaker: NoteUserPlay, then the station recorded as the firmware's
// own (NoteNativeLastPlay). The power-on stood down for "another play was
// asked for" and left the speaker to the firmware.
func TestPowerOnPushesOverTheFirmwaresResumeFrame(t *testing.T) {
	t.Parallel()
	s, rec := powerOnRaceServer(t, func(s *Server) {
		s.NoteUserPlay()
		gen := s.setLastPlay(boxurl.SpotifySlot(1), "Key one", "", "audio/ogg")
		s.play.markFromBoxIfGen(gen)
	})
	pressPowerOn(t, s)
	if got := pushed(rec); len(got) != 1 || got[0] != boxurl.SpotifySlot(1) {
		t.Fatalf("pushes %v, want the last station once", got)
	}
}

// STR's own recalls through playSlot (a re-push, a rescue) are not a play the
// user asked for, even when one runs while the speaker wakes.
func TestPowerOnIsNotStoodDownByASTRRecall(t *testing.T) {
	t.Parallel()
	s, rec := powerOnRaceServer(t, func(s *Server) {
		s.recallSlotClean(context.Background(), 1)
	})
	pressPowerOn(t, s)
	if got := pushed(rec); len(got) != 1 || got[0] != boxurl.SpotifySlot(1) {
		t.Fatalf("pushes %v, want the last station once", got)
	}
}

// The app's click on a key stamps the requested play before playSlot waits
// for the box command lock, refused or not.
func TestHandlePlaySlotStampsARequestedPlay(t *testing.T) {
	t.Parallel()
	s := &Server{logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	before := time.Now()
	time.Sleep(clockTick)
	req := httptest.NewRequest(http.MethodPost, "/api/play/3", nil)
	s.handlePlaySlot(httptest.NewRecorder(), req)
	if !s.requestedPlaySince(before) {
		t.Fatal("a key clicked in the app did not count as a requested play")
	}
	if s.requestedPlaySince(time.Now()) {
		t.Fatal("requestedPlaySince counted a play from before t")
	}
}
