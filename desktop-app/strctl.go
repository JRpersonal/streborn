package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"streborn-app/bosefw"
)

// strctl is the command-line twin of the desktop app's install, update and
// firmware buttons, for AI agents and scripts (docs/AUTOMATION.md, AGENTS.md).
// It is this package built with -tags strctl (strctl_main.go), so every write
// goes through the same Go functions the window's buttons use.
//
// Rules it keeps (Jens, 2026-12-20, Q1-Q22):
//   - Every write command only shows its plan unless --yes is given.
//   - Firmware needs --yes AND --firmware, runs one speaker at a time and stops
//     at the first failure.
//   - Only speakers in this computer's own networks, never further.
//   - No Wi-Fi setup, no SSH, no raw speaker admin endpoints, no telemetry.
//   - A step only a person can do ends that speaker with the exact sentence to
//     pass on (needsPerson + say), and the run goes on with the next one.

// Exit codes, a contract for scripts and agents (docs/AUTOMATION.md).
const (
	exitOK          = 0 // everything planned or done
	exitOther       = 1 // a failure that is none of the below
	exitUsage       = 2 // wrong command or flags
	exitPartial     = 3 // some speakers done, others not
	exitBusy        = 4 // a speaker is being written by the app or another strctl
	exitNeedsPerson = 5 // a person has to do something (see "say")
	exitRefused     = 6 // nothing allowed: every selected speaker excluded, or the plan refused
)

// strctlOps is everything strctl does to speakers, as seams for the tests.
type strctlOps interface {
	discover(timeout time.Duration) ([]BoxInfo, error)
	agentVersion(host string, port int) (map[string]string, error)
	firmwareInfo(host string) (FirmwareInfo, error)
	firmwareLadder(host string) bosefw.LadderPlan
	installGate(host string) StickFirmwareGate
	install(host string, port int, model, deviceID, name string, onPhase func(installPhase)) (InstallSpeakerOutcome, error)
	planUpdate(boxes []BoxInfo, appSha string) UpdateAllPlan
	update(plan UpdateAllPlan, onPhase func(updatePhase)) (FleetOutcome, error)
	flashStep(host, stepID string) (FirmwareFlashResult, error)
	flashBose(host string) (FirmwareFlashResult, error)
	exportDiag(path string, hosts []string) (LogExportResult, error)
}

// appOps is strctlOps on a real App.
type appOps struct{ a *App }

func (o appOps) discover(timeout time.Duration) ([]BoxInfo, error) {
	return o.a.DiscoverBoxes(int(timeout / time.Second))
}
func (o appOps) agentVersion(host string, port int) (map[string]string, error) {
	return o.a.BoxAgentVersion(host, port)
}
func (o appOps) firmwareInfo(host string) (FirmwareInfo, error) { return o.a.GetBoxFirmware(host) }
func (o appOps) firmwareLadder(host string) bosefw.LadderPlan   { return o.a.GetFirmwareLadder(host) }
func (o appOps) installGate(host string) StickFirmwareGate      { return o.a.InstallFirmwareGate(host) }
func (o appOps) install(host string, port int, model, deviceID, name string, onPhase func(installPhase)) (InstallSpeakerOutcome, error) {
	o.a.progressSink = unplugRequests(host, onPhase)
	defer func() { o.a.progressSink = nil }()
	return o.a.installSpeaker(host, port, model, deviceID, name, onPhase)
}

// unplugRequests passes on the moment an install starts asking for the
// speaker's power to be cut, once per request: the install's progress repeats
// it every few seconds.
func unplugRequests(host string, onPhase func(installPhase)) func(InstallProgress) {
	asking := false
	return func(p InstallProgress) {
		if p.Unplug && !asking {
			onPhase(installPhase{Host: host, Phase: "installing", Unplug: true})
		}
		asking = p.Unplug
	}
}
func (o appOps) planUpdate(boxes []BoxInfo, appSha string) UpdateAllPlan {
	return planUpdateAll(boxes, appVersion, appBuild, appSha, o.a.BoxAgentVersion, o.a.BoxStoragePreflight)
}
func (o appOps) update(plan UpdateAllPlan, onPhase func(updatePhase)) (FleetOutcome, error) {
	return o.a.updateAll(plan, onPhase)
}
func (o appOps) flashStep(host, stepID string) (FirmwareFlashResult, error) {
	return o.a.FlashFirmwareStep(host, stepID)
}
func (o appOps) flashBose(host string) (FirmwareFlashResult, error) {
	return o.a.FlashBoseFirmware(host, false)
}
func (o appOps) exportDiag(path string, hosts []string) (LogExportResult, error) {
	return o.a.ExportDiagnosticLogs(LogExportRequest{SavePath: path, BoxHosts: hosts, Anonymize: true})
}

// cliOptions are the global flags.
type cliOptions struct {
	json       bool
	only       []string
	yes        bool
	firmware   bool
	timeout    time.Duration
	agentFile  string
	engineFile string
	diagOut    string
	verbose    bool
	// planID, when set, refuses to carry out a plan that is not exactly
	// this one (the speakers or their state changed since it was shown).
	planID string
	// printPlanID prints the plan for a person on stderr and only its id on
	// stdout (nothing when there is nothing to carry out), so any shell can
	// capture the id for --plan-id without a JSON parser.
	printPlanID bool
}

