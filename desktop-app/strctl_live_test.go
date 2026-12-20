package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

// TestLiveStrctl drives strctl against real speakers, the way an AI agent
// would, without building the binary. Gated so CI never touches hardware:
//
//	STR_LIVE_STRCTL=1                       read-only: discover, status, every plan
//	STR_LIVE_STRCTL=1 STR_LIVE_STRCTL_ONLY=192.168.1.20 \
//	STR_LIVE_STRCTL_RUN=install|update     carry that plan out on that speaker
//	STR_LIVE_STRCTL_AGENT=<path> STR_LIVE_STRCTL_ENGINE=<path>
//	                                       the agent/engine to install (a dev
//	                                       build has no release to download)
//
// Firmware is never run from here: a firmware field test is done by hand with
// strctl itself (`strctl firmware --yes --firmware --only <ip>`).
func TestLiveStrctl(t *testing.T) {
	if os.Getenv("STR_LIVE_STRCTL") == "" {
		t.Skip("set STR_LIVE_STRCTL=1 to run against real speakers")
	}
	processLabel = "strctl"
	a := newCLIApp(true)
	nets := localNetworks()
	env := strctlEnv{
		ops:       appOps{a: a},
		inNetwork: func(host string) bool { return inNetworks(host, nets) },
		loadRelease: func(ctx context.Context, opt cliOptions) (string, error) {
			rf, err := localReleaseFiles(opt.agentFile, opt.engineFile)
			if err != nil {
				return "", err
			}
			agentbinLoad(rf.Agent, rf.Engine)
			return rf.AgentSHA, nil
		},
		now: time.Now,
	}
	runCmd := func(args ...string) (int, string) {
		var out, errOut bytes.Buffer
		e := env
		e.out, e.errOut = &out, &errOut
		code := runStrctl(args, e)
		t.Logf("strctl %s -> exit %d\n%s%s", strings.Join(args, " "), code, out.String(), errOut.String())
		return code, out.String()
	}
	for _, args := range [][]string{
		{"discover", "--json"},
		{"status", "--json"},
		{"plan", "install", "--json"},
		{"plan", "update", "--json"},
		{"plan", "firmware", "--json"},
	} {
		code, out := runCmd(args...)
		if code != exitOK && code != exitRefused && code != exitNeedsPerson {
			t.Errorf("%v: exit %d", args, code)
		}
		if !json.Valid([]byte(out)) {
			t.Errorf("%v: not JSON", args)
		}
	}
	what := os.Getenv("STR_LIVE_STRCTL_RUN")
	only := os.Getenv("STR_LIVE_STRCTL_ONLY")
	if what == "" {
		return
	}
	if only == "" || (what != "install" && what != "update") {
		t.Fatal("STR_LIVE_STRCTL_RUN needs install or update and STR_LIVE_STRCTL_ONLY=<ip>")
	}
	args := []string{what, "--yes", "--json", "--only", only}
	if p := os.Getenv("STR_LIVE_STRCTL_AGENT"); p != "" {
		args = append(args, "--agent-file", p)
	}
	if p := os.Getenv("STR_LIVE_STRCTL_ENGINE"); p != "" {
		args = append(args, "--engine-file", p)
	}
	code, out := runCmd(args...)
	var rep RunReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("report not JSON: %v", err)
	}
	if code != exitOK {
		t.Errorf("%s on %s: exit %d", what, only, code)
	}
}
