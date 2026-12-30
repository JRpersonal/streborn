package main

import (
	"context"
	"strings"
	"time"
)

// A speaker that hangs in its start after an install's or update's restart
// stays hung until it has been without power for hours, so the next attempt
// often comes days later, from an app that was restarted in between. The app's
// own log starts over with the app and no longer shows the restart, and the
// owner was sent after the firewall and a guest network for a speaker that
// answered every ping (SoundTouch 20, mail 2026-12-24: hung since the install
// of 2026-12-17). The update journal survives the app, so it is asked as well.

// journalRestartCodes are the outcomes an install or update only ends with
// after STR restarted the speaker and it did not answer again.
var journalRestartCodes = []string{
	"code=agent-not-up",
	"code=restarting-after-unlock",
	"code=not-back-after-restart",
	// ClassifyOTAResult's verdict for an update whose upload was accepted and
	// whose speaker then answered on neither the agent nor the Bose port for
	// the whole verify window (unreachableVerdictLine).
	"outcome: NOT CONFIRMED - box unreachable",
}

// journalBackMarkers are the journal lines, besides backMarkers, that only a
// speaker that answers can produce.
var journalBackMarkers = []string{
	"upload ok via",
	"outcome: NOT CONFIRMED - the speaker is up and answering",
	"outcome: NOT CONFIRMED - the speaker is running its OWN",
}

// journalRestartLines is how many of a speaker's journal lines are read. Every
// further install attempt adds a few, and they must not push the restart out.
const journalRestartLines = 60

// journalRestartPending reports whether the update journal's last word about
// host is an install or update whose restart the speaker did not come back
// from.
func journalRestartPending(history, host string) bool {
	_, pending := journalRestartPendingSince(history, host)
	return pending
}

// journalRestartPendingSince is journalRestartPending with the time of the
// journal line that says so, zero when the line carries none.
func journalRestartPendingSince(history, host string) (since time.Time, pending bool) {
	for _, line := range strings.Split(history, "\n") {
		if !lineIsAboutHost(line, host) {
			continue
		}
		switch {
		case containsAny(line, journalRestartCodes):
			pending, since = true, journalLineTime(line)
		case containsAny(line, backMarkers), containsAny(line, journalBackMarkers):
			pending = false
		}
	}
	return since, pending
}

// journalLineTime is the timestamp recordOTA put in front of a line.
func journalLineTime(line string) time.Time {
	stamp, _, _ := strings.Cut(strings.TrimPrefix(line, "time="), " ")
	at, err := time.Parse(time.RFC3339, stamp)
	if err != nil {
		return time.Time{}
	}
	return at
}

// stillOnTheNetwork reports whether something shows a speaker with closed
// ports on the network: a ping reply, an ARP entry, or an mDNS announcement in
// the last day. A hung Portable did not answer every ping. Without any of them
// the speaker may as well be unplugged or moved.
//
// Only for a speaker whose restart is pending in the journal. An ARP entry
// outlives a speaker that was just unplugged, but one that has not answered
// since that restart was hung when it was unplugged.
func stillOnTheNetwork(f installFacts) bool {
	return (f.PingRan && f.PingAlive) || f.MACPrefix != "" || f.TargetAnnounced
}

// hungSinceInstallRestart is journalRestartPending for a speaker that answers
// on no port and is still on the network (stillOnTheNetwork).
func (a *App) hungSinceInstallRestart(host string) bool {
	if !journalRestartPending(a.otaHistoryTail(host, journalRestartLines), host) || announcedAnswersFn(host) {
		return false
	}
	f := installFacts{TargetAnnounced: a.announcedSilently(host)}
	if !f.TargetAnnounced {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		f.PingRan, f.PingAlive = pingHost(ctx, host)
		if !f.PingAlive {
			f.MACPrefix = macVendorPrefix(arpLookup(ctx, host))
		}
	}
	return stillOnTheNetwork(f)
}

// noteHungSpeakersBack ends a pending restart in the journal for every speaker
// that answered this cycle. seen holds only genuine sightings when it is
// called (mergeDiscoveryCacheWith). Without the line, a speaker that came back
// after a night without power, long after the verify window's own memory
// (otaVerifyMemoTTL) ran out, would be called hung again the next time it is
// merely switched off.
//
// Not inside restartWindow: an install that just sent the restart writes its
// line while the speaker still answers for a few seconds before it goes down.
func (a *App) noteHungSpeakersBack(seen map[string]BoxInfo) {
	for host := range seen {
		since, pending := journalRestartPendingSince(a.otaHistoryTail(host, journalRestartLines), host)
		if pending && time.Since(since) >= restartWindow {
			a.recordOTA(host, "outcome: seen again by discovery - the speaker answers again after the restart it had not come back from")
		}
	}
}
