package main

import (
	"bufio"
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

// fakeUnlockSpeaker is a speaker with a :17000 shell, a two-layer configuration
// and a :22 that opens when the test says so. Its clock is the unlock itself:
// every restart and every restore write is an event the test can hang a rule on.
//
// The two layers model the measurement in telnet_bootstrap_marge.go that H1
// turns on: `sys configuration` writes the RUNNING layer only; `envswitch
// boseurls set` sets its own two keys in the running layer and then commits the
// WHOLE running layer to non-volatile storage; a restart loads non-volatile
// back into the running layer. So a `sys configuration` write that is not
// followed by an envswitch does not survive a restart.
type fakeUnlockSpeaker struct {
	mu       sync.Mutex
	run      map[string]string // the running layer, what getpdo returns
	nv       map[string]string // committed, what a restart loads
	open     bool              // :22 accepts
	shellOK  bool              // a command runs behind it
	opens    int               // how often it opened
	accepted int               // which opening a shell answered on last
	restarts int
	restores int
	// closeOnStock drops the connection on a stock restore write, so the restore
	// errors while a fresh dial (the closing reboot) would still succeed.
	closeOnStock bool

	onRestart func(s *fakeUnlockSpeaker, n int)
	onRestore func(s *fakeUnlockSpeaker, n int)
}

type noHTTP struct{}

func (noHTTP) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("no HTTP here")
}

func cloneCfg(m map[string]string) map[string]string {
	c := map[string]string{}
	for k, v := range m {
		c[k] = v
	}
	return c
}

func (s *fakeUnlockSpeaker) set(open, shell bool) {
	s.mu.Lock()
	if open && !s.open {
		s.opens++
	}
	s.open, s.shellOK = open, shell
	s.mu.Unlock()
}

func (s *fakeUnlockSpeaker) later(d time.Duration, open, shell bool) {
	time.AfterFunc(d, func() { s.set(open, shell) })
}

func (s *fakeUnlockSpeaker) config(key string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.run[key]
}

func (s *fakeUnlockSpeaker) counts() (restarts, restores int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.restarts, s.restores
}

func (s *fakeUnlockSpeaker) serve(c net.Conn) {
	defer func() { _ = c.Close() }()
	_, _ = io.WriteString(c, "->")
	r := bufio.NewScanner(c)
	for r.Scan() {
		line, reply := strings.TrimSpace(r.Text()), "OK\n->"
		s.mu.Lock()
		if s.run == nil {
			s.run = map[string]string{}
		}
		if s.nv == nil {
			s.nv = cloneCfg(s.run)
		}
		switch {
		case line == "sys reboot":
			s.restarts++
			n := s.restarts
			s.run = cloneCfg(s.nv) // a start loads what was committed
			s.mu.Unlock()
			if s.onRestart != nil {
				s.onRestart(s, n)
			}
			s.mu.Lock()
		case strings.HasPrefix(line, "envswitch boseurls set"):
			// Set the two keys it owns in the running layer, then commit the
			// whole running layer: this is what makes any sys configuration
			// written BEFORE it survive, and any written AFTER it not.
			p := strings.Split(line, `"`)
			if len(p) >= 4 {
				s.run["margeServerUrl"] = p[1]
				s.run["swUpdateUrl"] = p[3]
			}
			s.nv = cloneCfg(s.run)
		case strings.HasPrefix(line, "sys configuration "):
			kv := strings.SplitN(strings.TrimPrefix(line, "sys configuration "), " ", 2)
			if s.closeOnStock && kv[0] == "margeServerUrl" && !strings.Contains(kv[1], telnetEnableBase) {
				// A stock restore write: drop the connection so the restore errors.
				s.mu.Unlock()
				return
			}
			s.run[kv[0]] = strings.Trim(kv[1], `"`)
			// The last sys configuration line of a restore (stock bmx).
			if kv[0] == "bmxRegistryUrl" && !strings.Contains(kv[1], telnetEnableBase) {
				s.restores++
				n := s.restores
				s.mu.Unlock()
				if s.onRestore != nil {
					s.onRestore(s, n)
				}
				s.mu.Lock()
			}
		case strings.HasPrefix(line, "getpdo"):
			reply = ""
			for k, v := range s.run {
				reply += k + " {\n  text: \"" + v + "\"\n}\n"
			}
			reply += "->OK\n->"
		}
		s.mu.Unlock()
		if _, err := io.WriteString(c, reply); err != nil {
			return
		}
	}
}

