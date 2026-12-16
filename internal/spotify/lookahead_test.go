package spotify

import (
	"bytes"
	"context"
	"encoding/binary"
	"strings"
	"testing"
	"time"
)

// lookAheadDrain is the real drain step with a box attached, every page
// flushed on its own (so the sink shows exactly which pages reached the
// box), and a re-point counter.
func lookAheadDrain(t *testing.T) (*Manager, *oggDrain, *fakeSink, chan struct{}) {
	t.Helper()
	m, d, fs := newDrainHarness(t, newTestChain(t, 1<<40, nil), 1)
	holdSeams(d.chain)
	fired := make(chan struct{}, 4)
	m.SetOnActivate(func(context.Context) { fired <- struct{}{} })
	return m, d, fs, fired
}

// realisticTrack is synthVorbisTrack at about the bitrate of a real Spotify
// stream (~20 KB/s instead of the synthetic ~80): the queue the look-ahead
// reads is bounded in bytes, and the field numbers are in seconds.
func realisticTrack(serial uint32, nAudio int) [][]byte {
	pages := synthVorbisTrack(serial, nAudio, false)
	for i, p := range pages {
		if g := pageGranule(p); g > 0 {
			q := append([]byte(nil), p...)
			binary.LittleEndian.PutUint64(q[6:14], uint64(g*4))
			pages[i] = q
		}
	}
	return pages
}

// splitAtSec splits a track's pages before the first audio page at or past
// sec seconds into the track.
func splitAtSec(pages [][]byte, sec int64) (before, after [][]byte) {
	for i, p := range pages {
		if oggGranule(p) >= sec*vorbisRate {
			return pages[:i], pages[i:]
		}
	}
	return pages, nil
}

// playedSongDurMs makes the song the drain is in one of durMs, as the app-skip
// detector would know it from the engine's load line.
func playedSongDurMs(m *Manager, durMs int64) {
	m.mu.Lock()
	m.streamTrackDurMs = durMs
	m.boundaryAt = time.Now().Add(-time.Minute)
	m.mu.Unlock()
}

func sinkHas(fs *fakeSink, page []byte) bool {
	return bytes.Contains(fs.buf.Bytes(), page)
}

func expectRepoint(t *testing.T, fired chan struct{}, want bool, what string) {
	t.Helper()
	select {
	case <-fired:
		if !want {
			t.Fatalf("%s re-pointed the speaker", what)
		}
	case <-time.After(300 * time.Millisecond):
		if want {
			t.Fatalf("%s did not re-point the speaker", what)
		}
	}
}

// The field case (#2351): a skip in the Spotify app while seconds of the old
// song are still queued in front of the drain. The queue is read at once and
// dropped instead of being played out at the music's pace, the new song's
// boundary re-points the speaker as before, and the new song is paced from
// where the speaker's audio stopped.
func TestLookAheadDropsTheQueuedRestOfASkippedSong(t *testing.T) {
	m, d, fs, fired := lookAheadDrain(t)
	a := realisticTrack(1, 1200) // ~63 s
	played, rest := splitAtSec(a, 30)
	queued, _ := splitAtSec(rest, 37) // the field's ~7 s, ~140 KB
	feed(d, played)
	playedSongDurMs(m, 200000) // a 200 s song, skipped 37 s in
	deliveredBefore := m.deliveredGran

	// From here on the drain paces as on the speaker: without the
	// look-ahead the queued 7 s would take 6 s to pass.
	d.leadCapSec = 1
	d.leadAnchored = false
	m.noteLibrespotLine(`time="2026-12-08T08:48:44+01:00" level=info msg="loaded track \"b\" (paused: false, position: 4ms, duration: 192250ms, prefetched: false)" uri="spotify:track:b"`)
	b := realisticTrack(2, 10) // the new song's first half second
	feedWithin(t, d, append(append([][]byte(nil), queued...), b...), 1500*time.Millisecond)

	for _, p := range queued {
		if sinkHas(fs, p) {
			t.Fatal("a queued page of the skipped song reached the speaker")
		}
	}
	for _, p := range b {
		if !sinkHas(fs, p) {
			t.Fatal("a page of the new song did not reach the speaker")
		}
	}
	expectRepoint(t, fired, true, "the new song's boundary after a skip")
	m.mu.Lock()
	delivered := m.deliveredGran
	m.mu.Unlock()
	// Dropped audio is not delivered audio: the buffer-lag books stay honest.
	if want := deliveredBefore + audioGranSum(b); delivered != want {
		t.Fatalf("delivered timeline = %d, want %d (dropped pages counted as delivered)", delivered, want)
	}
	if d.ahead.active || len(d.ahead.buf) != 0 {
		t.Fatal("the look-ahead outlived its verdict")
	}
}

