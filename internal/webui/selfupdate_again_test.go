package webui

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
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
		out, err := os.Create(tmp)
		if err != nil {
			t.Fatal(err)
		}
		if err := copyStageToNAND(stage, out, make([]byte, 32*1024)); err != nil {
			t.Fatal(err)
		}
		if got, _ := os.ReadFile(tmp); !bytes.Equal(got, want) {
			t.Fatalf("%d bytes: the copy differs", n)
		}
	}
	out, err := os.Create(filepath.Join(t.TempDir(), "x"))
	if err != nil {
		t.Fatal(err)
	}
	if err := copyStageToNAND(filepath.Join(t.TempDir(), "none"), out, make([]byte, 1024)); err == nil {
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
		rescue  bool
		restart bool
	}{
		"short":                    {memKB: short, restart: true},
		"enough":                   {memKB: short + 1},
		"unknown memory":           {memKB: -1},
		"room for it on the flash": {memKB: short, room: true},
		"coprocessor Wi-Fi":        {memKB: short, wlan: otaRestartOnlyWLANMode},
		"agent only in memory":     {memKB: short, rescue: true},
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
			if c.rescue {
				fx.runningBinary = func() string { return fx.paths.ramRescueBin }
			}
			var p selfUpdatePending
			fx.reboot = func() error { // what the speaker goes down with
				reboots++
				if st := s.selfUpdateStatus(); st.State != "rebooting" {
					t.Errorf("the phone sees %+v", st)
				}
				if _, err := os.Stat(otaRebootMarkerPath); err != nil {
					t.Error("nothing keeps the power-on resume from switching the music on")
				}
				b, _ := os.ReadFile(selfUpdatePendingPath)
				if json.Unmarshal(b, &p) != nil || !p.Planned || p.Retried {
					t.Errorf("marker %s", b)
				}
				return nil
			}
			s.otaEffects = &fx
			s.restartForMemory(pendingOf(time.Now()), size, size)
			if (reboots == 1) != c.restart {
				t.Fatalf("reboots %d, want restart %v", reboots, c.restart)
			}
			if !c.restart {
				return
			}
			if !s.startUpdateAgain(p, "v1.0.12", "x") {
				t.Error("the update does not carry on after the restart")
			}
			waitUpdaterFree(t, s)
		})
	}
}

// A restart the speaker accepts and then does not do must not leave the update
// standing there: it goes on without, with nothing of the plan left behind.
func TestUpdateGoesOnWhenTheRestartNeverComes(t *testing.T) {
	const size = 18 << 20
	s, _, _ := againRig(t, pendingOf(time.Now()))
	marker := otaRebootMarkerPath
	t.Cleanup(func() { otaRebootMarkerPath = marker })
	otaRebootMarkerPath = filepath.Join(t.TempDir(), "ota-reboot")
	fx := *s.otaEffects
	fx.memAvailableKB = func() int64 { return (updateRoomyRAM + size) / 1024 / 2 }
	fx.nandHasRoom = func(string, int64) bool { return false }
	fx.wlanMode = func() string { return "wlan0" }
	var slept time.Duration
	fx.sleep = func(d time.Duration) { slept += d }
	fx.reboot = func() error { return nil }
	s.otaEffects = &fx
	s.restartForMemory(pendingOf(time.Now()), size, size)
	if slept < otaRebootGrace {
		t.Errorf("gave the restart %v, want at least %v", slept, otaRebootGrace)
	}
	if st := s.selfUpdateStatus(); st.State != "downloading" {
		t.Errorf("the phone sees %+v", st)
	}
	if _, err := os.Stat(otaRebootMarkerPath); err == nil {
		t.Error("the marker of a restart that never came is still there")
	}
	var p selfUpdatePending
	b, _ := os.ReadFile(selfUpdatePendingPath)
	if json.Unmarshal(b, &p) != nil || p.Planned || p.Version != "v1.0.13" {
		t.Errorf("marker %s", b)
	}
}

// What played before an update that then failed is forgotten with it. Kept, the
// next update of a speaker that is silent by then would switch the music on.
func TestFailedSecondAttemptForgetsWhatPlayed(t *testing.T) {
	for name, offline := range map[string]bool{"install fails": false, "no network": true} {
		t.Run(name, func(t *testing.T) {
			p := pendingOf(time.Now())
			p.Resume = &updateResumeMarker{At: time.Now()}
			s, _, _ := againRig(t, p)
			var during *updateResumeMarker
			fleetReleaseReachable = func(context.Context) bool {
				during = s.resumeBeforeRestart.Load()
				return !offline
			}
			s.resumeSelfUpdate()
			waitUpdaterFree(t, s)
			if during == nil {
				t.Fatal("precondition: the second attempt does not know what played")
			}
			if s.resumeBeforeRestart.Load() != nil {
				t.Error("still remembered after the update failed")
			}
		})
	}
}

// The network can be there before the clock is. The age of the update is judged
// only once the clock has left 2015.
func TestSecondAttemptWaitsForTheClock(t *testing.T) {
	s, log, _ := againRig(t, pendingOf(time.Now()))
	now, asked := updateAgainNow, 0
	t.Cleanup(func() { updateAgainNow = now })
	updateAgainNow = func() time.Time {
		if asked++; asked < 4 {
			return time.Date(2015, 1, 1, 0, 1, 0, 0, time.UTC)
		}
		return time.Now()
	}
	s.resumeSelfUpdate()
	waitUpdaterFree(t, s)
	if !strings.Contains(log.String(), "self-update: installing") {
		t.Fatalf("the update was given up because of the clock:\n%s", log)
	}

	s, log, _ = againRig(t, pendingOf(time.Now()))
	_ = os.Remove(selfUpdateResultPath)
	updateAgainNow = func() time.Time { return time.Date(2015, 1, 1, 0, 1, 0, 0, time.UTC) }
	s.resumeSelfUpdate()
	waitUpdaterFree(t, s)
	if strings.Contains(log.String(), "self-update: installing") {
		t.Fatal("started over with a clock that was never set")
	}
}

