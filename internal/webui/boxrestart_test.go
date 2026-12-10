package webui

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
)

func TestPlanSpeakerRestart(t *testing.T) {
	sm2 := &boxapi.Info{ModuleType: "sm2", Variant: "rhino"}
	cases := []struct {
		name    string
		mode    string
		info    *boxapi.Info
		want    string
		battery bool
	}{
		{"sm2 SoundTouch 10", "wlan0", sm2, restartModeSpeaker, false},
		{"sm2, firmware silent", "wlan1", nil, restartModeSpeaker, false},
		{"no wlan-mode, firmware silent", "", nil, restartModeSpeaker, false},
		{"scm SoundTouch 20", "bco", &boxapi.Info{ModuleType: "scm", Variant: "spotty"}, restartModeAgent, false},
		{"bco, firmware silent", "bco", nil, restartModeAgent, false},
		{"Portable", "taigan-bco", nil, restartModeAgent, true},
		{"Portable by variant", "", &boxapi.Info{ModuleType: "scm", Variant: "taigan"}, restartModeAgent, true},
		{"scm without a wlan-mode record", "", &boxapi.Info{ModuleType: "SCM", Variant: "mojo"}, restartModeAgent, false},
		{"SoundTouch 10 (sm2) with the SMSC bridge reboots fully", "wlan0", &boxapi.Info{ModuleType: "sm2", Variant: "rhino", SMSC: true}, restartModeSpeaker, false},
	}
	for _, c := range cases {
		p := planSpeakerRestart(c.mode, c.info)
		if p.Mode != c.want || p.Battery != c.battery {
			t.Errorf("%s: plan %+v, want mode %s battery %v", c.name, p, c.want, c.battery)
		}
		if p.Mode == restartModeAgent && p.Reason == "" {
			t.Errorf("%s: an agent-only plan without a reason", c.name)
		}
	}
}

// restartServer is an OTA seam server with an /info answer and a channel that
// says when the restart was carried out.
func restartServer(t *testing.T, mode string, info boxapi.Info, infoErr error) (*otaSeams, *Server, chan string) {
	t.Helper()
	rec, s := newOTASeamServer(t, mode, testAgentBin)
	s.restart.readInfo = func(context.Context) (boxapi.Info, error) { return info, infoErr }
	done := make(chan string, 4)
	fx := s.otaEffects
	fx.reboot = func() error { done <- "reboot"; return nil }
	shutdown := fx.shutdown
	fx.shutdown = func() { shutdown(); done <- "agent" }
	return rec, s, done
}

func restartRequest(s *Server, method string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "/api/box/restart", nil)
	r.RemoteAddr = "127.0.0.1:5000"
	w := httptest.NewRecorder()
	s.handleSpeakerRestart(w, r)
	return w
}

func waitRestart(t *testing.T, done chan string) string {
	t.Helper()
	select {
	case got := <-done:
		return got
	case <-time.After(5 * time.Second):
		t.Fatal("the restart never happened")
		return ""
	}
}

// An sm2 speaker reboots, exactly as the desktop app's button does it.
func TestSpeakerRestartRebootsSM2(t *testing.T) {
	rec, s, done := restartServer(t, "wlan0", boxapi.Info{ModuleType: "sm2"}, nil)
	w := restartRequest(s, http.MethodGet)
	var plan speakerRestartPlan
	if err := json.Unmarshal(w.Body.Bytes(), &plan); err != nil || plan.Mode != restartModeSpeaker {
		t.Fatalf("GET: %d %s", w.Code, w.Body.String())
	}
	w = restartRequest(s, http.MethodPost)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"mode":"speaker"`) {
		t.Fatalf("POST: %d %s", w.Code, w.Body.String())
	}
	if got := waitRestart(t, done); got != "reboot" {
		t.Fatalf("did %q, want a reboot", got)
	}
	if len(rec.started) != 0 {
		t.Errorf("started a restart helper on an sm2 speaker")
	}
}

// A coprocessor Wi-Fi speaker never reboots: the agent restarts alone, by the
// same supervised hand-over the update uses, and a second press meanwhile is
// refused instead of starting a second restart.
func TestSpeakerRestartAgentOnlyOnBCO(t *testing.T) {
	rec, s, done := restartServer(t, "bco", boxapi.Info{}, errors.New("firmware hung"))
	w := restartRequest(s, http.MethodPost)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"mode":"agent"`) {
		t.Fatalf("POST: %d %s", w.Code, w.Body.String())
	}
	if w2 := restartRequest(s, http.MethodPost); w2.Code != http.StatusConflict {
		t.Errorf("second press: %d %s, want 409", w2.Code, w2.Body.String())
	}
	if got := waitRestart(t, done); got != "agent" {
		t.Fatalf("did %q, want the agent-only restart", got)
	}
	if rec.rebooted != 0 {
		t.Fatalf("rebooted a bco speaker")
	}
	if len(rec.started) != 1 || !strings.Contains(rec.started[0], "'"+testAgentBin+"'") || strings.Contains(rec.started[0], "reboot") {
		t.Fatalf("restart helper: %q", rec.started)
	}
	if rec.pidAtShutdown != "31337" || rec.engineOff != 1 {
		t.Errorf("hand-over: pid file %q, engine stops %d", rec.pidAtShutdown, rec.engineOff)
	}
}

// The /info answer of an scm speaker is kept: a later press while the
// firmware hangs still knows not to reboot it.
func TestSpeakerRestartRemembersTheChassis(t *testing.T) {
	_, s, _ := restartServer(t, "", boxapi.Info{ModuleType: "scm"}, nil)
	if p := s.restartPlan(context.Background()); p.Mode != restartModeAgent {
		t.Fatalf("first plan %+v", p)
	}
	s.restart.readInfo = func(context.Context) (boxapi.Info, error) { return boxapi.Info{}, errors.New("hung") }
	if p := s.restartPlan(context.Background()); p.Mode != restartModeAgent {
		t.Fatalf("plan with a silent firmware %+v, want agent", p)
	}
}

// No restart while an update is installing, none on the rescue agent, none
// from outside the home network.
func TestSpeakerRestartRefusals(t *testing.T) {
	rec, s, _ := restartServer(t, "wlan0", boxapi.Info{ModuleType: "sm2"}, nil)
	s.otaSt().beginUpdate()
	if w := restartRequest(s, http.MethodPost); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "updating") {
		t.Errorf("during an update: %d %s", w.Code, w.Body.String())
	}
	s.otaSt().endUpdate()

	s.otaEffects.runningBinary = func() string { return s.otaEffects.paths.ramRescueBin }
	if w := restartRequest(s, http.MethodPost); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "unsafe") {
		t.Errorf("rescue agent: %d %s", w.Code, w.Body.String())
	}

	r := httptest.NewRequest(http.MethodPost, "/api/box/restart", nil)
	r.RemoteAddr = "203.0.113.9:4444"
	w := httptest.NewRecorder()
	s.handleSpeakerRestart(w, r)
	if w.Code == http.StatusOK {
		t.Errorf("from outside the LAN: %d", w.Code)
	}
	if rec.rebooted != 0 || len(rec.started) != 0 {
		t.Errorf("a refused restart restarted something")
	}
}
