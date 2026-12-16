package main

import (
	"strings"
	"testing"
)

// Journal lines as recordOTA writes them: "time=... host=<host> <event>".
func journalLine(ts, host, event string) string {
	return "time=2026-12-16T" + ts + "+01:00 host=" + host + " " + event
}

// The app log mirrors every journal line as an "ota journal" record.
func otaLogLine(host, event string) string {
	return `time=2026-12-16T18:00:00.000+01:00 level=INFO msg="ota journal" host=` + host + ` event="` + event + `"`
}

// updateDarkReport is the field case of 2026-12-16: a Portable on agent
// v1.18.0 that this PC had failed to install on twice in the afternoon, then
// updated in the evening. The update read the speaker's version, delivered
// the whole binary, lost the HTTP reply to the restart that applies it, and
// from then on the speaker answered nothing but ping. The same PC had updated
// three other speakers minutes earlier, and the report still blamed a
// firewall.
func updateDarkReport(host string) failureReport {
	events := []struct{ ts, event string }{
		{"17:07:02", "install: FAILED step=preflight code=restarting-after-unlock"},
		{"17:16:40", "install: FAILED step=preflight code=restarting-after-unlock"},
		{"17:20:11", "install: FAILED step=repair code=repair-upload-failed err=upload did not complete"},
		{"18:12:47", "before the push the speaker reports version v1.18.0 build 1a2b3c4 running 0123456789ab"},
		{"18:12:48", "nand: TIGHT"},
		{"18:13:37", "HTTP reply lost after the full binary uploaded (agent applying + rebooting); deferring to the version poll instead of SSH"},
		{"18:13:37", "outcome: full binary delivered, HTTP reply lost to the reboot; deferred to the version poll"},
		{"18:19:40", "outcome: NOT CONFIRMED - box unreachable after the verify window (a later discovery sighting on the new build adds a corrective line): context deadline exceeded"},
	}
	var journal, logTail []string
	for _, e := range events {
		journal = append(journal, journalLine(e.ts, host, e.event))
		logTail = append(logTail, otaLogLine(host, e.event))
	}
	return failureReport{
		Host:      host,
		Port:      8888,
		Phase:     "update",
		ErrMsg:    "the speaker did not come back after the update: context deadline exceeded\n\n" + firewallAdvice,
		BoxNowErr: `Get "http://` + host + `:8888/api/agent/version": context deadline exceeded` + "\n\n" + firewallAdvice,
		History:   strings.Join(journal, "\n"),
		Facts: installFacts{
			Host:        host,
			SubnetKnown: true, SameSubnet: true,
			PingRan: true, PingAlive: true, MACPrefix: "aa-bb-cc",
			Ports: []portAnswer{
				{Port: 22, Result: "refused"},
				{Port: 8090, Result: "timeout"},
				{Port: 8888, Result: "refused"},
				{Port: 17008, Result: "timeout"},
			},
			LogTail: strings.Join(logTail, "\n"),
		},
	}
}

func TestUpdateThatDeliveredAndLostTheSpeakerDoesNotBlameTheFirewall(t *testing.T) {
	const host = "192.0.2.44"
	for name, r := range map[string]failureReport{
		"journal and app log": updateDarkReport(host),
		"journal only": func() failureReport {
			r := updateDarkReport(host)
			r.Facts.LogTail = ""
			return r
		}(),
	} {
		if !reachedThisSession(r) {
			t.Fatalf("%s: the version read and the delivered binary prove this PC reached the speaker", name)
		}
		if !restartKnownAndNotBack(r) {
			t.Fatalf("%s: the update's own restart, with nothing answering since, is a restart STR knows of", name)
		}
		tail := adviceTail(t, r)
		if !strings.Contains(tail, restartedNotBackAdvice) {
			t.Errorf("%s: the restarted-and-not-back advice must lead:\n%s", name, tail)
		}
		for _, wrong := range []string{firewallAdvice, notReachableAdvice, isolationAdvice, agentNotUpAdvice, agentNotUpNoRestartAdvice} {
			if strings.Contains(tail, wrong) {
				t.Errorf("%s: an update that reached the speaker must not advise %q:\n%s", name, wrong[:50], tail)
			}
		}
		if n := strings.Count(tail, restartedNotBackAdvice); n != 1 {
			t.Errorf("%s: the restart paragraph must appear once, got %d", name, n)
		}
	}
}

