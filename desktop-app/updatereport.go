package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"runtime"
	"strings"
	"time"
)

// failureReport is everything the copyable report prints, gathered before any
// of it is laid out. Split from the formatting on purpose: the layout is the
// part that keeps being got wrong (advice in the middle, facts missing), and
// as a pure function it can be asserted on without a speaker or a socket.
type failureReport struct {
	When          string
	AppVersion    string
	AppBuild      string
	Platform      string
	Host          string
	Port          int
	WantedVersion string
	Phase         string

	// ErrMsg is what the failing step said, advice paragraphs included; they
	// are peeled off during formatting and reprinted at the bottom.
	ErrMsg string

	Facts installFacts

	// BoxNow is the speaker's own report, key by key, when it answered.
	BoxNow []string
	// BoxNowErr is why it did not answer, when it did not. Its advice
	// paragraphs are peeled the same way ErrMsg's are.
	BoxNowErr string
	// BoxLog is the speaker's own log tail (boxOwnLogTail), when the agent answered.
	BoxLog string
	// BoxSkipped is set when the probe was not even attempted because the
	// port facts had already ruled both agent ports out.
	BoxSkipped bool

	// SSHWatch is what the last unlock saw of :22, phase by phase (unlockwatch.go).
	SSHWatch string

	History string
}

// UpdateFailureReport builds the copyable text a user sends in when an install
// or an update could not put a speaker into the state it was supposed to reach.
//
// The point is that the user should never have to describe a failure they
// cannot see, and that nobody should have to write back asking for the next
// fact. Both halves of that had drifted apart: the report gathered exactly ONE
// new thing (a single /api/agent/version call) and printed the advice the user
// had just read on screen around it. A real one, mailed in 2026-08-23 for an
// install onto 192.168.1.34, read in full: six header lines, one "context
// deadline exceeded", and three sentences about firewalls. It could not
// distinguish a speaker that was off from one on a guest network from one that
// was answering on a port nobody asked about.
//
// So the report now states facts first and advises last:
//
//	what failed          the step's own words, advice stripped out
//	network facts        ICMP, ARP, every relevant port and what it answered
//	this PC              interfaces, subnets, firewall profiles
//	on the network       what discovery can currently see
//	speaker reports now  the speaker's own values, when it answers
//	what the update did  the OTA/install journal for this speaker
//	app log              the log lines about this speaker
//	what to try          every advice paragraph, collected at the end
//
// Only data the user is already entitled to see about their own equipment, in
// plain text, so they can read it before deciding to send it. Deliberately NOT
// anonymized (the real addresses are the point), with two exceptions that are
// nobody's business either way: the speaker's MAC is cut to its vendor prefix
// and Wi-Fi names in the log tail are redacted.
func (a *App) UpdateFailureReport(host string, port int, phase, errMsg, targetVersion string) string {
	r := failureReport{
		When:          time.Now().Format(time.RFC3339),
		AppVersion:    appVersion,
		AppBuild:      appBuild,
		Platform:      runtime.GOOS + "/" + runtime.GOARCH,
		Host:          host,
		Port:          port,
		WantedVersion: targetVersion,
		Phase:         phase,
		ErrMsg:        errMsg,
	}

	r.History = a.otaHistoryTail(host, 25)
	r.SSHWatch = recentSSHWatch(host)
	r.Facts = a.gatherInstallFacts(a.appCtx(), host)
	if a != nil && a.logger != nil {
		// One line, so the verdicts are in app.log too. A user who sends only
		// the diagnostic bundle and not the report text still arrives with the
		// findings rather than with "it does not work".
		a.logger.Info("failure report: gathered network facts", "host", host, "phase", phase,
			"pingRan", r.Facts.PingRan, "pingAlive", r.Facts.PingAlive,
			"arp", r.Facts.MACPrefix != "", "subnetKnown", r.Facts.SubnetKnown,
			"sameSubnet", r.Facts.SameSubnet, "vpn", r.Facts.VPN != nil,
			"speakerSrc", r.Facts.Routes.SpeakerSrc, "defaultSrc", r.Facts.Routes.DefaultSrc)
	}

	// Skip the speaker's own report when the dials have already proven both
	// agent ports closed. That call is worth up to two full HTTP timeouts
	// against a speaker we know is silent, and the enriched report must not
	// take longer than the thin one it replaces.
	if r.Facts.agentPortsProvenClosed() {
		r.BoxSkipped = true
	} else if ver, err := a.BoxAgentVersion(host, port); err == nil {
		for _, k := range []string{
			"version", "build", "model", "friendlyName", "boxHealth",
			"goLibrespot", "goLibrespotDroppedForUpdate",
			"nandFreeBytes", "nandTotalBytes", "uptimeSec", "wlanCreds",
			// The firmware's own setup episodes (#873). The speaker is the
			// only side that can see them, and they explain a window in which
			// this PC could reach nothing at all.
			"boxSetup", "boxSetupEpisodes", "boxSetupLastSec",
		} {
			if v, ok := ver[k]; ok && v != "" {
				r.BoxNow = append(r.BoxNow, fmt.Sprintf("%-27s %s", k+":", v))
			}
		}
		r.Facts.BoxSetupState = ver["boxSetup"]
		if fd := ver["foreignDirs"]; fd != "" {
			r.BoxNow = append(r.BoxNow, fmt.Sprintf("%-27s %s", "other software on speaker:", fd))
		}
	} else {
		// stripWrongBlame runs BEFORE the advice is peeled, so the swap still
		// decides WHICH paragraph ends up at the bottom of the report.
		r.BoxNowErr = stripWrongBlame(err, errMsg, r.History).Error()
	}

	// The speaker's own log is the half of the story the app cannot see: what
	// its agent did during the failed install or update, and what its last
	// boot said. Only when an agent port answered (the probe above is skipped
	// otherwise), and bounded, so the report never waits on a silent speaker.
	//
	// This used to sit in a deferred call, which runs AFTER the return
	// expression is evaluated: the field was filled on a copy nobody read, so
	// the "speaker's own log" section has never actually appeared in a report.
	// Found while wiring the setup diagnosis below, which reads exactly this
	// text (2026-09-08).
	if len(r.BoxNow) > 0 {
		r.BoxLog = a.boxOwnLogTail(host, port)
	}
	return formatFailureReport(r)
}

