package webui

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/updatesig"
)

// againRig is a speaker that has just come back on its old version from an
// update to v1.0.13. The agent in the release it is pointed at is no ARM binary, so
// a second attempt fails without rebooting anything.
func againRig(t *testing.T, p selfUpdatePending) (*Server, *bytes.Buffer, *[]string) {
	t.Helper()
	settle, probe, wait, reach, ver := updateAgainSettle, updateAgainProbeEvery, updateAgainWaitFor, fleetReleaseReachable, agentVersion
	t.Cleanup(func() {
		updateAgainSettle, updateAgainProbeEvery, updateAgainWaitFor, fleetReleaseReachable, agentVersion = settle, probe, wait, reach, ver
	})
	updateAgainSettle, updateAgainProbeEvery, updateAgainWaitFor = time.Millisecond, time.Millisecond, 50*time.Millisecond
	fleetReleaseReachable = func(context.Context) bool { return true }
	agentVersion = func() string { return "v1.0.12" }
	s, _ := selfUpdateFixture(t, "v1.0.13", []byte("not an ARM binary"), []byte("engine-binary"), nil)
	log := &bytes.Buffer{}
	s.logger = slog.New(slog.NewTextHandler(log, nil))
	restores := &[]string{}
	fx := productionOTAEffects
	fx.engineRestoreFn = func(_, version string, _ updatesig.File, _ error) { *restores = append(*restores, version) }
	s.ota, s.otaEffects = &otaState{}, &fx
	if err := writeJSONFile(selfUpdatePendingPath, p); err != nil {
		t.Fatal(err)
	}
	return s, log, restores
}

func waitUpdaterFree(t *testing.T, s *Server) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if _, err := os.Stat(selfUpdateResultPath); err == nil && !s.selfUpd.isBusy() {
			return
		}
	}
	t.Fatal("the second attempt did not end")
}

func pendingOf(at time.Time) selfUpdatePending {
	return selfUpdatePending{Version: "v1.0.13", From: "v1.0.12", At: at, Engine: &updatesig.File{Size: 13, SHA256: "abc"}}
}

// The speaker restarted in the middle of the update: it starts over once, and
// a second failure ends the way a failed update always did.
func TestInterruptedUpdateStartsOverOnce(t *testing.T) {
	s, log, restores := againRig(t, pendingOf(time.Now()))
	gate := make(chan struct{})
	fleetReleaseReachable = func(context.Context) bool { <-gate; return true }
	s.resumeSelfUpdate()

	// Until it runs, the marker on the NAND already forbids a third attempt
	// and the phone sees an update in progress.
	b, _ := os.ReadFile(selfUpdatePendingPath)
	var p selfUpdatePending
	if json.Unmarshal(b, &p) != nil || !p.Retried {
		t.Fatalf("marker does not record the second attempt: %s", b)
	}
	if st := s.selfUpdateStatus(); st.State != "downloading" || !s.selfUpd.isBusy() {
		t.Fatalf("the phone sees %+v", st)
	}
	close(gate)
	waitUpdaterFree(t, s)
	if !strings.Contains(log.String(), "self-update: installing") {
		t.Fatalf("no second attempt in the log:\n%s", log)
	}
	if st := s.selfUpdateStatus(); st.State != "failed" || st.Error == "" {
		t.Fatalf("after the second failure: %+v", st)
	}
	if _, err := os.Stat(selfUpdatePendingPath); err == nil {
		t.Error("the marker survived the end of the update")
	}
	if len(*restores) != 1 {
		t.Errorf("engine restores %v, want one", *restores)
	}
}

