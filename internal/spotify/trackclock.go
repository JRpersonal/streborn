// trackclock.go: where the room is inside the Spotify song, for the playing
// time and the progress bar of the apps and the phone page (#2253).
//
// The speaker's own clock cannot tell. STR hands it Spotify as one long UPnP
// stream, so its GetPositionInfo RelTime counts from the moment the box
// attached that stream: it restarts at 0 on every handover, pause and skip,
// and runs on across songs. It never was the position in the song, and the
// apps showed it as if it were.
//
// The room's place is the song position of the newest audio the drain has
// handed to the speaker (deliveredTrackGran), less the audio the speaker holds
// and has not played yet (heardLag: the current attachment's measured lag,
// else delivered audio against the wall clock, else the lead cap). Both sides
// are about the same audio: the lag is measured as delivered audio against the
// speaker's own clock (boxlag.go). It is the base STR's pause keeps the song's
// place with (PauseForUser, pausekeep.go).
//
// The first version subtracted the lag from the engine's /status position
// instead, and read about 11 s low after a cold preset start until the
// first pause (Portable, 2026-12-04): 30 s where the speaker's own counter and
// the pause both said 41.5. Right after the start burst the engine's position
// trails the audio already in the pipe by that much (engine 44.6 s while
// 55.6 s were delivered), so the lag took the audio in flight off a second
// time. Once a resume re-anchors the engine the two agree within a second or
// two, which is why only the first minutes of a song showed it. In the steady
// state the engine is a second or so AHEAD of the delivered audio instead: what
// it has written to the pipe that the paced drain has not read yet. The
// drain's own batch is no error on either side: a page counts as delivered
// when the drain takes it, and the box lag is measured on that same count.
//
// The engine still decides which song this is. Its /status names the song and
// its length, and two things tell that the newest delivered audio is not
// from that song yet:
//
//   - the drain has read the next song's first page from the pipe (its track
//     counter moved on) but handed none of its audio to the speaker yet;
//   - the delivered position is far beyond the engine's (more than
//     heardPrevMaxLag): /status already names the next song, or the engine
//     jumped back, while the pipe still carries what came before.
//
// In both cases, and right after a track boundary where the delivered audio
// of the new song is still less than the lag, the room hears the song before
// or the place before the jump: no reading is reported (ok=false) instead of
// a zero the apps would count on from, and the apps keep their last reading.
// A jump back the Spotify app made shows once its audio reaches the speaker:
// the reading then drops below the apps' clock, which they follow.
//
// What the clock does not contain: the box's own start-up delay, a second or
// two that keeps it that much ahead of the room. Nothing measures it; the
// apps show whole seconds and nobody has asked for better than that.
package spotify

import (
	"context"
	"encoding/json"
	"time"
)

// TrackClock reports how far the room is into the song the engine has
// loaded (heard), and how long that song is (dur, 0 when the engine did not
// say). ok is false when the engine cannot be asked, has no song loaded, no
// speaker is attached to its stream, or the room has not reached the loaded
// song yet.
//
// The attachment check keeps a group member honest: its now_playing names
// the master's Spotify stream, so the agent on the member asks for the
// Spotify clock, but its own engine is not what the member plays. With no
// speaker on its stream, whatever that engine has loaded (a song paused hours
// ago) is no position of anything the room hears.
func (m *Manager) TrackClock(ctx context.Context) (heard, dur time.Duration, ok bool) {
	if m == nil || m.client == nil || !m.Streaming() {
		return 0, 0, false
	}
	b, err := m.apiGet(ctx, "/status")
	if err != nil {
		return 0, 0, false
	}
	var st struct {
		Track *struct {
			Position *int64 `json:"position"`
			Duration int64  `json:"duration"`
		} `json:"track"`
	}
	if json.Unmarshal(b, &st) != nil || st.Track == nil || st.Track.Position == nil {
		return 0, 0, false
	}
	pos := time.Duration(*st.Track.Position) * time.Millisecond
	if st.Track.Duration > 0 {
		dur = time.Duration(st.Track.Duration) * time.Millisecond
	}
	m.mu.Lock()
	delivered := granDuration(m.deliveredTrackGran)
	// The drain has read a newer song's first page than the one it last
	// handed audio of to the speaker: the room is in the song before.
	sameSong := m.deliveredTrackSeq == m.trackSeq
	m.mu.Unlock()
	if !sameSong {
		return 0, dur, false
	}
	lag, _ := m.heardLag()
	heard, ok = heardPosition(pos, delivered, lag, dur)
	return heard, dur, ok
}

// heardPosition is the song position of the newest audio handed to the
// speaker (delivered) less the audio in flight (lag), capped at the song's
// length when that is known. enginePos is the engine's own position in the
// song it names; it only checks that the delivered audio is from that song
// and place. ok is false while the room is still in the song before (the
// difference is below zero) or the delivered audio is from before a boundary
// or a jump back the engine has made (far beyond the engine's position).
func heardPosition(enginePos, delivered, lag, dur time.Duration) (time.Duration, bool) {
	if delivered-enginePos > heardPrevMaxLag {
		return 0, false
	}
	heard := delivered - lag
	if heard < 0 {
		return 0, false
	}
	if dur > 0 && heard > dur {
		heard = dur
	}
	return heard, true
}
