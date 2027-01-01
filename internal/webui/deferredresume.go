package webui

// The deferred resume (#487): a stream the firmware dropped while the speaker
// went off comes back when the user switches the speaker on, and only then.
//
// A standby exit alone does not say that. A key tapped in the app or on the
// phone page, an alarm, a group form and a Spotify hand-over take the speaker
// out of standby too, and there the user asked for something else, or for the
// same station by another route. Measured on an ST10 (2027-01-01): a radio
// key started from the app woke the speaker and started its station natively
// (LOCAL_INTERNET_RADIO). The deferred resume had passed its "newer play?"
// check at the start of the wake, when the recall had recorded nothing yet,
// waited behind the recall for the command lock, and then pushed the same
// station over UPnP on top of it, 0.3 s after it had started. The firmware
// dropped both and stayed silent until the drop recovery 13 s later.
//
// So the resume asks three times: on entry, whose wake this is; under the
// command lock, where a recall that held it has recorded its play; and once
// more right before the push, after the speaker was read.
//
// A resume kept over a wake of STR's own ends when the user switches the
// speaker off (dropDeferredResume). Known and accepted: a speaker switched off
// and on again within the settling window of a group wake (30 s) still reads as
// STR's wake, so the station does not come back at that switch-on.

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/JRpersonal/streborn/internal/boxwrites"
	"github.com/JRpersonal/streborn/internal/upnp"
)

// deferredResume is a stream the firmware dropped while the box was (or went)
// off. STR refuses to power a speaker on by itself, so the recovery waits here
// until the user switches the box on and the gabbo standby-exit arrives.
type deferredResume struct {
	boxURL, title, art, mime string
	capturedTS               time.Time
	// droppedAt is when the firmware dropped the stream: a play asked for
	// before that is the dropped one, not a newer one.
	droppedAt time.Time
	armedAt   time.Time
	// unpushedAt is when the resume last found the speaker in standby or
	// silent, zero once its report of leaving standby was used. wokeAt is the
	// switch-on that was for.
	unpushedAt, wokeAt time.Time
}

const (
	// deferredResumeTTL bounds how long a deferred resume stays armed. Long
	// enough to cover "switched off in the evening, on again next morning"
	// without resurrecting a stream from days ago.
	deferredResumeTTL = 18 * time.Hour
	// deferredResumeAskLead is how long before the standby exit a play may
	// have been asked for and still be the reason for it: a wake takes up to
	// about 8.5 s, plus the checks in front of it. Older than that, a play
	// that came to nothing must not cost the user the station at the next
	// switch-on.
	deferredResumeAskLead = 15 * time.Second
	// deferredResumeReadBudget bounds the one look at what the speaker is on.
	// It is spent holding the command lock: a play started from outside in
	// that moment waits for it, up to twice this long when the speaker does
	// not answer, as it is asked a second time. When the resume itself had to
	// wait for the lock, the second group read (boxInZone, up to 6 s on a
	// silent speaker) comes on top.
	deferredResumeReadBudget = 2 * time.Second
	// deferredResumeLateEdge is how long after the speaker still read STANDBY
	// its own bus report of leaving it runs the resume again. The syslog ring
	// can be a second or more ahead of the bus, whose report is then dropped
	// as the duplicate (cmd/agent/powergate.go, five seconds).
	deferredResumeLateEdge = 10 * time.Second
)

// armDeferredResume stores the resume of the dropped play lp for the next user
// wake. A newer arm replaces an older one: the most recent interrupted stream
// is what the user expects back.
func (s *Server) armDeferredResume(lp lastPlayInfo, droppedAt time.Time) {
	s.deferredMu.Lock()
	s.deferred = &deferredResume{boxURL: lp.boxURL, title: lp.title, art: lp.art, mime: lp.mime,
		capturedTS: lp.ts, droppedAt: droppedAt, armedAt: time.Now()}
	s.deferredMu.Unlock()
}

// dropDeferredResume ends an armed resume: the user switched the speaker off or
// stopped it since the firmware dropped the stream, or started something that
// leaves no record. The firmware's own drop never comes through here, it is
// what arms the resume (handleSpontaneousSourceOff).
func (s *Server) dropDeferredResume(why string) {
	s.deferredMu.Lock()
	had := s.deferred != nil
	s.deferred = nil
	s.deferredDrops++
	s.deferredMu.Unlock()
	if had {
		s.logger.Info("deferred resume: dropped", "why", why)
	}
}

