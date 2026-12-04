// pauseskip.go: a skip while STR's pause stands keeps the pause, and the
// resume plays the song skipped to from its beginning.
//
// Field case (Portable, 2026-12-04): a Spotify preset paused from STR, Next
// pressed in the app six seconds later. The room heard the next song about
// 70 s in. In order:
//
//   - The engine's Next plays the song it moves to; go-librespot's skip
//     starts playback whatever the state before (advanceNext, "loaded track
//     ... paused: false"). Its "playing" event passed the stop latch, because
//     the pause had landed, and was taken for somebody starting Spotify from
//     the app: the auto-switch pointed the paused speaker at the stream, and
//     the place STR's pause kept was dropped.
//   - The skip had armed the cut (ogg.go NoteSkip), which is consumed at the
//     new song's boundary, but only while a speaker was on the stream. The
//     boundary passed with none, the cut stayed armed, and once the speaker
//     attached the drain threw every page of the new song away (attach with
//     0 KB in 7.6 s, ERROR_NO_DECODED_DATA) while the engine, no longer
//     paced, raced through it.
//   - The skip recovery then recalled the slot, which kept the engine's song
//     where it had raced to.
//
// Now:
//
//   - The cut ends at the boundary it waits for, speaker or not, and with no
//     speaker on the stream never throws away more than cutRaceMaxSec
//     unpaced (drain.go). With a speaker it races unbounded, as it must for
//     an ordinary skip.
//   - A skip while STR's pause stands (NoteSkip, pausedSkipUntil) keeps the
//     pause: the "playing" of the song skipped to is the skip's own echo, so
//     it neither switches the speaker over nor lifts the latch and the place
//     on record (engineStartAllowed); the speaker stays paused.
//   - The drain keeps the new song's first pages (pausedSkipPage) and pauses
//     the engine on them, holding them to the music's pace so the pause lands
//     within a second or so of the song.
//   - The resume finds the engine on another song than the one paused, so it
//     does not seek (planResumeSeek); the kept pages go into the resume gate
//     first and the engine's resumed audio follows them, so the speaker's
//     fresh attach starts the new song at its first page.
//   - The skip recovery stands down while the pause stands (PauseStands, see
//     webui spotifyRecoverAfterSkip): a paused speaker is not a failed skip.
package spotify

import (
	"context"
	"time"
)

// pauseStandsLocked reports whether STR's own pause of its Spotify stream is
// on record (pausekeep.go). mu held.
func (m *Manager) pauseStandsLocked(now time.Time) bool {
	return m.pauseMark.valid() && now.Sub(m.pauseMark.at) <= pauseMarkMaxAge
}

// PauseStands reports whether STR's own pause of its Spotify stream stands:
// the speaker is paused on purpose, and the next resume is ResumeForUser's.
func (m *Manager) PauseStands() bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.pauseStandsLocked(time.Now())
}

// pausedSkipEchoLocked reports whether the engine starting to play now is the
// echo of a skip made while STR's pause stands. mu held.
func (m *Manager) pausedSkipEchoLocked(now time.Time) bool {
	return now.Before(m.pausedSkipUntil) && m.pauseStandsLocked(now)
}

