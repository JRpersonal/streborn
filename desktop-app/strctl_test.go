package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"streborn-app/bosefw"

	"github.com/JRpersonal/streborn/updatesig"
)

// fakeOps is strctlOps without speakers: every write is recorded, never done.
type fakeOps struct {
	unplug     []bool // the progress an install reports, one entry per heartbeat
	boxes      []BoxInfo
	gates      map[string]StickFirmwareGate
	ladders    map[string]bosefw.LadderPlan
	installRes map[string]InstallSpeakerOutcome
	installErr map[string]error
	upPlan     UpdateAllPlan
	upOut      FleetOutcome
	upErr      error
	flashErr   map[string]error
	versions   map[string]map[string]string

	installs []string
	updates  int
	flashes  []string
	diags    []string
}

func (f *fakeOps) discover(time.Duration) ([]BoxInfo, error) { return f.boxes, nil }
func (f *fakeOps) agentVersion(host string, port int) (map[string]string, error) {
	if v, ok := f.versions[host]; ok {
		return v, nil
	}
	return nil, errors.New("no answer")
}
func (f *fakeOps) firmwareInfo(host string) (FirmwareInfo, error) {
	return FirmwareInfo{Reachable: true, Short: "27.0.6"}, nil
}
func (f *fakeOps) firmwareLadder(host string) bosefw.LadderPlan { return f.ladders[host] }
func (f *fakeOps) installGate(host string) StickFirmwareGate    { return f.gates[host] }
func (f *fakeOps) install(host string, port int, model, deviceID, name string, onPhase func(installPhase)) (InstallSpeakerOutcome, error) {
	f.installs = append(f.installs, host)
	// The window's progress of an install that asks for the plug to be pulled.
	progress := unplugRequests(host, onPhase)
	for _, unplug := range f.unplug {
		progress(InstallProgress{Phase: "access", Unplug: unplug})
	}
	return f.installRes[host], f.installErr[host]
}
func (f *fakeOps) planUpdate(boxes []BoxInfo, appSha string) UpdateAllPlan { return f.upPlan }
func (f *fakeOps) update(plan UpdateAllPlan, onPhase func(updatePhase)) (FleetOutcome, error) {
	f.updates++
	return f.upOut, f.upErr
}
func (f *fakeOps) flashStep(host, stepID string) (FirmwareFlashResult, error) {
	f.flashes = append(f.flashes, host+":"+stepID)
	return FirmwareFlashResult{After: "27.0.6"}, f.flashErr[host]
}
func (f *fakeOps) flashBose(host string) (FirmwareFlashResult, error) {
	f.flashes = append(f.flashes, host+":bose")
	return FirmwareFlashResult{After: "27.0.6"}, f.flashErr[host]
}
func (f *fakeOps) exportDiag(path string, hosts []string) (LogExportResult, error) {
	f.diags = append(f.diags, path)
	return LogExportResult{SavePath: path, Bytes: 10}, nil
}

type testRun struct {
	out, errOut bytes.Buffer
	loads       int
}

func (r *testRun) env(ops strctlOps) strctlEnv {
	return strctlEnv{
		out: &r.out, errOut: &r.errOut, ops: ops,
		inNetwork: func(host string) bool { return strings.HasPrefix(host, "192.0.2.") },
		loadRelease: func(context.Context, cliOptions) (string, error) {
			r.loads++
			return "sha", nil
		},
		releaseSha: func(context.Context) string { return "sha" },
		now:        func() time.Time { return time.Unix(1_800_000_000, 0) },
	}
}

func run(t *testing.T, ops strctlOps, args ...string) (int, *testRun) {
	t.Helper()
	r := &testRun{}
	return runStrctl(args, r.env(ops)), r
}

var (
	stockBox = BoxInfo{Host: "192.0.2.10", Kind: "stock", FriendlyName: "Kitchen", Model: "SoundTouch 10", DeviceID: "D10"}
	strBox   = BoxInfo{Host: "192.0.2.11", Kind: "str", FriendlyName: "Living", Model: "SoundTouch 30", Version: "v1.20.4", Port: 8888}
	farBox   = BoxInfo{Host: "198.51.100.5", Kind: "stock", FriendlyName: "Neighbour", Model: "SoundTouch 20"}
)

