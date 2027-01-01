// The watch on the install access (:22) while the stick-free unlock runs.
//
// A CineMate 220 (sm2, lisa) failed that unlock on every attempt between
// 2026-12-27 and 12-31. The one time its :22 was ever seen open was in the
// failure report gathered right after the stock addresses had been written
// back AND the second restart had been sent. That fits three explanations:
//
//   - the injected command ran late, from the first start;
//   - writing the stock addresses made the firmware read them again and run it;
//   - it ran around the second restart (a restore does not always survive the
//     restart that follows it, so the second start can carry it once more).
//
// Nothing recorded so far tells them apart. So the unlock watches :22 without a
// gap through all of it, goes on with the install in whichever phase it opens,
// and records every change with its phase for the next report.

package main

import (
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
)

// The phases of one unlock, as they appear in the log and the failure report.
const (
	unlockPhaseWrite        = "writing the unlock"
	unlockPhaseFirstStart   = "first start"
	unlockPhaseBootstrap    = "second unlock method"
	unlockPhaseRestore      = "putting the original addresses back"
	unlockPhaseAfterRestore = "after the original addresses were back"
	unlockPhaseSecondStart  = "second start"
	unlockPhaseUnplug       = "waiting for the speaker to be unplugged"
	unlockPhaseRewrite      = "after putting the addresses back once more"
)

// unlockSeams is what the unlock needs from the outside: the speaker's ports,
// its shell, and how long to wait. Tests put a fake speaker here.
type unlockSeams struct {
	reach func(host string, port int) bool
	shell func(host string) bool
	dial  func(host string) (*tapConn, error)

	poll time.Duration // between two looks at :22
	step time.Duration // between two looks at what the watch found

	firstStart   func(model string) time.Duration
	afterRestore time.Duration // no restart yet, the stock addresses are back
	secondStart  time.Duration // from the closing restart on
	afterRewrite time.Duration // only when the restore had not survived it
	// settle is how long :22 has to stay open after the closing restart was
	// sent: the speaker keeps answering for some seconds before it goes down.
	settle time.Duration
	// grace is how much longer an open :22 may take to answer as a shell once
	// a phase's own time is over.
	grace time.Duration
	// restoreRetry is the pause between two tries of the stock-URL restore over
	// :17000. Short in tests.
	restoreRetry time.Duration
	// restartDownWait is how long a "sys reboot" is given to make the speaker go
	// down before STR sends it again; a real outage on these speakers lasts well
	// over this. restartUnplugWait is how much longer STR keeps watching, after
	// it has asked the owner to pull the power, for the speaker to go down.
	restartDownWait time.Duration
	// downHold is how long the speaker has to be silent to count as down.
	downHold          time.Duration
	restartUnplugWait time.Duration
	// lastLook is the short wait right before the closing restart, to catch an
	// access that is just coming up and avoid restarting a speaker that was about
	// to open on its own. Only on the already-slow recovery path.
	lastLook time.Duration
}

func productionUnlockSeams() *unlockSeams {
	return &unlockSeams{
		reach: func(host string, port int) bool { return tcpReachable(host, port, 2*time.Second) },
		shell: func(host string) bool {
			out, err := sshHandshake(host, 1)
			return err == nil && strings.Contains(out, "STR_SSH_OK")
		},
		dial:         func(host string) (*tapConn, error) { return dialTAP(host, 5*time.Second) },
		poll:         2 * time.Second,
		step:         time.Second,
		firstStart:   func(model string) time.Duration { return agentWaitBudget(model) + unlockExtraWait },
		afterRestore: 60 * time.Second,
		secondStart:  120 * time.Second,
		afterRewrite: 15 * time.Second,
		settle:       30 * time.Second,
		grace:        45 * time.Second,
		restoreRetry: 3 * time.Second,
		// Both ports go silent within a few seconds of the command and stay so for
		// 36 s and more (docs/FIRMWARE-NOTES.md), so 25 s is plenty to tell a
		// restart that took from one the box ignored. After the unplug
		// prompt STR keeps watching for a couple of minutes, long enough for an
		// owner to reach the plug and the box to drop.
		restartDownWait:   25 * time.Second,
		downHold:          10 * time.Second,
		restartUnplugWait: 150 * time.Second,
		lastLook:          10 * time.Second,
	}
}

