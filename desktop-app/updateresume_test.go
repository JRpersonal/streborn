package main

import (
	"errors"
	"testing"
	"time"
)

// An update the app was stopped in the middle of is finished at the next start
// (#2694): the engine of a speaker that reached the target goes over, a
// speaker the agent never reached is pointed out, and nothing at all happens
// without a record of an interrupted run.

func resumeTarget() otaTarget {
	return otaTarget{sha: testAppSha, build: testAppBuild, version: testAppVer}
}

func openIntent(host string, at time.Time) updateIntent {
	return updateIntent{Host: host, Port: 8888, DeviceID: "", Name: "Kitchen", TargetVersion: testAppVer,
		WantEngine: true, StartedAt: at}
}

func TestResumeVerdict(t *testing.T) {
	at := time.Date(2026, 12, 20, 18, 23, 0, 0, time.UTC)
	in := openIntent("192.0.2.4", at)
	dropped := newVersion("missing")
	dropped["goLibrespotDroppedForUpdate"] = "true"
	lowDisk := newVersion("present")
	lowDisk["goLibrespotLowDisk"] = "true"
	swap := newVersion("missing")
	swap["otaSwapFailed"] = "no room"
	other := newVersion("missing")
	other["deviceID"] = "BBBBBBBBBBBB"
	other["boxDeviceID"] = "B2B2B2B2B2B2"
	mine := in
	mine.DeviceID = "AAAAAAAAAAAA"
	cases := []struct {
		name string
		in   updateIntent
		live map[string]string
		want resumeAction
	}{
		// The field case: agent v1.20.5 running, engine dropped for the update.
		{"on target, engine dropped for the update", in, dropped, resumeEngine},
		{"on target, engine missing", in, newVersion("missing"), resumeEngine},
		{"on target with the engine: nothing left", in, newVersion("present"), resumeDone},
		{"on target, engine held back for room: nothing a delivery fixes", in, lowDisk, resumeDone},
		{"the agent never arrived", in, oldVersion(), resumeNotReached},
		{"the new agent could not be written to storage", in, swap, resumeNotReached},
		{"does not answer", in, nil, resumeLeave},
		{"another speaker answers at the address", mine, other, resumeLeave},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := resumeVerdict(c.in, c.live, resumeTarget()); got != c.want {
				t.Fatalf("verdict = %d, want %d", got, c.want)
			}
		})
	}
}

func TestResumableOnlyInterruptedRunsOfThisBuild(t *testing.T) {
	now := time.Date(2026, 12, 20, 18, 26, 16, 0, time.UTC)
	in := openIntent("192.0.2.4", now.Add(-3*time.Minute))
	if !resumable(in, testAppVer, now) {
		t.Fatal("an open record of this build from three minutes ago is not resumed")
	}
	ended := in
	ended.Ended = true
	if resumable(ended, testAppVer, now) {
		t.Error("a run that ended and told the owner is finished again")
	}
	if resumable(in, "v1.0.21", now) {
		t.Error("a record written for another version is finished by this build")
	}
	old := openIntent("192.0.2.4", now.Add(-25*time.Hour))
	if resumable(old, testAppVer, now) {
		t.Error("an update started more than a day ago is finished without asking")
	}
}

