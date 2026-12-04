// seek.go: a jump inside the playing track (#2210).
//
// The go-librespot fork serves a seek in passthrough mode by continuing the
// same logical Ogg stream from another page: the header pages stay as they
// were, the page in flight is finished, and the next page carries a granule
// from the new position. Nothing else announces it, so the drain recognises
// the jump by the granule alone. A page never holds more than a second or so
// of audio, so a forward step of several seconds, or any step back, is a
// seek and nothing else.
//
// What the jump must not do:
//   - pacing and the no-sink clock count audio PRODUCED, and a jump produces
//     none: read naively, a forward jump of two minutes held the drain for two
//     minutes, and a backward one let it race. The timeline is rebased so it
//     continues across the jump;
//   - the bitrate is measured from the page jumped to, not over a granule span
//     that was never streamed;
//   - the box still holds up to the lead cap of audio from before the jump.
//     It is re-pointed, like after a skip in the Spotify app, so it drops that
//     and the new position is heard at once. The unsent batch goes out to the
//     box first: it may carry a chain link's header pages, and a box that is
//     not re-pointed (debounce) must not lose those.
//
// A jump on a track's FIRST audio page is a start position given at load (a
// Connect transfer, an episode's resume point). The box has nothing of that
// track yet, so only the timeline is rebased.

package spotify

// seekJumpGran is the granule step that can only be a seek: three seconds.
const seekJumpGran = 3 * vorbisRate

// seekJump reports whether an audio page with granule gran, following one
// with granule prev in the same track (0: it is the track's first audio page),
// jumped instead of continuing.
func seekJump(prev, gran int64) bool {
	return gran < prev || gran-prev > seekJumpGran
}

// noteSeekJump rebases the drain's clocks on an audio page that jumped (see
// the file comment) and, for a jump inside the track, flushes the box.
func (d *oggDrain) noteSeekJump(gran int64) {
	m := d.m
	prev := d.lastGran
	d.rebaseAt(gran)
	if prev == 0 {
		m.logger.Info("spotify: track starts at a position", "atSec", gran/vorbisRate)
		return
	}
	m.mu.Lock()
	sink := m.sink
	m.mu.Unlock()
	m.logger.Info("spotify: seek inside the track, re-pointing the box to drop the audio from before the jump",
		"fromSec", prev/vorbisRate, "toSec", gran/vorbisRate, "boxAttached", sink != nil)
	if sink == nil {
		return
	}
	if len(d.pending) > 0 {
		m.forward(sink, d.pending)
		d.pending, d.flushed = d.pending[:0], d.delivered
	}
	m.repointForForeignSkip()
}

// rebaseAt continues the drain's clocks across a jump to the audio page with
// granule gran: the continuous timeline (granOffset + gran) goes on from where
// it was, as if the jump page followed the page before it, and the bitrate is
// measured from the page jumped to.
func (d *oggDrain) rebaseAt(gran int64) {
	d.granOffset += d.lastGran - gran
	d.maxGran, d.rateBase, d.trackBody = gran, gran, 0
}