func (s *fakeUnlockSpeaker) testSeams() *unlockSeams {
	return &unlockSeams{
		reach: func(_ string, port int) bool {
			if port == 17000 {
				return true
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			return port == 22 && s.open
		},
		shell: func(string) bool {
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.open && s.shellOK {
				s.accepted = s.opens
				return true
			}
			return false
		},
		dial: func(string) (*tapConn, error) {
			mine, theirs := net.Pipe()
			go s.serve(theirs)
			c := &tapConn{conn: mine}
			c.drain(60 * time.Millisecond)
			return c, nil
		},
		poll: 5 * time.Millisecond, step: 5 * time.Millisecond,
		firstStart:   func(string) time.Duration { return 300 * time.Millisecond },
		afterRestore: 900 * time.Millisecond, secondStart: 2500 * time.Millisecond,
		afterRewrite: 200 * time.Millisecond, settle: 900 * time.Millisecond, grace: 100 * time.Millisecond,
		restoreRetry: 10 * time.Millisecond,
	}
}

// unlock runs ensureSSHOpen against the speaker with waits short enough for a
// test, and long enough that the :17000 dialogue fits between them.
func (s *fakeUnlockSpeaker) unlock(t *testing.T, host string) (opened bool, note string, err error) {
	t.Helper()
	if s.run == nil {
		s.run = map[string]string{
			"margeServerUrl": stockBoseURLs.marge, "statsServerUrl": stockBoseURLs.stats,
			"swUpdateUrl": stockBoseURLs.swUpdate, "bmxRegistryUrl": stockBoseURLs.bmx,
		}
	}
	if s.nv == nil {
		s.nv = cloneCfg(s.run)
	}
	a := newTestApp()
	a.httpClient = &http.Client{Transport: noHTTP{}}
	a.logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	a.unlockSeams = s.testSeams()
	unlockReboots.Delete(host)
	return a.ensureSSHOpen(host, "Cinemate", sshUnlockOptions{tag: "test", rememberReboot: true})
}

func (s *fakeUnlockSpeaker) wantStock(t *testing.T) {
	t.Helper()
	for k, want := range map[string]string{
		"margeServerUrl": stockBoseURLs.marge, "statsServerUrl": stockBoseURLs.stats,
		"swUpdateUrl": stockBoseURLs.swUpdate, "bmxRegistryUrl": stockBoseURLs.bmx,
	} {
		if got := s.config(k); got != want {
			t.Errorf("%s = %q, want the stock address", k, got)
		}
	}
}

// Whatever phase :22 opens in, the unlock goes on with the install, records
// the phase, and restarts the speaker no more often than it had to by then.
func TestUnlockGoesOnInWhicheverPhaseSSHOpens(t *testing.T) {
	ms := time.Millisecond
	cases := []struct {
		name     string
		speaker  *fakeUnlockSpeaker
		phase    string
		restarts int
	}{
		{"in time, first start", &fakeUnlockSpeaker{onRestart: func(s *fakeUnlockSpeaker, n int) { s.later(50*ms, true, true) }},
			unlockPhaseFirstStart, 1},
		{"during the restore writes", &fakeUnlockSpeaker{onRestore: func(s *fakeUnlockSpeaker, n int) { s.set(true, true) }},
			unlockPhaseRestore, 1},
		{"second start", &fakeUnlockSpeaker{onRestart: func(s *fakeUnlockSpeaker, n int) {
			if n == 2 {
				s.later(500*ms, true, true)
			}
		}}, unlockPhaseSecondStart, 2},
		// The port answers for a moment while the speaker is going down, and
		// comes back for good after the start.
		{"open while going down, then up again", &fakeUnlockSpeaker{onRestart: func(s *fakeUnlockSpeaker, n int) {
			if n == 2 {
				s.set(true, true)
				s.later(700*ms, false, false)
				s.later(1100*ms, true, true)
			}
		}}, unlockPhaseSecondStart, 2},
		// A port without a shell is not an install access.
		{"opens without a shell, drops, comes back", &fakeUnlockSpeaker{onRestart: func(s *fakeUnlockSpeaker, n int) {
			if n == 1 {
				s.later(30*ms, true, false)
				s.later(120*ms, false, false)
			} else {
				s.later(500*ms, true, true)
			}
		}}, unlockPhaseSecondStart, 2},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			host := "fake-" + strings.ReplaceAll(c.name, " ", "-")
			opened, note, err := c.speaker.unlock(t, host)
			if !opened || err != nil {
				t.Fatalf("opened=%v err=%v, want the install to go on\n%s", opened, err, note)
			}
			if restarts, _ := c.speaker.counts(); restarts != c.restarts {
				t.Errorf("%d restarts, want %d", restarts, c.restarts)
			}
			if c.speaker.accepted != c.speaker.opens {
				t.Errorf("went on with opening %d, but the speaker closed that one again", c.speaker.accepted)
			}
			// The last opening is the one that counted.
			last := ""
			for _, l := range strings.Split(note, "\n") {
				if strings.Contains(l, "port 22 open,") {
					last = l
				}
			}
			if !strings.Contains(last, `"`+c.phase+`"`) {
				t.Errorf("recorded opening %q, want phase %q\n%s", last, c.phase, note)
			}
			if !strings.Contains(recentSSHWatch(host), last) {
				t.Error("the failure report does not get the watch")
			}
			if _, ok := recentUnlockReboot(host); ok {
				t.Error("a successful unlock must not hold back the next Install")
			}
			c.speaker.wantStock(t)
		})
	}
}

