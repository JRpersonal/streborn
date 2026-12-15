// Carrying on with the music after the memory guard restarted the speaker.
//
// The firmware keeps memory for as long as one stream plays without a break
// (docs/FIRMWARE-NOTES.md, "Per-logical-stream retention"), and STR's memory
// guard (cmd/agent/sysmon.go) restarts a speaker that is about to run out,
// even while it plays, because a controlled restart beats the firmware's own
// crash. Its comment promised "controlled reboot + auto-resume", but nothing
// resumed: an ST20 playing one hour-long concert file from a router's media
// server (FW 27.0.6, v1.18.0, field bundle of 2026-12-15) drained from 38 MB
// to 3.9 MB, the guard restarted it, the speaker came back in standby, and
// Play started the concert from its beginning.
//
// The update resume (resume_update.go) already does everything a restart
// needs: a small marker on the NAND, written right before the restart and
// used once when the firmware connects to the new agent; the clock, age,
// crash-loop, "somebody chose something else" and group checks; the wake; and
// the level held at or below where it was. The memory guard writes that same
// marker with Why = restartWhyMemory, so all of it applies. Two things are
// new:
//
//   - A music file played on its own continues where it was. The marker
//     carries the file's position and length; the resume hands the file over
//     again, silent until the Seek(REL_TIME) lands a few seconds before that
//     position (the Stop/Play/Seek shape measured on FW 27.0.6, resumefile.go),
//     and arms the file's end watch again, which times the track from the jump
//     and repairs a server that cannot follow it (seekfail.go).
//   - A deliberate stop or power-off in the minute between the guard's
//     decision and the actual restart cancels the marker: the firmware keeps
//     playing until the reboot reaches it, and that is a choice to respect.

package webui

import (
	"context"
	"time"

	"github.com/JRpersonal/streborn/internal/upnp"
)

// restartWhyMemory marks a resume marker the memory guard wrote.
const restartWhyMemory = "memory"

// restartResumeMaxAge is how old a memory-guard marker may be and still bring
// the music back. A restart takes one to two minutes (field: 2 min 2 s from
// the guard's line to the new agent); anything far older is a speaker that
// was unplugged or stayed down, and music starting by itself then surprises.
const restartResumeMaxAge = 10 * time.Minute

// restartRewind is how far before the saved position the file continues, so
// the listener hears the last seconds again rather than miss some.
const restartRewind = 5 * time.Second

// label names the resume in log lines.
func (m updateResumeMarker) label() string {
	if m.Why == restartWhyMemory {
		return "resume after memory restart"
	}
	return "resume after update"
}

// restartFilePosition reports where a music file played on its own stands,
// from the speaker's now_playing, when that is worth carrying across a
// restart: the speaker plays it over UPnP, it is the file on record (a plain
// http URL of a media server, not STR's own stream proxy, not Spotify), no
// folder is running, and the speaker knows both its length and a position
// past the rewind. ok is false for a station and for anything unknown, which
// then starts again the way the update resume starts a station.
func restartFilePosition(np nowPlayingSnapshot, last lastPlayInfo, queueActive bool) (pos, dur time.Duration, ok bool) {
	switch {
	case queueActive, np.Source != "UPNP", !isPlayingStatus(np.PlayStatus):
		return 0, 0, false
	case !isPlainHTTPURL(last.boxURL), isOwnProxyURL(last.boxURL), isSpotifyBoxURL(last.boxURL):
		return 0, 0, false
	case foreignFileLocation(np.Location, last.boxURL):
		return 0, 0, false
	case np.Total <= 0 || np.Position <= restartRewind || np.Position > np.Total:
		return 0, 0, false
	}
	return np.Position, np.Total, true
}

// restartSeekTarget is where a file continues after the restart: the saved
// position less the rewind, never before its start.
func restartSeekTarget(posSec int) time.Duration {
	at := time.Duration(posSec)*time.Second - restartRewind
	if at < 0 {
		return 0
	}
	return at
}

