// Pause, resume and stop transport endpoints.

package webui

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/JRpersonal/streborn/internal/upnp"
)

func (s *Server) handlePause(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodPost) {
		return
	}
	if s.renderer == nil {
		http.Error(w, "renderer not configured", http.StatusServiceUnavailable)
		return
	}
	// Whether Spotify is what plays, read before anything below tells the
	// engine to stop: the resume repair must know it (see resume_veto.go).
	spotifyOn := s.spotifyIsStreaming()
	// A pause is also a deliberate "stop pulling" intent: the box stops reading
	// from the proxy, which fires the same disconnect path. Suppress the resume.
	s.NoteUserStop()
	s.NoteExplicitStop()
	asked := time.Now()
	// Spotify through STR's engine: the engine is paused first, while the
	// speaker still takes the stream, and the place in the song is kept for the
	// resume (spotify_pausekeep.go). Anything else: the engine is told in the
	// background, as before.
	keepPlace := spotifyOn && s.spotifyPauseForUser != nil
	if keepPlace {
		s.spotifyPauseForUser(r.Context())
	} else {
		s.tellSpotifyUserStopped("pause")
	}
	// What is being paused, so a resume that has to repair the speaker puts
	// back THIS and never an older play that happens to be on record (#2253).
	now := s.readBoxSnapshot(r.Context())
	s.notePausedItem(now, spotifyOn)
	// Where the track stands, read BEFORE the pause so a resume has somewhere to
	// go back to. A speaker that has thrown its source away cannot be asked
	// afterwards, and radio simply reports nothing, which stores a zero and
	// disables the seek. See repairResume.
	s.notePausePosition(r.Context())
	// A source the speaker plays ITSELF (a native radio station) does not run on
	// the UPnP transport, so a UPnP Pause would succeed against an idle
	// transport and the music would carry on. See transportsource.go.
	sent := s.transportKeyFallbackFor(r.Context(), "PAUSE", now.Source)
	s.followStop("PAUSE", now, asked)
	if sent {
		writeJSON(w, http.StatusOK, map[string]string{"status": "paused"})
		return
	}
	if err := s.renderer.Pause(r.Context()); err != nil {
		// Pausing while the speaker is idle makes the box answer with a
		// UPnP "Action request came in wrong state" fault. Pause is an
		// idempotent intent: if there is nothing playing the desired
		// state already holds, so treat it as a no-op instead of
		// surfacing a raw SOAP fault to the user.
		if isWrongTransportState(err) {
			writeJSON(w, http.StatusOK, map[string]string{"status": "not_playing"})
			return
		}
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	if keepPlace && s.spotifySpeakerPaused != nil {
		s.spotifySpeakerPaused(time.Now())
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "paused"})
}

