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
	} else {
		// The kept connection went with it.
		boxSSHClients.invalidateHost(w.host)
	}
	inPhase, total := at.Sub(phaseAt).Round(100*time.Millisecond), at.Sub(w.began).Round(100*time.Millisecond)
	w.lines = append(w.lines, fmt.Sprintf("%s port 22 %s, %s into %q (%s in all)", at.Format("15:04:05"), portWord(open), inPhase, phase, total))
	w.logger.Info(w.tag+": install access (port 22) changed", "host", w.host, "now", portWord(open), "phase", phase, "sincePhase", inPhase, "sinceUnlock", total)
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
// the wait.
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
		if now.After(deadline) && (!open || now.After(deadline.Add(env.grace))) {
			return false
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
	a.installWaitUntil = time.Now().Add(env.afterRestore + env.secondStart + env.afterRewrite)
	defer func() { a.installWaitUntil = time.Time{} }()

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
		// The restore may not have survived the restart, see below.
		return true, a.resetBoseURLsViaTelnet(host)
	}
	// On the CineMate a restore was found undone after the restart, once with
	// the whole injection back in place (2026-12-29 11:38). Look, and put it
	// right without another restart.
	if !a.unlockLeftovers(host) {
		return false, nil
	}
	w.enter(unlockPhaseRewrite)
	if rerr := a.resetBoseURLsViaTelnet(host); rerr != nil {
		a.logger.Warn("telnet-enable: the restart had undone the stock boseurls and they could not be written again", "host", host, "err", rerr)
	}
	return a.awaitShell(w, env.afterRewrite, 0), nil
}

// unlockLeftovers asks the speaker whether its configuration still carries
// anything the unlock wrote.
func (a *App) unlockLeftovers(host string) bool {
	t, err := a.unlockEnv().dial(host)
	if err != nil {
		a.logger.Info("telnet-enable: could not read the speaker's addresses back after the restart", "host", host, "err", err)
		return false
	}
	defer t.close()
	reply, _ := t.send("getpdo CurrentSystemConfiguration")
	left := strings.Contains(reply, telnetEnableBase) || strings.Contains(reply, remoteServicesInjection)
	a.logger.Info("telnet-enable: read the speaker's addresses back after the restart", "host", host, "leftovers", left, "reply", strings.TrimSpace(reply))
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
