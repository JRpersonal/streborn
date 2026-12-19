package webui

import (
	"context"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/JRpersonal/streborn/internal/upnp"
)

// A single library track played on its own never ended.
//
// The Bose box emits no native "track finished" event, and on a finite file it
// finishes the bytes and then sits in PLAY_STATE with its position frozen at
// the end instead of reporting STOP (#380). A FOLDER survives that, because the
// queue watcher polls and calls the end itself. A lone track had nothing
// watching it at all: handlePlay stops the queue by design, so the app, the
// remote and the speaker's own display all kept showing it playing until the
// auto-off timer cut in twenty minutes later.
//
// Reported on a 2:07 track that the app still showed playing six and a half
// minutes on (#844). The reply that thread got explained a MIME-less track
// going through the stream proxy, which was a different play: this one went
// direct, as audio/x-flac, and stalled for this reason instead.
//
// So give the lone track the same end detection the queue has, without giving
// it a queue: no queue state, no transport controls, no queue card. It reuses
// the queue watcher's own primitives, which are the vetted ones, and it stops
// the box rather than advancing.
//
// It runs only while one finite file plays and exits when that file ends, so it
// adds no standing timer to a box that is idle or on radio.

// singleTrackMaxWatch caps the whole watch. A track longer than this is
// unusual enough (a DJ set, an audiobook chapter) that guessing its end is
// worse than leaving it alone, and the cap means a stuck poll can never leave
// a goroutine reading the box forever.
const singleTrackMaxWatch = 3 * time.Hour

// singleTrack is what the end watch needs to know about the file it watches:
// enough to recognise its end, and enough to play it once more when the
// speaker's sticky repeat mode is "one" or "all".
type singleTrack struct {
	boxURL string // the URL the box was handed (direct: the media server's own)
	title  string
	art    string
	mime   string
	meta   upnp.TrackMeta
	dur    time.Duration // the length the caller knew, 0 when unknown
	// claimedLength: dur is a length stored on a key (or learned, or guessed)
	// and was not read from the file for this play. The speaker echoes the
	// length it is handed back as its own total, so a position at that total
	// is no proof of the end while it still climbs: a file replaced under the
	// same URL was cut at the old length every night (librarykey.go).
	claimedLength bool
	// artist and album are what the start of the play named for the file (the
	// client's request, or the key it was recalled from), "" when it named
	// none. Only reported back to clients (loneFileInfo); the speaker is
	// never handed them.
	artist string
	album  string
}

// armSingleTrackEnd watches one directly played file and stops the box when it
// reaches its end, or plays it again when repeat is on. gen is the recall
// generation of this play: any newer play supersedes this watch immediately.
func (s *Server) armSingleTrackEnd(tr singleTrack, gen uint64) {
	if s.renderer == nil {
		return
	}
	s.noteActiveFile(tr, gen)
	go s.watchSingleTrackEnd(tr, gen)
}

// Repeat one for a lone track (#1065, Issue 5).
//
// The repeat toggle on the Library screen is sticky on the SPEAKER: it lands in
// the play-mode file (playmode.go) whether or not a folder is playing. A folder
// honoured "repeat one" through the queue, but a single track is deliberately
// played without a queue, and its end watch stopped the box unconditionally. So
// a reporter who set "repeat one" and clicked one track got one play, then the
// SoundTouch light went amber and silence (her workaround was the Bose app's
// own repeat). The watch now asks the sticky mode at each natural end.
//
// Both "one" and "all" repeat a lone track. "all" used to be left to folders,
// so a single track stopped at its end with the repeat button lit, and a user
// with the toggle on "all" read that as repeat not working (mail, Portable and
// ST30, 2026-10-28). A lone track is a list of one, and "all" wraps a list.
func (s *Server) singleTrackRepeats() bool {
	_, rep, ok := s.loadPlayMode()
	return ok && rep != repeatOff
}