// handleResume resumes playback from a UPnP PAUSED state with a plain
// AVTransport Play (what the Bose remote's own play/pause does), so a paused
// network-library track continues from its position instead of restarting.
// /api/play always re-pushes SetAVTransportURI, which restarts a finite track,
// and Pause/Stop were the only transport controls STR exposed, so a paused NAS
// track could not be resumed from the app (#202). If the box is no longer
// paused (it left PAUSED after a standby/timeout, surfacing as a "wrong state"
// fault), fall back to re-pushing the last stream.
func (s *Server) handleResume(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodPost) {
		return
	}
	if s.renderer == nil {
		http.Error(w, "renderer not configured", http.StatusServiceUnavailable)
		return
	}
	// A resume can fall back to re-pushing the last play, which the following
	// half of a pair (or half of a broken one) takes and ignores. Same check,
	// same answer as every other play path, before anything reaches the box.
	if ref := s.pairPlayRefusal(); ref != nil {
		writePlayRefusal(w, ref)
		return
	}
	status, paused, err := s.resumePlayback(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	// Accepting the Play is not the same as coming back. Measured on a Portable
	// (2026-08-11) with a paused network-library track: Pause reached
	// PAUSE_STATE, the Play answered without an error, and the speaker went to
	// INVALID_SOURCE and stayed silent. Nothing in the old handler could tell,
	// because it reported what the SOAP call returned and never asked the box.
	// So the answer goes out now and the box is watched afterwards.
	if status == "playing" {
		s.watchResume(paused)
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": status})
}

// resumePlayback issues the resume itself and reports the status for the reply.
// Split out so the settle check below runs with boxCmdMu RELEASED: the repair it
// may trigger recalls a preset slot, which takes that same lock.
//
// paused is what the speaker reported right before the Play, the item that
// is being resumed; the settle check uses it to tell a repair from a swap.
func (s *Server) resumePlayback(ctx context.Context) (status string, paused pausedItem, err error) {
	s.boxCmdMu.Lock()
	defer s.boxCmdMu.Unlock()
	// A user-initiated resume cancels the deliberate-stop intent so the guarded
	// auto-re-push is allowed again for the rest of the session; it also anchors
	// the standby-flip discriminator like any other explicit play (#419).
	s.NoteUserPlay()
	s.noteRequestedPlay()
	before := s.readBoxSnapshot(ctx)
	paused = s.pausedItemFor(before)
	// A native station paused by a remote key resumes with one too: the UPnP
	// Play would start STR's own idle transport instead, which on some chassis
	// yanks the box off the station it was paused on.
	if s.transportKeyFallbackFor(ctx, "PLAY", before.Source) {
		return "playing", paused, nil
	}
	// Spotify paused from STR continues where the room stopped hearing it (a
	// song skipped to during the pause from its start), on a fresh push of
	// the stream (spotify_pausekeep.go).
	if s.resumeSpotifyPauseLocked(ctx, paused) {
		return "playing", paused, nil
	}
	// A paused music file does not always survive a plain Play on the
	// speaker: in a state the speaker gets into it re-opens the file, discards
	// the answer as stale and sits in PLAYING with the position frozen. So a
	// paused file gets the plain Play first and is restarted at its paused
	// position only when the speaker's own evidence says it froze. See
	// resumefile.go.
	if s.resumePausedFileLocked(ctx) {
		return "playing", paused, nil
	}
	if err := s.renderer.Play(ctx); err != nil {
		if isWrongTransportState(err) {
			// The box is no longer in PAUSED. Re-push the last stream so the user
			// still gets audio (from the start for a finite track), but only when
			// that stream IS what was paused: a Spotify session started in the
			// Spotify app never becomes the record, so the record can be a
			// station from days ago (#2253).
			if lp := s.play.current(); lp != nil {
				if why := s.resumeRepairVeto(paused, nowPlayingSnapshot{}, lp); why != "" {
					s.logger.Info("resume: not re-pushing the last play, it is not what was paused",
						"reason", why, "title", lp.title)
					return "not_playing", paused, nil
				}
				if perr := s.renderer.PlayURLMime(ctx, lp.boxURL, lp.title, lp.art, lp.mime); perr == nil {
					return "playing", paused, nil
				}
			}
			return "not_playing", paused, nil
		}
		return "", paused, err
	}
	return "playing", paused, nil
}

// The settle window and step watchResume waits on live in resumeTiming
// (resume_standby.go): the tests shrink the window on the Server instead of
// sleeping through it.

// resumeReadNowPlaying and resumeRepair are seams, same reason as in
// hushforupload.go: the real reader reaches the firmware on a fixed port, so
// without them every test case would take the "unreadable" path and assert
// nothing. nil = production.
func (s *Server) resumeReadNowPlaying(ctx context.Context, host string) nowPlayingSnapshot {
	if s.resumeReadNowPlayingFn != nil {
		return s.resumeReadNowPlayingFn(ctx, host)
	}
	return fetchNowPlaying(ctx, host)
}

func (s *Server) resumeRepair(ctx context.Context) {
	if s.resumeRepairFn != nil {
		s.resumeRepairFn(ctx)
		return
	}
	s.repairResume(ctx)
}

// watchResume polls the speaker after a resume and repairs it if it never
// starts playing. Runs in the background so the caller's request is not held
// open for the settle window.
//
// The verdict is the state at the END of the window, not the first sign of
// life. A speaker that fails this way does not stay silent: it accepts the
// play, reports PLAY_STATE for a second or two, and only then drops to
// INVALID_SOURCE. Standing down on the first playing read therefore missed the
// exact failure it was written for (measured, twice, on a Portable). Waiting
// out the window costs a few seconds and also covers the opposite case, a slow
// re-attach that is still coming up.
//
// paused is the item the resume was for. The repair only ever puts THAT back:
// see resumeRepairVeto for what it refuses and why (#2253).
func (s *Server) watchResume(paused pausedItem) {
	startedAt := time.Now()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var last nowPlayingSnapshot
		playingSeen := 0
		times := s.resumeTimes()
		for deadline := time.Now().Add(times.settleWindow); time.Now().Before(deadline); {
			time.Sleep(times.settleStep)
			// The user changed their mind mid-window: their action wins, this
			// one is stale. Deliberately explicitStopAfter and NOT
			// userStoppedRecently: a speaker collapsing out of a resume emits a
			// STOP_STATE, which the broader signal counts as the user stopping,
			// so reading that here would stand down precisely when the repair is
			// needed. Measured on a Portable, and it is why the first version of
			// this watcher did nothing at all.
			if s.explicitStopAfter(startedAt) {
				return
			}
			last = s.resumeReadNowPlaying(ctx, s.boxHost)
			if isPlayingStatus(last.PlayStatus) {
				playingSeen++
			}
		}
		// A read taken while the speaker switches items (the Spotify app taking
		// over, a re-attach) has a source and no play state yet. That is not a
		// verdict, so the speaker gets a little longer to finish the switch.
		if !isPlayingStatus(last.PlayStatus) && isHandoverRead(last) {
			s.logger.Info("resume: the speaker is between two items, waiting for it to settle",
				"source", last.Source, "item", last.ItemName)
			for deadline := time.Now().Add(times.handoverGrace); isHandoverRead(last) && time.Now().Before(deadline); {
				time.Sleep(times.settleStep)
				if s.explicitStopAfter(startedAt) {
					return
				}
				last = s.resumeReadNowPlaying(ctx, s.boxHost)
			}
		}
		if isPlayingStatus(last.PlayStatus) {
			return
		}
		if why := s.resumeRepairVeto(paused, last, s.play.current()); why != "" {
			s.logger.Info("resume: the speaker is not playing what was resumed, leaving it alone",
				"reason", why, "source", last.Source, "playStatus", last.PlayStatus, "item", last.ItemName)
			return
		}
		s.logger.Warn("resume: the speaker did not hold the play, putting the content back",
			"source", last.Source, "playStatus", last.PlayStatus, "item", last.ItemName,
			"playingReadsBeforeItDropped", playingSeen)
		s.resumeRepair(ctx)
	}()
}

