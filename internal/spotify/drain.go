// drain.go: one Ogg page from go-librespot to the box. The drain loop in
// runOnce hands every checksum-valid page to oggDrain.page, which keeps the
// current track's header set, measures the bitrate, applies the skip cut and
// the realtime pacing, batches pages into large writes and forwards them to
// the attached sink. Extracted from runOnce so the step can be tested through
// the real loop with a fake sink.

package spotify

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"os"
	"strconv"
	"time"
)

// oggDrain is the per-run state of the drain loop: everything that used to
// be a local of runOnce.
type oggDrain struct {
	m          *Manager
	flushBytes int
	leadCapSec float64
	chain      *oggChain

	// hdr accumulates the current track's header pages (BOS + the granule<=0
	// pages that follow); capturing is true between a BOS and the first audio
	// page. paused mirrors the "no consumer, engine paused" state.
	hdr       []byte
	capturing bool
	// liveHdr is the complete header set of the logical stream the live audio
	// pages belong to, and hdrSink the speaker known to have it
	// (streamheaders.go).
	liveHdr []byte
	hdrSink io.Writer
	// serial replaces the engine's stream serial for the running song, 0 to
	// leave it alone (ownSerial, streamheaders.go).
	serial uint32
	// trackFresh is set at a track boundary and consumed by the first audio
	// page of that track that is handed to the box (noteDelivered), which
	// starts the song's heard clock.
	trackFresh bool
	paused     bool
	// Bitrate measurement: body bytes and the highest granule (sample count at
	// vorbisRate) seen since the current track's BOS. kbps = bytes*8 over the
	// elapsed seconds. This is the real stream rate, not the configured nominal.
	// After a seek both count from the page the engine jumped to: rateBase is
	// that page's granule, so the rate is measured over the audio since.
	trackBody, maxGran int64
	rateBase           int64
	// lastGran is the granule of the current track's previous audio page, the
	// reference a seek is recognised against (seek.go).
	lastGran int64
	// pending batches pages so the box receives large chunks instead of one
	// tiny chunk per page (see flushThreshold: small chunks leak box memory).
	// pendingSince stamps the oldest byte in the batch, for the flush-age
	// bound.
	pending      []byte
	pendingSince time.Time
	// trackNum + forwarded count instrument the playback so the occasional
	// "track restarts at its start" can be diagnosed: track boundaries (new
	// BOS) and box (re)attaches are logged with byte/granule context.
	trackNum  int
	forwarded int64
	// Realtime pacing state (see leadCapSec in runOnce). Granules reset per
	// track, so granOffset accumulates finished tracks into one continuous
	// timeline; the anchor is set once per sink attachment at the first audio
	// page, so the lead cannot creep up by one cap per track boundary.
	granOffset, leadBaseGran int64
	leadBaseAt               time.Time
	leadAnchored             bool
	// Delivered timeline for the buffer-lag measurement (boxlag.go). Separate
	// from the pacing timeline above on purpose: pacing counts what the engine
	// produced, this counts only what was actually handed to the box.
	//   - deliveredBase: the manager's timeline when this run started. The sink
	//     outlives one go-librespot run (that is the seam design), so a drain
	//     starting its own count at zero would send the timeline backwards under
	//     an attached box on every engine restart.
	//   - delivered: granules handed to the box during this run.
	//   - flushed: delivered at the last write that reached the box, i.e. the
	//     point a dropped batch is rolled back to.
	deliveredBase, delivered, flushed int64
	//   - armedSink, armedFrom: the box whose baseline is armed but not yet
	//     taken, and flushed before the first write that reached it in that
	//     state (flushTo). A batch written out ahead of the first audio page
	//     (a song's tail flushed at the next song's boundary, a seek's flush)
	//     is that box's audio too, so its baseline starts there.
	armedSink io.Writer
	armedFrom int64
	// The recall staging gate (recallstaging.go) holds the pages from the
	// newest BOS it saw in stageBuf (stageBytes long) until it can tell a
	// paused load's preamble, which a fresh BOS after the resume replaces,
	// from the real start of the track, which it must deliver in full.
	stageBuf   [][]byte
	stageBytes int
	// No-sink pacing (paceWithoutSink): the realtime clock for pages
	// discarded while no box is attached, including the ones an armed cut
	// throws away once its race budget is spent (cutRaces). now and sleep are
	// the clock, a seam for tests.
	idle  musicClock
	now   func() time.Time
	sleep func(time.Duration)
	// The race an armed skip or recall cut may run with no speaker on the
	// stream (cutRaces): the track it started on, and how much audio it has
	// thrown away unpaced so far.
	cutRacing     bool
	cutRaceTrack  int
	cutRaced      int64
	cutRaceLogged bool
	// A skip while STR's pause stands (pauseskip.go): the new song's first
	// pages, kept in keepBuf (keepBytes long) for the resume, and the clock
	// that holds them to the music's pace. keptOwnBoundary marks the kept BOS
	// as a skip's boundary whose cut was consumed when the keep began.
	keepBuf         [][]byte
	keepBytes       int
	keepClock       musicClock
	keptOwnBoundary bool
	// The resume gate (pausekeep.go): the engine's audio after STR's resume,
	// collected in gateBuf (gateBytes long) until the speaker is attached again.
	gateBuf   [][]byte
	gateBytes int
	// The look-ahead after a change in the Spotify app (lookahead.go): the
	// pages read ahead of the pacing until the queue shows a new song, a
	// jump, or neither.
	ahead lookAhead
	// The start of a song skipped to (skipstart.go), kept for the speaker's
	// re-fetch of the stream.
	start skipStart
	// A connection's first audio (streamheaders.go): the one whose song began at
	// openSince and has no audio yet, and the one still filling its lead.
	openSink  io.Writer
	openSince time.Time
	fillSink  io.Writer
	fillUntil time.Time
	// The engine-stall marker (enginestall.go): when the drain was last done
	// with a page with a speaker attached, and which speaker that was.
	gapFrom time.Time
	gapSink io.Writer
}

