// ogg.go: the Ogg page plane — batching/pacing constants, page parsing
// with CRC verification and splice recovery, the forward path to the box
// sink, stall detection, and the skip-cut window.

package spotify

import (
	"bufio"
	"encoding/binary"
	"io"
	"log/slog"
	"net/http"
	"time"
)

// vorbisRate is Spotify's Ogg/Vorbis sample rate; the Ogg granule position
// counts samples at this rate, which is how the drain turns bytes into a
// measured bitrate.
const vorbisRate = 44100

// flushThreshold batches Ogg pages before each write+flush to the box. The
// Bose firmware leaks memory in proportion to how many tiny HTTP chunks it
// receives, so bigger batches mean less leak. Live sweep (2026-06-05, per-value
// leak rate over a fresh boot):
//
//	  4 KB (per-page)  3.4 MB/min   stable
//	 16 KB            1.4 MB/min   stable
//	128 KB            0.6 MB/min   borderline
//	256 KB            0.38 MB/min  occasional underrun restart (~1 in 3 tracks)
//	512 KB            0.48 MB/min  frequent underrun restarts (no leak gain)
//
// The leak floors at ~0.4 MB/min; past ~256 KB there is no gain, only more
// underruns. That floor is NOT irreducible and not HTTP-related: it is the
// firmware's per-logical-stream retention (~1.25 bytes per byte of audio
// within one Vorbis stream, freed at a BOS with a new serial), measured here
// across the frees at track boundaries. Within a single long track it runs
// unbounded, which oggchain.go now caps by seaming the track into chained
// logical streams. Underruns happen because
// the single-goroutine drain blocks while writing a big batch and stops reading
// go-librespot, leaving a gap the box re-fetches over. 256 KB is the chosen
// operating point: lowest leak at the floor, with rare restarts Jens accepted
// in exchange. A lead/jitter buffer (decouple read from write) would remove the
// underruns and let it run here cleanly; tracked as a follow-up. Runtime
// override: /mnt/nv/streborn/spotify-flush-kb. Header replay is exempt.
const flushThreshold = 256 * 1024

// oggLeadCapSec is how many seconds of audio the box may hold ahead of
// realtime playback (see the pacing block in runOnce). Large enough to ride
// out Wi-Fi hiccups and give a fresh attachment an instant prefill, small
// enough that a track skip becomes audible in seconds rather than after the
// minutes of buffer the unpaced passthrough used to hand the box.
const oggLeadCapSec = 10

// maxFlushAge bounds how long a partial batch may sit before it is flushed to
// the box anyway. Under realtime pacing the size threshold alone would turn
// delivery into one 256 KB lump per ~11 s and let the box run dry in between.
const maxFlushAge = 2 * time.Second

// forward writes p to the box sink; on write error it drops the sink.
// StreamStalled reports whether a box is attached to the Ogg stream but has
// not been handed a single audio page for longer than stallAfter. That is the
// silent-stream failure the recall verify used to count as success: the box
// shows the playlist name and a spinner while nothing decodes, until the Bose
// transport gives up ~30 s later with AUDIO_ERROR_BAD_URL (field 2026-07-27).
// False when no box is attached at all.
func (m *Manager) StreamStalled() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sink == nil || m.sinkAttachedAt.IsZero() {
		return false
	}
	if !m.sinkFirstAudioAt.IsZero() {
		return false // audio did flow at least once on this attachment
	}
	return time.Since(m.sinkAttachedAt) > stallAfter
}

// stallAfter is how long an attached box may wait for its first audio page
// before STR calls it a stall. Comfortably above a normal cold start (the box
// gets the cached headers immediately and audio within a second or two) and
// well below the box's own ~30 s transport timeout, so STR notices first.
const stallAfter = 6 * time.Second