// dropDeferredOnKeyOff is dropDeferredResume for the gabbo edge into standby
// with a key press right at it. HandleEnterStandby sees only a speaker that
// leaves STR's own source, and a speaker STR woke into a group, or one on an
// input, is switched off from another. Without a key the edge may be the
// firmware's, or STR putting a speaker it woke back to sleep.
func (s *Server) dropDeferredOnKeyOff() {
	if s.userActivityFn == nil || s.wokenForClip() {
		return
	}
	if at := s.userActivityFn(); !at.IsZero() && time.Since(at) <= powerKeyAdjacencyWindow {
		s.dropDeferredResume("switched off with a key")
	}
}

// keepDeferredResume puts a resume RunDeferredResume has taken back, unless it
// was dropped or replaced since (drops is the count read when it was taken).
func (s *Server) keepDeferredResume(d *deferredResume, drops uint64) {
	s.deferredMu.Lock()
	defer s.deferredMu.Unlock()
	if s.deferred == nil && s.deferredDrops == drops {
		s.deferred = d
	}
}

// keepDeferredUnpushed is keepDeferredResume for a speaker that reads STANDBY
// or does not answer. It went back without a key, or its wake was reported
// before it was through: then its own report of leaving standby runs the resume
// (deferredOnWakeEdge). readAt is when that look at the speaker began; a report
// from since then is the newer word, and again says to run the resume for it. A
// second key since the switch-on is the user switching it off: nothing is kept.
func (s *Server) keepDeferredUnpushed(d *deferredResume, wake deferredWake, readAt time.Time) (kept, again bool) {
	secondKey := s.deferredKeys.secondSince(wake.at)
	s.deferredMu.Lock()
	defer s.deferredMu.Unlock()
	if secondKey || s.deferred != nil || s.deferredDrops != wake.drops {
		return false, false
	}
	s.deferred = d
	again = !s.deferredLeftAt.Before(readAt)
	d.unpushedAt, d.wokeAt = time.Now(), wake.at
	if again {
		d.unpushedAt = time.Time{}
	}
	return true, again
}

// deferredOnWakeEdge runs a resume that just found the speaker still in
// standby, now that the bus reports it out of it. Called on the gabbo read
// loop, so the resume gets its own goroutine.
func (s *Server) deferredOnWakeEdge() {
	s.deferredMu.Lock()
	s.deferredLeftAt = time.Now()
	again := false
	if d := s.deferred; d != nil {
		again = time.Since(d.unpushedAt) <= deferredResumeLateEdge
		d.unpushedAt = time.Time{}
	}
	s.deferredMu.Unlock()
	if again {
		s.logger.Info("deferred resume: the speaker has left standby now, running the kept resume again")
		go s.RunDeferredResume()
	}
}

// dropDeferredOnSecondKey ends a resume that was just kept for a speaker in
// standby when the user pressed another key after switching it on. There may be
// no standby edge to tell: the speaker had not reported leaving standby.
func (s *Server) dropDeferredOnSecondKey(at time.Time) {
	s.deferredMu.Lock()
	d := s.deferred
	recent := d != nil && at.Sub(d.unpushedAt) <= deferredResumeLateEdge
	var wokeAt time.Time
	if recent {
		wokeAt = d.wokeAt
	}
	s.deferredMu.Unlock()
	if recent && s.deferredKeys.secondSince(wokeAt) {
		s.dropDeferredResume("another key was pressed right after the switch-on")
	}
}

// deferredKeyLog holds when the last two key frames arrived.
type deferredKeyLog struct {
	mu         sync.Mutex
	prev, last time.Time
}

func (k *deferredKeyLog) note(at time.Time) {
	k.mu.Lock()
	defer k.mu.Unlock()
	// One press can send more than one frame.
	if at.Sub(k.last) >= deferredKeyRepeat {
		k.prev = k.last
	}
	k.last = at
}

// secondSince reports a key that is not the one behind the switch-on at wokeAt.
// That one's frame arrives within deferredSwitchOnKeyLag of it, on either side.
func (k *deferredKeyLog) secondSince(wokeAt time.Time) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.last.Sub(wokeAt) >= deferredSwitchOnKeyLag ||
		k.prev.Sub(wokeAt) > -deferredSwitchOnKeyLag && k.last.After(k.prev)
}