// newOggDrain returns the drain state for one go-librespot run. flushBytes is
// the batch size before each write+flush to the box, leadCapSec bounds how far
// ahead of realtime the box is fed (0 disables pacing), chain is the seam
// cutter for long tracks (oggchain.go).
func (m *Manager) newOggDrain(flushBytes int, leadCapSec float64, chain *oggChain) *oggDrain {
	// Continue the delivered timeline where the previous run left it: an engine
	// restart (crash-restart loop, a deliberate volume-config restart, the OTA
	// sidecar swap) builds a new drain while the box stays attached, and a
	// timeline that restarted at zero there made every later buffer-lag reading
	// negative until the box happened to re-attach.
	m.mu.Lock()
	base := m.deliveredGran
	m.mu.Unlock()
	return &oggDrain{m: m, flushBytes: flushBytes, leadCapSec: leadCapSec, chain: chain,
		pendingSince: time.Now(), deliveredBase: base, now: time.Now, sleep: time.Sleep}
}

// noteDelivered extends the delivered timeline by audio that is actually being
// handed to the box, publishes it for the buffer-lag measurement (boxlag.go)
// and takes the per-attachment baseline when one is armed (see
// noteStreamAttachedLocked). It reports whether it took that baseline, i.e.
// whether this is the first audio the current attachment receives. sink is
// the box the page goes to.
func (d *oggDrain) noteDelivered(advance, gran int64, sink io.Writer) (tookBaseline bool) {
	m := d.m
	d.delivered += advance
	m.mu.Lock()
	defer m.mu.Unlock()
	// Where inside its song the box's newest audio is: what a pause from STR
	// measures the room's position against (pausekeep.go).
	m.deliveredTrackGran, m.deliveredTrackSeq = gran, m.trackSeq
	if d.trackFresh {
		// First audio of a new song for this box: start its heard clock
		// (trackheard.go) before this page is counted, so the audio in flight
		// is what the box held of the songs before.
		d.trackFresh = false
		now := time.Now()
		if d.now != nil {
			now = d.now()
		}
		m.startTrackHeardLocked(now)
	}
	m.deliveredGran = d.deliveredBase + d.delivered
	// The baseline belongs to the sink this page goes to. A box that attached
	// after the drain picked its sink for this page gets its baseline on the
	// next one: this page goes to the box before.
	if !m.lagRebase || m.sink != sink {
		return false
	}
	// Everything the new box is handed counts from here: this page, and the
	// pages still in the batch. Those were counted when they were batched,
	// under the attachment before, and go out to this box with the next write
	// (a box that re-fetches the stream takes over the batch). Counted ahead of
	// the baseline, the box would play them while the delivered side never
	// had them: the lag low and the playing time high by up to a batch.
	// d.flushed is the delivered count at the last write that reached a box;
	// a write that already reached THIS box while its baseline was armed
	// (flushTo) moves the start back to before that write.
	from := d.flushed
	if d.armedSink == sink {
		from = d.armedFrom
	}
	d.armedSink = nil
	m.lagBaseGran, m.lagRebase = d.deliveredBase+from, false
	m.lagBaseAt = time.Now()
	m.lagAttachGen++
	m.lagBaseSeq = m.lagSeq
	return true
}

// dropUnsent rolls the delivered timeline back to the last write that reached
// the box. The batched pages being thrown away here were counted when they were
// batched, but the box never received them, so its own clock cannot contain
// them. No baseline is taken: nothing was delivered.
func (d *oggDrain) dropUnsent() {
	m := d.m
	d.delivered = d.flushed
	m.mu.Lock()
	m.deliveredGran = d.deliveredBase + d.delivered
	m.mu.Unlock()
}