// repairResume puts back what the speaker was playing before the pause, using
// the same route the rest of STR trusts for that kind of content.
//
// A Spotify preset goes through the clean slot recall rather than a bare
// re-point: re-pointing the box at a live Ogg mid-stream hands it a stream with
// no headers where it expects a track boundary, which is the wedge the hardware
// skip path already learned to avoid. Anything else is the URL STR last pushed,
// so a library track continues from its start rather than not at all.
func (s *Server) repairResume(ctx context.Context) {
	lp := s.play.current()
	if lp == nil || lp.boxURL == "" {
		s.logger.Warn("resume repair: nothing recorded to put back")
		return
	}
	if strings.Contains(lp.boxURL, "spotify/stream") {
		if slot := slotFromSpotifyStreamURL(lp.boxURL); slot > 0 {
			s.logger.Info("resume repair: recalling the Spotify preset cleanly", "slot", slot)
			s.recallSlotClean(ctx, slot)
			return
		}
	}
	s.boxCmdMu.Lock()
	defer s.boxCmdMu.Unlock()
	at := s.pausePosition()
	s.logger.Info("resume repair: pushing the last item back", "title", lp.title, "seekTo", at.String())
	if err := s.renderer.PlayURLTrack(ctx, lp.boxURL, lp.title, lp.art, lp.mime, upnp.TrackMeta{
		Duration: s.queueTrackLength(),
		Seekable: isPlainHTTPURL(lp.boxURL) && lp.mime != "" && s.announceSeekable(lp.boxURL),
	}); err != nil {
		s.logger.Warn("resume repair: the re-push failed", "err", err, "title", lp.title)
		return
	}
	// The re-push starts the file from the beginning, which is not what the user
	// asked for: they paused in the middle. Seek back to where they were. Only
	// possible because the item now goes to the box as a finite, seekable file
	// (see upnp.TrackMeta); on anything without a position this is skipped, and a
	// refused seek is not fatal, the track simply plays from its start.
	if at <= 0 {
		return
	}
	if err := s.renderer.Seek(ctx, at); err != nil {
		s.logger.Warn("resume repair: the speaker refused the seek, playing from the start",
			"err", err, "seekTo", at.String())
		return
	}
	s.logger.Info("resume repair: continued where it was paused", "at", at.String())
}

