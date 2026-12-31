package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// The flows that end in a restart (cloud address, name repair) on a speaker a
// software reboot can leave dark: they do their own part, never reboot, and
// tell the app to ask the owner to unplug the speaker (2026-12-10).

// fakeFlowAgent answers the restart plan with plan ("" = an agent that
// predates it), the cloud-address repair with heal and the name repair with
// name, and counts the plain reboots.
type fakeFlowAgent struct {
	mu      sync.Mutex
	reboots int
	plan    string
	heal    string
	name    string
	airplay string
}

func (f *fakeFlowAgent) server(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		answer := func(body string) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(body))
		}
		switch {
		case r.URL.Path == "/api/box/reboot" && r.Method == http.MethodPost:
			f.reboots++
			answer(`{"status":"rebooting"}`)
		case r.URL.Path == "/api/box/restart" && f.plan != "":
			answer(f.plan)
		case r.URL.Path == "/api/box/restore-cloud-url" && r.Method == http.MethodPost:
			answer(f.heal)
		case r.URL.Path == "/api/box/name/repair" && r.Method == http.MethodPost:
			answer(f.name)
		case r.URL.Path == "/api/box/airplay-opt" && r.Method == http.MethodPost:
			answer(f.airplay)
		default:
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte("<!DOCTYPE html><title>ST Reborn</title>"))
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestRestartNeedsUnplug(t *testing.T) {
	cases := []struct {
		name            string
		plan            string
		unplug, battery bool
	}{
		{"sm2 speaker", `{"mode":"speaker"}`, false, false},
		{"scm speaker", `{"mode":"agent","reason":"scm module"}`, true, false},
		{"Portable", `{"mode":"agent","battery":true}`, true, true},
		{"agent without the plan", "", false, false},
	}
	for _, c := range cases {
		f := &fakeFlowAgent{plan: c.plan}
		srv := f.server(t)
		unplug, battery := fastTestApp().restartNeedsUnplug("127.0.0.1", listenPort(t, srv))
		if unplug != c.unplug || battery != c.battery {
			t.Errorf("%s: unplug %v battery %v, want %v %v", c.name, unplug, battery, c.unplug, c.battery)
		}
	}
	// No answer at all: the old behaviour, not a refusal.
	if unplug, _ := fastTestApp().restartNeedsUnplug("127.0.0.1", 1); unplug {
		t.Error("a speaker that does not answer must keep the old behaviour")
	}
}

// The cloud-address repair on a speaker a soft reboot can leave dark: the
// address is put right, the speaker is not restarted, and the result says the
// owner has to finish it.
func TestCloudRestoreAsksToUnplugSensitiveSpeakers(t *testing.T) {
	journal := useTempJournal(t)
	f := &fakeFlowAgent{
		plan: `{"mode":"agent","battery":true,"reason":"coprocessor Wi-Fi chassis"}`,
		heal: `{"rebootRequired":true,"liveForeign":"https://rival.example/api"}`,
	}
	srv := f.server(t)
	got := fastTestApp().RestoreSTRCloud([]CloudRestoreTarget{{Host: "127.0.0.1", Port: listenPort(t, srv), Name: "Kitchen"}})
	if len(got) != 1 {
		t.Fatalf("results %v", got)
	}
	r := got[0]
	if !r.UnplugNeeded || !r.Battery || r.Rebooted || r.Restored || r.Error != "" {
		t.Fatalf("result %+v", r)
	}
	if f.reboots != 0 {
		t.Fatalf("the speaker was rebooted %d time(s)", f.reboots)
	}
	if j := readJournal(t, journal); !strings.Contains(j, "asked to unplug") {
		t.Errorf("journal does not record the unplug request:\n%s", j)
	}
}

// A speaker that is already STR's again needs no restart of either kind.
func TestCloudRestoreHealthySpeakerNeedsNothing(t *testing.T) {
	useTempJournal(t)
	f := &fakeFlowAgent{plan: `{"mode":"agent"}`, heal: `{"rebootRequired":false}`}
	srv := f.server(t)
	got := fastTestApp().RestoreSTRCloud([]CloudRestoreTarget{{Host: "127.0.0.1", Port: listenPort(t, srv), Name: "Kitchen"}})
	if len(got) != 1 || !got[0].Restored || got[0].UnplugNeeded || f.reboots != 0 {
		t.Fatalf("result %+v, reboots %d", got, f.reboots)
	}
}

// The name repair: an agent that left the restart to the owner is journaled
// as such, one that restarted as a restart.
func TestRepairSpeakerNameJournal(t *testing.T) {
	journal := useTempJournal(t)
	f := &fakeFlowAgent{name: `{"status":"unplug","name":"Tom and Jerry","battery":false}`}
	srv := f.server(t)
	a := fastTestApp()
	name, err := a.RepairSpeakerName("127.0.0.1", listenPort(t, srv), "Tom & Jerry")
	if err != nil || name != "Tom and Jerry" {
		t.Fatalf("name %q, err %v", name, err)
	}
	j := readJournal(t, journal)
	if !strings.Contains(j, "asked to unplug") || strings.Contains(j, "and restarted it") {
		t.Errorf("journal:\n%s", j)
	}
	if f.reboots != 0 {
		t.Fatalf("the app rebooted the speaker %d time(s)", f.reboots)
	}
	if !a.restartRequestedAt("127.0.0.1").IsZero() {
		t.Error("nothing restarts, but a restart was noted")
	}

	journal = useTempJournal(t)
	f = &fakeFlowAgent{name: `{"status":"rebooting","name":"Tom and Jerry"}`}
	srv = f.server(t)
	a = fastTestApp()
	if _, err := a.RepairSpeakerName("127.0.0.1", listenPort(t, srv), "Tom & Jerry"); err != nil {
		t.Fatal(err)
	}
	if a.restartRequestedAt("127.0.0.1").IsZero() {
		t.Error("the restart was not noted: the speaker would show as offline while it starts")
	}
	if j := readJournal(t, journal); !strings.Contains(j, "and restarted it") {
		t.Errorf("journal:\n%s", j)
	}
}

// The AirPlay optimization switch hands the agent's answer to the frontend:
// "unplug" on a speaker that must not restart by software, journaled as such,
// "rebooting" elsewhere, journaled as the restart it is.
func TestSetAirplayOptPassesTheAnswerOn(t *testing.T) {
	journal := useTempJournal(t)
	f := &fakeFlowAgent{airplay: `{"ok":true,"enabled":false,"rebooting":false,"unplug":true,"battery":true}`}
	srv := f.server(t)
	got, err := fastTestApp().SetAirplayOpt("127.0.0.1", listenPort(t, srv), false)
	if err != nil || got["unplug"] != true || got["battery"] != true {
		t.Fatalf("answer %v, err %v", got, err)
	}
	if j := readJournal(t, journal); !strings.Contains(j, "asked to unplug") {
		t.Errorf("journal:\n%s", j)
	}

	journal = useTempJournal(t)
	f = &fakeFlowAgent{airplay: `{"ok":true,"enabled":true,"rebooting":true}`}
	srv = f.server(t)
	a := fastTestApp()
	got, err = a.SetAirplayOpt("127.0.0.1", listenPort(t, srv), true)
	if err != nil || got["rebooting"] != true || got["unplug"] != nil {
		t.Fatalf("answer %v, err %v", got, err)
	}
	if j := readJournal(t, journal); !strings.Contains(j, "restarts to apply the AirPlay optimization") {
		t.Errorf("journal:\n%s", j)
	}
	if a.restartRequestedAt("127.0.0.1").IsZero() {
		t.Error("the restart is not noted")
	}
}
