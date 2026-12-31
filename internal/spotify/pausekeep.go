// pausekeep.go: a pause from STR keeps the song's place, and the resume picks
// up where the room stopped hearing it.
//
// Field case (Portable, 2026-12-04): a Spotify preset playing through STR's
// engine, paused in the app at about 27 s into the song, resumed in the app
// a quarter of a minute later. The room heard the song again at about 66 s.
// Every pause and resume cost some 40 s of the song, from three sources:
//
//   - The speaker's buffer. STR keeps audio in flight to the speaker on
//     purpose (the lead cap, boxlag.go: 12 to 13 s measured on that box). A
//     UPnP pause makes the speaker let go of the stream, and what it had
//     buffered is gone. The engine had produced it, so it does not produce it
//     again: the resume starts after it.
//   - The engine's pause never landed ("context deadline exceeded"). The
//     drain paused the engine from inside its own loop, while the engine's
//     passthrough output held the lock that pause needs and waited for
//     somebody to read the pipe. Nobody did until the deadline ran out, and
//     the engine went on producing for nobody (drain.go now pauses in the
//     background).
//   - The resume. The speaker's plain Play reopened the paused stream under
//     its stale url id and dropped it twice (play_stale_url, 0 KB delivered,
//     about 10 s), while the attach had already resumed the engine, which
//     played on to nobody until an auto-switch finally pushed the stream
//     afresh.
//
// So a pause from STR (handlePause in webui) now goes engine first, speaker
// second, and remembers where the room is in the song:
//
//  1. PauseForUser reads the song from the engine, takes the position the
//     room hears from the drain (the song position of the last page handed to
//     the box, less the audio in flight, heardLag), and pauses the engine
//     while the speaker is still attached, so the drain is reading and the
//     pause can land. Two attempts with a deadline the engine can meet. A
//     pause that still does not land holds the drain (waitOutPauseHold): it
//     stops reading the pipe once the speaker has let go, so the engine
//     cannot run on more than the pipe holds.
//  2. SpeakerPaused stamps when the speaker took the pause: it played its
//     buffer until then.
//  3. ResumeForUser (handleResume) seeks the engine back to that place (less
//     a second and a half, re-hearing a moment beats missing one), resumes
//     it, and collects its first audio in the resume gate until the speaker
//     is attached again. handleResume then points the speaker at the stream
//     with a fresh SetAVTransportURI, so it gets a current url id and audio
//     waiting for it, instead of reopening the paused stream.
//
// A pause from the Spotify app or from the speaker's own keys is not this
// path: the Spotify-app pause keeps its own hook (connectPauseStands), and
// the resume falls back to the plain Play when no pause from STR is on record.
package spotify

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"time"
)

// pauseKeepTiming holds the deadlines of the pause and the resume. The tests
// shrink them through Manager.pauseKeepTimes.
type pauseKeepTiming struct {
	// status bounds one /status read.
	status time.Duration
	// pause bounds one /player/pause attempt. The engine answers once the
	// drain has read the pipe write in flight, well under a second while the
	// speaker is attached; four seconds leaves room for a slow box.
	pause time.Duration
	// command bounds one seek or resume attempt.
	command time.Duration
	// firstAudio is how long a resume waits for the engine's first audio
	// before the speaker is pointed at the stream anyway.
	firstAudio time.Duration
	// gate is how long the resume gate waits for the speaker to attach.
	gate time.Duration
	// hold is the longest a pause the engine did not take holds the pipe.
	// Short on purpose. While the drain holds the pipe, the engine's output
	// sits in a pipe write with the lock its Pause needs, so the engine's
	// command loop stops at the next pause or seek, and with it everything
	// the Spotify app or STR asks of the engine (/status included). Once the
	// hold ends the drain reads again and a queued pause lands within one
	// write, or the drain's own pause for want of a speaker does; the
	// resume's seek takes the song back to its place either way. A longer
	// hold would buy nothing but a longer stall.
	hold time.Duration
}

var productionPauseKeepTiming = pauseKeepTiming{
	status:     2 * time.Second,
	pause:      4 * time.Second,
	command:    4 * time.Second,
	firstAudio: 3 * time.Second,
	gate:       12 * time.Second,
	hold:       30 * time.Second,
}

func (m *Manager) pauseKeepTiming() pauseKeepTiming {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.pauseKeepTimes != nil {
		return *m.pauseKeepTimes
	}
	return productionPauseKeepTiming
}

