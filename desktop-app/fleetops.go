package main

import (
	"strconv"
	"strings"
	"time"

	wailsrt "github.com/wailsapp/wails/v2/pkg/runtime"
)

// The steps around an install and an "update all" run, in Go.
//
// They used to exist only in the window: write the target down before anything
// is copied, report the app busy so it refuses to close, hold the install open
// until the speaker is really on the new agent, and pick which speakers an
// "update all" run touches (an outdated one gets the update, a current one that
// lost its Spotify engine gets the engine back). strctl, the command-line tool
// AI agents and scripts drive, has no window, so it would have had to copy
// those rules and they would have drifted apart. They live here now, beside the
// orchestrator they feed, and strctl calls exactly these.
//
// The window runs these too: its install button calls InstallSpeaker (and
// VerifySpeakerInstall for a speaker that answered late), its "Update all"
// button asks PlanUpdateAll which speakers to touch. The window only renders
// the phases and the plan, so the app and strctl cannot drift apart. The one
// rule the window still keeps a copy of is boxNeedsUpdate (main.js), because
// the update dots beside every speaker are drawn synchronously from the
// discovered list; fleetops_test.go pins the same table as that copy.

// compareVerBuild orders two (version, build stamp) pairs the way the window
// does (utils.js compareVerBuild): numeric version parts first, a leading v
// and any -suffix ignored, then the stamp as text. -1, 0 or 1.
func compareVerBuild(aVer, aBuild, bVer, bBuild string) int {
	parse := func(v string) []int {
		v = strings.TrimPrefix(strings.TrimSpace(v), "v")
		if i := strings.IndexByte(v, '-'); i >= 0 {
			v = v[:i]
		}
		var out []int
		for _, p := range strings.Split(v, ".") {
			n, _ := strconv.Atoi(p)
			out = append(out, n)
		}
		return out
	}
	pa, pb := parse(aVer), parse(bVer)
	for i := 0; i < len(pa) || i < len(pb); i++ {
		var da, db int
		if i < len(pa) {
			da = pa[i]
		}
		if i < len(pb) {
			db = pb[i]
		}
		if da != db {
			if da < db {
				return -1
			}
			return 1
		}
	}
	switch {
	case aBuild == bBuild:
		return 0
	case aBuild < bBuild:
		return -1
	default:
		return 1
	}
}

// boxNeedsUpdate is main.js boxNeedsUpdate: this app (version, build, embedded
// agent hash) can bring the speaker forward. A stock speaker, one mid-update
// and one already running exactly this build's agent never need it; a speaker
// NEWER than the app is an "update the app" case, never a downgrade.
func boxNeedsUpdate(b BoxInfo, appVer, appBuild, appSha string) bool {
	if b.Kind == "stock" || b.Version == "" || b.OTAPending || appVer == "" {
		return false
	}
	if appSha != "" && b.AgentRunningSha256 != "" {
		if b.AgentRunningSha256 == appSha {
			return false
		}
	} else if appSha != "" && b.AgentBinarySha256 != "" && b.AgentBinarySha256 == appSha {
		return false
	}
	return compareVerBuild(appVer, appBuild, b.Version, b.Build) > 0
}

// updateRow is one speaker's answer in the "update all" pre-flight.
type updateRow struct {
	Box           BoxInfo
	NeedsUpdate   bool
	EngineMissing bool
}

// splitUpdateTargets decides who takes part in an "update all" run: a speaker
// that is behind gets the full update; a current one is kept when its Spotify
// engine is missing, as an engine-only target, instead of being left out of
// the whole-house run (Jens, 2026-07-29). The two groups stay apart because
// they promise different things: the first restarts, the second normally does
// not. Order is preserved, update targets first.
func splitUpdateTargets(rows []updateRow) (updates, engines []BoxInfo) {
	for _, r := range rows {
		if r.Box.Host == "" {
			continue
		}
		if r.NeedsUpdate {
			updates = append(updates, r.Box)
		} else if r.EngineMissing {
			engines = append(engines, r.Box)
		}
	}
	return updates, engines
}