// :22 never opens: stock addresses, exactly one closing restart, a watch that
// is stopped, and a quick second press does not start another unlock.
func TestUnlockThatNeverOpensLeavesAStockSpeaker(t *testing.T) {
	t.Parallel()
	s := &fakeUnlockSpeaker{}
	reaches := 0
	a := newTestApp()
	a.httpClient = &http.Client{Transport: noHTTP{}}
	a.logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	env := s.testSeams()
	baseReach := env.reach
	env.reach = func(h string, p int) bool {
		s.mu.Lock()
		reaches++
		s.mu.Unlock()
		return baseReach(h, p)
	}
	a.unlockSeams = env
	unlockReboots.Delete("fake-never")
	opened, note, err := a.ensureSSHOpen("fake-never", "Cinemate", sshUnlockOptions{tag: "test", rememberReboot: true})
	if opened || !errors.Is(err, errUnlockDidNotOpenSSH) {
		t.Fatalf("opened=%v err=%v", opened, err)
	}
	if restarts, _ := s.counts(); restarts != 2 {
		t.Errorf("%d restarts, want the unlock's and the closing one", restarts)
	}
	if _, ok := recentUnlockReboot("fake-never"); !ok {
		t.Error("the restart is not remembered: a fast second press would unlock again")
	}
	if strings.Contains(note, "port 22 open,") || !strings.Contains(note, unlockPhaseSecondStart) {
		t.Errorf("the record must show every phase and no opening:\n%s", note)
	}
	s.wantStock(t)
	// M8: the watch must be stopped once the unlock returns. If it is not, its
	// poll goes on looking at :22 after we stop counting.
	s.mu.Lock()
	before := reaches
	s.mu.Unlock()
	time.Sleep(60 * time.Millisecond)
	s.mu.Lock()
	after := reaches
	s.mu.Unlock()
	if after != before {
		t.Errorf("the watch kept polling after the unlock returned: %d more looks", after-before)
	}
}

// H1: after the unlock, the restore and a further power-up, nothing the unlock
// wrote is left in the running layer OR in what the next start would load. With
// the restore's envswitch written last, the stock sys configuration lines are
// committed; with it written only first (the old order) statsServerUrl and
// bmxRegistryUrl would come back as str-setup.invalid after this power-up.
func TestUnlockLeavesNothingInjectedAfterANextStart(t *testing.T) {
	t.Parallel()
	s := &fakeUnlockSpeaker{}
	if opened, _, _ := s.unlock(t, "fake-commit"); opened {
		t.Fatal("nothing opened :22 in this case")
	}
	s.wantStock(t)
	// One more power-up: the running layer is loaded from what was committed.
	s.serveOne("sys reboot")
	for k, v := range map[string]string{
		"margeServerUrl": stockBoseURLs.marge, "statsServerUrl": stockBoseURLs.stats,
		"swUpdateUrl": stockBoseURLs.swUpdate, "bmxRegistryUrl": stockBoseURLs.bmx,
	} {
		if got := s.config(k); got != v {
			t.Errorf("after the next start %s = %q, want the stock address (the restore did not persist)", k, got)
		}
	}
}

// serveOne runs one :17000 command against the speaker's own state (for tests
// that need a bare power-up after the unlock).
func (s *fakeUnlockSpeaker) serveOne(line string) {
	mine, theirs := net.Pipe()
	go s.serve(theirs)
	c := &tapConn{conn: mine}
	c.drain(500 * time.Millisecond)
	_, _ = c.send(line)
	c.close()
}

// M4: when the stock-URL restore cannot be written (the speaker dropped off
// :17000), the recovery must NOT send the closing restart. Restarting would
// start the speaker on the injected address, against the promise that a failed
// attempt leaves it as it was.
func TestRecoveryDoesNotRestartWhenRestoreFails(t *testing.T) {
	t.Parallel()
	// The restore writes fail (the speaker drops the TAP connection on a stock
	// write), but a fresh dial for the closing reboot would succeed. The code
	// must still refuse to restart, since restarting would start the speaker on
	// the injection.
	s := &fakeUnlockSpeaker{closeOnStock: true}
	opened, _, err := s.unlock(t, "fake-restore-fails")
	if opened || err == nil {
		t.Fatalf("opened=%v err=%v, want a reported restore failure", opened, err)
	}
	if restarts, _ := s.counts(); restarts != 1 {
		t.Errorf("%d restarts; a failed restore must not be followed by the closing restart", restarts)
	}
}