type multiFlag []string

func (m *multiFlag) String() string     { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error { *m = append(*m, v); return nil }

// strctlEnv is what one strctl run talks to.
type strctlEnv struct {
	out, errOut io.Writer
	isTTY       bool
	// collected: errOut is read only after the command has ended (strctl mcp),
	// so a request to act now must not go there.
	collected bool
	ops       strctlOps
	// inNetwork reports whether host is in one of this computer's networks.
	inNetwork func(host string) bool
	// loadRelease fetches and verifies the release files and hands them to
	// agentbin; it returns the agent hash.
	loadRelease func(ctx context.Context, opt cliOptions) (string, error)
	// releaseSha answers the agent hash of this release without downloading
	// the binaries (the signed index), for plans.
	releaseSha func(ctx context.Context) string
	now        func() time.Time
}

// Speaker is one speaker as strctl reports it.
type Speaker struct {
	Host     string `json:"host"`
	Name     string `json:"name"`
	Model    string `json:"model,omitempty"`
	DeviceID string `json:"deviceID,omitempty"`
	// STR is true when the speaker runs STR, false for a stock Bose speaker.
	STR bool `json:"str"`
	// Version is STR's version on the speaker, empty for a stock speaker.
	Version string `json:"version,omitempty"`
	Offline bool   `json:"offline,omitempty"`
}

func speakerOf(b BoxInfo) Speaker {
	name := b.FriendlyName
	if name == "" {
		name = b.Name
	}
	if name == "" {
		name = b.Host
	}
	return Speaker{Host: b.Host, Name: name, Model: b.Model, DeviceID: b.DeviceID,
		STR: b.Kind != "stock", Version: b.Version, Offline: b.Offline}
}

// Excluded is a speaker a command leaves out, and why.
type Excluded struct {
	Speaker
	Reason string `json:"reason"`
}

// PlanTarget is one speaker in a plan and what would happen to it.
type PlanTarget struct {
	Speaker
	// Do is install, update, engine (only the Spotify engine is put back) or
	// firmware.
	Do string `json:"do"`
	// Firmware is the speaker's Bose firmware, for install and firmware plans.
	Firmware string `json:"firmware,omitempty"`
	// Steps are the firmware files, oldest first, for a firmware plan.
	Steps []string `json:"steps,omitempty"`
	// Note is extra information that does not stop the plan.
	Note string `json:"note,omitempty"`
}

// Plan is what a write command would do. PlanID names exactly this set of
// targets and actions (the MCP server's plan token builds on it).
type Plan struct {
	Action   string       `json:"action"`
	Version  string       `json:"version"`
	PlanID   string       `json:"planId"`
	Targets  []PlanTarget `json:"targets"`
	Current  []Speaker    `json:"current,omitempty"`
	Excluded []Excluded   `json:"excluded"`
	// NeedsPerson lists speakers a person must handle before strctl can.
	NeedsPerson []PersonStep `json:"needsPerson,omitempty"`
	Applied     bool         `json:"applied"`
	Hint        string       `json:"hint,omitempty"`
}

// PersonStep is a step only a person can do, with the sentence to pass on.
type PersonStep struct {
	Speaker
	NeedsPerson bool   `json:"needsPerson"`
	Say         string `json:"say"`
}

// Result is one speaker's end after a write.
type Result struct {
	Speaker
	Do string `json:"do"`
	// Status is done, failed, busy, needsPerson or waiting.
	Status      string `json:"status"`
	Detail      string `json:"detail,omitempty"`
	NeedsPerson bool   `json:"needsPerson,omitempty"`
	Say         string `json:"say,omitempty"`
	// Spotify is present, missing or unknown after the run.
	Spotify string `json:"spotify,omitempty"`
	After   string `json:"after,omitempty"`
}

// RunReport is the answer of a write command with --yes.
type RunReport struct {
	Action   string   `json:"action"`
	Version  string   `json:"version"`
	PlanID   string   `json:"planId"`
	Applied  bool     `json:"applied"`
	Results  []Result `json:"results"`
	ExitCode int      `json:"exitCode"`
}

// planID hashes the action, the version and the sorted target actions.
func planID(action, version string, targets []PlanTarget) string {
	parts := []string{action, version}
	for _, t := range targets {
		parts = append(parts, t.Host+"="+t.Do+":"+strings.Join(t.Steps, ","))
	}
	sort.Strings(parts[2:])
	sum := sha256.Sum256([]byte(strings.Join(parts, "\n")))
	return hex.EncodeToString(sum[:8])
}

const strctlUsage = `strctl - install and update ST Reborn (STR) on SoundTouch speakers

Usage: strctl <command> [flags]

Commands:
  discover              list the SoundTouch speakers in this computer's network
  status                discover plus what each speaker runs
  plan <install|update|firmware>
                        show what a command would do, change nothing
  install               install STR on stock speakers (plan unless --yes)
  update                update STR on every speaker that needs it (plan unless --yes)
  firmware              update the Bose firmware (plan unless --yes --firmware)
  diag                  save a diagnostic file (like "Save diagnostic logs")
  version               this strctl's version
  mcp                   run as an MCP server over stdio (for AI agents)

Flags:
  --json                JSON output (default when stdout is not a terminal)
  --only <name|ip>      act on this speaker only (repeatable)
  --yes                 carry the plan out
  --firmware            confirm a firmware update (with --yes)
  --timeout <dur>       discovery time, default 8s
  --out <file>          where diag writes the file
  --plan-id <id>        with --yes: refuse unless the plan is still this one
  --print-plan-id       with a plan: the plan on stderr, only its id on stdout
                        (empty when there is nothing to do), for id=$(...)
  --agent-file <path>   developer builds only: the agent to install
  --engine-file <path>  developer builds only: the Spotify engine to install
  -v                    log to stderr as well

Exit codes: 0 ok, 1 other error, 2 usage, 3 partial, 4 busy, 5 needs a person,
6 refused or nothing allowed.
`

// runStrctl parses args and runs one command, answering the exit code.
func runStrctl(args []string, env strctlEnv) int {
	if len(args) == 0 {
		fmt.Fprint(env.errOut, strctlUsage)
		return exitUsage
	}
	cmd := args[0]
	rest := args[1:]
	sub := ""
	if cmd == "plan" {
		if len(rest) == 0 || strings.HasPrefix(rest[0], "-") {
			fmt.Fprintln(env.errOut, "strctl plan: say what to plan: install, update or firmware")
			return exitUsage
		}
		sub, rest = rest[0], rest[1:]
	}
	fs := flag.NewFlagSet("strctl "+cmd, flag.ContinueOnError)
	fs.SetOutput(env.errOut)
	var opt cliOptions
	var only multiFlag
	jsonFlag := fs.Bool("json", !env.isTTY, "JSON output")
	fs.Var(&only, "only", "act on this speaker only (repeatable)")
	fs.BoolVar(&opt.yes, "yes", false, "carry the plan out")
	fs.BoolVar(&opt.firmware, "firmware", false, "confirm a firmware update")
	fs.DurationVar(&opt.timeout, "timeout", 8*time.Second, "discovery time")
	fs.StringVar(&opt.agentFile, "agent-file", "", "developer builds: agent to install")
	fs.StringVar(&opt.engineFile, "engine-file", "", "developer builds: engine to install")
	fs.StringVar(&opt.diagOut, "out", "", "diag output file")
	fs.BoolVar(&opt.verbose, "v", false, "log to stderr")
	fs.StringVar(&opt.planID, "plan-id", "", "refuse unless the plan is still this one")
	fs.BoolVar(&opt.printPlanID, "print-plan-id", false, "plan on stderr, only its id on stdout")
	if err := fs.Parse(rest); err != nil {
		return exitUsage
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(env.errOut, "strctl %s: unexpected argument %q\n", cmd, fs.Arg(0))
		return exitUsage
	}
	opt.json = *jsonFlag
	opt.only = only
	if opt.timeout < 2*time.Second {
		opt.timeout = 2 * time.Second
	}
	if opt.printPlanID && (opt.yes || (cmd != "plan" && cmd != "install" && cmd != "update" && cmd != "firmware")) {
		fmt.Fprintln(env.errOut, "strctl: --print-plan-id goes with a plan (strctl plan install|update|firmware), not with --yes")
		return exitUsage
	}
	switch cmd {
	case "version":
		return writeOut(env, opt, map[string]string{"version": appVersion, "build": appBuild},
			fmt.Sprintf("strctl %s (build %s)", appVersion, appBuild))
	case "discover":
		return cmdDiscover(env, opt, false)
	case "status":
		return cmdDiscover(env, opt, true)
	case "plan":
		switch sub {
		case "install", "update", "firmware":
			opt.yes = false
			return cmdWrite(env, opt, sub)
		}
		fmt.Fprintf(env.errOut, "strctl plan: unknown plan %q (install, update or firmware)\n", sub)
		return exitUsage
	case "install", "update":
		return cmdWrite(env, opt, cmd)
	case "firmware":
		if opt.yes && !opt.firmware {
			fmt.Fprintln(env.errOut, "strctl firmware: a firmware update needs --yes AND --firmware. Show the plan to the speaker's owner first; never unplug a speaker while it updates.")
			return exitRefused
		}
		return cmdWrite(env, opt, "firmware")
	case "diag":
		return cmdDiag(env, opt)
	case "help", "-h", "--help":
		fmt.Fprint(env.out, strctlUsage)
		return exitOK
	}
	fmt.Fprintf(env.errOut, "strctl: unknown command %q\n\n%s", cmd, strctlUsage)
	return exitUsage
}

// writeOut prints v as JSON or the human line.
func writeOut(env strctlEnv, opt cliOptions, v any, human string) int {
	if opt.json {
		enc := json.NewEncoder(env.out)
		enc.SetIndent("", "  ")
		if err := enc.Encode(v); err != nil {
			return exitOther
		}
		return exitOK
	}
	fmt.Fprintln(env.out, human)
	return exitOK
}

// selected discovers and splits the speakers into the ones this run may
// touch and the ones it leaves out (other network, not matched by --only).
func selected(env strctlEnv, opt cliOptions) (in []BoxInfo, out []Excluded, err error) {
	boxes, err := env.ops.discover(opt.timeout)
	if err != nil {
		return nil, nil, err
	}
	sort.SliceStable(boxes, func(i, j int) bool { return boxes[i].Host < boxes[j].Host })
	for _, b := range boxes {
		if !matchesOnly(b, opt.only) {
			continue
		}
		if env.inNetwork != nil && !env.inNetwork(b.Host) {
			out = append(out, Excluded{Speaker: speakerOf(b), Reason: "not in this computer's network"})
			continue
		}
		in = append(in, b)
	}
	return in, out, nil
}

// matchesOnly reports whether b is selected by --only (all when empty).
func matchesOnly(b BoxInfo, only []string) bool {
	if len(only) == 0 {
		return true
	}
	for _, o := range only {
		o = strings.TrimSpace(o)
		if o == "" {
			continue
		}
		if strings.EqualFold(o, b.Host) || strings.EqualFold(o, b.FriendlyName) ||
			strings.EqualFold(o, b.Name) || strings.EqualFold(o, b.DeviceID) {
			return true
		}
	}
	return false
}

// SpeakerStatus is one row of strctl status.
type SpeakerStatus struct {
	Speaker
	Firmware   string `json:"firmware,omitempty"`
	Spotify    string `json:"spotify,omitempty"`
	Health     string `json:"health,omitempty"`
	NandFreeMB int64  `json:"nandFreeMB,omitempty"`
	Reachable  bool   `json:"reachable"`
}

func cmdDiscover(env strctlEnv, opt cliOptions, deep bool) int {
	in, ex, err := selected(env, opt)
	if err != nil {
		fmt.Fprintln(env.errOut, "strctl: discovery failed:", err)
		return exitOther
	}
	if !deep {
		var list []Speaker
		var lines []string
		for _, b := range in {
			s := speakerOf(b)
			list = append(list, s)
			lines = append(lines, humanSpeaker(s))
		}
		res := struct {
			Speakers []Speaker  `json:"speakers"`
			Excluded []Excluded `json:"excluded"`
		}{Speakers: nonNil(list), Excluded: nonNilEx(ex)}
		return writeOut(env, opt, res, joinOr(lines, "no SoundTouch speakers found"))
	}
	var rows []SpeakerStatus
	var lines []string
	for _, b := range in {
		st := SpeakerStatus{Speaker: speakerOf(b)}
		if b.Kind == "stock" {
			if fi, err := env.ops.firmwareInfo(b.Host); err == nil && fi.Reachable {
				st.Reachable = true
				st.Firmware = fi.Short
			}
		} else if v, err := env.ops.agentVersion(b.Host, b.Port); err == nil {
			st.Reachable = true
			st.Version = v["version"]
			st.Spotify = v["goLibrespot"]
			st.Health = v["boxHealth"]
			if n, ok := parseUptime(v["nandFreeBytes"]); ok {
				st.NandFreeMB = int64(n) / (1 << 20)
			}
		}
		rows = append(rows, st)
		line := humanSpeaker(st.Speaker)
		if st.Firmware != "" {
			line += " firmware " + st.Firmware
		}
		if st.Spotify != "" {
			line += " spotify " + st.Spotify
		}
		if !st.Reachable {
			line += " (not answering)"
		}
		lines = append(lines, line)
	}
	if rows == nil {
		rows = []SpeakerStatus{}
	}
	res := struct {
		Speakers []SpeakerStatus `json:"speakers"`
		Excluded []Excluded      `json:"excluded"`
	}{Speakers: rows, Excluded: nonNilEx(ex)}
	return writeOut(env, opt, res, joinOr(lines, "no SoundTouch speakers found"))
}

func humanSpeaker(s Speaker) string {
	kind := "stock"
	if s.STR {
		kind = "STR " + s.Version
	}
	return fmt.Sprintf("%-15s  %-20s  %-18s  %s", s.Host, s.Name, s.Model, kind)
}

func joinOr(lines []string, empty string) string {
	if len(lines) == 0 {
		return empty
	}
	return strings.Join(lines, "\n")
}

func nonNil(s []Speaker) []Speaker {
	if s == nil {
		return []Speaker{}
	}
	return s
}

func nonNilEx(s []Excluded) []Excluded {
	if s == nil {
		return []Excluded{}
	}
	return s
}

// buildPlan works out what action would do, without writing anything.
func buildPlan(env strctlEnv, opt cliOptions, action, appSha string) (Plan, error) {
	in, ex, err := selected(env, opt)
	if err != nil {
		return Plan{}, err
	}
	p := Plan{Action: action, Version: appVersion, Excluded: ex}
	switch action {
	case "install":
		for _, b := range in {
			s := speakerOf(b)
			switch {
			case b.Kind != "stock":
				p.Current = append(p.Current, s)
				continue
			case b.Offline:
				p.Excluded = append(p.Excluded, Excluded{Speaker: s, Reason: "not answering"})
				continue
			}
			gate := env.ops.installGate(b.Host)
			if gate.Blocked {
				p.NeedsPerson = append(p.NeedsPerson, PersonStep{Speaker: s, NeedsPerson: true,
					Say: fmt.Sprintf("%s has Bose firmware %s, too old to install STR over the network. Run \"strctl plan firmware --only %s\" to update it first, or follow %s.",
						s.Name, gate.Firmware, s.Host, firmwareGuideURL)})
				continue
			}
			p.Targets = append(p.Targets, PlanTarget{Speaker: s, Do: "install", Firmware: gate.Firmware})
		}
	case "update":
		up := env.ops.planUpdate(in, appSha)
		for _, b := range up.Updates {
			t := PlanTarget{Speaker: speakerOf(b), Do: "update"}
			for _, h := range up.TightStorage {
				if h == b.Host {
					t.Note = "storage is tight: the Spotify engine is put back after the update"
				}
			}
			p.Targets = append(p.Targets, t)
		}
		for _, b := range up.Engines {
			p.Targets = append(p.Targets, PlanTarget{Speaker: speakerOf(b), Do: "engine",
				Note: "already current; only the Spotify engine is missing and gets put back"})
		}
		for _, b := range up.Current {
			p.Current = append(p.Current, speakerOf(b))
		}
		for _, sk := range up.Skipped {
			p.Excluded = append(p.Excluded, Excluded{Speaker: speakerOf(sk.Box), Reason: sk.Reason})
		}
	case "firmware":
		for _, b := range in {
			s := speakerOf(b)
			if b.Offline {
				p.Excluded = append(p.Excluded, Excluded{Speaker: s, Reason: "not answering"})
				continue
			}
			target, person, current := firmwarePlanFor(env.ops.firmwareLadder(b.Host), s)
			switch {
			case current:
				p.Current = append(p.Current, s)
			case person != nil:
				p.NeedsPerson = append(p.NeedsPerson, *person)
			default:
				p.Targets = append(p.Targets, *target)
			}
		}
	}
	p.PlanID = planID(action, appVersion, p.Targets)
	if p.Excluded == nil {
		p.Excluded = []Excluded{}
	}
	if p.Targets == nil {
		p.Targets = []PlanTarget{}
	}
	return p, nil
}

// untestedFirmwareModels are the models FIRMWARE-UPDATE.md lists as untested
// for a network update: strctl leaves them to a person.
var untestedFirmwareModels = []string{"sa-5", "soundtouch 300", "wireless link", "wirelesslink"}

// firmwarePlanFor decides one speaker's firmware plan: only network steps that
// were seen working (or Bose's last file from 15.x on) are done by strctl; a
// USB step, an unverified step or an untested model goes to a person.
func firmwarePlanFor(lp bosefw.LadderPlan, s Speaker) (target *PlanTarget, person *PersonStep, current bool) {
	say := func(msg string) *PersonStep {
		return &PersonStep{Speaker: s, NeedsPerson: true, Say: msg + " Follow " + firmwareGuideURL + "."}
	}
	model := strings.ToLower(s.Model + " " + lp.Model)
	for _, m := range untestedFirmwareModels {
		if strings.Contains(model, m) {
			return nil, say(fmt.Sprintf("A firmware update of %s (%s) over the network is untested, so strctl does not do it.", s.Name, strings.TrimSpace(lp.Model+" "+s.Model))), false
		}
	}
	switch lp.Status {
	case bosefw.StatusUpToDate:
		return nil, nil, true
	case bosefw.StatusLadder, bosefw.StatusFinal:
	default:
		return nil, say(fmt.Sprintf("strctl cannot work out a firmware path for %s (%s).", s.Name, lp.Status)), false
	}
	if len(lp.Steps) == 0 {
		return nil, nil, true
	}
	t := &PlanTarget{Speaker: s, Do: "firmware", Firmware: lp.Current}
	for _, st := range lp.Steps {
		ok := st.NetworkVerified || (st.Source == bosefw.SourceBose && st.NetworkOK && bosefw.DirectJumpOK(lp.Current))
		if !ok {
			return nil, say(fmt.Sprintf("%s needs the firmware step %s, which has not been seen working over the network; it is done with a USB stick.", s.Name, st.Version)), false
		}
		t.Steps = append(t.Steps, st.ID)
	}
	return t, nil, false
}

// cmdWrite runs install, update or firmware: the plan, and with --yes the run.
func cmdWrite(env strctlEnv, opt cliOptions, action string) int {
	ctx := context.Background()
	appSha := ""
	if opt.yes {
		// The software goes in before anything reads the embedded agent hash.
		if action != "firmware" {
			sha, err := env.loadRelease(ctx, opt)
			if err != nil {
				fmt.Fprintln(env.errOut, "strctl: the STR release files could not be loaded:", err)
				return exitOther
			}
			appSha = sha
		}
	} else if action == "update" && env.releaseSha != nil {
		appSha = env.releaseSha(ctx)
	}
	p, err := buildPlan(env, opt, action, appSha)
	if err != nil {
		fmt.Fprintln(env.errOut, "strctl: discovery failed:", err)
		return exitOther
	}
	if !opt.yes {
		switch action {
		case "firmware":
			p.Hint = "Show this plan to the speakers' owner. To carry it out: strctl firmware --yes --firmware --plan-id " + p.PlanID + ". Never unplug a speaker while its firmware updates."
		default:
			p.Hint = "Show this plan to the speakers' owner. To carry it out: strctl " + action + " --yes --plan-id " + p.PlanID
		}
		code := exitOK
		if len(p.Targets) == 0 && len(p.Current) == 0 {
			code = exitRefused
			if len(p.NeedsPerson) > 0 {
				code = exitNeedsPerson
			}
		}
		if opt.printPlanID {
			fmt.Fprintln(env.errOut, humanPlan(p))
			if len(p.Targets) > 0 {
				fmt.Fprintln(env.out, p.PlanID)
			}
			return code
		}
		writeOut(env, opt, p, humanPlan(p))
		return code
	}
	if opt.planID != "" && opt.planID != p.PlanID {
		fmt.Fprintf(env.errOut, "strctl: the plan changed since %s was shown (now %s): the speakers or their state are different. Make a new plan and show it again.\n", opt.planID, p.PlanID)
		p.Hint = "The plan changed since it was shown; nothing was done. Show this new plan before carrying it out."
		writeOut(env, opt, p, humanPlan(p))
		return exitRefused
	}
	rep := RunReport{Action: action, Version: appVersion, PlanID: p.PlanID, Applied: true}
	for _, np := range p.NeedsPerson {
		rep.Results = append(rep.Results, Result{Speaker: np.Speaker, Do: action, Status: "needsPerson", NeedsPerson: true, Say: np.Say})
	}
	switch action {
	case "install":
		for _, t := range p.Targets {
			rep.Results = append(rep.Results, runInstall(env, opt, t))
		}
	case "update":
		rep.Results = append(rep.Results, runUpdate(env, opt, p)...)
	case "firmware":
		for _, t := range p.Targets {
			r := runFirmware(env, opt, t)
			rep.Results = append(rep.Results, r)
			if r.Status != "done" {
				break // one speaker at a time, stop at the first failure
			}
		}
	}
	rep.ExitCode = exitCodeFor(rep.Results, len(p.Targets)+len(p.NeedsPerson))
	writeOut(env, opt, rep, humanReport(rep))
	return rep.ExitCode
}

// exitCodeFor folds the results into the documented exit code.
func exitCodeFor(rs []Result, planned int) int {
	if planned == 0 {
		return exitRefused
	}
	ok, busy, person, failed := 0, 0, 0, 0
	for _, r := range rs {
		switch r.Status {
		case "done":
			ok++
		case "busy":
			busy++
		case "needsPerson", "waiting":
			person++
		default:
			failed++
		}
	}
	switch {
	case ok == len(rs):
		return exitOK
	case ok > 0:
		return exitPartial
	case failed > 0:
		return exitOther
	case busy > 0:
		return exitBusy
	case person > 0:
		return exitNeedsPerson
	}
	return exitOther
}

func progress(env strctlEnv, opt cliOptions, format string, args ...any) {
	if opt.json {
		return
	}
	fmt.Fprintf(env.errOut, format+"\n", args...)
}

// isBusy reports a refusal by the speaker write guard (boxbusy.go).
func isBusy(err error) bool { return err != nil && strings.Contains(err.Error(), errBoxBusyToken) }

func runInstall(env strctlEnv, opt cliOptions, t PlanTarget) Result {
	r := Result{Speaker: t.Speaker, Do: "install"}
	progress(env, opt, "%s: installing STR", t.Name)
	out, err := env.ops.install(t.Host, 0, t.Model, t.DeviceID, t.Name, func(p installPhase) {
		if p.Attempt > 0 {
			return // one verify pass, for the window's live line
		}
		if p.Unplug {
			if !env.collected {
				// With --json too: the install waits for this.
				fmt.Fprintln(env.errOut, unplugNow(t))
			}
			return
		}
		progress(env, opt, "%s: %s %s", t.Name, p.Phase, p.Detail)
	})
	switch {
	case isBusy(err):
		r.Status, r.Detail = "busy", err.Error()
	case err != nil:
		r.Status, r.Detail = "failed", err.Error()
	case out.Installed:
		r.Status = "done"
		r.Spotify = "present"
		if out.EngineMissing {
			r.Spotify = "missing"
			r.Detail = "installed without Spotify: " + out.EngineReason
		}
		if out.Version != nil {
			r.After = out.Version["version"]
		}
	case out.Waiting:
		r.Status = "waiting"
		r.NeedsPerson = true
		r.Say = fmt.Sprintf("STR was installed on %s, but the speaker has not come back yet. Leave it switched on for five minutes, then run \"strctl status --only %s\".", t.Name, t.Host)
	default:
		r.Status = "failed"
		r.Detail = strings.TrimSpace(out.Result.Code + ": " + out.Result.Message)
		if say := installPersonStep(out.Result.Code, t); say != "" {
			r.Status, r.NeedsPerson, r.Say = "needsPerson", true, say
		}
	}
	return r
}

// unplugNow asks for the power cut a running install waits for, in the words of
// the app's setup.unplugForRestart.
func unplugNow(t PlanTarget) string {
	how := "Unplug it for about 10 seconds, then plug it back in."
	if strings.Contains(strings.ToLower(t.Model), "portable") {
		how = "Put it on its charger and hold AUX for about 10 seconds until it restarts."
	}
	return fmt.Sprintf("%s: the speaker is not responding to the restart. %s Leave strctl running, the install then goes on.", t.Name, how)
}

// installPersonStep is the sentence for an install code a person has to act
// on, empty when the code is not one of them.
func installPersonStep(code string, t PlanTarget) string {
	switch code {
	case "firmware-too-old":
		return fmt.Sprintf("%s needs a newer Bose firmware before STR can be installed. Run \"strctl plan firmware --only %s\" or follow %s.", t.Name, t.Host, firmwareGuideURL)
	case "control-unresponsive", "install-window-closed", "not-back-after-restart", "speaker-starting", "restarting-after-unlock", "speaker-did-not-restart":
		return fmt.Sprintf("Unplug %s for ten seconds, plug it back in, wait two minutes, then run \"strctl install --yes --only %s\" again.", t.Name, t.Host)
	case "speaker-not-set-up", speakerSetupWiFiCode:
		return fmt.Sprintf("%s is not set up on the home Wi-Fi yet. Set it up with the Bose SoundTouch app first, then run strctl again.", t.Name)
	case "already-installed":
		return ""
	}
	return ""
}

func runUpdate(env strctlEnv, opt cliOptions, p Plan) []Result {
	var plan UpdateAllPlan
	byHost := map[string]PlanTarget{}
	for _, t := range p.Targets {
		byHost[t.Host] = t
		b := BoxInfo{Host: t.Host, DeviceID: t.DeviceID, FriendlyName: t.Name, Model: t.Model, Kind: "str", Version: t.Version}
		if t.Do == "engine" {
			plan.Engines = append(plan.Engines, b)
		} else {
			plan.Updates = append(plan.Updates, b)
		}
	}
	if len(p.Targets) == 0 {
		return nil
	}
	progress(env, opt, "updating %d speaker(s); they restart and any music stops", len(p.Targets))
	fo, err := env.ops.update(plan, func(ph updatePhase) {
		progress(env, opt, "%s: %s", ph.Host, ph.Phase)
	})
	if err != nil && len(fo.Rows) == 0 {
		st := "failed"
		if isBusy(err) {
			st = "busy"
		}
		var out []Result
		for _, t := range p.Targets {
			out = append(out, Result{Speaker: t.Speaker, Do: t.Do, Status: st, Detail: err.Error()})
		}
		return out
	}
	var out []Result
	for _, row := range fo.Rows {
		t := byHost[row.Host]
		r := Result{Speaker: t.Speaker, Do: t.Do, Detail: row.Outcome}
		if r.Host == "" {
			r.Host, r.Name = row.Host, row.Name
		}
		if row.Version != nil {
			r.After = row.Version["version"]
			r.Spotify = row.Version["goLibrespot"]
		}
		switch row.Outcome {
		case "done":
			r.Status = "done"
		case "partial":
			r.Status = "done"
			r.Detail = "updated; the Spotify engine is missing: run strctl update again later"
		case "boxInSetup":
			r.Status, r.NeedsPerson = "needsPerson", true
			r.Say = fmt.Sprintf("%s is in its own setup mode after the update. Set it up again with the Bose SoundTouch app, then run \"strctl status --only %s\".", r.Name, r.Host)
		case "timeout", "agentGone":
			r.Status, r.NeedsPerson = "needsPerson", true
			r.Say = fmt.Sprintf("%s did not come back after the update. Unplug it for ten seconds, plug it back in, wait three minutes, then run \"strctl status --only %s\".", r.Name, r.Host)
		default:
			r.Status = "failed"
			if row.Err != "" {
				r.Detail = row.Err
			}
			if isBusy(errors.New(row.Err)) {
				r.Status = "busy"
			}
		}
		out = append(out, r)
	}
	return out
}

func runFirmware(env strctlEnv, opt cliOptions, t PlanTarget) Result {
	r := Result{Speaker: t.Speaker, Do: "firmware"}
	for i, step := range t.Steps {
		progress(env, opt, "%s: firmware step %d of %d (%s). Do not unplug the speaker.", t.Name, i+1, len(t.Steps), step)
		var res FirmwareFlashResult
		var err error
		if s, ok := bosefw.StepByID(step); ok && s.Source == bosefw.SourceBose && len(t.Steps) == 1 {
			res, err = env.ops.flashBose(t.Host)
		} else {
			res, err = env.ops.flashStep(t.Host, step)
		}
		if err != nil {
			r.Status, r.Detail = "failed", err.Error()
			if isBusy(err) {
				r.Status = "busy"
			} else {
				r.NeedsPerson = true
				r.Say = fmt.Sprintf("The firmware update of %s stopped at step %s. Leave the speaker switched on and plugged in for ten minutes, then run \"strctl status --only %s\". If it does not answer, follow %s.", t.Name, step, t.Host, firmwareGuideURL)
			}
			return r
		}
		r.After = res.After
	}
	r.Status = "done"
	return r
}

func cmdDiag(env strctlEnv, opt cliOptions) int {
	in, _, err := selected(env, opt)
	if err != nil {
		fmt.Fprintln(env.errOut, "strctl: discovery failed:", err)
		return exitOther
	}
	var hosts []string
	for _, b := range in {
		hosts = append(hosts, b.Host)
	}
	path := opt.diagOut
	if path == "" {
		path = diagnosticDefaultName(hosts, env.now().UTC())
	}
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	res, err := env.ops.exportDiag(path, hosts)
	if err != nil {
		fmt.Fprintln(env.errOut, "strctl: the diagnostic file could not be written:", err)
		return exitOther
	}
	return writeOut(env, opt, res, "diagnostic file: "+res.SavePath)
}

func humanPlan(p Plan) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Plan: %s (STR %s), nothing changed yet\n", p.Action, p.Version)
	for _, t := range p.Targets {
		line := fmt.Sprintf("  %-6s %s (%s, %s)", t.Do, t.Name, t.Host, t.Model)
		if len(t.Steps) > 0 {
			line += " steps: " + strings.Join(t.Steps, " -> ")
		}
		if t.Note != "" {
			line += " [" + t.Note + "]"
		}
		b.WriteString(line + "\n")
	}
	for _, c := range p.Current {
		fmt.Fprintf(&b, "  ok     %s (%s) needs nothing\n", c.Name, c.Host)
	}
	for _, e := range p.Excluded {
		fmt.Fprintf(&b, "  skip   %s (%s): %s\n", e.Name, e.Host, e.Reason)
	}
	for _, n := range p.NeedsPerson {
		fmt.Fprintf(&b, "  person %s: %s\n", n.Name, n.Say)
	}
	if len(p.Targets) == 0 {
		b.WriteString("Nothing to do.\n")
	} else {
		b.WriteString(p.Hint + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

func humanReport(r RunReport) string {
	var b strings.Builder
	for _, x := range r.Results {
		line := fmt.Sprintf("%-11s %s (%s) %s", x.Status, x.Name, x.Host, x.Detail)
		if x.Say != "" {
			line += "\n            -> " + x.Say
		}
		b.WriteString(strings.TrimRight(line, " ") + "\n")
	}
	if len(r.Results) == 0 {
		b.WriteString("Nothing to do.\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// localNetworks lists this computer's IPv4 networks (loopback and link-local
// left out), for the own-network rule.
func localNetworks() []*net.IPNet {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []*net.IPNet
	for _, in := range ifs {
		if in.Flags&net.FlagUp == 0 || in.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := in.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipnet, ok := a.(*net.IPNet)
			if !ok || ipnet.IP.To4() == nil || ipnet.IP.IsLinkLocalUnicast() {
				continue
			}
			out = append(out, ipnet)
		}
	}
	return out
}

// inNetworks reports whether host is inside one of nets.
func inNetworks(host string, nets []*net.IPNet) bool {
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	for _, n := range nets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// newCLIApp is an App for strctl: its own log file beside the app's
// (strctl.log), never rotating or taking over the app's log and stderr.
func newCLIApp(verbose bool) *App {
	level := slog.LevelInfo
	if os.Getenv("STR_DEBUG") != "" {
		level = slog.LevelDebug
	}
	w := io.Writer(io.Discard)
	var f *os.File
	if p := LogFilePath(); p != "" {
		if lf, err := os.OpenFile(filepath.Join(filepath.Dir(p), "strctl.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644); err == nil {
			f = lf
			w = lf
		}
	}
	if verbose {
		w = io.MultiWriter(w, safeWriter{os.Stderr})
	}
	return &App{
		logger:     slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: level})),
		logFile:    f,
		httpClient: &http.Client{Timeout: 6 * time.Second},
	}
}

// strctlRealEnv wires runStrctl to this computer.
func strctlRealEnv(stdout, stderr *os.File, verbose bool) strctlEnv {
	processLabel = "strctl"
	a := newCLIApp(verbose)
	nets := localNetworks()
	isTTY := false
	if fi, err := stdout.Stat(); err == nil {
		isTTY = fi.Mode()&os.ModeCharDevice != 0
	}
	return strctlEnv{
		out: stdout, errOut: stderr, isTTY: isTTY, ops: appOps{a: a},
		inNetwork: func(host string) bool { return inNetworks(host, nets) },
		loadRelease: func(ctx context.Context, opt cliOptions) (string, error) {
			var rf releaseFiles
			var err error
			switch {
			case opt.agentFile != "":
				rf, err = localReleaseFiles(opt.agentFile, opt.engineFile)
			case isReleaseVersion(appVersion):
				rf, err = fetchReleaseFiles(ctx, downloadClient(), appVersion)
			default:
				return "", fmt.Errorf("this strctl (%s) is a developer build with no release to download from; pass --agent-file (and --engine-file)", appVersion)
			}
			if err != nil {
				return "", err
			}
			agentbinLoad(rf.Agent, rf.Engine)
			return rf.AgentSHA, nil
		},
		releaseSha: func(ctx context.Context) string {
			if !isReleaseVersion(appVersion) {
				return ""
			}
			c, cancel := context.WithTimeout(ctx, 20*time.Second)
			defer cancel()
			idx, err := fetchSignedIndex(c, &http.Client{Timeout: 20 * time.Second}, appVersion)
			if err != nil {
				return ""
			}
			return idx.Files["streborn-armv7l"].SHA256
		},
		now: time.Now,
	}
}

// verboseFlag reports whether -v is among the args, before parsing, so the
// logger is set up with it.
func verboseFlag(args []string) bool {
	for _, a := range args {
		if a == "-v" || a == "--v" {
			return true
		}
	}
	return false
}

// agentbinLoad hands the release files to agentbin. strctl_main.go points it
// at agentbin.Load; the desktop app embeds its files and never calls it.
var agentbinLoad = func(arm, engine []byte) {}