// RunDeferredResume replays a stream armed by armDeferredResume, if any. Wired
// to the gabbo standby-exit (the box just left STANDBY), so the music the
// firmware dropped comes back on the user's own action instead of STR waking
// the speaker. A wake STR made itself leaves the resume armed. All the usual
// guards still apply: a deliberate stop, a zone, a newer play, an opt-out or an
// expired arm cancel it. The opt-out includes the speaker's "resume the last
// station on power-on": it promises silence when the speaker is switched on.
func (s *Server) RunDeferredResume() {
	wake := deferredWake{at: time.Now(), gen: s.play.gen()}
	// the speaker was switched on: its start level applies once it plays,
	// also when it resumes its station by itself and nothing below runs
	s.applyStartVolumeAfterPowerOn()
	if s.wokenForClip() {
		s.logger.Debug("deferred resume: STR woke this speaker for a clip, keeping the resume for the user's own wake")
		return
	}
	s.deferredMu.Lock()
	d := s.deferred
	if d == nil {
		s.deferredMu.Unlock()
		return
	}
	// A play, an alarm or a group woke the speaker, nobody switched it on.
	// Kept, not dropped: if that play comes to nothing, the next switch-on
	// still brings the station back; if it plays, the resume is stale.
	if why := s.ownWakeForPlay(); why != "" {
		s.deferredMu.Unlock()
		s.logger.Info("deferred resume: STR woke this speaker itself, keeping the resume for the user's own switch-on", "wake", why)
		return
	}
	s.deferred = nil
	wake.drops = s.deferredDrops
	s.deferredMu.Unlock()
	if !s.resumeOnPowerOnEnabled() {
		s.logger.Info("deferred resume: power-on resume disabled for this box, not resuming")
		return
	}
	if time.Since(d.armedAt) > deferredResumeTTL {
		s.logger.Info("deferred resume: too old, dropping", "ageMin", int(time.Since(d.armedAt).Minutes()))
		return
	}
	if !spontaneousResumeEnabled() || s.autoResumeBlocked() {
		s.logger.Info("deferred resume: auto-resume disabled or blocked, standing down")
		return
	}
	if s.resumeSuppressedPostOTA() {
		s.logger.Info("deferred resume: box was just rebooted for an agent update, not resuming (post-OTA suppression)")
		return
	}
	if s.deferredResumeOvertaken(d, wake) {
		return
	}
	if s.boxInZone() {
		s.logger.Info("deferred resume: a zone is in play, standing down")
		return
	}
	waited := !s.boxCmdMu.TryLock()
	if waited {
		s.boxCmdMu.Lock()
	}
	defer s.boxCmdMu.Unlock()
	// A recall that held the lock has recorded its play by now.
	if s.deferredResumeOvertaken(d, wake) {
		return
	}
	if waited && s.boxInZone() {
		s.logger.Info("deferred resume: a zone formed while the resume waited, standing down")
		return
	}
	// From here on a standby edge or a key belongs to the push.
	begin := s.deferredPush.start(wake.at)
	pushed := false
	defer func() {
		if !pushed {
			s.deferredPush.stop()
		}
	}()
	readAt := time.Now()
	why, unsure := s.speakerTakenSinceWake(d.boxURL)
	if unsure != "" {
		// Never power it on (#487): on scm firmware a push does.
		kept, again := s.keepDeferredUnpushed(d, wake, readAt)
		s.logger.Info("deferred resume: not pushing, the speaker may be off", "because", unsure, "kept", kept)
		if again {
			s.logger.Info("deferred resume: the speaker left standby meanwhile, running the kept resume again")
			go s.RunDeferredResume()
		}
		return
	}
	if why != "" {
		s.logger.Info("deferred resume: the speaker was given something else to play, standing down", "why", why)
		return
	}
	// The reads above take a moment, and a key on the speaker does not wait
	// for the command lock.
	if s.deferredResumeOvertaken(d, wake) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	// Ledger: the one autonomous UPnP push the agent performs (all other
	// pushes are user actions). Source is by definition just-out-of-standby.
	boxwrites.Note("upnp-resume", "standby-exit")
	pushed = true
	ctx = upnp.WithPlayGate(ctx, func() bool { return s.mayPlayDeferred(wake, begin) })
	_, err := s.resumePushLocked(ctx, "deferred resume", true, d.boxURL, d.title, d.art, d.mime, d.capturedTS)
	s.deferredPush.done()
	// A key on the speaker does not wait for the command lock. What it started
	// is not this push's to stop.
	if s.userPlayedSincePush(begin) {
		s.deferredPush.stop()
		s.logger.Info("deferred resume: a newer play started while the stream was being handed over, leaving it alone")
		return
	}
	if withheld := errors.Is(err, upnp.ErrPlayWithheld); withheld || s.deferredPush.wentOff() || s.deferredDropsNow() != wake.drops {
		s.haltDeferredPushLocked()
		s.logger.Info("deferred resume: the speaker went off or was stopped while the stream was being handed over, not playing it", "playSent", !withheld)
		return
	}
	if err != nil {
		s.logger.Warn("deferred resume: re-push failed", "err", err, "url", d.boxURL)
		return
	}
	s.logger.Info("deferred resume: restored the stream the firmware had dropped, on the user's own wake (#487)",
		"url", d.boxURL, "title", d.title)
}

