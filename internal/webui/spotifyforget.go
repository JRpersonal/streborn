package webui

import (
	"context"
	"strings"
)

// endSpotifyAfterLoginsRemoved stops the speaker when it plays STR's Spotify
// stream at the moment the owner removed every Spotify login from it (#2533).
//
// The removal restarts the engine without a login, so that stream has ended
// for good: nothing can play it again until somebody taps the speaker in the
// Spotify app. Left alone, the speaker played out what it had buffered, gave
// up on the stream half a minute later with a BAD_URL, and the drop recovery
// took that for a stream to bring back (#1077 Issue 40, ST10 on v1.20.0: the
// Spotify app's session ended at 10:23:52, the speaker let go at 10:24:20 and
// a library album the speaker had played that morning started by itself).
//
// So the stop is the owner's: it is noted as a deliberate one, which holds the
// drop recovery off, and a Spotify stream on record is declared finished, so a
// later drop does not re-arm it either; a fresh play clears that. A speaker on
// any other source is left alone.
func (s *Server) endSpotifyAfterLoginsRemoved(ctx context.Context) {
	if s.renderer == nil {
		return
	}
	np, err := s.readBoxNow(ctx)
	if err != nil || np == nil || !np.OnSpotifyStream() {
		return
	}
	s.NoteUserStop()
	if strings.Contains(s.play.currentURL(), "spotify/stream") {
		s.play.markFailed()
	}
	if err := s.renderer.Stop(ctx); err != nil && !isWrongTransportState(err) {
		s.logger.Warn("spotify: every Spotify login was removed while the speaker played Spotify, and stopping it failed", "err", err)
		return
	}
	s.logger.Info("spotify: every Spotify login was removed while the speaker played Spotify; stopped it so nothing else starts in its place")
}