// pausedSkipPage keeps the first pages of the song a skip moved to while
// STR's pause stands, until the resume or a speaker takes them. It reports
// whether it took the page; false means the page goes on along the normal
// path (after anything kept went ahead of it).
//
// The kept pages have not been through pageNow: their BOS, headers and clocks
// are taken in order once they go on. That is why a keep that ends without a
// speaker still sends them through pageNow (released, then discarded at the
// music's pace like any page without a speaker): skipping that would leave
// the old song's header set in place for the new song's audio.
func (d *oggDrain) pausedSkipPage(ctx context.Context, page []byte) bool {
	m := d.m
	bos := page[5]&0x02 != 0
	now := time.Now()
	m.mu.Lock()
	armed := m.pausedSkipEchoLocked(now)
	stands := m.pauseStandsLocked(now) || now.Before(m.engineHotUntil)
	attached := m.sink != nil
	gate := m.resumeGate != nil
	starts := bos && armed && !attached && !gate
	repause := false
	if len(d.keepBuf) > 0 || starts {
		// The keep pauses the engine itself; the drain's own repause for the
		// skip's "playing" is this one.
		repause, m.drainRepause = m.drainRepause, false
	}
	m.mu.Unlock()

	if len(d.keepBuf) == 0 {
		if !starts {
			return false
		}
		d.startKeep(ctx, page)
		return true
	}
	switch {
	case bos && armed && !attached && !gate:
		// Skipped again during the pause: the song before was never heard,
		// and the one now starting is what the resume plays.
		d.dropKept()
		d.startKeep(ctx, page)
		return true
	case bos:
		// Another song starts before the kept start went on: a preset recall,
		// a play from the Spotify app, or the engine starting the kept song
		// afresh. What is kept was never heard and is not what plays now, and
		// this BOS brings its own headers, so the kept pages go. Released
		// instead, they reached a speaker pointed at the stream for a preset
		// ahead of the preset's own song, and their BOS used up the recall's
		// cut. keptOwnBoundary stays: this BOS takes the kept one's place.
		d.m.logger.Info("spotify: another song starts before the one skipped to during the pause went on, dropped its kept start",
			"keptKB", d.keepBytes/1024, "pages", len(d.keepBuf))
		d.dropKept()
		return false
	case attached:
		d.releaseKept(ctx, "the speaker took the stream")
		return false
	case gate:
		d.handKeptToResume(ctx)
		return false
	case !stands:
		d.releaseKept(ctx, "the pause is over")
		return false
	}
	d.keepBuf = append(d.keepBuf, page)
	d.keepBytes += len(page)
	if repause {
		// The engine plays again (its pause landed before the skip's own
		// "playing"): once more.
		go m.pauseForNoSpeaker(ctx)
	}
	if d.keepBytes >= resumeGateMaxBytes {
		// The engine's pause never landed. What is kept goes on as the song
		// playing to nobody, and the drain pauses it the usual way.
		d.paused = false
		d.releaseKept(ctx, "kept the most it may")
		return true
	}
	if gran := pageGranule(page); gran > 0 {
		d.keepClock.hold(ctx, d, gran, func() bool {
			m.mu.Lock()
			defer m.mu.Unlock()
			return m.sink != nil || m.resumeGate != nil
		})
	}
	return true
}

// startKeep begins keeping at the new song's BOS and pauses the engine on it.
// The BOS is the boundary the skip's cut waits for, so the cut ends here, and
// the kept BOS counts as the skip's boundary when it goes on.
func (d *oggDrain) startKeep(ctx context.Context, bos []byte) {
	m := d.m
	m.clearSkipCut()
	m.noteSkipBoundaryWithoutSpeaker()
	d.keptOwnBoundary = true
	d.keepBuf, d.keepBytes = [][]byte{bos}, len(bos)
	d.keepClock = musicClock{}
	// The engine writes this song only because a skip moves on playing: it
	// is paused on it, the way the drain pauses for want of a speaker.
	d.paused = true
	go m.pauseForNoSpeaker(ctx)
	m.logger.Info("spotify: skipped while paused, keeping the speaker paused and the new song's start for the resume")
}

// releaseKept sends the kept pages on through the normal path, in order.
func (d *oggDrain) releaseKept(ctx context.Context, why string) {
	buf, n := d.keepBuf, d.keepBytes
	d.keepBuf, d.keepBytes = nil, 0
	d.m.logger.Info("spotify: the song skipped to during the pause goes on from its start",
		"keptKB", n/1024, "pages", len(buf), "why", why)
	for _, p := range buf {
		d.pageNow(ctx, p)
	}
}

// handKeptToResume puts the kept pages at the head of STR's resume gate
// (pausekeep.go), so the speaker the resume points at the stream starts the
// song at its first page. Pages the gate no longer takes go on directly.
func (d *oggDrain) handKeptToResume(ctx context.Context) {
	buf, n := d.keepBuf, d.keepBytes
	d.keepBuf, d.keepBytes = nil, 0
	d.m.logger.Info("spotify: the resume starts the song skipped to during the pause from its beginning",
		"keptKB", n/1024, "pages", len(buf))
	for _, p := range buf {
		if !d.resumeGatePage(ctx, p) {
			d.pageNow(ctx, p)
		}
	}
}

// dropKept throws the kept pages away without the normal path: a song skipped
// past during the pause, never heard, and replaced by the next one's BOS
// before any of it went on. The boundary mark stays for that next BOS.
func (d *oggDrain) dropKept() {
	d.keepBuf, d.keepBytes = nil, 0
}