const (
	// resumeRewind is how far before the measured place the song continues.
	// The measurement errs ahead of the room by the speaker's start-up delay
	// (boxlag.go), and hearing a second twice is better than missing it.
	resumeRewind = 1500 * time.Millisecond
	// pauseMarkMaxAge bounds how old a pause may be and still be resumed in
	// place, the same bound the app's own pause note has.
	pauseMarkMaxAge = 12 * time.Hour
	// resumeGateMaxBytes is the most audio the resume gate collects before it
	// stops reading and lets the engine wait: several seconds at any bitrate,
	// all of it delivered to the speaker once it attaches.
	resumeGateMaxBytes = 192 << 10
	// resumeSeekTolerance is how close to the target a page must be to count
	// as the engine's jump (the fork lands within 750 ms).
	resumeSeekTolerance = 3 * vorbisRate
	// resumeMovedTolerance is how far the engine's position may differ from
	// where the pause left it before the resume takes it as moved on purpose
	// during the pause (Back, a seek in the Spotify app) and does not seek.
	resumeMovedTolerance = 2 * time.Second
	// pauseHoldStep and resumeGateStep are the waits of the two loops that
	// hold the drain. Short, so an attaching speaker is served at once.
	pauseHoldStep  = 100 * time.Millisecond
	resumeGateStep = 25 * time.Millisecond
	// noSpeakerPauseTimeout bounds the drain's background pause.
	noSpeakerPauseTimeout = 5 * time.Second
)

// pauseMark is where the room was in the song when STR paused it.
type pauseMark struct {
	// at is when the mark was taken, right before the engine was paused.
	at time.Time
	// uri is the engine's song then ("" when /status did not answer).
	uri string
	// heard is the song position the room heard at `at`: delivered less lag.
	heard     time.Duration
	delivered time.Duration
	lag       time.Duration
	lagSource string
	// trackSeq is the drain's track counter of the delivered position.
	trackSeq uint64
	// releasedAt is when the speaker took the pause; it played its buffer
	// until then. limit caps the heard position at what the speaker had been
	// handed of this song by then (0: no cap known).
	releasedAt time.Time
	limit      time.Duration
	// engineTook says whether the engine's pause landed.
	engineTook bool
	// enginePos is the engine's position in the song right after its pause
	// landed, negative when unknown. A resume that finds the engine somewhere
	// else was moved during the pause and must not be sent back.
	enginePos time.Duration
}

func (p pauseMark) valid() bool { return !p.at.IsZero() }

// target is where the song should continue: the place the room stopped
// hearing it, less resumeRewind.
func (p pauseMark) target() time.Duration {
	h := p.heard
	if p.releasedAt.After(p.at) {
		h += p.releasedAt.Sub(p.at)
	}
	if p.limit > 0 && h > p.limit {
		h = p.limit
	}
	return max(0, h-resumeRewind)
}

// resumeGate collects the engine's audio after STR's resume until the speaker
// is attached again (resumeGatePage). Fields guarded by Manager.mu.
type resumeGate struct {
	until time.Time
	// seekGran is the granule the resume seeks to (0: no seek). Until a page
	// near it arrives, the pages are what the pipe still held from before the
	// jump and are dropped.
	seekGran int64
	seekSeen bool
	// heardFrom is the song position the speaker starts at after the seek,
	// for the song's heard clock (trackheard.go); negative when unknown.
	heardFrom time.Duration
	// audioAt is when the first audio page was collected.
	audioAt time.Time
}

func granDuration(gran int64) time.Duration {
	return time.Duration(float64(gran) / vorbisRate * float64(time.Second))
}

func durationGran(d time.Duration) int64 {
	return int64(d.Seconds() * vorbisRate)
}

func pageGranule(page []byte) int64 {
	return int64(binary.LittleEndian.Uint64(page[6:14]))
}

// engineStatusTrack reads the engine's song and its position from /status.
// pos is negative when the engine named no position.
func (m *Manager) engineStatusTrack(ctx context.Context, timeout time.Duration) (uri string, pos time.Duration, ok bool) {
	sctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	b, err := m.apiGet(sctx, "/status")
	if err != nil {
		return "", 0, false
	}
	var st struct {
		Track *struct {
			URI      string `json:"uri"`
			Position *int64 `json:"position"`
		} `json:"track"`
	}
	if json.Unmarshal(b, &st) != nil || st.Track == nil || st.Track.URI == "" {
		return "", 0, false
	}
	pos = -1
	if st.Track.Position != nil {
		pos = time.Duration(*st.Track.Position) * time.Millisecond
	}
	return st.Track.URI, pos, true
}

