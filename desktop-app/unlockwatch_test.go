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

// fakeUnlockSpeaker is a speaker with a :17000 shell, a configuration and a
// :22 that opens when the test says so. Its clock is the unlock itself: every
// restart and every restore write is an event the test can hang a rule on.
type fakeUnlockSpeaker struct {
	mu        sync.Mutex
	cfg       map[string]string
	open      bool // :22 accepts
	shellOK   bool // a command runs behind it
	opens     int  // how often it opened
	accepted  int  // which opening a shell answered on last
	restarts  int
	restores  int
	loseSaved bool // a restart brings the unlock's addresses back
	saved     map[string]string

	onRestart func(s *fakeUnlockSpeaker, n int)
	onRestore func(s *fakeUnlockSpeaker, n int)
}

type noHTTP struct{}

func (noHTTP) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("no HTTP here")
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
	return s.cfg[key]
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
		switch {
		case line == "sys reboot":
			s.restarts++
			n := s.restarts
			if n == 2 && s.loseSaved {
				for k, v := range s.saved {
					s.cfg[k] = v
				}
			}
			s.mu.Unlock()
			if s.onRestart != nil {
				s.onRestart(s, n)
			}
			s.mu.Lock()
		case strings.HasPrefix(line, "sys configuration "):
			kv := strings.SplitN(strings.TrimPrefix(line, "sys configuration "), " ", 2)
			s.cfg[kv[0]] = strings.Trim(kv[1], `"`)
			if strings.Contains(kv[1], telnetEnableBase) {
				s.saved[kv[0]] = s.cfg[kv[0]]
			}
			// The last command of a restore.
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
			for k, v := range s.cfg {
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

// unlock runs ensureSSHOpen against the speaker with waits short enough for a
// test, and long enough that the :17000 dialogue fits between them.
func (s *fakeUnlockSpeaker) unlock(t *testing.T, host string) (opened bool, note string, err error) {
	t.Helper()
	s.cfg = map[string]string{
		"margeServerUrl": stockBoseURLs.marge, "statsServerUrl": stockBoseURLs.stats,
		"swUpdateUrl": stockBoseURLs.swUpdate, "bmxRegistryUrl": stockBoseURLs.bmx,
	}
	s.saved = map[string]string{}
	a := newTestApp()
	a.httpClient = &http.Client{Transport: noHTTP{}}
	a.logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	a.unlockSeams = &unlockSeams{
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
			c.drain(1500 * time.Millisecond)
			return c, nil
		},
		poll: 5 * time.Millisecond, step: 5 * time.Millisecond,
		firstStart:   func(string) time.Duration { return 300 * time.Millisecond },
		afterRestore: 300 * time.Millisecond, secondStart: 2500 * time.Millisecond,
		afterRewrite: 200 * time.Millisecond, settle: 900 * time.Millisecond, grace: 100 * time.Millisecond,
	}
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
		{"after the restore, before any second restart", &fakeUnlockSpeaker{onRestore: func(s *fakeUnlockSpeaker, n int) {
			if n == 1 {
				s.later(600*ms, true, true)
			}
		}}, unlockPhaseAfterRestore, 1},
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

// :22 never opens: stock addresses, exactly one closing restart, and a quick
// second press does not start another unlock.
func TestUnlockThatNeverOpensLeavesAStockSpeaker(t *testing.T) {
	t.Parallel()
	s := &fakeUnlockSpeaker{}
	opened, note, err := s.unlock(t, "fake-never")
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
}

// The closing restart brought the unlock's addresses back, as on the CineMate
// of 2026-12-29. They are put right without a third restart.
func TestUnlockPutsAddressesRightThatTheRestartBroughtBack(t *testing.T) {
	t.Parallel()
	s := &fakeUnlockSpeaker{loseSaved: true}
	if opened, _, _ := s.unlock(t, "fake-lost-restore"); opened {
		t.Fatal("nothing opened :22")
	}
	restarts, restores := s.counts()
	if restarts != 2 || restores != 2 {
		t.Errorf("restarts=%d restores=%d, want 2 and 2", restarts, restores)
	}
	s.wantStock(t)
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

// The progress line has minutes only during the extra wait, and never more
// than the three-and-a-quarter minutes it can take.
func TestProductionUnlockWaitsAreBounded(t *testing.T) {
	env := productionUnlockSeams()
	if got := env.firstStart("Cinemate"); got != 240*time.Second {
		t.Errorf("first wait %s, want it unchanged at 240 s", got)
	}
	if extra := env.afterRestore + env.secondStart + env.afterRewrite; extra != 195*time.Second {
		t.Errorf("extra wait %s; the PR and the progress text say up to 4 minutes", extra)
	}
	if env.settle >= env.secondStart {
		t.Error("an access that opens in the second start could never be accepted")
	}
}