// replaySingleTrack plays the same file again when repeat is on. It re-checks,
// under boxCmdMu, that nothing newer took the box while the end was being
// detected, the same way the queue's advance does. It returns the generation
// of the new play, which the watch continues under.
func (s *Server) replaySingleTrack(tr singleTrack, gen uint64) (uint64, bool) {
	s.boxCmdMu.Lock()
	defer s.boxCmdMu.Unlock()
	if s.RecallGeneration() != gen || s.queue.isActive() || s.userStoppedRecently() {
		return 0, false
	}
	s.ClearUserStop()
	if err := s.renderer.PlayURLTrack(s.queueCtx(), tr.boxURL, tr.title, tr.art, tr.mime, tr.meta); err != nil {
		s.logger.Warn("single track: repeat could not start the track again", "title", tr.title, "err", err)
		return 0, false
	}
	newGen := s.setLastPlayFile(tr)
	s.logger.Info("single track: repeat is on, playing it again", "title", tr.title)
	return newGen, true
}

// retrySingleTrackStart wakes the speaker and hands it the file once more,
// for a play the speaker never started (#1322). A Wave left on its own source
// before it went to standby took STR's wake and push, never activated the
// stream, and dropped back to standby 30 s later: the app said "playing", the
// room stayed silent. The second wake reached the speaker every time in that
// bundle, so one more try is what the user would have done by hand.
//
// It re-checks, under boxCmdMu, that nothing newer took the box, that nobody
// stopped it, and that no key was pressed on the speaker since the play began
// (a key press is the listener choosing something else). It returns the new
// play's generation.
func (s *Server) retrySingleTrackStart(tr singleTrack, gen uint64, playStart time.Time, why string) (uint64, bool) {
	s.boxCmdMu.Lock()
	defer s.boxCmdMu.Unlock()
	if s.RecallGeneration() != gen || s.queue.isActive() || s.userStoppedRecently() {
		return 0, false
	}
	if s.userActivityFn != nil && s.userActivityFn().After(playStart) {
		s.logger.Info("single track: not retrying the start, a key was pressed on the speaker meanwhile",
			"title", tr.title)
		return 0, false
	}
	s.logger.Info("single track: waking the speaker and handing the track over once more",
		"title", tr.title, "why", why, "waitedSec", int(time.Since(playStart).Seconds()))
	ctx := s.queueCtx()
	s.ensureBoxReady(ctx)
	s.ClearUserStop()
	if err := s.playTrackWithWrongStateRepair(ctx, tr.boxURL, tr.title, tr.art, tr.mime, tr.meta); err != nil {
		s.logger.Warn("single track: the second start failed too", "title", tr.title, "err", err)
		return 0, false
	}
	return s.setLastPlayFile(tr), true
}

// midFileDropReplayGap bounds the mid-file drop repair to one per this much
// play, so a file or server that keeps failing ends the watch as before.
const midFileDropReplayGap = 5 * time.Minute

// midFileDropMargin is how far from either end of the file a drop has to be
// to count as mid-file: near the start a plain retry is the same thing, and
// near the end the file was as good as over.
const midFileDropMargin = 30 * time.Second

// midFileDrop reports whether a drop at pos of a file of length end is worth
// continuing: the length is known and the position is well inside it.
func midFileDrop(pos, end time.Duration) bool {
	return end > 0 && pos >= midFileDropMargin && end-pos >= midFileDropMargin
}