// M16: a leftover is recognised by the placeholder marge host, not only by the
// sshd payload string. On the box the payload lives in a field getpdo does not
// echo, so without the placeholder check a surviving injection reads as clean.
func TestLeftoversRecognisedByThePlaceholderHost(t *testing.T) {
	t.Parallel()
	s := &fakeUnlockSpeaker{run: map[string]string{
		"margeServerUrl": telnetEnableBase + "/", "statsServerUrl": stockBoseURLs.stats,
		"swUpdateUrl": stockBoseURLs.swUpdate, "bmxRegistryUrl": stockBoseURLs.bmx,
	}}
	s.nv = cloneCfg(s.run)
	a := newTestApp()
	a.logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	a.unlockSeams = s.testSeams()
	if !a.logUnlockLeftovers("fake-left", "after the closing restart") {
		t.Error("a placeholder marge host left in the configuration was not recognised as a leftover")
	}
	// A fully stock speaker reads clean.
	clean := &fakeUnlockSpeaker{run: map[string]string{
		"margeServerUrl": stockBoseURLs.marge, "statsServerUrl": stockBoseURLs.stats,
		"swUpdateUrl": stockBoseURLs.swUpdate, "bmxRegistryUrl": stockBoseURLs.bmx,
	}}
	clean.nv = cloneCfg(clean.run)
	a2 := newTestApp()
	a2.logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	a2.unlockSeams = clean.testSeams()
	if a2.logUnlockLeftovers("fake-clean", "after the closing restart") {
		t.Error("a stock configuration was reported as still carrying the injection")
	}
}

// The report a user mails names what :22 did, phase by phase.
func TestFailureReportCarriesTheWatch(t *testing.T) {
	line := `12:03:47 port 22 open, 1.2s into "putting the original addresses back" (3m3s in all)`
	if got := formatFailureReport(failureReport{SSHWatch: line}); !strings.Contains(got, "install access (port 22) during the last unlock") || !strings.Contains(got, line) {
		t.Errorf("the watch is missing from the report:\n%s", got)
	}
	sshWatchMemory.Store("fake-old", sshWatchRecord{at: time.Now().Add(-time.Hour), text: line})
	if recentSSHWatch("fake-old") != "" {
		t.Error("an hour-old unlock is not this failure")
	}
}

// M19: the real failure report must pull the watch out of the per-host memory,
// not leave the field empty.
func TestUpdateFailureReportPullsInTheWatch(t *testing.T) {
	line := `17:21:05 port 22 open, 2.0s into "the second start" (6m0s in all)`
	sshWatchMemory.Store("fake-report", sshWatchRecord{at: time.Now(), text: line})
	defer sshWatchMemory.Delete("fake-report")
	a := newTestApp()
	a.logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	got := a.UpdateFailureReport("fake-report", 22, "access", "no shell", "1.2.3")
	if !strings.Contains(got, line) {
		t.Errorf("the failure report did not carry the recent watch:\n%s", got)
	}
}

// The progress line has minutes only during the extra wait, and the production
// waits are what the PR states, with a settle that is neither zero nor long
// enough to miss an access that opens in the second start (M14).
func TestProductionUnlockWaitsAreBounded(t *testing.T) {
	env := productionUnlockSeams()
	if got := env.firstStart("Cinemate"); got != 240*time.Second {
		t.Errorf("first wait %s, want it unchanged at 240 s", got)
	}
	if extra := env.afterRestore + env.secondStart + env.afterRewrite; extra != 195*time.Second {
		t.Errorf("extra wait %s; the PR and the progress text say up to about four minutes", extra)
	}
	if env.settle == 0 {
		t.Error("a zero settle would accept a port that only flickered open while the speaker goes down")
	}
	if env.settle >= env.secondStart {
		t.Error("an access that opens in the second start could never be accepted")
	}
}

// The grace a second Install press is held off for is measured from the restart
// that was sent, not from when the recovery finished watching, so the advice to
// wait a minute and try again lines up with what the preflight then reports.
func TestUnlockRebootGraceRunsFromTheRestart(t *testing.T) {
	host := "fake-grace"
	tapReboots.Store(host, time.Now().Add(-90*time.Second))
	defer tapReboots.Delete(host)
	unlockReboots.Delete(host)
	defer unlockReboots.Delete(host)
	markUnlockReboot(host)
	since, ok := recentUnlockReboot(host)
	if !ok {
		t.Fatal("the restart was not remembered")
	}
	if since < 80*time.Second {
		t.Errorf("grace counted %s; it must run from the restart (about 90 s ago), not from now", since)
	}
}