// updateCandidate reports whether a discovered speaker takes part in an
// "update all" run at all, with the reason when not: STR speakers that answer
// and are not mid-update.
func updateCandidate(b BoxInfo) (ok bool, reason string) {
	switch {
	case b.Host == "":
		return false, "no address"
	case b.Kind == "stock":
		return false, "STR is not installed on this speaker"
	case b.Offline:
		return false, "not answering"
	case b.OTAPending:
		return false, "an update is still finishing on this speaker"
	case b.PiSpeaker:
		// The STR Raspberry Pi speaker is updated on the Pi itself (its agent
		// refuses /api/agent/* with 409) and has no Spotify engine: the app
		// never installs or updates anything on it.
		return false, "STR runs on the Raspberry Pi itself and is updated there"
	}
	return true, ""
}

// UpdateAllPlan is what an "update all" run would do, before it does it.
type UpdateAllPlan struct {
	Updates []BoxInfo `json:"updates"`
	Engines []BoxInfo `json:"engines"`
	// Current lists the speakers already on this build with the engine.
	Current []BoxInfo `json:"current"`
	// Skipped lists the speakers left out, with the reason per host.
	Skipped []SkippedSpeaker `json:"skipped"`
	// TightStorage names the update targets whose storage is tight: the update
	// still runs, the engine just has to come back afterwards (ota.go
	// storagePreflight), so it is a note, not a stop.
	TightStorage []string `json:"tightStorage,omitempty"`
	// Storage carries the gate's reading for each tight host (free and needed
	// bytes), so the window's note names the speaker's own figures without
	// asking the speaker a second time.
	Storage map[string]StoragePreflight `json:"storage,omitempty"`
}

// SkippedSpeaker is a speaker a plan leaves out, and why.
type SkippedSpeaker struct {
	Box    BoxInfo `json:"box"`
	Reason string  `json:"reason"`
}

// planUpdateAll is the "update all" pre-flight: one version read per current
// speaker to find a lost engine, nothing written. readVersion is
// BoxAgentVersion; preflight is BoxStoragePreflight (nil skips the note).
func planUpdateAll(boxes []BoxInfo, appVer, appBuild, appSha string,
	readVersion func(host string, port int) (map[string]string, error),
	preflight func(host string, port int) (StoragePreflight, error)) UpdateAllPlan {
	var plan UpdateAllPlan
	var rows []updateRow
	for _, b := range boxes {
		if ok, why := updateCandidate(b); !ok {
			plan.Skipped = append(plan.Skipped, SkippedSpeaker{Box: b, Reason: why})
			continue
		}
		row := updateRow{Box: b, NeedsUpdate: boxNeedsUpdate(b, appVer, appBuild, appSha)}
		if !row.NeedsUpdate {
			// Asleep or unreachable: a read must leave it alone.
			if v, err := readVersion(b.Host, b.Port); err == nil && v["goLibrespot"] == "missing" {
				row.EngineMissing = true
			}
		}
		if !row.NeedsUpdate && !row.EngineMissing {
			plan.Current = append(plan.Current, b)
		}
		rows = append(rows, row)
	}
	plan.Updates, plan.Engines = splitUpdateTargets(rows)
	if preflight != nil {
		for _, b := range plan.Updates {
			if pf, err := preflight(b.Host, b.Port); err == nil && pf.Tight {
				plan.TightStorage = append(plan.TightStorage, b.Host)
				if plan.Storage == nil {
					plan.Storage = map[string]StoragePreflight{}
				}
				plan.Storage[b.Host] = pf
			}
		}
	}
	return plan
}

// fleetTargets turns a plan into the orchestrator's targets.
func (p UpdateAllPlan) fleetTargets() []FleetTarget {
	var out []FleetTarget
	add := func(b BoxInfo, engineOnly bool) {
		name := b.FriendlyName
		if name == "" {
			name = b.Name
		}
		out = append(out, FleetTarget{Host: b.Host, Port: b.Port, DeviceID: b.DeviceID, Name: name, EngineOnly: engineOnly})
	}
	for _, b := range p.Updates {
		add(b, false)
	}
	for _, b := range p.Engines {
		add(b, true)
	}
	return out
}

// planUpdateAll for this app: its own version, build and embedded agent.
func (a *App) planUpdateAll(boxes []BoxInfo) UpdateAllPlan {
	return planUpdateAll(boxes, appVersion, appBuild, embeddedAgentSha256(), a.BoxAgentVersion, a.BoxStoragePreflight)
}