// replayFileAfterDrop hands a lone file that the speaker dropped in its middle
// over again and continues it a few seconds before where it was. It re-checks
// under boxCmdMu that nothing newer took the speaker, nobody stopped it, no
// key was pressed on it since the file last played on (since), and it is not
// busy with anything else. It returns the new play's generation, where the file
// continues (0: its start, when the speaker refused the jump) and whether it
// was handed over again.
func (s *Server) replayFileAfterDrop(tr singleTrack, gen uint64, pos time.Duration, since time.Time) (uint64, time.Duration, bool) {
	// The Wi-Fi outage that dropped the file may not be over yet: a hand-over
	// before its media server answers again only earns the same drop, and the
	// repair is spent (queuemiddrop.go).
	wanted := func() bool {
		return s.RecallGeneration() == gen && !s.queue.isActive() && !s.userStoppedRecently()
	}
	if up, _ := s.waitTrackServer("single track", tr.title, tr.boxURL, s.resumeTimes().netWaitCap, wanted); !up {
		return 0, 0, false
	}
	s.boxCmdMu.Lock()
	defer s.boxCmdMu.Unlock()
	if s.RecallGeneration() != gen || s.queue.isActive() || s.userStoppedRecently() {
		return 0, 0, false
	}
	if s.userActivityFn != nil && s.userActivityFn().After(since) {
		s.logger.Info("single track: not continuing the dropped file, a key was pressed on the speaker meanwhile", "title", tr.title)
		return 0, 0, false
	}
	if standby, busy := s.boxPlayState(); standby || busy {
		s.logger.Info("single track: not continuing the dropped file, the speaker is off or plays something else",
			"title", tr.title, "standby", standby)
		return 0, 0, false
	}
	at, noJump := s.dropContinueAt(tr.boxURL, pos)
	attrs := []any{"title", tr.title, "posSec", int(pos.Seconds()), "atSec", int(at.Seconds())}
	if noJump != "" {
		attrs = append(attrs, "fromStartBecause", noJump)
	}
	s.logger.Warn("single track: the speaker dropped the file in its middle, handing it over again to continue where it was", attrs...)
	ctx, cancel := context.WithTimeout(context.WithoutCancel(s.queueCtx()), 25*time.Second)
	defer cancel()
	times := s.fileResumeTimes()
	unmute := func(bool) {}
	if at > 0 {
		unmute = s.muteForFileRestart(ctx, tr.title)
	}
	seeked := false
	defer func() { unmute(seeked) }()
	s.ClearUserStop()
	meta := tr.meta
	meta.Seekable = s.announceSeekable(tr.boxURL)
	err := s.playTrackWithWrongStateRepair(ctx, tr.boxURL, tr.title, tr.art, tr.mime, meta)
	if err != nil {
		// The Wi-Fi that dropped the file may need a moment more.
		time.Sleep(times.seekDelay)
		err = s.playTrackWithWrongStateRepair(ctx, tr.boxURL, tr.title, tr.art, tr.mime, meta)
	}
	if err != nil {
		s.logger.Warn("single track: handing the dropped file over again failed", "title", tr.title, "err", err)
		return 0, 0, false
	}
	newGen := s.setLastPlayFile(tr)
	if at <= 0 {
		s.logger.Info("single track: the dropped file plays again from its start", "title", tr.title)
		return newGen, 0, true
	}
	time.Sleep(times.seekDelay)
	err = s.renderer.Seek(ctx, at)
	if err != nil {
		time.Sleep(times.seekRetry)
		err = s.renderer.Seek(ctx, at)
	}
	if err != nil {
		s.logger.Warn("single track: the speaker refused the jump back, the file plays from its start",
			"title", tr.title, "at", at.String(), "err", err)
		return newGen, 0, true
	}
	seeked = true
	s.logger.Info("single track: the dropped file continues where it was", "title", tr.title, "at", at.String())
	return newGen, at, true
}

// dropSince is the moment a key press counts against the mid-file repair
// from: the last poll that saw the file play on, or one poll back. A volume
// key pressed half an hour into the file is no choice against it.
func dropSince(lastPosAt time.Time, poll time.Duration) time.Time {
	if !lastPosAt.IsZero() {
		return lastPosAt
	}
	return time.Now().Add(-poll)
}

func (s *Server) watchSingleTrackEnd(tr singleTrack, gen uint64) {
	// gen moves with every replay and start retry; the record is marked under
	// the generation the watch ended on.
	defer func() { s.noteFileWatchEnded(gen) }()
	for {
		ended, cur := s.watchOneSingleTrackPlay(tr, gen)
		if !ended {
			return
		}
		gen = cur
		if !s.singleTrackRepeats() {
			return
		}
		next, ok := s.replaySingleTrack(tr, gen)
		if !ok {
			return
		}
		gen = next
		s.noteActiveFile(tr, gen)
	}
}

