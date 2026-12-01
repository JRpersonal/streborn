package spotify

import (
	"context"
	"encoding/binary"
	"testing"
	"time"
)

// shiftGranules returns copies of the pages with every real granule moved by
// delta: the engine continuing the same stream from another page after a seek
// in the Spotify app (#2210).
func shiftGranules(pages [][]byte, delta int64) [][]byte {
	out := make([][]byte, len(pages))
	for i, p := range pages {
		q := append([]byte(nil), p...)
		if g := int64(binary.LittleEndian.Uint64(q[6:14])); g > 0 {
			binary.LittleEndian.PutUint64(q[6:14], uint64(g+delta))
		}
		out[i] = q
	}
	return out
}

// seekDrain is the real drain step with a box attached and realtime pacing
// on, so a timeline that jumped with the granule would hold the drain.
func seekDrain(t *testing.T) (*Manager, *oggDrain, chan struct{}) {
	t.Helper()
	m, d, _ := newDrainHarness(t, newTestChain(t, 1<<40, nil), 1<<20)
	holdSeams(d.chain)
	d.leadCapSec = 30
	fired := make(chan struct{}, 4)
	m.SetOnActivate(func(context.Context) { fired <- struct{}{} })
	return m, d, fired
}

// feedWithin fails the test when the pages take longer than limit to pass the
// drain: the pacing waits in real time.
func feedWithin(t *testing.T, d *oggDrain, pages [][]byte, limit time.Duration) {
	t.Helper()
	done := make(chan struct{})
	go func() { feed(d, pages); close(done) }()
	select {
	case <-done:
	case <-time.After(limit):
		t.Fatalf("the drain held the pages for more than %v: the jump was paced as audio", limit)
	}
}

func audioGranSum(pages [][]byte) int64 {
	var last int64
	for _, p := range pages {
		if g := int64(binary.LittleEndian.Uint64(p[6:14])); g > 0 {
			last = g
		}
	}
	return last
}

func TestDrainForwardSeekNeitherStallsNorCountsTheJump(t *testing.T) {
	m, d, fired := seekDrain(t)
	track := synthVorbisTrack(1, 300, false)
	cut := len(track) / 2 // the header pages, then about half the audio
	jump := int64(120 * vorbisRate)
	pages := append(append([][]byte(nil), track[:cut]...), shiftGranules(track[cut:], jump)...)

	feedWithin(t, d, pages, 3*time.Second)

	select {
	case <-fired:
	case <-time.After(2 * time.Second):
		t.Fatal("a seek inside the track did not re-point the box")
	}
	m.mu.Lock()
	delivered := m.deliveredGran
	m.mu.Unlock()
	if want := audioGranSum(track); delivered > want+vorbisRate {
		t.Fatalf("delivered timeline = %d samples, want about %d: the jump was counted as delivered audio", delivered, want)
	}
	if d.maxGran != audioGranSum(track)+jump {
		t.Fatalf("maxGran = %d, want the track's position %d", d.maxGran, audioGranSum(track)+jump)
	}
}

func TestDrainBackwardSeekKeepsCountingAudio(t *testing.T) {
	m, d, fired := seekDrain(t)
	front := synthVorbisTrack(1, 300, false)
	back := synthVorbisTrack(1, 300, false)[3:] // the same audio again from its start
	pages := append(append([][]byte(nil), front...), back...)

	feedWithin(t, d, pages, 3*time.Second)

	select {
	case <-fired:
	case <-time.After(2 * time.Second):
		t.Fatal("a backward seek did not re-point the box")
	}
	m.mu.Lock()
	delivered := m.deliveredGran
	m.mu.Unlock()
	// Everything after the jump is audio the box receives; a timeline that
	// waited for the old maximum would have stopped counting.
	if want := 2*audioGranSum(front) - firstAudioGran(back); delivered < want-vorbisRate/10 {
		t.Fatalf("delivered timeline = %d samples, want about %d", delivered, want)
	}
}

func firstAudioGran(pages [][]byte) int64 {
	for _, p := range pages {
		if g := int64(binary.LittleEndian.Uint64(p[6:14])); g > 0 {
			return g
		}
	}
	return 0
}

// A start position given at load: the box has nothing of this track yet, so
// nothing is re-pointed, and the drain is not held either.
func TestDrainTrackStartingAtAPositionIsNoSeek(t *testing.T) {
	_, d, fired := seekDrain(t)
	track := synthVorbisTrack(1, 200, false)
	pages := append(append([][]byte(nil), track[:3]...), shiftGranules(track[3:], 90*vorbisRate)...)

	feedWithin(t, d, pages, 3*time.Second)

	select {
	case <-fired:
		t.Fatal("a track that starts at a position re-pointed the box")
	case <-time.After(100 * time.Millisecond):
	}
}

// A track that plays straight through never reads as a seek.
func TestDrainPlainTrackIsNoSeek(t *testing.T) {
	_, d, fired := seekDrain(t)
	feedWithin(t, d, synthVorbisTrack(1, 300, false), 3*time.Second)
	feedWithin(t, d, synthVorbisTrack(2, 300, false), 3*time.Second)
	select {
	case <-fired:
		t.Fatal("plain playback re-pointed the box")
	case <-time.After(100 * time.Millisecond):
	}
}

func TestSeekJump(t *testing.T) {
	cases := []struct {
		prev, gran int64
		want       bool
	}{
		{0, 1024, false},                     // a track's first page
		{0, 90 * vorbisRate, true},           // a track that starts at a position
		{44100, 45100, false},                // next page
		{44100, 44100 + 2*vorbisRate, false}, // a large page, still no jump
		{44100, 44100 + 4*vorbisRate, true},
		{10 * vorbisRate, 9 * vorbisRate, true}, // any step back
	}
	for _, c := range cases {
		if got := seekJump(c.prev, c.gran); got != c.want {
			t.Errorf("seekJump(%d, %d) = %v, want %v", c.prev, c.gran, got, c.want)
		}
	}
}
