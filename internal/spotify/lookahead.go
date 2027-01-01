// lookahead.go: a song change or a jump made in the Spotify app is heard
// without first playing out the audio already on its way (#2351).
//
// Between the engine and the speaker sits a queue STR does not pace: the
// engine's pending pipe write (up to 16 KiB, go-librespot's passthrough
// output), the kernel pipe (64 KiB) and the drain's own read buffer (the
// bufio.Reader in newOggPageReader, one pipe read of up to 64 KiB). The drain
// reads that queue at the music's pace once the lead cap is reached, so
// whatever the engine wrote last, it reaches the drain only after everything
// in front of it has played out. A skip in the Spotify app therefore reached
// the drain as a track boundary seconds after the engine had loaded the new
// song (field bundle, ST10 2026-12-08 08:48:44: "loaded track" at 44.966, the
// new song's BOS at 51.247, 6.3 s of the old song read at its own pace), and
// only then did the app-skip detector re-point the speaker.
//
// STR's own skips do not have this problem: NoteSkip arms the skip cut before
// the engine moves, and the cut drops the old song's pages unpaced up to the
// new song's BOS. A skip in the Spotify app is only known once the engine says
// so: the "loaded track ... paused: false" line for a load the drain has not
// reached yet, or the "seek" event. From that moment the drain reads ahead
// unpaced and HOLDS what it reads, instead of dropping it, until the queue
// shows what happened:
//
//   - a new song's BOS after a song cut clearly short of its length (the same
//     rule the app-skip detector applies, cutShortOfDuration): the held pages
//     are the old song's unheard rest and are dropped; the BOS then takes the
//     normal path, where the detector re-points the speaker as before;
//   - an audio page that jumped (seekJump): the held pages are from before the
//     jump and are dropped; the jump takes the normal path (noteSeekJump);
//   - anything else (a song that ended by itself, a jump too small to be
//     recognised, a hold that grew past its bounds, a speaker that left, one of
//     STR's own flows starting): the held pages go out in order through the
//     normal path, paced as they would have been.
//
// The held pages never reach the speaker before the verdict, so a wrong guess
// costs nothing but the time it takes to read the queue (milliseconds), and a
// natural song end loses no audio. Dropped pages are taken off the pacing
// timeline, so the new song is paced from where the speaker's audio actually
// stopped, exactly as it would have been after the old pages had been played
// out: no extra lead, no gap.
//
// Not touched: the speaker's own buffer (the lead cap, ~10 s), which the
// re-point at the boundary drops as before, and the engine's single pending
// write, which completes as soon as the drain reads the pipe.

package spotify

import (
	"context"
	"strings"
	"time"
)

// Look-ahead tunables.
const (
	// lookAheadMaxBytes bounds the pages one look-ahead holds. The queue it
	// reads is at most the engine's 16 KiB write, the 64 KiB pipe and one
	// pipe read in the drain's buffer: ~144 KiB, so a boundary or jump that
	// is in the queue is always inside this. Past it the change is not in
	// the queue (or too small to recognise, a jump of under three seconds)
	// and the held pages go out as they are. Kept close to the queue on
	// purpose: what is held when the bound ends the look-ahead is played out
	// at the music's pace before the pipe is read again.
	lookAheadMaxBytes = 192 << 10
	// lookAheadMaxHold bounds the wall time of one look-ahead. Reading the
	// queue takes milliseconds; a jump whose page the engine has not produced
	// yet may take a CDN fetch. Checked per page, so a read that blocks ends
	// it at the next page.
	lookAheadMaxHold = 3 * time.Second
	// lookAheadRequestMaxAge is how long a request waits for the drain to
	// take it up. Older requests describe a queue that has long been read.
	lookAheadRequestMaxAge = 5 * time.Second
)

// lookAheadKind says what the engine announced.
type lookAheadKind int

const (
	lookAheadNone lookAheadKind = iota
	lookAheadLoad               // a song loaded to play (Spotify-app skip or song change)
	lookAheadSeek               // a jump inside the playing song
)

func (k lookAheadKind) String() string {
	switch k {
	case lookAheadLoad:
		return "song-change"
	case lookAheadSeek:
		return "seek"
	}
	return "none"
}