// A song that ends by itself: the engine loads the next one while the old
// song's last seconds are still queued. They are the end of the song the
// listener is hearing, so every one of them reaches the speaker, in order,
// and nothing is re-pointed.
func TestLookAheadKeepsTheEndOfASongThatRanOut(t *testing.T) {
	m, d, fs, fired := lookAheadDrain(t)
	a := realisticTrack(1, 1200)
	played, queued := splitAtSec(a, audioGranSum(a)/vorbisRate-7) // its last 7 s queued
	feed(d, played)
	playedSongDurMs(m, audioGranSum(a)*1000/vorbisRate)

	m.noteLibrespotLine(`level=info msg="loaded track \"b\" (paused: false, position: 0ms, duration: 192250ms, prefetched: true)" uri="spotify:track:b"`)
	b := realisticTrack(2, 40)
	feed(d, append(append([][]byte(nil), queued...), b...))

	if want := concatPages(append(append([][]byte(nil), a...), b...)); !bytes.Equal(fs.buf.Bytes(), want) {
		t.Fatalf("the speaker got %d bytes, want the whole stream unchanged (%d bytes)", fs.buf.Len(), len(want))
	}
	expectRepoint(t, fired, false, "a song that ran to its end")
}

// A jump forward in the Spotify app: the audio queued from before the jump is
// dropped and the jump re-points the speaker as before.
func TestLookAheadDropsTheQueueBeforeASeek(t *testing.T) {
	m, d, fs, fired := lookAheadDrain(t)
	a := realisticTrack(1, 1200)
	played, rest := splitAtSec(a, 30)
	queued, _ := splitAtSec(rest, 37)
	feed(d, played)
	playedSongDurMs(m, 200000)

	jump := int64(60 * vorbisRate)
	m.noteEngineSeek((37*vorbisRate + jump) * 1000 / vorbisRate)
	after := shiftGranules(rest[len(queued):], jump)
	feed(d, append(append([][]byte(nil), queued...), after...))

	for _, p := range queued {
		if sinkHas(fs, p) {
			t.Fatal("a page from before the jump reached the speaker")
		}
	}
	for _, p := range after {
		if !sinkHas(fs, p) {
			t.Fatal("a page after the jump did not reach the speaker")
		}
	}
	expectRepoint(t, fired, true, "a seek")
}

// A jump back lands, in granules, inside or before the queued audio. It still
// shows as a step back and the queue in front of it is dropped.
func TestLookAheadDropsTheQueueBeforeASeekBack(t *testing.T) {
	m, d, fs, fired := lookAheadDrain(t)
	a := realisticTrack(1, 1200)
	played, rest := splitAtSec(a, 30)
	queued, _ := splitAtSec(rest, 37)
	feed(d, played)
	playedSongDurMs(m, 200000)

	// Back to 33 s: behind the engine (37 s), ahead of the drain (30 s), so
	// in the drain's granules the jump lands inside the queued audio.
	m.noteEngineSeek(33000)
	_, again := splitAtSec(a, 33)
	// Moved by one sample so they differ in bytes from the queued pages of
	// the same stretch.
	again = shiftGranules(again[:20], 1)
	feed(d, append(append([][]byte(nil), queued...), again...))

	for _, p := range queued {
		if sinkHas(fs, p) {
			t.Fatal("a page from before the jump back reached the speaker")
		}
	}
	if !bytes.HasSuffix(fs.buf.Bytes(), concatPages(again)) {
		t.Fatal("the audio after the jump back did not reach the speaker in order")
	}
	expectRepoint(t, fired, true, "a seek back")
}

// No boundary and no jump within the bound: the held pages go out unchanged
// and in order. Nothing is lost when the guess was wrong.
func TestLookAheadWithoutAVerdictHandsTheAudioOn(t *testing.T) {
	m, d, fs, fired := lookAheadDrain(t)
	a := realisticTrack(1, 1200) // ~33 s after the start, far past the byte bound
	played, rest := splitAtSec(a, 30)
	feed(d, played)
	playedSongDurMs(m, 200000)

	m.requestLookAhead(lookAheadLoad, 0, time.Now())
	feed(d, rest)

	if !bytes.Equal(fs.buf.Bytes(), concatPages(a)) {
		t.Fatalf("the speaker got %d bytes, want the song unchanged (%d bytes)", fs.buf.Len(), len(concatPages(a)))
	}
	expectRepoint(t, fired, false, "a look-ahead without a verdict")
}

// A jump forward of under three seconds cannot be told from playback. Once
// the hold reaches its bound, the held audio goes out unchanged.
func TestLookAheadSmallSeekHandsTheAudioOn(t *testing.T) {
	m, d, fs, _ := lookAheadDrain(t)
	a := realisticTrack(1, 1200)
	played, rest := splitAtSec(a, 30)
	feed(d, played)
	playedSongDurMs(m, 200000)

	m.noteEngineSeek(39000) // 2 s past what is queued: no recognisable jump
	rest = rest[:120]       // well past the byte bound
	feed(d, rest)
	if d.ahead.active {
		t.Fatal("the look-ahead still holds audio past the seek target")
	}
	if !bytes.Equal(fs.buf.Bytes(), concatPages(append(append([][]byte(nil), played...), rest...))) {
		t.Fatal("the held audio did not go out unchanged")
	}
}