// PlanUpdateAll is the "Update all" pre-flight for the window: which of the
// given speakers get the update, which only get their Spotify engine back, and
// which are tight on storage. Nothing is written. The window hands in the
// speakers it is showing (it keeps its own loop breaker out of the list) and
// renders the answer; RunFleetUpdate then runs the targets.
func (a *App) PlanUpdateAll(boxes []BoxInfo) UpdateAllPlan {
	return a.planUpdateAll(boxes)
}

// updateAll runs a plan: every update and engine target in one batch, the same
// orchestrator the "Update all speakers" button runs.
func (a *App) updateAll(plan UpdateAllPlan, onPhase func(updatePhase)) (FleetOutcome, error) {
	targets := plan.fleetTargets()
	if len(targets) == 0 {
		return FleetOutcome{}, nil
	}
	return a.runFleetUpdate(targets, onPhase)
}

// InstallSpeakerOutcome is the end of one install run.
type InstallSpeakerOutcome struct {
	Host string `json:"host"`
	Name string `json:"name"`
	// Result is InstallSTROnBox's own answer (code, message, log, firmware).
	Result InstallResult `json:"result"`
	// Installed is true once the speaker answered with an STR agent on this
	// build's target (installAgentOnTarget).
	Installed bool `json:"installed"`
	// Waiting marks the two codes that are not failures: the speaker was not
	// back yet, or busy with the firmware's own setup (install.js treats both
	// as a wait, never as "press Install again").
	Waiting bool `json:"waiting"`
	// Version is the last version reading after the install.
	Version map[string]string `json:"version,omitempty"`
	// EngineMissing / EngineReason: installed, but without Spotify.
	EngineMissing bool   `json:"engineMissing"`
	EngineReason  string `json:"engineReason,omitempty"`
	// Reason says why the verify gave up on a speaker that never answered.
	Reason string `json:"reason,omitempty"`
}

// installPhaseEvent is the Wails event every install phase goes out on.
const installPhaseEvent = "install:phase"

// installPhase is one step of an install. The window renders the verify
// passes (Attempt above 0) as its "Spotify" line; strctl prints the steps.
type installPhase struct {
	Host   string `json:"host"`
	Phase  string `json:"phase"` // installing, verifying, engine, done, failed, waiting
	Detail string `json:"detail,omitempty"`
	// Unplug: the speaker ignored the restart and its owner has to cut the power
	// now. Only strctl gets it here; the window has it on install:progress.
	Unplug bool `json:"unplug,omitempty"`
	// One verify pass: what the speaker said this time.
	Attempt     int    `json:"attempt,omitempty"`
	Reachable   bool   `json:"reachable,omitempty"`
	Version     string `json:"version,omitempty"`
	Engine      string `json:"engine,omitempty"`
	RemainingMs int64  `json:"remainingMs,omitempty"`
}

// installSpeakerIO are installSpeaker's I/O, so the decisions run in tests.
type installSpeakerIO struct {
	recordIntent func(host string, port int, targetVersion, deviceID, name string, wantEngine bool)
	// clearIntent and endIntent settle the record once the verify has its
	// answer (nil leaves it as it is).
	clearIntent  func(host string, port int)
	endIntent    func(host string, port int)
	setRunning   func(bool)
	install      func(host, model string) (InstallResult, error)
	probe        func(host string, port int) (map[string]string, error)
	ensureEngine func(host string, port int) (engineResult, error)
	sleep        func(time.Duration)
	now          func() time.Time
	appVersion   string
	appSha       string
}

// installVerifyPolicy is the install verify's clock.
//
// Ten minutes is the budget for a speaker that comes back promptly. It is not
// the budget for one that does not: a donor's SoundTouch 20 took just over
// twenty minutes to return after its update, so each answer from the speaker
// extends the window (liveWindow), up to the hard ceiling.
type installVerifyPolicy struct {
	window, liveWindow, hard time.Duration
	poll                     func(attempt int) time.Duration
	// settleProbe, settleStable and settleMinUptime are waitForStableInstall's:
	// how often it asks, how long the agent must keep answering, and how long
	// the speaker must have been up.
	settleProbe     time.Duration
	settleStable    time.Duration
	settleMinUptime int
}