// watchOneSingleTrackPlay watches one play of the file to its end. It returns
// true when the track ended naturally and repeat may play it again, false
// when the watch ended for any other reason or the box was stopped for good,
// plus the generation the play ended under (a start retry makes a new one).
func (s *Server) watchOneSingleTrackPlay(tr singleTrack, gen uint64) (bool, uint64) {
	ctx, cancel := context.WithTimeout(s.queueCtx(), singleTrackMaxWatch)
	defer cancel()
	qt := s.queueTimes()
	ticker := time.NewTicker(qt.pollInterval)
	defer ticker.Stop()

	title := tr.title
	start := time.Now()
	// firstStart stays at the first push: a start retry resets start, but a
	// refusal is judged over the whole attempt (singletrackrefusal.go).
	firstStart := start
	var (
		lastPos   time.Duration
		lastPosAt time.Time
		obsTotal  time.Duration
		sawPlay   bool
		// retried: the one start retry this play gets has been used.
		retried bool
		// ranAhead: the position was once further than the box can have
		// played since the push (positionRunsAhead); logged once per play.
		ranAhead bool
		// staleHeld: the frozen-position net is being held because the
		// speaker still plays under a stale URL id (frozenButPlaying); logged
		// once per hold.
		staleHeld bool
		// resume: recognises a resume the firmware froze (resumefile.go).
		resume = fileResumeWatch{endEpsilon: qt.endEpsilon, freezeAfter: s.fileResumeTimes().freezeAfter}
		// logPausedAt is this pause's position from the speaker's syslog
		// clock (zero when the pause had none): a later poll of the same
		// pause must not overwrite it with RelTime, and the repair seeks to
		// it. Only while the watch still holds this pause (resume.pausedSeen).
		logPausedAt time.Duration
		// pausedSince is the first poll of the current pause. The end nets
		// time the track from start, so the pause must not count: when the
		// play goes on, start moves forward by the pause. A restart used to
		// re-anchor start after every pause on the speakers that freeze; a
		// resume that needs none (the speaker's own, or a plain Play that
		// worked) has to get the same, or a long pause cuts the track short
		// by its own length once the position stops climbing in now_playing.
		pausedSince time.Time
		// resumeUnmoved: the play came back from a pause and its position has
		// not climbed past the paused second since. Where the listener paused
		// says nothing about where the file ends (see resumeFreezeClock).
		resumeUnmoved bool
		// seekSeen and seekAt: the last jump of the listener this watch
		// applied, and when it happened (seek.go).
		seekSeen uint64
		seekAt   time.Time
		// seekDropped: the jump a dropped source is blamed on (seekfail.go),
		// zero when none. seekReplayed: this play was already handed over
		// again for it, so a second drop is not.
		seekDropped  seekDrop
		seekReplayed bool
		// dropReplayedAt: when this watch last handed the file over again
		// after the speaker dropped it mid-file (replayFileAfterDrop).
		dropReplayedAt time.Time
	)
	for {
		select {
		case <-ctx.Done():
			return false, gen
		case <-ticker.C:
		}
		// Anything newer wins: another track, a preset key, a station, a
		// hardware recall. They all bump the recall generation, and stopping
		// the box now would stop THEIR audio.
		if s.RecallGeneration() != gen {
			s.logger.Debug("single track: a newer play superseded the end watch", "title", title)
			return false, gen
		}
		if s.queue.isActive() {
			// A folder started meanwhile owns the box; its watcher is the one
			// that should call the end.
			return false, gen
		}
		// STR is restarting the file at its paused position: the Stop and the
		// position near zero on the way are not the track ending.
		// The position starts over from where the restart seeks to, so the
		// end nets measure from there too.
		if s.fileRestarting() {
			resume.restarted()
			lastPos, lastPosAt, ranAhead = 0, time.Time{}, false
			start = time.Now().Add(-s.pausePosition())
			pausedSince, resumeUnmoved = time.Time{}, false
			continue
		}
		// The listener jumped inside the track (seek.go). The track's clock and
		// the highest position start over from where the jump landed, or a jump
		// back would end the track early by the distance jumped and a jump
		// forward would read as a position running ahead of real time.
		if sk, ok := s.userSeek.after(seekSeen); ok {
			seekSeen = sk.seq
			if !sk.queue && sk.fileGen == gen {
				seekAt = sk.at
				seekDropped, seekReplayed = seekDrop{at: sk.at, from: sk.from, to: sk.pos, repair: sk.repair}, false
				start = sk.at.Add(-sk.pos)
				lastPos, lastPosAt, ranAhead = sk.pos, sk.at, false
				pausedSince, resumeUnmoved = time.Time{}, false
				resume.jumped()
				s.logger.Debug("single track: the listener jumped inside the track, timing its end from there",
					"title", title, "toSec", int(sk.pos.Seconds()))
			}
		}
		// Right after a jump the speaker re-opens the file; what it reports
		// in that moment is not the track's state.
		if !seekAt.IsZero() && time.Since(seekAt) < s.seekQuietTime() {
			continue
		}
		// A pause from the app records a user stop as well, but the file stays
		// loaded and will be resumed: keep watching, or the freeze after the
		// resume and the end of the track both go unnoticed.
		if s.userStoppedRecently() && !s.pausedNotStopped() {
			return false, gen
		}

		ps, pos, total, standby, tornDown, _, loc := s.pollNowPlayingAt()
		if standby {
			// Powered off mid-track. Never a track end, and STR must not send
			// anything to a sleeping box (#219).
			return false, gen
		}
		// The pause's own time leaves the track's clock (see pausedSince).
		if ps == "PAUSE_STATE" {
			if pausedSince.IsZero() {
				pausedSince = time.Now()
			}
		} else if !pausedSince.IsZero() {
			start = start.Add(time.Since(pausedSince))
			pausedSince = time.Time{}
			lastPosAt, resumeUnmoved = resumeFreezeClock(lastPosAt)
		}
		if tornDown && !sawPlay && !retried && time.Since(start) < qt.stallTimeout {
			// Not started yet, and the source reads torn down: on a speaker
			// that is still switching away from its own source on the way to
			// the stream that is a transition, not a refusal (#1322). The
			// stall branch below decides once the start has had its time.
			continue
		}
		if tornDown && !sawPlay && !retried {
			if next, ok := s.retrySingleTrackStart(tr, gen, start, "the speaker dropped the track before it started"); ok {
				gen, start, retried = next, time.Now(), true
				lastPos, lastPosAt, ranAhead, resumeUnmoved = 0, time.Time{}, false, false
				s.noteActiveFile(tr, gen)
				continue
			}
		}
		if tornDown && !seekReplayed && seekDropApplies(seekDropped, time.Now()) {
			// Dropped right after the listener's jump: the media server could
			// not follow it, the file is not dead (seekfail.go).
			seekReplayed = true
			next, at, ok := s.replayFileAfterFailedSeek(tr, gen, seekDropped)
			if ok {
				tr.meta.Seekable = s.announceSeekable(tr.boxURL)
				gen = next
				s.noteActiveFile(tr, gen)
				now := time.Now()
				seekAt, start = now, now.Add(-at)
				lastPos, lastPosAt, ranAhead, resumeUnmoved = at, now, false, false
				pausedSince = time.Time{}
				resume.jumped()
				// A drop after the repair's own jump plays the file from its
				// start; a drop after that ends the watch.
				seekDropped, seekReplayed = seekDrop{}, false
				if at > 0 {
					seekDropped = seekDrop{at: now, to: at, repair: true}
				}
				continue
			}
			s.logger.Info("single track: the file dropped after a jump was not handed over again", "title", title)
		}
		if tornDown && sawPlay && midFileDrop(lastPos, max(tr.dur, obsTotal)) &&
			(dropReplayedAt.IsZero() || time.Since(dropReplayedAt) >= midFileDropReplayGap) {
			// Dropped in the middle of the file, after it played: a short
			// Wi-Fi outage does this (field, ST20, 2026-12-15: a 3 s outage
			// ended a concert file at 37:15, and Play started it from 0:00).
			// The file is handed over again and continues where it was.
			dropReplayedAt = time.Now()
			if next, at, ok := s.replayFileAfterDrop(tr, gen, lastPos, dropSince(lastPosAt, qt.pollInterval)); ok {
				gen = next
				s.noteActiveFile(tr, gen)
				now := time.Now()
				seekAt, start = now, now.Add(-at)
				lastPos, lastPosAt, ranAhead, resumeUnmoved = at, now, false, false
				pausedSince = time.Time{}
				resume.jumped()
				// A drop right after this jump is a server that cannot follow
				// one (seekfail.go): the file then plays from its start.
				seekDropped, seekReplayed = seekDrop{}, false
				if at > 0 {
					seekDropped = seekDrop{at: now, to: at, repair: true}
				}
				continue
			}
		}
		if tornDown {
			// The box dropped the source instead of playing. Same shape as the
			// queue case: nothing was heard, and waiting out the rest of the
			// track's nominal length would just be silence with a ticking
			// progress bar. There is no next track here, so end the watch.
			if sawPlay {
				s.logger.Info("single track: the speaker dropped the track while it played, ending the watch",
					"title", title, "posSec", int(lastPos.Seconds()))
			} else {
				s.logger.Info("single track: the speaker dropped the track without playing it, ending the watch")
			}
			s.demoteCustomFile(tr.boxURL, "the speaker dropped the source", time.Since(start))
			s.noteSingleTrackRefused(title, firstStart)
			return false, gen
		}
		// PLAY_STATE only counts when the speaker reports OUR file. A speaker
		// that took the push and ignored it (the following half of a stereo
		// pair did exactly that) reports the audio it already had, position
		// and all: the watch read it as our track, learned a 120 s length from
		// it, and stopped the speaker on that (mail, 2026-10-26).
		if (ps == "PLAY_STATE" || ps == "BUFFERING_STATE") && foreignFileLocation(loc, tr.boxURL) {
			if sawPlay {
				// Ours played, and now something else does. Whatever took
				// over is not ours to stop.
				s.logger.Info("single track: the speaker now plays something else, ending the watch",
					"title", title, "location", loc)
				return false, gen
			}
			if time.Since(start) >= qt.stallTimeout {
				if !retried {
					if next, ok := s.retrySingleTrackStart(tr, gen, start, "the speaker kept playing other audio"); ok {
						gen, start, retried = next, time.Now(), true
						s.noteActiveFile(tr, gen)
						continue
					}
				}
				s.logger.Info("single track: the speaker never played the track, it reports other audio; dropping the end watch",
					"title", title, "location", loc)
				return false, gen
			}
			continue
		}
		if total > obsTotal {
			obsTotal = total
		}
		end := tr.dur
		if obsTotal > end {
			end = obsTotal
		}

		// A resume the firmware froze: PLAY_STATE after a pause with the
		// position standing still. Only for a file STR can seek in.
		if fileSeekable(tr) || obsTotal > 0 {
			if ps == "PAUSE_STATE" {
				// The speaker's syslog clock is the paused position while its
				// last line is recent enough to be this pause's (one poll plus
				// the line's own second), in case RelTime still stands on an
				// older pause after a resume the speaker did by itself (#830,
				// not measured, see resumefile.go). Once taken it holds for the
				// rest of this pause, when the lines have stopped coming.
				if lp, fresh := s.logPlayPosition(qt.pollInterval + audioOffsetFresh); fresh {
					logPausedAt = lp
					s.notePausedAtFrom(lp, true)
				} else if logPausedAt == 0 {
					s.notePausedAt(pos)
				}
			}
			// A stale-URL line after the last time the file moved belongs to
			// this resume.
			since := resume.lastMoveAt
			if since.IsZero() {
				since = start
			}
			step := resume.observe(fileResumeObs{status: ps, pos: pos, end: end, now: time.Now(),
				pauseHint: s.pauseHintSince(resume.lastMoveAt)})
			if !resume.pausedSeen {
				logPausedAt = 0
			}
			if step.repair {
				at := step.at
				if logPausedAt > 0 {
					at = logPausedAt
				}
				s.repairFrozenFileResume(tr, gen, at, since)
				resume.restarted()
				logPausedAt = 0
				continue
			}
			if step.hold {
				s.logger.Debug("single track: position not moving after a pause, watching the resume",
					"title", title, "posSec", int(pos.Seconds()))
				continue
			}
		}

		switch ps {
		case "PLAY_STATE", "BUFFERING_STATE":
			sawPlay = true
			if pos > lastPos {
				lastPos = pos
				lastPosAt = time.Now()
				resumeUnmoved = false
				if !ranAhead && qt.positionRunsAhead(pos, time.Since(start)) {
					ranAhead = true
					s.logger.Info("single track: position runs ahead of real time, not timing the end by it",
						"title", title, "posSec", int(pos.Seconds()),
						"elapsedSec", int(time.Since(start).Seconds()), "trackSec", int(end.Seconds()))
				}
			}
			// Falls through to the nets below: a box frozen in PLAY_STATE at
			// EOF is the whole reason this exists.
		case "PAUSE_STATE":
			continue // paused: the wall clock must not run on
		case "STOP_STATE":
			if !sawPlay {
				continue // has not started yet
			}
			// The box stopped by itself at the end, so there is nothing to
			// stop. With repeat on the caller plays it again. Otherwise mark it
			// as an end, so the auto re-push does not treat the silence as a
			// dropped stream and start the track over.
			s.logger.Info("single track: the box reported the track stopped", "title", title,
				"posSec", int(lastPos.Seconds()), "trackSec", int(end.Seconds()))
			if end > 0 && lastPos < end-qt.endEpsilon {
				// Stopped by itself long before the end: the speaker did not
				// take the file directly.
				s.demoteCustomFile(tr.boxURL, "the speaker stopped long before the end", time.Since(start))
			}
			if s.singleTrackRepeats() {
				return true, gen
			}
			s.NoteUserStop()
			return false, gen
		default:
			if !sawPlay && time.Since(start) >= qt.stallTimeout {
				if !retried {
					if next, ok := s.retrySingleTrackStart(tr, gen, start, "the speaker never started the track"); ok {
						gen, start, retried = next, time.Now(), true
						s.noteActiveFile(tr, gen)
						continue
					}
				}
				s.logger.Info("single track: it never started, dropping the end watch", "title", title)
				s.noteSingleTrackRefused(title, firstStart)
				return false, gen
			}
			continue
		}

		// The queue's own wall-clock and frozen-position nets, including the
		// rule that a box still climbing past a wrong server length is not cut
		// off (#1065).
		in := s.trackEndSnapshot(sawPlay, ps, start, tr.dur, obsTotal, lastPos, lastPosAt)
		in.ranAhead = ranAhead
		in.echoedTotal = tr.claimedLength && obsTotal > 0 && absDur(obsTotal-tr.dur) <= qt.ownEndSlack
		net := trackEndNet(in)
		if net != endNetFrozen {
			staleHeld = false
		}
		if net != endNetNone {
			if net == endNetFrozen {
				if sp := s.frozenButPlaying(lastPosAt); sp.ok {
					if !staleHeld {
						staleHeld = true
						s.logger.Info("single track: the position is frozen but the speaker still plays it, not an end",
							"title", title, "posSec", int(lastPos.Seconds()), "trackSec", int(end.Seconds()),
							"staleRun", sp.why)
					}
					continue
				}
			}
			if net == endNetFrozen && end == 0 && resumeUnmoved {
				// A whole freeze timeout on the paused second after the
				// resume, with no length to say the file ended there: the
				// resume froze (#830), and a file STR cannot seek in cannot be
				// restarted at its paused position. Stopped, so nothing shows
				// a silent speaker as playing, but not a natural end: no
				// length is learned from the pause position and repeat does
				// not start it over.
				s.endSingleTrack(title, "the resume never moved off the paused position", lastPos, end)
				return false, gen
			}
			s.learnSingleTrackLength(tr, net, lastPos, ranAhead)
			return s.finishSingleTrack(title, net.why(), lastPos, end), gen
		}
	}
}