// flushTo writes the batch to sink and moves the flushed mark. A write that
// reaches a box whose baseline is armed but not yet taken (no audio page has
// been counted for it) notes where that box's audio starts, so noteDelivered
// counts this batch for it rather than ahead of its baseline.
func (d *oggDrain) flushTo(sink io.Writer) {
	m := d.m
	m.mu.Lock()
	if m.lagRebase && m.sink == sink && d.armedSink != sink {
		d.armedSink, d.armedFrom = sink, d.flushed
	}
	m.mu.Unlock()
	m.forward(sink, d.pending)
	d.pending, d.flushed = d.pending[:0], d.delivered
}

// page processes one checksum-valid Ogg page from the engine. The recall
// staging gate gets it first (recallstaging.go): while a cold recall loads
// its context paused, the pages from the newest BOS are held back until it is
// clear whether they are a preamble the resume replaces (dropped) or the real
// start of the track (delivered in full, in order, through pageNow).
func (d *oggDrain) page(ctx context.Context, page []byte) {
	m := d.m
	// How long the engine kept the speaker waiting for this page
	// (enginestall.go). Measured before anything here, and stamped again
	// once this page is dealt with, so the pacing below is not counted.
	d.noteEngineGap(page)
	defer d.stampEngineGap()
	// A look-ahead (lookahead.go) yields to STR's own flows and to a speaker
	// leaving: what it held goes out first, in order, so every gate below
	// sees the pages in the order the engine wrote them.
	if d.ahead.active {
		m.mu.Lock()
		blocked := m.lookAheadBlockedLocked(d.now())
		m.mu.Unlock()
		if blocked {
			d.endLookAhead(ctx, "STR's own skip, recall or pause took over, or the speaker left")
		}
	}
	// STR's own pause and resume (pausekeep.go) come first: a pause the engine
	// did not take holds the pipe, and a resume collects the engine's first
	// audio until the speaker is attached again. A skip made during that
	// pause keeps the new song's start for the resume (pauseskip.go).
	d.waitOutPauseHold(ctx)
	if d.pausedSkipPage(ctx, page) {
		return
	}
	if d.resumeGatePage(ctx, page) {
		return
	}
	bos := page[5]&0x02 != 0
	for {
		switch m.stagingVerdictFor(bos, d.stageBytes) {
		case stagingHold:
			if bos {
				d.dropStaged("a newer track start replaced it")
			}
			d.stageBuf = append(d.stageBuf, page)
			d.stageBytes += len(page)
			return
		case stagingWait:
			// The held stream reached its cap before the resume: this is the
			// track playing for real, not a preamble. Stop reading so the
			// engine stops producing, and decide once the resume was sent.
			select {
			case <-ctx.Done():
				return
			case <-time.After(stagingWaitStep):
			}
			continue
		case stagingRelease:
			d.releaseStaged(ctx, "no fresh track start after the resume")
		default: // stagingNone: no gate, or a fresh BOS just opened it
			// Pages held when the gate opened: a BOS means the resume started
			// the track afresh and they were a preamble; any other page means
			// the stream simply goes on (the gate was opened by a failed
			// resume or a stop), so they are its start and go out first.
			if d.stageBytes > 0 {
				if bos {
					d.dropStaged("the resume started the track afresh")
				} else {
					d.releaseStaged(ctx, "the recall gate opened without a fresh track start")
				}
			}
		}
		break
	}
	// A change in the Spotify app the queue still has in front of it
	// (lookahead.go).
	if d.lookAheadPage(ctx, page) {
		return
	}
	d.pageNow(ctx, page)
}

// releaseStaged delivers the held pages in order through the normal path:
// they are the real start of the track. Their BOS meets the recall's armed
// skip cut there exactly like a fresh one would (old tail dropped, pacing
// re-anchored), and the pacing spreads them out like live pages.
func (d *oggDrain) releaseStaged(ctx context.Context, why string) {
	buf := d.stageBuf
	d.m.logger.Info("spotify: recall staging delivers the held track start",
		"heldKB", d.stageBytes/1024, "pages", len(buf), "why", why)
	d.stageBuf, d.stageBytes = nil, 0
	for _, p := range buf {
		d.pageNow(ctx, p)
	}
}

// dropStaged throws the held pages away: they were a paused load's preamble.
func (d *oggDrain) dropStaged(why string) {
	if d.stageBytes > 0 {
		d.m.logger.Info("spotify: recall staging dropped the paused load's preamble so the track starts once",
			"droppedKB", d.stageBytes/1024, "why", why)
	}
	d.stageBuf, d.stageBytes = nil, 0
}