func TestPlanResume(t *testing.T) {
	now := time.Date(2026, 12, 20, 18, 26, 16, 0, time.UTC)
	started := now.Add(-3 * time.Minute)
	ended := openIntent("192.0.2.70", started)
	ended.Ended = true
	foreign := openIntent("192.0.2.71", started)
	foreign.TargetVersion = testOldVer
	list := []updateIntent{
		openIntent("192.0.2.60", started),  // engine missing
		openIntent("192.0.2.239", started), // engine missing
		openIntent("192.0.2.4", started),   // engine missing
		openIntent("192.0.2.5", started),   // agent never arrived
		openIntent("192.0.2.6", started),   // all there
		openIntent("192.0.2.7", started),   // does not answer
		ended,
		foreign,
	}
	read := func(host string, _ int) (map[string]string, error) {
		switch host {
		case "192.0.2.60", "192.0.2.239", "192.0.2.4":
			v := newVersion("missing")
			v["goLibrespotDroppedForUpdate"] = "true"
			return v, nil
		case "192.0.2.5":
			return oldVersion(), nil
		case "192.0.2.6":
			return newVersion("present"), nil
		case "192.0.2.7":
			return nil, errUnreachable
		}
		t.Fatalf("read %s, whose record is not an interrupted run of this build", host)
		return nil, nil
	}
	plan, clear, end := planResume(list, testAppVer, now, resumeTarget(), read)
	if len(plan.Engines) != 3 {
		t.Fatalf("engine targets = %+v, want the three speakers", plan.Engines)
	}
	for i, h := range []string{"192.0.2.60", "192.0.2.239", "192.0.2.4"} {
		if g := plan.Engines[i]; g.Host != h || !g.EngineOnly || g.Port != 8888 {
			t.Errorf("engine target %d = %+v, want %s engine-only on 8888", i, g, h)
		}
	}
	if len(plan.Unfinished) != 1 || plan.Unfinished[0].Host != "192.0.2.5" || plan.Unfinished[0].Target != testAppVer {
		t.Errorf("unfinished = %+v, want 192.0.2.5", plan.Unfinished)
	}
	if len(end) != 1 || end[0] != "192.0.2.5" {
		t.Errorf("ended = %v, want the unfinished speaker only", end)
	}
	if len(clear) != 1 || clear[0] != "192.0.2.6" {
		t.Errorf("cleared = %v, want the speaker that is all there", clear)
	}
}

func TestPlanResumeWithoutRecordsDoesNothing(t *testing.T) {
	plan, clear, end := planResume(nil, testAppVer, time.Now(), resumeTarget(), func(string, int) (map[string]string, error) {
		t.Fatal("a speaker was read without a record of an interrupted run")
		return nil, nil
	})
	if len(plan.Engines)+len(plan.Unfinished)+len(clear)+len(end) != 0 {
		t.Fatalf("plan = %+v clear=%v end=%v, want nothing", plan, clear, end)
	}
}