// PauseForUser is STR's own Pause while its Spotify stream plays. It is called
// BEFORE the speaker is paused and returns once the engine has been paused
// (or both attempts failed). See the file comment.
func (m *Manager) PauseForUser(ctx context.Context) {
	if m == nil {
		return
	}
	ctx = context.WithoutCancel(ctx)
	tm := m.pauseKeepTiming()
	now := time.Now()
	mark := pauseMark{at: now, enginePos: -1}
	// Before anything is asked of the engine: it may answer only while the
	// drain reads, and the stop ends a wait of the drain (skipstart.go).
	running, hasEngine := m.armUserStop(now)
	if m.client != nil {
		mark.uri, _, _ = m.engineStatusTrack(ctx, tm.status)
	}
	m.mu.Lock()
	mark.delivered = granDuration(m.deliveredTrackGran)
	mark.trackSeq = m.deliveredTrackSeq
	m.mu.Unlock()
	mark.lag, mark.lagSource = m.heardLag()
	mark.heard = max(0, mark.delivered-mark.lag)

	var err error
	if running && hasEngine {
		for attempt := 1; attempt <= 2; attempt++ {
			pctx, cancel := context.WithTimeout(ctx, tm.pause)
			err = m.Pause(pctx)
			cancel()
			if err == nil {
				break
			}
			m.logger.Info("spotify: the engine did not answer the pause in time", "attempt", attempt, "err", err)
		}
		mark.engineTook = err == nil
		if mark.engineTook {
			m.notePausedSinceStop(now)
			// Where the engine stands now, so the resume can tell whether
			// anything moved it during the pause.
			if uri, pos, ok := m.engineStatusTrack(ctx, tm.status); ok && uri == mark.uri {
				mark.enginePos = pos
			}
		}
	}
	m.mu.Lock()
	m.pauseMark = mark
	hold := running && hasEngine && !mark.engineTook
	if hold {
		m.pauseHoldUntil = now.Add(tm.hold)
	}
	m.mu.Unlock()
	if hold {
		m.logger.Warn("spotify: the engine did not take the pause, holding its stream until the speaker plays again so the song cannot run on unheard",
			"err", err)
	}
	m.logger.Info("spotify: paused the engine before the speaker, the song keeps its place",
		"heardSec", round2(mark.heard.Seconds()), "deliveredSec", round2(mark.delivered.Seconds()),
		"lagSec", round2(mark.lag.Seconds()), "lagSource", mark.lagSource,
		"engineTookPause", mark.engineTook, "songKnown", mark.uri != "")
}

// SpeakerPaused records that the speaker took STR's pause at `at`. Until then
// it played on from its buffer, so the room heard that much more.
func (m *Manager) SpeakerPaused(at time.Time) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.pauseMark.valid() || !m.pauseMark.releasedAt.IsZero() {
		return
	}
	m.pauseMark.releasedAt = at
	if m.deliveredTrackSeq == m.pauseMark.trackSeq {
		m.pauseMark.limit = granDuration(m.deliveredTrackGran)
	}
}