// STR's own skip owns the old song's rest (its skip cut): the announcement
// that follows its own load must not start a look-ahead of its own.
func TestLookAheadStandsDownForSTRsOwnSkip(t *testing.T) {
	m, d, _, _ := lookAheadDrain(t)
	a := realisticTrack(1, 1200)
	played, queued := splitAtSec(a, 30)
	feed(d, played)
	playedSongDurMs(m, 200000)

	m.NoteSkip()
	m.requestLookAhead(lookAheadLoad, 0, time.Now())
	feed(d, queued[:1])
	if d.ahead.active {
		t.Fatal("a look-ahead started under STR's own skip cut")
	}
}

// An announcement the drain reaches only after a boundary is about that
// boundary, which has already been handed on.
func TestLookAheadIgnoresAnAnnouncementAboutAPassedBoundary(t *testing.T) {
	m, d, _, _ := lookAheadDrain(t)
	a := realisticTrack(1, 1200)
	played, _ := splitAtSec(a, 30)
	feed(d, played)
	playedSongDurMs(m, 200000)

	m.requestLookAhead(lookAheadLoad, 0, time.Now())
	b := realisticTrack(2, 1200)
	bPlayed, bRest := splitAtSec(b, 6)
	// The drain takes the announcement up only now, inside the next song.
	d.ahead = lookAhead{}
	m.mu.Lock()
	m.trackSeq++ // a boundary went by before the drain read on
	m.mu.Unlock()
	feed(d, bPlayed[3:])
	feed(d, bRest[:1])
	if d.ahead.active {
		t.Fatal("a look-ahead started on an announcement older than the last boundary")
	}
}

// A speaker that leaves during the look-ahead gets nothing dropped on its
// behalf: the held pages take the normal no-speaker path.
func TestLookAheadEndsWhenTheSpeakerLeaves(t *testing.T) {
	m, d, _, _ := lookAheadDrain(t)
	a := realisticTrack(1, 1200)
	played, queued := splitAtSec(a, 30)
	feed(d, played)
	playedSongDurMs(m, 200000)

	m.requestLookAhead(lookAheadLoad, 0, time.Now())
	feed(d, queued[:5])
	if !d.ahead.active {
		t.Fatal("the look-ahead did not start")
	}
	m.mu.Lock()
	m.sink = nil
	m.mu.Unlock()
	d.idle.anchored = false
	feed(d, queued[5:6])
	if d.ahead.active || len(d.ahead.buf) != 0 {
		t.Fatal("the look-ahead held on with no speaker on the stream")
	}
}

func TestLoadStartsLookAhead(t *testing.T) {
	cases := []struct {
		line    string
		lateOwn bool
		want    bool
	}{
		{`msg="loaded track \"b\" (paused: false, position: 4ms, duration: 192250ms, prefetched: false)"`, false, true},
		{`msg="loaded track \"b\" (paused: false, position: 0ms, duration: 192250ms, prefetched: true)"`, false, true},
		// A recall's staged load: the staging gate owns it.
		{`msg="loaded track \"b\" (paused: true, position: 0ms, duration: 192250ms, prefetched: false)"`, false, false},
		// The late line of a boundary already handed on.
		{`msg="loaded track \"b\" (paused: false, position: 0ms, duration: 192250ms, prefetched: false)"`, true, false},
	}
	for _, c := range cases {
		if got := loadStartsLookAhead(strings.ToLower(c.line), c.lateOwn); got != c.want {
			t.Errorf("loadStartsLookAhead(%q, lateOwn=%v) = %v, want %v", c.line, c.lateOwn, got, c.want)
		}
	}
}

// The engine's load line arms the look-ahead only when it is not the late
// line of the boundary just handed on.
func TestLoadLineRequestsLookAhead(t *testing.T) {
	m := newAppSkipTestManager()
	m.boundaryAt = time.Now().Add(-time.Minute)
	m.noteLibrespotLine(`level=info msg="loaded track \"b\" (paused: false, position: 4ms, duration: 192250ms, prefetched: false)"`)
	if m.lookAheadReq.kind != lookAheadLoad {
		t.Fatal("a playing load in mid-song did not ask for a look-ahead")
	}

	m = newAppSkipTestManager()
	m.boundaryAt = time.Now() // the boundary was handed on a moment ago
	m.noteLibrespotLine(`level=info msg="loaded track \"b\" (paused: false, position: 4ms, duration: 192250ms, prefetched: false)"`)
	if m.lookAheadReq.kind != lookAheadNone {
		t.Fatal("the late load line of a passed boundary asked for a look-ahead")
	}
}

func TestNoteEngineSeekTarget(t *testing.T) {
	m := newAppSkipTestManager()
	m.noteEngineSeek(90500)
	if m.lookAheadReq.kind != lookAheadSeek || m.lookAheadReq.targetGran != 90500*vorbisRate/1000 {
		t.Fatalf("seek request = %+v, want a seek to 90.5 s", m.lookAheadReq)
	}
}