// PlanRestartResume runs right before the memory guard restarts the speaker.
// When the speaker plays something STR started, it writes the resume marker
// (with the position of a file played on its own), so the agent that starts
// after the restart carries on with it. It reports whether a marker was
// written; every outcome is one log line. Best-effort: a failure only means
// the speaker stays silent after the restart, as before.
func (s *Server) PlanRestartResume() bool {
	fx := s.updateResumeEffects()
	np := fx.nowPlaying()
	in := updateResumeInput{np: np, now: fx.now(), follower: fx.follower}
	in.last, in.hasLast = s.play.snapshot()
	reason := updateResumeSkipReason(in)
	if reason == "" && np.Source == "UPNP" && np.Total > 0 && foreignFileLocation(np.Location, in.last.boxURL) {
		// A finite track that is not the file on record: another app's
		// play from the same media server, which STR cannot name.
		reason = "the speaker is playing a file STR did not start"
	}
	if reason != "" {
		s.logger.Info("resume after memory restart: the speaker will not be started again after this restart", "reason", reason)
		s.dropUpdateResumeMarker()
		return false
	}
	m := &updateResumeMarker{BoxURL: in.last.boxURL, PlayTS: in.last.ts, Volume: -1, Why: restartWhyMemory}
	if v, ok := fx.volume(); ok {
		m.Volume = v
	}
	if pos, dur, ok := restartFilePosition(np, in.last, s.queue != nil && s.queue.isActive()); ok {
		m.PosSec, m.DurSec = int(pos/time.Second), int(dur/time.Second)
	}
	if !s.writeUpdateResumeMarker(m) {
		return false // logged there
	}
	s.updResume.mu.Lock()
	s.updResume.restartPlanned = true
	s.updResume.mu.Unlock()
	if m.PosSec > 0 {
		s.logger.Info("resume after memory restart: the file continues where it is now", "posSec", m.PosSec, "durSec", m.DurSec)
	}
	return true
}

// CancelRestartResume removes a memory-guard marker this agent wrote, for a
// restart that did not happen after all.
func (s *Server) CancelRestartResume(why string) {
	st := &s.updResume
	st.mu.Lock()
	planned := st.restartPlanned
	st.restartPlanned = false
	st.mu.Unlock()
	if !planned {
		return
	}
	s.dropUpdateResumeMarker()
	s.logger.Info("resume after memory restart: called off, the speaker stays silent after the restart", "why", why)
}

// pushRestartFile starts the file on record again after a memory restart and
// continues it at the marker's position. A firmware that started the same
// file by itself on waking (from its beginning) only gets the Seek; a speaker
// busy with anything else is left alone (done). The caller (pushUpdateResume)
// has checked the renderer; this takes boxCmdMu itself.
func (s *Server) pushRestartFile(m updateResumeMarker) (done bool, err error) {
	s.boxCmdMu.Lock()
	defer s.boxCmdMu.Unlock()
	cur := s.play.current()
	if updateResumeSuperseded(m, cur) {
		return false, errUpdateResumeSuperseded
	}
	tr := singleTrack{boxURL: cur.boxURL, title: cur.title, art: cur.art, mime: cur.mime,
		artist: cur.artist, album: cur.album, dur: time.Duration(m.DurSec) * time.Second}
	if tr.dur > 0 {
		tr.meta = upnp.TrackMeta{Duration: tr.dur, Seekable: s.announceSeekable(tr.boxURL)}
	}
	np := s.updateResumeEffects().nowPlaying()
	selfStarted := np.Source == "UPNP" && isPlayingStatus(np.PlayStatus) &&
		np.Location != "" && !foreignFileLocation(np.Location, tr.boxURL)
	if !selfStarted && (isPlayingStatus(np.PlayStatus) || np.PlayStatus == "PAUSE_STATE") {
		return true, nil
	}
	// Counted and persisted before the push, like every automatic resume:
	// if this file takes the speaker down, the next boot knows (#381).
	s.noteAutoResumeAttempt()
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	at := restartSeekTarget(m.PosSec)
	unmute := func(bool) {}
	if at > 0 {
		unmute = s.muteForFileRestart(ctx, tr.title)
	}
	seeked := false
	defer func() { unmute(seeked) }()
	if !selfStarted {
		if err := s.playTrackWithWrongStateRepair(ctx, tr.boxURL, tr.title, tr.art, tr.mime, tr.meta); err != nil {
			return false, err
		}
	}
	gen := s.RecallGeneration()
	if at > 0 {
		times := s.fileResumeTimes()
		time.Sleep(times.seekDelay)
		err := s.renderer.Seek(ctx, at)
		if err != nil {
			time.Sleep(times.seekRetry)
			err = s.renderer.Seek(ctx, at)
		}
		if err != nil {
			s.logger.Warn("resume after memory restart: the speaker refused the jump, the file plays from its start",
				"title", tr.title, "at", at.String(), "err", err)
		} else {
			seeked = true
			// The end watch times the file from here, and a drop right after
			// this jump is a server that cannot follow one (seekfail.go).
			s.userSeek.record(userSeekNote{at: time.Now(), pos: at, fileGen: gen, repair: true})
		}
	}
	s.armSingleTrackEnd(tr, gen)
	s.logger.Info("resume after memory restart: the file continues", "title", tr.title,
		"atSec", int(at/time.Second), "seeked", seeked, "startedBySpeaker", selfStarted)
	return false, nil
}
