// Tests for the header set a joining speaker decodes with (streamheaders.go,
// #2834), through the real ServeOgg and the real drain step.
package spotify

import (
	"bytes"
	"context"
	"log/slog"
	"net/http/httptest"
	"testing"
	"time"
)

// otherQualityTrack is a track of another quality: its setup page (the
// codebooks) differs from synthVorbisTrack's.
func otherQualityTrack(serial uint32, nAudio int) [][]byte {
	pages := synthVorbisTrack(serial, nAudio, false)
	setup := append([]byte("\x05vorbis"), bytes.Repeat([]byte{0x33}, 700)...)
	pages[2] = buildPage(serial, 2, 0, 0, lace(len(setup)), setup)
	return pages
}

// assertDecodable walks what the speaker received and fails on audio that
// follows another song's headers, or an incomplete set of its own.
func assertDecodable(t *testing.T, wire []byte, wantSerial uint32) {
	t.Helper()
	r := newOggPageReader(bytes.NewReader(wire), nil)
	var serial uint32
	var packets int
	audio := false
	for i := 0; ; i++ {
		raw, err := r.ReadPage()
		if err != nil {
			break
		}
		p := parsePage(raw)
		switch {
		case p.flags&0x02 != 0:
			serial, packets = p.serial, 1
		case p.gran == 0:
			if p.serial != serial {
				t.Fatalf("page %d: headers of %08x without their first page", i, p.serial)
			}
			packets++
		default:
			if p.serial != serial || packets < 3 {
				t.Fatalf("page %d: audio of song %08x after the headers of %08x (%d of 3): decodes to noise", i, p.serial, serial, packets)
			}
			audio = audio || p.serial == wantSerial
		}
	}
	if !audio {
		t.Fatal("the speaker got no audio of the new song")
	}
}

// joinDuring plays a song of one quality, lets the speaker go, and has a new
// connection come in through ServeOgg after n pages of a song of the other
// quality.
func joinDuring(t *testing.T, n int) []byte {
	t.Helper()
	m, _ := newAttachTestManager(t)
	m.mu.Lock()
	m.engineHotUntil = time.Now().Add(time.Hour)
	m.mu.Unlock()
	chain := newTestChain(t, 1<<40, nil)
	holdSeams(chain)
	d := m.newOggDrain(1, 0, chain)
	fakeDrainClock(d)
	next := otherQualityTrack(0xB, 40)
	feed(d, synthVorbisTrack(0xA, 3, false)) // left within its first seconds
	feed(d, next[:n])

	w := &lockedResponse{}
	attached := make(chan struct{})
	m.logger = slog.New(&onFirstAttachedRecord{m: m, fn: func() { close(attached) }})
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan struct{})
	go func() {
		defer close(served)
		m.ServeOgg(w, httptest.NewRequest("GET", "/spotify/stream.ogg", nil).WithContext(ctx))
	}()
	select {
	case <-attached:
	case <-time.After(5 * time.Second):
		t.Fatal("ServeOgg did not attach")
	}
	feed(d, next[n:])
	cancel()
	<-served
	w.mu.Lock()
	defer w.mu.Unlock()
	return bytes.Clone(w.buf.Bytes())
}

// Joining at any point of a song's start gives the speaker that song's own,
// whole header set before its audio, exactly once.
func TestASpeakerJoiningAtASongsStartGetsThatSongsHeaders(t *testing.T) {
	next := otherQualityTrack(0xB, 40)
	for n, name := range []string{"before it", "after its first page", "after two header pages",
		"after its headers, before its audio", "after its first audio"} {
		t.Run(name, func(t *testing.T) {
			wire := joinDuring(t, n)
			assertDecodable(t, wire, 0xB)
			if got := bytes.Count(wire, next[2]); got != 1 {
				t.Fatalf("the new song's codebooks went out %d times, want once", got)
			}
		})
	}
}

// joinWithHeaders registers a connection that was sent hdr before.
func joinWithHeaders(m *Manager, hdr []byte) *fakeSink {
	fs := &fakeSink{}
	_, _ = fs.Write(hdr)
	m.mu.Lock()
	m.attachSinkLocked(fs, time.Now())
	m.sinkHeaders = hdr
	m.mu.Unlock()
	return fs
}

// ServeOgg copies the header set, sends it, and only then registers the
// connection. A song whose start passes the drain in between leaves the
// speaker with the set of the song before.
func TestASongStartingInTheAttachGapDoesNotLeaveTheOldHeaders(t *testing.T) {
	chain := newTestChain(t, 1<<40, nil)
	holdSeams(chain)
	m, d, _ := newDrainHarness(t, chain, 1)
	old := synthVorbisTrack(0xA, 3, false)
	next := otherQualityTrack(0xB, 40)
	feed(d, old)
	dropSpeaker(m)
	copied := concatPages(old[:3])
	feed(d, next[:6]) // the gap
	fs := joinWithHeaders(m, copied)
	feed(d, next[6:])
	assertDecodable(t, fs.buf.Bytes(), 0xB)
}

// A speaker that takes over a batch begun for the connection before gets the
// headers in front of that batch, not behind it.
func TestTheHeadersGoAheadOfABatchTakenOver(t *testing.T) {
	chain := newTestChain(t, 1<<40, nil)
	holdSeams(chain)
	m, d, before := newDrainHarness(t, chain, 1<<30)
	old := synthVorbisTrack(0xA, 3, false)
	next := otherQualityTrack(0xB, 40)
	feed(d, old)
	feed(d, next[:2])
	d.flushTo(before) // the song's first pages are gone to the old connection
	feed(d, next[2:6])
	fs := joinWithHeaders(m, concatPages(old[:3]))
	feed(d, next[6:])
	d.flushTo(fs)
	assertDecodable(t, fs.buf.Bytes(), 0xB)
	if got := bytes.Count(fs.buf.Bytes(), next[2]); got != 1 {
		t.Fatalf("the codebooks went out %d times, want once", got)
	}
}

// A speaker that already has the live song's headers gets nothing extra.
func TestAMidSongJoinGetsItsHeadersOnce(t *testing.T) {
	chain := newTestChain(t, 1<<40, nil)
	holdSeams(chain)
	m, d, _ := newDrainHarness(t, chain, 1)
	track := synthVorbisTrack(0xA, 40, false)
	feed(d, track[:8])
	fs := attachAgain(m)
	feed(d, track[8:])
	want := append(concatPages(track[:3]), concatPages(track[8:])...)
	if !bytes.Equal(fs.buf.Bytes(), want) {
		t.Fatal("the stream of an ordinary mid-song join changed")
	}
}
