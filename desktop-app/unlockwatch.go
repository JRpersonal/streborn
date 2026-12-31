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
	}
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
	poll   time.Duration

	mu        sync.Mutex
	began     time.Time
	phase     string
	phaseAt   time.Time
	open      bool
	openSince time.Time
	lines     []string

	quit chan struct{}
	done chan struct{}
}

func startSSHWatch(host, tag string, logger *slog.Logger, env *unlockSeams) *sshWatch {
	now := time.Now()
	w := &sshWatch{host: host, tag: tag, logger: logger, reach: env.reach, poll: env.poll,
		began: now, phase: unlockPhaseWrite, phaseAt: now,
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
		w.mu.Unlock()
		w.record(w.reach(w.host, 22), at, phase, phaseAt)
		select {
		case <-w.quit:
			return
		case <-time.After(w.poll):
		}
	}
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
	var beat time.Time
	for {
		open, held := w.openFor()
		if open && held >= settle && env.shell(w.host) {
			return true
		}
		now := time.Now()
		if now.After(deadline) {
			ceiling := deadline.Add(env.grace)
			if rem := a.installWaitRemaining(); rem > 0 && now.Add(rem).Before(ceiling) {
				ceiling = now.Add(rem)
			}
			if !open || now.After(ceiling) {
				return false
			}
		}
		if now.Sub(beat) >= 4*time.Second {
			a.emitInstallHeartbeat()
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
	a.setInstallWaitUntil(time.Now().Add(env.afterRestore + env.secondStart + env.afterRewrite))
	defer a.clearInstallWaitUntil()

	// Read the configuration back once now, after the first start and BEFORE the
	// restore, and log whether the injection survived that start. The "(after)"
	// dump the unlock already logged shows only the runtime layer as it was
	// written, not what a restart keeps, so this is the one line that answers
	// whether the plain unlock's own write persists on this speaker. The restore
	// below sends envswitch last, so the stock addresses it writes do persist.
	a.logUnlockLeftovers(host, "after the first start")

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
		// No restart: it would start the speaker with the injected address.
		a.logger.Warn("telnet-enable: failed to restore stock boseurls on the recovery path; box may keep dialing the unlock URL until a manual factory reset", "host", host, "err", err)
		return false, err
	}

	// One last look right before the restart: the access may have come up in the
	// seconds since the wait above ended, and restarting would take it away.
	if a.awaitShell(w, 0, 0) {
		return true, nil
	}

	t, derr := env.dial(host)
	if derr != nil {
		a.logger.Warn("telnet-enable: stock boseurls are back, but the closing restart could not be sent", "host", host, "err", derr)
		return false, nil
	}
	w.enter(unlockPhaseSecondStart)
	sendTAPReboot(t, host)
	t.close()
	boxSSHClients.invalidateHost(host)
	a.logger.Info("telnet-enable: restored stock boseurls and rebooted after a failed unlock; still watching for SSH", "host", host)
	if a.awaitShell(w, env.secondStart, env.settle) {
		return true, nil
	}
	// With the restore now committed by a trailing envswitch, the injection
	// should be gone after this restart. Read back to confirm it on the next
	// bundle rather than assume it; if anything did linger, write stock once
	// more (correctly ordered) WITHOUT another restart and look a last time.
	if !a.logUnlockLeftovers(host, "after the closing restart") {
		return false, nil
	}
	w.enter(unlockPhaseRewrite)
	if rerr := a.resetBoseURLsViaTelnet(host); rerr != nil {
		a.logger.Warn("telnet-enable: the restart had undone the stock boseurls and they could not be written again", "host", host, "err", rerr)
		return a.awaitShell(w, env.afterRewrite, 0), rerr
	}
	return a.awaitShell(w, env.afterRewrite, 0), nil
}

// logUnlockLeftovers reads the speaker's configuration back over :17000 and
// logs whether anything the unlock wrote (the placeholder host or the sshd
// payload) is still there, naming the moment. Returns true when something
// lingered. A read that fails is logged and counts as nothing left, so it never
// drives an extra write on its own.
func (a *App) logUnlockLeftovers(host, when string) bool {
	t, err := a.unlockEnv().dial(host)
	if err != nil {
		a.logger.Info("telnet-enable: could not read the speaker's addresses back "+when, "host", host, "err", err)
		return false
	}
	defer t.close()
	reply, _ := t.send("getpdo CurrentSystemConfiguration")
	left := strings.Contains(reply, telnetEnableBase) || strings.Contains(reply, remoteServicesInjection)
	a.logger.Info("telnet-enable: read the speaker's addresses back "+when, "host", host, "injectionStillThere", left, "reply", strings.TrimSpace(reply))
	return left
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
