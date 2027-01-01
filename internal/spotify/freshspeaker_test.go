package spotify

import (
	"bytes"
	"context"
	"encoding/binary"
	"testing"
	"time"
)

// startsAt is a track the engine starts at a position: its headers, then the
// audio from sec on.
func startsAt(pages [][]byte, sec float64) [][]byte {
	out := make([][]byte, len(pages))
	for i, p := range pages {
		out[i] = append([]byte(nil), p...)
		if g := pageGranule(p); g > 0 {
			binary.LittleEndian.PutUint64(out[i][6:14], uint64(g+int64(sec*vorbisRate)))
		}
	}
	return out
}

// A speaker that has joined and got no audio yet when the skip's song begins
// (discussion #1761) takes that song on the connection it has: no re-point, and
// nothing of the old song in front.
func TestASkipBeforeTheSpeakerHasAudioDoesNotRepointIt(t *testing.T) {
	m, d, _ := newWaitingSpeaker(t, 0)
	fired := make(chan struct{}, 4)
	m.SetOnActivate(func(context.Context) { fired <- struct{}{} })
	m.mu.Lock()
	m.sink = nil // the old song runs with nobody listening
	m.engineHotUntil = time.Now().Add(time.Hour)
	m.mu.Unlock()
	d.sleep = func(time.Duration) {}
	old, rest := splitAtSec(realisticTrack(1, 400), 10)
	feed(d, old)
	fs := &fakeSink{}
	m.mu.Lock()
	m.attachSinkLocked(fs, time.Now())
	m.mu.Unlock()
	feed(d, rest[:3]) // in the batch, not sent
	if fs.buf.Len() != 0 {
		t.Fatal("the old song's batch went out already")
	}
	playedSongDurMs(m, 200000)
	song := startsAt(realisticTrack(2, 200), 5)
	feed(d, song)
	expectRepoint(t, fired, false, "a skip before the first audio")
	d.flushTo(fs)
	if !bytes.Equal(fs.buf.Bytes(), concatPages(song)) {
		t.Fatalf("the speaker got %d bytes, want the new song alone (%d)", fs.buf.Len(), sumLen(song))
	}
	m.mu.Lock()
	got := m.deliveredGran - m.lagBaseGran
	m.mu.Unlock()
	if want := audioGranSum(song) - audioGranSum(song[:headerPageCount(song)+1]); got != want {
		t.Fatalf("delivered = %d, want %d", got, want)
	}

	// Two seconds of a song at the speaker: still no re-point, and the next
	// song follows them.
	again := &fakeSink{}
	m.mu.Lock()
	m.attachSinkLocked(again, time.Now())
	m.lastActivate = time.Time{}
	m.mu.Unlock()
	song = realisticTrack(4, 400)
	two, _ := splitAtSec(song, 2)
	feed(d, two)
	d.flushTo(again)
	d.maxGran = 30 * vorbisRate
	playedSongDurMs(m, 200000)
	feed(d, realisticTrack(5, 60))
	expectRepoint(t, fired, false, "a skip 2 s into a connection")
	d.flushTo(again)

	// With more audio at the speaker a skip re-points it as before.
	m.mu.Lock()
	m.lastActivate = time.Time{}
	m.mu.Unlock()
	playedSongDurMs(m, 200000)
	feed(d, realisticTrack(3, 400))
	d.flushTo(again)
	playedSongDurMs(m, 200000)
	m.mu.Lock()
	m.lastActivate = time.Time{}
	m.mu.Unlock()
	feed(d, realisticTrack(6, 5))
	expectRepoint(t, fired, true, "a skip of a song the speaker plays")
}

// A skip that re-pointed nothing holds back the re-point of a playlist change
// that comes with it, but not the one of the next skip: by then the speaker has
// seconds of the song that is being skipped.
func TestASkipAfterAFreshSkipRepointsTheSpeaker(t *testing.T) {
	setup := func() (*Manager, *oggDrain, *fakeSink, chan struct{}) {
		m, d, _ := newWaitingSpeaker(t, 0)
		fired := make(chan struct{}, 4)
		m.SetOnActivate(func(context.Context) { fired <- struct{}{} })
		fs := &fakeSink{}
		m.mu.Lock()
		m.sink = nil
		m.engineHotUntil = time.Now().Add(time.Hour)
		m.lastActivate = time.Now().Add(-6 * time.Second) // the switch to Spotify
		m.mu.Unlock()
		d.sleep = func(time.Duration) {}
		old, _ := splitAtSec(realisticTrack(1, 400), 10)
		feed(d, old)
		m.mu.Lock()
		m.attachSinkLocked(fs, time.Now())
		m.mu.Unlock()
		playedSongDurMs(m, 200000)
		song, _ := splitAtSec(realisticTrack(2, 400), 9)
		feed(d, song)
		d.flushTo(fs)
		expectRepoint(t, fired, false, "a skip before the first audio")
		return m, d, fs, fired
	}

	m, d, _, fired := setup()
	playedSongDurMs(m, 200000)
	feed(d, realisticTrack(3, 5))
	expectRepoint(t, fired, true, "the next skip, 9 s of the song at the speaker")
	// That was a real re-point: a third skip right after it is debounced.
	m.mu.Lock()
	held := m.lastSkipRepointLocked().Equal(m.lastActivate)
	m.mu.Unlock()
	if !held {
		t.Fatal("the real re-point does not hold the next one back")
	}

	m, _, _, fired = setup()
	m.repointBox("spotify:playlist:a", "spotify:playlist:b")
	expectRepoint(t, fired, false, "a playlist change with a fresh skip")
}
