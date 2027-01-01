// Tests for the kept start of a song skipped to (skipstart.go, #2747),
// through the real drain step.
package spotify

import (
	"bytes"
	"context"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// attachAgain registers a new connection the way ServeOgg does, with the
// header set it sends first.
func attachAgain(m *Manager) *fakeSink {
	fs := &fakeSink{}
	m.mu.Lock()
	hdr := append([]byte(nil), m.headerPages...)
	m.mu.Unlock()
	_, _ = fs.Write(hdr)
	m.mu.Lock()
	m.attachSinkLocked(fs, time.Now())
	m.sinkHeaders = hdr
	m.lastAttachAt = time.Now()
	m.mu.Unlock()
	return fs
}

func dropSpeaker(m *Manager) {
	m.mu.Lock()
	m.sink = nil
	m.mu.Unlock()
}

// skipDrain has a song playing for ten seconds on the first connection.
func skipDrain(t *testing.T) (*Manager, *oggDrain, *fakeSink, chan struct{}) {
	t.Helper()
	m, d, fs, fired := lookAheadDrain(t)
	d.sleep = func(time.Duration) {} // the gap's pacing, not under test
	played, _ := splitAtSec(realisticTrack(1, 400), 10)
	feed(d, played)
	return m, d, fs, fired
}

// The field case, STR's own skip: the song begins on the old connection, goes
// on in the gap, and the new connection still gets it from its first page.
func TestASkippedToSongStartsAtItsFirstPageOnTheNewConnection(t *testing.T) {
	for _, own := range []bool{true, false} {
		name := map[bool]string{true: "skip from STR", false: "skip in the Spotify app"}[own]
		t.Run(name, func(t *testing.T) {
			m, d, old, fired := skipDrain(t)
			if own {
				m.NoteSkip()
			} else {
				playedSongDurMs(m, 200000)
			}
			all := realisticTrack(2, 200) // ~10 s
			b, later := all[:len(all)-4], all[len(all)-4:]
			feed(d, b[:15])
			if !own {
				expectRepoint(t, fired, true, "the skip in the Spotify app")
			}
			if !sinkHas(old, b[10]) {
				t.Fatal("the old connection no longer gets the song meanwhile")
			}
			dropSpeaker(m)
			m.mu.Lock()
			m.engineHotUntil = time.Time{} // nothing else keeps the engine playing
			m.mu.Unlock()
			d.paused = false
			feed(d, b[15:30])
			if d.paused {
				t.Fatal("the engine was paused in the gap the skip itself makes")
			}
			box := attachAgain(m)
			feed(d, b[30:])
			if !bytes.Equal(box.buf.Bytes(), concatPages(b)) {
				t.Fatalf("the new connection got %d bytes, want the whole song (%d) once, from its first page",
					box.buf.Len(), sumLen(b))
			}
			m.mu.Lock()
			got := m.deliveredGran - m.lagBaseGran
			m.mu.Unlock()
			if want := audioGranSum(b); got != want {
				t.Fatalf("delivered on this connection = %d, want %d", got, want)
			}
			if d.start.active {
				t.Fatal("the kept start outlived its hand-over")
			}

			// Once only: a later re-fetch joins live.
			box2 := attachAgain(m)
			feed(d, later)
			if sinkHas(box2, b[10]) {
				t.Fatal("the start was handed out a second time")
			}
		})
	}
}

// A connection that opens before the new song's headers were read was sent the
// old song's: the new song then comes with its own.
func TestAKeptStartBringsItsHeadersWhenTheConnectionGotTheOldOnes(t *testing.T) {
	m, d, _, _ := skipDrain(t)
	m.NoteSkip()
	b := realisticTrack(2, 40)
	feed(d, b[:1])
	box := attachAgain(m)
	before := box.buf.Len()
	feed(d, b[1:])
	if got := box.buf.Bytes()[before:]; !bytes.Equal(got, concatPages(b)) {
		t.Fatalf("after the old headers the connection got %d bytes, want the new song with its own headers (%d)", len(got), sumLen(b))
	}
}

// A speaker that is not pointed at the stream again gets every page once, also
// past the bound, where the drain waits for the window to end.
func TestAKeptStartNobodyFetchesChangesNothing(t *testing.T) {
	m, d, old, _ := skipDrain(t)
	now := time.Now()
	d.now = func() time.Time { return now }
	d.sleep = func(dt time.Duration) { now = now.Add(dt) }
	m.NoteSkip()
	before := old.buf.Len()
	b := realisticTrack(2, 400)
	if sumLen(b) <= skipStartMaxBytes {
		t.Fatal("the song is too short to reach the bound")
	}
	feed(d, b)
	if !bytes.Equal(old.buf.Bytes()[before:], concatPages(b)) {
		t.Fatal("the speaker did not get the song exactly once")
	}
	if d.start.active {
		t.Fatal("the keep outlived its window")
	}
}

// The speaker comes back while the drain waits at the bound: no page is
// missing between the copy and the live audio.
func TestAConnectionOpeningAtTheBoundGetsTheWholeSong(t *testing.T) {
	m, d, _, _ := skipDrain(t)
	var box *fakeSink
	d.sleep = func(time.Duration) {
		if box == nil {
			box = attachAgain(m)
		}
	}
	m.NoteSkip()
	b := realisticTrack(2, 400)
	feed(d, b)
	if box == nil || !bytes.Equal(box.buf.Bytes(), concatPages(b)) {
		t.Fatal("the new connection did not get the whole song once")
	}
}

// A key press and STR's pause own the stream themselves.
func TestAKeptStartStandsDownForARecallAndAPause(t *testing.T) {
	for name, take := range map[string]func(*Manager){
		"recall":     func(m *Manager) { m.recallUntil = time.Now().Add(time.Minute) },
		"next skip":  func(m *Manager) { m.skipCutUntil = time.Now().Add(time.Minute) },
		"pause hold": func(m *Manager) { m.pauseHoldUntil = time.Now().Add(time.Minute) },
	} {
		t.Run(name, func(t *testing.T) {
			m, d, fs, _ := skipDrain(t)
			m.NoteSkip()
			b := realisticTrack(2, 80)
			feed(d, b[:10])
			if !d.start.active {
				t.Fatal("no start kept after the skip")
			}
			m.mu.Lock()
			take(m)
			m.mu.Unlock()
			d.skipStartPage(context.Background(), b[10], fs)
			if d.start.active {
				t.Fatal("the keep went on")
			}
		})
	}
	m, d, _, _ := skipDrain(t)
	m.ArmRecallCut()
	m.mu.Lock()
	m.recallUntil = time.Now().Add(time.Minute)
	m.mu.Unlock()
	feed(d, realisticTrack(2, 5))
	if d.start.active {
		t.Fatal("a recall's track start was kept")
	}
}

// The connection that got the kept start has the song's headers: the fallback,
// 8 s after the attach, must not send a set into the middle of the song.
func TestTheHeaderFallbackStaysOutOfAKeptStart(t *testing.T) {
	m, d, _, _ := skipDrain(t)
	bin := filepath.Join(t.TempDir(), "engine")
	if err := os.WriteFile(bin, []byte("stub"), 0o755); err != nil {
		t.Fatal(err)
	}
	m.binPath = bin
	m.NoteSkip()
	b := realisticTrack(2, 200)
	feed(d, b[:15])
	w := &lockedResponse{}
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan struct{})
	old := m.sink
	go func() {
		defer close(served)
		m.ServeOgg(w, httptest.NewRequest("GET", "/spotify/stream.ogg", nil).WithContext(ctx))
	}()
	t.Cleanup(func() { cancel(); <-served })
	var sink io.Writer
	for end := time.Now().Add(5 * time.Second); sink == nil || sink == old; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("ServeOgg did not attach")
		}
		m.mu.Lock()
		sink = m.sink
		m.mu.Unlock()
	}
	feed(d, b[15:40])
	m.headerFallback(sink) // what ServeOgg's timer does
	w.mu.Lock()
	defer w.mu.Unlock()
	if got := w.buf.Bytes(); !bytes.HasPrefix(got, concatPages(b[:15])) || bytes.Count(got, b[2]) != 1 {
		t.Fatalf("the song's headers went out %d times", bytes.Count(got, b[2]))
	}
}
