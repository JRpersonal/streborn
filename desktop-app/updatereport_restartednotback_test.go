package main

import (
	"strings"
	"testing"
)

// SoundTouch 300, 2026-12-08: the unlock talked to the speaker over :17000,
// restored its settings and restarted it; it never came back, and the third
// press of Install, past the grace, ended on not-reachable. The report blamed
// a guest network and client isolation. With the restart in the app's own log
// and nothing answering now, the restart advice leads and the network blame
// goes.
func TestRestartedNotBackReplacesIsolationBlame(t *testing.T) {
	const host = "192.0.2.58"
	log := strings.Join([]string{
		slogLine("install_str: :17000 stick-free unlock did not open SSH; restored stock URLs and restarted the speaker", host),
		slogLine("install_str: preflight failed, box not reachable on :22, :8090 or :8091", host),
	}, "\n")
	r := failureReport{
		Host:  host,
		Phase: "install:not-reachable",
		Facts: installFacts{Host: host, SubnetKnown: true, SameSubnet: true, PingRan: true, PingAlive: false, MACPrefix: "f0-45-da", LogTail: log, Ports: hungSpeakerPorts()},
	}
	got := applyRestartedNotBack(applyIsolationDiagnosis([]string{notReachableAdvice}, r), r)
	if len(got) == 0 || got[0] != restartedNotBackAdvice {
		t.Fatalf("the restart advice must lead, got %q", got)
	}
	for _, p := range got {
		if strings.HasPrefix(p, isolationAdvice) || strings.HasPrefix(p, notReachableAdvice) || strings.HasPrefix(p, firewallAdvice) {
			t.Fatalf("network blame survived a known restart: %q", p)
		}
	}
	report := formatFailureReport(r)
	if strings.Contains(report, "client isolation") || !strings.Contains(report, restartedNotBackAdvice) {
		t.Fatalf("rendered report still blames the network or lacks the restart advice:\n%s", report)
	}

	// The speaker answers again by now: the restart is over, keep the advice.
	back := r
	back.Facts.Ports = []portAnswer{{Port: 8090, Result: "open"}}
	if g := applyRestartedNotBack([]string{notReachableAdvice}, back); g[0] != notReachableAdvice {
		t.Fatalf("a speaker that answers again must keep the network advice, got %q", g)
	}

	// No restart in the log: the isolation diagnosis stands.
	plain := r
	plain.Facts.LogTail = slogLine("install_str: preflight failed, box not reachable on :22, :8090 or :8091", host)
	if g := applyRestartedNotBack([]string{isolationAdvice}, plain); g[0] != isolationAdvice {
		t.Fatalf("without a known restart the isolation advice must stay, got %q", g)
	}
}
