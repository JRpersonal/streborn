package webui

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

// The track probe takes its address from the queue, which any client on the
// LAN can fill, so it must never reach the speaker's own services: a loopback
// target is refused at dial time and no request arrives (code-scanning #718).
func TestTrackProbeRefusesLoopback(t *testing.T) {
	hit := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hit = true
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	s := &Server{}
	if code, err := s.probeTrackStatus(context.Background(), srv.URL+"/track.mp3"); err == nil {
		t.Fatalf("probe of a loopback address answered %d, want a refused dial", code)
	}
	if hit {
		t.Fatal("the loopback server received the probe")
	}
}

// Only http and https are probed.
func TestTrackProbeRefusesOtherSchemes(t *testing.T) {
	s := &Server{}
	if _, err := s.probeTrackStatus(context.Background(), "file:///etc/passwd"); err == nil {
		t.Fatal("a file: address was probed")
	}
}
