// streamheaders.go: a speaker never gets audio of a song whose own Vorbis
// headers it was not given.
//
// The headers carry the codebooks the audio is decoded with. They are the same
// for songs of one quality and differ between qualities (4026 bytes for music,
// 3913 for a podcast, in the bundle of #2834), and the speaker does not check
// that the audio belongs to the headers it has: with the wrong set it plays
// noise until it fetches the stream again (Portable, 2026-08-26).
//
// Which song a joining speaker will hear is only known once a page of it is
// here. ServeOgg used to send the set on record at once, which is the song
// BEFORE whenever a new one is about to start: a speaker joined 7 s ahead of a
// song, got a podcast's set, then the song's own start and audio on the same
// connection, and played noise until the user paused it (#2834, SoundTouch
// 300, 2026-12-28 02:53). The engine gives every stream the serial 0, and a
// decoder that is set up already takes no second header set within one serial.
//
// So a connection starts with nothing, and gets
//   - the song's own first pages, when a song starts next: its headers at once,
//     without waiting for a full batch (noAudioYet), or
//   - the running song's header set, in front of the first page it is given
//     (ensureStreamHeaders), or
//   - the set on record when no page comes at all (headerFallback). A Portable
//     waited 9 s for the first byte and played, and gave the connection up
//     after 15 s (2026-12-28).
//
// A song of another quality that starts on a connection already playing (a
// playlist that goes from music to a podcast, or a song after the fallback)
// is given a serial of its own (ownSerial), which makes it a new stream with a
// new decoder. Speakers play on across such a change (oggchain.go).
package spotify

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"time"
)

// headerFallbackAfter is how long a connection waits for the first page before
// it gets the header set on record.
const headerFallbackAfter = 8 * time.Second

// headerFallback sends sink the header set on record when nothing reached it
// yet, so the speaker does not give the silent connection up. Not while a song
// is starting: its own set is moments away. The write happens under the lock,
// so the drain's first page cannot get ahead of it; a few KB into a connection
// that has sent nothing do not block.
func (m *Manager) headerFallback(sink io.Writer) {
	m.mu.Lock()
	defer m.mu.Unlock()
	hdr := m.headerPages
	if m.sink != sink || m.sinkHeaders != nil || m.songStarting || len(hdr) == 0 {
		return
	}
	m.sinkHeaders, m.sinkIdent = hdr, bytes.Clone(oggPageBody(hdr))
	if _, err := sink.Write(hdr); err != nil {
		return
	}
	if f, ok := sink.(interface{ Flush() }); ok {
		f.Flush()
	}
	m.logger.Info("spotify: no page for the speaker yet, sent it the headers on record so it keeps waiting", "headerBytes", len(hdr))
}

// noAudioYet reports whether sink is the speaker's connection and got no audio
// yet. A song's header pages then go out as they come. In the
// batch they waited for the audio behind them, up to maxFlushAge and longer when
// that was slow, while headerFallback already stood down for the song: a
// Portable left such a stream after 9.8 s without one byte, 2.6 s after the
// song's first page, and came back 5 s later (2026-12-31).
func (m *Manager) noAudioYet(sink io.Writer) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sink == sink && m.sinkFirstAudioAt.IsZero()
}

// A connection's first audio goes out with openingLead in the batch, or once
// maxFlushAge has passed since the song's first page, whichever is sooner. The
// speaker's own log names a decoded buffer of 352800 bytes, 2 s of 16 bit stereo
// at 44.1 kHz, and a minimum depth of 1.5, read here as seconds: 2 s fill it.
// Such a lead does not outlast a 2 s batch, so until the speaker has its whole
// lead (oggLeadCapSec) the batches are fillFlushAge old at most. An engine that
// never gets ahead ends that after fillMax: no small writes for a whole song.
const (
	openingLead  = 2 * vorbisRate
	fillFlushAge = 500 * time.Millisecond
	fillMax      = 30 * time.Second
)

// firstAudioTo notes that sink is being sent its first audio.
func (d *oggDrain) firstAudioTo(sink io.Writer) {
	if d.leadCapSec > 0 {
		d.fillSink, d.fillUntil = sink, time.Now().Add(fillMax)
	}
	if d.start.opening && d.start.sink == sink {
		d.start.until = d.now().Add(openingKeep)
	}
}

