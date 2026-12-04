// trackclock.go: where the room is inside the Spotify song, for the playing
// time and the progress bar of the apps and the phone page (#2253).
//
// The speaker's own clock cannot tell. STR hands it Spotify as one long UPnP
// stream, so its GetPositionInfo RelTime counts from the moment the box
// attached that stream: it restarts at 0 on every handover, pause and skip,
// and runs on across songs. It never was the position in the song, and the
// apps showed it as if it were.
//
// The engine knows the song: go-librespot's /status carries the loaded
// track's position and duration in milliseconds. That position is what the
// engine has written to its pipe, though, and STR keeps audio in flight to
// the speaker on purpose (the lead cap, boxlag.go), so the room hears that
// much less. The same lag Back decides on is subtracted here (heardLag: the
// current attachment's measured lag, else delivered audio against the wall
// clock, else the lead cap). What it does not contain: the audio STR's drain
// holds in its batch before forwarding it and the box's own start-up delay, a
// second or two together, which keeps this clock that much ahead of the room.
// Nothing measures those two; the apps show whole seconds and nobody has
// asked for better than that.
//
// Right after a track boundary the engine is already in the next song while
// the room still hears the tail of the one before. The heard position is then
// below zero, and no reading is reported (ok=false) instead of a zero the
// apps would count on from: the apps keep their last reading until the room
// is inside the new song.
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
	lag, _ := m.heardLag()
	heard, ok = heardPosition(pos, lag, dur)
	return heard, dur, ok
}

// heardPosition is the engine position less the audio in flight, capped at
// the song's length when that is known. ok is false while the room is still
// in the song before (the difference is below zero).
func heardPosition(enginePos, lag, dur time.Duration) (time.Duration, bool) {
	heard := enginePos - lag
	if heard < 0 {
		return 0, false
	}
	if dur > 0 && heard > dur {
		heard = dur
	}
	return heard, true
}