// pageNow is the normal path of one page: header capture, bitrate, skip cut,
// pacing, batching and the write to the box.
func (d *oggDrain) pageNow(ctx context.Context, page []byte) {
	m := d.m
	d.ownSerial(page)
	// Maintain the current track's header pages: a BOS page starts a
	// track (Vorbis identification header), the following granule<=0
	// pages carry comment/setup, the first audio page (granule>0) ends
	// the header sequence.
	htype := page[5]
	gran := int64(binary.LittleEndian.Uint64(page[6:14]))
	numSegs := int(page[26])
	bodyLen := int64(len(page) - 27 - numSegs)
	// cutBoundary: this page is the new song's start that an armed skip or
	// recall cut waits for. The cut ends here whether or not a speaker is on
	// the stream (see below).
	cutBoundary, skipped := false, false
	// joined: a skip in the Spotify app met a speaker that has just joined.
	joined := false
	switch {
	case htype&0x02 != 0: // BOS
		cutBoundary = d.keptOwnBoundary || m.skipCutArmed()
		skipped = cutBoundary && !d.keptOwnBoundary
		d.start = skipStart{}
		d.keptOwnBoundary = false
		d.trackFresh = true
		// New logical stream = track boundary. Log it with the previous
		// track's size so a premature/duplicate BOS (the suspected cause of
		// a track restarting at its start) is visible in the log.
		// With no box attached the line is rate-limited: a speaker that
		// stopped fetching once let the engine log one of these every few
		// seconds, which flushed the 32 KB NAND log tail (#1065). With a box
		// attached it stays one line per real track.
		m.mu.Lock()
		attached := m.sink != nil
		m.mu.Unlock()
		logIt, held := true, 0
		if !attached {
			logIt, held = m.bosLineLimit.allow(d.now(), noSinkBOSLineWindow)
		}
		if logIt {
			m.logger.Info("spotify: track boundary (BOS)",
				"track", d.trackNum+1, "prevTrackKB", d.trackBody/1024,
				"prevMaxGran", d.maxGran, "forwardedKB", d.forwarded/1024,
				"boxAttached", attached, "linesHeldBack", held, "serial", oggSerialHex(page))
		}
		// App-skip detector: a boundary that cuts the previous track
		// clearly short, with no STR skip or recall cut armed, came from
		// the Spotify app itself; re-point the box so it drops the old
		// track's buffered tail (see durQueueMs in Manager).
		fresh := d.freshSpeaker()
		if m.noteTrackBoundaryCutOwn(d.maxGran, d.trackBody, cutBoundary, fresh) {
			joined, skipped = fresh, !fresh // no second fetch to keep the start for
		}
		// A fresh logical stream means the engine is demonstrably
		// delivering audio: that is the recovery signal the delayed
		// auto-advance checks before skipping (see handleEnginePlaybackEnd).
		m.mu.Lock()
		m.lastEngineActiveAt = time.Now()
		m.trackSeq++
		m.songStarting = true
		m.mu.Unlock()
		d.trackNum++
		d.granOffset += d.maxGran // finished track extends the continuous timeline
		d.hdr = append([]byte(nil), page...)
		d.capturing = true
		d.liveHdr, d.hdrSink = nil, nil
		d.trackBody, d.maxGran, d.rateBase, d.lastGran = 0, 0, 0, 0
		// A real track boundary ends any artificial chain link: the new
		// track goes out under its own serial, unstamped, and a seam that
		// was cut but not yet opened is simply dropped (the box then sees a
		// natural track end). Runs before the sink block below so the BOS
		// page itself is never stamped.
		d.chain.reset(time.Now(), d.trackNum)
	case d.capturing && gran > 0: // first audio page
		m.mu.Lock()
		m.headerPages = d.hdr
		m.songStarting = false
		persist := !m.hdrPersisted && m.hdrPath != ""
		if persist {
			m.hdrPersisted = true
		}
		// The bitrate the RUNNING engine streams at, not bitr: while a
		// change is pending, config.yml already says the new value but these
		// headers still belong to the old one.
		hdrKbps := m.bitrStarted
		m.mu.Unlock()
		d.capturing = false
		d.liveHdr = d.hdr
		// Real audio from the engine: the account it is logged in as plays,
		// so a refusal recorded for it no longer stands (accountrefused.go).
		m.noteAccountStreamed()
		if persist {
			// Persist one valid header set to NAND for the next cold boot.
			// Once only (guarded above), so no per-track flash wear.
			if err := os.WriteFile(m.hdrPath, d.hdr, 0o644); err != nil {
				m.logger.Debug("spotify: persist stream headers failed", "err", err)
			}
			// The set is only valid for the bitrate it was captured at
			// (Vorbis codebooks differ per profile; a mismatched replay
			// decodes to noise). The marker lets the next boot reject a
			// stale set after a quality change.
			if err := os.WriteFile(m.hdrPath+".kbps", []byte(strconv.Itoa(hdrKbps)), 0o644); err != nil {
				m.logger.Debug("spotify: persist header bitrate marker failed", "err", err)
			}
		}
	case d.capturing:
		d.hdr = append(d.hdr, page...)
	}
	if gran > 0 {
		if seekJump(d.lastGran, gran) {
			if d.lastGran > 0 {
				d.start = skipStart{} // the room hears the jump's target next
			} // else the song starts at a position: its start is kept like any
			d.noteSeekJump(gran)
		}
		d.lastGran = gran
	}
	d.trackBody += bodyLen
	// How much new audio this page adds to the current track. Granules are the
	// track's own sample clock and restart per track, so the ADVANCE is what
	// extends the continuous timelines; it is computed for every page, including
	// the ones that are about to be dropped, because d.maxGran has to track the
	// engine's production either way.
	advance := int64(0)
	if gran > d.maxGran {
		advance, d.maxGran = gran-d.maxGran, gran
	}
	if streamed := d.maxGran - d.rateBase; streamed > vorbisRate { // at least one second streamed
		kbps := int(d.trackBody * 8 * vorbisRate / (streamed * 1000))
		m.mu.Lock()
		m.actualKbps = kbps
		m.mu.Unlock()
	}

	m.mu.Lock()
	sink := m.sink
	haveHdr := len(m.headerPages) > 0
	repause := sink == nil && m.drainRepause
	if repause {
		m.drainRepause = false
	}
	m.mu.Unlock()
	if repause && d.paused {
		// The engine was paused for want of a speaker and has been told to
		// play since (the Spotify app's play button): pause it again below
		// unless a recall keeps it hot, or it plays to nobody (#2204).
		d.paused = false
		m.logger.Info("spotify: the engine plays again with no speaker taking the stream, pausing it again unless a recall keeps it playing")
	}

	if skipped {
		// Before the branches below disarm the skip's cut.
		d.beginSkipStart(sink)
	}
	if htype&0x02 != 0 && !d.start.active && sink != nil && m.noAudioYet(sink) {
		// The speaker's first song: kept as well (skipstart.go).
		m.mu.Lock()
		asked := m.busy.asked
		m.mu.Unlock()
		d.start = skipStart{active: true, opening: true, asked: asked, sink: sink, until: d.now().Add(skipStartWindow)}
	}
	if d.start.active {
		if htype&0x02 != 0 {
			d.start.pages, d.start.bytes = [][]byte{bytes.Clone(page)}, len(page)
		} else {
			sink = d.skipStartPage(ctx, page, sink)
		}
	}

	if !m.skipCutArmed() {
		d.cutRacing = false // the next cut starts a race of its own
	}
	if sink != nil {
		d.paused = false
		d.idle.anchored = false // next no-sink stretch anchors fresh
		// Track-boundary flush: a new BOS is a new logical Vorbis stream
		// (the box must reload codebooks). If the BOS is buried mid-batch
		// behind the previous track's tail, the box re-inits on a partial
		// chunk and the new track audibly restarts (live-observed, ~1 in 3
		// tracks). Flushing the tail first makes the BOS begin on a clean
		// chunk boundary so the decoder re-inits cleanly.
		//
		// Skip cut: when this boundary was CAUSED by a user skip, the old
		// track's unsent tail is noise the user asked to get away from, so
		// it is dropped instead of flushed and the new track starts that
		// much sooner. A natural track end never has an armed skip window,
		// so song endings are never clipped. The cut disarms here and the
		// pacing re-anchors, so the new track gets its instant prefill.
		if htype&0x02 != 0 {
			boundary := "track-boundary"
			if cutBoundary {
				m.logger.Info("spotify: skip cut, boundary reached; dropped the old track's unsent tail", "droppedKB", len(d.pending)/1024)
				d.pending = d.pending[:0]
				d.dropUnsent() // the box never got this batch: keep the lag honest
				m.clearSkipCut()
				m.noteSkipBoundary()
				d.leadAnchored = false
				// Named apart for the lag measurement below: a skip makes the
				// box drop its buffer, so the two clocks are mid-jump here and
				// the number must not be read like a steady-state one.
				boundary = boxLagReasonAfterSkip
			} else if joined {
				// The old song's batch never went out and is not wanted now.
				d.pending = d.pending[:0]
				d.dropUnsent()
				d.leadAnchored = false
				boundary = boxLagReasonAfterSkip
			} else if len(d.pending) > 0 {
				d.flushTo(sink)
			}
			// One buffer-lag measurement per track boundary (boxlag.go). The
			// delivered side is sampled here, the box's SOAP round trip runs in
			// the background: the drain is pacing live audio and must never wait
			// on the box.
			m.triggerBoxLag(boundary)
		} else if m.skipCutArmed() && gran > 0 {
			// Stale audio between the user's skip and the new track's
			// boundary. The first version PACED these pages to realtime, so
			// the boundary reached the box up to a full lead cap late and
			// the skip felt >20 s (Jens, live 2026-08-01 00:30). They carry
			// nothing the user wants to hear: drop them outright and race
			// to the boundary.
			//
			// Never bounded here, with a speaker on the stream (cutRaces
			// bounds only the drop without one). The pipe and the box's lead
			// hold more than 20 s of the old song at the press, and a bound
			// in audio seconds was spent before the engine had even loaded
			// the next song: the rest went at the music's pace, the boundary
			// reached the box 28 s after the press while it starved, the
			// skip's own window had run out by then and the boundary was
			// taken for a skip in the Spotify app (Portable, 2026-12-04
			// 06:25). The engine's load came late in that run as well (15 s,
			// against 6 s for an unpaced skip minutes later), likely for the
			// reason its pause does while nobody reads the pipe (see the
			// pause note in the no-consumer branch below). What ends this
			// race is the new song's boundary or the cut's own window, both
			// bounded in time.
			return
		}
		// Publish the delivered timeline for the buffer-lag measurement
		// (boxlag.go). After the skip cut above, because those pages are dropped
		// and the box's own clock can never contain them; still before the pacing
		// wait below, because the number this is compared against is the position
		// go-librespot reports to the Spotify app, i.e. the page that has just
		// left the engine's pipe rather than the one the pacing is holding back.
		if advance > 0 && d.noteDelivered(advance, gran, sink) {
			// First audio of a new attachment: both clocks are at their start, so
			// this is the zero check the attach reading exists for. Taken here
			// rather than where the box attached, so the two sides share one
			// instant.
			m.triggerBoxLag(boxLagReasonAttach)
			// The attach reading is a zero check, not a lag (both sides are at
			// zero by construction). One more reading once the box is playing
			// gives this attachment a real number; without it the next one
			// came only at the next natural track boundary, minutes away, and
			// never after a skip's re-push (#1797).
			m.scheduleSettledBoxLag()
		}
		// Realtime pacing: anchor once per attachment at the first audio
		// page, then hold each page until its position on the continuous
		// timeline is within leadCapSec of wall clock. A detach mid-wait
		// (box paused or dropped the stream) bails out immediately.
		if gran > 0 && d.leadCapSec > 0 {
			timeline := d.granOffset + gran
			if d.hdrSink != sink && m.noAudioYet(sink) {
				d.leadAnchored = false // it replaced another connection: a lead of its own
			}
			if !d.leadAnchored {
				d.leadBaseGran, d.leadBaseAt, d.leadAnchored = timeline, time.Now(), true
			}
			for {
				ahead := float64(timeline-d.leadBaseGran)/float64(vorbisRate) - time.Since(d.leadBaseAt).Seconds()
				if ahead <= d.leadCapSec || ctx.Err() != nil {
					break
				}
				d.flushOpening(sink, advance)
				time.Sleep(min(time.Duration((ahead-d.leadCapSec)*float64(time.Second)), 250*time.Millisecond))
				m.mu.Lock()
				stillAttached := m.sink == sink
				m.mu.Unlock()
				if !stillAttached {
					break
				}
			}
		}
		now := time.Now()
		if d.capturing && htype&0x02 == 0 && d.hdrSink != sink {
			// A speaker that joined after this song's first page: the rest of
			// the headers is no use to it without the start, it gets the whole
			// set in front of the first audio page (ensureStreamHeaders).
			return
		}
		// Chain seam, second half: the page before this one was sent with
		// EOS (cutHere below), so this page opens the next logical stream.
		// The track's own header pages go out again under a fresh serial
		// right in front of it, and the late-joiner header set follows
		// suit, so a box that re-attaches mid-link gets headers carrying
		// the serial the live pages carry. Deferred to here on purpose: had
		// a real BOS followed the cut instead, reset() above dropped the
		// pending link and no header-only stream ever reaches the box.
		if d.chain.linkPending {
			link := d.chain.openLink(d.hdr)
			m.mu.Lock()
			m.headerPages = link
			m.sinkSeams++
			m.mu.Unlock()
			d.liveHdr, d.hdrSink = link, sink
			d.pending = append(d.pending, link...)
			d.pendingSince = now
			d.forwarded += int64(len(link))
			if page[5]&0x01 != 0 {
				m.logger.Warn("spotify: chain seam opened on a continued page (malformed stream), decoder will drop one packet", "flags", page[5])
			}
		}
		if htype&0x02 != 0 {
			d.hdrSink = sink // it gets this stream from its first page on
			m.mu.Lock()
			if m.sink == sink {
				m.sinkIdent = bytes.Clone(oggPageBody(page))
				if m.sinkHeaders == nil {
					m.sinkHeaders = []byte{} // it has a start: no fallback set
				}
			}
			m.mu.Unlock()
		} else {
			d.ensureStreamHeaders(sink, now)
		}
		// Chain seam, first half: on a long track, end the current logical
		// stream on this page (EOS flag) so the box frees the buffer it
		// holds per logical stream (oggchain.go). The page is then stamped
		// with the live link's serial and sequence like every other page.
		seam := d.chain.cutHere(page, !d.capturing && len(d.hdr) > 0, now)
		d.chain.stamp(page)
		// Batch pages into large writes (see flushThreshold) so the box
		// gets large chunks, not a tiny chunk per page. With the realtime
		// pacing above, the size threshold alone is a trap: at ~187 kbps it
		// takes ~11 s to fill 256 KB, so the box received its audio as one
		// lump per ~11 s, ran dry in between, and a skip landing in the gap
		// starved it into detaching (live 2026-08-01 01:13, followed by a
		// recovery recall that read as a double skip). A flush-age bound
		// keeps the flow continuous; the chunks stay far above the
		// per-page writes the size threshold exists to prevent.
		opening := m.noAudioYet(sink)
		if opening && htype&0x02 != 0 {
			d.openSink, d.openSince = sink, now
		}
		if len(d.pending) == 0 {
			d.pendingSince = now
			if opening && d.openSink == sink {
				d.pendingSince = d.openSince // its headers went ahead, the wait began with them
			}
		}
		d.pending = append(d.pending, page...)
		d.forwarded += int64(len(page))
		// A seam flushes at once: the old link ends on a clean chunk, the
		// same rule as the tail flush before a real BOS above.
		// A speaker that has no audio yet, or not its lead, is served sooner
		// (streamheaders.go).
		if seam || len(d.pending) >= d.flushBytes || time.Since(d.pendingSince) > d.flushAge(sink) ||
			opening && (d.capturing || d.delivered-d.flushed >= openingLead) {
			if opening && !d.capturing {
				d.firstAudioTo(sink)
			}
			d.flushTo(sink)
		}
		d.chain.probe(now, "")
		return
	}
	d.leadAnchored = false // no consumer: next attachment re-anchors fresh
	if cutBoundary {
		// The boundary a skip or recall cut waits for, with no speaker on the
		// stream. Left armed, the cut outlived the boundary it was for, and
		// once a speaker attached it threw away every page of the new song
		// while the engine raced through it unpaced (Portable, 2026-12-04: a
		// Next while paused, the song came back 70 s in).
		m.clearSkipCut()
		m.noteSkipBoundaryWithoutSpeaker()
		m.logger.Info("spotify: skip cut, boundary reached with no speaker on the stream")
	}
	// No consumer: drop any half-filled batch so a freshly attaching box
	// starts clean, then once a track's headers are captured pause
	// go-librespot so it stops producing (no racing) until a box attaches
	// and ServeOgg resumes it.
	d.pending = d.pending[:0]
	d.dropUnsent() // same rule as the skip cut: undelivered audio is not delivered
	// A seam still waiting for its proof line gets it now: the box is gone,
	// so its memory reading will not move for this link any more. The link
	// byte count is deliberately NOT reset, an HTTP re-attach frees nothing
	// on the box (field 2026-09-07, Phase A).
	d.chain.probe(time.Now(), "detach")
	// During a recall keep the engine playing even with no sink: a hardware
	// preset press makes the box flap its source (1036 INVALID_SOURCE) and
	// drop the sink repeatedly before it settles, and pausing here stranded
	// the engine so the settled box never got audio. engineHot() covers the
	// recall + verify window; outside it, pause as before so an idle box does
	// not keep go-librespot decoding to nothing.
	//
	// The pause goes out in the background, never in this loop. The engine's
	// passthrough output writes to the pipe while holding the lock its Pause
	// needs, so a pause can only land while somebody reads the pipe: waiting
	// for it here, with nothing reading, held both sides until the deadline
	// ran out. That is the "context deadline exceeded" on every pause of a
	// Spotify stream from STR (Portable, 2026-12-04), and the engine played on
	// unheard afterwards.
	//
	// Nor in the gap a skip's re-fetch makes (skipstart.go): the speaker is
	// back within a second or two, and the pause landed after it was.
	if !d.paused && haveHdr && !m.engineHot() && !d.start.active {
		d.paused = true
		go m.pauseForNoSpeaker(ctx)
	}
	// Whether hot or not, never discard faster than the music plays.
	if gran > 0 {
		d.paceWithoutSink(ctx, d.granOffset+gran, advance)
	}
}