// flushAge is how old a batch for sink may get.
func (d *oggDrain) flushAge(sink io.Writer) time.Duration {
	if d.fillSink == sink && time.Now().Before(d.fillUntil) {
		return fillFlushAge
	}
	return maxFlushAge
}

// flushOpening sends what is in the batch when the drain is about to wait for
// the music's pace for the first time: the speaker has its whole lead with it,
// and the usual batches begin. advance
// is the page in hand, counted as delivered but not in the batch yet.
func (d *oggDrain) flushOpening(sink io.Writer, advance int64) {
	first := d.m.noAudioYet(sink)
	if d.hdrSink != sink || d.fillSink != sink && !first {
		return
	}
	if first {
		d.firstAudioTo(sink)
	}
	d.fillSink = nil
	if len(d.pending) > 0 {
		d.flushTo(sink)
		d.flushed -= advance
	}
}

// ownSerial gives a song a stream serial of its own when it starts on a
// connection that has played one of another quality. Runs on every page before
// anything else looks at it, so the captured headers carry the serial too.
func (d *oggDrain) ownSerial(page []byte) {
	if len(page) < 27 {
		return
	}
	if page[5]&0x02 != 0 {
		d.serial = 0
		m := d.m
		m.mu.Lock()
		had := m.sinkIdent
		attached := m.sink != nil
		m.mu.Unlock()
		if attached && len(had) > 0 && !bytes.Equal(had, oggPageBody(page)) {
			d.serial = newSerial(binary.LittleEndian.Uint32(page[14:18]))
			m.logger.Info("spotify: the next song has another audio quality, starting a stream of its own for it",
				"serial", fmt.Sprintf("%08x", d.serial))
		}
	}
	if d.serial != 0 {
		rewriteOggPageIDs(page, d.serial, binary.LittleEndian.Uint32(page[18:22]))
	}
}

// oggPageBody is the body of the page b starts with, nil when b is too short.
func oggPageBody(b []byte) []byte {
	l := oggPageLen(b)
	if l <= 27 || l > len(b) {
		return nil
	}
	return b[27+int(b[26]) : l]
}

// ensureStreamHeaders puts the live stream's header set in front of whatever
// sink is handed next, unless sink has it already: from the stream's own first
// page, or from headerFallback. Runs for every page after a stream's first and
// compares once per speaker and stream.
func (d *oggDrain) ensureStreamHeaders(sink io.Writer, now time.Time) {
	if d.hdrSink == sink || len(d.liveHdr) == 0 {
		return
	}
	m := d.m
	d.hdrSink = sink
	m.mu.Lock()
	if m.sink != sink {
		// Replaced while this page waited its turn: the page goes to the
		// connection being closed, and the next one is checked for the new.
		m.mu.Unlock()
		return
	}
	had := m.sinkHeaders
	m.sinkHeaders = d.liveHdr
	m.sinkIdent = bytes.Clone(oggPageBody(d.liveHdr))
	m.mu.Unlock()
	if bytes.Equal(had, d.liveHdr) {
		return
	}
	// The batch a joining speaker takes over is this stream's (a new stream
	// always starts a batch of its own). Header pages at its start are in the
	// set already.
	batch := d.pending
	for len(batch) > 0 && oggGranule(batch) == 0 {
		l := oggPageLen(batch)
		if l <= 0 || l > len(batch) {
			break
		}
		batch = batch[l:]
	}
	if len(d.pending) == 0 {
		d.pendingSince = now
	}
	d.pending = append(append(make([]byte, 0, len(d.liveHdr)+len(batch)), d.liveHdr...), batch...)
	d.forwarded += int64(len(d.liveHdr))
	if len(had) == 0 {
		return // an ordinary join mid-song
	}
	m.logger.Info("spotify: the speaker joined while a new song was starting and had the headers of another one, sent it the right ones before the audio",
		"hadBytes", len(had), "hadSerial", oggSerialHex(had), "sentBytes", len(d.liveHdr), "sentSerial", oggSerialHex(d.liveHdr))
}

// oggSerialHex is the serial number of the logical stream page belongs to, for
// the log; "" for anything too short to be a page.
func oggSerialHex(page []byte) string {
	if len(page) < 18 {
		return ""
	}
	return fmt.Sprintf("%08x", binary.LittleEndian.Uint32(page[14:18]))
}