func TestUsageAndUnknownCommandsExitTwo(t *testing.T) {
	for _, args := range [][]string{nil, {"frobnicate"}, {"plan"}, {"plan", "everything"}, {"discover", "--nope"}, {"discover", "extra"}} {
		if code, _ := run(t, &fakeOps{}, args...); code != exitUsage {
			t.Errorf("%v: exit %d, want %d", args, code, exitUsage)
		}
	}
}

func TestDiscoverKeepsToThisComputersNetwork(t *testing.T) {
	code, r := run(t, &fakeOps{boxes: []BoxInfo{farBox, stockBox, strBox}}, "discover", "--json")
	if code != exitOK {
		t.Fatalf("exit %d: %s", code, r.errOut.String())
	}
	var got struct {
		Speakers []Speaker  `json:"speakers"`
		Excluded []Excluded `json:"excluded"`
	}
	if err := json.Unmarshal(r.out.Bytes(), &got); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, r.out.String())
	}
	if len(got.Speakers) != 2 || got.Speakers[0].Host != "192.0.2.10" || got.Speakers[0].STR || !got.Speakers[1].STR {
		t.Errorf("speakers = %+v", got.Speakers)
	}
	if len(got.Excluded) != 1 || got.Excluded[0].Host != farBox.Host || got.Excluded[0].Reason == "" {
		t.Errorf("excluded = %+v", got.Excluded)
	}
}

func TestOnlySelectsByNameOrAddress(t *testing.T) {
	ops := &fakeOps{boxes: []BoxInfo{stockBox, strBox}}
	_, r := run(t, ops, "discover", "--json", "--only", "living")
	if !strings.Contains(r.out.String(), strBox.Host) || strings.Contains(r.out.String(), stockBox.Host) {
		t.Errorf("--only living selected:\n%s", r.out.String())
	}
}

func TestInstallWithoutYesOnlyPlans(t *testing.T) {
	blocked := BoxInfo{Host: "192.0.2.12", Kind: "stock", FriendlyName: "Old", Model: "SoundTouch 20"}
	ops := &fakeOps{boxes: []BoxInfo{stockBox, strBox, blocked},
		gates: map[string]StickFirmwareGate{blocked.Host: {Blocked: true, Firmware: "9.0.41"}}}
	code, r := run(t, ops, "install", "--json")
	if code != exitOK {
		t.Fatalf("exit %d", code)
	}
	if len(ops.installs) != 0 || r.loads != 0 {
		t.Fatalf("a plan wrote something: installs=%v loads=%d", ops.installs, r.loads)
	}
	var p Plan
	if err := json.Unmarshal(r.out.Bytes(), &p); err != nil {
		t.Fatal(err)
	}
	if p.Applied || p.PlanID == "" || !strings.Contains(p.Hint, "--yes") {
		t.Errorf("plan = %+v", p)
	}
	if len(p.Targets) != 1 || p.Targets[0].Host != stockBox.Host || p.Targets[0].Do != "install" {
		t.Errorf("targets = %+v", p.Targets)
	}
	if len(p.Current) != 1 || p.Current[0].Host != strBox.Host {
		t.Errorf("current = %+v", p.Current)
	}
	if len(p.NeedsPerson) != 1 || !p.NeedsPerson[0].NeedsPerson || !strings.Contains(p.NeedsPerson[0].Say, "9.0.41") {
		t.Errorf("needsPerson = %+v", p.NeedsPerson)
	}
}

func TestPlanIDIsStableAndNamesTheTargets(t *testing.T) {
	a := planID("install", "v1", []PlanTarget{{Speaker: Speaker{Host: "b"}, Do: "install"}, {Speaker: Speaker{Host: "a"}, Do: "install"}})
	b := planID("install", "v1", []PlanTarget{{Speaker: Speaker{Host: "a"}, Do: "install"}, {Speaker: Speaker{Host: "b"}, Do: "install"}})
	c := planID("install", "v1", []PlanTarget{{Speaker: Speaker{Host: "a"}, Do: "install"}})
	if a != b || a == c || len(a) != 16 {
		t.Errorf("planID: %s %s %s", a, b, c)
	}
}