// ResumeForUser is STR's own resume of a Spotify stream it paused. It puts the
// engine back where the room stopped hearing the song, resumes it and waits
// for its first audio, so the caller can point the speaker at the stream
// afresh. handled is false when no pause from STR is on record (or there is no
// engine): the caller then resumes the old way.
func (m *Manager) ResumeForUser(ctx context.Context) (handled bool) {
	if m == nil {
		return false
	}
	ctx = context.WithoutCancel(ctx)
	tm := m.pauseKeepTiming()
	now := time.Now()
	m.mu.Lock()
	mark := m.pauseMark
	held := now.Before(m.pauseHoldUntil)
	if !mark.valid() || now.Sub(mark.at) > pauseMarkMaxAge || m.client == nil {
		m.mu.Unlock()
		return false
	}
	// A real new play intent: the latch, the mark and the hold go.
	m.clearUserStopLocked()
	// The engine plays before the speaker is attached: keep the drain from
	// pausing it for want of a speaker, and keep the auto-switch from pointing
	// the speaker at the stream a second time while the caller does.
	if t := now.Add(tm.gate); t.After(m.engineHotUntil) {
		m.engineHotUntil = t
	}
	if t := now.Add(tm.gate); t.After(m.suppressActivateUntil) {
		m.suppressActivateUntil = t
	}
	m.mu.Unlock()

	if held {
		// The pause the engine did not take may still be queued behind the
		// pipe write the hold kept waiting. The drain reads again now (paced,
		// no gate yet that could fill up and stop it), so one more pause
		// lands, and the engine handles its commands in order: the resume
		// below cannot be overtaken by the old one.
		pctx, cancel := context.WithTimeout(ctx, tm.pause)
		_ = m.Pause(pctx)
		cancel()
	}
	target := mark.target()
	// The seek is decided before the gate opens, so the gate knows from its
	// first page whether what the pipe still holds is audio from before the
	// jump (dropped) or the song going on (kept).
	plan := m.planResumeSeek(ctx, mark, target, tm)
	seek := plan == resumeSeekBack
	gate := &resumeGate{until: time.Now().Add(tm.gate), heardFrom: -1}
	if seek {
		gate.seekGran, gate.heardFrom = max(1, durationGran(target)), target
	}
	m.mu.Lock()
	m.resumeGate = gate
	m.mu.Unlock()
	seeked := seek && m.sendResumeSeek(ctx, target, gate, tm)
	var err error
	for attempt := 1; attempt <= 2; attempt++ {
		rctx, cancel := context.WithTimeout(ctx, tm.command)
		// Quiet: a stamped resume would swallow a real pause pressed in the
		// Spotify app right after it (see apiPostQuiet).
		err = m.apiPostQuiet(rctx, "/player/resume", "")
		cancel()
		if err == nil {
			break
		}
		m.logger.Info("spotify: the engine did not answer the resume in time", "attempt", attempt, "err", err)
	}
	audio := m.waitResumeAudio(ctx, gate, tm.firstAudio)
	attrs := []any{"seeked", seeked, "pausedForSec", round2(now.Sub(mark.at).Seconds()),
		"engineTookPause", mark.engineTook, "resumeErr", err != nil, "audioReady", audio}
	switch plan {
	case resumeOtherSong:
		// A skip during the pause (pauseskip.go): the place on record belongs
		// to the song skipped away from and says nothing about this one.
		m.logger.Info("spotify: the resume starts the song the engine moved to during the pause, not the paused one where the room stopped", attrs...)
	case resumeMoved:
		m.logger.Info("spotify: resumed where the song was moved to during the pause", attrs...)
	case resumeUnknown:
		m.logger.Info("spotify: resumed where the engine stands, its song unknown", attrs...)
	default:
		m.logger.Info("spotify: resumed where the room stopped hearing the song",
			append([]any{"targetSec", round2(target.Seconds())}, attrs...)...)
	}
	return true
}

// resumePlan is what planResumeSeek found the engine on, and with it what the
// resume does and how its log line reads.
type resumePlan int

const (
	// resumeInPlace: the paused song, standing where the room stopped (or
	// before it). No seek.
	resumeInPlace resumePlan = iota
	// resumeSeekBack: the paused song, past where the room stopped. The resume
	// sends it back there.
	resumeSeekBack
	// resumeOtherSong: another song than the one paused, a skip during the
	// pause. No seek; the song plays from its start (pauseskip.go).
	resumeOtherSong
	// resumeMoved: the paused song, moved during the pause (Back, the Spotify
	// app). No seek; it plays from where it was moved to.
	resumeMoved
	// resumeUnknown: the engine's song could not be read. No seek.
	resumeUnknown
)

