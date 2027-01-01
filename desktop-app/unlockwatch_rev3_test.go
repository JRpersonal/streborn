package main

import (
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

// revApp builds an App wired to the fake speaker, with no real network and a
// discard logger, the way the third review's scenarios need it.
func revApp(s *fakeUnlockSpeaker) *App {
	a := newTestApp()
	a.httpClient = &http.Client{Transport: noHTTP{}}
	a.logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	if s.run == nil {
		s.run = map[string]string{
			"margeServerUrl": stockBoseURLs.marge, "statsServerUrl": stockBoseURLs.stats,
			"swUpdateUrl": stockBoseURLs.swUpdate, "bmxRegistryUrl": stockBoseURLs.bmx,
		}
	}
	if s.nv == nil {
		s.nv = cloneCfg(s.run)
	}
	a.unlockSeams = s.testSeams()
	return a
}

// progressLog captures every install:progress the backend would send the UI,
// so the minutes and the unplug prompt it shows during the unlock can be
// asserted without a Wails window.
type progressLog struct {
	mu   sync.Mutex
	rows []InstallProgress
}

func (pl *progressLog) sink() func(InstallProgress) {
	return func(p InstallProgress) {
		pl.mu.Lock()
		pl.rows = append(pl.rows, p)
		pl.mu.Unlock()
	}
}

func (pl *progressLog) any(pred func(InstallProgress) bool) bool {
	pl.mu.Lock()
	defer pl.mu.Unlock()
	for _, p := range pl.rows {
		if pred(p) {
			return true
		}
	}
	return false
}

// H1: a speaker that ignores "sys reboot" is sent it again and then its owner is
// asked to pull the power, and STR never records a restart it did not see. The
// unplug prompt reaches the progress line, and the restart ledger stays empty.
func TestUnlockIgnoredRestartAsksToUnplugAndClaimsNoRestart(t *testing.T) {
	const host = "fake-ignores"
	s := &fakeUnlockSpeaker{ignoresReboot: true}
	a := revApp(s)
	var pl progressLog
	a.progressSink = pl.sink()
	a.installPhase = "access"
	unlockReboots.Delete(host)
	tapReboots.Delete(host)
	defer func() { unlockReboots.Delete(host); tapReboots.Delete(host) }()

	start := time.Now()
	opened, note, err := a.ensureSSHOpen(host, "Cinemate", sshUnlockOptions{tag: "test", phase: "access", rememberReboot: true})
	if opened {
		t.Fatal("the speaker never opened its access; the unlock must not report success")
	}
	// It was asked to unplug (the progress line carried the prompt).
	if !pl.any(func(p InstallProgress) bool { return p.Unplug }) {
		t.Error("a speaker that ignored the restart twice was never asked to be unplugged")
	}
	// Twice for the first start, twice for the closing one.
	if r, _ := s.counts(); r != 4 {
		t.Errorf("the restart was sent %d times, want 4", r)
	}
	if !errors.Is(err, errUnlockRestartNotSeen) {
		t.Errorf("err = %v, want it to say no restart was seen", err)
	}
	for _, when := range []string{"after the first start", "after the closing restart"} {
		if !strings.Contains(note, "not read back "+when) || strings.Contains(note, "read the addresses back "+when) {
			t.Errorf("a read-back %s was logged as an answer without a restart", when)
		}
	}
	// And STR did NOT record a restart it never saw.
	if tapRebootSentSince(host, start) {
		t.Error("STR recorded a restart although the speaker never went down")
	}
	if _, ok := recentUnlockReboot(host); ok {
		t.Error("the next Install must not be held off as 'still restarting': nothing restarted")
	}
}

// M1 + M4: a speaker that answers "Command not found" to every stock write is
// not taken as restored. The restore is not confirmed, the speaker is NOT
// restarted, and the error says the settings could not be put back, not that
// they were.
func TestRejectedStockWritesAreNotConfirmedAndSpeakerNotRestarted(t *testing.T) {
	const host = "fake-rejects"
	s := &fakeUnlockSpeaker{rejectStock: true}
	a := revApp(s)
	a.installPhase = "access"
	unlockReboots.Delete(host)
	tapReboots.Delete(host)
	defer func() { unlockReboots.Delete(host); tapReboots.Delete(host) }()

	opened, _, err := a.ensureSSHOpen(host, "Cinemate", sshUnlockOptions{tag: "test", phase: "access", rememberReboot: true})
	if opened {
		t.Fatal("the access never opened")
	}
	if err == nil || !isRestoreFailed(err) {
		t.Fatalf("err = %v, want the restore-could-not-be-confirmed error (M4)", err)
	}
	// Exactly the first-start restart; the closing restart must NOT be sent when
	// the settings could not be put back (M4).
	if r, _ := s.counts(); r != 1 {
		t.Errorf("%d restarts; a speaker whose settings are not back must not be restarted again", r)
	}
	if strings.Contains(err.Error(), "restarted and") || strings.Contains(err.Error(), "restored and the speaker restarted") {
		t.Errorf("the error claims a restore/restart that did not happen: %q", err)
	}
}

func isRestoreFailed(err error) bool {
	return err != nil && strings.Contains(err.Error(), "could not be put back")
}

// F: the short look right before the closing restart catches an access that is
// just coming up, so a speaker about to open on its own is not restarted. If
// that look is removed, the restart fires.
func TestLastLookBeforeRestartAvoidsANeedlessRestart(t *testing.T) {
	const host = "fake-lastlook"
	// :22 opens with a shell shortly AFTER the afterRestore wait ends, i.e. in
	// the lastLook window, and never during the first start.
	s := &fakeUnlockSpeaker{onRestore: func(s *fakeUnlockSpeaker, n int) { s.later(1700*time.Millisecond, true, true) }}
	a := revApp(s)
	a.unlockSeams.lastLook = 1500 * time.Millisecond
	a.installPhase = "access"
	opened, _, _ := a.ensureSSHOpen(host, "Cinemate", sshUnlockOptions{tag: "test"})
	if !opened {
		t.Fatal("the access opened in the last look; the unlock should have gone on")
	}
	if r, _ := s.counts(); r != 1 {
		t.Errorf("%d restarts; the last look should have caught the access and skipped the closing restart", r)
	}
}

// G: after the closing restart, a settle keeps a port that only flickers open
// while the speaker goes down from being mistaken for a working access. With
// the settle dropped to zero, the flicker would be taken as success.
func TestSettleRejectsAFlickerWhileGoingDown(t *testing.T) {
	const host = "fake-flicker"
	s := &fakeUnlockSpeaker{onRestart: func(s *fakeUnlockSpeaker, n int) {
		if n == 2 { // the closing restart: open briefly, then down for good
			s.set(true, true)
			s.later(300*time.Millisecond, false, false)
		}
	}}
	a := revApp(s)
	a.installPhase = "access"
	opened, _, _ := a.ensureSSHOpen(host, "Cinemate", sshUnlockOptions{tag: "test"})
	if opened {
		t.Error("a port that only flickered open while the speaker went down was taken as a working access")
	}
}

// H: the read-back after the first start is actually performed, and its verdict
// is carried on the watch so the report shows it.
func TestFirstStartReadBackIsRecorded(t *testing.T) {
	const host = "fake-readback"
	s := &fakeUnlockSpeaker{}
	a := revApp(s)
	a.installPhase = "access"
	_, note, _ := a.ensureSSHOpen(host, "Cinemate", sshUnlockOptions{tag: "test"})
	if !strings.Contains(note, "read the addresses back after the first start") {
		t.Errorf("the first-start read-back is missing from the record:\n%s", note)
	}
}

// I: after the closing restart, the extra rewrite runs ONLY when the read-back
// still shows a leftover. On a speaker whose restore persisted, there must be no
// second restore.
func TestNoRewriteWhenNothingLingers(t *testing.T) {
	const host = "fake-clean-after"
	s := &fakeUnlockSpeaker{}
	a := revApp(s)
	a.installPhase = "access"
	a.ensureSSHOpen(host, "Cinemate", sshUnlockOptions{tag: "test"})
	if _, restores := s.counts(); restores != 1 {
		t.Errorf("%d restores; a clean read-back after the restart must not trigger a second one", restores)
	}
}

// I: when the read-back after the closing restart still finds a leftover, the
// recovery writes stock once more (the rewrite branch). If that read-back result
// is ignored, the rewrite never runs and the leftover stays.
func TestRewriteRunsWhenALeftoverSurvivesTheRestart(t *testing.T) {
	const host = "fake-leftover"
	s := &fakeUnlockSpeaker{reinjectOnRestart: true}
	a := revApp(s)
	a.installPhase = "access"
	a.ensureSSHOpen(host, "Cinemate", sshUnlockOptions{tag: "test"})
	// One restore on the recovery path, then a second (the rewrite) because the
	// read-back after the restart still showed the injection.
	if _, restores := s.counts(); restores != 2 {
		t.Errorf("%d restores; a leftover found after the restart must trigger the extra rewrite", restores)
	}
}

// J: the recovery sets a per-speaker countdown while it waits, and clears it
// after. Without it the progress line can never show how long is left.
func TestRecoverySetsAndClearsTheCountdown(t *testing.T) {
	const host = "fake-countdown"
	s := &fakeUnlockSpeaker{}
	a := revApp(s)
	a.installPhase = "access"
	w := startSSHWatch(host, "test", a.logger, a.unlockSeams)
	defer w.stop()
	done := make(chan struct{})
	go func() { a.recoverFailedUnlock(w); close(done) }()
	seen := false
	for i := 0; i < 400 && !seen; i++ {
		if a.installWaitRemaining(host) > 0 {
			seen = true
		}
		time.Sleep(5 * time.Millisecond)
	}
	<-done
	if !seen {
		t.Error("the recovery never set the countdown, so the progress line cannot show the minutes left")
	}
	if a.installWaitRemaining(host) != 0 {
		t.Error("the countdown was not cleared when the recovery ended")
	}
}

// K: an open-but-silent port is capped at the recovery's one fixed deadline, not
// given a fresh grace each phase. With a near deadline the wait stops at it, well
// before the per-phase grace would.
func TestGraceIsCappedByTheFixedDeadline(t *testing.T) {
	const host = "fake-cap"
	s := &fakeUnlockSpeaker{open: true} // :22 open but shellOK false: silent
	a := revApp(s)
	a.unlockSeams.grace = 500 * time.Millisecond
	w := startSSHWatch(host, "test", a.logger, a.unlockSeams)
	defer w.stop()
	time.Sleep(30 * time.Millisecond) // let the watch see :22 open
	a.setInstallWaitUntil(host, time.Now().Add(40*time.Millisecond))
	defer a.clearInstallWaitUntil(host)
	st := time.Now()
	a.awaitShell(w, 0, 0)
	if el := time.Since(st); el > 250*time.Millisecond {
		t.Errorf("awaitShell waited %v; the fixed deadline (40ms) must cap it well under the grace (500ms)", el)
	}
}

// L: the heartbeat carries the minutes left during the extra wait, and the
// unplug prompt while one is asked for.
func TestHeartbeatCarriesMinutesAndUnplug(t *testing.T) {
	const host = "fake-beat"
	a := newTestApp()
	a.logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	var pl progressLog
	a.progressSink = pl.sink()
	a.installPhase = "access"
	a.setInstallWaitUntil(host, time.Now().Add(90*time.Second))
	defer a.clearInstallWaitUntil(host)
	a.emitInstallHeartbeatFor(host)
	if !pl.any(func(p InstallProgress) bool { return p.RemainingMs > 0 }) {
		t.Error("the heartbeat did not carry the minutes left during the extra wait")
	}
	a.setUnplugHint(host, true)
	defer a.setUnplugHint(host, false)
	a.emitInstallHeartbeatFor(host)
	if !pl.any(func(p InstallProgress) bool { return p.Unplug }) {
		t.Error("the heartbeat did not carry the unplug prompt")
	}
}

// M: when the access opens late AND the stock-URL restore could not be
// confirmed, the restore error is carried back, not dropped. The install then
// still warns the owner that the cloud addresses may be wrong.
func TestLateOpenKeepsTheRestoreError(t *testing.T) {
	const host = "fake-late-open"
	s := &fakeUnlockSpeaker{rejectStock: true, onRestart: func(s *fakeUnlockSpeaker, n int) {
		if n == 1 {
			s.later(400*time.Millisecond, true, true) // opens during the afterRestore wait
		}
	}}
	a := revApp(s)
	a.installPhase = "access"
	opened, _, err := a.ensureSSHOpen(host, "Cinemate", sshUnlockOptions{tag: "test"})
	if !opened {
		t.Fatal("the access opened late; the unlock should have gone on")
	}
	if err == nil {
		t.Error("the restore error was dropped on a late open; the owner would not be warned the addresses may be wrong")
	}
}

// N: the recovery tries the restore a second time after the first failed, so a
// speaker that only takes the writes on the retry is restored and then
// restarted. Without the second try it would be abandoned as a restore failure.
func TestSecondRestoreTryIsMade(t *testing.T) {
	const host = "fake-second-restore"
	// The chassis rejects the stock writes of the whole first restore call (its
	// four internal attempts) and takes them on the second call.
	s := &fakeUnlockSpeaker{rejectStockFirstAttempts: 4}
	a := revApp(s)
	a.installPhase = "access"
	tapReboots.Delete(host)
	unlockReboots.Delete(host)
	defer func() { tapReboots.Delete(host); unlockReboots.Delete(host) }()
	_, _, err := a.ensureSSHOpen(host, "Cinemate", sshUnlockOptions{tag: "test", phase: "access", rememberReboot: true})
	// The restore eventually took (not the restore-failed error), so the closing
	// restart was allowed: two restarts in all.
	if isRestoreFailed(err) {
		t.Fatalf("err = %v; the second restore try should have put the settings back", err)
	}
	if r, _ := s.counts(); r != 2 {
		t.Errorf("%d restarts; with the restore eventually confirmed the closing restart must run", r)
	}
}

// H1: the request to unplug comes while the unlock is still written, so the
// power cut runs it and the install goes on.
func TestUnplugRequestComesWhileTheUnlockIsInPlace(t *testing.T) {
	const host = "fake-unplugged"
	s := &fakeUnlockSpeaker{ignoresReboot: true}
	a := revApp(s)
	a.unlockSeams.restartUnplugWait = 2 * time.Second
	a.installPhase = "access"
	var once sync.Once
	a.progressSink = func(p InstallProgress) {
		if !p.Unplug {
			return
		}
		once.Do(func() {
			if got := s.config("margeServerUrl"); !strings.Contains(got, telnetEnableBase) {
				t.Errorf("asked to unplug with margeServerUrl %q: a power cut would not run the unlock", got)
			}
			s.powerCycle()
			s.later(250*time.Millisecond, true, true)
		})
	}
	opened, note, err := a.ensureSSHOpen(host, "Cinemate", sshUnlockOptions{tag: "test", phase: "access"})
	if !opened || err != nil {
		t.Fatalf("opened=%v err=%v, want the install to go on after the power cut\n%s", opened, err, note)
	}
	if a.unplugHintActive(host) {
		t.Error("still asking to unplug after the speaker went down")
	}
	s.wantStock(t)
}

// Only the install shows the request, so an update or removal must not wait
// for a power cut nobody was asked for.
func TestNoUnplugWaitWithoutTheInstallScreen(t *testing.T) {
	s := &fakeUnlockSpeaker{ignoresReboot: true}
	a := revApp(s)
	_, note, _ := a.ensureSSHOpen("fake-ota", "", sshUnlockOptions{tag: "test"})
	if strings.Contains(note, unlockPhaseUnplug) {
		t.Error("waited for an unplugging nobody was asked for")
	}
}

// A restart seen only BEFORE the restore is not one after it.
func TestIgnoredClosingRestartIsNotClaimed(t *testing.T) {
	const host = "fake-closing-ignored"
	s := &fakeUnlockSpeaker{onRestart: func(s *fakeUnlockSpeaker, n int) {
		s.mu.Lock()
		s.ignoresReboot = true // from the second command on
		s.mu.Unlock()
	}}
	a := revApp(s)
	unlockReboots.Delete(host)
	_, note, err := a.ensureSSHOpen(host, "Cinemate", sshUnlockOptions{tag: "test", phase: "access", rememberReboot: true})
	if !errors.Is(err, errUnlockRestartNotSeen) {
		t.Errorf("err = %v, want it to say no restart was seen", err)
	}
	if _, ok := recentUnlockReboot(host); ok {
		t.Error("the next Install must not be held off for a restart nobody saw")
	}
	if strings.Contains(note, "read the addresses back after the closing restart") {
		t.Error("the closing read-back was taken as an answer without that restart")
	}
	if strings.Contains(note, unlockPhaseUnplug) {
		t.Error("asked to unplug although the unlock was already taken back")
	}
}

// A few seconds without an answer are the network, not a restart.
func TestAShortGapIsNotARestart(t *testing.T) {
	w := &sshWatch{host: "fake-gap", tag: "test", logger: slog.New(slog.NewTextHandler(io.Discard, nil)), began: time.Now(), downHold: 10 * time.Second}
	defer tapReboots.Delete(w.host)
	w.recordLive(true, time.Now(), "x")
	w.rebootSent()
	at := time.Now()
	for _, look := range []struct {
		sec  int
		up   bool
		want bool
	}{{2, false, false}, {4, false, false}, {6, false, false}, {8, true, false}, {10, false, false}, {18, false, false}, {21, false, true}} {
		w.recordLive(look.up, at.Add(time.Duration(look.sec)*time.Second), "x")
		if got := w.restartSeen(); got != look.want {
			t.Fatalf("after %d s: restart seen = %v, want %v", look.sec, got, look.want)
		}
	}
}

// A ->OK in the middle of a reply that arrives in pieces does not end it.
func TestReplyInPiecesIsReadWhole(t *testing.T) {
	mine, theirs := net.Pipe()
	defer func() { _ = mine.Close() }()
	go func() {
		for _, part := range []string{"a\n->", "OK\n->"} {
			_, _ = io.WriteString(theirs, part)
			time.Sleep(50 * time.Millisecond)
		}
	}()
	c := &tapConn{conn: mine}
	if got := c.drain(2 * time.Second); got != "a\n->OK\n->" {
		t.Errorf("read %q, the rest would be taken for the next command's reply", got)
	}
}

// Which result a failed unlock ends in.
func TestUnlockResult(t *testing.T) {
	notSeen := errors.Join(errUnlockDidNotOpenSSH, errUnlockRestartNotSeen)
	for _, c := range []struct {
		name         string
		err          error
		sent, onLAN  bool
		model        string
		code, advice string
	}{
		{"restarted", errUnlockDidNotOpenSSH, true, true, "SoundTouch 20", "restarting-after-unlock", ""},
		{"first start seen, closing restart ignored", notSeen, true, true, "CineMate", "speaker-did-not-restart", didNotRestartAdvice},
		{"both restarts ignored", notSeen, false, true, "CineMate", "speaker-did-not-restart", didNotRestartAdvice},
		{"both ignored, Portable", notSeen, false, true, "SoundTouch Portable", "speaker-did-not-restart", didNotRestartPortableAdvice},
		{"ignored, now off the LAN", notSeen, true, false, "CineMate", "", ""},
		{"settings not put back", errUnlockRestoreFailed, true, true, "CineMate", "restore-failed", ""},
		{"account refused", errBootstrapAccountRefused, true, true, "Wave", "speaker-not-set-up", ""},
		{"account refused, closing restart ignored", errors.Join(errBootstrapAccountRefused, errUnlockRestartNotSeen), true, true, "Wave", "speaker-did-not-restart", didNotRestartAdvice},
		{"no unlock ran", errSetupPortClosed, false, true, "SoundTouch 20", "install-window-closed", ""},
		{"no unlock ran, off the LAN", errSetupPortClosed, false, false, "SoundTouch 20", "", ""},
	} {
		asked := false
		code, advice := unlockResult(c.err, c.sent, func() bool { asked = true; return c.onLAN }, c.model)
		if code != c.code || advice != c.advice {
			t.Errorf("%s: got %q / %q, want %q / %q", c.name, code, advice, c.code, c.advice)
		}
		// Right after the restart command the ports still answer.
		if c.code == "restarting-after-unlock" && asked {
			t.Errorf("%s: measured :8090 on a speaker that is restarting", c.name)
		}
	}
}

// The advice for a speaker that only has to restart does not mention the stick.
func TestDidNotRestartAdvice(t *testing.T) {
	for _, adv := range []string{didNotRestartAdvice, didNotRestartPortableAdvice} {
		if strings.Contains(strings.ToLower(adv), "stick") {
			t.Errorf("stick advice for a speaker that only has to restart: %q", adv)
		}
	}
	if !strings.Contains(didNotRestartPortableAdvice, "AUX") || strings.Contains(didNotRestartPortableAdvice, "nplug") {
		t.Error("a Portable cannot be unplugged")
	}
}

// The budget for the restart can end while the speaker is already dark: the
// first look at it is still running, or its silence is shorter than downHold.
// Either way it is not sent the command again.
func TestSilenceAtTheEndOfTheBudgetIsWaitedOut(t *testing.T) {
	ms := time.Millisecond
	for _, c := range []struct {
		name           string
		look, downFor  time.Duration
		hold           time.Duration
		wantDown       bool
		wantedRestarts int
	}{
		{"silence running", 0, 3 * time.Second, 500 * ms, true, 1},
		{"first look running", 300 * ms, 3 * time.Second, 500 * ms, true, 1},
		// A gap is no restart, so that one is sent again. It also ends.
		{"only a gap", 0, 400 * ms, 5 * time.Second, false, 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			const host = "fake-silence"
			defer tapReboots.Delete(host)
			s := &fakeUnlockSpeaker{downFor: c.downFor}
			a := revApp(s)
			env := a.unlockSeams
			env.restartDownWait, env.downHold = 200*ms, c.hold
			reach := env.reach
			env.reach = func(h string, port int) bool {
				if !s.liveNow() {
					time.Sleep(c.look) // a dark port answers only with a timeout
				}
				return reach(h, port)
			}
			w := startSSHWatch(host, "test", a.logger, env)
			defer w.stop()
			shell, err := env.dial(host)
			if err != nil {
				t.Fatal(err)
			}
			if down := a.confirmRestart(w, shell, false); down != c.wantDown {
				t.Errorf("seen down = %v, want %v", down, c.wantDown)
			}
			if n, _ := s.counts(); n != c.wantedRestarts {
				t.Errorf("the restart was sent %d times, want %d", n, c.wantedRestarts)
			}
		})
	}
}