func TestInstallYesExitCodes(t *testing.T) {
	second := BoxInfo{Host: "192.0.2.13", Kind: "stock", FriendlyName: "Bath", Model: "SoundTouch 10"}
	done := InstallSpeakerOutcome{Installed: true, Version: map[string]string{"version": "v1.21.0"}}
	cases := []struct {
		name string
		res  map[string]InstallSpeakerOutcome
		err  map[string]error
		want int
	}{
		{"all done", map[string]InstallSpeakerOutcome{stockBox.Host: done, second.Host: done}, nil, exitOK},
		{"one failed", map[string]InstallSpeakerOutcome{stockBox.Host: done, second.Host: {Result: InstallResult{Code: "install-error"}}}, nil, exitPartial},
		{"all busy", nil, map[string]error{stockBox.Host: errors.New(errBoxBusyToken + " x"), second.Host: errors.New(errBoxBusyToken + " y")}, exitBusy},
		{"needs a person", map[string]InstallSpeakerOutcome{stockBox.Host: {Result: InstallResult{Code: "control-unresponsive"}}, second.Host: {Waiting: true}}, nil, exitNeedsPerson},
		{"all failed", map[string]InstallSpeakerOutcome{stockBox.Host: {Result: InstallResult{Code: "install-error"}}, second.Host: {Result: InstallResult{Code: "x"}}}, nil, exitOther},
	}
	for _, c := range cases {
		ops := &fakeOps{boxes: []BoxInfo{stockBox, second}, installRes: c.res, installErr: c.err}
		code, r := run(t, ops, "install", "--yes", "--json")
		if code != c.want {
			t.Errorf("%s: exit %d, want %d\n%s", c.name, code, c.want, r.out.String())
		}
		if r.loads != 1 {
			t.Errorf("%s: release loaded %d times", c.name, r.loads)
		}
		var rep RunReport
		if err := json.Unmarshal(r.out.Bytes(), &rep); err != nil || !rep.Applied || rep.ExitCode != code {
			t.Errorf("%s: report %+v err %v", c.name, rep, err)
		}
		for _, res := range rep.Results {
			if res.NeedsPerson && res.Say == "" {
				t.Errorf("%s: needsPerson without a sentence: %+v", c.name, res)
			}
		}
	}
}

func TestPrintPlanIDPutsOnlyTheIDOnStdout(t *testing.T) {
	ops := &fakeOps{boxes: []BoxInfo{stockBox, strBox}}
	code, r := run(t, ops, "plan", "install", "--print-plan-id")
	if code != exitOK || len(ops.installs) != 0 || r.loads != 0 {
		t.Fatalf("exit %d, installs %v, loads %d", code, ops.installs, r.loads)
	}
	_, jr := run(t, ops, "plan", "install", "--json")
	var p Plan
	if err := json.Unmarshal(jr.out.Bytes(), &p); err != nil {
		t.Fatal(err)
	}
	if got := r.out.String(); got != p.PlanID+"\n" {
		t.Errorf("stdout = %q, want only the plan id %q", got, p.PlanID)
	}
	plan := r.errOut.String()
	if !strings.Contains(plan, "install") || !strings.Contains(plan, stockBox.FriendlyName) || !strings.Contains(plan, strBox.FriendlyName) {
		t.Errorf("the plan a person reads is not on stderr:\n%s", plan)
	}

	// Nothing to carry out: no id, so a script's "if the id is empty" skips the install.
	code, r = run(t, &fakeOps{boxes: []BoxInfo{strBox}}, "plan", "install", "--print-plan-id")
	if code != exitOK || r.out.Len() != 0 || !strings.Contains(r.errOut.String(), "Nothing to do") {
		t.Errorf("nothing to do: exit %d, stdout %q, stderr %q", code, r.out.String(), r.errOut.String())
	}

	// Only with a plan, never with --yes or a read command.
	for _, args := range [][]string{{"install", "--yes", "--print-plan-id"}, {"discover", "--print-plan-id"}} {
		if code, _ := run(t, &fakeOps{boxes: []BoxInfo{stockBox}}, args...); code != exitUsage {
			t.Errorf("%v: exit %d, want %d", args, code, exitUsage)
		}
	}
}

func TestNothingToInstallIsRefused(t *testing.T) {
	code, _ := run(t, &fakeOps{boxes: []BoxInfo{farBox}}, "install", "--yes", "--json")
	if code != exitRefused {
		t.Errorf("exit %d, want %d", code, exitRefused)
	}
}