// No-sink pacing tunables. noSinkLeadSec is how far ahead of wall clock the
// discard may run, noSinkResyncSec how far behind it may fall (an engine that
// stalled on the CDN) before the clock is re-anchored instead of letting the
// discard burst to catch up, noSinkPaceStep the longest single sleep so a box
// that attaches mid-wait is served within a quarter second.
const (
	noSinkLeadSec       = 1.0
	noSinkResyncSec     = 2.0
	noSinkPaceStep      = 250 * time.Millisecond
	noSinkBOSLineWindow = 30 * time.Second
)

// paceWithoutSink holds a page that has no box to go to until its position on
// the continuous timeline is due on the wall clock.
//
// Why pacing and not "pause after ~10 s without a sink": the engine is kept hot
// with no sink (engineHot) because a hardware preset press makes the box flap
// its source for several seconds and then attach, and a paused engine at that
// moment was stranded and never played (PR #454). The flap regularly takes about
// ten seconds (live .79 2026-07-24), so a 10 s pause timer would cut into
// exactly the window keep-hot exists for, and a shorter one brings the strand
// back. Pacing keeps the engine live and its position current for the whole
// window, so the box still gets audio the instant it attaches, while a box that
// never attaches costs no more than normal listening: one track per track
// length instead of one every ~5 s. Discarding at wire speed was the #1065
// storm: go-librespot ran through a whole track every ~5 s with nothing
// listening, Spotify refused the audio keys ("failed retrieving aes key") and
// answered 429 for the account for over ten minutes.
//
// The one exception is the stale tail a skip or recall cut is waiting to drop
// (skipCutArmed): with a box attached those pages are dropped outright to reach
// the new track sooner, and pacing them here would delay the recalled track by
// the same amount. The race is limited to the track that was playing when the
// cut was seen and to cutRaceMaxSec of audio (cutRaces); the next track
// boundary ends it. Once a speaker attaches, the drop races on unbounded (the
// skip cut in pageNow), and the wait here ends at once (stop below).
func (d *oggDrain) paceWithoutSink(ctx context.Context, timeline, advance int64) {
	m := d.m
	if m.skipCutArmed() && d.cutRaces(advance) {
		d.idle.anchored = false
		return
	}
	d.idle.hold(ctx, d, timeline, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return m.sink != nil // a box arrived: the next page goes to it at once
	})
}