// A look takes seconds and can be running when the restart is sent. The speaker
// is dark when it ends, and that outage is the restart's.
func TestLookRunningWhileTheRestartIsSentStillCounts(t *testing.T) {
	const host = "fake-straddle"
	defer tapReboots.Delete(host)
	w := &sshWatch{host: host, tag: "test", logger: slog.New(slog.NewTextHandler(io.Discard, nil)), began: time.Now(), downHold: 10 * time.Second}
	w.recordLive(true, time.Now(), "x")
	lookBegan := time.Now()
	time.Sleep(20 * time.Millisecond)
	w.rebootSent()
	time.Sleep(20 * time.Millisecond)
	w.recordLive(false, lookBegan, "x")
	if w.restartSeen() {
		t.Error("counted after a single look")
	}
	w.recordLive(false, time.Now().Add(11*time.Second), "x")
	if !w.restartSeen() {
		t.Error("the outage right after the restart was not counted as that restart")
	}

	// Windows' clock moves in steps, so a look can carry the command's own time.
	w.recordLive(true, time.Now(), "x")
	w.rebootSent()
	w.recordLive(false, w.rebootAt, "x")
	w.recordLive(false, w.rebootAt.Add(11*time.Second), "x")
	if !w.restartSeen() {
		t.Error("an outage first seen in the same clock step was not counted")
	}
}

// A speaker that never went down has been looked at all that time already, so
// the first start's wait is not added on top.
func TestIgnoredRestartDoesNotLengthenTheFirstStart(t *testing.T) {
	var mu sync.Mutex
	var sent, restored time.Time
	s := &fakeUnlockSpeaker{ignoresReboot: true}
	s.onRestart = func(_ *fakeUnlockSpeaker, n int) {
		mu.Lock()
		defer mu.Unlock()
		if n == 1 {
			sent = time.Now()
		}
	}
	s.onRestore = func(_ *fakeUnlockSpeaker, n int) {
		mu.Lock()
		defer mu.Unlock()
		if n == 1 {
			restored = time.Now()
		}
	}
	a := revApp(s)
	a.unlockSeams.restartDownWait = time.Second
	a.unlockSeams.firstStart = func(string) time.Duration { return 2 * time.Second }
	_, _, _ = a.ensureSSHOpen("fake-budget", "", sshUnlockOptions{tag: "test"})
	mu.Lock()
	defer mu.Unlock()
	// Two seconds of looking for the restart use up the two-second budget.
	if took := restored.Sub(sent); took <= 0 || took > 3300*time.Millisecond {
		t.Errorf("the restore came %s after the restart command, want about 2 s", took)
	}
}
