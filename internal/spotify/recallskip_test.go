package spotify

import (
	"context"
	"testing"
	"time"
)

// recallDrain is a speaker that plays song 1, 30 s in, on a drain whose engine
// answers the recalls of m.
func recallDrain(t *testing.T, m *Manager) (*oggDrain, *fakeSink, [][]byte, chan struct{}) {
	t.Helper()
	const ctxURI = "spotify:playlist:abc"
	makeWarm(m, ctxURI)
	chain := newTestChain(t, 1<<40, nil)
	holdSeams(chain)
	chain.publish = func(chainSnapshot) {}
	fs := &fakeSink{}
	fired := make(chan struct{}, 4)
	m.SetOnActivate(func(context.Context) { fired <- struct{}{} })
	m.mu.Lock()
	m.sink = fs
	m.engineHotUntil = time.Now().Add(time.Hour)
	m.mu.Unlock()
	d := m.newOggDrain(1, 0, chain)
	d.paused = true
	played, rest := splitAtSec(realisticTrack(1, 1200), 30)
	queued, _ := splitAtSec(rest, 37)
	feed(d, played)
	playedSongDurMs(m, 200000)
	m.ArmRecallCut()
	if err := m.Play(context.Background(), ctxURI, PlayOptions{}); err != nil {
		t.Fatal(err)
	}
	return d, fs, queued, fired
}

const appSkipLine = `level=info msg="loaded track \"b\" (paused: false, position: 0ms, duration: 192250ms, prefetched: false)" uri="spotify:track:b"`

// skipRightAfterRecall feeds a skip made in the Spotify app: the rest of the
// old song still on its way, then the new one.
func skipRightAfterRecall(t *testing.T, m *Manager, d *oggDrain, fs *fakeSink, queued, song [][]byte, fired chan struct{}) {
	t.Helper()
	d.leadCapSec, d.leadAnchored = 1, false // paced as on the speaker
	m.noteLibrespotLine(appSkipLine)
	feedWithin(t, d, append(append([][]byte(nil), queued...), song...), 1500*time.Millisecond)
	for _, p := range queued {
		if sinkHas(fs, p) {
			t.Fatal("a queued page of the skipped song reached the speaker")
		}
	}
	expectRepoint(t, fired, true, "a skip right after the recall")
}

// A key or playlist started on a paused engine resumes the song it holds. No
// boundary of the recall's own is coming, so a skip in the Spotify app seconds
// later is one: the old song's rest is dropped and the speaker re-pointed at
// once, by one path. The recall's own re-push waits for ITS boundary.
func TestASkipRightAfterAResumingRecallIsHeardAtOnce(t *testing.T) {
	m, _ := pausedEngine(t)
	d, fs, queued, fired := recallDrain(t, m)
	if !m.recalling() {
		t.Fatal("the recall window is over, the test shows nothing")
	}
	skipRightAfterRecall(t, m, d, fs, queued, realisticTrack(2, 10), fired)
	if !m.LastSkipBoundary().IsZero() {
		t.Fatal("the skip was stamped as the recall's own boundary: its re-push follows as a second one")
	}
}

// A recall that starts another song owns the change up to that song's start,
// and not the skip after it.
func TestASkipRightAfterARecallsOwnSongIsHeardAtOnce(t *testing.T) {
	m, _, cleanup := mockLibrespot(t)
	defer cleanup()
	d, fs, _, fired := recallDrain(t, m)
	own, rest := splitAtSec(realisticTrack(2, 600), 10)
	queued, _ := splitAtSec(rest, 15)
	m.noteLibrespotLine(appSkipLine) // the recall's load reads the same
	feed(d, own)
	expectRepoint(t, fired, false, "the recall's own song")
	if m.LastSkipBoundary().IsZero() {
		t.Fatal("the recall's own boundary was not stamped")
	}
	if !m.recalling() {
		t.Fatal("the recall window is over, the test shows nothing")
	}
	playedSongDurMs(m, 200000)
	skipRightAfterRecall(t, m, d, fs, queued, realisticTrack(3, 10), fired)
}