func TestUpdatePlanAndRun(t *testing.T) {
	ops := &fakeOps{boxes: []BoxInfo{strBox},
		upPlan: UpdateAllPlan{Updates: []BoxInfo{strBox}, Engines: []BoxInfo{{Host: "192.0.2.14", FriendlyName: "Desk", Kind: "str"}}},
		upOut: FleetOutcome{Rows: []UpdateOutcome{
			{Host: strBox.Host, Outcome: "done", Version: map[string]string{"version": "v1.21.0", "goLibrespot": "present"}},
			{Host: "192.0.2.14", Outcome: "timeout"},
		}}}
	code, r := run(t, ops, "plan", "update", "--json")
	if code != exitOK || ops.updates != 0 {
		t.Fatalf("plan exit %d, updates %d", code, ops.updates)
	}
	var p Plan
	_ = json.Unmarshal(r.out.Bytes(), &p)
	if len(p.Targets) != 2 || p.Targets[0].Do != "update" || p.Targets[1].Do != "engine" {
		t.Errorf("targets = %+v", p.Targets)
	}
	code, r = run(t, ops, "update", "--yes", "--json")
	if code != exitPartial || ops.updates != 1 {
		t.Fatalf("run exit %d, updates %d\n%s", code, ops.updates, r.out.String())
	}
	var rep RunReport
	_ = json.Unmarshal(r.out.Bytes(), &rep)
	if rep.Results[1].Status != "needsPerson" || !strings.Contains(rep.Results[1].Say, "Unplug") {
		t.Errorf("timeout row = %+v", rep.Results[1])
	}
}

func TestFirmwareNeedsBothFlags(t *testing.T) {
	ops := &fakeOps{boxes: []BoxInfo{strBox}}
	code, r := run(t, ops, "firmware", "--yes", "--json")
	if code != exitRefused || len(ops.flashes) != 0 {
		t.Fatalf("exit %d flashes %v", code, ops.flashes)
	}
	if !strings.Contains(r.errOut.String(), "--firmware") {
		t.Errorf("no hint at --firmware: %s", r.errOut.String())
	}
}

func boseStep() bosefw.Step {
	for _, s := range bosefw.AllSteps() {
		if s.Source == bosefw.SourceBose {
			return s
		}
	}
	return bosefw.Step{ID: "bose", Source: bosefw.SourceBose, NetworkOK: true}
}

func TestFirmwareStopsAtTheFirstFailure(t *testing.T) {
	a := BoxInfo{Host: "192.0.2.20", Kind: "str", FriendlyName: "A", Model: "SoundTouch 10"}
	b := BoxInfo{Host: "192.0.2.21", Kind: "str", FriendlyName: "B", Model: "SoundTouch 10"}
	st := boseStep()
	st.NetworkOK = true
	lp := bosefw.LadderPlan{Status: bosefw.StatusFinal, Current: "27.0.3", Steps: []bosefw.Step{st}}
	ops := &fakeOps{boxes: []BoxInfo{a, b}, ladders: map[string]bosefw.LadderPlan{a.Host: lp, b.Host: lp},
		flashErr: map[string]error{a.Host: errors.New("the speaker did not take the file")}}
	code, r := run(t, ops, "firmware", "--yes", "--firmware", "--json")
	if len(ops.flashes) != 1 {
		t.Fatalf("flashed %v, want only the first speaker", ops.flashes)
	}
	if code != exitOther {
		t.Errorf("exit %d\n%s", code, r.out.String())
	}
}

func TestFirmwarePlanLeavesUntestedAndUSBStepsToAPerson(t *testing.T) {
	s := Speaker{Host: "192.0.2.30", Name: "Bar", Model: "SoundTouch 300"}
	_, person, _ := firmwarePlanFor(bosefw.LadderPlan{Status: bosefw.StatusFinal, Current: "27.0.3", Steps: []bosefw.Step{boseStep()}}, s)
	if person == nil || !strings.Contains(person.Say, "untested") {
		t.Errorf("ST300: %+v", person)
	}
	s.Model = "SoundTouch 20"
	usb := bosefw.Step{ID: "x", Version: "14.0.33", Source: bosefw.SourceArchive}
	_, person, _ = firmwarePlanFor(bosefw.LadderPlan{Status: bosefw.StatusLadder, Current: "9.0.41", Steps: []bosefw.Step{usb}}, s)
	if person == nil || !strings.Contains(person.Say, "USB") {
		t.Errorf("unverified step: %+v", person)
	}
	net := bosefw.Step{ID: "y", Version: "14.0.33", Source: bosefw.SourceArchive, NetworkVerified: true}
	target, person, _ := firmwarePlanFor(bosefw.LadderPlan{Status: bosefw.StatusLadder, Current: "9.0.41", Steps: []bosefw.Step{net}}, s)
	if target == nil || person != nil || len(target.Steps) != 1 {
		t.Errorf("verified step: target=%+v person=%+v", target, person)
	}
	_, _, current := firmwarePlanFor(bosefw.LadderPlan{Status: bosefw.StatusUpToDate}, s)
	if !current {
		t.Error("an up-to-date speaker was not current")
	}
}

