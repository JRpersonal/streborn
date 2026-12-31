// skipstart.go: a song skipped to starts at its first page, although the
// speaker fetches the stream again a moment after the song began.
//
// Field case (#2747, ST20, 2026-12-22): four skips, two from the phone page
// and two in the Spotify app. Each time the new song's first page came while
// the speaker was still on its old connection, and the skip then made it
// fetch the stream again to drop the old song it had buffered. The new
// connection opened 0.9 to 2.1 s after the song's first page. What the engine
// had written until then had gone to the old connection, or to nobody in the
// gap between the two, so the room heard every song without its first one or
// two seconds. In the same gap the drain paused the engine for want of a
// speaker, and in one skip gave it back three seconds after the new
// connection was open.
//
// Now the drain keeps a copy of the new song's pages from its BOS on, for as
// long as the re-fetch may take (skipStartWindow). The pages go their normal
// way meanwhile: a speaker that is not pointed at the stream again (the
// re-point is debounced) misses nothing and hears nothing twice. The first
// OTHER connection that turns up gets the kept pages in front of the live
// ones, once, and the song's clocks start again with it. With the copy at its
// bound the drain stops reading, so nothing falls between the copy and the
// live pages; a speaker still on the old connection has the whole copy by
// then and plays from it. The engine is not paused in the gap.
//
// The first song on a connection is kept the same way (opening), a key's too:
// that connection gets a lead of 10 s at once, and a speaker that replaces it a
// moment later would hear the song from there. Only until openingKeep after its
// first audio: a speaker that fetches again later goes on, it does not hear the
// start over again. STR's pause, a seek and the next song end the keep as well.
package spotify

import (
	"bytes"
	"context"
	"io"
	"time"
)

const (
	// skipStartWindow is how long after the new song's first page the speaker
	// may take to fetch the stream again: 0.9 to 2.1 s in the field, about
	// 3 s after the remote's own skip key.
	skipStartWindow = 5 * time.Second
	// openingKeep is how long after a connection's first audio another one
	// still gets the song from its start.
	openingKeep = 3 * time.Second
	// skipStartMaxBytes bounds the copy: 6.5 s at 320 kbps, more than the
	// window, so a speaker left on the old connection does not run dry while
	// the drain waits at the bound.
	skipStartMaxBytes = 256 << 10
	// skipStartStep is the wait of the loop at the bound.
	skipStartStep = 25 * time.Millisecond
)

// skipStart is the kept start of a song skipped to.
type skipStart struct {
	active bool
	// opening: the first song of a connection, not a skip.
	opening bool
	// asked is busy.asked when the song began: a key, another source or a stop
	// since then ends the keep.
	asked uint64
	// sink is the connection the song began on (nil: none). Any other one is
	// the speaker fetching the stream again.
	sink  io.Writer
	until time.Time
	pages [][]byte
	bytes int
}

// skipStartEndedLocked reports whether something other than the re-fetch the
// keep waits for has taken over. A stop, standby or another source is one: the
// engine's pause lands only while the pipe is read, so the drain must not wait
// at the bound. mu held.
func (m *Manager) skipStartEndedLocked(now time.Time, s *skipStart) bool {
	return s.asked != m.busy.asked || !s.opening && m.recallOwnsStreamLocked(now) || now.Before(m.skipCutUntil) ||
		!m.userStopAt.IsZero() || now.Before(m.pauseHoldUntil) || m.resumeGate != nil || m.pauseStandsLocked(now)
}

// beginSkipStart starts the keep at the skipped-to song's BOS.
func (d *oggDrain) beginSkipStart(sink io.Writer) {
	now := d.now()
	d.m.mu.Lock()
	asked := d.m.busy.asked
	ended := d.m.recallOwnsStreamLocked(now) || d.m.resumeGate != nil || d.m.pauseStandsLocked(now)
	d.m.mu.Unlock()
	if !ended {
		d.start = skipStart{active: true, asked: asked, sink: sink, until: now.Add(skipStartWindow)}
	}
}