// lookAheadReq is the engine's announcement, guarded by Manager.mu.
type lookAheadReq struct {
	kind lookAheadKind
	at   time.Time
	// trackSeq is the drain's track count when the announcement came: a
	// boundary the drain handed on since then was the announced change itself.
	trackSeq uint64
	// targetGran is a seek's target inside the song (granules).
	targetGran int64
}

// lookAhead is the drain's side of one look-ahead.
type lookAhead struct {
	active     bool
	kind       lookAheadKind
	since      time.Time
	targetGran int64
	// prevGran is the granule of the newest audio page before the next one:
	// the last page the drain handed on, then the last one held.
	prevGran int64
	// maxGran and body are the held audio's highest granule and body bytes,
	// what the track's books would show had the pages gone through.
	maxGran int64
	body    int64
	buf     [][]byte
	bytes   int
}

// requestLookAhead records an announcement for the drain. now is the time the
// engine's line or event arrived.
func (m *Manager) requestLookAhead(kind lookAheadKind, targetGran int64, now time.Time) {
	m.mu.Lock()
	m.lookAheadReq = lookAheadReq{kind: kind, at: now, trackSeq: m.trackSeq, targetGran: targetGran}
	m.mu.Unlock()
}

// noteEngineSeek is the engine's "seek" event: a jump inside the playing song
// to position (ms), from the Spotify app or STR. STR's own jumps come with its
// skip cut armed or with no speaker on the stream, and the drain leaves those
// alone (lookAheadBlockedLocked).
func (m *Manager) noteEngineSeek(position int64) {
	if position < 0 {
		return
	}
	m.requestLookAhead(lookAheadSeek, position*vorbisRate/1000, time.Now())
}

// loadStartsLookAhead decides on a "loaded track"/"loaded episode" line
// whether the drain should read ahead for the boundary: only a load that
// plays (a paused load is a recall's staging, recallstaging.go) and that is
// not the late line of a boundary already handed on (lateOwn).
func loadStartsLookAhead(lc string, lateOwn bool) bool {
	return strings.Contains(lc, "paused: false") && !lateOwn
}

// takeLookAheadLocked hands the pending request to the drain and clears it.
func (m *Manager) takeLookAheadLocked() lookAheadReq {
	r := m.lookAheadReq
	m.lookAheadReq = lookAheadReq{}
	return r
}

// lookAheadBlockedLocked reports whether one of STR's own flows owns the
// stream right now: its skip or recall cut, a recall, STR's pause and resume.
// Those decide about the old audio themselves.
func (m *Manager) lookAheadBlockedLocked(now time.Time) bool {
	return m.sink == nil ||
		now.Before(m.skipCutUntil) ||
		m.recallOwnsStreamLocked(now) ||
		now.Before(m.pausedSkipUntil) ||
		m.resumeGate != nil ||
		now.Before(m.pauseHoldUntil)
}

// lookAheadPage is the drain's look-ahead step for one page, after STR's own
// gates and before the normal path. It reports whether it took the page.
func (d *oggDrain) lookAheadPage(ctx context.Context, page []byte) bool {
	m := d.m
	now := d.now()
	if !d.ahead.active {
		m.mu.Lock()
		req := m.takeLookAheadLocked()
		blocked := m.lookAheadBlockedLocked(now)
		seq := m.trackSeq
		durMs := m.streamTrackDurMs
		m.mu.Unlock()
		if !d.lookAheadMayStart(req, blocked, seq, durMs, now) {
			return false
		}
		d.ahead = lookAhead{active: true, kind: req.kind, since: now,
			targetGran: req.targetGran, prevGran: d.lastGran}
	}
	bos := page[5]&0x02 != 0
	gran := pageGranule(page)
	switch {
	case bos:
		d.lookAheadAtBoundary(ctx)
		return false
	case gran > 0 && d.ahead.prevGran > 0 && seekJump(d.ahead.prevGran, gran):
		d.dropLookAhead("seek", gran)
		return false
	}
	d.ahead.buf = append(d.ahead.buf, page)
	d.ahead.bytes += len(page)
	d.ahead.body += int64(len(page) - 27 - int(page[26]))
	if gran > 0 {
		d.ahead.prevGran = gran
		d.ahead.maxGran = max(d.ahead.maxGran, gran)
	}
	switch {
	case d.ahead.bytes >= lookAheadMaxBytes:
		d.endLookAhead(ctx, "the held audio reached its bound without a new song or a jump")
	case now.Sub(d.ahead.since) > lookAheadMaxHold:
		d.endLookAhead(ctx, "no new song or jump arrived in time")
	}
	return true
}

