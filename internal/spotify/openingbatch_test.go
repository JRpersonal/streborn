package spotify

import (
	"bytes"
	"testing"
	"time"
)

// newWaitingSpeaker is a speaker that attached and has got nothing, on a drain
// with the production batch size.
func newWaitingSpeaker(t *testing.T, leadCapSec float64) (*Manager, *oggDrain, *fakeSink) {
	t.Helper()
	chain := newTestChain(t, 1<<40, nil)
	holdSeams(chain)
	m, d, fs := newDrainHarness(t, chain, flushThreshold)
	d.leadCapSec = leadCapSec
	m.mu.Lock()
	m.attachSinkLocked(fs, time.Now())
	m.mu.Unlock()
	return m, d, fs
}

// Portable, 2026-12-31: the song's first page came 7.3 s after the attach, the
// header fallback at 8 s stood down for it, and the page sat in the batch until
// the speaker left without one byte.
func TestAWaitingSpeakerGetsTheSongsHeadersAtOnce(t *testing.T) {
	m, d, fs := newWaitingSpeaker(t, 0)
	song := synthVorbisTrack(0xA, 40, false)
	feed(d, song[:3])
	if !bytes.Equal(fs.buf.Bytes(), concatPages(song[:3])) {
		t.Fatalf("the waiting speaker got %d bytes, want the song's headers", fs.buf.Len())
	}
	m.headerFallback(fs)
	feed(d, song[3:])
	d.flushTo(fs)
	if !bytes.Equal(fs.buf.Bytes(), concatPages(song)) {
		t.Fatal("the stream changed")
	}
	// The next song on the playing connection goes out in batches as before.
	n := fs.buf.Len()
	feed(d, synthVorbisTrack(0xB, 40, false)[:3])
	if fs.buf.Len() != n {
		t.Fatal("header pages went out alone in the middle of the music")
	}
}

// The first audio goes out as soon as the speaker's lead is in the batch, not
// when the batch is 2 s old; what follows is batched as before.
func TestTheFirstAudioDoesNotWaitForTheBatchToAge(t *testing.T) {
	_, d, fs := newWaitingSpeaker(t, 0.3)
	song := synthVorbisTrack(0xA, 60, false)
	h := headerPageCount(song)
	start := time.Now()
	sent := 0
	for _, p := range song[h:] {
		if len(fs.buf.Bytes()) > 0 && oggCarriesAudio(fs.buf.Bytes()) {
			break
		}
		if sent == 0 {
			feed(d, song[:h])
		}
		feed(d, [][]byte{p})
		sent++
	}
	if !oggCarriesAudio(fs.buf.Bytes()) || time.Since(start) >= maxFlushAge {
		t.Fatalf("no audio after %v and %d pages", time.Since(start), sent)
	}
	if want := concatPages(song[:h+sent-1]); !bytes.Equal(fs.buf.Bytes(), want) {
		t.Fatalf("got %d bytes, want everything ahead of the page in hand (%d)", fs.buf.Len(), len(want))
	}
	// The page in hand is counted but not sent: a dropped batch takes it back.
	want := oggGranule(song[h+sent-2])
	if d.flushed != want || d.delivered <= want {
		t.Fatalf("flushed=%d delivered=%d, want flushed at %d", d.flushed, d.delivered, want)
	}
	n := fs.buf.Len()
	feed(d, song[h+sent:h+sent+1])
	if fs.buf.Len() != n {
		t.Fatal("the page after the opening batch went out alone")
	}
}

// timedSink notes when each write came and how much audio had been sent by then.
type timedSink struct {
	fakeSink
	at  []time.Time
	aud []int64
}

func (s *timedSink) Write(p []byte) (int, error) {
	n, err := s.fakeSink.Write(p)
	last := int64(0)
	for b := p; len(b) > 0; b = b[oggPageLen(b):] {
		last = max(last, oggGranule(b))
	}
	if last > 0 {
		s.at, s.aud = append(s.at, time.Now()), append(s.aud, last)
	}
	return n, err
}

// The Portable's engine, 2026-12-31: the first audio page comes a while after
// the song's first page, the rest at one to three times the music's pace. The
// first audio may not wait longer than maxFlushAge from the song's first page,
// sooner when the opening lead is there, and the speaker does not run dry
// behind it.
func TestASlowEnginesFirstAudioIsNotHeldBack(t *testing.T) {
	const slack = 300 * time.Millisecond
	for name, c := range map[string]struct {
		speed  float64
		gap    time.Duration // from the first page to the first audio page
		within time.Duration // from the first page to the first audio sent
	}{
		"real time":            {1, 500 * time.Millisecond, maxFlushAge},
		"three times":          {3, 500 * time.Millisecond, 1200 * time.Millisecond},
		"audio later than 2 s": {2, 2100 * time.Millisecond, 2100 * time.Millisecond},
		"audio just before it": {1.5, 1500 * time.Millisecond, maxFlushAge},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m, d, _ := newWaitingSpeaker(t, oggLeadCapSec)
			fs := &timedSink{}
			m.mu.Lock()
			m.attachSinkLocked(fs, time.Now())
			m.mu.Unlock()
			song := synthVorbisTrack(0xA, 500, false)
			h := headerPageCount(song)
			bos := time.Now()
			feed(d, song[:h])
			for _, p := range song[h:] {
				due := bos.Add(c.gap + time.Duration(float64(granDuration(oggGranule(p)))/c.speed))
				if time.Since(bos) > c.gap+3*time.Second {
					break
				}
				time.Sleep(time.Until(due))
				feed(d, [][]byte{p})
			}
			if len(fs.at) < 2 {
				t.Fatalf("%d writes with audio", len(fs.at))
			}
			if got := fs.at[0].Sub(bos); got > c.within+slack {
				t.Fatalf("first audio %v after the song's first page, want %v", got, c.within)
			}
			for i := 1; i < len(fs.at); i++ {
				if gap := fs.at[i].Sub(fs.at[i-1]); gap > fillFlushAge+slack {
					t.Fatalf("%v without audio while the speaker fills its lead", gap)
				}
			}
		})
	}
}
