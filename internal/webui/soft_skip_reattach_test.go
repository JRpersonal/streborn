package webui

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/upnp"
)

// After an app (soft) skip the box keeps ~10 s of the old track in its own
// buffer (the realtime-pacing lead), so the new track only became audible once
// that had played out; the press read as dead (live ST30 2026-08-19). The skip
// worker now re-pushes the same stream so the box drops that buffer. These
// tests pin the gating: exactly one re-push per press burst, none while
// paused, none on top of the hardware-skip flow's own re-attach.

func newReattachServer(streaming bool) *Server {
	return &Server{
		logger:           slog.New(slog.NewTextHandler(io.Discard, nil)),
		renderer:         &upnp.Renderer{},
		spotifyStreaming: func() bool { return streaming },
	}
}

func (s *Server) skipRepushArmedAt() time.Time {
	s.skipRepushMu.Lock()
	defer s.skipRepushMu.Unlock()
	return s.lastSkipRepushAt
}

func TestSoftSkipReattachArmsOncePerBurst(t *testing.T) {
	s := newReattachServer(true)
	s.reattachAfterSoftSkip(s.skipOriginNow())
	first := s.skipRepushArmedAt()
	if first.IsZero() {
		t.Fatal("a soft skip on a streaming box must arm the re-push")
	}
	s.reattachAfterSoftSkip(s.skipOriginNow()) // second drain moments later: debounced
	if got := s.skipRepushArmedAt(); !got.Equal(first) {
		t.Fatal("a second drain within the debounce window must not re-push again")
	}
}

func TestSoftSkipReattachSkipsPausedPlayback(t *testing.T) {
	s := newReattachServer(false) // paused/detached: the Ogg sink is gone
	s.reattachAfterSoftSkip(s.skipOriginNow())
	if !s.skipRepushArmedAt().IsZero() {
		t.Fatal("a skip on a paused playlist must not re-push (the push would force Play)")
	}
}

func TestSoftSkipReattachStandsDownForHardwareSkip(t *testing.T) {
	s := newReattachServer(true)
	s.skipRepushMu.Lock()
	s.hwSkipAt = time.Now() // the hardware flow re-attaches the box itself
	s.skipRepushMu.Unlock()
	s.reattachAfterSoftSkip(s.skipOriginNow())
	if !s.skipRepushArmedAt().IsZero() {
		t.Fatal("the soft re-push must stand down while the hardware-skip flow re-attaches")
	}
}

func TestSoftSkipReattachNoRendererNoPanic(t *testing.T) {
	s := &Server{
		logger:           slog.New(slog.NewTextHandler(io.Discard, nil)),
		spotifyStreaming: func() bool { return true },
	}
	s.reattachAfterSoftSkip(s.skipOriginNow()) // renderer nil (tests, degraded startup): no-op
	if !s.skipRepushArmedAt().IsZero() {
		t.Fatal("without a renderer there is nothing to push")
	}
}

// Next and right after it another key: the re-push waits behind that key's
// start and must then not put the speaker back on the old key's stream.
func TestSkipRepushStandsDownForAKeyPressedMeanwhile(t *testing.T) {
	for _, newKey := range []bool{true, false} {
		var pushes atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			pushes.Add(1)
			w.WriteHeader(http.StatusOK)
		}))
		s := newReattachServer(true)
		s.renderer = &upnp.Renderer{ControlURL: srv.URL}
		s.setLastPlay("http://127.0.0.1:8888/spotify/stream-4.ogg", "four", "", "")
		s.boxCmdMu.Lock() // the new key's start is under way
		done := make(chan struct{})
		go func() { s.repushSpotifyStream("soft skip", 0, func() bool { return false }); close(done) }()
		time.Sleep(100 * time.Millisecond)
		if newKey {
			s.setLastPlay("http://127.0.0.1:8888/spotify/stream-5.ogg", "five", "", "")
		}
		s.boxCmdMu.Unlock()
		<-done
		srv.Close()
		if got := pushes.Load() > 0; got == newKey {
			t.Errorf("new key pressed=%v: pushed=%v", newKey, got)
		}
	}
}