// resumeFreezeClock is the frozen-position net's clock when a pause ends.
//
// Live, ST10 on FW 27.0.6 (2026-11-03): a lone FRITZ!Box MP3 with no known
// length, paused with the speaker's own key at 25 s and resumed five seconds
// later. The wall clock (start) left the pause out, but the time the position
// last moved did not, so the pause counted as frozen playback; on top of it a
// resume reports PLAY_STATE with the position still on the paused second for a
// few seconds while the firmware re-opens the URL (resumefile.go). Two seconds
// after the resume the frozen-position net "learned" a 25 s length and stopped
// the speaker. A file with a known length has fileResumeWatch to hold that
// stretch; one without has nothing, as the restart needs a seek.
//
// So the freeze clock starts over at the resume: neither the pause nor the
// moments before it count, and a resume gets a whole freeze timeout to move
// before anything is read into its standing still. The second result marks
// the position as the paused one, until it climbs. A play that never reported
// a position (zero lastPosAt) keeps it that way.
func resumeFreezeClock(lastPosAt time.Time) (time.Time, bool) {
	if lastPosAt.IsZero() {
		return lastPosAt, false
	}
	return time.Now(), true
}

// foreignFileLocation reports whether the location the speaker reports is
// known to be some other audio than the file at want. Forgiving on purpose: an
// empty location (a model or a read that carries none) is unknown, never
// foreign, so a speaker that does not echo the location keeps the end watch it
// had. The host is ignored, because one file can be spelled with different
// hosts on the way (loopback vs the LAN address); the path and query name it.
// Both are compared decoded, so an echo that escapes the query differently is
// still our file, and a location that does not parse is unknown, not foreign:
// a false "foreign" here would re-push our own track mid-play at the stall
// timeout and then drop the end watch.
func foreignFileLocation(loc, want string) bool {
	loc = strings.TrimSpace(loc)
	if loc == "" || want == "" || loc == want {
		return false
	}
	lu, err1 := url.Parse(loc)
	wu, err2 := url.Parse(want)
	if err1 != nil || err2 != nil {
		return false
	}
	if lu.Path != wu.Path {
		return true
	}
	lq, err1 := url.ParseQuery(lu.RawQuery)
	wq, err2 := url.ParseQuery(wu.RawQuery)
	if err1 != nil || err2 != nil {
		return false
	}
	return !sameQuery(lq, wq)
}

