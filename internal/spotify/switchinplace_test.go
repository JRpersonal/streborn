package spotify

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// switchEngine puts an engine behind m that lists features and answers POST
// /account/switch with status after delay. From a 200 on it reports the new
// account, otherwise the one it had.
func switchEngine(t *testing.T, m *Manager, features string, status int, delay time.Duration) (asked *atomic.Int32) {
	t.Helper()
	asked = new(atomic.Int32)
	var user atomic.Value
	user.Store("user-a")
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			_, _ = w.Write([]byte(`{"playback_ready":true,"features":[` + features + `]}`))
		case "/status":
			_ = json.NewEncoder(w).Encode(map[string]string{"username": user.Load().(string)})
		case "/account/switch":
			asked.Add(1)
			var c storedCredential
			if err := json.NewDecoder(r.Body).Decode(&c); err != nil || c.Username != "user-b" || string(c.Data) != "b-blob" {
				t.Errorf("the engine was asked for %+v (%v)", c, err)
			}
			time.Sleep(delay)
			if status == http.StatusOK {
				user.Store(c.Username)
			}
			w.WriteHeader(status)
		}
	}))
	t.Cleanup(ts.Close)
	m.apiAddr = strings.TrimPrefix(ts.URL, "http://")
	m.mu.Lock()
	m.bitrStarted = defaultBitrate
	// The restarted engine comes up on the staged login.
	restart := m.runCancel
	m.runCancel = func() { restart(); user.Store("user-b") }
	m.mu.Unlock()
	return asked
}

func TestSwitchInPlace(t *testing.T) {
	old := switchInPlaceTimeout
	switchInPlaceTimeout = 100 * time.Millisecond
	t.Cleanup(func() { switchInPlaceTimeout = old })

	const feature = `"switch_account"`
	cases := []struct {
		name     string
		features string
		status   int
		delay    time.Duration
		bitrate  int
		asked    int32
		restarts int64
	}{
		{name: "the running engine switches", features: feature, status: 200, asked: 1},
		{name: "an older engine is restarted", features: `"token_for_account"`, status: 200, restarts: 1},
		{name: "a failed switch falls back to the restart", features: feature, status: 500, asked: 1, restarts: 1},
		{name: "a refused login falls back to the restart", features: feature, status: 403, asked: 1, restarts: 1},
		{name: "a silent engine falls back to the restart", features: feature, status: 200, delay: 300 * time.Millisecond, asked: 1, restarts: 1},
		{name: "another quality needs the restart", features: feature, status: 200, bitrate: 320, restarts: 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			prev := storedCredential{Username: "user-a", Data: []byte("a-blob")}
			m, restarts := switchManager(t, &prev, storedCredential{Username: "user-b", Data: []byte("b-blob")})
			asked := switchEngine(t, m, c.features, c.status, c.delay)
			if c.bitrate != 0 {
				m.mu.Lock()
				m.bitrStarted = c.bitrate
				m.mu.Unlock()
			}
			m.noteEngineAccount("user-a")
			at := m.engineRunNow()

			began := time.Now()
			if switched, err := m.switchAccountFrom(context.Background(), "user-a", "user-b"); !switched || err != nil {
				t.Fatalf("switchAccountFrom = (%v, %v), want (true, nil)", switched, err)
			}
			if asked.Load() != c.asked || restarts.Load() != c.restarts {
				t.Errorf("asked the engine %d times and restarted it %d times, want %d and %d",
					asked.Load(), restarts.Load(), c.asked, c.restarts)
			}
			if active, ok := m.readStateCredential(); !ok || active.Username != "user-b" {
				t.Errorf("the saved login is %q, want user-b's", active.Username)
			}
			m.mu.Lock()
			restartedAt, startedAt := m.recallRestartAt, m.engineStartedAt
			m.mu.Unlock()
			if c.restarts > 0 {
				if waited := min(c.delay, switchInPlaceTimeout); restartedAt.Sub(began) < waited {
					t.Errorf("the restart is stamped %s after the press, before the running engine had its %s", restartedAt.Sub(began), waited)
				}
				return
			}
			if startedAt.Before(began) {
				t.Error("the new session does not count as just started")
			}
			if got := m.engineRunNow(); got.user != "user-b" || got.run == at.run {
				t.Errorf("engine run after the switch = %+v, before %+v: want user-b in a run of its own", got, at)
			}
			if got := m.accountOfRun(at); got != "user-a" {
				t.Errorf("an event from before the switch is booked on %q, want user-a", got)
			}
			m.mu.Lock()
			pending := m.pendingSwitch
			m.mu.Unlock()
			if pending != nil {
				t.Error("the switch still counts as unconfirmed")
			}
		})
	}
}

// The running engine answers as the new account a moment before it answers the
// switch itself. A lookup that asks it in that moment, about a refusal or
// audio from before the switch, books it on the account that was left.
func TestALookupDuringASwitchInPlaceKeepsTheAccountThatWasLeft(t *testing.T) {
	for _, c := range []struct {
		name  string
		event func(m *Manager)
		check func(t *testing.T, m *Manager)
	}{
		{"a refusal", func(m *Manager) { m.noteLibrespotLine(engineStopLine) }, func(t *testing.T, m *Manager) {
			if !isRefused(m, "user-a") || isRefused(m, "user-b") {
				t.Errorf("refused: user-a=%v user-b=%v, want only the account that was left", isRefused(m, "user-a"), isRefused(m, "user-b"))
			}
		}},
		{"audio", func(m *Manager) {
			m.markAccountRefused("user-b")
			m.noteAccountStreamed()
		}, func(t *testing.T, m *Manager) {
			if !isRefused(m, "user-b") {
				t.Error("the audio of the account that was left cleared the refusal of the one switched to")
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			prev := storedCredential{Username: "user-a", Data: []byte("a-blob")}
			m, restarts := switchManager(t, &prev, storedCredential{Username: "user-b", Data: []byte("b-blob")})
			switched := make(chan struct{})
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/":
					_, _ = w.Write([]byte(`{"playback_ready":true,"features":["switch_account"]}`))
				case "/status": // the lookup: answered once the engine has changed
					<-switched
					_ = json.NewEncoder(w).Encode(map[string]string{"username": "user-b"})
				case "/account/switch":
					close(switched)
					m.bg.Wait() // the lookup is through before the switch is answered
				}
			}))
			t.Cleanup(ts.Close)
			m.apiAddr = strings.TrimPrefix(ts.URL, "http://")
			m.mu.Lock()
			m.bitrStarted = defaultBitrate
			m.mu.Unlock()
			m.noteEngineAccount("user-a")
			c.event(m)
			if ok, err := m.switchAccountFrom(context.Background(), "user-a", "user-b"); !ok || err != nil || restarts.Load() != 0 {
				t.Fatalf("switchAccountFrom = (%v, %v) with %d restarts, want a switch in place", ok, err, restarts.Load())
			}
			m.bg.Wait()
			c.check(t, m)
		})
	}
}
