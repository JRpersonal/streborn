// relay.go: the loop that keeps one speaker connection fed.

package streamproxy

import (
	"errors"
	"net/http"
	"time"
)

// relay serves one fetch of the speaker until the speaker leaves, the station
// is over, or the station stays silent for too long. A preset key
// (/stream/<slot>) and a searched station (/stream/raw) both run through it.
//
// There is one GET to the station at a time. When it ends (a token expired, an
// edge server went away) the station is fetched again while the speaker's own
// connection stays open.
//
// station is what the play is filed under: its title, its place in a finite
// file. next names the address of each attempt and may end the play. tag marks
// every log line with which of the two callers it is.
func (s *Server) relay(w http.ResponseWriter, r *http.Request, station string, tag []any, next func() (url string, ok bool)) {
	titleGen := s.noteStreamStart(station)
	defer func() {
		s.clearTitleOnEnd(station, titleGen)
		s.noteHealthEnd(station)
	}()
	// A finite file that has to be refetched mid-way continues where the box
	// is, not at byte 0 (fileresume.go).
	ctx := withFileResume(r.Context(), &fileResume{})
	start := time.Now()
	// facts are a log line's attributes: whose stream, how long it ran, more.
	facts := func(more ...any) []any {
		out := append([]any{}, tag...)
		return append(append(out, "elapsed", time.Since(start).Round(time.Second).String()), more...)
	}
	s.resetAudioGap()
	headersSent := false
	var lastErr error
	// failStreak counts CONSECUTIVE attempts that delivered nothing.
	//
	// It used to be a LIFETIME cap of 60 reconnects, which meant a station
	// STR was reconnecting to for a good reason ran out of budget while it was
	// still playing. In the #823 bundle that is exactly what ended the music:
	// after twenty-five minutes and sixty reconnects, several of which had each
	// delivered more than a megabyte of clean audio, the handler simply
	// returned and the speaker recorded SOURCE_DISCONNECTED. The listener heard
	// "and then it suddenly stopped playing completely".
	//
	// A budget that resets on a connection which actually played is the honest
	// version of the same protection: a station that never yields audio still
	// stops after maxConsecutiveFailures, and the no-audio valve below bounds
	// the total silence regardless.
	failStreak := 0
	rlog := newReconnectLog(s.logger, tag...)
	defer rlog.flush()
	for attempt := 0; failStreak < maxConsecutiveFailures; attempt++ {
		// If Bose has closed the connection, bail out immediately.
		if r.Context().Err() != nil {
			s.logger.Info("stream proxy end: client gone", facts()...)
			return
		}
		if gap := s.audioGap(); gap > noAudioGiveUpAfter {
			s.logger.Warn("stream proxy end: no audio reached the box for too long, giving up",
				facts("gapSec", int(gap.Seconds()), "attempt", attempt, "lastErr", errStr(lastErr))...)
			break
		}
		s.noteConnResult(0, 0)
		if attempt > 0 {
			rlog.attempt(attempt, s.audioGap(), lastErr)
			// Wait briefly so we do not overload the CDN with reconnects
			select {
			case <-time.After(500 * time.Millisecond):
			case <-r.Context().Done():
				return
			}
		}
		url, ok := next()
		if !ok {
			return
		}
		var boseAlive bool
		boseAlive, lastErr = s.streamOne(ctx, w, r, s.edgeFor(url), station, !headersSent)
		if errors.Is(lastErr, errPlaylistIsHLS) && !headersSent {
			// The URL had no .m3u8 suffix but its body is an HLS playlist; demux
			// it (#252). serveHLS only errors before writing audio, so http.Error
			// stays valid here.
			if err := s.serveHLS(r.Context(), w, r, url); err != nil {
				s.logger.Warn("stream proxy: HLS (via content-type) playback failed", facts("url", url, "err", err)...)
				s.recordFailure(url, err)
				http.Error(w, hlsNotPlayableMsg, http.StatusUnsupportedMediaType)
			}
			return
		}
		if errors.Is(lastErr, errUpstreamFileComplete) {
			// The whole file went out; the box finishes its buffer and stops
			// on its own. Not a disconnect, so no onDisconnect re-push (which
			// would restart the finished recording from the top).
			s.logger.Info("stream proxy end: upstream file complete", facts()...)
			return
		}
		if !boseAlive {
			// Bose closed the connection (standby, station switch). A normal
			// end, kept clearly distinct from the give-up case below, so the
			// log can tell a box stop from an outbound problem.
			s.logger.Info("stream proxy end: bose disconnected", facts("lastErr", errStr(lastErr))...)
			if s.onDisconnect != nil {
				s.onDisconnect(lastErr)
			}
			return
		}
		if isPermanentUpstream(lastErr) {
			// A client-side rejection (403 geo-block, 404/410 gone) will not
			// change on retry. Stop now so the desktop app can fall back to
			// another radio-browser entry of the station instead of waiting out
			// a 30s retry storm against a URL that will never serve audio.
			s.logger.Info("stream proxy end: permanent upstream rejection, not retrying", facts("lastErr", errStr(lastErr))...)
			return
		}
		if s.connWasProductive() {
			failStreak = 0
			rlog.productive()
		} else {
			failStreak++
		}
		headersSent = true
	}
	// The failure streak ran out: the box still wanted bytes, but the upstream
	// kept failing without ever delivering audio again. A network error in
	// lastErr points at the box's outbound path (e.g. a flaky cable) rather
	// than the box itself.
	s.logger.Warn("stream proxy gave up reconnecting",
		facts("consecutiveFailures", maxConsecutiveFailures, "lastErr", errStr(lastErr))...)
}
