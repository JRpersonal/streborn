package webui

import (
	"context"
	"errors"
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
// end, the lone file's rule) is handed over again and continues five seconds
// before where it was, once its media server answers again and the Wi-Fi
// holds (waited for up to resumeTiming.netWaitCap, the automatic resumes'
// network wait).
//
// An outage that comes and goes. Field diagnostic, ST20, v1.20.1: three
// sub-second carrier drops within 15 s and the DHCP lease back 22 s after the
// first. The server answered between two of them, the track went out again
// three seconds before the next one, the speaker dropped it once more before
// it played a note, and the repair was spent: the watcher read the second
// drop as a track that never started and skipped to the next one. So the
// hand-over waits for a link that holds (waitTrackServer), and a repaired
// track that drops again before it was heard playing on is repaired again,
// up to midDropMaxRepairs times within the one wait budget. Only once it was
// heard playing past where it was continued does the five-minute gap
// (midFileDropReplayGap) apply: a track that drops again inside it, or one
// that keeps dropping across the whole budget, is a dead track again and the
// old rule applies: skip it, or end the folder when the next track's server
// does not answer.

// midDropMaxRepairs bounds the hand-overs of one drop episode of a track: the
// first repair and the repeats while the outage comes and goes.
const midDropMaxRepairs = 3

// midDropRepair is the mid-track drop repair of a queue watcher: the track
// and the episode it is in. It outlives the per-track state the watcher
// resets when the repair's own hand-over starts a new queue generation.
type midDropRepair struct {
	url string
	// heardAt is when the repaired track was last heard playing on past the
	// point it was continued from; the five-minute gap counts from there.
	heardAt time.Time

	// pending: the track was handed over again and has not been heard
	// playing on since. The fields below describe that episode.
	pending bool
	// pos is where the track was when it first dropped, target where the
	// last hand-over continued it (0: its start).
	pos, target time.Duration
	// gen is the queue generation of the last hand-over, handedAt its time.
	gen      int
	handedAt time.Time
	// attempts counts the hand-overs of the episode, waited the time spent
	// waiting for the media server across them.
	attempts int
	waited   time.Duration
}

// allows reports whether a first drop of the track at url may be repaired
// now: not when the same track was heard playing on after a repair less than
// midFileDropReplayGap ago.
func (m midDropRepair) allows(url string, now time.Time) bool {
	return m.heardAt.IsZero() || m.url != url || now.Sub(m.heardAt) >= midFileDropReplayGap
}

// inOutageBurst reports whether a track heard playing on after a repair may
// be continued once more although the five-minute gap has not passed: the
// same track, fewer than midDropMaxRepairs hand-overs and some of the wait
// budget left in the episode. The caller adds the evidence that the new drop
// belongs to the same outage (dropLooksLikeOutage since heardAt). Field
// diagnostic, ST20, v1.20.4: three carrier drops in 40 s, the first repair
// played on for 12 s, the third drop took the track again, and the gap read
// it as a dead track, which ended the folder because the next track's server
// did not answer yet either.
func (m midDropRepair) inOutageBurst(url string, budget time.Duration) bool {
	return !m.pending && !m.heardAt.IsZero() && m.url == url &&
		m.attempts < midDropMaxRepairs && m.waited < budget
}

// pendingFor reports whether a repair of the track at url is waiting to be
// heard playing on.
func (m midDropRepair) pendingFor(url string) bool {
	return m.pending && m.url == url
}

// canRepeat reports whether the pending episode may hand the track over once
// more: fewer than midDropMaxRepairs hand-overs and some of the wait budget
// left.
func (m midDropRepair) canRepeat(budget time.Duration) bool {
	return m.pending && m.attempts < midDropMaxRepairs && m.waited < budget
}

// errLinkUnsettled is what waitTrackServer reports while the media server
// answers but the speaker's Wi-Fi changed moments ago.
var errLinkUnsettled = errors.New("the Wi-Fi link changed moments ago")

// SetWifiLinkChange binds the agent's record of the Wi-Fi carrier: fn returns
// when the speaker's Wi-Fi last lost or regained its carrier (the current
// time while it has none), zero when nothing is known. The drop repairs wait
// for a link that has held for a few seconds before they hand a track over.
func (s *Server) SetWifiLinkChange(fn func() time.Time) {
	if fn == nil {
		s.linkChange.Store(nil)
		return
	}
	s.linkChange.Store(&fn)
}

// linkChangedSince reports whether the speaker's Wi-Fi lost or regained its
// carrier at or after t. False when that is not known.
func (s *Server) linkChangedSince(t time.Time) bool {
	fn := s.linkChange.Load()
	if fn == nil {
		return false
	}
	at := (*fn)()
	return !at.IsZero() && !at.Before(t)
}

// waitTrackServer waits until the media server of a dropped track answers
// again and the speaker's link holds, so the hand-over that follows does not
// go out while the Wi-Fi is still coming back (and earn the same drop). Any
// HTTP answer counts as the server being back; only no answer at all is
// waited out. Back means two answers resumeTiming.netStableGap apart with no
// carrier change of the speaker's Wi-Fi in the last resumeTiming.netLinkQuiet:
// a single answer between two carrier drops is not a link that holds. It
// looks every resumeTiming.netWaitStep for at most budget, and gives up early
// once wanted reports that the repair is no longer wanted (a newer play, a
// stop). A file the speaker fetches through the agent's relay is asked of its
// media server (fileRelayOrigin); an address that is not http is not waited
// for. It reports whether the server answers, and how long it waited.
func (s *Server) waitTrackServer(label, title, rawURL string, budget time.Duration, wanted func() bool) (bool, time.Duration) {
	origin := fileRelayOrigin(rawURL)
	if !isHTTPURL(origin) {
		return true, 0
	}
	ctx := s.queueCtx()
	t := s.resumeTimes()
	start := time.Now()
	var (
		err      error
		firstOK  time.Time // the first answer of the current run of answers
		waitLog  bool      // the wait was logged
		unsettle bool      // the link was found unsettled at least once
	)
	for {
		_, err = s.probeTrackStatus(ctx, origin)
		now := time.Now()
		if err == nil && s.linkChangedSince(now.Add(-t.netLinkQuiet)) {
			err = errLinkUnsettled
		}
		next := t.netWaitStep
		switch {
		case err != nil:
			firstOK = time.Time{}
			if !waitLog {
				waitLog = true
				msg := label + ": the media server does not answer yet, waiting for it before continuing the track"
				if errors.Is(err, errLinkUnsettled) {
					unsettle = true
					msg = label + ": the Wi-Fi link changed moments ago, waiting for it to hold before continuing the track"
				}
				s.logger.Info(msg, "title", title, "server", mediaHostKey(origin), "err", err.Error(),
					"maxWait", budget.Round(time.Second).String())
			}
		case firstOK.IsZero():
			firstOK = now
			next = t.netStableGap
		case now.Sub(firstOK) >= t.netStableGap:
			if waitLog {
				msg := label + ": the media server answers again"
				if unsettle {
					msg = label + ": the media server answers again and the Wi-Fi link holds"
				}
				s.logger.Info(msg, "title", title, "waited", time.Since(start).Round(100*time.Millisecond).String())
			}
			return true, time.Since(start)
		default:
			next = t.netStableGap - now.Sub(firstOK)
		}
		if time.Since(start)+next > budget {
			break
		}
		select {
		case <-ctx.Done():
			return false, time.Since(start)
		case <-time.After(next):
		}
		if !wanted() {
			s.logger.Info(label+": the track is no longer wanted, not waiting for its media server any longer", "title", title)
			return false, time.Since(start)
		}
	}
	why := "<nil>"
	if err != nil {
		why = err.Error()
	}
	s.logger.Warn(label+": the media server did not answer again in time",
		"title", title, "server", mediaHostKey(origin), "err", why,
		"waited", time.Since(start).Round(time.Second).String())
	return false, time.Since(start)
}

// dropLooksLikeOutage reports whether a repaired track that dropped again
// was dropped by the network rather than by a jump its media server cannot
// follow (seekfail.go): the speaker's Wi-Fi lost or regained its carrier
// since shortly before the hand-over (since), or the track's media server
// does not answer right now.
func (s *Server) dropLooksLikeOutage(rawURL string, since time.Time) bool {
	if s.linkChangedSince(since.Add(-s.resumeTimes().netLinkQuiet)) {
		return true
	}
	origin := fileRelayOrigin(rawURL)
	if !isHTTPURL(origin) {
		return false
	}
	_, err := s.probeTrackStatus(s.queueCtx(), origin)
	return err != nil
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

// queueHandOver is what one hand-over of the current queue track did.
type queueHandOver struct {
	// handed: the speaker took the track.
	handed bool
	// at is where it continues: the jump target, 0 for its start (no jump
	// asked, or the jump refused).
	at time.Duration
	// gen is the queue generation the hand-over started.
	gen int
	// waited is the time spent waiting for the media server before it.
	waited time.Duration
}

// handOverQueueTrackAt hands the queue track it over to the speaker again and
// jumps to at (stays at its start when at is 0, or when the speaker refuses
// the jump). The caller holds boxCmdMu. The jump is noted for the watcher as
// a repair (seekfail.go), which times the track from it.
func (s *Server) handOverQueueTrackAt(it queueItem, at time.Duration) queueHandOver {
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
		s.logger.Warn("queue watcher: handing the track over again failed", "title", it.Title, "err", err)
		return queueHandOver{}
	}
	s.setQueueTiming(it.Duration)
	s.queueMu.Lock()
	gen := s.queueGen
	s.queueMu.Unlock()
	if at <= 0 {
		return queueHandOver{handed: true, gen: gen}
	}
	time.Sleep(times.seekDelay)
	err = s.renderer.Seek(ctx, at)
	if err != nil {
		time.Sleep(times.seekRetry)
		err = s.renderer.Seek(ctx, at)
	}
	if err != nil {
		s.logger.Warn("queue watcher: the speaker refused the jump back, the track plays from its start",
			"title", it.Title, "at", at.String(), "err", err)
		return queueHandOver{handed: true, gen: gen}
	}
	seeked = true
	// The watcher times the track from this jump, and a drop right after it
	// on a link that held is a server that cannot follow one (seekfail.go):
	// the track then plays from its start.
	s.userSeek.record(userSeekNote{at: time.Now(), pos: at, queue: true, queueGen: gen, repair: true})
	return queueHandOver{handed: true, at: at, gen: gen}
}

// replayQueueTrackAfterDrop hands the current folder track, which the speaker
// dropped at pos in its middle, over again and continues it a few seconds
// before where it was. It waits for the track's media server and a link that
// holds first (for at most budget), then re-checks under boxCmdMu that the
// queue is still on that track (gen), nobody stopped the speaker, no key was
// pressed on it since the track last played on (since), and it is neither off
// nor busy with something else. attempt counts the hand-overs of this drop
// episode, 1 for the first. Whether the track really plays on is for the
// watcher to see: the speaker takes the jump even when it is about to drop
// the track again.
func (s *Server) replayQueueTrackAfterDrop(gen int, pos time.Duration, since time.Time, budget time.Duration, attempt int) queueHandOver {
	it, ok := s.queue.current()
	if !ok {
		return queueHandOver{}
	}
	wanted := func() bool { return s.queueStillAt(gen) && !s.userStoppedRecently() }
	up, waited := s.waitTrackServer("queue watcher", it.Title, it.URL, budget, wanted)
	if !up {
		return queueHandOver{waited: waited}
	}
	s.boxCmdMu.Lock()
	defer s.boxCmdMu.Unlock()
	if !s.queueStillAt(gen) || s.userStoppedRecently() {
		return queueHandOver{waited: waited}
	}
	if s.userActivityFn != nil && s.userActivityFn().After(since) {
		s.logger.Info("queue watcher: not continuing the dropped track, a key was pressed on the speaker meanwhile", "title", it.Title)
		return queueHandOver{waited: waited}
	}
	if standby, busy := s.boxPlayState(); standby || busy {
		s.logger.Info("queue watcher: not continuing the dropped track, the speaker is off or plays something else",
			"title", it.Title, "standby", standby)
		return queueHandOver{waited: waited}
	}
	at, noJump := s.dropContinueAt(it.URL, pos)
	attrs := []any{"title", it.Title, "posSec", int(pos.Seconds()), "atSec", int(at.Seconds()), "attempt", attempt}
	if noJump != "" {
		attrs = append(attrs, "fromStartBecause", noJump)
	}
	if attempt > 1 {
		s.logger.Warn("queue watcher: the speaker dropped the track again before it played on, handing it over again to continue where it was", attrs...)
	} else {
		s.logger.Warn("queue watcher: the speaker dropped the track in its middle, handing it over again to continue where it was", attrs...)
	}
	r := s.handOverQueueTrackAt(it, at)
	r.waited = waited
	if r.handed {
		s.logger.Info("queue watcher: the dropped track was handed over again, waiting for the speaker to play it on",
			"title", it.Title, "at", r.at.String(), "attempt", attempt)
	}
	return r
}

// libraryQueueDropHold is how long after the queue watcher saw the speaker
// drop a library track LibraryQueueBusy still reports busy: the repair waits
// for the network and hands the track over again within about this time.
const libraryQueueDropHold = 60 * time.Second

// noteQueueDrop records that the queue watcher saw the speaker drop the
// current library track.
func (s *Server) noteQueueDrop() {
	s.queueDropAt.Store(time.Now().UnixNano())
}

// LibraryQueueBusy reports whether STR's library queue has the speaker: a
// folder is playing, or the queue watcher saw the speaker drop one of its
// tracks less than a minute ago and may be about to hand it over again. The
// preset reconcile holds its forced re-sync while it does: the speaker
// reports INVALID_SOURCE during such a drop, which reads as idle, and the six
// preset writes landed in the middle of the repair (field diagnostic, ST20,
// v1.20.1).
func (s *Server) LibraryQueueBusy() bool {
	if s.queue != nil && s.queue.isActive() {
		return true
	}
	at := s.queueDropAt.Load()
	return at != 0 && time.Since(time.Unix(0, at)) < libraryQueueDropHold
}