// speakerLive reports whether the speaker still answers on a port a restart
// takes down. :8090 (the Bose web API) is the primary signal; :17000 is checked
// too so a chassis that drops one but not the other is still seen to restart.
func speakerLive(env *unlockSeams, host string) bool {
	return env.reach(host, 8090) || env.reach(host, 17000)
}

func (a *App) unlockEnv() *unlockSeams {
	if a.unlockSeams != nil {
		return a.unlockSeams
	}
	return productionUnlockSeams()
}

// sshWatch looks at :22 from its own goroutine, so no write, restart command
// or shell check in the unlock leaves a gap.
type sshWatch struct {
	host   string
	tag    string
	logger *slog.Logger
	reach  func(host string, port int) bool
	live   func(host string) bool
	poll   time.Duration

	mu        sync.Mutex
	began     time.Time
	phase     string
	phaseAt   time.Time
	open      bool
	openSince time.Time
	lines     []string

	// liveness of the speaker itself (:8090/:17000), so a restart can be
	// confirmed by seeing it go down. upKnown guards the first observation (no
	// transition is logged for it). silentSince is the first of the failed
	// looks in a row.
	// rebootAt/rebootCredited credit a restart to the :17000 ledger the first
	// time the box is seen down after one was sent (H1).
	up             bool
	upKnown        bool
	silentSince    time.Time
	looking        bool // a look is running; on a dark speaker one takes seconds
	downHold       time.Duration
	rebootAt       time.Time
	rebootCredited bool

	// Set and read by the unlock itself, never by the watch goroutine.
	askUnplug   bool // someone sits in front of the progress line
	closingSeen bool // the restart after the restore was seen

	quit chan struct{}
	done chan struct{}
}

func startSSHWatch(host, tag string, logger *slog.Logger, env *unlockSeams) *sshWatch {
	now := time.Now()
	w := &sshWatch{host: host, tag: tag, logger: logger, reach: env.reach, poll: env.poll,
		downHold: env.downHold,
		live:     func(h string) bool { return speakerLive(env, h) },
		began:    now, phase: unlockPhaseWrite, phaseAt: now,
		quit: make(chan struct{}), done: make(chan struct{})}
	go w.run()
	return w
}

func (w *sshWatch) run() {
	defer close(w.done)
	for {
		// The phase is taken when the look STARTS. A look that began before a
		// restart was sent must not be booked on that restart.
		w.mu.Lock()
		at, phase, phaseAt := time.Now(), w.phase, w.phaseAt
		w.looking = true
		w.mu.Unlock()
		w.record(w.reach(w.host, 22), at, phase, phaseAt)
		w.recordLive(w.live(w.host), at, phase)
		w.mu.Lock()
		w.looking = false
		w.mu.Unlock()
		select {
		case <-w.quit:
			return
		case <-time.After(w.poll):
		}
	}
}

// recordLive logs each change of whether the speaker itself answers, and
// credits a restart to the :17000 ledger the first time it is seen DOWN after a
// "sys reboot" was sent. Seeing it go down is the only proof it restarted, so
// this is where the restart STR is allowed to claim is decided (H1).
func (w *sshWatch) recordLive(up bool, at time.Time, phase string) {
	w.mu.Lock()
	// A few seconds without an answer can be the network. A restart is silent
	// for 36 s and more, so only a silence of downHold counts. It does not have
	// to come back for that: a speaker that stays dark did go down.
	if up {
		w.silentSince = time.Time{}
	} else {
		if w.silentSince.IsZero() {
			w.silentSince = at
			if at.Before(w.rebootAt) {
				// This look was already running when the restart was sent, and the
				// speaker can go dark half a second later. Dated to the look's
				// start, the whole outage would count as older than the restart.
				w.silentSince = time.Now()
			}
		}
		if at.Sub(w.silentSince) < w.downHold {
			w.mu.Unlock()
			return
		}
	}
	changed := false
	switch {
	case !w.upKnown:
		w.upKnown = true
	case up != w.up:
		changed = true
	}
	w.up = up
	credit := !up && !w.silentSince.Before(w.rebootAt) && !w.rebootAt.IsZero() && !w.rebootCredited
	if credit {
		w.rebootCredited = true
	}
	total := at.Sub(w.began).Round(100 * time.Millisecond)
	w.mu.Unlock()

	if changed {
		word := "went down"
		now := "down"
		if up {
			word, now = "is back up", "up"
		}
		line := fmt.Sprintf("%s speaker %s, %q (%s in all)", at.Format("15:04:05"), word, phase, total)
		w.mu.Lock()
		w.lines = append(w.lines, line)
		w.mu.Unlock()
		w.logger.Info(w.tag+": speaker liveness changed", "host", w.host, "now", now, "phase", phase, "sinceUnlock", total)
	}
	if credit {
		noteTAPReboot(w.host)
		w.logger.Info(w.tag+": the speaker went down after a restart was sent; recording a confirmed restart", "host", w.host, "sinceUnlock", total)
	}
}

