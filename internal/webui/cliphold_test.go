package webui

import (
	"context"
	"testing"
	"time"
)

// The hold covers the whole announcement, from before the running music is
// stopped until it is back, and ends on every way out.
func TestAnnounceHoldsTheSpeakerAndAlwaysLetsGo(t *testing.T) {
	t.Parallel()
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	cases := []struct {
		name string
		ctx  context.Context
		box  *announceBox
	}{
		{"plays", t.Context(), &announceBox{volume: 35, np: spotifyKeyPlaying()}},
		{"clip refused", t.Context(), &announceBox{volume: 35, np: spotifyKeyPlaying(),
			soapErr: map[string]string{"SetAVTransportURI": "Transition not available"}}},
		{"context cancelled", cancelled, &announceBox{volume: 35, np: spotifyKeyPlaying()}},
	}
	for _, c := range cases {
		s := newAnnounceServer(t, c.box)
		s.spotifyHoldSpeaker = func(time.Duration) func() {
			c.box.mu.Lock()
			c.box.record("hold")
			c.box.mu.Unlock()
			return func() {
				c.box.mu.Lock()
				c.box.record("release")
				c.box.mu.Unlock()
			}
		}
		s.runAnnouncement(c.ctx, []byte("clip"), "audio/mpeg", "Hallo", 20, 0)

		c.box.mu.Lock()
		ev := c.box.events
		c.box.mu.Unlock()
		if len(ev) < 2 || ev[0] != "hold" || ev[len(ev)-1] != "release" {
			t.Errorf("%s: speaker saw %v, want the hold around everything", c.name, ev)
		}
		if s.clipHoldsSpeaker() {
			t.Errorf("%s: the speaker is still held afterwards", c.name)
		}
	}
}

// The clip taking the speaker ends the stream that played. That is no dropout:
// the recovery recalled the Spotify key on top of the announcement.
func TestAStreamAnAnnouncementEndedIsNotADropout(t *testing.T) {
	t.Parallel()
	s := spotifyDropServer(t, spotifyKeyStream)
	release := s.holdSpeakerForClip(t.Context())
	s.HandleSpotifyStreamDetach(time.Hour.Milliseconds())
	s.HandleStreamDisconnect(nil)
	if rePushArmed(s) {
		t.Error("the clip taking the speaker armed the drop recovery")
	}
	release()
	s.HandleSpotifyStreamDetach(time.Hour.Milliseconds())
	if !rePushArmed(s) {
		t.Error("a real drop after the clip did not arm the recovery")
	}
}

// A recovery that was under way when the clip came looks at the speaker only
// once the clip is over.
func TestARunningRecoveryWaitsForTheClip(t *testing.T) {
	t.Parallel()
	s, rec := resumeTestServer(t, `<nowPlaying source="UPNP"><playStatus>STOP_STATE</playStatus></nowPlaying>`)
	s.HandleStreamDisconnect(nil)
	if !rePushArmed(s) {
		t.Fatal("the drop did not arm the recovery")
	}
	release := s.holdSpeakerForClip(t.Context())
	if waitForSOAP(rec, 3*time.Second) {
		t.Fatal("the recovery pushed a stream while the clip had the speaker")
	}
	release()
	if !waitForSOAP(rec, 3*time.Second) {
		t.Error("the recovery did not go on after the clip")
	}
}