// planResumeSeek says whether the resume sends the engine back to target
// (resumeSeekBack): only when it still has the paused song, nothing moved it
// during the pause, and it stands past the target. The seek only ever goes
// back. Every other plan resumes the engine where it stands.
func (m *Manager) planResumeSeek(ctx context.Context, mark pauseMark, target time.Duration, tm pauseKeepTiming) resumePlan {
	uri, pos, ok := m.engineStatusTrack(ctx, tm.status)
	switch {
	case !ok || mark.uri == "":
		m.logger.Info("spotify: resume without a seek, the engine's song is unknown")
		return resumeUnknown
	case uri != mark.uri:
		m.logger.Info("spotify: resume without a seek, the engine is on another song than the one paused")
		return resumeOtherSong
	case pos >= 0 && mark.enginePos >= 0 && (pos-mark.enginePos > resumeMovedTolerance || mark.enginePos-pos > resumeMovedTolerance):
		// Back restarted the song, or the Spotify app moved it, while it was
		// paused: that is where the listener wants it now.
		m.logger.Info("spotify: resume without a seek, the song was moved during the pause",
			"pausedAtSec", round2(mark.enginePos.Seconds()), "nowSec", round2(pos.Seconds()))
		return resumeMoved
	case pos >= 0 && target >= pos-500*time.Millisecond:
		// The engine stands where the room stopped (no audio was in flight),
		// or before it: a jump forward is never what a resume wants.
		return resumeInPlace
	}
	return resumeSeekBack
}

// sendResumeSeek sends the engine to target. On a refusal the gate forgets
// the jump it was told to wait for.
func (m *Manager) sendResumeSeek(ctx context.Context, target time.Duration, gate *resumeGate, tm pauseKeepTiming) bool {
	sctx, cancel := context.WithTimeout(ctx, tm.command)
	defer cancel()
	if err := m.apiPostQuiet(sctx, "/player/seek", fmt.Sprintf(`{"position":%d}`, target.Milliseconds())); err != nil {
		m.mu.Lock()
		gate.seekGran, gate.heardFrom = 0, -1
		m.mu.Unlock()
		m.logger.Warn("spotify: the engine refused the seek back to where the room stopped, resuming where it stands", "err", err)
		return false
	}
	return true
}

// waitResumeAudio waits until the resume gate has collected audio, the speaker
// attached on its own, or the wait ran out. Bounded and short, not a poll that
// outlives the resume.
func (m *Manager) waitResumeAudio(ctx context.Context, gate *resumeGate, wait time.Duration) bool {
	deadline := time.Now().Add(wait)
	for {
		m.mu.Lock()
		ready := !gate.audioAt.IsZero() || m.sink != nil || m.resumeGate != gate
		m.mu.Unlock()
		if ready {
			return true
		}
		if !time.Now().Before(deadline) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(resumeGateStep):
		}
	}
}

// waitOutPauseHold keeps the drain from reading the pipe while a pause the
// engine did not take leaves no speaker on the stream: the engine then blocks
// on its write instead of running on through the song. Released by a speaker
// attaching, by a resume or any other new play (clearUserStopLocked), or by
// the hold's time bound.
func (d *oggDrain) waitOutPauseHold(ctx context.Context) {
	m := d.m
	held := false
	for ctx.Err() == nil {
		m.mu.Lock()
		hold := m.sink == nil && time.Now().Before(m.pauseHoldUntil)
		m.mu.Unlock()
		if !hold {
			break
		}
		if !held {
			held = true
			m.logger.Info("spotify: holding the engine's stream while the speaker is paused, the engine did not take the pause")
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(pauseHoldStep):
		}
	}
	if !held {
		return
	}
	m.mu.Lock()
	expired := !m.pauseHoldUntil.IsZero() && m.sink == nil
	m.mu.Unlock()
	if expired {
		// The pause that did not land is likely still queued and lands now that
		// the pipe moves. Its "paused" event is STR's, not the listener's in the
		// Spotify app.
		m.noteOwnPlayerCmd("/player/pause")
	}
	m.logger.Info("spotify: released the engine's stream", "timedOut", expired)
}

// resumeGatePage collects a page while STR's resume waits for the speaker to
// attach. It reports whether it took the page; false means the gate is not
// (or no longer) in force and the page takes the normal path.
func (d *oggDrain) resumeGatePage(ctx context.Context, page []byte) bool {
	m := d.m
	m.mu.Lock()
	g := m.resumeGate
	attached := m.sink != nil
	m.mu.Unlock()
	if g == nil {
		return false
	}
	d.start = skipStart{} // the resume goes on where the room was, not at the song's start
	if attached || !time.Now().Before(g.until) || ctx.Err() != nil {
		d.endResumeGate(ctx, g, attached)
		return false
	}
	gran := pageGranule(page)
	bos := page[5]&0x02 != 0
	m.mu.Lock()
	if g.seekGran > 0 && !g.seekSeen {
		near := gran > 0 && max(gran-g.seekGran, g.seekGran-gran) <= resumeSeekTolerance
		if !bos && !near {
			// Audio from before the jump, still in the pipe: the room heard it
			// or hears it again after the seek.
			m.mu.Unlock()
			return true
		}
		g.seekSeen = true
		d.gateBuf, d.gateBytes = nil, 0
		// What was collected before is gone, so is its "audio is ready".
		g.audioAt = time.Time{}
	}
	if gran > 0 && g.audioAt.IsZero() {
		g.audioAt = time.Now()
	}
	m.mu.Unlock()
	d.gateBuf = append(d.gateBuf, page)
	d.gateBytes += len(page)
	if d.gateBytes >= resumeGateMaxBytes {
		d.waitResumeGate(ctx, g)
	}
	return true
}