// adviceParagraphs are the closing paragraphs a failure can end on. They are
// constants (see app_transport.go and install_str.go) precisely so this list
// can recognise them: the report has to be able to lift them out of the middle
// of the text and reprint them under the facts, and prose-matching a paragraph
// that keeps being reworded would quietly stop working the first time someone
// fixes a typo in it.
func adviceParagraphs() []string {
	return []string{
		firewallAdvice,
		answeredNotSTRAdvice,
		noLocalRouteAdvice,
		// Added 2026-09-11. Without it a report whose cause was the
		// user's own dead network kept the advice glued inside the
		// "what failed" facts and printed no "what to try" section at
		// all, which is the one report that needs one least ambiguously.
		noNetworkAdvice,
		notReachableAdvice,
		stillRestartingAdvice,
		installWindowClosedAdvice,
		controlUnresponsiveAdvice,
		restartingAfterUnlockAdvice,
		alreadyInstalledAdvice,
		boxInSetupAdvice,
		installWindowClosedNoStickAdvice,
		controlUnresponsiveNoStickAdvice,
		restartingAfterUnlockNoStickAdvice,
		didNotRestartAdvice,
		didNotRestartPortableAdvice,
		restoreFailedAdvice,
		restoreFailedNoStickAdvice,
		restartedNotBackAdvice,
		alreadyInstalledNoStickAdvice,
		firmwareFirstAdvice,
		repairBoxRestartedAdvice,
		vpnAdvice,
		macLocalNetworkAdvice,
	}
}

// splitAdvice separates a failure message into the statement of fact at the
// top and the advice paragraphs under it.
//
// The messages are built as fact + "\n\n" + advice, so the split is on
// paragraph boundaries and each paragraph is compared against the known
// constants. Matched by PREFIX, not equality: two branches append a
// model-specific extra sentence to their advice (the Portable's ten-second
// AUX hold), and that must not stop the paragraph being recognised.
func splitAdvice(s string) (body string, advice []string) {
	var keep []string
	for _, para := range strings.Split(s, "\n\n") {
		trimmed := strings.TrimSpace(para)
		if trimmed == "" {
			continue
		}
		matched := false
		for _, known := range adviceParagraphs() {
			if strings.HasPrefix(trimmed, known) {
				advice = append(advice, trimmed)
				matched = true
				break
			}
		}
		if !matched {
			keep = append(keep, trimmed)
		}
	}
	return strings.Join(keep, "\n\n"), advice
}

// section writes a heading underlined to its own width, the shape the report
// has always used.
func section(b *strings.Builder, title string) {
	fmt.Fprintf(b, "\n%s\n%s\n", title, strings.Repeat("-", len(title)))
}

// formatFailureReport lays the gathered facts out. Pure: no speaker, no
// socket, no clock, so the ordering rule this whole change is about (facts
// above advice, always) is assertable in a test.
func formatFailureReport(r failureReport) string {
	var b strings.Builder
	b.WriteString("ST Reborn failure report\n")
	b.WriteString("========================\n\n")
	fmt.Fprintf(&b, "when          : %s\n", r.When)
	fmt.Fprintf(&b, "app version   : %s (build %s)\n", r.AppVersion, r.AppBuild)
	fmt.Fprintf(&b, "app platform  : %s\n", r.Platform)
	fmt.Fprintf(&b, "speaker       : %s:%d\n", r.Host, r.Port)
	if r.WantedVersion != "" {
		fmt.Fprintf(&b, "wanted version: %s\n", r.WantedVersion)
	}
	fmt.Fprintf(&b, "failed at     : %s\n", r.Phase)

	// Advice is collected as it is peeled and printed once, at the end. The
	// same paragraph reaches the report twice (the failing step's message and
	// the closing probe's error both carry the firewall paragraph), and
	// reading it twice makes the report look like it is insisting.
	var advice []string
	addAdvice := func(paras []string) {
		for _, p := range paras {
			dup := false
			for _, have := range advice {
				if have == p {
					dup = true
					break
				}
			}
			if !dup {
				advice = append(advice, p)
			}
		}
	}

	errBody, errAdvice := splitAdvice(strings.TrimSpace(r.ErrMsg))
	addAdvice(errAdvice)
	if errBody != "" {
		section(&b, "what failed")
		b.WriteString(errBody + "\n")
	}

	writeNetworkFacts(&b, r.Facts)
	writeThisPC(&b, r.Facts)
	writeLANSnapshot(&b, r.Facts)

	switch {
	case len(r.BoxNow) > 0:
		section(&b, "speaker reports now")
		b.WriteString(strings.Join(r.BoxNow, "\n") + "\n")
	case r.BoxSkipped:
		section(&b, "speaker reports now")
		b.WriteString("not asked: neither agent port (8888, 17008) accepted a connection, see above\n")
	case r.BoxNowErr != "":
		probeBody, probeAdvice := splitAdvice(strings.TrimSpace(r.BoxNowErr))
		addAdvice(probeAdvice)
		section(&b, "speaker reports now")
		fmt.Fprintf(&b, "NOT REACHABLE (%s)\n", probeBody)
	}

	if r.SSHWatch != "" {
		section(&b, "install access (port 22) during the last unlock")
		b.WriteString(r.SSHWatch + "\n")
	}

	if r.History != "" {
		section(&b, "what the update did")
		// Same pass as the log tail below. The journal now carries the install
		// path's own lines, and those end in `err=` followed by whatever the
		// failing step said, which on the SSH branches is arbitrary stderr.
		// The diagnostic bundle has run this exact file through scrubPII since
		// #187/#197; the mailed report must not be the softer of the two.
		b.WriteString(scrubIdentities(r.History) + "\n")
	}

	if r.Facts.LogTail != "" {
		section(&b, "app log (recent lines, personal details removed)")
		// Scrubbed here as well as in appLogTailFor. This is the point where
		// the text actually leaves the app, so the guarantee holds no matter
		// who filled the field. scrubIdentities is scrubPII minus the IP
		// masking: the addresses stay, because showing the user their own
		// addresses is the point of the report, while the Windows account
		// name, the MAC, the Bose deviceID and the friendly name go.
		b.WriteString(scrubIdentities(r.Facts.LogTail) + "\n")
	}

	if r.BoxLog != "" {
		section(&b, "speaker's own log (last lines, personal details removed)")
		b.WriteString(scrubIdentities(r.BoxLog) + "\n")
	}

	advice = dropContradictedBlame(advice)
	// The speaker's own setup phase outranks every network verdict below it:
	// it is the one cause that explains total silence on a network that
	// demonstrably works, and every one of those paragraphs would send the
	// user after something that is not wrong.
	advice = applyBoxInSetupDiagnosis(advice, r)
	advice = applyReachedThisSession(advice, r)
	advice = applyIsolationDiagnosis(advice, r)
	advice = applyOffNetworkDiagnosis(advice, r)
	advice = applyOtherNetworkDiagnosis(advice, r)
	advice = applyRestartedNotBack(advice, r)
	advice = applyPCSideDiagnosis(advice, r)
	advice = applyRepeatedAttempts(advice, r)
	if len(advice) > 0 {
		section(&b, "what to try")
		for i, p := range advice {
			if i > 0 {
				b.WriteString("\n")
			}
			b.WriteString(p + "\n")
		}
	}

	b.WriteString("\nPlease send this text to str@sichtbar-app.de. Use the\n")
	b.WriteString("\"Save diagnostic logs\" button on this screen to write the diagnostic\n")
	b.WriteString("file, and attach that file to the same mail.\n")
	return b.String()
}