// skipStartPage is the keep's step for one page on the normal path. It
// returns the connection the page goes to: sink, or the one that turned up
// while the drain waited at the bound.
func (d *oggDrain) skipStartPage(ctx context.Context, page []byte, sink io.Writer) io.Writer {
	m := d.m
	for flushed := false; d.start.active; {
		at := d.now()
		m.mu.Lock()
		ended := m.skipStartEndedLocked(at, &d.start)
		if sink != nil && sink != d.start.sink && m.sink == sink && m.sinkAttachedAt.Before(at) {
			at = m.sinkAttachedAt // in time when it attached in time, not at its first page
		}
		m.mu.Unlock()
		switch {
		case ended || !at.Before(d.start.until) || d.chain.linkPending || ctx.Err() != nil:
			d.start = skipStart{}
			return sink
		case sink != nil && sink != d.start.sink:
			d.replaySkipStart(sink)
			return sink
		case d.start.bytes+len(page) <= skipStartMaxBytes:
			// A copy: the chain cutter patches pages in place.
			d.start.pages = append(d.start.pages, bytes.Clone(page))
			d.start.bytes += len(page)
			return sink
		}
		if !flushed && sink != nil && len(d.pending) > 0 {
			d.flushTo(sink)
		}
		flushed = true
		d.sleep(skipStartStep)
		m.mu.Lock()
		sink = m.sink
		m.mu.Unlock()
	}
	return sink
}

// replaySkipStart hands the kept start to the connection that has just
// opened. ServeOgg has sent it a header set already: the new song's, unless
// it opened before the drain had read those, and then they go out here.
func (d *oggDrain) replaySkipStart(sink io.Writer) {
	m := d.m
	pages, n := d.start.pages, d.start.bytes
	if d.openSink == d.start.sink {
		d.openSink = sink
	}
	d.start = skipStart{}
	// The batch is in the kept pages, and what the old connection got of the
	// song is not what this one plays.
	d.pending = d.pending[:0]
	d.dropUnsent()
	d.trackFresh = true
	d.leadAnchored = false
	m.mu.Lock()
	hasHeaders := len(d.hdr) > 0 && !d.capturing && bytes.Equal(m.sinkHeaders, d.hdr)
	if m.sink == sink {
		// On record for headerFallback, which must not send a set mid-song.
		m.sinkHeaders, m.sinkIdent = bytes.Clone(d.hdr), bytes.Clone(oggPageBody(d.hdr))
	}
	m.mu.Unlock()
	took, prev, from := false, int64(0), int64(0)
	for _, p := range pages {
		gran := pageGranule(p)
		if gran > 0 {
			if prev == 0 && seekJump(0, gran) {
				// The song starts at a position (seek.go): what lies before it
				// was never delivered.
				prev, from = gran, gran
			}
			if advance := gran - prev; advance > 0 {
				took = d.noteDelivered(advance, gran, sink) || took
			}
			prev = max(prev, gran)
			if !d.leadAnchored && d.leadCapSec > 0 {
				// Paced from the song's start: the lead cap covers the copy.
				d.leadBaseGran, d.leadBaseAt, d.leadAnchored = d.granOffset+gran, time.Now(), true
			}
		} else if hasHeaders && prev == 0 {
			continue
		}
		d.pending = append(d.pending, p...)
		d.forwarded += int64(len(p))
	}
	d.hdrSink = sink // the song's headers went ahead of it, here or from ServeOgg
	if prev > 0 {
		d.firstAudioTo(sink)
	}
	if len(d.pending) > 0 {
		d.flushTo(sink)
	}
	if took {
		m.triggerBoxLag(boxLagReasonAttach)
		m.scheduleSettledBoxLag()
	}
	m.logger.Info("spotify: the speaker fetched the stream again at the start of a song, handed it the song from its first page",
		"keptKB", n/1024, "keptSec", float64(prev-from)/vorbisRate, "pages", len(pages))
}