func TestDiagWritesWhereAsked(t *testing.T) {
	ops := &fakeOps{boxes: []BoxInfo{stockBox}}
	code, r := run(t, ops, "diag", "--json", "--out", "bundle.zip")
	if code != exitOK || len(ops.diags) != 1 || !strings.HasSuffix(ops.diags[0], "bundle.zip") {
		t.Fatalf("exit %d diags %v %s", code, ops.diags, r.errOut.String())
	}
}

// A real App against a fake speaker: status reads the agent's own answer.
func TestStatusReadsAFakeSpeaker(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/agent/version" {
			_ = json.NewEncoder(w).Encode(map[string]string{"version": "v1.20.5", "goLibrespot": "present", "boxHealth": "ok", "nandFreeBytes": strconv.Itoa(40 << 20)})
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	host, portS, _ := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))
	port, _ := strconv.Atoi(portS)
	a := &App{logger: slog.New(slog.NewTextHandler(io.Discard, nil)), httpClient: srv.Client()}
	ops := &liveDiscoverOps{appOps: appOps{a: a}, boxes: []BoxInfo{{Host: host, Port: port, Kind: "str", FriendlyName: "Fake"}}}
	r := &testRun{}
	env := r.env(ops)
	env.inNetwork = func(string) bool { return true }
	if code := runStrctl([]string{"status", "--json"}, env); code != exitOK {
		t.Fatalf("exit %d: %s", code, r.errOut.String())
	}
	var got struct {
		Speakers []SpeakerStatus `json:"speakers"`
	}
	if err := json.Unmarshal(r.out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Speakers) != 1 || !got.Speakers[0].Reachable || got.Speakers[0].Spotify != "present" || got.Speakers[0].NandFreeMB != 40 {
		t.Errorf("status = %+v", got.Speakers)
	}
}

// liveDiscoverOps is appOps with a fixed speaker list instead of mDNS.
type liveDiscoverOps struct {
	appOps
	boxes []BoxInfo
}

func (o *liveDiscoverOps) discover(time.Duration) ([]BoxInfo, error) { return o.boxes, nil }