// dropContradictedBlame removes the firewall paragraph from the collected
// advice when the report also carries the paragraph that says the speaker
// answered.
//
// stripWrongBlame already makes this swap, but only inside the CLOSING PROBE's
// error. The failing step's own message carries its own copy of the firewall
// paragraph (reachabilityHint appends it to every transport error), and
// gathering all advice at the bottom of the report put the two side by side
// for the first time: "chase your firewall" immediately above "this is not
// your firewall, the speaker answered". Field report 2026-08-07 is the case
// that produced both at once, and the user chased a firewall for two days on
// the strength of the wrong one. The two can never both be right, and the one
// that says the speaker answered is the one with evidence behind it, so the
// other goes.
//
// Only that pair. The install preflight's not-reachable paragraph also
// mentions firewalls, but it is only ever printed when :22, :8090 AND :8091
// were all silent, which is not a case this contradiction can reach.
// applyIsolationDiagnosis leads the advice with the client-isolation cause and
// drops the generic firewall paragraph when the facts fit it: the speaker sits
// on THIS PC's subnet (it was discovered and shares the subnet) yet a ping to
// it, which no PC firewall can block, gets no answer. That is a Wi-Fi keeping
// its clients apart, not a firewall, and pointing at the firewall sent users
// chasing the wrong thing (Jens, #763). Only fires on the not-reachable phase,
// i.e. when :22, :8090 and :8091 were all silent.
// reachedThisSession reports whether the app's own log proves it reached the
// speaker earlier in the SAME run: an SSH login or a staged install. A firewall,
// a wrong subnet or client isolation would all have blocked that, so any of
// these markers makes the "not reachable / firewall / guest Wi-Fi / isolation"
// advice a false lead. Only strong SSH-install evidence counts: a bare
// "agent-not-up" can also mean the install never reached the box at all (wrong
// subnet), which IS a network problem and must keep the network advice.
//
// The markers have to be the lines that SUCCEEDED, spelled out in full. The
// earlier list matched on prefixes, and two of them ("install_str: ssh" and
// "repair_ssh") are prefixes of the FAILURE lines as well:
//
//	install_str: ssh handshake failed after retries
//	repair_ssh: ssh handshake failed
//
// So an install whose connection never came up was reported to the user as an
// install the app had run on the speaker. Christoph read that after two
// evenings of a dark SoundTouch 20 and concluded he had destroyed it
// (2026-09-14). A marker that can match a failure line is worse than none.
func reachedThisSession(r failureReport) bool {
	blob := r.History + "\n" + r.Facts.LogTail
	for _, s := range reachedMarkers {
		if strings.Contains(blob, s) {
			return true
		}
	}
	return false
}

// reachedMarkers are log lines that can only be written AFTER the app was
// inside the speaker, or after the speaker answered it. Each is a whole
// message, or the fixed start of one, and none of them is a prefix of a line
// that reports a failure.
//
// "SSH-staged install ran" is deliberately on the list even though its full
// line continues "but the agent did not come up in time": the staging did
// reach the box, and an agent that then failed to start is precisely the case
// this function exists to re-advise.
//
// The update path's lines are on it too. Without them an agent update that
// read the speaker's version, delivered the whole binary and then lost the
// speaker to its restart was reported as a firewall problem, on a PC that had
// just updated three other speakers (a Portable on v1.18.0, 2026-12-16).
var reachedMarkers = []string{
	"install_str: ssh ok",
	"install_str: SSH-staged install ran",
	"repair_ssh: staged install files",
	"repair_ssh: install ran",
	// otaorchestrate.go, written only after the speaker answered the
	// version read the push is held against.
	"before the push the speaker reports version ",
	// uploadrate.go; the failure line reads "upload failed via".
	"upload ok via ",
	// ota.go: the whole binary reached the speaker and its restart cut the
	// reply.
	"HTTP reply lost after the full binary uploaded",
	"full binary delivered, HTTP reply lost to the reboot",
	// ota.go: the speaker accepted the upload with a 200.
	"outcome: upload accepted",
}

// isUpdatePhase reports whether the report is for an agent update (the
// single-speaker "update", "update-all" and "update-all-engine"), not for an
// install, whose phases all start with "install".
func isUpdatePhase(phase string) bool {
	return strings.HasPrefix(phase, "update")
}

