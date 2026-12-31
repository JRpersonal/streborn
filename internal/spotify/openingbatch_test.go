package spotify

import (
	"bytes"
	"fmt"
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

// A second connection replaces the first one directly, during its first batch or
// a while after its first audio. It never runs dry, and up to openingKeep after
// that audio it gets the song from its first page, also when a key resumes the
// song at a position.
func TestAConnectionThatReplacesTheFirstOneGetsItsLead(t *testing.T) {
	for _, c := range []struct {
		after     time.Duration // from the first audio; 0: the first batch is not out yet
		fromStart bool
		at        int64 // seconds into the song the engine starts at
	}{{0, true, 0}, {200 * time.Millisecond, true, 0}, {time.Second, true, 0}, {2700 * time.Millisecond, true, 0}, {3500 * time.Millisecond, false, 0},
		{0, true, 60}, {200 * time.Millisecond, true, 60}, {time.Second, true, 60}, {1800 * time.Millisecond, true, 60}} {
		t.Run(fmt.Sprintf("%v at %d s", c.after, c.at), func(t *testing.T) {
			t.Parallel()
			m, d, _ := newWaitingSpeaker(t, oggLeadCapSec)
			m.mu.Lock()
			m.recallUntil = time.Now().Add(time.Hour) // a key's start
			m.mu.Unlock()
			song := shiftGranules(realisticTrack(0xA, 1000), c.at*vorbisRate)
			h := headerPageCount(song)
			feed(d, song[:h+3])
			rest := song[h+3:]
			second := &timedSink{}
			attach := func() {
				m.mu.Lock()
				defer m.mu.Unlock()
				m.attachSinkLocked(second, time.Now())
			}
			start := time.Now()
			if c.after == 0 {
				attach()
			} else {
				// On its own, as in the field: the drain may be waiting then.
				defer time.AfterFunc(c.after, attach).Stop()
			}
			for len(rest) > 0 && time.Since(start) < c.after+2500*time.Millisecond {
				feed(d, rest[:1])
				rest = rest[1:]
			}
			if len(second.at) == 0 {
				t.Fatal("the second connection got no audio")
			}
			wire := second.buf.Bytes()
			if got := sinkHas(&second.fakeSink, song[h]); got != c.fromStart {
				t.Fatalf("the song's first audio page was sent: %v, want %v", got, c.fromStart)
			}
			if n := bytes.Count(wire, song[2]); n != 1 {
				t.Fatalf("the song's codebooks went out %d times", n)
			}
			first := int64(0)
			for b := wire; len(b) > 0; b = b[oggPageLen(b):] {
				if first = oggGranule(b); first > 0 {
					break
				}
			}
			for i := range second.at {
				played, sent := time.Duration(0), time.Duration(0)
				if i > 0 {
					played, sent = second.at[i].Sub(second.at[0]), granDuration(second.aud[i-1]-first)
				}
				if sent < played {
					t.Fatalf("ran dry %v after its first audio, had got %v", played, sent)
				}
			}
			// Counted as delivered is what it was handed, not the song's position.
			if c.fromStart {
				want := oggGranule(song[len(song)-len(rest)-1])
				if c.at > 0 {
					want -= oggGranule(song[h])
				}
				m.mu.Lock()
				got := m.deliveredGran - m.lagBaseGran
				m.mu.Unlock()
				if got != want {
					t.Fatalf("counted %v as delivered, want %v", granDuration(got), granDuration(want))
				}
			}
			if lead := granDuration(second.aud[len(second.aud)-1] - first); lead < 5*time.Second {
				t.Fatalf("got only %v of lead", lead)
			}
		})
	}
}

// An engine that never gets ahead does not keep the speaker on small writes.
func TestTheSmallBatchesEndWithoutALead(t *testing.T) {
	_, d, fs := newWaitingSpeaker(t, oggLeadCapSec)
	song := realisticTrack(0xA, 100)
	i := 0
	for ; !oggCarriesAudio(fs.buf.Bytes()); i++ {
		feed(d, song[i:i+1])
	}
	if d.flushAge(fs) != fillFlushAge {
		t.Fatal("no small batches while the lead fills")
	}
	d.fillUntil = d.fillUntil.Add(-fillMax)
	n := fs.buf.Len()
	feed(d, song[i:i+1])
	time.Sleep(fillFlushAge + 100*time.Millisecond)
	feed(d, song[i+1:i+2])
	if fs.buf.Len() != n {
		t.Fatal("still small batches after fillMax")
	}
}

// The speaker leaves right after the song began and does not come back: the kept
// start ends with its window, also at the byte bound, where the drain waits.
func TestAKeptStartEndsWhenTheSpeakerStaysAway(t *testing.T) {
	m, d, _ := newWaitingSpeaker(t, 0)
	var slept time.Duration
	d.now = func() time.Time { return time.Now().Add(slept) }
	song := realisticTrack(0xA, 400)
	if sumLen(song) <= skipStartMaxBytes {
		t.Fatal("the song is too short to reach the bound")
	}
	h := headerPageCount(song)
	feed(d, song[:h+10])
	dropSpeaker(m)
	done := make(chan struct{})
	d.sleep = func(x time.Duration) {
		if slept += x; slept > 10*time.Minute {
			close(done)
			select {} // the drain never goes on: leave it here
		}
	}
	go func() {
		feed(d, song[h+10:])
		if !d.start.active {
			close(done)
		}
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the kept start outlived its window")
	}
	if slept > 10*time.Minute {
		t.Fatal("the drain waits for ever for a speaker that left")
	}
}

// A pause from STR right after the song began, and its resume: the speaker goes
// on with the resume's audio and does not get the song's start again.
func TestAResumeDoesNotReplayTheKeptStart(t *testing.T) {
	m, d, _ := newWaitingSpeaker(t, oggLeadCapSec)
	song := realisticTrack(0xA, 200)
	h := headerPageCount(song)
	feed(d, song[:h+10])
	if !d.start.active {
		t.Fatal("no kept start, the test proves nothing")
	}
	dropSpeaker(m)
	m.mu.Lock()
	m.resumeGate = &resumeGate{until: time.Now().Add(time.Minute), heardFrom: -1}
	m.mu.Unlock()
	feed(d, song[h+10:h+14])
	box := &fakeSink{}
	m.mu.Lock()
	m.attachSinkLocked(box, time.Now())
	m.mu.Unlock()
	feed(d, song[h+14:])
	if sinkHas(box, song[h]) || !sinkHas(box, song[h+10]) {
		t.Fatal("the resumed speaker got the song's start again, or not the resume's audio")
	}
}

// keptStart is a speaker that has just heard the first pages of a song, on a
// clock the test moves on by *off.
func keptStart(t *testing.T) (m *Manager, d *oggDrain, first *fakeSink, song [][]byte, h int, off *time.Duration) {
	t.Helper()
	m, d, first = newWaitingSpeaker(t, 0)
	off = new(time.Duration)
	d.now = func() time.Time { return time.Now().Add(*off) }
	d.sleep = func(x time.Duration) { *off += x }
	song = realisticTrack(0xA, 400)
	h = headerPageCount(song)
	feed(d, song[:h+10])
	d.flushTo(first)
	if !d.start.active || !oggCarriesAudio(first.buf.Bytes()) {
		t.Fatal("no kept start behind the first audio, the test proves nothing")
	}
	return m, d, first, song, h, off
}

func joinAt(m *Manager, d *oggDrain) *fakeSink {
	fs := &fakeSink{}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.attachSinkLocked(fs, d.now())
	return fs
}

// The speaker leaves in the window and comes back 30 s later: it goes on where
// the engine is, whether the engine played on meanwhile or stood still.
func TestASpeakerBackAfterTheWindowGoesOnLive(t *testing.T) {
	for _, played := range []int{0, 8} {
		m, d, _, song, h, off := keptStart(t)
		dropSpeaker(m)
		feed(d, song[h+10:h+10+played])
		*off += 30 * time.Second
		box := joinAt(m, d)
		live := song[h+10+played:]
		feed(d, live)
		d.flushTo(box)
		if want := append(concatPages(song[:h]), concatPages(live)...); !bytes.Equal(box.buf.Bytes(), want) {
			t.Fatalf("%d pages in between: got %d bytes, want the headers and the live audio (%d)", played, box.buf.Len(), len(want))
		}
		if d.start.active {
			t.Fatal("the kept start is still held")
		}
	}
}

// A pause in the Spotify app in the window only stops the engine's pages. The
// speaker that stays on hears nothing twice; one that fetches again in the
// window gets the song once, from its start; a later one goes on live.
func TestAnAppPauseInTheWindow(t *testing.T) {
	for name, c := range map[string]struct {
		away, fetchAt time.Duration // 0: the speaker stays on
		fromStart     bool
	}{
		"stays on":                    {away: time.Minute},
		"fetches again in the window": {away: time.Minute, fetchAt: time.Second, fromStart: true},
		"fetches again later":         {away: time.Minute, fetchAt: 20 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			m, d, first, song, h, off := keptStart(t)
			m.mu.Lock()
			m.lastConnectPauseAt = time.Now()
			m.mu.Unlock()
			box := first
			if c.fetchAt > 0 {
				dropSpeaker(m)
				*off += c.fetchAt
				box = joinAt(m, d)
			}
			*off += c.away
			feed(d, song[h+10:])
			d.flushTo(box)
			want := concatPages(song)
			if c.fetchAt > 0 && !c.fromStart {
				want = append(concatPages(song[:h]), concatPages(song[h+10:])...)
			}
			if !bytes.Equal(box.buf.Bytes(), want) {
				t.Fatalf("the speaker got %d bytes, want %d", box.buf.Len(), len(want))
			}
		})
	}
}

// Standby in the window: the drain keeps reading, or the engine's pause cannot
// land, and the speaker that wakes later does not get the old start.
func TestStandbyInTheWindowEndsTheKeptStart(t *testing.T) {
	m, d, _, song, h, off := keptStart(t)
	m.armUserStop(time.Now())
	dropSpeaker(m)
	feed(d, song[h+10:h+11])
	if d.start.active {
		t.Fatal("the kept start outlived the standby")
	}
	*off += time.Second
	box := joinAt(m, d)
	feed(d, song[h+11:])
	d.flushTo(box)
	if sinkHas(box, song[h]) || !sinkHas(box, song[h+11]) {
		t.Fatal("the woken speaker got the song's start, or not the live audio")
	}
}
