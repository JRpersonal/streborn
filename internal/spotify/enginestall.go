// enginestall.go: a forensic marker for the engine going quiet in the middle
// of playback while a speaker plays its stream.
//
// The drain paces the stream to the music, about a dozen seconds ahead of
// what the speaker plays. When go-librespot stops sending audio for longer
// than that (its audio servers slow, the internet connection gone for a
// moment), the speaker runs dry: it shows its white "Loading" light, picks up
// again when audio returns, and gives the stream up with a BAD_URL after
// about twenty seconds of nothing. Nothing in STR's log said so. Two field
// bundles of #1077 and #2550 (ST10, v1.20.0, 2026-12-18) show the speaker's
// own "LoadingPleaseWait" display state about forty seconds into a song, once
// for seventeen seconds and once until the speaker gave up, with not one STR
// line in between, so a bundle could not tell an engine that went quiet from
// a speaker that stopped reading.
//
// Event-driven, no timer: the gap is measured when the next page arrives, as
// the time the drain sat waiting for the engine (the drain's own pacing and
// holds happen inside page and are not counted). A gap only counts while the
// same speaker stayed attached and the engine stayed in play: a pause in the
// Spotify app, a resume, a speaker that re-attached or left are not stalls.
package spotify

import "time"

// engineStallWarn is the gap that is worth a line: well past the moments the
// engine takes between ordinary pages, and short of the lead the speaker
// holds, so the line appears before or as the speaker runs dry.
const engineStallWarn = 5 * time.Second

// engineGapNote is the shorter gap that gets a quiet line: at a song's start
// the speaker has no lead yet, and a slow engine is all it waits for.
const engineGapNote = 2 * time.Second

// engineGapClock is the drain's clock, a seam for the tests.
func (d *oggDrain) engineGapClock() time.Time {
	if d.now != nil {
		return d.now()
	}
	return time.Now()
}

// noteEngineGap is called as a page arrives from the engine, before the drain
// does anything with it.
func (d *oggDrain) noteEngineGap(page []byte) {
	if d.gapFrom.IsZero() {
		return
	}
	now := d.engineGapClock()
	gap := now.Sub(d.gapFrom)
	if gap < engineGapNote {
		return
	}
	m := d.m
	m.mu.Lock()
	sameSink := m.sink != nil && m.sink == d.gapSink
	playing := m.engineActive && !m.lastEngineActiveAt.After(d.gapFrom)
	m.mu.Unlock()
	if !sameSink || !playing {
		return
	}
	trackStart := len(page) > 5 && page[5]&0x02 != 0
	if gap < engineStallWarn {
		m.logger.Info("spotify: a gap in the engine's audio",
			"gapSec", gap.Round(100*time.Millisecond).Seconds(), "track", d.trackNum, "nextIsTrackStart", trackStart)
		return
	}
	m.logger.Warn("spotify: the engine sent no audio for a while in the middle of playback; the speaker runs dry once that outlasts what it has buffered",
		"gapSec", gap.Round(100*time.Millisecond).Seconds(), "track", d.trackNum, "nextIsTrackStart", trackStart,
		"leadCapSec", d.leadCapSec)
}

// stampEngineGap marks the moment the drain is done with a page and waits for
// the next one, together with the speaker that was attached then.
func (d *oggDrain) stampEngineGap() {
	m := d.m
	m.mu.Lock()
	sink := m.sink
	m.mu.Unlock()
	if sink == nil {
		d.gapFrom, d.gapSink = time.Time{}, nil
		return
	}
	d.gapFrom, d.gapSink = d.engineGapClock(), sink
}
