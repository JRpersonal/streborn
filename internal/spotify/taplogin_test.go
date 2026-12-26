package spotify

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

const (
	missingBlobLine = `time="2026-12-25T09:11:27-06:00" level=warning msg="failed handling zeroconf add user request" error="missing blob"`
	acceptedLine    = `time="2026-12-25T09:53:32-06:00" level=info msg="accepted zeroconf from phone" username="use***"`
)

func tapLoginManager(t *testing.T, body string) (*Manager, *syncBuf) {
	t.Helper()
	// A busy machine must not turn the loopback answer into a timeout.
	old := tapInfoTimeout
	tapInfoTimeout = 50 * time.Second
	t.Cleanup(func() { tapInfoTimeout = old })
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("action") != "getInfo" {
			t.Errorf("the engine was asked %q", r.URL.RawQuery)
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	var out syncBuf
	m := usableCredManager(t)
	m.logger = slog.New(slog.NewTextHandler(&out, nil))
	m.mu.Lock()
	m.engineRun, m.engineStartedAt = 1, time.Now().Add(-time.Hour)
	m.mu.Unlock()
	// The start line arrives together with others in one write (cold boot).
	m.noteLibrespotLine(fmt.Sprintf("level=info msg=\"running\"\nlevel=info msg=\"zeroconf server listening on port %s\"\nlevel=info msg=\"x\"", u.Port()))
	return m, &out
}

func tapsOf(m *Manager) []tapWithoutLogin {
	return m.TapLoginSnapshot()["tapsWithoutLogin"].([]tapWithoutLogin)
}

func waitTap(t *testing.T, m *Manager, what string, ok func([]tapWithoutLogin) bool) []tapWithoutLogin {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for {
		taps := tapsOf(m)
		if ok(taps) {
			return taps
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: %+v", what, taps)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// Discussion #1077: every tap arrives as four messages without a login. The
// diagnostic file must show the taps, what the engine told the app, and never
// an account name.
func TestTapWithoutLoginIsRecorded(t *testing.T) {
	m, out := tapLoginManager(t, `{"version":"2.9.0","activeUser":"secret-account-id"}`)
	m.noteLibrespotLine(missingBlobLine)
	waitTap(t, m, "the engine was never asked", func(taps []tapWithoutLogin) bool {
		return len(taps) == 1 && taps[0].EngineAnswered
	})
	for range 3 {
		m.noteLibrespotLine(missingBlobLine)
	}
	taps := tapsOf(m)
	if len(taps) != 1 || taps[0].Tries != 4 {
		t.Fatalf("four messages of one tap became %+v", taps)
	}
	if got := taps[0]; !got.ActiveUserSet || got.Version != "2.9.0" || got.EngineUpSec < 3599 {
		t.Errorf("tap = %+v", got)
	}
	deadline := time.Now().Add(60 * time.Second)
	for !strings.Contains(out.String(), "sent no login") {
		if time.Now().After(deadline) {
			t.Fatalf("no log line: %s", out.String())
		}
		time.Sleep(5 * time.Millisecond)
	}
	blob, err := json.Marshal(m.TapLoginSnapshot())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(blob)+out.String(), "secret-account-id") {
		t.Errorf("the account name leaked: %s\n%s", blob, out.String())
	}
}

// Whether the login came back from the same engine process or only from a
// restarted one is the question the first report could not answer.
func TestLoginAfterFailedTapsSaysWhetherTheEngineWasRestarted(t *testing.T) {
	for _, restarted := range []bool{false, true} {
		m := usableCredManager(t)
		now := time.Now()
		m.noteTapLoginLine(missingBlobLine, now)
		if restarted {
			m.mu.Lock()
			m.engineRun++
			m.mu.Unlock()
		}
		m.noteTapLoginLine(acceptedLine, now.Add(90*time.Second))
		// A later, ordinary login is not counted against the old tap.
		m.noteTapLoginLine(acceptedLine, now.Add(time.Hour))
		taps := tapsOf(m)
		if len(taps) != 1 || taps[0].LoginAfterSec != 90 || taps[0].LoginSameRun == restarted {
			t.Errorf("restarted=%v: %+v", restarted, taps)
		}
	}
}

func TestTapsWithoutLoginStayBounded(t *testing.T) {
	// No known port: every question fails at once, without the network.
	var out syncBuf
	m := usableCredManager(t)
	m.logger = slog.New(slog.NewTextHandler(&out, nil))
	now := time.Now()
	for i := range 3 * tapLoginKeep {
		m.noteTapLoginLine(missingBlobLine, now.Add(time.Duration(i)*tapLoginGap))
	}
	taps := waitTap(t, m, "a tap was not described", func(taps []tapWithoutLogin) bool {
		for _, tap := range taps {
			if tap.EngineError == "" {
				return false
			}
		}
		return true
	})
	if len(taps) != tapLoginKeep {
		t.Errorf("kept %d taps, want %d", len(taps), tapLoginKeep)
	}
	if n := m.TapLoginSnapshot()["messagesWithoutLogin"]; n != 3*tapLoginKeep {
		t.Errorf("counted %v messages", n)
	}
	if n := strings.Count(out.String(), "sent no login"); n > 3*tapLoginKeep/2 {
		t.Errorf("%d log lines for %d taps", n, 3*tapLoginKeep)
	}
}

// Other refusals of the same endpoint are not this fault, and without a known
// port nothing is asked.
func TestOnlyALoginWithoutBlobCounts(t *testing.T) {
	m := usableCredManager(t)
	m.noteLibrespotLine(strings.ReplaceAll(missingBlobLine, "missing blob", "missing username"))
	m.noteLibrespotLine(acceptedLine)
	if taps := tapsOf(m); len(taps) != 0 {
		t.Fatalf("recorded %+v", taps)
	}
	m.noteLibrespotLine(missingBlobLine)
	waitTap(t, m, "no reason given", func(taps []tapWithoutLogin) bool {
		return len(taps) == 1 && strings.Contains(taps[0].EngineError, "port not known")
	})
}
