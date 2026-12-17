package webui

import (
	"context"
	"time"
)

// A folder track the speaker dropped in its middle, after a short Wi-Fi
// outage.
//
// Field report, ST20, v1.20.0: a folder from a USB stick on an Orange
// Livebox's media server. The speaker's Wi-Fi icon blinked, the music
// stopped, and it never came back. The speaker fetches a library file from
// the media server itself, so a Wi-Fi outage breaks that fetch; on the same
// speaker and server a 3 s outage made it drop a lone concert file at 37:15
// with INVALID_SOURCE (field bundle 2026-12-15). The lone file has been
// handed over again and continued since v1.19.0 (replayFileAfterDrop), the
// folder had nothing: the queue watcher read the drop as a dead track. It
// then asked the NEXT track's server whether it answers, while the Wi-Fi was
// still coming back, got no answer and ended the folder as "music server not
// responding"; or, with the server back already, skipped the rest of the
// track the listener was in.
//
// So a folder track dropped in its middle (known length, 30 s from either
// end, the lone file's rule) is handed over again once per five minutes of
// that track and continues five seconds before where it was, once its media
// server answers again (waited for up to resumeTiming.netWaitCap, the
// automatic resumes' network wait). Only when the server stays silent, or a
// second drop comes inside the five minutes, does the old rule apply: skip
// the track, or end the folder when the next track's server does not answer.

// midDropRepair is the last mid-track drop repair of a queue watcher: which
// track and when. It outlives the per-track state the watcher resets when the
// repair's own hand-over starts a new queue generation.
type midDropRepair struct {
	url string
	at  time.Time
}

// allows reports whether a drop of the track at url may be repaired now: not
// when the same track was repaired less than midFileDropReplayGap ago.
func (m midDropRepair) allows(url string, now time.Time) bool {
	return m.at.IsZero() || m.url != url || now.Sub(m.at) >= midFileDropReplayGap
}

// waitTrackServer waits until the media server of a dropped track answers
// again, so the hand-over that follows does not go out while the Wi-Fi is
// still coming back (and earn the same drop). Any HTTP answer counts as back;
// only no answer at all is waited out. It looks every resumeTiming.netWaitStep
// for at most resumeTiming.netWaitCap, and gives up early once wanted reports
// that the repair is no longer wanted (a newer play, a stop). A file the
// speaker fetches through the agent's relay is asked of its media server
// (fileRelayOrigin); an address that is not http is not waited for. It
// reports whether the server answers.
func (s *Server) waitTrackServer(label, title, rawURL string, wanted func() bool) bool {
	origin := fileRelayOrigin(rawURL)
	if !isHTTPURL(origin) {
		return true
	}
	ctx := s.queueCtx()
	_, err := s.probeTrackStatus(ctx, origin)
	if err == nil {
		return true
	}
	t := s.resumeTimes()
	start := time.Now()
	s.logger.Info(label+": the media server does not answer yet, waiting for it before continuing the track",
		"title", title, "server", mediaHostKey(origin), "err", err.Error(), "maxWait", t.netWaitCap.String())
	for time.Since(start) < t.netWaitCap {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(t.netWaitStep):
		}
		if !wanted() {
			s.logger.Info(label+": the track is no longer wanted, not waiting for its media server any longer", "title", title)
			return false
		}
		if _, err = s.probeTrackStatus(ctx, origin); err == nil {
			s.logger.Info(label+": the media server answers again",
				"title", title, "waited", time.Since(start).Round(100*time.Millisecond).String())
			return true
		}
	}
	s.logger.Warn(label+": the media server did not answer again in time",
		"title", title, "server", mediaHostKey(origin), "err", err.Error(),
		"waited", time.Since(start).Round(time.Second).String())
	return false
}

// queueStillAt reports whether the queue still plays the track of generation
// gen: active, not moved on.
func (s *Server) queueStillAt(gen int) bool {
	if s.queue == nil || !s.queue.isActive() {
		return false
	}
	s.queueMu.Lock()
	defer s.queueMu.Unlock()
	return s.queueGen == gen
}