// rebootSent tells the watch a "sys reboot" just went out, so the next time it
// sees the speaker go down it credits that restart to the ledger.
func (w *sshWatch) rebootSent() {
	w.mu.Lock()
	w.rebootAt = time.Now()
	w.rebootCredited = false
	w.mu.Unlock()
}

// restartSeen reports whether the speaker went down after the last "sys reboot".
// It also gates the read-back lines: a read only says whether a write survived
// a restart once that restart was seen (H2).
func (w *sshWatch) restartSeen() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.rebootCredited
}

// restartUndecided reports whether the watch cannot say yet if the speaker went
// down after the last "sys reboot": a silence that began after it is still
// shorter than downHold, or a look is running. Both end by themselves within
// seconds.
func (w *sshWatch) restartUndecided() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	silent := !w.silentSince.IsZero() && !w.silentSince.Before(w.rebootAt)
	return !w.rebootCredited && (w.looking || silent)
}

func (w *sshWatch) currentPhase() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.phase
}

func (w *sshWatch) stop() {
	close(w.quit)
	<-w.done
}

func portWord(open bool) string {
	if open {
		return "open"
	}
	return "closed"
}

func (w *sshWatch) record(open bool, at time.Time, phase string, phaseAt time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if open == w.open {
		return
	}
	w.open = open
	if open {
		w.openSince = at
	}
	inPhase, total := at.Sub(phaseAt).Round(100*time.Millisecond), at.Sub(w.began).Round(100*time.Millisecond)
	w.lines = append(w.lines, fmt.Sprintf("%s port 22 %s, %s into %q (%s in all)", at.Format("15:04:05"), portWord(open), inPhase, phase, total))
	w.mu.Unlock()
	// Outside the lock: closing the cached transport dials into the network and
	// must not block a reader of openFor(). The port dropped means the kept
	// connection went with it.
	if !open {
		boxSSHClients.invalidateHost(w.host)
	}
	w.logger.Info(w.tag+": install access (port 22) changed", "host", w.host, "now", portWord(open), "phase", phase, "sincePhase", inPhase, "sinceUnlock", total)
	w.mu.Lock()
}

// enter starts the next phase.
func (w *sshWatch) enter(phase string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	now := time.Now()
	w.phase, w.phaseAt = phase, now
	w.lines = append(w.lines, fmt.Sprintf("%s %q begins, port 22 %s", now.Format("15:04:05"), phase, portWord(w.open)))
	w.logger.Info(w.tag+": unlock phase begins", "host", w.host, "phase", phase, "port22", portWord(w.open), "sinceUnlock", now.Sub(w.began).Round(100*time.Millisecond))
}

// note appends a free-form, timestamped line to the transcript, so a fact that
// is not a port change (a read-back verdict, say) still reaches the report's
// own "install access" section rather than depending on the capped log tail.
func (w *sshWatch) note(at time.Time, text string) {
	total := at.Sub(w.began).Round(100 * time.Millisecond)
	w.mu.Lock()
	w.lines = append(w.lines, fmt.Sprintf("%s %s (%s in all)", at.Format("15:04:05"), text, total))
	w.mu.Unlock()
}