// notePausePosition remembers how far into the current track the speaker was.
// Best-effort: radio and anything the box reports nothing for store a zero,
// which simply means a later repair does not seek.
func (s *Server) notePausePosition(ctx context.Context) {
	if s.renderer == nil {
		return
	}
	rctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	rel, _, ok := s.renderer.PositionInfo(rctx)
	// The speaker's syslog clock wins over RelTime while it is current, in
	// case RelTime stands on an older pause after a resume the speaker did by
	// itself (#830, not measured, see resumefile.go). Only when the renderer
	// has a position at all, so radio keeps whatever it reported before.
	fromLog := false
	if ok {
		if lp, fresh := s.logPlayPosition(audioOffsetFresh); fresh {
			rel, fromLog = lp, true
		}
	}
	s.pausePosMu.Lock()
	if ok {
		s.pausePos = rel
	} else {
		s.pausePos = 0
	}
	s.pausePosFromLog = fromLog
	s.pauseReqAt = time.Now()
	s.pausePosMu.Unlock()
}

func (s *Server) pausePosition() time.Duration {
	s.pausePosMu.Lock()
	defer s.pausePosMu.Unlock()
	return s.pausePos
}

// queueTrackLength is the length of the track the queue believes is playing, or
// zero outside a queue.
func (s *Server) queueTrackLength() time.Duration {
	s.queueMu.Lock()
	defer s.queueMu.Unlock()
	return s.queueTrackDur
}

// isWrongTransportState reports whether a UPnP AVTransport error was the
// box rejecting the action because the renderer is not in a state that
// allows it. Bose answers Pause/Stop with this when nothing is playing,
// using errorCode 501 and the text "Action request came in wrong state"
// (the AVTransport spec also defines 701 for the same situation).
func isWrongTransportState(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "wrong state") ||
		strings.Contains(msg, "<errorCode>501</errorCode>") ||
		strings.Contains(msg, "<errorCode>701</errorCode>")
}