// lookAheadMayStart decides whether a request starts a look-ahead on the page
// at hand: a fresh announcement, nothing of STR's own in charge, a speaker on
// the stream, and the drain inside the song the announcement is about. For a
// song change the drain must also still be well inside a song of known length
// it has played for a while: anything else ends in the normal path anyway.
func (d *oggDrain) lookAheadMayStart(req lookAheadReq, blocked bool, seq uint64, durMs int64, now time.Time) bool {
	if req.kind == lookAheadNone || blocked || req.trackSeq != seq ||
		now.Sub(req.at) > lookAheadRequestMaxAge || d.capturing || d.lastGran <= 0 {
		return false
	}
	if req.kind == lookAheadLoad {
		if durMs <= 0 || d.maxGran < minAppSkipPlayedSec*vorbisRate {
			return false
		}
		// The drain is within the last seconds of the song: what is queued
		// is its natural end.
		if !cutShortOfDuration(d.maxGran, d.trackBody, durMs) {
			return false
		}
	}
	return true
}

// lookAheadAtBoundary decides at the new song's BOS: a song cut short is a
// skip, and its held rest is dropped; a song that ran to its end goes out.
func (d *oggDrain) lookAheadAtBoundary(ctx context.Context) {
	m := d.m
	m.mu.Lock()
	durMs := m.streamTrackDurMs
	m.mu.Unlock()
	played := max(d.maxGran, d.ahead.maxGran)
	if played >= minAppSkipPlayedSec*vorbisRate && cutShortOfDuration(played, d.trackBody+d.ahead.body, durMs) {
		d.dropLookAhead("song-change", 0)
		return
	}
	d.endLookAhead(ctx, "the song ran to its end")
}

// dropLookAhead throws the held pages away: they are the audio before a skip
// or a jump, which the room was never going to hear. The track's books take
// them as produced (the app-skip detector and the seek rebase read them), the
// pacing timeline does not: the next page is paced from where the speaker's
// audio stopped. Nothing of them was delivered, so the delivered timeline is
// untouched.
func (d *oggDrain) dropLookAhead(why string, jumpGran int64) {
	a := d.ahead
	d.ahead = lookAhead{}
	if len(a.buf) == 0 {
		return // the change was the first thing in the queue: nothing to drop
	}
	dropped := int64(0)
	if a.maxGran > d.maxGran {
		dropped = a.maxGran - d.maxGran
		d.granOffset -= dropped
		d.maxGran = a.maxGran
	}
	d.trackBody += a.body
	if a.prevGran > 0 {
		d.lastGran = a.prevGran
	}
	args := []any{"kind", a.kind.String(), "at", why, "droppedKB", a.bytes / 1024,
		"droppedSec", float64(dropped) / vorbisRate, "pages", len(a.buf),
		"heldMs", d.now().Sub(a.since).Milliseconds()}
	if jumpGran > 0 {
		// Where the jump landed against where it was asked to: the engine
		// places it on a page, within a second of the target.
		args = append(args, "toSec", float64(jumpGran)/vorbisRate, "targetSec", float64(a.targetGran)/vorbisRate)
	}
	d.m.logger.Info("spotify: dropped the audio still queued from before the change in the Spotify app, so the change is heard at once", args...)
}

// endLookAhead ends a look-ahead without a verdict for dropping: the held
// pages go out in order through the normal path, paced as before.
func (d *oggDrain) endLookAhead(ctx context.Context, why string) {
	a := d.ahead
	d.ahead = lookAhead{}
	if len(a.buf) == 0 {
		return
	}
	d.m.logger.Debug("spotify: read ahead after an engine change, handing the held audio on unchanged",
		"kind", a.kind.String(), "why", why, "heldKB", a.bytes/1024, "pages", len(a.buf))
	for _, p := range a.buf {
		d.pageNow(ctx, p)
	}
}