// applyReachedThisSession swaps the network-blame advice for the agent-did-not-
// come-back advice when the app provably reached the speaker this run (see
// reachedThisSession). It drops the firewall, not-reachable and isolation
// paragraphs so the report cannot both tell the user their network ran the
// install and that their network is the problem.
func applyReachedThisSession(advice []string, r failureReport) []string {
	if !reachedThisSession(r) {
		return advice
	}
	// A speaker that restarted mid-install already carries the paragraph that
	// says so. agentNotUpAdvice would contradict it ("after the install rebooted
	// it", when the install never got that far) and hand an ST20 owner stick
	// advice meant for an ST30 or Portable, so it is not added, and dropped if
	// something else brought it in.
	//
	// Between the two agent-not-up paragraphs, the one that sends the owner to
	// hours without power needs a restart STR knows of and a speaker that is
	// still not back (restartKnownAndNotBack). "install_str: ssh ok" proves the
	// app got in, not that the speaker ever restarted afterwards.
	//
	// An update is not an install: agentNotUpAdvice speaks of the install
	// that rebooted the speaker and its stick advice is install advice. An
	// update that delivered the new agent and then lost the speaker to the
	// restart that applies it gets the restart paragraph, which names the
	// cause (the restart, not the network) and the hours without power.
	lead := agentNotUpNoRestartAdvice
	if restartKnownAndNotBack(r) {
		lead = agentNotUpAdvice
		if isUpdatePhase(r.Phase) {
			lead = restartedNotBackAdvice
		}
	}
	if hasAdvice(advice, repairBoxRestartedAdvice) {
		lead = repairBoxRestartedAdvice
	}
	out := []string{lead}
	for _, p := range advice {
		if strings.HasPrefix(p, lead) || strings.HasPrefix(p, agentNotUpAdvice) || strings.HasPrefix(p, agentNotUpNoRestartAdvice) {
			continue
		}
		if strings.HasPrefix(p, restartedNotBackAdvice) {
			continue
		}
		if strings.HasPrefix(p, firewallAdvice) || strings.HasPrefix(p, notReachableAdvice) || strings.HasPrefix(p, isolationAdvice) {
			continue
		}
		// The VPN and Local Network paragraphs blame this PC's path to the
		// speaker just as the three above do, and that path demonstrably
		// worked.
		if isPCSideAdvice(p) {
			continue
		}
		out = append(out, p)
	}
	return out
}

// restartMarkers are log lines written when STR restarted the speaker or saw
// it restart: the install's own restart, the restart a running install's
// stopped agent gets back with, a restart under the running install, every
// :17000 "sys reboot" (the unlock's, the bootstrap's, the restore after a
// failed unlock), a restart the user asked for, the forced one after a stalled
// restart, and an accepted agent update (the agent restarts the speaker to
// apply it). Each is a whole message, never the prefix of a line that reports
// the restart request failing; restartFailedMarkers catches the one family
// that shares its start with a failure.
var restartMarkers = []string{
	"repair_ssh: install ran",
	"repair_ssh: restart sent after the install",
	"repair_ssh: restarting the speaker so the STR agent stopped for the install comes back",
	"repair_ssh: speaker restarted during the install",
	"stock URLs restored and the speaker restarted",
	// install_str's own line for the same restore, worded the other way round
	"restored stock URLs and restarted the speaker",
	"restored stock boseurls and rebooted after a failed unlock",
	"injection written and sys reboot sent",
	"envswitch injection written, sys reboot sent",
	"telnet-bootstrap: restarting the speaker onto the local responder",
	"accepted the restart command but never restarted; forcing the restart",
	"reboot: STR asked the speaker to restart (",
	"reboot: STR renamed the speaker to a name its firmware can handle and restarted it",
	"restart: the speaker was still on its old boot",
	"outcome: upload accepted",
	"(agent applying + rebooting)",
}

// restartFailedMarkers turn a restartMarkers hit on the same line back into
// "no restart": the request went out and the speaker did not take it.
var restartFailedMarkers = []string{
	"and the request failed",
	"and it refused",
}

// backMarkers are log lines that prove the speaker was up and answering: a
// restart logged before one of them is over, the speaker came back from it.
var backMarkers = []string{
	"install_str: ssh ok",
	"before the push the speaker reports version ",
	"repair_ssh: staged install files",
	"SSH opened stick-free via :17000",
	"install: OK",
	"install: confirmed late",
	"outcome: confirmed",
	"outcome: seen again by discovery",
}

// lineIsAboutHost reports whether a log line names host as its host field. The
// app log tail also carries the last lines about every other speaker, and a
// restart of the speaker in the next room is no evidence about this one. A
// bare substring test would let 192.0.2.1 match 192.0.2.10.
func lineIsAboutHost(line, host string) bool {
	if host == "" {
		return true
	}
	for _, key := range []string{"host=" + host, `host="` + host + `"`} {
		for i := 0; ; {
			j := strings.Index(line[i:], key)
			if j < 0 {
				break
			}
			end := i + j + len(key)
			if end == len(line) || line[end] == ' ' || line[end] == '\t' {
				return true
			}
			i = end
		}
	}
	return false
}

// restartPendingIn reports whether log, read top to bottom, shows a restart of
// host after the last sign of the speaker answering.
func restartPendingIn(log, host string) bool {
	restarted := false
	for _, line := range strings.Split(log, "\n") {
		if !lineIsAboutHost(line, host) {
			continue
		}
		if containsAny(line, backMarkers) {
			restarted = false
		}
		if containsAny(line, restartMarkers) && !containsAny(line, restartFailedMarkers) {
			restarted = true
		}
	}
	return restarted
}