// oggGranule reads an Ogg page's granule position (sample count so far). A
// value above zero marks a page that carries actual audio, as opposed to the
// identification/comment/setup header pages that open every logical stream.
// Returns 0 for anything too short to be a page.
func oggGranule(page []byte) int64 {
	if len(page) < 14 {
		return 0
	}
	return int64(binary.LittleEndian.Uint64(page[6:14]))
}

// oggCarriesAudio reports whether a run of whole Ogg pages (one write to the
// box) holds at least one page with audio (granule above zero). It stops at
// anything that is not a complete page.
func oggCarriesAudio(b []byte) bool {
	for len(b) >= 27 && string(b[:4]) == "OggS" {
		if oggGranule(b) > 0 {
			return true
		}
		n := int(b[26])
		if len(b) < 27+n {
			return false
		}
		size := 27 + n
		for _, l := range b[27 : 27+n] {
			size += int(l)
		}
		if size > len(b) {
			return false
		}
		b = b[size:]
	}
	return false
}

func (m *Manager) forward(sink io.Writer, p []byte) {
	lifted := false
	if _, err := sink.Write(p); err != nil {
		m.mu.Lock()
		if m.sink == sink {
			m.sink = nil
		}
		m.mu.Unlock()
		return
	}
	m.mu.Lock()
	if m.sink == sink {
		m.sinkBytes += int64(len(p))
		m.sinkPages++
		now := time.Now()
		m.sinkLastPageAt = now
		// The first write carrying audio (as opposed to header pages only) is
		// the moment the box can actually start decoding. Any page of the
		// batch, not just its first: a batch that opens a song, or an
		// attachment, starts with the header pages, and reading only the
		// first page put the stamp on the NEXT write, up to a batch later,
		// which the wall-clock lag (boxlag.go) then counted from.
		if m.sinkFirstAudioAt.IsZero() && oggCarriesAudio(p) {
			m.sinkFirstAudioAt = now
			// The box is taking audio again: the no-audio activation guard
			// (idleguard.go) starts over.
			lifted = m.noteAudioDeliveredLocked()
		}
	}
	m.mu.Unlock()
	if lifted {
		m.logger.Info("spotify: the speaker is taking audio again, the no-audio guard is lifted")
	}
	if f, ok := sink.(http.Flusher); ok {
		f.Flush()
	}
}

// oggCRCTable implements the Ogg page checksum: CRC-32 with polynomial
// 0x04c11db7, initial value 0, no bit reversal, no final XOR (RFC 3533
// appendix A), computed over the whole page with the CRC field zeroed.
var oggCRCTable = func() (t [256]uint32) {
	for i := range t {
		r := uint32(i) << 24
		for k := 0; k < 8; k++ {
			if r&0x80000000 != 0 {
				r = (r << 1) ^ 0x04c11db7
			} else {
				r <<= 1
			}
		}
		t[i] = r
	}
	return
}()

// oggPageCRC computes the RFC 3533 checksum of a whole assembled page,
// treating the page's own CRC field (bytes 22..25) as zero.
func oggPageCRC(page []byte) uint32 {
	var crc uint32
	for i, b := range page {
		if i >= 22 && i < 26 {
			b = 0
		}
		crc = (crc << 8) ^ oggCRCTable[byte(crc>>24)^b]
	}
	return crc
}

// oggPageReader reads whole Ogg pages from the engine's output and VERIFIES
// each page's checksum. The verification is not pedantry: when go-librespot
// swaps passthrough sources mid-page (a user skip replaces the source at an
// arbitrary chunk offset), the truncated old page's declared body length
// swallows the NEXT track's BOS and header pages, and the drain then splices
// the new track's audio into the old logical stream: no boundary log, the
// skip-cut never disarms, and the box decodes a frankenstein stream
// (field-verified 2026-08-01). A swallowed page cannot checksum correctly,
// so on a CRC mismatch the reader pushes everything after the capture
// pattern back and rescans INSIDE those bytes for the real page start,
// recovering the swallowed BOS regardless of engine version.
type oggPageReader struct {
	r      *bufio.Reader
	push   []byte // bytes to re-serve before r (resync after a CRC mismatch)
	logger *slog.Logger
}