func (s *Server) handleStop(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodPost) {
		return
	}
	if s.renderer == nil {
		http.Error(w, "renderer not configured", http.StatusServiceUnavailable)
		return
	}
	// Mark this as a deliberate stop BEFORE issuing it, so the disconnect the
	// stop triggers does not race the auto-re-push into restarting the stream.
	s.NoteUserStop()
	s.NoteExplicitStop()
	asked := time.Now()
	s.tellSpotifyUserStopped("stop")
	// Stop is the listener's acknowledgement: a "music server not responding"
	// line from an earlier queue end has done its job (#1890).
	s.clearQueueLastEnd("")
	// A stop ends any active library queue (no auto-advance after the user stops).
	s.stopQueue("stop was pressed")
	// Same as Pause: a station the speaker fetches itself is not on the UPnP
	// transport, so the stop has to go to the box's own player.
	var now nowPlayingSnapshot
	if s.boxHost != "" {
		now = s.readBoxSnapshot(r.Context())
	}
	sent := s.transportKeyFallbackFor(r.Context(), "STOP", now.Source)
	// A station that is still loading, or on its way, ignores this stop
	// (stopfollow.go).
	s.followStop("STOP", now, asked)
	if sent {
		// A CineMate that STR took away from the television goes back to
		// it (consoleinput.go, #2591). Stop only: the power button keeps
		// putting the speaker into standby.
		s.handBackConsoleInput()
		writeJSON(w, http.StatusOK, map[string]string{"status": "stopped"})
		return
	}
	if err := s.renderer.Stop(r.Context()); err != nil {
		// Same idempotent treatment as Pause: stopping an already-idle
		// box yields a "wrong state" UPnP fault that the user need not
		// see.
		if isWrongTransportState(err) {
			s.handBackConsoleInput()
			writeJSON(w, http.StatusOK, map[string]string{"status": "not_playing"})
			return
		}
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	// Verify the renderer actually stopped: a wedged renderer ACKs Stop yet
	// keeps playing (observed live on a Portable, 2026-07-10 - transport
	// stayed PLAYING while the source machine sat at INVALID_SOURCE). One
	// re-issued Stop, then an honest answer, so callers can escalate (reboot
	// hint) instead of trusting a blind 200.
	if state, ok := s.verifyRendererStopped(r.Context()); !ok {
		if why, off := s.stopTransportStale(r.Context()); off {
			s.logger.Info("stop: the UPnP transport still reports PLAYING but "+why+"; not a control wedge", "transportState", state)
			s.handBackConsoleInput()
			writeJSON(w, http.StatusOK, map[string]string{"status": "stopped"})
			return
		}
		s.logger.Warn("stop: renderer ignored Stop and keeps playing (control wedge, a reboot usually clears it)", "transportState", state)
		writeJSON(w, http.StatusOK, map[string]string{"status": "stopped", "renderer": "still-playing"})
		return
	}
	s.handBackConsoleInput()
	writeJSON(w, http.StatusOK, map[string]string{"status": "stopped"})
}

// stopTransportStale reports whether a transport that still says PLAYING
// after a Stop is only a stale reading, and why. The UPnP transport state is
// not updated when the speaker leaves playback through its own source
// machine: a speaker that went to STANDBY (switched off, or dropped there by
// a group dissolve) keeps answering PLAYING on :8091. Field case (ST10 + ST30,
// agent v1.16.0, 2026-12-12): a group was dissolved, the speaker had already
// gone to STANDBY, and the stop sent 3 s later was reported as a control
// wedge. A speaker that is simply off is never wedged.
//
// The speaker's own now_playing decides: STANDBY is off. Right after a zone
// change the transport may still carry the group's stream, so a speaker that
// left a group moments ago and does not report itself as playing is not
// judged either. An unreadable speaker keeps the wedge verdict.
func (s *Server) stopTransportStale(ctx context.Context) (string, bool) {
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	np, err := s.readBoxNow(rctx)
	if err != nil || np == nil {
		return "", false
	}
	if np.IsStandby() {
		return "the speaker is in standby", true
	}
	if changed, age := s.zoneJustChanged(); changed && !np.IsPlaying() {
		status := np.Status()
		if status == "" {
			status = "no play state"
		}
		return "the speaker left or changed a group " + age.Round(time.Second).String() +
			" ago and itself reports " + status, true
	}
	return "", false
}

// verifyRendererStopped polls the renderer's transport state briefly after a
// Stop, re-issuing the Stop once if it still reports PLAYING. Returns the
// last observed state and whether the renderer left PLAYING. Best-effort: an
// unreadable state counts as stopped (no false alarms on boxes whose
// GetTransportInfo is flaky).
func (s *Server) verifyRendererStopped(ctx context.Context) (string, bool) {
	retried := false
	state := ""
	for i := 0; i < 4; i++ {
		time.Sleep(600 * time.Millisecond)
		tctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		st, err := s.renderer.TransportState(tctx)
		cancel()
		if err != nil {
			return state, true
		}
		state = st
		if st != "PLAYING" {
			return st, true
		}
		if !retried {
			retried = true
			sctx, cancel := context.WithTimeout(ctx, 4*time.Second)
			_ = s.renderer.Stop(sctx)
			cancel()
		}
	}
	return state, false
}