// cutRaceMaxSec bounds the audio an armed skip or recall cut throws away
// faster than it plays while NO speaker is on the stream. With nobody
// listening there is no skip to hurry: the bound is there so a cut whose
// boundary does not come cannot run the engine through a song in seconds, the
// #1065 storm in another guise (Portable, 2026-12-04: a Next while paused, the
// song came back 70 s in). Past it the cut still drops, at the music's pace,
// and a speaker that attaches takes over at once and races on unbounded.
//
// With a speaker on the stream the cut is never bounded (pageNow): the old
// song buffered at the press alone can exceed this, and a paced drop there
// delayed the boundary by the full rest of it (Portable, 2026-12-04 06:25).
const cutRaceMaxSec = 20

// cutRaces reports whether a page the armed cut throws away with no speaker on
// the stream, advance granules long, may go at once (true) or has to wait for
// the music's pace. The race is the track the cut was first seen on, and no
// more than cutRaceMaxSec of it.
func (d *oggDrain) cutRaces(advance int64) bool {
	if !d.cutRacing {
		d.cutRacing, d.cutRaceTrack, d.cutRaced, d.cutRaceLogged = true, d.trackNum, 0, false
	}
	if d.trackNum != d.cutRaceTrack {
		return false
	}
	d.cutRaced += advance
	if d.cutRaced <= cutRaceMaxSec*vorbisRate {
		return true
	}
	if !d.cutRaceLogged {
		d.cutRaceLogged = true
		d.m.logger.Warn("spotify: with no speaker on the stream the skip cut threw away its most without reaching a new song, dropping the rest at the music's pace",
			"droppedSec", d.cutRaced/vorbisRate)
	}
	return false
}

