// Tests for a song of another quality reaching a speaker that is already on
// the stream (streamheaders.go, #2834). The engine gives every stream the same
// serial, and a decoder ignores a second header set within one serial.
package spotify

import (
	"bytes"
	"context"
	"encoding/binary"
	"net/http/httptest"
	"testing"
	"time"
)

// podcastTrack is a track as Spotify delivers a podcast beside music: another
// nominal bitrate in the identification header and other codebooks.
func podcastTrack(serial uint32, nAudio int) [][]byte {
	pages := otherQualityTrack(serial, nAudio)
	ident := bytes.Clone(parsePage(pages[0]).body)
	binary.LittleEndian.PutUint32(ident[20:24], 96000)
	pages[0] = buildPage(serial, 0, 0x02, 0, lace(len(ident)), ident)
	return pages
}

// assertDecodes walks the wire like the speaker's decoder: a serial is set up
// by the first header set that comes with it, later sets are ignored.
func assertDecodes(t *testing.T, wire []byte, songs ...[][]byte) {
	t.Helper()
	setup := map[uint32][]byte{}
	song, heard := -1, map[int]bool{}
	var serial uint32
	r := newOggPageReader(bytes.NewReader(wire), nil)
	for i := 0; ; i++ {
		raw, err := r.ReadPage()
		if err != nil {
			break
		}
		p := parsePage(raw)
		switch {
		case p.flags&0x02 != 0:
			serial = p.serial
			for n, s := range songs {
				if bytes.Equal(p.body, parsePage(s[0]).body) {
					song = n
				}
			}
		case p.gran == 0:
			if bytes.HasPrefix(p.body, []byte("\x05vorbis")) && setup[p.serial] == nil {
				setup[p.serial] = p.body
			}
		default:
			if p.serial != serial || song < 0 {
				t.Fatalf("page %d: audio without a start", i)
			}
			if want := parsePage(songs[song][2]).body; !bytes.Equal(setup[p.serial], want) {
				t.Fatalf("page %d: audio of song %d decoded with another song's codebooks: noise", i, song)
			}
			heard[song] = true
		}
	}
	if len(heard) != len(songs) {
		t.Fatalf("heard %d of %d songs", len(heard), len(songs))
	}
}

// The field case: a podcast was last, the speaker joins, and seven seconds
// later a song starts on that connection.
func TestASpeakerJoiningAheadOfAnotherQualityDecodesIt(t *testing.T) {
	m, _ := newAttachTestManager(t)
	m.engineHotUntil = time.Now().Add(time.Hour)
	chain := newTestChain(t, 1<<40, nil)
	holdSeams(chain)
	d := m.newOggDrain(1, 0, chain)
	fakeDrainClock(d)
	song := synthVorbisTrack(0, 40, false)
	feed(d, podcastTrack(0, 20))

	w := &lockedResponse{}
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan struct{})
	go func() {
		defer close(served)
		m.ServeOgg(w, httptest.NewRequest("GET", "/spotify/stream.ogg", nil).WithContext(ctx))
	}()
	waitForSink(t, m)
	feed(d, song)
	cancel()
	<-served
	w.mu.Lock()
	defer w.mu.Unlock()
	assertDecodes(t, w.buf.Bytes(), song)
}

func waitForSink(t *testing.T, m *Manager) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
		m.mu.Lock()
		on := m.sink != nil
		m.mu.Unlock()
		if on {
			return
		}
	}
	t.Fatal("ServeOgg did not attach")
}

// The fallback set went out because nothing came for seconds, and then a song
// of another quality starts.
func TestASongAfterTheFallbackHeadersDecodes(t *testing.T) {
	chain := newTestChain(t, 1<<40, nil)
	holdSeams(chain)
	m, d, _ := newDrainHarness(t, chain, 1)
	feed(d, podcastTrack(0, 20))
	fs := &fakeSink{}
	m.mu.Lock()
	m.attachSinkLocked(fs, time.Now())
	m.mu.Unlock()
	m.headerFallback(fs)
	if fs.buf.Len() == 0 {
		t.Fatal("the waiting speaker got no headers")
	}
	song := synthVorbisTrack(0, 40, false)
	feed(d, song)
	assertDecodes(t, fs.buf.Bytes(), song)
}

// No fallback while a song is starting, on a connection that has something,
// or on one that is gone.
func TestTheFallbackHeadersStayOutOfTheWay(t *testing.T) {
	chain := newTestChain(t, 1<<40, nil)
	holdSeams(chain)
	m, d, _ := newDrainHarness(t, chain, 1)
	feed(d, podcastTrack(0, 20))
	dropSpeaker(m)
	song := synthVorbisTrack(0, 40, false)
	feed(d, song[:2])
	fs := &fakeSink{}
	m.mu.Lock()
	m.attachSinkLocked(fs, time.Now())
	m.mu.Unlock()
	m.headerFallback(fs)
	if fs.buf.Len() != 0 {
		t.Fatal("the podcast's headers went out while a song was starting")
	}
	feed(d, song[2:])
	n := fs.buf.Len()
	m.headerFallback(fs)
	m.headerFallback(&fakeSink{})
	if fs.buf.Len() != n {
		t.Fatal("headers in the middle of a song")
	}
	assertDecodes(t, fs.buf.Bytes(), song)
}

// A playlist that goes from music to a podcast and back on one connection.
func TestAQualityChangeOnOneConnectionIsAStreamOfItsOwn(t *testing.T) {
	chain := newTestChain(t, 1<<40, nil)
	holdSeams(chain)
	_, d, fs := newDrainHarness(t, chain, 1)
	music, podcast := synthVorbisTrack(0, 30, true), podcastTrack(0, 30)
	feed(d, music)
	feed(d, podcast)
	feed(d, music)
	assertDecodes(t, fs.buf.Bytes(), music, podcast)
}

// Songs of one quality go out exactly as the engine wrote them.
func TestSongsOfOneQualityKeepTheirBytes(t *testing.T) {
	chain := newTestChain(t, 1<<40, nil)
	holdSeams(chain)
	_, d, fs := newDrainHarness(t, chain, 1)
	a := synthVorbisTrack(0, 30, true)
	feed(d, a)
	feed(d, a)
	if !bytes.Equal(fs.buf.Bytes(), append(concatPages(a), concatPages(a)...)) {
		t.Fatal("an ordinary song change is no longer byte-identical")
	}
}