var installVerifyProduction = installVerifyPolicy{
	window:     10 * time.Minute,
	liveWindow: 5 * time.Minute,
	hard:       30 * time.Minute,
	poll: func(attempt int) time.Duration {
		d := time.Duration(3*attempt) * time.Second
		if d > 20*time.Second {
			d = 20 * time.Second
		}
		return d
	},
	settleProbe:     3 * time.Second,
	settleStable:    30 * time.Second,
	settleMinUptime: 150,
}

// installAgentOnTarget is the install's version of "the agent reached the
// target": a first install has no previous version to compare against, so
// the binary hash decides when both sides know it (an older STR agent still
// running on a speaker being reinstalled does not count), and otherwise any
// reported version means the agent is up.
func installAgentOnTarget(live map[string]string, appSha string) bool {
	if live == nil || live["version"] == "" {
		return false
	}
	if appSha != "" && live["agentRunningSha256"] != "" {
		return live["agentRunningSha256"] == appSha
	}
	return true
}

// installSpeaker installs STR on one speaker and holds the run open until the
// speaker answers on the new agent, with the Spotify engine where it fits.
// port is the agent port when known (0 lets BoxAgentVersion find it).
func installSpeaker(s installSpeakerIO, policy installVerifyPolicy, host string, port int, model, deviceID, name string,
	onPhase func(installPhase)) (InstallSpeakerOutcome, error) {
	emit := func(phase, detail string) {
		if onPhase != nil {
			onPhase(installPhase{Host: host, Phase: phase, Detail: detail})
		}
	}
	out := InstallSpeakerOutcome{Host: host, Name: name}
	// The target goes down before anything is copied, so an install cut short
	// is still known about next time (install.js).
	if s.recordIntent != nil {
		s.recordIntent(host, port, s.appVersion, deviceID, name, true)
	}
	if s.setRunning != nil {
		s.setRunning(true)
		defer s.setRunning(false)
	}
	emit("installing", "")
	res, err := s.install(host, model)
	out.Result = res
	if (err != nil || !res.OK) && s.endIntent != nil {
		// Told in the window; whatever record is left is not an interrupted
		// run's.
		s.endIntent(host, port)
	}
	if err != nil {
		emit("failed", err.Error())
		return out, err
	}
	if !res.OK {
		if res.Code == "speaker-not-back" || res.Code == "speaker-in-setup" {
			out.Waiting = true
			emit("waiting", res.Code)
		} else {
			emit("failed", res.Code)
		}
		return out, nil
	}
	// The install clears any record of an earlier update for this speaker
	// before it touches it (install_str.go, Discussion #871), so the one
	// written above is gone by now. Written again for the verify, which is
	// where the Spotify engine is delivered: an app closed in the middle of
	// it leaves the speaker known, and the next start finishes the job
	// (updateresume.go, #2694).
	if s.recordIntent != nil {
		s.recordIntent(host, port, s.appVersion, deviceID, name, true)
	}
	verifyInto(s, policy, host, port, &out, emit, onPhase)
	settleInstallIntent(s, host, port, out)
	return out, nil
}

// settleInstallIntent is the end of an install's record: gone once the
// speaker answered with its engine (or the engine was refused for room, which
// no later run can change by itself, as in the update), ended otherwise, so
// the speaker is pointed out and not taken for an interrupted run.
func settleInstallIntent(s installSpeakerIO, host string, port int, out InstallSpeakerOutcome) {
	if out.Installed && (!out.EngineMissing || spaceRefusal.MatchString(out.EngineReason)) {
		if s.clearIntent != nil {
			s.clearIntent(host, port)
		}
		return
	}
	if s.endIntent != nil {
		s.endIntent(host, port)
	}
}

// verifyInto runs the verify and writes its answer into out.
func verifyInto(s installSpeakerIO, policy installVerifyPolicy, host string, port int, out *InstallSpeakerOutcome,
	emit func(phase, detail string), onPhase func(installPhase)) {
	emit("verifying", "")
	v := verifyInstalled(s, policy, host, port, emit, onPhase)
	out.Installed = v.ok
	out.Version = v.version
	out.EngineMissing = v.engineMissing
	out.EngineReason = v.engineReason
	out.Reason = v.reason
	if v.ok {
		emit("done", "")
	} else {
		emit("failed", v.reason)
	}
}

