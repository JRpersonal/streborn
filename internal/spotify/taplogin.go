// taplogin.go: a record of taps in the Spotify app that reached the speaker
// but brought no login with them.
//
// Picking "<name> (STR)" makes the Spotify app ask the engine who it is
// (getInfo) and then send it a login (addUser): the account name plus an
// encrypted blob only this engine can open. Discussion #1077 (ST10, v1.22.3,
// 2026-12-25) shows the app sending that message without the blob, four times
// about three seconds apart for every tap, 24 times over two hours. The engine
// can only refuse it ("missing blob"), and the app shows a speaker that never
// connects. After a power cycle a complete login arrived.
//
// The same signature was reported to devgianlu/go-librespot#433 and
// librespot-org/librespot#1847 on 2026-10-29. Those two disagree on what makes
// the app leave the blob out: one got it back by reporting a newer protocol
// version, the other did not, and it came back there by itself. So nothing is
// repaired here. What the log could not say is what the engine was telling the
// app at that moment, and whether a login came later from the same engine
// process or only from a restarted one. That is what this file records, once
// per tap, without account names.
package spotify

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// tapLoginGap ends a tap: the app repeats its message about every three
	// seconds while it tries, so a longer silence means a new tap.
	tapLoginGap = 10 * time.Second
	// tapLoginKeep bounds the taps kept for the diagnostic file.
	tapLoginKeep = 12
	// tapLoginWarnWindow bounds the log line. The log outlives the power cycle
	// that people reach for, the debug section does not.
	tapLoginWarnWindow = time.Minute
)

// tapWithoutLogin is one tap that brought no login. No account names.
type tapWithoutLogin struct {
	At             time.Time `json:"at"`
	Tries          int       `json:"tries"`
	EngineUpSec    int       `json:"engineUpSec"`
	EngineAnswered bool      `json:"engineAnswered"`          // getInfo, asked on the speaker itself
	EngineError    string    `json:"engineError,omitempty"`   // why it did not
	ActiveUserSet  bool      `json:"activeUserSet"`           // getInfo named a logged-in account
	Version        string    `json:"version,omitempty"`       // protocol version getInfo reported
	LoginAfterSec  int       `json:"loginAfterSec,omitempty"` // a complete login followed this much later
	LoginSameRun   bool      `json:"loginSameEngineRun"`      // and came from the same engine process

	run uint64
}

// tapLogins is the record. The zero value is ready to use.
type tapLogins struct {
	mu     sync.Mutex
	port   int // the engine's zeroconf port, from its start line
	total  int // messages without a login since the agent started
	lastAt time.Time
	taps   []*tapWithoutLogin
	warn   lineLimiter
}

// tapInfoTimeout bounds the getInfo question. A variable for the tests.
var tapInfoTimeout = 3 * time.Second

var zeroconfPortRe = regexp.MustCompile(`zeroconf server listening on port (\d{1,5})\b`)

// noteTapLoginLine reads the engine's zeroconf lines. The engine's stderr can
// arrive with several lines in one write, so each is looked at on its own.
func (m *Manager) noteTapLoginLine(chunk string, now time.Time) {
	if !strings.Contains(chunk, "zeroconf") {
		return
	}
	for _, line := range strings.Split(chunk, "\n") {
		switch {
		case strings.Contains(line, "zeroconf add user request") && strings.Contains(line, "missing blob"):
			m.noteTapWithoutLogin(now)
		case strings.Contains(line, "accepted zeroconf from"):
			m.noteTapWithLogin(now)
			m.dropAccountAside("somebody picked the speaker in the Spotify app")
			select {
			case m.captureNow <- struct{}{}:
			default:
			}
		default:
			if g := zeroconfPortRe.FindStringSubmatch(line); g != nil {
				if p, err := strconv.Atoi(g[1]); err == nil {
					m.taps.mu.Lock()
					m.taps.port = p
					m.taps.mu.Unlock()
				}
			}
		}
	}
}