// The release files: a fake release signed with a test key.
func fakeRelease(t *testing.T, tamper func(files map[string][]byte)) (*httptest.Server, string) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	old := updatesig.PublicKeys
	updatesig.PublicKeys = append([]string{base64.StdEncoding.EncodeToString(pub)}, old...)
	t.Cleanup(func() { updatesig.PublicKeys = old })
	agent := bytes.Repeat([]byte("A"), 1000)
	engine := bytes.Repeat([]byte("E"), 700)
	sum := func(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }
	idx, _ := json.Marshal(updatesig.Index{Version: "v9.9.9", Build: "2026-12-20-0000", Files: map[string]updatesig.File{
		updatesig.AgentFile: {SHA256: sum(agent), Size: int64(len(agent))}, updatesig.EngineFile: {SHA256: sum(engine), Size: int64(len(engine))},
	}})
	files := map[string][]byte{
		updatesig.IndexName:  idx,
		updatesig.SigName:    []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(priv, idx))),
		updatesig.AgentFile:  agent,
		updatesig.EngineFile: engine,
		"SHA256SUMS":         []byte(fmt.Sprintf("%s  %s\n%s  %s\n", sum(agent), updatesig.AgentFile, sum(engine), updatesig.EngineFile)),
	}
	if tamper != nil {
		tamper(files)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		if b, ok := files[name]; ok && strings.Contains(r.URL.Path, "/v9.9.9/") {
			_, _ = w.Write(b)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv, sum(agent)
}

func withReleaseBase(t *testing.T, base string) {
	old := releaseDownloadBase
	releaseDownloadBase = base + "/"
	t.Cleanup(func() { releaseDownloadBase = old })
}

func TestReleaseFilesVerify(t *testing.T) {
	srv, agentSum := fakeRelease(t, nil)
	withReleaseBase(t, srv.URL)
	rf, err := fetchReleaseFiles(context.Background(), srv.Client(), "v9.9.9")
	if err != nil {
		t.Fatal(err)
	}
	if rf.AgentSHA != agentSum || len(rf.Engine) != 700 {
		t.Errorf("files = %s %d", rf.AgentSHA, len(rf.Engine))
	}
	if _, err := fetchReleaseFiles(context.Background(), srv.Client(), "v9.9.8"); err == nil {
		t.Error("a missing release verified")
	}
}

func TestReleaseFilesRefuseTampering(t *testing.T) {
	cases := map[string]func(map[string][]byte){
		"agent swapped":    func(f map[string][]byte) { f[updatesig.AgentFile] = bytes.Repeat([]byte("B"), 1000) },
		"index re-written": func(f map[string][]byte) { f[updatesig.IndexName] = append(f[updatesig.IndexName], ' ') },
		"sums disagree": func(f map[string][]byte) {
			f["SHA256SUMS"] = []byte(strings.Repeat("0", 64) + "  " + updatesig.AgentFile + "\n")
		},
		"signature missing": func(f map[string][]byte) { delete(f, updatesig.SigName) },
	}
	for name, tamper := range cases {
		srv, _ := fakeRelease(t, tamper)
		withReleaseBase(t, srv.URL)
		if _, err := fetchReleaseFiles(context.Background(), srv.Client(), "v9.9.9"); err == nil {
			t.Errorf("%s: verified anyway", name)
		}
	}
}

func TestOnlyReleaseVersionsDownload(t *testing.T) {
	for v, want := range map[string]bool{"v1.21.0": true, "v1.21.0-preview.1": true, "1.0.0": false, "v1.0.0": false,
		"v1.20.5-17-g217e477c": false, "v1.20.5-17-g217e477c-dirty": false} {
		if got := isReleaseVersion(v); got != want {
			t.Errorf("isReleaseVersion(%q) = %v", v, got)
		}
	}
}

func TestInNetworks(t *testing.T) {
	_, n, _ := net.ParseCIDR("192.0.2.0/24")
	if !inNetworks("192.0.2.9", []*net.IPNet{n}) || inNetworks("198.51.100.1", []*net.IPNet{n}) || inNetworks("bad", []*net.IPNet{n}) {
		t.Error("inNetworks")
	}
}

// The install waits for the power cut, so strctl asks for it while it runs,
// once per request, and with --json on stderr beside the clean JSON.
func TestInstallAsksToUnplugWhileItWaits(t *testing.T) {
	portable := stockBox
	portable.Model = "SoundTouch Portable"
	for _, c := range []struct {
		name string
		box  BoxInfo
		args []string
		want string
	}{
		{"terminal", stockBox, nil, "Unplug it"},
		{"json", stockBox, []string{"--json"}, "Unplug it"},
		{"portable", portable, nil, "hold AUX"},
	} {
		ops := &fakeOps{boxes: []BoxInfo{c.box}, unplug: []bool{false, true, true, true, false},
			installRes: map[string]InstallSpeakerOutcome{c.box.Host: {Installed: true}}}
		r := &testRun{}
		env := r.env(ops)
		env.isTTY = true
		runStrctl(append([]string{"install", "--yes"}, c.args...), env)
		if got := strings.Count(r.errOut.String(), c.want); got != 1 {
			t.Errorf("%s: asked %d times, want once:\n%s", c.name, got, r.errOut.String())
		}
		if len(c.args) > 0 && !json.Valid(r.out.Bytes()) {
			t.Errorf("%s: stdout is no JSON: %s", c.name, r.out.String())
		}
	}
}

// The real install hears the request from the app's own progress.
func TestInstallListensForTheUnplugRequest(t *testing.T) {
	body := funcBody(t, readSource(t, "strctl.go"), "func (o appOps) install(")
	if !strings.Contains(body, "o.a.progressSink = unplugRequests(host, onPhase)") {
		t.Error("strctl does not listen to the install's request to unplug")
	}
}