// A marker that cannot be replaced as a whole stays as it was.
func TestWriteJSONFileNeverLeavesHalfAFile(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "pending.json")
	if err := writeJSONFile(path, pendingOf(time.Now())); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(path)
	// A directory in the temp file's place makes the write fail before the swap.
	if err := os.MkdirAll(filepath.Join(path+".tmp", "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeJSONFile(path, selfUpdatePending{Version: "v9"}); err == nil {
		t.Fatal("the file was written in place")
	}
	if after, _ := os.ReadFile(path); !bytes.Equal(before, after) {
		t.Errorf("the marker changed: %s", after)
	}
}

// packedRelease serves a release with the packed and the plain agent, neither of
// which a speaker takes. cut breaks off that many packed downloads halfway.
// fetched lists what was downloaded.
func packedRelease(t *testing.T, cut int) *[]string {
	t.Helper()
	agent := patternBytes(200 << 10)
	gz, _ := gzPack(t, agent)
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	payload, _ := json.Marshal(updatesig.Index{Version: "v1.0.13", Files: map[string]updatesig.File{
		updatesig.AgentFile: fileOf(agent), updatesig.PackedFile: fileOf(gz)}})
	fetched := &[]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch name := lastPathPart(r.URL.Path); name {
		case updatesig.IndexName:
			_, _ = w.Write(payload)
		case updatesig.SigName:
			_, _ = io.WriteString(w, updatesig.Sign(priv, payload))
		case updatesig.PackedFile:
			*fetched = append(*fetched, "packed")
			if len(*fetched) <= cut {
				w.Header().Set("Content-Length", strconv.Itoa(len(gz)))
				_, _ = w.Write(gz[:100]) // less than the peek of the ELF header needs
				_ = http.NewResponseController(w).Flush()
				panic(http.ErrAbortHandler)
			}
			_, _ = w.Write(gz)
		default:
			*fetched = append(*fetched, "plain")
			_, _ = w.Write(agent)
		}
	}))
	t.Cleanup(srv.Close)
	src, _ := json.Marshal(selfUpdateSource{Base: srv.URL + "/", Keys: []string{base64.StdEncoding.EncodeToString(pub)}})
	mustWrite(t, selfUpdateSourcePath, src, 0o600)
	return fetched
}

// The packed download loses the network first and is refused when it is
// repeated: the plain file follows all the same.
func TestPlainFileFollowsAPackedOneRefusedAfterANetworkRetry(t *testing.T) {
	s, log, _ := againRig(t, pendingOf(time.Now()))
	fetched := packedRelease(t, 2)
	waits := selfUpdateNetRetry
	t.Cleanup(func() { selfUpdateNetRetry = waits })
	selfUpdateNetRetry = []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond}
	s.otaEffects.memAvailableKB = func() int64 { return 1 << 20 }
	s.selfUpd.claim()
	s.runSelfUpdate()
	if got := strings.Join(*fetched, " "); got != "packed packed packed plain" {
		t.Errorf("fetched %q\n%s", got, log)
	}
}

// There is memory for the packed file but not for the plain one: when the packed
// one is refused, the speaker restarts before it takes the plain one, and goes
// on with the plain one afterwards.
func TestPlainFileAfterARefusedPackedOneGetsItsMemoryFirst(t *testing.T) {
	s, _, _ := againRig(t, pendingOf(time.Now()))
	marker := otaRebootMarkerPath
	t.Cleanup(func() { otaRebootMarkerPath = marker })
	otaRebootMarkerPath = filepath.Join(t.TempDir(), "ota-reboot")
	fetched := packedRelease(t, 0)
	fx := s.otaEffects
	// Between the two: 200 KB plain, next to nothing packed.
	fx.memAvailableKB = func() int64 { return (updateRoomyRAM + 100<<10) / 1024 }
	fx.nandHasRoom = func(string, int64) bool { return false }
	fx.wlanMode = func() string { return "wpa" }
	fx.sleep = func(time.Duration) {}
	var atRestart []string
	var p selfUpdatePending
	fx.reboot = func() error {
		atRestart = append(atRestart, strings.Join(*fetched, " "))
		b, _ := os.ReadFile(selfUpdatePendingPath)
		_ = json.Unmarshal(b, &p)
		return nil
	}
	s.selfUpd.claim()
	s.runSelfUpdate()
	if len(atRestart) != 1 || atRestart[0] != "packed" || !p.Planned || !p.Plain || p.Retried {
		t.Fatalf("restarts after %q with the marker %+v, want one after the packed file", atRestart, p)
	}
	if got := strings.Join(*fetched, " "); got != "packed plain" {
		t.Errorf("without the restart: fetched %q", got)
	}

	*fetched = nil
	_ = os.Remove(selfUpdateResultPath)
	if !s.startUpdateAgain(p, "v1.0.12", "x") {
		t.Fatal("the update does not carry on after the restart")
	}
	waitUpdaterFree(t, s)
	if got := strings.Join(*fetched, " "); got != "plain" || len(atRestart) != 1 {
		t.Errorf("after the restart: fetched %q, %d restarts", got, len(atRestart))
	}
}