// verifySpeakerInstall is the verify alone, for an install whose speaker was
// not back when the install returned and answered later: the install is over,
// only the "really there, with Spotify" half is left.
func verifySpeakerInstall(s installSpeakerIO, policy installVerifyPolicy, host string, port int, name string,
	onPhase func(installPhase)) InstallSpeakerOutcome {
	out := InstallSpeakerOutcome{Host: host, Name: name, Result: InstallResult{OK: true}}
	emit := func(phase, detail string) {
		if onPhase != nil {
			onPhase(installPhase{Host: host, Phase: phase, Detail: detail})
		}
	}
	verifyInto(s, policy, host, port, &out, emit, onPhase)
	return out
}

type verifyResult struct {
	ok            bool
	version       map[string]string
	engineMissing bool
	engineReason  string
	reason        string
}

// verifyInstalled holds an install open until the speaker really is there,
// and delivers the Spotify engine inside that window because nothing is
// allowed to deliver it afterwards in the background.
//
// Both halves, never one: a speaker can report the engine present while its
// agent is still being written, and stopping there declares success on
// software that is not installed yet (fleet run 2026-07-29). The engine is
// pushed only at an agent that is the build this app carries, and at once: an
// install that fits pays no extra wait. A space refusal is not final, though.
// A freshly installed agent can still be tidying up behind itself when the
// first push lands, so only then does the loop wait for the agent to settle
// and ask once more. A second refusal, or the window running out, reports the
// speaker as installed without Spotify: Spotify is one optional component of
// an install and cannot decide whether the install happened (a donor's
// SoundTouch 20 was reported as a failed install while STR ran on it fine,
// 2026-08-11).
//
// emitState reports each pass (nil skips it).
func verifyInstalled(s installSpeakerIO, p installVerifyPolicy, host string, port int, emit func(phase, detail string),
	emitState func(installPhase)) verifyResult {
	start := s.now()
	hardStop := start.Add(p.hard)
	deadline := start.Add(p.window)
	var lastLive map[string]string
	spaceRefusals := 0
	lastRefusal := ""
	for attempt := 1; s.now().Before(deadline) && s.now().Before(hardStop); attempt++ {
		live, err := s.probe(host, port)
		if err != nil {
			live = nil
		}
		if live != nil && live["version"] != "" {
			lastLive = live
			if d := s.now().Add(p.liveWindow); d.Before(hardStop) {
				deadline = d
			} else {
				deadline = hardStop
			}
		}
		if emitState != nil {
			st := installPhase{Host: host, Phase: "verifying", Attempt: attempt, Reachable: live != nil,
				RemainingMs: deadline.Sub(s.now()).Milliseconds(), Engine: "unknown"}
			if live != nil {
				st.Version = live["version"]
				if e := live["goLibrespot"]; e != "" {
					st.Engine = e
				}
			}
			emitState(st)
		}
		if live != nil && live["goLibrespot"] == "present" && live["version"] != "" {
			return verifyResult{ok: true, version: live}
		}
		if live != nil && live["goLibrespot"] == "missing" && installAgentOnTarget(live, s.appSha) {
			emit("engine", "")
			r, err := s.ensureEngine(host, port)
			if err == nil && r == engineNotEmbedded {
				return verifyResult{ok: true, version: live}
			}
			if err != nil && spaceRefusal.MatchString(err.Error()) {
				spaceRefusals++
				lastRefusal = err.Error()
				if spaceRefusals >= 2 {
					return verifyResult{ok: true, version: live, engineMissing: true, engineReason: lastRefusal}
				}
				// Let the fresh agent settle, then the next pass asks again.
				// The wait does the polling, so this pass sleeps no further. A
				// wait that runs out is the window ending.
				until := deadline
				if hardStop.Before(until) {
					until = hardStop
				}
				if !waitForStableInstall(s, p, host, port, until) {
					break
				}
				continue
			}
		}
		s.sleep(p.poll(attempt))
	}
	if lastLive != nil && lastLive["version"] != "" {
		reason := lastRefusal
		if reason == "" {
			reason = "engine not delivered inside the install window"
		}
		return verifyResult{ok: true, version: lastLive, engineMissing: true, engineReason: reason}
	}
	return verifyResult{reason: "timeout waiting for the speaker to reach the installed state"}
}