func (m *Manager) noteTapWithoutLogin(now time.Time) {
	m.mu.Lock()
	run, started := m.engineRun, m.engineStartedAt
	m.mu.Unlock()

	t := &m.taps
	t.mu.Lock()
	t.total++
	sameTap := len(t.taps) > 0 && now.Sub(t.lastAt) < tapLoginGap
	t.lastAt = now
	if sameTap {
		t.taps[len(t.taps)-1].Tries++
		t.mu.Unlock()
		return
	}
	tap := &tapWithoutLogin{At: now, Tries: 1, run: run}
	if !started.IsZero() {
		tap.EngineUpSec = int(now.Sub(started).Seconds())
	}
	t.taps = append(t.taps, tap)
	if len(t.taps) > tapLoginKeep {
		t.taps = append(t.taps[:0:0], t.taps[len(t.taps)-tapLoginKeep:]...)
	}
	port := t.port
	t.mu.Unlock()

	// In the background: this runs on the engine's stderr, and the answer
	// comes from that same engine.
	go m.describeTapWithoutLogin(tap, port)
}

// describeTapWithoutLogin asks the engine what it tells the Spotify app right
// now and logs the tap with it.
func (m *Manager) describeTapWithoutLogin(tap *tapWithoutLogin, port int) {
	version, active, err := m.askZeroconfInfo(port)

	t := &m.taps
	t.mu.Lock()
	tap.EngineAnswered = err == nil
	tap.ActiveUserSet, tap.Version = active, version
	if err != nil {
		tap.EngineError = err.Error()
	}
	c, total := *tap, t.total
	t.mu.Unlock()

	if ok, held := t.warn.allow(c.At, tapLoginWarnWindow); ok {
		m.logger.Warn("spotify: the Spotify app reached this speaker but sent no login, so it cannot connect; the app decides what it sends",
			"engineUpSec", c.EngineUpSec, "engineAnswered", c.EngineAnswered, "activeUserSet", c.ActiveUserSet,
			"version", c.Version, "messagesSinceStart", total, "tapsNotLogged", held)
	}
}

// noteTapWithLogin closes the record when a complete login arrives: how long
// after the last failed tap, and whether the engine was restarted in between.
func (m *Manager) noteTapWithLogin(now time.Time) {
	m.mu.Lock()
	run := m.engineRun
	m.mu.Unlock()

	t := &m.taps
	t.mu.Lock()
	if len(t.taps) == 0 || t.taps[len(t.taps)-1].LoginAfterSec > 0 {
		t.mu.Unlock()
		return
	}
	last := t.taps[len(t.taps)-1]
	// At least 1, so a login within the same second still reads as one.
	last.LoginAfterSec = max(1, int(now.Sub(t.lastAt).Seconds()))
	last.LoginSameRun = last.run == run
	after, same := last.LoginAfterSec, last.LoginSameRun
	t.mu.Unlock()

	m.logger.Info("spotify: the Spotify app sent a complete login after taps without one",
		"afterSec", after, "sameEngineRun", same)
}

// askZeroconfInfo asks the engine's own zeroconf endpoint, over loopback, for
// what it tells the Spotify app. Only whether an account is named is returned,
// never which.
func (m *Manager) askZeroconfInfo(port int) (version string, activeUserSet bool, err error) {
	if port <= 0 {
		return "", false, fmt.Errorf("zeroconf port not known")
	}
	ctx, cancel := context.WithTimeout(context.Background(), tapInfoTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		fmt.Sprintf("http://127.0.0.1:%d/?action=getInfo", port), nil)
	if err != nil {
		return "", false, err
	}
	resp, err := m.client.Do(req)
	if err != nil {
		return "", false, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", false, fmt.Errorf("getInfo answered %d", resp.StatusCode)
	}
	var info struct {
		Version    string `json:"version"`
		ActiveUser string `json:"activeUser"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<10)).Decode(&info); err != nil {
		return "", false, fmt.Errorf("getInfo not readable: %w", err)
	}
	return info.Version, info.ActiveUser != "", nil
}

// TapLoginSnapshot is the debug section of this record.
func (m *Manager) TapLoginSnapshot() map[string]any {
	t := &m.taps
	t.mu.Lock()
	defer t.mu.Unlock()
	taps := make([]tapWithoutLogin, 0, len(t.taps))
	for _, tap := range t.taps {
		taps = append(taps, *tap)
	}
	return map[string]any{
		"messagesWithoutLogin": t.total,
		"tapsWithoutLogin":     taps,
		"zeroconfPort":         t.port,
	}
}
