package main

import (
	"strconv"
	"strings"
	"time"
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
// The window's own JavaScript (install.js, update/all.js) still runs its copy
// for its screens; the decisions below mirror utils.js splitUpdateTargets,
// main.js boxNeedsUpdate and agentsettle.js verifyInstalledLoop line for line,
// and fleetops_test.go pins the same tables as their vitest files.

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

// splitUpdateTargets is utils.js splitUpdateTargets: a speaker that is behind
// gets the full update; a current one is kept when its Spotify engine is
// missing, as an engine-only target. Order is preserved, update targets first.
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
// "update all" run at all, with the reason when not (update/all.js: STR
// speakers that answer and are not mid-update).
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
}

// SkippedSpeaker is a speaker a plan leaves out, and why.
type SkippedSpeaker struct {
	Box    BoxInfo `json:"box"`
	Reason string  `json:"reason"`
}

// planUpdateAll is update/all.js's pre-flight: one version read per current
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
}

// installPhase is one step of an install, for headless callers.
type installPhase struct {
	Host   string `json:"host"`
	Phase  string `json:"phase"` // installing, verifying, engine, done, failed, waiting
	Detail string `json:"detail,omitempty"`
}

// installSpeakerIO are installSpeaker's I/O, so the decisions run in tests.
type installSpeakerIO struct {
	recordIntent func(host string, port int, targetVersion, deviceID, name string, wantEngine bool)
	setRunning   func(bool)
	install      func(host, model string) (InstallResult, error)
	probe        func(host string, port int) (map[string]string, error)
	ensureEngine func(host string, port int) (engineResult, error)
	sleep        func(time.Duration)
	now          func() time.Time
	appVersion   string
	appSha       string
}

// installVerifyPolicy is verifyInstalledLoop's clock (agentsettle.js).
type installVerifyPolicy struct {
	window, liveWindow, hard time.Duration
	poll                     func(attempt int) time.Duration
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
}

// installAgentOnTarget is agentsettle.js installAgentOnTarget: a first install
// has no previous version, so the binary hash decides when both sides know it,
// and otherwise any reported version means the agent is up.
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
	emit("verifying", "")
	v := verifyInstalled(s, policy, host, port, emit)
	out.Installed = v.ok
	out.Version = v.version
	out.EngineMissing = v.engineMissing
	out.EngineReason = v.engineReason
	if v.ok {
		emit("done", "")
	} else {
		emit("failed", v.reason)
	}
	return out, nil
}

type verifyResult struct {
	ok            bool
	version       map[string]string
	engineMissing bool
	engineReason  string
	reason        string
}

// verifyInstalled is agentsettle.js verifyInstalledLoop: both halves (agent on
// target, engine present), the window extended each time the speaker proves it
// is alive, a space refusal asked once more after a pause, and a speaker that
// answers on the new agent counted as installed even when Spotify did not fit.
func verifyInstalled(s installSpeakerIO, p installVerifyPolicy, host string, port int, emit func(phase, detail string)) verifyResult {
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
				// Let the fresh agent settle, then ask once more.
				s.sleep(30 * time.Second)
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

// installSpeakerIO for this app.
func (a *App) installSpeakerSeams() installSpeakerIO {
	return installSpeakerIO{
		recordIntent: a.RecordUpdateIntent,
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

// installSpeaker for this app, with the production clock.
func (a *App) installSpeaker(host string, port int, model, deviceID, name string, onPhase func(installPhase)) (InstallSpeakerOutcome, error) {
	return installSpeaker(a.installSpeakerSeams(), installVerifyProduction, host, port, model, deviceID, name, onPhase)
}