// openFor reports whether :22 is open and for how long, counted from the start
// of the running phase at the earliest.
func (w *sshWatch) openFor() (bool, time.Duration) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.open {
		return false, 0
	}
	since := w.openSince
	if w.phaseAt.After(since) {
		since = w.phaseAt
	}
	return true, time.Since(since)
}

func (w *sshWatch) transcript() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return strings.Join(w.lines, "\n")
}

// awaitShell waits until :22 is open, has been for settle, and a command
// really runs behind it. An access that opens and closes again does not end
// the wait. An open-but-silent port is given env.grace past the budget, but
// never past the whole recovery's ceiling (installWaitRemaining), so the grace
// of the separate phases cannot stack into an open-ended wait (it is one grace
// for the recovery, not one per phase).
func (a *App) awaitShell(w *sshWatch, budget, settle time.Duration) bool {
	env := a.unlockEnv()
	deadline := time.Now().Add(budget)
	// The ceiling an open-but-silent port may run to is computed ONCE here, not
	// per iteration (M2). It is this phase's own deadline plus one grace, capped
	// by the whole recovery's single fixed deadline (installWaitUntil, set once
	// in recoverFailedUnlock). Reading installWaitRemaining() every loop made the
	// cap a moving target that never bit: now+remaining is always the same
	// absolute instant, so "before(ceiling)" flipped on rounding alone and the
	// grace of each phase could in effect stack. The absolute deadline is read
	// once and the separate grace windows can no longer add up.
	ceiling := deadline.Add(env.grace)
	if until, ok := a.installWaitUntilAbs(w.host); ok && until.Before(ceiling) {
		ceiling = until
	}
	var beat time.Time
	for {
		open, held := w.openFor()
		if open && held >= settle && env.shell(w.host) {
			return true
		}
		now := time.Now()
		if now.After(deadline) && (!open || now.After(ceiling)) {
			return false
		}
		if now.Sub(beat) >= 4*time.Second {
			a.emitInstallHeartbeatFor(w.host)
			beat = now
		}
		time.Sleep(env.step)
	}
}

// recoverFailedUnlock puts the stock cloud addresses back after an unlock that
// did not open :22 in time, restarts the speaker as the last act, and goes on
// watching :22 through all of it.
//
// The restart stays. It is what leaves the speaker in a clean state: the
// running firmware has read the injected address, and only a start makes sure
// it works with the stock ones. It is also one of the moments the access may
// open in, so leaving it out could cost exactly the case that works.
//
// opened means a shell answered; err is then the restore's failure, or nil.
func (a *App) recoverFailedUnlock(w *sshWatch) (opened bool, err error) {
	env, host := a.unlockEnv(), w.host
	// One fixed deadline for the whole recovery, set once: the phases below each
	// wait against it, so their grace windows cannot stack (M2). Per host, so a
	// second speaker's recovery never counts down over this one's (M3).
	a.setInstallWaitUntil(host, time.Now().Add(env.afterRestore+env.lastLook+env.secondStart+env.afterRewrite+2*env.restartDownWait))
	defer a.clearInstallWaitUntil(host)

	// Read the configuration back once now, after the first start and BEFORE the
	// restore, but only if that start's restart was actually SEEN: the read says
	// whether a write survived a restart, so without a confirmed restart it is
	// not an answer and is not logged as one (H2). The restore below sends
	// envswitch last, so the stock addresses it writes do persist.
	a.logUnlockLeftovers(w, "after the first start", w.restartSeen())

	w.enter(unlockPhaseRestore)
	err = a.resetBoseURLsViaTelnet(host)
	if err != nil {
		a.logger.Warn("telnet-enable: could not put the stock boseurls back yet, trying again shortly", "host", host, "err", err)
	}
	w.enter(unlockPhaseAfterRestore)
	opened = a.awaitShell(w, env.afterRestore, 0)
	if err != nil {
		err = a.resetBoseURLsViaTelnet(host)
	}
	if opened {
		return true, err
	}
	if err != nil {
		// No restart: it would start the speaker with the injected address, and
		// the caller must tell the owner the truth that the settings are NOT back.
		a.logger.Warn("telnet-enable: failed to restore stock boseurls on the recovery path; box may keep dialing the unlock URL until a manual factory reset", "host", host, "err", err)
		return false, err
	}

	// One last short look right before the restart: the access may be coming up
	// just now, and restarting would take it away. A brief wait here, only on the
	// recovery path, avoids restarting a speaker that was about to open on its
	// own (F).
	if a.awaitShell(w, env.lastLook, 0) {
		return true, nil
	}

	t, derr := env.dial(host)
	if derr != nil {
		a.logger.Warn("telnet-enable: stock boseurls are back, but the closing restart could not be sent", "host", host, "err", derr)
		return false, nil
	}
	w.enter(unlockPhaseSecondStart)
	// Nobody is asked to unplug here: the unlock is gone, so a power cut would
	// not open the access any more.
	a.confirmRestart(w, t, false)
	opened = a.awaitShell(w, env.secondStart, env.settle)
	w.closingSeen = w.restartSeen()
	a.logger.Info("telnet-enable: restored stock boseurls and sent a restart after a failed unlock", "host", host, "restartSeen", w.closingSeen, "opened", opened)
	if opened {
		return true, nil
	}
	// With the restore committed by a trailing envswitch, the injection should
	// be gone after this restart. Read back to confirm it on the next bundle
	// rather than assume it, but only now that a restart has been seen (H2); if
	// anything lingered, write stock once more (correctly ordered) WITHOUT
	// another restart and look a last time.
	if !a.logUnlockLeftovers(w, "after the closing restart", w.closingSeen) {
		return false, nil
	}
	w.enter(unlockPhaseRewrite)
	if rerr := a.resetBoseURLsViaTelnet(host); rerr != nil {
		a.logger.Warn("telnet-enable: the restart had undone the stock boseurls and they could not be written again", "host", host, "err", rerr)
		return a.awaitShell(w, env.afterRewrite, 0), rerr
	}
	return a.awaitShell(w, env.afterRewrite, 0), nil
}