// Each update-path line on its own proves the speaker was reached, and none
// of the failure lines that share their start does.
func TestUpdatePathLinesCountAsReached(t *testing.T) {
	const host = "192.0.2.44"
	reached := map[string]string{
		"version read before the push": "before the push the speaker reports version v1.18.0 build 1a2b3c4 running 0123456789ab",
		"upload over ssh":              "upload ok via ssh: 9800000 of 9800000 bytes in 41.0s, 239 kB/s",
		"upload over http":             "upload ok via http: 9800000 of 9800000 bytes in 20.0s, 490 kB/s",
		"reply lost after delivery":    "HTTP reply lost after the full binary uploaded (agent applying + rebooting); deferring to the version poll instead of SSH",
		"upload accepted":              "outcome: upload accepted; success is decided by the version poll (a later outcome line records its verdict)",
	}
	for name, event := range reached {
		r := failureReport{Host: host, Phase: "update", History: journalLine("18:13:37", host, event)}
		if !reachedThisSession(r) {
			t.Errorf("%s: %q proves contact", name, event)
		}
	}
	notReached := map[string]string{
		"upload failed":     "upload failed via http: 0 of 9800000 bytes in 10.0s, 0 kB/s",
		"preflight refused": "HTTP preflight rejected -> trying SSH: context deadline exceeded",
		"upload failed ssh": "HTTP upload failed -> trying SSH: connection refused",
		"no route":          "preflight: this computer has no network route to the speaker, so nothing was sent; not waiting and not escalating",
		"reported failure":  "outcome: reported failure: context deadline exceeded",
	}
	for name, event := range notReached {
		r := failureReport{Host: host, Phase: "update", History: journalLine("18:13:37", host, event)}
		if reachedThisSession(r) {
			t.Errorf("%s: %q does not prove contact", name, event)
		}
	}
}

// An update whose PC never got through to the speaker keeps the firewall
// advice: no version read, no upload, nothing delivered.
func TestUpdateThatNeverReachedTheSpeakerKeepsTheFirewallAdvice(t *testing.T) {
	const host = "192.0.2.44"
	events := []string{
		"start: speaker 192.0.2.44 port 8888",
		"HTTP preflight rejected -> trying SSH: context deadline exceeded",
		"outcome: reported failure: HTTP preflight rejected the listener at :8888 and SSH fallback also failed: dial tcp 192.0.2.44:22: i/o timeout",
	}
	var journal, logTail []string
	for _, e := range events {
		journal = append(journal, journalLine("18:12:47", host, e))
		logTail = append(logTail, otaLogLine(host, e))
	}
	r := failureReport{
		Host:      host,
		Port:      8888,
		Phase:     "update",
		ErrMsg:    "HTTP preflight rejected the listener at :8888 and SSH fallback also failed\n\n" + firewallAdvice,
		BoxNowErr: `Get "http://` + host + `:8888/api/agent/version": context deadline exceeded` + "\n\n" + firewallAdvice,
		History:   strings.Join(journal, "\n"),
		Facts: installFacts{
			Host:        host,
			SubnetKnown: true, SameSubnet: true,
			PingRan: true, PingAlive: true, MACPrefix: "aa-bb-cc",
			Ports:   hungSpeakerPorts(),
			LogTail: strings.Join(logTail, "\n"),
		},
	}
	if reachedThisSession(r) {
		t.Fatal("nothing in this journal proves the PC reached the speaker")
	}
	tail := adviceTail(t, r)
	if !strings.Contains(tail, firewallAdvice) {
		t.Errorf("an update that never reached the speaker must keep the firewall advice:\n%s", tail)
	}
	if strings.Contains(tail, restartedNotBackAdvice) {
		t.Errorf("no restart is known, so no restart advice:\n%s", tail)
	}
}

// An install that reached the speaker and lost it to its restart keeps the
// install paragraph; only an update swaps it for the restart one.
func TestInstallKeepsTheAgentNotUpAdviceAfterARestart(t *testing.T) {
	const host = "192.0.2.1"
	r := reportWithLog(host,
		slogLine("install_str: ssh ok", host),
		slogLine("repair_ssh: restart sent after the install", host))
	got := applyReachedThisSession(nil, r)
	if len(got) == 0 || got[0] != agentNotUpAdvice {
		t.Fatalf("an install keeps agentNotUpAdvice, got %v", got)
	}
	r.Phase = "update-all"
	got = applyReachedThisSession([]string{agentNotUpAdvice, firewallAdvice}, r)
	if len(got) != 1 || got[0] != restartedNotBackAdvice {
		t.Fatalf("an update gets the restart paragraph alone, got %v", got)
	}
}
