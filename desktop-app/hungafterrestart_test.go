package main

import (
	"os"
	"strings"
	"testing"
	"time"
)

// journalLines are journal lines of a week ago, the age of the field case.
func journalLines(host string, events ...string) string {
	return journalLinesAt(time.Now().Add(-7*24*time.Hour), host, events...)
}

func journalLinesAt(at time.Time, host string, events ...string) string {
	var out []string
	for _, e := range events {
		out = append(out, "time="+at.Format(time.RFC3339)+" host="+host+" "+e)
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
		"update the speaker did not come back from, install tried since": {journalLines(host,
			"before the push the speaker reports version v1.5.5 build 1a2b3c4 running 0123456789ab",
			"upload ok via http: 9800000 of 9800000 bytes in 20.0s, 490 kB/s",
			"outcome: upload accepted; success is decided by the version poll (a later outcome line records its verdict)",
			unreachableVerdictLine(false, "context deadline exceeded"),
			"install: started (model=SoundTouch Portable)", "install: FAILED step=preflight code=not-reachable"), true},
		"the same on a coprocessor speaker": {journalLines(host, unreachableVerdictLine(true, "context deadline exceeded")), true},
		"update confirmed late": {journalLines(host, unreachableVerdictLine(false, "x"),
			"outcome: confirmed late by discovery - box is on build b2"), false},
		"updated successfully afterwards": {journalLines(host, unreachableVerdictLine(false, "x"),
			"before the push the speaker reports version v1.5.5", "outcome: confirmed"), false},
		"seen again on the old version": {journalLines(host, unreachableVerdictLine(false, "x"),
			"outcome: seen again by discovery 9m0s after the verify window ended unreachable - box runs version v1.5.5"), false},
		"only STR missing after the update": {journalLines(host, unreachableVerdictLine(false, "x"),
			"outcome: NOT CONFIRMED - the speaker is up and answering its Bose web API on :8090, but STR's agent is not running on it"), false},
		"this PC had no network": {journalLines(host,
			"outcome: NOT CONFIRMED - this computer had no network connection when the verify window ended"), false},
		"dark after the install, given up on later": {journalLines(host, installNotBackLine,
			stillNotAnsweringLine+"10m0s after the wait budget ran out (ping no)"), true},
		"dark after the install, then in its own set-up": {journalLines(host, installNotBackLine,
			"wait: the speaker is now running its OWN out-of-box setup; it leaves that state by itself",
			stillNotAnsweringLine+"30m0s after the wait budget ran out (ping yes)"), false},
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
		t.Errorf("without a sign of the speaker it may simply be unplugged:\n%s", tail)
	}
	// A hung Portable did not answer every ping.
	for name, sign := range map[string]func(*installFacts){
		"ARP entry":         func(f *installFacts) { f.MACPrefix = "aa-bb-cc-xx-xx-xx" },
		"mDNS announcement": func(f *installFacts) { f.TargetAnnounced = true },
	} {
		s := r
		sign(&s.Facts)
		if tail := adviceTail(t, s); !strings.Contains(tail, hoursSentence) {
			t.Errorf("%s: the speaker is still on the network, so it hangs:\n%s", name, tail)
		}
	}
}

// ownJournal points the update journal at a directory of the test's own.
func ownJournal(t *testing.T) {
	t.Helper()
	prev := otaJournalDir
	otaJournalDir = t.TempDir()
	t.Cleanup(func() { otaJournalDir = prev })
}

// announcedAnswers decides for the test which speakers accept a connection.
func announcedAnswers(t *testing.T, answers map[string]bool) {
	t.Helper()
	prev := announcedAnswersFn
	announcedAnswersFn = func(host string) bool { return answers[host] }
	t.Cleanup(func() { announcedAnswersFn = prev })
}

// The field case of December 2026: an update the speaker never came back from,
// an app that was restarted since, no ping reply, and an mDNS announcement now
// and then.
func TestHungSinceUpdateWithoutAPingReply(t *testing.T) {
	const host = "192.0.2.61"
	ownJournal(t)
	answers := map[string]bool{}
	announcedAnswers(t, answers)
	a := testApp()
	writeJournal(t, journalLines(host, unreachableVerdictLine(false, "context deadline exceeded")))
	a.noteSilentAnnouncements(time.Now(), nil, map[string]BoxInfo{host: {Host: host, Kind: "stock", DeviceID: "DEV61"}})
	if !a.hungSinceInstallRestart(host) {
		t.Fatal("announced, silent on every port and not back since the update: it hangs")
	}
	answers[host] = true
	if a.hungSinceInstallRestart(host) {
		t.Fatal("a speaker that accepts a connection does not hang")
	}
}