// confirmRestart sends "sys reboot" over t and watches the speaker go down, the
// only proof that it restarts. If it keeps answering it is sent the command
// once more. With askUnplug it then asks the owner to pull the power and keeps
// watching: that is for the first start only, while the injection is written,
// because a power cut then runs it just as the command would. Returns as soon
// as the speaker is seen down, or the access opens. t is closed here.
func (a *App) confirmRestart(w *sshWatch, t *tapConn, askUnplug bool) bool {
	env, host := a.unlockEnv(), w.host
	send := func(t *tapConn) {
		w.rebootSent()
		sendTAPReboot(t, host)
		t.close()
		boxSSHClients.invalidateHost(host)
	}
	send(t)
	if a.waitForDown(w, env.restartDownWait) {
		return true
	}
	if open, _ := w.openFor(); open {
		return false
	}
	a.logger.Warn("telnet-enable: the speaker did not go down after the restart command; sending it again", "host", host)
	if t2, derr := env.dial(host); derr == nil {
		send(t2)
	} else {
		a.logger.Warn("telnet-enable: the restart command could not be sent again", "host", host, "err", derr)
	}
	if a.waitForDown(w, env.restartDownWait) {
		return true
	}
	if open, _ := w.openFor(); open || !askUnplug {
		return false
	}
	phase := w.currentPhase()
	w.enter(unlockPhaseUnplug)
	a.setUnplugHint(host, true)
	a.emitInstallHeartbeatFor(host)
	a.logger.Warn("telnet-enable: the speaker ignored the restart command twice; asking the owner to unplug it for about 10 s while the unlock is in place", "host", host)
	down := a.waitForDown(w, env.restartUnplugWait)
	a.setUnplugHint(host, false)
	a.emitInstallHeartbeatFor(host)
	w.enter(phase)
	if !down {
		a.logger.Warn("telnet-enable: the speaker was never seen to go down", "host", host)
	}
	return down
}