func TestInterruptedUpdateIsNotStartedOver(t *testing.T) {
	retried := pendingOf(time.Now())
	retried.Retried = true
	other := pendingOf(time.Now())
	other.From = "v1.0.11"
	cases := map[string]struct {
		p       selfUpdatePending
		offline bool
	}{
		"second restart":      {p: retried},
		"other version":       {p: other},
		"hours old":           {p: pendingOf(time.Now().Add(-3 * time.Hour))},
		"clock still at boot": {p: pendingOf(time.Now().Add(24 * time.Hour))},
		"no network":          {p: pendingOf(time.Now()), offline: true},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			s, log, restores := againRig(t, c.p)
			if c.offline {
				fleetReleaseReachable = func(context.Context) bool { return false }
			}
			s.resumeSelfUpdate()
			waitUpdaterFree(t, s)
			if strings.Contains(log.String(), "self-update: installing") {
				t.Fatalf("the update was started over:\n%s", log)
			}
			if st := s.selfUpdateStatus(); st.State != "failed" || !strings.Contains(st.Error, "instead of v1.0.13") {
				t.Fatalf("status %+v", st)
			}
			if len(*restores) != 1 {
				t.Errorf("engine restores %v, want one", *restores)
			}
		})
	}
}

// The stepwise copy delivers every byte, at a step boundary and beside one.
func TestCopyStageToNANDDeliversEveryByte(t *testing.T) {
	t.Parallel()
	for _, n := range []int{1, nandCopyStep - 1, nandCopyStep, nandCopyStep + 1, 3*nandCopyStep + 77} {
		dir := t.TempDir()
		stage, tmp := filepath.Join(dir, "stage"), filepath.Join(dir, "agent.new")
		want := patternBytes(n)
		if err := os.WriteFile(stage, want, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := copyStageToNAND(stage, tmp, make([]byte, 32*1024)); err != nil {
			t.Fatal(err)
		}
		if got, _ := os.ReadFile(tmp); !bytes.Equal(got, want) {
			t.Fatalf("%d bytes: the copy differs", n)
		}
	}
	if err := copyStageToNAND(filepath.Join(t.TempDir(), "none"), filepath.Join(t.TempDir(), "x"), make([]byte, 1024)); err == nil {
		t.Fatal("a missing stage must fail")
	}
}

// Short of memory, the speaker restarts before the download, and the marker it
// leaves lets it carry on once. Everywhere else it updates without a restart.
func TestUpdateRestartsFirstWhenMemoryIsShort(t *testing.T) {
	const size = 18 << 20
	short := (updateRoomyRAM+size)/1024 - 1
	cases := map[string]struct {
		memKB   int64
		room    bool
		wlan    string
		restart bool
	}{
		"short":                    {memKB: short, restart: true},
		"enough":                   {memKB: short + 1},
		"unknown memory":           {memKB: -1},
		"room for it on the flash": {memKB: short, room: true},
		"coprocessor Wi-Fi":        {memKB: short, wlan: otaRestartOnlyWLANMode},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			s, _, _ := againRig(t, pendingOf(time.Now()))
			marker := otaRebootMarkerPath
			t.Cleanup(func() { otaRebootMarkerPath = marker })
			otaRebootMarkerPath = filepath.Join(t.TempDir(), "ota-reboot")
			reboots := 0
			fx := *s.otaEffects
			fx.memAvailableKB = func() int64 { return c.memKB }
			fx.nandHasRoom = func(string, int64) bool { return c.room }
			fx.wlanMode = func() string { return c.wlan }
			fx.sleep = func(time.Duration) {}
			fx.reboot = func() error { reboots++; return nil }
			s.otaEffects = &fx
			if got := s.restartForMemory(pendingOf(time.Now()), size); got != c.restart || (reboots == 1) != c.restart {
				t.Fatalf("restart %v, reboots %d, want %v", got, reboots, c.restart)
			}
			if !c.restart {
				return
			}
			if st := s.selfUpdateStatus(); st.State != "rebooting" {
				t.Errorf("the phone sees %+v", st)
			}
			if _, err := os.Stat(otaRebootMarkerPath); err != nil {
				t.Error("nothing keeps the power-on resume from switching the music on")
			}
			var p selfUpdatePending
			b, _ := os.ReadFile(selfUpdatePendingPath)
			if json.Unmarshal(b, &p) != nil || !p.Planned || p.Retried {
				t.Errorf("marker %s", b)
			}
			if !s.startUpdateAgain(p, "v1.0.12", "x") {
				t.Error("the update does not carry on after the restart")
			}
			waitUpdaterFree(t, s)
		})
	}
}
