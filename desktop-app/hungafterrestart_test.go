package main

import (
	"strings"
	"testing"
)

func journalLines(host string, events ...string) string {
	var out []string
	for _, e := range events {
		out = append(out, "time=2026-12-17T20:52:43+01:00 host="+host+" "+e)
	}
	return strings.Join(out, "\n")
}

func TestJournalRestartPending(t *testing.T) {
	const host = "192.0.2.1"
	for name, c := range map[string]struct {
		history string
		want    bool
	}{
		"hung since the install, tried again since": {journalLines(host,
			"install: started (model=SoundTouch 20)", "upload ok via ssh: 18284704 of 18284704 bytes in 18.6s, 985 kB/s",
			"install: FAILED step=reboot code=agent-not-up", "install: started (model=)",
			"install: FAILED step=preflight code=not-reachable"), true},
		"came back after the unlock restart": {journalLines(host,
			"install: FAILED step=preflight code=restarting-after-unlock", "install: started (model=SoundTouch 20)",
			"upload ok via ssh: 1 of 1 bytes in 1s, 1 kB/s"), false},
		"installed later": {journalLines(host,
			"install: FAILED step=reboot code=agent-not-up", "install: confirmed late - the agent answered"), false},
		"never restarted": {journalLines(host, "install: FAILED step=preflight code=not-reachable"), false},
		"another speaker": {journalLines("192.0.2.10", "install: FAILED step=reboot code=agent-not-up"), false},
		"no journal":      {"", false},
	} {
		if got := journalRestartPending(c.history, host); got != c.want {
			t.Errorf("%s: got %v, want %v", name, got, c.want)
		}
	}
}

// The app was restarted since the install, so its log knows no restart; the
// journal does, and the speaker answers a ping and nothing else.
func TestHoursAdviceDaysAfterTheInstallThatHungTheSpeaker(t *testing.T) {
	const host = "192.0.2.1"
	r := reportWithLog(host, slogLine("install_str: starting", host))
	r.Phase = "install:not-reachable"
	r.History = journalLines(host, "install: FAILED step=reboot code=agent-not-up", "install: FAILED step=preflight code=not-reachable")
	r.Facts.PingAlive = true
	if tail := adviceTail(t, r); !strings.Contains(tail, hoursSentence) || strings.Contains(tail, firewallAdvice) {
		t.Errorf("a speaker hung since an earlier install must get the hours advice and no firewall paragraph:\n%s", tail)
	}
	r.Facts.PingAlive = false
	if tail := adviceTail(t, r); strings.Contains(tail, hoursSentence) {
		t.Errorf("without a ping reply the speaker may simply be unplugged:\n%s", tail)
	}
}
