package webui

import (
	"testing"
	"time"
)

// A restart the agent starts on its own has to see every kind of update this
// speaker takes part in, not only an upload it receives (#841).
func TestUpdateBusy(t *testing.T) {
	s := &Server{ota: &otaState{}}
	idle := func(what string) {
		t.Helper()
		if s.UpdateBusy(30 * time.Minute) {
			t.Fatalf("busy %s", what)
		}
	}
	busy := func(what string) {
		t.Helper()
		if !s.UpdateBusy(30 * time.Minute) {
			t.Fatalf("not busy %s", what)
		}
	}
	idle("at the start")

	done := s.wifiUploadBusy()
	busy("during an upload")
	done()
	busy("right after an upload")
	s.wifiQ.uploadEnd = time.Now().Add(-time.Hour)
	idle("an hour after an upload")

	s.ota.inFlight.Store(1)
	busy("while the agent is being replaced")
	s.ota.inFlight.Store(0)

	s.selfUpd.busy = true
	busy("while it updates itself")
	s.selfUpd.release()
	idle("after its own update")

	s.fleet.run = &fleetRun{Mode: "running"}
	busy("while it updates the other speakers")
	s.fleet.run.Mode = "done"
	idle("after the other speakers are done")
}

// A snoozed or starting alarm is known only to the running agent.
func TestAlarmWaiting(t *testing.T) {
	cases := []struct {
		name          string
		active, armed bool
		snoozed, want bool
	}{
		{"no alarm", false, false, false, false},
		{"starting", true, false, false, true},
		{"ringing", true, true, false, false},
		{"snoozed", true, true, true, true},
	}
	for _, c := range cases {
		s := &Server{}
		s.ring.active, s.ring.armed = c.active, c.armed
		if c.snoozed {
			s.ring.snoozeUntil = time.Now().Add(9 * time.Minute)
		}
		if got := s.AlarmWaiting(); got != c.want {
			t.Errorf("%s: AlarmWaiting = %v, want %v", c.name, got, c.want)
		}
	}
}