// dropContinueAt is where a dropped file continues: five seconds before pos,
// or its start when the file's server cannot jump (seekfail.go, a relayed
// file without byte ranges); a jump there would only earn another drop.
func (s *Server) dropContinueAt(rawURL string, pos time.Duration) (time.Duration, string) {
	if why := s.jumpRefusal(rawURL); why != "" {
		return 0, why
	}
	return restartSeekTarget(int(pos / time.Second)), ""
}

// replayQueueTrackAfterDrop hands the current folder track, which the speaker
// dropped at pos in its middle, over again and continues it a few seconds
// before where it was. It waits for the track's media server first, then
// re-checks under boxCmdMu that the queue is still on that track (gen),
// nobody stopped the speaker, no key was pressed on it since the track last
// played on (since), and it is neither off nor busy with something else. It
// reports whether the track was handed over again.
func (s *Server) replayQueueTrackAfterDrop(gen int, pos time.Duration, since time.Time) bool {
	it, ok := s.queue.current()
	if !ok {
		return false
	}
	wanted := func() bool { return s.queueStillAt(gen) && !s.userStoppedRecently() }
	if !s.waitTrackServer("queue watcher", it.Title, it.URL, wanted) {
		return false
	}
	s.boxCmdMu.Lock()
	defer s.boxCmdMu.Unlock()
	if !s.queueStillAt(gen) || s.userStoppedRecently() {
		return false
	}
	if s.userActivityFn != nil && s.userActivityFn().After(since) {
		s.logger.Info("queue watcher: not continuing the dropped track, a key was pressed on the speaker meanwhile", "title", it.Title)
		return false
	}
	if standby, busy := s.boxPlayState(); standby || busy {
		s.logger.Info("queue watcher: not continuing the dropped track, the speaker is off or plays something else",
			"title", it.Title, "standby", standby)
		return false
	}
	at, noJump := s.dropContinueAt(it.URL, pos)
	attrs := []any{"title", it.Title, "posSec", int(pos.Seconds()), "atSec", int(at.Seconds())}
	if noJump != "" {
		attrs = append(attrs, "fromStartBecause", noJump)
	}
	s.logger.Warn("queue watcher: the speaker dropped the track in its middle, handing it over again to continue where it was", attrs...)
	// Detached and bounded: the watcher's context may end while the speaker
	// is between the Play and the Seek, and that would leave silence behind.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(s.queueCtx()), 25*time.Second)
	defer cancel()
	times := s.fileResumeTimes()
	unmute := func(bool) {}
	if at > 0 {
		unmute = s.muteForFileRestart(ctx, it.Title)
	}
	seeked := false
	defer func() { unmute(seeked) }()
	s.ClearUserStop()
	it = s.withStickLength(ctx, it)
	err := s.pushQueueItem(ctx, it)
	if err != nil {
		// The Wi-Fi that dropped the track may need a moment more.
		time.Sleep(times.seekDelay)
		err = s.pushQueueItem(ctx, it)
	}
	if err != nil {
		s.logger.Warn("queue watcher: handing the dropped track over again failed", "title", it.Title, "err", err)
		return false
	}
	s.setQueueTiming(it.Duration)
	if at <= 0 {
		s.logger.Info("queue watcher: the dropped track plays again from its start", "title", it.Title)
		return true
	}
	time.Sleep(times.seekDelay)
	err = s.renderer.Seek(ctx, at)
	if err != nil {
		time.Sleep(times.seekRetry)
		err = s.renderer.Seek(ctx, at)
	}
	if err != nil {
		s.logger.Warn("queue watcher: the speaker refused the jump back, the dropped track plays from its start",
			"title", it.Title, "at", at.String(), "err", err)
		return true
	}
	seeked = true
	s.queueMu.Lock()
	newGen := s.queueGen
	s.queueMu.Unlock()
	// The watcher times the track from this jump, and a drop right after it
	// is a server that cannot follow one (seekfail.go): the track then plays
	// from its start.
	s.userSeek.record(userSeekNote{at: time.Now(), pos: at, queue: true, queueGen: newGen, repair: true})
	s.logger.Info("queue watcher: the dropped track continues where it was", "title", it.Title, "at", at.String())
	return true
}