// waitResumeGate stops reading once the gate is full, so the engine waits for
// the speaker rather than running ahead of it, and hands the collected audio
// on as soon as the speaker attaches.
func (d *oggDrain) waitResumeGate(ctx context.Context, g *resumeGate) {
	m := d.m
	for ctx.Err() == nil {
		m.mu.Lock()
		attached := m.sink != nil
		over := !time.Now().Before(g.until) || m.resumeGate != g
		m.mu.Unlock()
		if attached || over {
			d.endResumeGate(ctx, g, attached)
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(resumeGateStep):
		}
	}
}

// endResumeGate closes the gate. With a speaker attached the collected pages
// go to it first, in order, through the normal path; without one they are
// dropped and the drain pauses the engine as it would for any missing speaker.
func (d *oggDrain) endResumeGate(ctx context.Context, g *resumeGate, attached bool) {
	m := d.m
	m.mu.Lock()
	if m.resumeGate == g {
		m.resumeGate = nil
	}
	heardFrom := g.heardFrom
	seekSeen := g.seekGran > 0 && g.seekSeen
	m.mu.Unlock()
	buf, n := d.gateBuf, d.gateBytes
	d.gateBuf, d.gateBytes = nil, 0
	if !attached {
		d.paused = false
		if n > 0 {
			m.logger.Info("spotify: no speaker took the stream after the resume, dropped the audio collected for it",
				"droppedKB", n/1024)
		}
		return
	}
	// The jump the resume made happened while no speaker was attached. Taken
	// through pageNow as it is, it would read as a seek inside the attachment
	// and re-point the speaker that has just attached; so the clocks are
	// rebased here, the way a jump without a speaker is.
	rebased, sawBOS := false, false
	for _, p := range buf {
		if p[5]&0x02 != 0 {
			sawBOS = true
		}
		if !rebased && !sawBOS {
			if gran := pageGranule(p); gran > 0 {
				rebased = true
				if d.lastGran > 0 && seekJump(d.lastGran, gran) {
					d.rebaseAt(gran)
					d.lastGran = gran
				}
			}
		}
		d.pageNow(ctx, p)
	}
	if seekSeen && heardFrom >= 0 && !sawBOS {
		// The song's heard clock follows the seek: the speaker starts the song
		// at heardFrom now, not where the clock ran on to through the pause.
		m.mu.Lock()
		m.trackHeardAt = time.Now().Add(-heardFrom)
		m.trackHeardLag = 0
		m.mu.Unlock()
	}
	m.logger.Info("spotify: the speaker is back on the stream, handed it the audio collected since the resume",
		"pages", len(buf), "collectedKB", n/1024)
}

// pauseForNoSpeaker is the drain's pause for want of a speaker, sent in the
// background so the drain goes on reading the pipe the engine's pause waits
// on. A speaker that attached while it was on its way gets the engine back,
// exactly as ServeOgg's attach-resume would have given it.
func (m *Manager) pauseForNoSpeaker(ctx context.Context) {
	sent := time.Now()
	pctx, cancel := context.WithTimeout(ctx, noSpeakerPauseTimeout)
	err := m.Pause(pctx)
	cancel()
	if err != nil {
		m.logger.Debug("spotify: the engine did not take the pause for want of a speaker", "err", err)
		return
	}
	m.mu.Lock()
	back := m.sink != nil && m.lastAttachAt.After(sent)
	m.mu.Unlock()
	if !back || m.connectPauseStands() || m.recalling() {
		return
	}
	rctx, rcancel := context.WithTimeout(ctx, 4*time.Second)
	defer rcancel()
	_ = m.apiPostQuiet(rctx, "/player/resume", "")
	m.logger.Info("spotify: a speaker attached while the engine was being paused for want of one, resumed it")
}
