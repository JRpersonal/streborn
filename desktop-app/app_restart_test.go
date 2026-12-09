package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// fakeRestartAgent is an agent that answers /api/box/restart with body (and
// status), or, when body is "", one that predates the endpoint: its catch-all
// route serves the phone page for any path. It counts the old-style reboots.
type fakeRestartAgent struct {
	mu      sync.Mutex
	reboots int
	posts   int
}

func (f *fakeRestartAgent) server(t *testing.T, status int, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch {
		case r.URL.Path == "/api/box/reboot" && r.Method == http.MethodPost:
			f.reboots++
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"rebooting"}`))
		case r.URL.Path == "/api/box/restart" && body != "":
			if r.Method == http.MethodPost {
				f.posts++
			}
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		default:
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte("<!DOCTYPE html><title>ST Reborn</title>"))
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// On a speaker a software reboot can leave dark, the button restarts the
// agent alone and never falls back to the old reboot.
func TestRestartSpeakerAgentOnly(t *testing.T) {
	journal := useTempJournal(t)
	f := &fakeRestartAgent{}
	srv := f.server(t, http.StatusOK, `{"status":"restarting","mode":"agent","battery":true}`)
	a := fastTestApp()
	got, err := a.RestartSpeaker("127.0.0.1", listenPort(t, srv))
	if err != nil {
		t.Fatal(err)
	}
	if got["mode"] != restartModeAgent || got["battery"] != true || got["fallback"] != false {
		t.Fatalf("result %v", got)
	}
	if f.posts != 1 || f.reboots != 0 {
		t.Fatalf("posts %d, reboots %d", f.posts, f.reboots)
	}
	if j := readJournal(t, journal); !strings.Contains(j, "only the STR agent restarts") {
		t.Errorf("journal does not say only the agent restarted:\n%s", j)
	}
	if a.restartRequestedAt("127.0.0.1").IsZero() {
		t.Error("the restart is not noted, a failed connection would read as a firewall")
	}
}

func TestRestartSpeakerFullReboot(t *testing.T) {
	useTempJournal(t)
	f := &fakeRestartAgent{}
	srv := f.server(t, http.StatusOK, `{"status":"restarting","mode":"speaker"}`)
	got, err := fastTestApp().RestartSpeaker("127.0.0.1", listenPort(t, srv))
	if err != nil {
		t.Fatal(err)
	}
	if got["mode"] != restartModeSpeaker || got["fallback"] != false || f.reboots != 0 {
		t.Fatalf("result %v, old reboots %d", got, f.reboots)
	}
}

// An agent without the endpoint answers the phone page: the app reboots it
// the old way, and the plan says it cannot tell.
func TestRestartSpeakerFallsBackOnAnOldAgent(t *testing.T) {
	useTempJournal(t)
	f := &fakeRestartAgent{}
	srv := f.server(t, 0, "")
	a := fastTestApp()
	plan, err := a.SpeakerRestartPlan("127.0.0.1", listenPort(t, srv))
	if err != nil || plan["mode"] != "" {
		t.Fatalf("plan %v, err %v", plan, err)
	}
	got, err := a.RestartSpeaker("127.0.0.1", listenPort(t, srv))
	if err != nil {
		t.Fatal(err)
	}
	if got["mode"] != restartModeSpeaker || got["fallback"] != true || f.reboots != 1 {
		t.Fatalf("result %v, old reboots %d", got, f.reboots)
	}
}

func TestSpeakerRestartPlan(t *testing.T) {
	f := &fakeRestartAgent{}
	srv := f.server(t, http.StatusOK, `{"mode":"agent","reason":"scm module"}`)
	plan, err := fastTestApp().SpeakerRestartPlan("127.0.0.1", listenPort(t, srv))
	if err != nil || plan["mode"] != restartModeAgent || plan["battery"] != false {
		t.Fatalf("plan %v, err %v", plan, err)
	}
	if f.posts != 0 {
		t.Fatal("asking for the plan restarted the speaker")
	}
}

// A refusal is an error and never turns into the old reboot; a restart
// already on its way is not an error.
func TestRestartSpeakerRefusals(t *testing.T) {
	useTempJournal(t)
	f := &fakeRestartAgent{}
	busy := f.server(t, http.StatusConflict, `{"error":"updating"}`)
	if _, err := fastTestApp().RestartSpeaker("127.0.0.1", listenPort(t, busy)); err == nil || !strings.Contains(err.Error(), "update") {
		t.Errorf("during an update: %v", err)
	}
	unsafe := f.server(t, http.StatusConflict, `{"error":"unsafe","detail":"the agent runs from RAM"}`)
	if _, err := fastTestApp().RestartSpeaker("127.0.0.1", listenPort(t, unsafe)); err == nil || !strings.Contains(err.Error(), "RAM") {
		t.Errorf("rescue agent: %v", err)
	}
	pending := f.server(t, http.StatusConflict, `{"error":"restarting"}`)
	if got, err := fastTestApp().RestartSpeaker("127.0.0.1", listenPort(t, pending)); err != nil || got["mode"] != "" {
		t.Errorf("already restarting: %v, %v", got, err)
	}
	if f.reboots != 0 {
		t.Errorf("a refusal fell back to the old reboot %d times", f.reboots)
	}
}
