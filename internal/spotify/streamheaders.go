// streamheaders.go: a speaker never gets audio of a song whose own Vorbis
// headers it was not given.
//
// The headers carry the codebooks the audio is decoded with. They are the same
// for songs of one quality and differ between qualities (4026 bytes for music,
// 3913 for a podcast, in the bundle of #2834), and the speaker does not check
// that the audio belongs to the headers it has: with the wrong set it plays
// noise until it fetches the stream again (Portable, 2026-08-26).
//
// ServeOgg hands a joining speaker the header set on record, which is replaced
// only when a song's first audio page comes. A speaker that joined after a
// song's first page and before its first audio therefore got the set of the
// song before, then the rest of the new song's headers without their start,
// then the new song's audio. For a song that starts at a position the engine
// fetches that place first, and the gap was 311 ms (same bundle, a podcast
// started at 116 s). A song starting between ServeOgg's copy of the set and
// its attach did the same. A skip was covered by its kept start
// (skipstart.go); a session's first song, a recall, a natural song change and
// a song left within its first seconds were not.
package spotify

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"time"
)

// ensureStreamHeaders puts the live stream's header set in front of whatever
// sink is handed next, unless sink has it already: from the stream's own first
// page, or from ServeOgg. Runs for every page after a stream's first and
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