func newOggPageReader(r io.Reader, logger *slog.Logger) *oggPageReader {
	return &oggPageReader{r: bufio.NewReaderSize(r, 256*1024), logger: logger}
}

func (o *oggPageReader) readByte() (byte, error) {
	if len(o.push) > 0 {
		b := o.push[0]
		o.push = o.push[1:]
		return b, nil
	}
	return o.r.ReadByte()
}

func (o *oggPageReader) readFull(p []byte) error {
	n := copy(p, o.push)
	o.push = o.push[n:]
	if n == len(p) {
		return nil
	}
	_, err := io.ReadFull(o.r, p[n:])
	return err
}

// ReadPage returns the next checksum-valid Ogg page (27-byte header +
// segment table + body), resyncing past corrupt/spliced framing.
func (o *oggPageReader) ReadPage() ([]byte, error) {
	for {
		// Sync to the "OggS" capture pattern with a rolling window.
		var w [4]byte
		n := 0
		for {
			b, err := o.readByte()
			if err != nil {
				return nil, err
			}
			if n < 4 {
				w[n] = b
				n++
			} else {
				w[0], w[1], w[2], w[3] = w[1], w[2], w[3], b
			}
			if n == 4 && w[0] == 'O' && w[1] == 'g' && w[2] == 'g' && w[3] == 'S' {
				break
			}
		}
		// 23 bytes after "OggS": version, header_type, granule(8), serial(4),
		// page_seq(4), crc(4), page_segments(1).
		rest := make([]byte, 23)
		if err := o.readFull(rest); err != nil {
			return nil, err
		}
		numSegs := int(rest[22])
		segs := make([]byte, numSegs)
		if err := o.readFull(segs); err != nil {
			return nil, err
		}
		bodyLen := 0
		for _, s := range segs {
			bodyLen += int(s)
		}
		body := make([]byte, bodyLen)
		if err := o.readFull(body); err != nil {
			return nil, err
		}
		page := make([]byte, 0, 4+23+numSegs+bodyLen)
		page = append(page, 'O', 'g', 'g', 'S')
		page = append(page, rest...)
		page = append(page, segs...)
		page = append(page, body...)
		if oggPageCRC(page) == binary.LittleEndian.Uint32(page[22:26]) {
			return page, nil
		}
		// Spliced/corrupt page: rescan everything after the capture pattern.
		// The swallowed real page (usually the next track's BOS) begins
		// somewhere inside these bytes and will checksum correctly once the
		// scan lands on it. Each retry consumes at least the leading four
		// pattern bytes, so this terminates.
		if o.logger != nil {
			o.logger.Warn("spotify: dropped a page with a bad checksum, rescanning for the real page start (mid-page source handoff)", "pageBytes", len(page))
		}
		back := make([]byte, 0, len(page)-4+len(o.push))
		back = append(back, page[4:]...)
		back = append(back, o.push...)
		o.push = back
	}
}

// NoteSkip arms the skip-cut window: until the next track boundary (or the
// window's expiry) the forward loop drops the old track's audio instead of
// playing it out. Called by the webui skip worker right before
// /player/next|prev. Sized above the slowest observed engine track load
// (11 s, Portable 2026-08-01) so the boundary always lands inside it. The
// boundary ends the cut whether or not a speaker is on the stream: it is the
// new song's start either way (pauseskip.go has the field case of a cut that
// outlived its boundary).
func (m *Manager) NoteSkip() {
	m.mu.Lock()
	now := time.Now()
	m.skipCutUntil = now.Add(skipCutWindow)
	// A skip while STR's pause stands keeps the pause (pauseskip.go).
	if m.pauseStandsLocked(now) {
		m.pausedSkipUntil = now.Add(skipCutWindow)
	}
	m.mu.Unlock()
}