func containsAny(s string, subs []string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

// speakerAnswersNow reports whether the report's own probes found the speaker
// up: its agent answered, or one of its ports accepted a connection. A speaker
// that hangs in its start after a restart answers on none of them.
func speakerAnswersNow(r failureReport) bool {
	if len(r.BoxNow) > 0 {
		return true
	}
	for _, p := range r.Facts.Ports {
		if p.Result == "open" {
			return true
		}
	}
	return false
}

// restartKnownAndNotBack is the condition for advising hours without power
// (Jens, 2026-11-26): some speakers hang in their start after any warm
// restart, and only hours without power free them, which is advice for an
// owner whose speaker STR knows it restarted and that is still not back, and
// for nobody else. The restart has to be in the app's own log, after the last
// line that shows the speaker answering; the app log is read when there is one
// because it carries the update journal's lines too, in order, and the journal
// alone only when the log tail is empty. "Not back" is the report's own probes
// finding nothing that answers.
func restartKnownAndNotBack(r failureReport) bool {
	log := r.Facts.LogTail
	if strings.TrimSpace(log) == "" {
		log = r.History
	}
	if speakerAnswersNow(r) {
		return false
	}
	if restartPendingIn(log, r.Host) {
		return true
	}
	// An app that was restarted since has a fresh log; the journal still
	// knows the install or update the speaker hung after (hungafterrestart.go).
	return stillOnTheNetwork(r.Facts) && journalRestartHung(r.History, r.Host, time.Now())
}

// hasAdvice reports whether one of the collected paragraphs is (or starts
// with) the given advice constant.
func hasAdvice(advice []string, known string) bool {
	for _, p := range advice {
		if strings.HasPrefix(p, known) {
			return true
		}
	}
	return false
}

// boxSetupSignature reports whether the speaker's own log tail carries the
// marks of a REAL out-of-box setup. The counters on /api/agent/version are the
// primary evidence, but they only exist on an agent new enough to keep them
// and only while the agent answers at all; the log tail is what an older or a
// briefly-silent speaker still gives up.
//
// What it deliberately does NOT match is "leave-setup: cleared". A one-shot
// SETUP_LEAVE at boot is the normal, permanent repair of #367's merely stuck
// source on an ST300 and an scm ST30 (cmd/agent/main.go, docs/FIRMWARE-NOTES),
// and the agent itself takes care to call that a different bug. Matching it
// would put "your speaker was busy with its own setup" in front of every
// genuinely firewalled ST300 owner and delete the firewall paragraph that was
// the right answer.
func boxSetupSignature(logTail string) bool {
	// The firmware's own AP warning, and the setup state STR now logs with
	// every clear: SETUP_AP_OOB (or any other SETUP_AP*) is a real setup
	// access point, unlike the SETUP_INACTIVE that a stuck source reports.
	for _, s := range []string{
		"the firmware raised its setup access point",
		"setupState=SETUP_AP",
	} {
		if strings.Contains(logTail, s) {
			return true
		}
	}
	// The gabbo source flip INTO setup, which a stuck source never shows: it
	// was already there when the agent came up.
	//
	// Both tokens on the SAME line. Tested against the whole tail they are two
	// unrelated log lines away from a false positive - any "source changed"
	// anywhere plus any "to=SETUP" anywhere - and this diagnosis DELETES the
	// firewall and reachability advice, so a false positive costs a genuinely
	// firewalled user the one paragraph that would have helped.
	for _, line := range strings.Split(logTail, "\n") {
		if strings.Contains(line, "source changed") && strings.Contains(line, "to=SETUP") {
			return true
		}
	}
	return false
}

// applyBoxInSetupDiagnosis leads the advice with the speaker's own setup phase
// and drops the paragraphs that blame the network for it.
//
// Both #873 reporters were told to look at their firewall and their Wi-Fi for
// a speaker that was busy running Bose's own out-of-box setup, on a network
// that had just carried a complete install to that same speaker. The firewall
// and not-reachable paragraphs are not merely unhelpful there, they are the
// wrong answer, and one reporter acted on them by pressing Install again,
// which produced a second and worse failure.
//
// Gated on FRESHNESS, never on the lifetime counter. boxSetupEpisodes counts
// for the whole life of the agent process and is never reset, so a speaker
// that had one episode at install time and has been up for three weeks still
// reports it; keying on that would strip the firewall and reachability
// paragraphs from every later failure on that box, which is this same wrong
// blame pointed the other way. The agent already ages the STATE out
// (webui.BoxSetup, 45 minutes), and that is the field to read.
func applyBoxInSetupDiagnosis(advice []string, r failureReport) []string {
	fresh := r.Facts.BoxSetupState == "active" || r.Facts.BoxSetupState == "recent"
	if !fresh && !boxSetupSignature(r.BoxLog) {
		return advice
	}
	out := []string{boxInSetupAdvice}
	for _, p := range advice {
		if strings.HasPrefix(p, firewallAdvice) || strings.HasPrefix(p, notReachableAdvice) {
			continue
		}
		out = append(out, p)
	}
	return out
}

// applyRestartedNotBack replaces the network verdicts when the speaker went
// silent because STR restarted it and it never came back: the app's own log
// has the restart (restartKnownAndNotBack), and before it the speaker answered
// this PC, so the Wi-Fi, the firewall and client isolation all let it through
// minutes earlier. A SoundTouch 300 owner was told to look for a guest network
// and AP isolation on 2026-12-08: the unlock had talked to his speaker over
// :17000, restored its settings and restarted it, and the third press of
// Install, past the three-minute grace, found it still dark. A speaker in a
// different subnet keeps that diagnosis, it is a real cause on its own, and so
// does a speaker in its own setup.
//
// Only for a speaker the app did NOT reach this run. One it reached (an
// install, or an update that read its version and delivered the binary) is
// applyReachedThisSession's, which leads with this same paragraph for an
// update whose restart the speaker did not come back from.
func applyRestartedNotBack(advice []string, r failureReport) []string {
	if !strings.Contains(r.Phase, "not-reachable") || reachedThisSession(r) || !restartKnownAndNotBack(r) {
		return advice
	}
	if speakerInOtherNetwork(r) || hasAdvice(advice, boxInSetupAdvice) {
		return advice
	}
	out := []string{restartedNotBackAdvice}
	for _, p := range advice {
		if strings.HasPrefix(p, firewallAdvice) || strings.HasPrefix(p, notReachableAdvice) ||
			strings.HasPrefix(p, isolationAdvice) || strings.HasPrefix(p, offNetworkLead) ||
			strings.HasPrefix(p, restartedNotBackAdvice) {
			continue
		}
		out = append(out, p)
	}
	return out
}

func applyIsolationDiagnosis(advice []string, r failureReport) []string {
	f := r.Facts
	isolated := strings.Contains(r.Phase, "not-reachable") &&
		f.SubnetKnown && f.SameSubnet && f.PingRan && !f.PingAlive &&
		!reachedThisSession(r) && !speakerOffTheNetwork(f)
	if !isolated {
		return advice
	}
	out := []string{isolationAdvice}
	for _, p := range advice {
		if strings.HasPrefix(p, firewallAdvice) || strings.HasPrefix(p, notReachableAdvice) {
			continue
		}
		out = append(out, p)
	}
	return out
}

func dropContradictedBlame(advice []string) []string {
	answered := false
	for _, p := range advice {
		if strings.HasPrefix(p, answeredNotSTRAdvice) {
			answered = true
			break
		}
	}
	if !answered {
		return advice
	}
	out := advice[:0:0]
	for _, p := range advice {
		// The VPN and Local Network paragraphs are the same blame in other
		// words: a speaker that answered was reached through this PC's VPN
		// and with this app's permissions.
		if strings.HasPrefix(p, firewallAdvice) || isPCSideAdvice(p) {
			continue
		}
		out = append(out, p)
	}
	return out
}

// factCol is the width of the left column every fact line shares. Wide enough
// for the longest port label, so the answers line up and the report can be
// read down its right-hand edge.
const factCol = 36

func writeNetworkFacts(b *strings.Builder, f installFacts) {
	if len(f.Ports) == 0 && !f.PingRan && !f.SubnetKnown {
		return
	}
	section(b, "network facts")
	fmt.Fprintf(b, "%-*s %s\n", factCol, "speaker address", f.Host)
	if f.PingRan {
		answer := "no reply"
		if f.PingAlive {
			answer = "answered"
		}
		fmt.Fprintf(b, "%-*s %s\n", factCol, "ping (ICMP)", answer)
	}
	if f.MACPrefix != "" {
		// An ARP entry with every TCP port silent is the signature of a
		// firewall or of Wi-Fi client isolation: something IS at that address
		// and answering at the Ethernet layer.
		fmt.Fprintf(b, "%-*s yes, hardware address starts %s\n", factCol, "ARP entry for the speaker", f.MACPrefix)
	} else if f.SubnetKnown && !f.SameSubnet {
		// The PC only keeps ARP entries for its own networks, so for an
		// address outside them "none" is the expected answer and says
		// nothing about whether the speaker is there.
		fmt.Fprintf(b, "%-*s none (expected: this PC only has entries for its own network)\n", factCol, "ARP entry for the speaker")
	} else {
		fmt.Fprintf(b, "%-*s none (nothing answered at that address)\n", factCol, "ARP entry for the speaker")
	}
	for _, p := range f.Ports {
		answer := p.Result
		if p.Detail != "" {
			answer += ", " + p.Detail
		}
		fmt.Fprintf(b, "%-*s %s\n", factCol, fmt.Sprintf("port %d, %s", p.Port, p.Label), answer)
	}
	if f.SubnetKnown {
		if f.SameSubnet {
			fmt.Fprintf(b, "%-*s yes, via %s\n", factCol, "same network as this PC", f.SubnetVia)
		} else {
			fmt.Fprintf(b, "%-*s NO, the speaker address is not in any network this PC is on\n",
				factCol, "same network as this PC")
		}
	}
}

func writeThisPC(b *strings.Builder, f installFacts) {
	if len(f.Ifaces) == 0 && f.Firewall == "" && f.Routes.SpeakerSrc == "" && f.VPN == nil {
		return
	}
	section(b, "this PC")
	for _, in := range f.Ifaces {
		state := "down"
		if in.Up {
			state = "up"
		}
		addr := in.CIDR
		if addr == "" {
			addr = "(no IPv4 address)"
		}
		fmt.Fprintf(b, "%-*s %-20s %s\n", factCol, in.Name, addr, state)
	}
	writeRouteFacts(b, f)
	if f.Firewall != "" {
		b.WriteString(f.Firewall + "\n")
	}
}

func writeLANSnapshot(b *strings.Builder, f installFacts) {
	if len(f.LAN) == 0 {
		return
	}
	section(b, "what ST Reborn can see on the network")
	for _, s := range f.LAN {
		kind := s.Kind
		if kind == "" {
			kind = "unknown"
		}
		line := fmt.Sprintf("%-16s %-12s %-8s %s", s.Host, s.Model, kind, s.Version)
		if s.Build != "" {
			line += " (build " + s.Build + ")"
		}
		if s.MissingSec > 0 {
			line += " [not answering" + offlineForText(s.MissingSec) + "]"
		} else if s.Offline {
			line += " [not answering right now]"
		}
		b.WriteString(strings.TrimRight(line, " ") + "\n")
	}
}

// stripWrongBlame rewrites the closing probe's advice when the rest of the
// report contradicts it.
//
// The probe that fills the "speaker reports now" line is a single request, and
// its advice is chosen from that request alone. When it times out, the user is
// told to go through their firewall and antivirus settings. That is the right
// advice for a speaker that never answers, and the wrong advice for the case
// this report was actually written for: field report 2026-08-07, where every
// line of the journal above it reads `status 400 ... body=""`. The speaker was
// answering all along, on the wrong port, and the closing probe simply happened
// to end in a timeout. The user chased a firewall for two days.
//
// So the whole attempt decides, not the last request: if anything in the error
// the update reported or in the journal shows the speaker returning an HTTP
// status, the firewall paragraph is replaced. A missing journal changes
// nothing, and a probe that already carries the right advice is left alone.
//
// This must keep running BEFORE splitAdvice peels the paragraphs out, or the
// swap decides nothing and the 2026-08-07 wrong-blame comes straight back.
//
// The VPN and macOS Local Network paragraphs (reachabilityHintFor) are swapped
// the same way. Each is replaced up to the end of its paragraph, because the
// VPN one carries the adapter's name after the constant.
func stripWrongBlame(probeErr error, errMsg, history string) error {
	if probeErr == nil {
		return probeErr
	}
	msg := probeErr.Error()
	blame := ""
	for _, k := range []string{firewallAdvice, vpnAdvice, macLocalNetworkAdvice} {
		if strings.Contains(msg, k) {
			blame = k
			break
		}
	}
	if blame == "" || !answeredNotSTR(errors.New(errMsg+"\n"+history)) {
		return probeErr
	}
	if blame == firewallAdvice {
		return errors.New(strings.Replace(msg, firewallAdvice, answeredNotSTRAdvice, 1))
	}
	start := strings.Index(msg, blame)
	end := len(msg)
	if i := strings.Index(msg[start:], "\n\n"); i >= 0 {
		end = start + i
	}
	return errors.New(msg[:start] + answeredNotSTRAdvice + msg[end:])
}

// speakerOffTheNetwork is the fingerprint of a speaker that is simply not
// there: nothing answered even at the Ethernet/Wi-Fi layer (no ARP entry) and
// no ping reply, while the speaker's own list entry is the sticky, greyed-out
// kind or absent. A speaker behind client isolation still shows up in the ARP
// table more often than not, and above all it is still seen LIVE by mDNS; a
// powered-off speaker, one that fell off the Wi-Fi, or one whose address
// changed shows neither. A SoundTouch 300 that had left the network was told
// to chase guest-network settings on the strength of its stale list entry
// (mail, 2026-09-06).
func speakerOffTheNetwork(f installFacts) bool {
	if !silentAtNetworkLayer(f) {
		return false
	}
	// Positive evidence only: a listed speaker that is currently missing its
	// probes. A speaker never seen at all (an address typed in by hand) keeps
	// the older verdicts, there is nothing to say it was ever here.
	return f.TargetSeen && f.TargetMissingSec > 0
}

// silentAtNetworkLayer is the facts half of speakerOffTheNetwork, shared with
// the speaker check (speakercheck.go): ping ran and got no reply, there is no
// ARP entry, and the address is on one of this PC's own networks.
func silentAtNetworkLayer(f installFacts) bool {
	if !f.PingRan || f.PingAlive || f.MACPrefix != "" {
		return false
	}
	// A missing ARP entry is evidence only for an address on one of this
	// PC's own networks: ARP never covers anything outside them. For a
	// speaker in a different network it is the expected answer, and calling
	// that speaker switched off sent a user after a power cable when the
	// problem was a second network (report 2026-11-01).
	// applyOtherNetworkDiagnosis owns that case.
	return !f.SubnetKnown || f.SameSubnet
}

// applyOffNetworkDiagnosis leads with the off-the-network steps when the facts
// fit that fingerprint, and drops the paragraphs that blame the firewall or
// the router for a speaker that is not on the network at all.
func applyOffNetworkDiagnosis(advice []string, r failureReport) []string {
	if !strings.Contains(r.Phase, "not-reachable") || reachedThisSession(r) || !speakerOffTheNetwork(r.Facts) {
		return advice
	}
	lead := fmt.Sprintf(offNetworkAdvice, lastSeenText(r.Facts))
	out := []string{lead}
	for _, p := range advice {
		if strings.HasPrefix(p, firewallAdvice) || strings.HasPrefix(p, notReachableAdvice) || strings.HasPrefix(p, isolationAdvice) {
			continue
		}
		out = append(out, p)
	}
	return out
}

// lastSeenText words the sticky entry's age for the advice.
//
// TargetMissingSec is the length of the miss streak, counted from the FIRST
// probe the speaker missed, not from its last answer (which came one probe
// interval earlier). So the sentence states the streak itself: "no answer for
// 91 s" is exactly what was measured, where "last answered 91 s ago" would be
// slightly too recent.
func lastSeenText(f installFacts) string {
	if f.TargetMissingSec > 0 {
		return "This PC has had no answer from the speaker" + offlineForText(f.TargetMissingSec) + "."
	}
	return "This PC saw the speaker earlier, but it has not answered since."
}

// offlineForText renders a miss streak as " for 3 min" / " for 2 h", empty
// when unknown.
func offlineForText(sec int) string {
	switch {
	case sec <= 0:
		return ""
	case sec < 120:
		return fmt.Sprintf(" for %d s", sec)
	case sec < 7200:
		return fmt.Sprintf(" for %d min", sec/60)
	default:
		return fmt.Sprintf(" for %d h", sec/3600)
	}
}

// applyRepeatedAttempts adds one line when the journal shows the same failure
// several times in a row: the user has been pressing the button again, and the
// report should say that repeating it changes nothing (seven identical
// preflight failures in thirteen minutes, 2026-09-06).
func applyRepeatedAttempts(advice []string, r failureReport) []string {
	n := 0
	for _, line := range strings.Split(r.History, "\n") {
		if strings.Contains(line, "FAILED") {
			n++
		}
	}
	if n < 3 {
		return advice
	}
	return append(advice, fmt.Sprintf(repeatedAttemptsAdvice, n))
}

// offNetworkAdvice is the closing paragraph for a speaker that is not on the
// network. %s carries the last-seen sentence.
const offNetworkAdvice = "Right now nothing at the speaker's address answers, not even at the network layer: no ping reply, and no entry for it in this PC's address table. %s That is a speaker that is off the network, not a firewall. Check in this order: 1. Is it powered and awake? Press its power button; the Wi-Fi light should be solid white. 2. Does the Bose SoundTouch app on your phone see it? If not, the speaker has lost your Wi-Fi: add it again with the Bose app (Add speaker), that still works without the Bose cloud. 3. Its address may have changed: press Refresh in the speaker list and install from the entry that appears. 4. Still nothing: unplug the speaker for ten seconds, plug it back in, wait two minutes, then refresh the list."

// speakerInOtherNetwork is the fingerprint of a speaker whose address lies
// outside every network this PC is on, with nothing to show the two networks
// are routed to each other: no ping reply (or no ping at all) and no answer
// from the speaker's agent.
func speakerInOtherNetwork(r failureReport) bool {
	return addressInOtherNetwork(r.Facts) && len(r.BoxNow) == 0
}

// addressInOtherNetwork is the facts half of speakerInOtherNetwork, shared
// with the speaker check (speakercheck.go): the address lies outside every
// network this PC is on, and no ping reply shows the two are routed.
func addressInOtherNetwork(f installFacts) bool {
	if !f.SubnetKnown || f.SameSubnet {
		return false
	}
	// Routed: the PC reaches that network, so the mismatch alone does not
	// explain the failure and the other verdicts keep the say.
	return !f.PingRan || !f.PingAlive
}

// applyOtherNetworkDiagnosis leads with the network mismatch when the
// speaker's address is in a different network than this PC. That is the cause
// to fix first: as long as it holds, no firewall setting, ping or address
// table entry can tell anything about the speaker, and the off-the-network
// steps that used to lead here told the user their speaker was switched off
// (report 2026-11-01: speaker 192.168.10.x, PC 192.168.178.x/24).
//
// Drops the firewall, not-reachable and isolation paragraphs, which all start
// from a speaker on the PC's own network, and leaves the speaker's own setup
// phase alone, since that one is reported by a speaker that answered.
func applyOtherNetworkDiagnosis(advice []string, r failureReport) []string {
	if !strings.Contains(r.Phase, "not-reachable") || reachedThisSession(r) || !speakerInOtherNetwork(r) {
		return advice
	}
	if hasAdvice(advice, boxInSetupAdvice) {
		return advice
	}
	lead := fmt.Sprintf(otherNetworkAdvice, r.Facts.Host, pcNetworksText(r.Facts.Ifaces))
	out := []string{lead}
	for _, p := range advice {
		if strings.HasPrefix(p, firewallAdvice) || strings.HasPrefix(p, notReachableAdvice) ||
			strings.HasPrefix(p, isolationAdvice) || strings.HasPrefix(p, offNetworkLead) {
			continue
		}
		out = append(out, p)
	}
	return out
}

// pcNetworksText names the networks this PC is on, as network address and
// interface ("192.168.178.0/24 on WLAN"), so the user can compare the two
// numbers side by side. Interfaces that are up come first; a PC with none up
// falls back to every interface with an address.
func pcNetworksText(ifaces []localIface) string {
	collect := func(upOnly bool) []string {
		var out []string
		for _, in := range ifaces {
			if upOnly && !in.Up {
				continue
			}
			_, ipnet, err := net.ParseCIDR(strings.TrimSpace(in.CIDR))
			if err != nil || ipnet.IP.To4() == nil {
				continue
			}
			out = append(out, ipnet.String()+" on "+in.Name)
		}
		return out
	}
	nets := collect(true)
	if len(nets) == 0 {
		nets = collect(false)
	}
	if len(nets) == 0 {
		return "the networks this PC is on"
	}
	return strings.Join(nets, ", ")
}

// offNetworkLead is the opening of offNetworkAdvice, the part before its
// format verb, so the paragraph can be recognised in the collected advice.
var offNetworkLead = offNetworkAdvice[:strings.Index(offNetworkAdvice, "%s")]

// otherNetworkAdvice is the closing paragraph for a speaker whose address is
// in a different network than this PC. %s are the speaker's address and this
// PC's network(s).
const otherNetworkAdvice = "The speaker has the address %s, which is in a different network than this PC (%s). This PC cannot reach a speaker in another network, so a missing ping reply or an empty address table entry is expected here and does not mean the speaker is switched off. A second network like this usually comes from a second router, a repeater or mesh unit that runs its own network, or a guest Wi-Fi. Check in this order: 1. Connect the speaker and this PC to the same Wi-Fi. For the speaker, use the Bose SoundTouch app on your phone (Add speaker, or the speaker's Wi-Fi settings); that still works without the Bose cloud. 2. Press Refresh in the speaker list and install from the entry that appears with an address in this PC's network. 3. If the Bose app does not see the speaker at all, check it is powered and awake: press its power button; the Wi-Fi light should be solid white. 4. Still nothing: unplug the speaker for ten seconds, plug it back in, wait two minutes, then refresh the list."

// repeatedAttemptsAdvice closes a report whose journal shows the same failure
// again and again. %d is the count.
const repeatedAttemptsAdvice = "The journal above shows %d failed attempts in a row with the same result. Pressing Install again without changing anything gives the same answer; work through the steps above first."

// boxOwnLogTail fetches the speaker's debug state and returns the lines a
// failure report needs: why it last exited, the tail of its setup log, and the
// tail of its live agent log. Empty on any error; a report is never held up
// for it.
// Raw on purpose: the report runs scrubIdentities over this, which keeps
// the addresses, because showing the user their own addresses is the point
// of the report. A masked payload would blank exactly the values it exists
// to display.
func (a *App) boxOwnLogTail(host string, port int) string {
	resp, err := a.boxDoTimeout(host, port, http.MethodGet, "/api/debug/state?raw=1", "", "", 8*time.Second)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	var st map[string]any
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&st); err != nil {
		return ""
	}
	var b strings.Builder
	if le, ok := st["last_exit"].(map[string]any); ok {
		if why, ok := le["bootReason"].(string); ok && why != "" {
			fmt.Fprintf(&b, "last exit: %s\n", why)
		}
	}
	for _, part := range []struct {
		key, title string
		n          int
	}{
		{"setup_log", "setup log", 20},
		{"boot_log", "boot log", 8},
		{"agent_log_tail", "agent log", 40},
	} {
		txt, _ := st[part.key].(string)
		lines := tailLines(txt, part.n)
		if len(lines) == 0 {
			continue
		}
		fmt.Fprintf(&b, "-- %s --\n%s\n", part.title, strings.Join(lines, "\n"))
	}
	return strings.TrimRight(b.String(), "\n")
}

// tailLines returns the last n non-empty lines of a text.
func tailLines(s string, n int) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if strings.TrimSpace(l) != "" {
			out = append(out, strings.TrimRight(l, "\r"))
		}
	}
	if len(out) > n {
		out = out[len(out)-n:]
	}
	return out
}