// musicClock holds pages to the music's pace: anchored at one page, every
// later page waits until its place on the timeline is due on the wall clock,
// noSinkLeadSec ahead at most.
type musicClock struct {
	baseGran int64
	baseAt   time.Time
	anchored bool
}

// hold waits until the page at timeline is due. A clock that fell more than
// noSinkResyncSec behind starts over instead of letting the pages burst to
// catch up. stop, when given, ends the wait early.
func (c *musicClock) hold(ctx context.Context, d *oggDrain, timeline int64, stop func() bool) {
	now := d.now()
	if !c.anchored {
		c.baseGran, c.baseAt, c.anchored = timeline, now, true
		return
	}
	for {
		wait := noSinkWait(timeline-c.baseGran, now.Sub(c.baseAt))
		if wait < 0 { // fell behind: start the clock over, no catch-up burst
			c.baseGran, c.baseAt = timeline, now
			return
		}
		if wait == 0 || ctx.Err() != nil {
			return
		}
		d.sleep(min(wait, noSinkPaceStep))
		if stop != nil && stop() {
			return
		}
		now = d.now()
	}
}

// noSinkWait is the pacing decision for a page that is produced granules into
// the current no-sink stretch, elapsed after it started: 0 means discard it now,
// a positive duration means hold it that long, a negative one means the engine
// fell more than noSinkResyncSec behind and the clock should be re-anchored.
func noSinkWait(produced int64, elapsed time.Duration) time.Duration {
	ahead := float64(produced)/float64(vorbisRate) - elapsed.Seconds()
	switch {
	case ahead < -noSinkResyncSec:
		return -1
	case ahead <= noSinkLeadSec:
		return 0
	}
	return time.Duration((ahead - noSinkLeadSec) * float64(time.Second))
}

// finish runs when the engine's output ends: a seam still waiting for its
// proof line is written with what the box shows now.
func (d *oggDrain) finish() {
	d.chain.probe(time.Now(), "engine-exit")
}