// The resumed speaker gets its engine through the update's own engine step,
// and the record goes once the speaker reports the engine.
func TestOrchestrateResumeDeliversTheEngine(t *testing.T) {
	fb := newOtaFakeBox()
	delivered := false
	fb.versionAt = func(time.Time) (map[string]string, error) {
		if delivered {
			return newVersion("present"), nil
		}
		v := newVersion("missing")
		v["goLibrespotDroppedForUpdate"] = "true"
		return v, nil
	}
	seams := fb.seams()
	inner := seams.ensureEngine
	seams.ensureEngine = func(host string, port int) (engineResult, error) {
		if r, err := inner(host, port); err != nil {
			return r, err
		}
		delivered = true
		return engineInstalled, nil
	}
	var ends []string
	seams.endIntent = func(host string, _ int) { ends = append(ends, host) }
	out, err := orchestrateResume(seams, otaProductionPolicy,
		[]FleetTarget{{Host: "192.0.2.4", Port: 8888, Name: "Kitchen", EngineOnly: true}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Rows) != 1 || out.Rows[0].Outcome != outcomeDone || !out.Rows[0].EngineDelivered || !out.Rows[0].EngineOnly {
		t.Fatalf("rows = %+v, want one done engine-only row with the engine delivered", out.Rows)
	}
	if len(fb.engineCalls) != 1 {
		t.Errorf("engine pushes = %d, want 1", len(fb.engineCalls))
	}
	if len(fb.pushes) != 0 {
		t.Errorf("the agent was pushed %d times on a resume", len(fb.pushes))
	}
	if len(fb.clears) != 1 {
		t.Errorf("record cleared %d times, want once", len(fb.clears))
	}
	if len(ends) != 0 {
		t.Errorf("a cleared record was marked ended: %v", ends)
	}
	if !fb.hasOutcome("resume: finishing an interrupted update") {
		t.Errorf("the journal does not say the interrupted update was finished: %v", fb.outcomes)
	}
	if otaRunning.Load() {
		t.Error("the app still reports an update running")
	}
}

// A speaker that is not where the plan found it gets nothing, and its record
// is ended so the next start does not try again.
func TestOrchestrateResumeSendsNothingOffTarget(t *testing.T) {
	fb := newOtaFakeBox()
	seams := fb.seams()
	var ends []string
	seams.endIntent = func(host string, _ int) { ends = append(ends, host) }
	out, err := orchestrateResume(seams, otaProductionPolicy,
		[]FleetTarget{{Host: "192.0.2.5", Port: 8888, Name: "Bath", EngineOnly: true}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if out.Rows[0].Outcome != outcomeFailed || out.Rows[0].Err != errResumeNotOnTarget.Error() {
		t.Fatalf("row = %+v, want failed, not on target", out.Rows[0])
	}
	if len(fb.engineCalls)+len(fb.pushes) != 0 {
		t.Errorf("something was sent: %d engine, %d agent", len(fb.engineCalls), len(fb.pushes))
	}
	if len(ends) != 1 || ends[0] != "192.0.2.5" {
		t.Errorf("ended = %v, want the speaker's record", ends)
	}
}

// A resume never runs beside another update: the one-run latch turns it away.
func TestOrchestrateResumeWaitsForNoOtherRun(t *testing.T) {
	release, err := otaOrch.claim("a test update")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	fb := newOtaFakeBox()
	_, err = orchestrateResume(fb.seams(), otaProductionPolicy, []FleetTarget{{Host: "192.0.2.4", Port: 8888, EngineOnly: true}}, nil)
	if err == nil {
		t.Fatal("a resume ran beside another update")
	}
	if len(fb.engineCalls) != 0 {
		t.Error("the engine was sent while another update ran")
	}
}

// The runs an owner starts end their records, so a record the next start
// finds open can only be a run that was cut short.
func TestFleetRunEndsItsRecords(t *testing.T) {
	fb := newOtaFakeBox()
	fb.rebootsTo(60*time.Second, func(time.Time) map[string]string { return newVersion("missing") })
	// The engine never gets through in its window: the record stays.
	fb.engineReplies = []engineReply{{err: errors.New("connection reset by peer")}}
	seams := fb.seams()
	var ends []string
	seams.endIntent = func(host string, _ int) { ends = append(ends, host) }
	out, err := orchestrateFleet(seams, otaProductionPolicy, []FleetTarget{{Host: "192.0.2.4", Port: 8888, Name: "Kitchen"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if out.Rows[0].Outcome != outcomePartial {
		t.Fatalf("row = %+v, want partial", out.Rows[0])
	}
	if len(fb.clears) != 0 || len(ends) != 1 || ends[0] != "192.0.2.4" {
		t.Errorf("clears=%d ends=%v, want the record kept and ended", len(fb.clears), ends)
	}
}

// The single-speaker run ends its record the same way.
func TestSpeakerRunEndsItsRecord(t *testing.T) {
	fb := newOtaFakeBox()
	fb.rebootsTo(60*time.Second, func(time.Time) map[string]string { return newVersion("missing") })
	fb.engineReplies = []engineReply{{err: errors.New("connection reset by peer")}}
	seams := fb.seams()
	var ends []string
	seams.endIntent = func(host string, _ int) { ends = append(ends, host) }
	out, _ := orchestrateSpeaker(seams, otaProductionPolicy, "192.0.2.4", 8888, "", "Kitchen", nil)
	if out.Outcome != outcomePartial {
		t.Fatalf("outcome = %q, want partial", out.Outcome)
	}
	if len(ends) != 1 {
		t.Errorf("ends = %v, want the record ended once", ends)
	}
}

// The honesty re-check of a fleet row keeps the record when the engine is
// gone again after the engine step had already cleared it.
func TestFleetRowLosingItsEngineKeepsTheRecord(t *testing.T) {
	fb := newOtaFakeBox()
	cleared := false
	fb.rebootsTo(60*time.Second, func(time.Time) map[string]string {
		// Present until the engine step confirmed it and cleared the record,
		// gone at the re-check right after (the extra reboot of a tight box).
		if cleared {
			return newVersion("missing")
		}
		return newVersion("present")
	})
	seams := fb.seams()
	inner := seams.clearIntent
	seams.clearIntent = func(host string, port int) {
		inner(host, port)
		cleared = true
	}
	var ends []string
	seams.endIntent = func(host string, _ int) { ends = append(ends, host) }
	out, err := orchestrateFleet(seams, otaProductionPolicy, []FleetTarget{{Host: "192.0.2.4", Port: 8888, Name: "Kitchen"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	row := out.Rows[0]
	if row.Outcome != outcomePartial || row.Unmet != unmetSpotifyEngine {
		t.Fatalf("row = %+v, want partial for the lost engine", row)
	}
	if len(fb.intents) != 2 {
		t.Errorf("record written %d times, want once more after the engine was lost", len(fb.intents))
	}
	if len(ends) != 1 {
		t.Errorf("ended = %v, want the row's record ended", ends)
	}
}

// installRecords counts what an install does with its record.
type installRecords struct{ records, clears, ends int }

func (r *installRecords) wire(io *installSpeakerIO) {
	io.recordIntent = func(string, int, string, string, string, bool) { r.records++ }
	io.clearIntent = func(string, int) { r.clears++ }
	io.endIntent = func(string, int) { r.ends++ }
}

// An install's engine delivery runs with its record written (the install
// itself clears older records first), and the record goes once the speaker
// answers with its engine.
func TestInstallKeepsItsRecordThroughTheEngineStep(t *testing.T) {
	clock := &installClock{t: time.Unix(0, 0)}
	io, _ := newInstallIO(clock, func(n int) (map[string]string, error) {
		if n < 2 {
			return map[string]string{"version": "v1.20.5", "agentRunningSha256": "sha", "goLibrespot": "missing"}, nil
		}
		return map[string]string{"version": "v1.20.5", "agentRunningSha256": "sha", "goLibrespot": "present"}, nil
	}, func() (engineResult, error) { return engineInstalled, nil })
	var r installRecords
	r.wire(&io)
	out, err := installSpeaker(io, installVerifyProduction, "192.0.2.1", 0, "", "id", "Kitchen", nil)
	if err != nil || !out.Installed || out.EngineMissing {
		t.Fatalf("out=%+v err=%v", out, err)
	}
	if r.records != 2 || r.clears != 1 || r.ends != 0 {
		t.Errorf("records=%d clears=%d ends=%d, want written before the install and again for the verify, then cleared", r.records, r.clears, r.ends)
	}
}

// Installed without the engine (not for room): the record stays, ended, so
// the speaker is pointed out and not taken for an interrupted run.
func TestInstallWithoutTheEngineEndsItsRecord(t *testing.T) {
	clock := &installClock{t: time.Unix(0, 0)}
	io, _ := newInstallIO(clock, func(int) (map[string]string, error) {
		return map[string]string{"version": "v1.20.5", "agentRunningSha256": "sha", "goLibrespot": "missing"}, nil
	}, func() (engineResult, error) { return engineNone, errors.New("connection reset by peer") })
	var r installRecords
	r.wire(&io)
	out, _ := installSpeaker(io, installVerifyProduction, "192.0.2.1", 0, "", "id", "Kitchen", nil)
	if !out.Installed || !out.EngineMissing {
		t.Fatalf("out=%+v, want installed without the engine", out)
	}
	if r.clears != 0 || r.ends != 1 {
		t.Errorf("clears=%d ends=%d, want the record kept and ended", r.clears, r.ends)
	}
}

// A failed install ends whatever record is left.
func TestFailedInstallEndsItsRecord(t *testing.T) {
	clock := &installClock{t: time.Unix(0, 0)}
	io, _ := newInstallIO(clock, nil, nil)
	io.install = func(string, string) (InstallResult, error) { return InstallResult{Code: "firmware-too-old"}, nil }
	var r installRecords
	r.wire(&io)
	_, _ = installSpeaker(io, installVerifyProduction, "192.0.2.1", 0, "", "id", "Kitchen", nil)
	if r.records != 1 || r.ends != 1 || r.clears != 0 {
		t.Errorf("records=%d clears=%d ends=%d, want written once and ended", r.records, r.clears, r.ends)
	}
}
