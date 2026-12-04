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
// The box's own start-up delay. Until the settled box reading of an
// attachment comes in (15 s after its first audio), the lag used to be the
// delivered audio less the wall clock since the attachment's first page. That
// misses the time the box takes to start playing, 5 to 10 s after a standby
// wake, and the clock read that much ahead of the room, then stepped back
// when the box reading arrived (Portable, 2026-12-04: 9 s shown at the
// speaker's 3, settled lag 15.06 s against 10.06 s by the wall clock). The
// apps ignore a step back of 2 to 5 s (trackprogress.js), so the error stayed
// on screen. Now (clockLag): no reading before the speaker plays; until the
// settled reading, the speaker's clock read on the spot gives the lag the
// same way the settled reading does; and where the speaker has no usable
// clock, the wall clock runs from the box's first audio write, not from the
// first page.
package spotify

import (
	"context"
	"encoding/json"
	"time"
)

// TrackClock reports how far the room is into the song the engine has
// loaded (heard), and how long that song is (dur, 0 when the engine did not
// say). ok is false when the engine cannot be asked, has no song loaded, no
// speaker is attached to its stream, the speaker has not started playing
// what this attachment handed it (clockLag), or the room has not reached the
// loaded song yet.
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
	delivered, lag, ok := m.clockLag(ctx, time.Now())
	if !ok {
		return 0, dur, false
	}
	heard, ok = heardPosition(pos, delivered, lag, dur)
	return heard, dur, ok
}

// clockBoxStartWindow is how long into an attachment a speaker clock at zero
// is taken as the speaker not playing yet (no reading). After a standby wake
// the box starts 5 to 10 s after its first audio; a clock still at zero long
// after that is a box whose clock is no use, and the wall clock answers.
const clockBoxStartWindow = 30 * time.Second

// clockBoxReadTimeout bounds the one read of the speaker's clock a reading
// may make. Short: the apps poll, and a slow answer only costs this reading
// the wall-clock estimate.
const clockBoxReadTimeout = time.Second

// clockRelSlack is how far the speaker's RelTime may run past the wall clock
// since the attachment's first page and still be this attachment's count:
// RelTime comes in whole seconds.
const clockRelSlack = time.Second

// clockLag is the song position of the newest audio handed to the speaker
// (delivered), how much of it is still in flight (lag), and whether there is
// a reading at all. Both positions are sampled under one lock, so a page the
// drain hands on in between cannot move one without the other.
//
// There is no reading while the drain has read a newer song's first page than
// the one it last handed audio of to the speaker (the room is in the song
// before), and none before the speaker has started playing what this
// attachment handed it: the apps then show no time instead of a count the
// room has not reached. Field run, Portable 2026-12-04: after a cold recall
// from standby the apps showed 9 s while the speaker's own counter said 3,
// and after a skip 7 s and 12 s while it still said 0.
//
// The lag, best source first:
//
//   - a usable box reading of this attachment (the settled one, a track
//     boundary): the lag every other consumer uses (heardLag);
//   - until that exists, the speaker's clock read now: the audio delivered
//     since the attachment's baseline less the speaker's RelTime, the same
//     sum the settled reading makes, so its arrival 15 s in is no step. A
//     RelTime of zero early in the attachment is the speaker still buffering
//     or starting up: no reading;
//   - with no usable speaker clock, the wall clock since the speaker took its
//     first audio (currentAttachLag), and no reading before that write.
func (m *Manager) clockLag(ctx context.Context, now time.Time) (delivered, lag time.Duration, ok bool) {
	m.mu.Lock()
	delivered = granDuration(m.deliveredTrackGran)
	sameSong := m.deliveredTrackSeq == m.trackSeq
	attached := m.sink != nil && !m.lagRebase && !m.lagBaseAt.IsZero()
	measured := lagUsable(m.lastLag) && m.lastLagSeq > m.lagBaseSeq
	tookAudio := !m.sinkFirstAudioAt.IsZero()
	young := now.Sub(m.lagBaseAt) < clockBoxStartWindow
	sinceBase := granDuration(m.deliveredGran - m.lagBaseGran)
	base := m.lagBaseAt
	fn := m.boxPositionFn
	m.mu.Unlock()
	if !sameSong || !attached {
		// The room is in the song before, there is no speaker, or it has not
		// been handed any audio of this attachment yet.
		return 0, 0, false
	}
	if !measured && fn != nil {
		rctx, cancel := context.WithTimeout(ctx, clockBoxReadTimeout)
		start := time.Now()
		rel, readable := fn(rctx)
		cancel()
		// The speaker cannot have played more of this attachment than the
		// time since its first page went out (plus the read itself and the
		// whole-second RelTime). A larger count is still the previous
		// stream's: right after a re-attach that stream ran only seconds, so
		// "more than was delivered" alone lets it through, and it put the
		// reading those seconds ahead of the room.
		ran := now.Sub(base) + time.Since(start) + clockRelSlack
		switch {
		case readable && rel <= 0 && young:
			return 0, 0, false
		case readable && rel > 0 && rel <= ran && rel <= sinceBase && sinceBase-rel <= heardPrevMaxLag:
			return delivered, sinceBase - rel, true
		}
		// No usable clock: not readable, a zero long into the attachment, or
		// more than this attachment has run or ever delivered (still the
		// previous stream's count).
	}
	if !measured && !tookAudio {
		return 0, 0, false
	}
	lag, _ = m.heardLag()
	return delivered, lag, true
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