// skipCutWindow is how long a skip's cut waits for the new song's boundary.
const skipCutWindow = 15 * time.Second

// ArmRecallCut arms the boundary cut for a preset recall, so the box never
// re-buffers the OLD track's audio while the new context loads. The window is
// 30s, longer than NoteSkip's 15s: the recall preamble may include an account
// restart (~8s) plus the play POST before the new context's BOS can arrive.
// Extends only, never shrinks, so a re-arm mid-recall cannot cut the window
// short. Every recall path that arms this and then aborts before /player/play
// MUST disarm (clearSkipCut): an armed cut with no BOS coming drops live audio
// until the window expires.
func (m *Manager) ArmRecallCut() {
	m.mu.Lock()
	if t := time.Now().Add(30 * time.Second); t.After(m.skipCutUntil) {
		m.skipCutUntil = t
	}
	m.mu.Unlock()
}

// cutShortOfDuration reports whether a track whose pages ended at prevGran
// samples was cut clearly short of its known duration. The 5 s slack covers
// the fraction-of-a-second disagreement between the final granule and the
// advertised duration on a natural end, and a skip within the last seconds of
// a song is heard as the natural transition anyway.
// minAppSkipPlayedSec is the least a track must have played before its early
// end can count as an app skip. A sub-second "track" is a recall or attach
// seam, and a skip in the first seconds leaves too little buffered tail to be
// worth a re-point that drops the key's own stream.
const minAppSkipPlayedSec = 5

func cutShortOfDuration(prevGran, prevBody, durMs int64) bool {
	if prevBody == 0 || prevGran <= 0 || durMs <= 0 {
		return false
	}
	return prevGran*1000/vorbisRate < durMs-5000
}

// noteTrackBoundaryCut runs the app-skip detector at a track boundary: the
// track named by the newest load takes over as the one being forwarded (see
// loadedTrackDurMs in Manager) and, when the ended track was cut mid-play
// while NO STR-issued cut was armed, it stamps the skip boundary and
// re-points the box so its buffered tail of the old track is dropped. STR's
// own skip and recall paths arm the cut first, so they never trip this; a
// boundary with no known duration (agent restarted mid-play) is
// conservatively treated as natural.
func (m *Manager) noteTrackBoundaryCut(prevGran, prevBody int64) {
	m.noteTrackBoundaryCutOwn(prevGran, prevBody, false, false)
}

// noteTrackBoundaryCutOwn is noteTrackBoundaryCut for a boundary the drain
// already knows to be STR's own (own): a skip's boundary whose cut was
// consumed before the boundary reached this point (pauseskip.go). fresh says
// the speaker has next to nothing of the old song (freshSpeaker), and is not
// re-pointed. It reports whether the boundary was a skip in the Spotify app.
func (m *Manager) noteTrackBoundaryCutOwn(prevGran, prevBody int64, own, fresh bool) bool {
	m.mu.Lock()
	endedMs := m.streamTrackDurMs
	m.streamTrackDurMs = m.loadedTrackDurMs
	m.loadedTrackDurMs = 0
	m.boundaryAt = time.Now()
	m.loadSinceBoundary = false
	now := time.Now()
	// A recall in flight is STR's own doing, even after its skip cut was
	// consumed by the preamble's boundary: the real track start follows a
	// moment later and must not read as an app skip (#1077, v1.0.9).
	armed := own || now.Before(m.skipCutUntil) || now.Before(m.recallUntil)
	m.mu.Unlock()
	if armed || prevGran < minAppSkipPlayedSec*vorbisRate || !cutShortOfDuration(prevGran, prevBody, endedMs) {
		return false
	}
	// Stamp the boundary like an STR skip would, so the webui's soft-skip
	// bookkeeping (LastSkipBoundary consumers) sees a consistent timeline.
	m.noteSkipBoundary()
	if fresh {
		// A re-point only took the new song away again once it had begun to
		// play (discussion #1761).
		m.mu.Lock()
		// A context change that comes with this skip must not re-point the
		// speaker either, so the shared debounce starts here. A further skip
		// is not held back by it (repointForForeignSkip).
		m.beforeFreshSkip, m.freshSkipAt = m.lastSkipRepointLocked(), now
		m.lastActivate = now
		m.mu.Unlock()
		m.logger.Info("spotify: Spotify-app skip on a speaker that has just joined, the new song goes to it directly",
			"playedSec", prevGran/vorbisRate, "durationSec", endedMs/1000)
		return true
	}
	m.logger.Info("spotify: mid-track boundary without an STR skip (Spotify-app skip), re-pointing the box to drop its buffered tail",
		"playedSec", prevGran/vorbisRate, "durationSec", endedMs/1000)
	m.repointForForeignSkip()
	return true
}