// sameQuery compares two decoded queries: the same keys with the same values
// in the same order per key. The order of the keys themselves does not matter.
func sameQuery(a, b url.Values) bool {
	if len(a) != len(b) {
		return false
	}
	for k, av := range a {
		bv, ok := b[k]
		if !ok || !slices.Equal(av, bv) {
			return false
		}
	}
	return true
}

// finishSingleTrack handles a natural end the watch detected itself. With
// repeat on the box is NOT stopped first: the replay hands it the same file
// right away, and a Stop in between would only add a gap and a STOP_STATE flash
// on every display. Without it, the box is stopped as before. It returns true
// when the caller should play the track again.
func (s *Server) finishSingleTrack(title, why string, pos, end time.Duration) bool {
	if s.singleTrackRepeats() {
		s.logger.Info("single track ended, repeat is on", "title", title, "why", why,
			"posSec", int(pos.Seconds()), "trackSec", int(end.Seconds()))
		return true
	}
	s.endSingleTrack(title, why, pos, end)
	return false
}

// endSingleTrack stops the box the way the queue ends its last track:
// NoteUserStop first, so the 6 s guard suppresses an auto re-push of the
// stream we are deliberately ending, then Stop so now_playing goes STOP_STATE
// and the app, the phone remote and the speaker's display all update at once.
func (s *Server) endSingleTrack(title, why string, pos, end time.Duration) {
	s.NoteUserStop()
	// The track is over whether or not the stop lands: its song leaves the
	// panel and no later redraw brings it back (panelLibraryEnded).
	defer s.panelLibraryEnded("single track ended")
	if err := s.renderer.Stop(s.queueCtx()); err != nil {
		s.logger.Warn("single track: stopping the box at the end of the track failed",
			"title", title, "why", why, "err", err)
		return
	}
	s.logger.Info("single track ended", "title", title, "why", why,
		"posSec", int(pos.Seconds()), "trackSec", int(end.Seconds()))
}
