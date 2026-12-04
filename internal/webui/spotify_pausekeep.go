package webui

// Resuming a Spotify stream STR paused (internal/spotify/pausekeep.go has the
// field case and the engine side).
//
// The speaker's plain Play is the wrong resume for STR's Spotify stream. On a
// Portable (2026-12-04) it reopened the paused stream under its stale url id,
// the firmware dropped it after half a second with nothing delivered
// (play_stale_url, twice, about ten seconds), and the attach meanwhile resumed
// the engine, which played on to nobody until an auto-switch pushed the stream
// afresh. So the resume of a pause STR made asks the engine to go back to where
// the room stopped hearing the song and to start, waits for its first audio,
// and then points the speaker at the stream with a fresh SetAVTransportURI:
// one attach, a current url id, and audio already waiting for it.
//
// A pause STR did not make (the Spotify app, the speaker's own keys) has no
// place on record; ResumeForUser says so and the resume takes the plain Play
// as before. The repair veto (resume_veto.go) is untouched: watchResume still
// judges the result and still refuses to push anything over Spotify.

import (
	"context"
	"time"

	"github.com/JRpersonal/streborn/internal/boxurl"
)

// spotifyResumeTarget is what the speaker is pointed at again: the stream it
// was paused on, the play on record when that is the Spotify stream (it
// carries the key's title and art), else the plain Spotify stream.
func (s *Server) spotifyResumeTarget(paused pausedItem) (boxURL, title, art string) {
	lp := s.play.current()
	recorded := lp != nil && isSpotifyBoxURL(lp.boxURL)
	switch {
	case recorded && (paused.location == "" || paused.location == lp.boxURL):
		return lp.boxURL, lp.title, lp.art
	case paused.location != "" && isSpotifyBoxURL(paused.location):
		title = paused.itemName
		if title == "" {
			title = spotifyPanelName
		}
		return paused.location, title, ""
	}
	return boxurl.SpotifyDefault(), spotifyPanelName, ""
}

// resumeSpotifyPauseLocked resumes a Spotify stream STR paused, see the file
// comment. It reports whether it handled the resume; false leaves it to the
// plain Play. boxCmdMu held.
func (s *Server) resumeSpotifyPauseLocked(ctx context.Context, paused pausedItem) bool {
	if s.spotifyResumeForUser == nil || s.renderer == nil || !paused.spotify {
		return false
	}
	if !s.spotifyResumeForUser(ctx) {
		return false
	}
	boxURL, title, art := s.spotifyResumeTarget(paused)
	// The push makes the speaker fetch the stream again: STR's own re-attach,
	// not a storm, and not a moment for the auto-switch to push a second time.
	if s.spotifyExpectReattach != nil {
		s.spotifyExpectReattach(15 * time.Second)
	}
	if s.spotifySuppressActivate != nil {
		s.spotifySuppressActivate(12 * time.Second)
	}
	pctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	if err := s.renderer.PlayURLMime(pctx, boxURL, title, art, "audio/ogg"); err != nil {
		s.logger.Warn("resume: could not point the speaker at the Spotify stream again, trying its plain play",
			"err", err, "title", title)
		return false
	}
	// Where the song continues is not this side's to say: after a skip during
	// the pause the next song starts from its beginning, after a move in the
	// Spotify app it plays from there. ResumeForUser's own line, logged right
	// before this one, names which.
	s.logger.Info("resume: pointed the speaker at the Spotify stream afresh after STR's pause",
		"title", title)
	return true
}