// waitForDown waits until the watch has seen the speaker go down after the last
// restart command. It ends early when :22 opens: that is what it is all for.
// A silence that is running when the budget ends is waited out: a look at a
// dark speaker takes about 6 s, so downHold can be reached after the budget,
// and the speaker would be sent a second restart although it is down.
func (a *App) waitForDown(w *sshWatch, budget time.Duration) bool {
	env := a.unlockEnv()
	deadline := time.Now().Add(budget)
	var beat time.Time
	for !w.restartSeen() {
		now := time.Now()
		if open, _ := w.openFor(); open {
			return false
		}
		if now.After(deadline) && !w.restartUndecided() {
			// The silence may have been credited since the loop's own check.
			return w.restartSeen()
		}
		if now.Sub(beat) >= 4*time.Second {
			a.emitInstallHeartbeatFor(w.host)
			beat = now
		}
		time.Sleep(env.step)
	}
	return true
}

// awaitSpeakerDown blocks until the speaker stops answering on :8090/:17000, or
// budget runs out. Used by the factory-reset bootstrap, which has no :22 watch
// of its own, to credit its restart honestly. Returns whether down was seen.
func (a *App) awaitSpeakerDown(host string, budget time.Duration) bool {
	env := a.unlockEnv()
	deadline := time.Now().Add(budget)
	var beat time.Time
	var silentSince time.Time
	for time.Now().Before(deadline) {
		if speakerLive(env, host) {
			silentSince = time.Time{}
		} else if silentSince.IsZero() {
			silentSince = time.Now()
		} else if time.Since(silentSince) >= env.downHold {
			return true
		}
		now := time.Now()
		if now.Sub(beat) >= 4*time.Second {
			a.emitInstallHeartbeatFor(host)
			beat = now
		}
		time.Sleep(env.poll)
	}
	return false
}

// logUnlockLeftovers reads the speaker's configuration back over :17000 and
// logs whether anything the unlock wrote (the placeholder host or the sshd
// payload) is still there, naming the moment. Returns true when something
// lingered. A read that fails is logged and counts as nothing left, so it never
// drives an extra write on its own.
//
// It reads only when a restart was CONFIRMED (confirmed): the read answers
// whether a write survived a restart, so without one it would not be an answer,
// and logging it as "injectionStillThere" would mislead the next diagnosis (H2).
// The verdict is also mirrored onto the watch transcript, which the failure
// report prints in its own section, so the 4 KB app-log tail can never push it
// out of a mailed report (Low).
func (a *App) logUnlockLeftovers(w *sshWatch, when string, confirmed bool) bool {
	host := w.host
	if !confirmed {
		a.logger.Info("telnet-enable: not reading the addresses back "+when+": no restart was seen, so what the speaker carries now would not say whether the write survives one", "host", host)
		w.note(time.Now(), "addresses not read back "+when+": no restart seen")
		return false
	}
	t, err := a.unlockEnv().dial(host)
	if err != nil {
		a.logger.Info("telnet-enable: could not read the speaker's addresses back "+when, "host", host, "err", err)
		w.note(time.Now(), "addresses could not be read back "+when)
		return false
	}
	defer t.close()
	reply, _ := t.send("getpdo CurrentSystemConfiguration")
	left := injectionLingers(reply)
	a.logger.Info("telnet-enable: read the speaker's addresses back "+when, "host", host, "injectionStillThere", left, "reply", strings.TrimSpace(reply))
	w.note(time.Now(), fmt.Sprintf("read the addresses back %s: injection still there = %v", when, left))
	return left
}

// injectionLingers reports whether a configuration read-back still carries the
// unlock. It matches the placeholder host and the stable core of the sshd
// payload, NOT the whole injection string: the firmware drops the defensive
// trailing " #" when it reloads the value, so matching remoteServicesInjection
// verbatim stopped recognising a reloaded value as a leftover (Low).
func injectionLingers(reply string) bool {
	return strings.Contains(reply, telnetEnableBase) || strings.Contains(reply, remoteServicesInjectionCore)
}

// sshWatchMemory keeps the last watch per speaker for the failure report.
var sshWatchMemory sync.Map // host -> sshWatchRecord

type sshWatchRecord struct {
	at   time.Time
	text string
}

// recentSSHWatch is the watch of an unlock that ended within the last half
// hour, or "".
func recentSSHWatch(host string) string {
	v, ok := sshWatchMemory.Load(host)
	if !ok {
		return ""
	}
	r := v.(sshWatchRecord)
	if time.Since(r.at) > 30*time.Minute {
		return ""
	}
	return r.text
}