func TestSpeakerThatAnswersAgainEndsThePendingRestart(t *testing.T) {
	const host = "192.0.2.61"
	ownJournal(t)
	a := testApp()
	pending := func() bool { return journalRestartPending(a.otaHistoryTail(host, journalRestartLines), host) }
	a.recordOTA(host, "install: FAILED step=preflight code=restarting-after-unlock")

	// The restart went out a moment ago and the speaker still answers.
	a.mergeDiscoveryCacheWith(map[string]BoxInfo{host: {Host: host, Kind: "stock"}}, nil)
	if !pending() {
		t.Fatal("a speaker about to go down for the restart has not come back from it")
	}

	// Days later. An announcement is no answer.
	writeJournal(t, journalLines(host, unreachableVerdictLine(false, "x")))
	silent := map[string]BoxInfo{host: {Host: host, Kind: "stock"}}
	a.noteSilentAnnouncements(time.Now(), nil, silent)
	a.mergeDiscoveryCacheWith(map[string]BoxInfo{}, nil)
	if !pending() {
		t.Fatal("an announcement alone must not end the pending restart")
	}
	a.mergeDiscoveryCacheWith(map[string]BoxInfo{host: {Host: host, Kind: "stock"}}, map[string]bool{host: true})
	if pending() {
		t.Fatal("the speaker answers again, so it does not hang any more")
	}
	before := a.otaHistoryTail(host, 100)
	a.mergeDiscoveryCacheWith(map[string]BoxInfo{host: {Host: host, Kind: "stock"}}, nil)
	if after := a.otaHistoryTail(host, 100); after != before {
		t.Fatalf("one line is enough:\n%s", after)
	}
}

// installNotBackLine is what InstallSTROnBox writes for an install that ended
// completely dark.
const installNotBackLine = "install: UNCONFIRMED step=reboot code=speaker-not-back (the install ran; the speaker was not back on the network when the wait budget ran out)"

func writeJournal(t *testing.T, lines string) {
	t.Helper()
	if err := os.WriteFile(otaJournalPath(), []byte(lines+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// A speaker that was restarted a moment ago is starting, not hung, and an old
// entry says nothing about a speaker that starts today.
func TestRestartHungNeedsAnAgeThatFits(t *testing.T) {
	const host = "192.0.2.61"
	now := time.Now()
	unlock := "install: FAILED step=preflight code=restarting-after-unlock"
	retry := "install: FAILED step=preflight code=not-back-after-restart"
	at := func(age time.Duration, e string) string { return journalLinesAt(now.Add(-age), host, e) + "\n" }
	day := 24 * time.Hour
	for name, c := range map[string]struct {
		history string
		want    bool
	}{
		"restarted two minutes ago":                       {at(2*time.Minute, unlock), false},
		"restarted fifteen minutes ago":                   {at(15*time.Minute, unlock), true},
		"dark install, a moment ago":                      {at(time.Minute, installNotBackLine), false},
		"dark install, yesterday":                         {at(day, installNotBackLine), true},
		"a week ago":                                      {at(7*day, unlock), true},
		"two months ago":                                  {at(60*day, unlock), false},
		"tried again a minute ago, that restarts nothing": {at(day, unlock) + at(time.Minute, retry), true},
		"found silent again last week":                    {at(20*day, unlock) + at(6*day, retry), true},
		"restarted again a minute ago":                    {at(day, unlock) + at(time.Minute, unlock), false},
		"line without a readable time":                    {"time=? host=" + host + " " + unlock, false},
	} {
		if got := journalRestartHung(c.history, host, now); got != c.want {
			t.Errorf("%s: got %v, want %v", name, got, c.want)
		}
	}

	ownJournal(t)
	announcedAnswers(t, nil)
	a := testApp()
	a.noteSilentAnnouncements(now, nil, map[string]BoxInfo{host: {Host: host, Kind: "stock"}})
	a.recordOTA(host, unlock)
	if a.hungSinceInstallRestart(host) {
		t.Error("the preflight must not call a speaker hung that is still starting")
	}
}

// The journal knows addresses, the speaker comes back at a new one.
func TestSpeakerBackAtANewAddressEndsThePendingRestart(t *testing.T) {
	const oldHost, newHost, other = "192.0.2.61", "192.0.2.62", "192.0.2.63"
	ownJournal(t)
	a := testApp()
	a.discCache = map[string]discEntry{
		oldHost: {box: BoxInfo{Host: oldHost, Kind: "stock", DeviceID: "DEV61"}, seen: time.Now()},
		other:   {box: BoxInfo{Host: other, Kind: "stock", DeviceID: "DEV63"}, seen: time.Now()},
	}
	writeJournal(t, journalLines(oldHost, unreachableVerdictLine(false, "x"))+"\n"+journalLines(other, unreachableVerdictLine(false, "x")))
	a.mergeDiscoveryCacheWith(map[string]BoxInfo{newHost: {Host: newHost, Kind: "stock", DeviceID: "DEV61"}}, nil)
	if journalRestartPending(a.otaHistoryTail(oldHost, journalRestartLines), oldHost) {
		t.Error("the speaker answers at its new address")
	}
	if !journalRestartPending(a.otaHistoryTail(other, journalRestartLines), other) {
		t.Error("another speaker stays as it is")
	}
}

func TestNotBackAdviceForThePortable(t *testing.T) {
	aux, charge, battery := strings.Index(restartedNotBackAdvice, "AUX"), strings.Index(restartedNotBackAdvice, "on the charger overnight"), strings.Index(restartedNotBackAdvice, "One owner reported")
	if aux < 0 || charge < aux || battery < charge {
		t.Errorf("want AUX, a long charge, then the battery as a report:\n%s", restartedNotBackAdvice)
	}
	if strings.Contains(restartedNotBackAdvice, "has to be disconnected") {
		t.Error("the battery is not made to be taken out")
	}
}