// waitForStableInstall waits (bounded by until) until the agent answers and
// KEEPS answering for settleStable, past the reboot-prone settling window
// (uptime >= settleMinUptime), with an uptime drop between two reads counted
// as a reboot that resets the clock. Agents too old to report their uptime
// are judged on answering alone. The update's own gate is
// speakerUpdater.waitForStableAgent; this is the same rule on the install's
// I/O.
func waitForStableInstall(s installSpeakerIO, p installVerifyPolicy, host string, port int, until time.Time) bool {
	var up time.Time
	lastUptime := -1
	for s.now().Before(until) {
		s.sleep(p.settleProbe)
		v, err := s.probe(host, port)
		if err != nil {
			up = time.Time{}
			lastUptime = -1
			continue
		}
		if uptime, ok := parseUptime(v["uptimeSec"]); ok {
			if uptime < lastUptime {
				up = time.Time{} // rebooted between reads
			}
			lastUptime = uptime
			if uptime < p.settleMinUptime {
				continue // still in the settling window
			}
		}
		now := s.now()
		if up.IsZero() {
			up = now
		}
		if now.Sub(up) >= p.settleStable {
			return true
		}
	}
	return false
}

// installSpeakerIO for this app.
func (a *App) installSpeakerSeams() installSpeakerIO {
	return installSpeakerIO{
		recordIntent: a.RecordUpdateIntent,
		clearIntent:  a.ClearUpdateIntent,
		endIntent:    a.endUpdateIntent,
		setRunning:   a.SetOTARunning,
		install:      a.InstallSTROnBox,
		probe:        a.BoxAgentVersion,
		ensureEngine: a.ensureSpotifyEngine,
		sleep:        time.Sleep,
		now:          time.Now,
		appVersion:   appVersion,
		appSha:       embeddedAgentSha256(),
	}
}

// installSpeaker for this app, with the production clock. Every phase also
// goes to the window on install:phase.
func (a *App) installSpeaker(host string, port int, model, deviceID, name string, onPhase func(installPhase)) (InstallSpeakerOutcome, error) {
	return installSpeaker(a.installSpeakerSeams(), installVerifyProduction, host, port, model, deviceID, name, a.installPhaseSink(onPhase))
}

// installPhaseSink sends a phase to the window and to the caller's callback.
func (a *App) installPhaseSink(onPhase func(installPhase)) func(installPhase) {
	return func(p installPhase) {
		a.emitInstallPhase(p)
		if onPhase != nil {
			onPhase(p)
		}
	}
}

// emitInstallPhase sends one install phase to the window, only once the Wails
// runtime is live (strctl and the tests have none; see emitUpdatePhase).
func (a *App) emitInstallPhase(p installPhase) {
	if a == nil || a.ctx == nil {
		return
	}
	wailsrt.EventsEmit(a.appCtx(), installPhaseEvent, p)
}

// InstallSpeaker installs STR on one speaker for the window's install button:
// writes the target down before anything is copied (so an install cut short by
// a closed window is still known about), reports the app busy so the window
// asks before closing, runs the install, and holds the run open until the
// speaker answers on the new agent with the Spotify engine where it fits. The
// phases go out on install:phase; the window only renders them and the
// outcome. port is the agent port when known, 0 lets the verify find it.
//
// A thrown install error (the write guard's busy refusal among them) comes
// back as the error, so the window's failure screen stays what it was.
func (a *App) InstallSpeaker(host string, port int, model, deviceID, name string) (InstallSpeakerOutcome, error) {
	return a.installSpeaker(host, port, model, deviceID, name, nil)
}

// VerifySpeakerInstall is the verify half alone, for the window's late path:
// the install had returned "speaker not back", the speaker answered after
// all, and the install is to be finished. Phases go out on install:phase.
func (a *App) VerifySpeakerInstall(host string, port int, name string) InstallSpeakerOutcome {
	return verifySpeakerInstall(a.installSpeakerSeams(), installVerifyProduction, host, port, name, a.installPhaseSink(nil))
}
