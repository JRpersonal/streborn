package streamproxy

import (
	"testing"
	"time"
)

// A stopped stream went on counting as playing: a speaker in standby reported a
// station that had been playing for hours (user's bundle, v1.26.2).
func TestAStoppedStreamStopsCounting(t *testing.T) {
	const station = "http://stream.example/a"
	s := healthTestServer(t)
	s.noteStreamStart(station)
	s.noteFirstDelivery(station)
	s.playingSince = time.Now().Add(-time.Hour)
	s.noteHealthEnd(station)
	s.stoppedAt = s.playingSince.Add(10 * time.Second) // stopped long ago

	got := snap(t, s)
	if got["playingForSec"] != 10 {
		t.Errorf("playingForSec = %v on a stream that stopped after 10 s", got["playingForSec"])
	}
	if _, ok := got["stoppedAt"]; !ok {
		t.Error("stoppedAt missing: the bundle cannot tell a stopped stream from a playing one")
	}

	// The same station much later is a new play, not the old one going on.
	s.noteStreamStart(station)
	got = snap(t, s)
	if _, ok := got["stoppedAt"]; ok {
		t.Error("stoppedAt is still reported after the station started again")
	}
	if got["everDelivered"] != false || got["askedToPlayForSec"] != 0 {
		t.Errorf("a new play carried the old one's record: %v", got)
	}
}

// Two connections of one station (a group whose members fetch it, or a
// re-fetch that overlaps the old connection): it plays until the last is gone.
func TestAStreamPlaysUntilItsLastConnectionCloses(t *testing.T) {
	const a, b = "http://stream.example/a", "http://stream.example/b"
	s := healthTestServer(t)
	s.noteStreamStart(a)
	s.noteStreamStart(a)
	s.noteHealthEnd(a)
	if !s.stoppedAt.IsZero() {
		t.Fatal("stopped although one connection is still open")
	}
	// A station left behind says nothing about the one that plays now.
	s.noteStreamStart(b)
	s.noteHealthEnd(a)
	if !s.stoppedAt.IsZero() {
		t.Fatal("the end of the previous station stopped the current one")
	}
	since := s.playingSince
	s.noteHealthEnd(b)
	s.noteStreamStart(b) // a flap: the clock keeps running
	if !s.playingSince.Equal(since) || !s.stoppedAt.IsZero() {
		t.Error("a brief re-fetch restarted the clock")
	}
}