// freshSpeakerSec is the audio of the old song a skip leaves with a speaker
// that has just joined: hearing it out is shorter than a second fetch of the
// stream.
const freshSpeakerSec = 3

// freshSpeaker reports whether the speaker on the stream was sent at most
// freshSpeakerSec of audio on this connection.
func (d *oggDrain) freshSpeaker() bool {
	m := d.m
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sink == nil {
		return false
	}
	return m.sinkFirstAudioAt.IsZero() ||
		!m.lagRebase && !m.lagBaseAt.IsZero() && d.deliveredBase+d.flushed-m.lagBaseGran <= freshSpeakerSec*vorbisRate
}

// skipCutArmed reports whether an armed user skip is awaiting its track
// boundary; clearSkipCut disarms it the moment that boundary arrives, so the
// new track's pages are never mistaken for stale ones.
func (m *Manager) skipCutArmed() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return time.Now().Before(m.skipCutUntil)
}

func (m *Manager) clearSkipCut() {
	m.mu.Lock()
	m.skipCutUntil = time.Time{}
	m.mu.Unlock()
}

// noteSkipBoundary stamps the moment a user skip's track boundary was actually
// forwarded; LastSkipBoundary exposes it. The soft-skip re-push waits for this
// before tearing the box's buffer down: pushing earlier throws the buffered
// safety margin away while the engine is still loading the new track, and a
// slow load (CDN hiccup, session tug-of-war) then starves the fresh
// attachment into a detach + recovery recall (live Portable 2026-08-19).
func (m *Manager) noteSkipBoundary() {
	m.mu.Lock()
	m.lastSkipBoundary = time.Now()
	// Snapshot how much non-header audio this attachment received before the
	// boundary (the per-attach counters reset in ServeOgg). The header
	// subtraction is conservative: it can only under-count the stale audio,
	// which errs toward NOT tearing the box's buffer down.
	m.lastBoundaryStaleBytes = max(0, m.sinkBytes-int64(len(m.headerPages)))
	m.mu.Unlock()
}

// noteSkipBoundaryWithoutSpeaker stamps a skip's boundary that passed with no
// speaker on the stream. Nothing of the old song was handed to a speaker
// after it, so nothing stale is on record: the recall re-push that reads
// LastBoundaryStaleKB must not take the previous attachment's bytes for stale
// ones.
func (m *Manager) noteSkipBoundaryWithoutSpeaker() {
	m.mu.Lock()
	m.lastSkipBoundary = time.Now()
	m.lastBoundaryStaleBytes = 0
	m.mu.Unlock()
}

// LastSkipBoundary returns when a user skip last reached its track boundary
// in the forwarded stream (zero time when none has yet).
func (m *Manager) LastSkipBoundary() time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.lastSkipBoundary
}

// LastBoundaryStaleKB reports the stale (pre-boundary) KB the current sink was
// fed before the last cut boundary landed. It gates the recall re-push: ~0
// means the armed cut kept the box's buffer clean, so no re-push (and no
// audible stream flap) is needed.
func (m *Manager) LastBoundaryStaleKB() int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.lastBoundaryStaleBytes / 1024
}