// deferredWake is the standby exit a deferred resume acts on: when it came, the
// recall generation at that moment, and the count of drops when the resume was
// taken.
type deferredWake struct {
	at    time.Time
	gen   uint64
	drops uint64
}

// deferredResumeOvertaken reports, and logs, whether something newer than the
// dropped stream decides what this speaker does after the wake: a stop, a play
// on record, a wake of STR's own (which keeps the resume for the user's), or a
// play that was only asked for so far. It looks at STR's own state; what the
// speaker itself is on is speakerTakenSinceWake's question.
//
// The generation counts only from this wake on. It moves before the speaker
// has taken the play, so an older move may be a key the speaker refused, which
// must not cost the user the station. A play without a record that did start
// drops the resume (NoteRecentPreset).
//
// A request from before the wake counts only once it got as far as the speaker
// (NoteUserPlay, stamped right before the wake): one that was refused woke
// nobody. Until then it holds the command lock this resume waits for.
//
// A user play counts here although the firmware's own resume of a preset
// station is announced with the same frame as a key: that frame means the
// speaker, or the key handler, is starting a station, and a push on top of it
// is the very collision this guard exists for.
func (s *Server) deferredResumeOvertaken(d *deferredResume, wake deferredWake) bool {
	asked := wake.at.Add(-deferredResumeAskLead)
	if asked.Before(d.droppedAt) {
		asked = d.droppedAt
	}
	var why string
	switch {
	case s.deferredDropsNow() != wake.drops:
		why = "switched off, stopped or given something else since the wake"
	case s.userStoppedRecently() || s.standbyStoppedRecently():
		why = "a deliberate stop"
	case resumeIsStale(d.boxURL, d.capturedTS, s.play.current()):
		why = "a newer play started"
	case s.ownWakeForPlay() != "":
		why = "STR woke the speaker for something else, keeping the resume for the user's own switch-on"
		s.keepDeferredResume(d, wake.drops)
	case s.play.gen() != wake.gen:
		why = "a newer play is starting"
	case s.requestedPlaySince(wake.at) || s.standbyStop.userPlayedAfter(asked):
		why = "a newer play was asked for"
	default:
		return false
	}
	s.logger.Info("deferred resume: overtaken, standing down", "by", why, "sinceWakeMs", time.Since(wake.at).Milliseconds())
	return true
}

func (s *Server) deferredDropsNow() uint64 {
	s.deferredMu.Lock()
	defer s.deferredMu.Unlock()
	return s.deferredDrops
}

// speakerTakenSinceWake says what the speaker is on when that is not the
// dropped stream's to replace, "" when the resume may push.
//
// The dropped stream was a UPnP one, and the firmware cannot start such a
// stream by itself: a speaker that was merely switched on shows UPNP or
// INVALID_SOURCE. An input, Bluetooth or a station on the native radio source
// was therefore chosen (the speaker may not have announced the key yet), unless
// it says that station stands still: then nothing is starting there. A
// UPnP stream other than ours that is running belongs to whoever sent it. A
// speaker that does not answer does not lose the resume either.
// unsure says why nothing may be pushed to it although nothing else was chosen:
// it is in standby, or did not answer twice and may be.
func (s *Server) speakerTakenSinceWake(boxURL string) (why, unsure string) {
	np, err := s.readBoxNowWithin(deferredResumeReadBudget)
	if err != nil {
		np, err = s.readBoxNowWithin(deferredResumeReadBudget)
	}
	if err != nil {
		return "", "it did not answer: " + err.Error()
	}
	if np.Source == "STANDBY" {
		return "", "it reads STANDBY"
	}
	nativeStarting := np.Source == "LOCAL_INTERNET_RADIO" && np.Status() != "STOP_STATE"
	if nativeStarting || !resumeSafeSource(np.Source) {
		return "source " + np.Source, ""
	}
	if loc := np.Location(); loc != "" && np.IsBusy() && !sameStream(loc, boxURL) {
		return "another stream is playing", ""
	}
	return "", ""
}
