package main

import (
	"errors"
	"reflect"
	"testing"
	"time"
)

func TestCompareVerBuildMatchesTheWindow(t *testing.T) {
	cases := []struct {
		av, ab, bv, bb string
		want           int
	}{
		{"v1.20.5", "", "v1.20.4", "", 1},
		{"v1.20.4", "", "v1.20.5", "", -1},
		{"1.20.5", "2026-12-20-2106", "v1.20.5", "2026-12-20-2106", 0},
		{"v1.20.5", "2026-12-20-2106", "v1.20.5", "2026-12-19-0101", 1},
		{"v1.20.5", "2026-12-20-2106", "v1.20.5", "", 1}, // a missing stamp counts as older
		{"v1.20.5-3-gabc", "", "v1.20.5", "", 0},
		{"v1.10.0", "", "v1.9.9", "", 1},
		{"v2", "", "v1.99.99", "", 1},
	}
	for _, c := range cases {
		if got := compareVerBuild(c.av, c.ab, c.bv, c.bb); got != c.want {
			t.Errorf("compareVerBuild(%q,%q,%q,%q) = %d, want %d", c.av, c.ab, c.bv, c.bb, got, c.want)
		}
	}
}

func TestBoxNeedsUpdateMatchesTheWindow(t *testing.T) {
	const ver, build, sha = "v1.20.5", "2026-12-20-2106", "aaa"
	cases := []struct {
		name string
		box  BoxInfo
		want bool
	}{
		{"older version", BoxInfo{Kind: "str", Version: "v1.20.4", Build: "2026-12-19-0000"}, true},
		{"stock", BoxInfo{Kind: "stock", Version: "v1.0.0"}, false},
		{"no version", BoxInfo{Kind: "str"}, false},
		{"mid-update", BoxInfo{Kind: "str", Version: "v1.20.4", OTAPending: true}, false},
		{"runs this agent", BoxInfo{Kind: "str", Version: "v1.20.4", AgentRunningSha256: sha}, false},
		{"runs another agent though disk has ours", BoxInfo{Kind: "str", Version: "v1.20.4", AgentRunningSha256: "bbb", AgentBinarySha256: sha}, true},
		{"older agent, disk has ours", BoxInfo{Kind: "str", Version: "v1.20.4", AgentBinarySha256: sha}, false},
		{"newer than the app", BoxInfo{Kind: "str", Version: "v1.21.0"}, false},
		{"same version, older stamp", BoxInfo{Kind: "str", Version: "v1.20.5", Build: "2026-12-01-0000"}, true},
	}
	for _, c := range cases {
		if got := boxNeedsUpdate(c.box, ver, build, sha); got != c.want {
			t.Errorf("%s: boxNeedsUpdate = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestSplitUpdateTargetsKeepsEngineOnlySpeakers(t *testing.T) {
	a := BoxInfo{Host: "192.0.2.1"}
	b := BoxInfo{Host: "192.0.2.2"}
	c := BoxInfo{Host: "192.0.2.3"}
	up, eng := splitUpdateTargets([]updateRow{
		{Box: a, NeedsUpdate: true},
		{Box: b, EngineMissing: true},
		{Box: c},
		{Box: BoxInfo{}, NeedsUpdate: true},
	})
	if !reflect.DeepEqual(up, []BoxInfo{a}) || !reflect.DeepEqual(eng, []BoxInfo{b}) {
		t.Fatalf("updates=%v engines=%v", up, eng)
	}
}

func TestPlanUpdateAllReadsOnlyCurrentSpeakers(t *testing.T) {
	boxes := []BoxInfo{
		{Host: "192.0.2.1", Kind: "str", Version: "v1.20.4", FriendlyName: "Kitchen"},
		{Host: "192.0.2.2", Kind: "str", Version: "v1.20.5", Build: "b", AgentRunningSha256: "sha"},
		{Host: "192.0.2.3", Kind: "str", Version: "v1.20.5", Build: "b", AgentRunningSha256: "sha"},
		{Host: "192.0.2.4", Kind: "stock"},
		{Host: "192.0.2.5", Kind: "str", Version: "v1.20.4", Offline: true},
	}
	var read []string
	readVersion := func(host string, port int) (map[string]string, error) {
		read = append(read, host)
		switch host {
		case "192.0.2.2":
			return map[string]string{"goLibrespot": "missing"}, nil
		case "192.0.2.3":
			return map[string]string{"goLibrespot": "present"}, nil
		}
		return nil, errors.New("asleep")
	}
	preflight := func(host string, port int) (StoragePreflight, error) {
		return StoragePreflight{Tight: host == "192.0.2.1"}, nil
	}
	plan := planUpdateAll(boxes, "v1.20.5", "b", "sha", readVersion, preflight)
	if !reflect.DeepEqual(read, []string{"192.0.2.2", "192.0.2.3"}) {
		t.Errorf("read the versions of %v, want only the current speakers", read)
	}
	if len(plan.Updates) != 1 || plan.Updates[0].Host != "192.0.2.1" {
		t.Errorf("updates = %+v", plan.Updates)
	}
	if len(plan.Engines) != 1 || plan.Engines[0].Host != "192.0.2.2" {
		t.Errorf("engines = %+v", plan.Engines)
	}
	if len(plan.Current) != 1 || plan.Current[0].Host != "192.0.2.3" {
		t.Errorf("current = %+v", plan.Current)
	}
	if len(plan.Skipped) != 2 {
		t.Errorf("skipped = %+v", plan.Skipped)
	}
	if !reflect.DeepEqual(plan.TightStorage, []string{"192.0.2.1"}) {
		t.Errorf("tight = %v", plan.TightStorage)
	}
	targets := plan.fleetTargets()
	if len(targets) != 2 || targets[0].EngineOnly || !targets[1].EngineOnly || targets[0].Name != "Kitchen" {
		t.Errorf("targets = %+v", targets)
	}
}

// installClock drives verifyInstalled without waiting.
type installClock struct{ t time.Time }

func (c *installClock) now() time.Time        { return c.t }
func (c *installClock) sleep(d time.Duration) { c.t = c.t.Add(d) }

func newInstallIO(clock *installClock, probe func(int) (map[string]string, error), engine func() (engineResult, error)) (installSpeakerIO, *[]bool) {
	var running []bool
	calls := 0
	return installSpeakerIO{
		recordIntent: func(string, int, string, string, string, bool) {},
		setRunning:   func(b bool) { running = append(running, b) },
		install:      func(string, string) (InstallResult, error) { return InstallResult{OK: true}, nil },
		probe: func(string, int) (map[string]string, error) {
			calls++
			return probe(calls)
		},
		ensureEngine: func(string, int) (engineResult, error) { return engine() },
		sleep:        clock.sleep,
		now:          clock.now,
		appVersion:   "v1.20.5",
		appSha:       "sha",
	}, &running
}

func TestInstallSpeakerWaitsForAgentAndEngine(t *testing.T) {
	clock := &installClock{t: time.Unix(0, 0)}
	io, running := newInstallIO(clock, func(n int) (map[string]string, error) {
		switch {
		case n < 3:
			return nil, errors.New("rebooting")
		case n < 5:
			return map[string]string{"version": "v1.20.5", "agentRunningSha256": "sha", "goLibrespot": "missing"}, nil
		}
		return map[string]string{"version": "v1.20.5", "agentRunningSha256": "sha", "goLibrespot": "present"}, nil
	}, func() (engineResult, error) { return engineInstalled, nil })
	var phases []string
	out, err := installSpeaker(io, installVerifyProduction, "192.0.2.1", 0, "SoundTouch 10", "id", "Kitchen",
		func(p installPhase) { phases = append(phases, p.Phase) })
	if err != nil || !out.Installed || out.EngineMissing {
		t.Fatalf("out=%+v err=%v", out, err)
	}
	if !reflect.DeepEqual(*running, []bool{true, false}) {
		t.Errorf("busy flag = %v, want set then cleared", *running)
	}
	if phases[0] != "installing" || phases[len(phases)-1] != "done" {
		t.Errorf("phases = %v", phases)
	}
}

func TestInstallSpeakerCountsATooFullSpeakerAsInstalled(t *testing.T) {
	clock := &installClock{t: time.Unix(0, 0)}
	pushes := 0
	io, _ := newInstallIO(clock, func(int) (map[string]string, error) {
		return map[string]string{"version": "v1.20.5", "agentRunningSha256": "sha", "goLibrespot": "missing"}, nil
	}, func() (engineResult, error) {
		pushes++
		return engineNone, errors.New("status 507: insufficient nand")
	})
	out, _ := installSpeaker(io, installVerifyProduction, "192.0.2.1", 0, "", "", "", nil)
	if !out.Installed || !out.EngineMissing || pushes != 2 {
		t.Fatalf("out=%+v pushes=%d, want installed without the engine after two refusals", out, pushes)
	}
}

func TestInstallSpeakerTimesOutOnASilentSpeaker(t *testing.T) {
	clock := &installClock{t: time.Unix(0, 0)}
	io, _ := newInstallIO(clock, func(int) (map[string]string, error) { return nil, errors.New("gone") },
		func() (engineResult, error) { return engineNone, nil })
	out, err := installSpeaker(io, installVerifyProduction, "192.0.2.1", 0, "", "", "", nil)
	if err != nil || out.Installed {
		t.Fatalf("out=%+v err=%v, want not installed", out, err)
	}
	if clock.t.Sub(time.Unix(0, 0)) > installVerifyProduction.hard {
		t.Errorf("waited %v, past the hard ceiling", clock.t.Sub(time.Unix(0, 0)))
	}
}

func TestInstallSpeakerTreatsNotBackAsAWait(t *testing.T) {
	clock := &installClock{t: time.Unix(0, 0)}
	io, running := newInstallIO(clock, nil, nil)
	io.install = func(string, string) (InstallResult, error) {
		return InstallResult{Code: "speaker-not-back"}, nil
	}
	out, err := installSpeaker(io, installVerifyProduction, "192.0.2.1", 0, "", "", "", nil)
	if err != nil || !out.Waiting || out.Installed {
		t.Fatalf("out=%+v err=%v", out, err)
	}
	if !reflect.DeepEqual(*running, []bool{true, false}) {
		t.Errorf("busy flag = %v", *running)
	}
}

func TestInstallAgentOnTarget(t *testing.T) {
	if installAgentOnTarget(map[string]string{"version": "v1", "agentRunningSha256": "old"}, "new") {
		t.Error("an older agent still running counted as the install")
	}
	if !installAgentOnTarget(map[string]string{"version": "v1"}, "new") {
		t.Error("an agent without a hash and any version must count")
	}
	if installAgentOnTarget(nil, "") || installAgentOnTarget(map[string]string{}, "") {
		t.Error("no answer counted as installed")
	}
}
