package webui

import (
	"context"
	"encoding/json"
	"net/http"
	"time"
)

// positionTimeout bounds the AVTransport query. The progress bar is polled
// every couple of seconds, so a slow box must fail fast and leave the bar
// where it is rather than stack requests.
const positionTimeout = 3 * time.Second

// positionSourceTimeout bounds the now_playing read that decides which clock
// to ask. It is normally answered from the /api/status micro-cache; a fresh
// read that takes longer than this leaves the decision to the speaker's clock,
// as before #2253.
const positionSourceTimeout = 1500 * time.Millisecond

// positionSpotifyTimeout bounds the engine's /status read for STR's Spotify.
const positionSpotifyTimeout = 2 * time.Second

// The clocks GET /api/position can answer from ("clock").
const (
	// clockSpeaker: the speaker's own AVTransport RelTime and TrackDuration.
	clockSpeaker = "speaker"
	// clockSpotify: the go-librespot engine's position in the song, less
	// the audio in flight to the speaker (spotify TrackClock).
	clockSpotify = "spotify"
	// clockNone: what plays has no position the speaker or STR can give.
	// The clients hide the playing time instead of counting one up from the
	// moment they saw the source (#2253).
	clockNone = "none"
)

// noClockSources are the sources the speaker plays from an input or a
// device that streams to it: a phone over Bluetooth or AirPlay, the AUX jack,
// a TV (PRODUCT on the soundbars). The speaker has no position for those, and
// its AVTransport, which is not what plays, answers with a zero or with the
// last UPnP stream's clock. Bluetooth's now_playing can carry a <time>
// element from the phone, but whether that moves is not known from any
// speaker, so it is not shown either.
var noClockSources = map[string]bool{
	"BLUETOOTH": true,
	"AUX":       true,
	"AIRPLAY":   true,
	"PRODUCT":   true,
}

// positionReply is the answer of GET /api/position.
type positionReply struct {
	// OK: positionSec and durationSec are a reading. False when the clock
	// could not be read (keep the last reading) or there is none (clock
	// "none": show no playing time).
	OK          bool `json:"ok"`
	PositionSec int  `json:"positionSec"`
	DurationSec int  `json:"durationSec"`
	// Whether POST /api/seek would take a jump right now (seek.go). The
	// clients make the bar clickable on this and on nothing else.
	Seekable bool `json:"seekable"`
	// Clock names where the reading came from: clockSpeaker, clockSpotify
	// or clockNone. An agent before #2253 sends none, which the clients read
	// as the speaker's clock.
	Clock string `json:"clock"`
}

// handlePosition reports where the speaker is inside the current track, for
// the progress bar in the app and on the phone remote (#399).
//
// For a stream STR pushes, position comes from the renderer's own
// AVTransport, which is the only party that knows: STR pushes a stream and the
// box decodes it, so the box's clock is the truth. Radio has no end, and the
// box then reports a duration of zero; that is not an error, it is the
// "position known, length unknown" case, and the UI shows elapsed time without
// a bar. A firmware that does not implement the query at all answers ok=false
// and the UI shows nothing, exactly as before.
//
// Two cases where the speaker's clock is not the track's (#2253):
//
//   - STR's own Spotify reaches the speaker as one long UPnP stream, so its
//     RelTime is the time since it attached that stream: it restarts at 0 on
//     every handover, pause and skip and runs on across songs. The engine's
//     position in the song answers instead (positionSpotify).
//   - Bluetooth, AUX, AirPlay and a TV input have no position at all, and
//     neither has any source whose RelTime the speaker does not fill in. The
//     answer then says so (clock "none") and the clients show no time.
//
// "seekable" says whether the bar may be clicked to jump (discussion #1207):
// true only for a music-library file the speaker fetches itself, see seek.go.
// Spotify's bar stays read-only: a jump there is the engine's, made in the
// Spotify app (#2210), and seek.go refuses it.
func (s *Server) handlePosition(w http.ResponseWriter, r *http.Request) {
	if s.renderer == nil {
		http.Error(w, "no renderer", http.StatusServiceUnavailable)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), positionTimeout)
	defer cancel()
	out := s.positionReading(ctx)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(out)
}

// positionReading picks the clock for what plays and reads it.
func (s *Server) positionReading(ctx context.Context) positionReply {
	source, onSpotify := s.positionSource(ctx)
	if onSpotify {
		return s.positionSpotify(ctx)
	}
	if noClockSources[source] {
		return positionReply{Clock: clockNone}
	}
	rel, dur, relKnown, ok := s.renderer.PositionReading(ctx)
	if !ok {
		// The speaker did not answer: no reading, the clients keep theirs.
		return positionReply{Clock: clockSpeaker}
	}
	// A RelTime the firmware has no value for is no position. Neither is a
	// zero while the speaker plays something other than a UPnP stream: its
	// AVTransport is not what plays then. source is "" when now_playing could
	// not be read, and the speaker's answer is taken as before.
	if !relKnown || (source != "" && source != "UPNP" && rel <= 0) {
		return positionReply{Clock: clockNone}
	}
	return positionReply{
		OK:          true,
		PositionSec: int(rel.Seconds()),
		DurationSec: int(dur.Seconds()),
		Seekable:    s.positionSeekable(dur),
		Clock:       clockSpeaker,
	}
}

// positionSource is the speaker's source and whether it is pointed at STR's
// Spotify stream, from the /api/status micro-cache when that is fresh. ""
// when now_playing could not be read.
func (s *Server) positionSource(ctx context.Context) (source string, onSpotify bool) {
	rctx, cancel := context.WithTimeout(ctx, positionSourceTimeout)
	defer cancel()
	np, err := s.readBoxNowCached(rctx)
	if err != nil || np == nil {
		return "", false
	}
	return np.Source, np.OnSpotifyStream()
}

// positionSpotify is the reading for STR's Spotify: the engine's position in
// the song less the audio in flight, and the song's length. An engine that
// cannot say (none wired, not answering, the room still in the song before)
// gives no reading, never the speaker's RelTime: that is the time since the
// stream was attached, the wrong clock this replaces.
func (s *Server) positionSpotify(ctx context.Context) positionReply {
	out := positionReply{Clock: clockSpotify}
	if s.spotifyTrackClock == nil {
		return out
	}
	sctx, cancel := context.WithTimeout(ctx, positionSpotifyTimeout)
	defer cancel()
	heard, dur, ok := s.spotifyTrackClock(sctx)
	if !ok {
		return out
	}
	out.OK = true
	out.PositionSec = int(heard.Seconds())
	out.DurationSec = int(dur.Seconds())
	return out
}
