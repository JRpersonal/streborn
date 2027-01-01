// In-app STR installer: runs install.sh on a stock Bose SoundTouch
// over SSH, reboots the box, and waits for the STR agent to come
// up on port 8888. Replaces the manual PowerShell wizard step for
// end users who only ever touch the desktop app.
//
// Auth: passwordless root. Bose's stock firmware ships /etc/shadow
// with an empty password hash for root and the default sshd config
// accepts it as long as the remote_services marker is present on
// /media/sda1 (which our stick provisioning writes). No key, no
// password, no UAC.

package main

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/JRpersonal/streborn/sticksetup"
	wailsrt "github.com/wailsapp/wails/v2/pkg/runtime"
	"streborn-app/agentbin"
)

// InstallResult is the JSON-serialisable outcome of an STR install
// attempt. The frontend uses Step to drive live progress and OK +
// Message for the final state.
type InstallResult struct {
	Step string `json:"step"`
	// Code is a stable machine-readable failure class the frontend maps to a
	// localized, step-by-step help checklist (see setup.help.* in the i18n
	// bundles). Empty on success. Distinct from Step (which tracks progress)
	// and Message (the human sentence): Code never changes wording, so the UI
	// can key help text off it across all 11 languages.
	Code     string `json:"code"`
	OK       bool   `json:"ok"`
	Message  string `json:"message"`
	Log      string `json:"log"`
	Firmware string `json:"firmware"` // Bose firmware read from :8090/info, for diagnostics
	// The speaker identity read with Firmware. The firmware update guide on the
	// failure screen needs it to pick Bose's file, and by then the speaker may
	// be rebooting and not answer.
	Model      string `json:"model"`
	ModuleType string `json:"moduleType"`
	Variant    string `json:"variant"`
}

// stickProbePaths are the candidate mount paths checked for the STR
// install.sh on the box. Bose's udev rule normally lands USB sticks
// at /media/sda1 across every model we have observed (ST10
// micro-USB, ST20/30 USB-A — same /etc/udev/scripts/mount.sh), but
// the list is intentionally broad so we never give up on a firmware
// variant that numbers or names mountpoints differently. Probed in
// order: the most common slot first.
var stickProbePaths = []string{
	"/media/sda1", "/media/sdb1", "/media/sdc1", "/media/sdd1",
	"/media/usb", "/media/usb0", "/media/usb1",
	"/media/usbhd-sda1", "/media/usbhd-sdb1",
	"/mnt/usb", "/mnt/usb0", "/mnt/usb1", "/mnt/sda1", "/mnt/sdb1",
	"/run/media/sda1", "/run/media/sdb1",
}

// InstallSTROnBox runs the full install on a box that has a freshly
// provisioned STR stick mounted somewhere under /media or /mnt.
// Steps:
//  1. probe SSH and locate install.sh on the stick
//  2. run "sh <stick>/install.sh install"
//  3. reboot the box
//  4. poll port 8888 for the STR agent, model-aware: 240 s for Series-I /
//     BCO (Portable) and unknown models, 180 s for Series-II (ST10/20/30
//     classic). On timeout, if SSH is still open, reboot once and retry;
//     otherwise return model-specific recovery guidance.
//
// Caller passes the box's home-LAN IP and its model (from discovery, may be
// empty). Returns a step-tagged result even on failure so the UI can show the
// user where it stopped, and captures SSH stderr into res.Log so the user can
// see the actual failure reason instead of an opaque exit code.
func (a *App) InstallSTROnBox(host, model string) (InstallResult, error) {
	// The OTA journal is the only record of an attempt that survives the app
	// being restarted, and the failure report prints it under "what the update
	// did". Until now nothing in the install path ever wrote to it (every one
	// of the recordOTA call sites was in the update path), so that section was
	// empty for every install failure, which is the exact case the report is
	// most often sent for. Three lines per install: it is written once per
	// user-initiated install, so it costs the box nothing and this PC a few
	// bytes.
	a.recordOTA(host, "install: started (model="+model+")")
	// The level the speaker plays at, before the install restarts it: put
	// back afterwards like after an update (otavolume.go).
	volBefore, volErr := a.readSpeakerVolume(host)
	res, err := a.installSTROnBox(host, model)
	switch {
	case err == nil && (res.Code == installCodeUpdateFinishing || res.Code == installCodeSTRRunning):
		// Not a failure: the guard stopped the install before it touched the
		// speaker (install_guard.go). Worded apart from FAILED so the failure
		// report does not count it as a failed attempt.
		a.recordOTA(host, "install: REFUSED code="+res.Code+" (nothing was changed on the speaker)")
	case err != nil:
		a.recordOTA(host, "install: FAILED step="+res.Step+" code="+res.Code+" err="+err.Error())
	case !res.OK && res.Code == speakerNotBackCode:
		// Not a proven failure: the install ran, the speaker just was not
		// back on the network when the wait budget ran out. The background
		// re-check appends the verdict (installwait.go). Worded apart from
		// FAILED so the failure report does not count it as one more identical
		// failed attempt.
		a.recordOTA(host, "install: UNCONFIRMED step="+res.Step+" code="+res.Code+" (the install ran; the speaker was not back on the network when the wait budget ran out)")
	case !res.OK:
		a.recordOTA(host, "install: FAILED step="+res.Step+" code="+res.Code)
	default:
		a.recordOTA(host, "install: OK (step="+res.Step+")")
		// Pin the box as STR through its post-install reboot, exactly as the OTA
		// path does (notePostOTA). Install ends by rebooting the box, and its
		// stock Bose :8090 answers before the STR agent binds its port, so the
		// first discovery cycle after a reinstall would classify it "stock /
		// Ready for STR"; with an earlier uninstall having cleared the deviceID
		// identity memory, nothing corrects it until an mDNS or probeSTR sighting
		// eventually lands, so a freshly reinstalled box was offered for reinstall
		// for 30+ minutes (#825). This case is reached ONLY when installSTROnBox
		// returned err==nil AND res.OK==true, which every success path sets only
		// after waitForAgent confirmed the agent is up, so the pin never fires on
		// a failed or agent-not-up install. The pin is IP-keyed and bounded to
		// otaRebootGrace (4 min), so a box that genuinely cannot be reached as STR
		// self-corrects rather than being masked durably.
		a.notePostOTA(host)
		// The preset keys an earlier removal kept on this PC go back now
		// (#882): the fresh agent starts with an empty store, and the firmware
		// still shows the old keys, which cannot play. Synchronous and short
		// (a probe, one read, at most six writes, one sync) so the count can
		// be part of the result the user reads; a box with nothing kept costs
		// one file lookup. See preset_stash.go.
		if n := a.restorePresetStashAfterInstall(host); n > 0 {
			res.Message += fmt.Sprintf(" %d preset keys from before the removal were put back onto the speaker.", n)
		}
		// Last step, the same one the update flow ends with: the network
		// install does not carry the Spotify engine onto the speaker itself,
		// so verify it and push it when it is missing (installengine.go).
		if why := a.ensureEngineAfterInstall(host); why != "" {
			res.Message += " Spotify could not be set up yet (" + why + "); updating the speaker once delivers it."
		}
		// The install restarted the speaker, which can bring it back at the
		// level its firmware stored instead of the one it played at.
		var before *speakerVolume
		if volErr == nil {
			before = &volBefore
		}
		if line := a.volumeKeeper().keep(host, 8888, before, volErr); line != "" {
			a.recordOTA(host, "install: "+line)
		}
	}
	return res, err
}

// installSTROnBox is InstallSTROnBox's body; the exported name is the journal
// wrapper above so no return path can forget to record its outcome.
func (a *App) installSTROnBox(host, model string) (InstallResult, error) {
	r := &installRun{host: host, model: model, res: InstallResult{Step: "start"}}
	if host == "" {
		return r.res, fmt.Errorf("host is required")
	}
	// One writer per speaker, see boxbusy.go: two installs racing each other
	// corrupted the atomic write and cost a donor twenty minutes of reboots.
	release, busyErr := writesInFlight.claim(host, "an install")
	if busyErr != nil {
		r.res.Step = "busy"
		r.res.Message = busyErr.Error()
		return r.res, busyErr
	}
	defer release()
	a.logger.Info("install_str: starting", "host", host, "model", model)
	// The guard, before ANYTHING below touches the speaker (the firmware read
	// already writes its language and clock, the preflight may unlock and
	// restart it) and before the unfinished-update memo is cleared: an update
	// from this app still finishing on the speaker, or an STR agent already
	// answering there, ends the install here (install_guard.go, field case
	// 2026-10-21).
	if a.installRefusedSTRRunning(r, "start") || a.installHeldByOTA(r) {
		return r.res, r.err
	}
	// A speaker STR was removed from earlier in this session is being set up
	// again: lift the "being removed" mark so the post-install engine delivery
	// is not skipped (see App.uninstalling).
	a.uninstalling.Delete(host)
	// A fresh install supersedes any unfinished-update memo for this speaker:
	// the install delivers the engine itself, and a stale memo from an
	// earlier update would otherwise nag right after it (Discussion #871).
	a.ClearUpdateIntent(host, 0)
	a.installStart = time.Now()
	a.installPhase = ""
	// Cleared once per INSTALL, not once per wait. One install can call
	// waitForAgent several times (repair, then reboot-and-retry), and clearing
	// it per wait threw away a setup episode the first wait had seen: an
	// episode lasts about a quarter of an hour and outlives every retry inside
	// it, so the later wait would go on to report the silence it causes as a
	// hard failure.
	a.installSawSetup = false
	defer func() { a.installPhase = ""; a.installMargeHits = nil }()

	// The steps, top to bottom. Each one finishes the install (true) or hands
	// over to the next; the result and the error to return with it live in r.
	a.installReadFirmware(r)
	if a.installPreflight(r) {
		return r.res, r.err
	}
	if a.installHandshake(r) {
		return r.res, r.err
	}
	if a.installProbeStick(r) {
		return r.res, r.err
	}
	// Step 1c: wait for the box's boot-time CPU storm to subside before
	// launching install.sh. Driven by the actual load average, not a blind
	// timer (see waitForBoxLoad); capped so a permanently busy box still gets
	// its install attempt. Emits live progress so the UI can show "reachable
	// but still finishing boot" instead of a frozen screen.
	r.res.Step = "settle"
	a.waitForBoxLoad(host, model)
	// Asked again right before install.sh writes the boot scripts: the stick
	// probe and the load settle can take minutes, and an agent that was still
	// starting when the install began (the field case's came up 27 seconds in)
	// answers by now. Two writers on the boot path is what this prevents.
	if a.installRefusedSTRRunning(r, "before install.sh") {
		return r.res, r.err
	}
	if a.installRunScript(r) {
		return r.res, r.err
	}
	a.installRestartAndWait(r)
	return r.res, r.err
}

// installRun is the state one install carries from step to step: the host
// and model it was started for, the result being built and the error to
// return with it, the firmware facts the preflight needs, and the stick
// path the probe found. The step bodies are installSTROnBox's former body,
// moved; each starts by naming the fields it reads the way that body did.
type installRun struct {
	host, model string
	res         InstallResult
	err         error
	// fwNote is the outdated-firmware sentence, empty on current firmware;
	// see withFW. fwTooOldForUnlock stops the stick-free unlock before it
	// reboots a speaker it cannot open, and noStick picks advice without the
	// USB stick for the models that never read one at boot.
	fwNote            string
	fwTooOldForUnlock bool
	// fwBooting: /info answered, but with neither model nor firmware, for the
	// whole settle wait. The speaker is still starting up, and what it runs is
	// unknown, so the unlock (which restarts it twice) must not run.
	fwBooting bool
	noStick   bool
	stickPath string
}

// Every message this function can end on gets the firmware note, and that
// deliberately includes the ones that report SUCCESS. An install can run to
// the end on a speaker whose firmware is years old and leave it unusable
// afterwards: an scm/spotty SoundTouch 20 on 14.0.15 took the whole install,
// answered "install: OK", and then boot-looped into recovery, while the app
// had read "outdated=true" off the speaker minutes earlier and said nothing
// because that path had ended in success (#854).
//
// It used to be appended only in the late branches, all of them past a
// successful SSH handshake, so a box that failed the PREFLIGHT never
// mentioned its firmware at all. That is the exact case where it matters most: a SoundTouch 30 on
// firmware 10.0.11 (2015) failed the stick-free unlock three times, and the
// user was told each time that a firewall or the wrong Wi-Fi was the likely
// cause. He turned his firewall off for nothing while the app had read
// "outdated=true" from the speaker seconds earlier and kept it to itself
// (field report 2026-08-04).
func (r *installRun) withFW(msg string) string { return msg + r.fwNote }

// installReadFirmware reads the speaker's Bose firmware and identity into
// the result and sets the firmware facts the preflight keys on, then sets
// the speaker's language and clock when its own setup left them unset.
func (a *App) installReadFirmware(r *installRun) {
	res, host, model := &r.res, r.host, r.model
	// Read the box firmware (Bose :8090/info, reachable on stock and STR boxes)
	// up front so it lands in the result and the logs. An old firmware is a
	// candidate cause when a box never brings up the agent, so capturing it here
	// lets us confirm or rule it out, and warn the user to update (#114).
	fwNote := ""
	// What /info said, kept for the preflight below: fwTooOldForUnlock stops
	// the stick-free unlock before it reboots a speaker it cannot open, and
	// noStick picks advice without the USB stick for the models that never
	// read one at boot. The model the frontend passed in is folded into
	// noStick too, because a very old firmware can report no moduleType or
	// variant at all (the 2.1.51 Wave of 2026-10-22 reported neither).
	fwTooOldForUnlock := false
	noStick := neverReadsStickAtBoot(model, "")
	policy := a.installPolicy()
	fw, ferr, booting := settledFirmware(a.appCtx(), func() (FirmwareInfo, error) { return a.GetBoxFirmware(host) },
		policy.firmwareSettle, policy.firmwarePoll)
	if booting {
		a.logger.Warn("install_str: the speaker answers /info but names neither its model nor its firmware, it is still starting up",
			"host", host, "waited", policy.firmwareSettle)
	}
	r.fwBooting = booting
	if ferr == nil && fw.Reachable {
		fwTooOldForUnlock = firmwareTooOldForInstall(fw)
		if !fwTooOldForUnlock && fw.Short != "" {
			// Updated since an earlier attempt stopped at firmware-too-old:
			// the USB stick section may write STR's files again.
			forgetFirmwareTooOld(host)
		}
		noStick = noStick || neverReadsStickAtBoot(fw.Model, fw.Variant)
		res.Firmware = fw.Short
		res.Model, res.ModuleType, res.Variant = fw.Model, fw.ModuleType, fw.Variant
		a.logger.Info("install_str: box firmware", "host", host, "model", fw.Model,
			"firmware", fw.Firmware, "moduleType", fw.ModuleType, "variant", fw.Variant, "outdated", fw.Outdated)
		if fw.Outdated && fw.Short != "" {
			// NOT "update it in the SoundTouch app". That was this note's advice
			// until 2026-08-10 and it is a dead end: the app delivered firmware
			// from the Bose cloud, and the cloud is gone. A SoundTouch 30 owner
			// on 10.0.11 followed it for a week, went through the community
			// downgrade guide as well, and his speaker never moved off the 2015
			// firmware, because the one route that still works was never named.
			// It also does NOT point at the Firmware section in the speaker
			// settings, which is where this note sent people from 2026-08-10
			// until 2026-09-25. That section does carry the steps and the link,
			// and a speaker without STR on it can never open it: the settings
			// pane short-circuits a stock box to an empty state with a Setup
			// button. Every owner who gets this note has exactly such a box, so
			// the signpost pointed at a room only the unaffected can enter.
			// Until 2026-10-10 it named "Bose's USB update tool" on
			// btu.bose.com, which is not Bose's procedure either: Bose's
			// support articles upload the update file to the speaker's own
			// :17008/update.html page. The note now carries Bose's direct
			// download for this speaker, and the setup screen renders the
			// step-by-step firmware update guide beside it (fwguide.js).
			guide := firmwareGuideFor(a.appCtx(), fw.Model, fw.ModuleType, fw.Variant, fw.Firmware)
			fwNote = firmwareTooOldNote(fw.Short, guide.Files)
		}
	}
	r.fwNote, r.fwTooOldForUnlock, r.noStick = fwNote, fwTooOldForUnlock, noStick
	a.ensureSpeakerLanguage(host)
	a.ensureSpeakerClock(host)
}

// installPreflight is step 0a: with :22 TCP-closed, tell the cases apart
// that need no unlock (already installed, firmware too old, still booting
// from our own restart) before installUnlockOrAdvise tries the stick-free
// unlock. Returns true when the install ends here.
func (a *App) installPreflight(r *installRun) bool {
	res, host := &r.res, r.host
	withFW, fwTooOldForUnlock, noStick := r.withFW, r.fwTooOldForUnlock, r.noStick
	// Step 0a: preflight TCP reachability on the SSH port. SSH failing with a
	// bare "exit status 255" and no stderr is the opaque error users hit when
	// the box is simply not reachable (wrong/disconnected network, mid-reboot,
	// not yet onboarded to Wi-Fi). Reported on ST10.
	// Checking :22 first lets us return a human instruction instead of the
	// raw SSH exit code.
	res.Step = "preflight"
	if !tcpReachable(host, 22, 4*time.Second) {
		// :22 closed does NOT necessarily mean the box is off the network.
		// Bose only opens sshd while the box boots with the stick inserted
		// (the remote_services marker), so a fully-onboarded box that is
		// reachable on its Bose REST port (:8090) but has :22 closed is the
		// "install window closed" case, not a network problem. An's
		// ST10 diagnostic (06.06.) showed exactly this: 8090 reachable,
		// SSH not. Probe the Bose port so we can tell the two apart and give
		// an instruction the user can actually act on, instead of wrongly
		// blaming the network.
		if tcpReachable(host, 8888, 3*time.Second) {
			res.Code = "already-installed"
			res.Message = withFW("The speaker at "+host+" already answers on the STR agent port (8888), "+
				"so it looks like STR is installed already.") + "\n\n" + stickAdviceFor(noStick, alreadyInstalledAdvice, alreadyInstalledNoStickAdvice)
			a.logger.Warn("install_str: preflight, :22 closed but :8888 up (already installed?)", "host", host)
			return true
		}
		// A firmware far behind 27.0.6 never opened SSH through the stick-free
		// unlock in any report this project has, and every failed unlock costs
		// the speaker two restarts (the unlock's own, then the one that puts its
		// stock settings back). A Wave on 2.1.51 went through seven attempts and
		// about twelve restarts in 26 minutes with no chance of success
		// (2026-10-22); an ST30 on 10.0.11 failed three (2026-08-04). Stop here,
		// before anything is written to or restarted on the speaker, and send the
		// owner to the firmware update, which is the one route that works.
		// SSH already open (step 0b onwards) is NOT blocked: that box needs no
		// unlock, and the firmware note travels with its result anyway.
		if fwTooOldForUnlock {
			res.Code = "firmware-too-old"
			res.Message = withFW("The speaker at "+host+" runs Bose firmware "+res.Firmware+
				", which is too old for the install over the network.") + "\n\n" + firmwareFirstAdvice + firmwareLadderNote(res.Model, res.ModuleType, res.Variant, res.Firmware)
			a.logger.Warn("install_str: preflight, firmware too old for the stick-free :17000 unlock; not touching the speaker",
				"host", host, "firmware", res.Firmware, "model", res.Model)
			// The USB stick section of the same wizard must not write STR's
			// files for this speaker next (StickInstallFirmwareGate).
			a.rememberFirmwareTooOld(host, fwTooOldVerdict{firmware: res.Firmware, model: res.Model, moduleType: res.ModuleType, variant: res.Variant})
			return true
		}
		// A speaker that answers /info with neither a model nor a firmware is
		// still starting up, and nothing says its firmware is new enough for
		// the unlock. A SoundTouch 20 on 9.0.41 (2015), freshly back from a
		// USB update attempt, answered exactly that at the moment its owner
		// pressed Install (2026-11-04); the unlock ran on it, restarted it
		// twice and could not open it, while the attempt before, a few
		// minutes earlier, had read 9.0.41 and stopped at firmware-too-old.
		if r.fwBooting {
			res.Code = "speaker-starting"
			res.Message = withFW("The speaker at "+host+" is still starting up: it answers, but does not say yet which model it is or which firmware it runs.") +
				"\n\n" + speakerStartingAdvice
			a.logger.Warn("install_str: preflight, speaker still starting up and its firmware unknown; not unlocking", "host", host)
			return true
		}
		// Our own unlock attempt restarted this speaker moments ago (an earlier
		// press of Install). It is still booting, so :22 is closed for that
		// reason alone, and running the unlock again would only restart it a
		// third time. Report the restart instead of starting another round.
		if since, ok := recentUnlockReboot(host); ok {
			// markUnlockReboot dates this from the restart that was actually sent,
			// so `since` already counts from the restart, not from when that
			// attempt finished watching.
			res.Code = "restarting-after-unlock"
			res.Message = withFW("ST Reborn restarted this speaker "+since.Round(time.Second).String()+" ago after the last install attempt, and it may still be starting up.") +
				"\n\n" + stickAdviceFor(noStick, restartingAfterUnlockAdvice, restartingAfterUnlockNoStickAdvice)
			a.logger.Warn("install_str: preflight, speaker still booting from our own post-unlock restart in an earlier attempt; not unlocking again",
				"host", host, "since", since.Round(time.Second))
			return true
		}
		// On the speaker's own setup Wi-Fi the unlock cannot finish: it restarts
		// the speaker, which drops this computer off that network. A SoundTouch
		// 20 that had lost its home Wi-Fi was sent to the USB stick after five
		// minutes of that (2026-12-27).
		if a.onSetupWiFi(host) {
			res.Code = speakerSetupWiFiCode
			res.Message = withFW("The speaker is not on your home Wi-Fi. It is sending its own setup Wi-Fi, and this computer is connected to that. The install was not started.") +
				"\n\n" + speakerSetupWiFiAdvice
			a.logger.Warn("install_str: preflight, the speaker is on its own setup Wi-Fi; not unlocking", "host", host)
			return true
		}
		return a.installUnlockOrAdvise(r)
	}
	return false
}

// installUnlockOrAdvise is the rest of step 0a: the stick-free :17000 unlock
// and, when it did not open SSH, the advice tailored to what the speaker is
// still answering on. Always ends the install.
func (a *App) installUnlockOrAdvise(r *installRun) bool {
	res, host, model := &r.res, r.host, r.model
	withFW, fwNote, noStick := r.withFW, r.fwNote, r.noStick
	// Set when the failed stick-free unlock restarted the speaker: the
	// reachability probes below then measure a booting speaker, not the network.
	restartSent := false
	// :22 closed but on the LAN (Bose :8090 up): the install window is shut
	// because the box did not boot with the stick. That is the SoundTouch 300
	// (which does not read the stick at boot) and some stubborn ST30 units.
	// Stick-free unlock: if the :17000 setup shell is open we can open SSH
	// WITHOUT a stick by injecting the remote_services/sshd payload into the
	// box cloud URLs (gesellix #471/#519), reboot to fire it, then push STR
	// over SSH. This is the path that converts a SoundTouch 300 / Portable /
	// SA-4 - none of which reliably read the stick at boot - with no stick or
	// adapter. See telnet_enable_ssh.go for the mechanism and the factory-reset
	// caveat (there the stick stays the reliable fallback).
	// unlockOutcome says what actually happened on :17000, for the logs
	// below: they used to claim "the unlock did not open SSH" even when
	// :17000 was closed and no unlock had run at all.
	unlockOutcome := "not attempted, :17000 setup port closed"
	// One stick-free unlock path covers every box: enableSSHViaTelnet seeds a
	// throwaway marge account (unlockAccountID) so even a factory-fresh box
	// with an empty margeAccountUUID runs the marge check the injection rides
	// on, then injects, reboots and waits for :22. This replaced an earlier
	// residual-UUID probe that diverted no-account boxes (every fresh Portable)
	// to a local-responder bootstrap that needed inbound LAN reachability and
	// never fired on taigan; seeding the account is firewall-free and opened
	// :22 on the Portable live. The rung itself (port probe, unlock, stock
	// URL restore on both outcomes) is ensureSSHOpen, shared with the OTA and
	// the uninstall; rememberReboot feeds the recentUnlockReboot check above.
	unlockStart := time.Now()
	opened, tlog, unlockErr := a.ensureSSHOpen(host, model, sshUnlockOptions{tag: "install_str", phase: "access", rememberReboot: true, bootstrapIfNoAccount: true})
	switch {
	case opened:
		a.logger.Info("install_str: SSH opened stick-free via :17000; installing STR over SSH", "host", host)
		// Restore stock cloud URLs while :17000 is still the plain Bose TAP
		// (STR's install may REDIRECT :17008 afterwards). Best-effort: a
		// restore that failed is unlockErr here.
		resetErr := unlockErr
		a.emitPhase("copy")
		plan := repairPlan{
			site:             "stick-free unlock",
			keepRepairResult: true,
			notUpMsg:         "STR was installed over the network, but the speaker did not bring up the STR agent on port 8888 in time. It may still be rebooting; refresh the speaker list in a minute.",
		}
		if resetErr != nil {
			plan.successNote = " Note: the speaker's cloud URLs could not be fully restored automatically; if online radio or presets misbehave, reinstall once from a USB stick to reset them."
		}
		// RepairInstallViaSSH reboots and returns before the agent is up. The
		// helper waits for :8888 so the OTA path returns OK only once STR is
		// actually running - the frontend then immediately writes the Wi-Fi
		// profile.
		instRes, _, instErr := a.repairAndAwaitAgent(*res, host, model, fwNote, plan)
		r.res, r.err = instRes, instErr
		return true
	case errors.Is(unlockErr, errSetupPortClosed):
		a.logger.Info("install_str: :17000 setup port closed; no stick-free unlock attempted", "host", host)
	default:
		// The unlock did not open SSH. It may have written a dead .invalid
		// injection URL into the box config; ensureSSHOpen restored stock URLs
		// and rebooted so the box is never left marge-checking a dead host,
		// which would also defeat STR's later streaming.bose.com interception
		// on a subsequent stick install. Best-effort.
		res.Log = tlog
		// Only a restart that actually went out over :17000 counts. The
		// "restarting" advice below tells the owner to leave a speaker that
		// stays dark without power for hours, which is true only after a
		// restart STR knows of (Jens, 2026-11-26). An unlock whose :17000
		// connection broke before any "sys reboot" left the speaker running,
		// so the reachability probes below are measuring it as it is.
		restartSent = tapRebootSentSince(host, unlockStart)
		if unlockRestarted(unlockErr, restartSent) {
			unlockOutcome = "unlock ran but did not open SSH; stock URLs restored and speaker restarted"
			a.logger.Info("install_str: :17000 stick-free unlock did not open SSH; restored stock URLs and restarted the speaker", "host", host)
		} else {
			unlockOutcome = "unlock ran but did not open SSH; no restart seen at its end"
			a.logger.Info("install_str: :17000 stick-free unlock did not open SSH and no restart was seen at its end", "host", host)
		}
	}

	// The box did not boot with a stick (:22 closed) and the stick-free unlock
	// did not open SSH. Tell the user what to do, tailored to what the box is
	// still answering on.
	// unlockResult decides which result it is, and in which order.
	code, unlockAdvice := unlockResult(unlockErr, restartSent, func() bool { return tcpReachable(host, 8090, 3*time.Second) }, model)
	// The speaker refused the stand-in account itself, before and after a
	// restart onto this PC's responder, and never called it. That is a speaker
	// reset and never set up again (a Wave IV, five installs across four
	// releases, 2026-11-18 to 11-23): no firewall, no stick and no second press
	// changes it, one setup in Bose's own SoundTouch app does.
	if code == "speaker-not-set-up" {
		res.Code = "speaker-not-set-up"
		res.Message = withFW("The speaker turned down ST Reborn's stand-in account itself (Bose error 1038) and never contacted this PC. "+
			"A speaker does that when it was reset and never set up again. ST Reborn put its original settings back and restarted it.") +
			"\n\n" + speakerNotSetUpAdvice
		a.logger.Warn("install_str: the speaker refused the stand-in account itself; sending the owner to one setup in the Bose SoundTouch app", "host", host, "unlock", unlockOutcome)
		return true
	}
	// The unlock ran, could not put the speaker's own settings back, and so was
	// NOT allowed to restart it. Its settings are not restored; tell the truth
	// and say what to do, instead of the restored-and-restarted message that the
	// other failed-unlock branches give (M4).
	if code == "restore-failed" {
		res.Code = "restore-failed"
		res.Message = withFW("The speaker did not open its install access, and ST Reborn could not confirm that its original cloud addresses are back. "+
			"So it left the speaker running and did not restart it after that.") +
			"\n\n" + stickAdviceFor(noStick, restoreFailedAdvice, restoreFailedNoStickAdvice)
		a.logger.Warn("install_str: the stock-URL restore could not be confirmed; speaker left as it was, not restarted", "host", host, "unlock", unlockOutcome)
		return true
	}
	if code == "restarting-after-unlock" {
		// WE rebooted this speaker moments ago, as part of undoing the
		// failed unlock. Of course nothing answers yet. Blaming a firewall
		// here is not just unhelpful, it is actively misleading: a user
		// with a SoundTouch 30 on 2015 firmware disabled his antivirus and
		// tried three more times because the app said that was the likely
		// cause, while the actual finding (a decade-old firmware) went
		// only into the log (field report 2026-08-04).
		res.Code = "restarting-after-unlock"
		res.Message = withFW("The speaker did not open its install access, so ST Reborn put its original settings back and restarted it. "+
			"It may still be starting up, so it can take a moment until it answers again.") +
			"\n\n" + stickAdviceFor(noStick, restartingAfterUnlockAdvice, restartingAfterUnlockNoStickAdvice)
		// A factory-fresh box with no Bose account can only be unlocked through
		// the bootstrap, which needs the speaker to call a helper on THIS PC
		// (:19080). When the speaker came back on the network but never reached
		// that helper, the Windows Firewall prompt was almost certainly answered
		// "no" (or never shown): name it, because on this path it is the one
		// thing the user can fix (project_bootstrap_used_box_deadend).
		if errors.Is(unlockErr, errBootstrapResponderUnreachable) {
			res.Message += "\n\n" + bootstrapFirewallAdvice
		}
		a.logger.Warn("install_str: preflight after our own post-unlock reboot, box still booting (not a network fault)", "host", host, "unlock", unlockOutcome)
		return true
	}
	if code == "speaker-did-not-restart" {
		res.Code = "speaker-did-not-restart"
		res.Message = withFW("The speaker did not restart when ST Reborn told it to, and its install access is still closed.") + "\n\n" + unlockAdvice
		a.logger.Warn("install_str: the speaker is up and was not seen to restart; asking for a power cycle", "host", host, "unlock", unlockOutcome)
	} else if code == "install-window-closed" {
		res.Code = "install-window-closed"
		res.Message = withFW("The speaker at "+host+" is on the network, but the install access (SSH) is closed.") +
			"\n\n" + stickAdviceFor(noStick, installWindowClosedAdvice, installWindowClosedNoStickAdvice)
		a.logger.Warn("install_str: preflight, box reachable on :8090 but :22 closed (install window shut)", "host", host, "unlock", unlockOutcome)
	} else if tcpReachable(host, 8091, 3*time.Second) {
		// :22, :8090 and :8888 are all closed, but the box still answers
		// UPnP/DLNA on :8091 - its media renderer is a separate firmware
		// process from the Bose REST API and the STR agent. So the box IS
		// on the network and on Wi-Fi; only its control stack has wedged.
		// This is the classic Portable "renderer up, control crashed"
		// state (Andi M., 06.07.2026: SSDP + :8091 alive, :22/:8090/:8888
		// all dead). The not-reachable branch below tells the user to
		// re-onboard Wi-Fi, which is wrong and unactionable here: the box
		// is already on Wi-Fi. A full power-cycle is what clears the wedge;
		// keep the stick in so the reboot also re-runs the install if the
		// STR agent itself stopped.
		res.Code = "control-unresponsive"
		// The Portable sentence is appended to the ADVICE paragraph, not to
		// the whole message: the failure report lifts advice paragraphs out
		// of the message and reprints them under the facts, and a sentence
		// glued on after that split would be orphaned in the middle.
		advice := stickAdviceFor(noStick, controlUnresponsiveAdvice, controlUnresponsiveNoStickAdvice)
		if strings.Contains(strings.ToLower(model), "portable") {
			advice += " The Portable never fully powers off while it still has battery: hold the AUX button for about 10 seconds to force a restart."
		}
		res.Message = withFW("The speaker at "+host+" is on your network (it still answers on the media port 8091), "+
			"but its control software has stopped responding (no answer on the STR agent, the Bose port 8090, or SSH).") +
			"\n\n" + advice
		a.logger.Warn("install_str: preflight, box answers UPnP :8091 but not :22/:8090/:8888 (control stack wedged; advising power-cycle)", "host", host, "unlock", unlockOutcome)
	} else if since, ok := knownUnlockReboot(host); ok {
		// Our own restart after a failed unlock, longer ago than the grace,
		// and the speaker has answered nothing since. It answered :17000
		// before that restart, so the network let it through; the guest
		// Wi-Fi and firewall advice below would send the owner after the
		// wrong thing (SoundTouch 300, 2026-12-08).
		res.Code = notBackAfterRestartCode
		res.Message = withFW("ST Reborn restarted this speaker "+since.Round(time.Minute).String()+" ago after an install attempt, and it has not answered on the network since.") +
			"\n\n" + restartedNotBackAdvice
		a.logger.Warn("install_str: preflight, speaker silent since our own post-unlock restart; not blaming the network",
			"host", host, "since", since.Round(time.Second), "unlock", unlockOutcome)
	} else if a.hungSinceInstallRestart(host) {
		// The same, days later and from an app that was restarted since:
		// the journal has the install or update, and the speaker is still
		// seen on the network with every port closed (hungafterrestart.go).
		res.Code = notBackAfterRestartCode
		res.Message = withFW("An earlier install or update restarted this speaker, and it has not finished starting since: it still shows up on the network, but nothing on it answers.") +
			"\n\n" + restartedNotBackAdvice
		a.logger.Warn("install_str: preflight, speaker hung since the restart of an earlier install or update; not blaming the network",
			"host", host, "unlock", unlockOutcome)
	} else {
		res.Code = "not-reachable"
		res.Message = withFW("The speaker is not reachable on the network (no answer on SSH port 22, the Bose port 8090, or the media port 8091 at "+host+").") +
			"\n\n" + notReachableAdvice
		a.logger.Warn("install_str: preflight failed, box not reachable on :22, :8090 or :8091", "host", host, "unlock", unlockOutcome)
	}
	return true
}

// unlockRestarted reports whether the failed unlock left a restarting speaker.
// sent is the :17000 ledger, which can also hold the unlock's first start; only
// the restart after the restore counts, and the error says when that one was
// not seen.
func unlockRestarted(unlockErr error, sent bool) bool {
	return sent && !errors.Is(unlockErr, errUnlockRestartNotSeen)
}

// unlockResult picks the result code of a failed stick-free unlock, and for
// "speaker-did-not-restart" the advice for this model. The code is empty when
// the speaker is not on the LAN; what it still answers on then decides.
//
// onLAN is asked only when no restart is running. The speaker's ports keep
// answering for a few seconds after the restart command, so measuring :8090
// first told the 2026-10-22 Wave "install window closed, use the stick" on all
// seven attempts instead of "it is restarting, wait".
func unlockResult(unlockErr error, restartSent bool, onLAN func() bool, model string) (code, advice string) {
	restarted := unlockRestarted(unlockErr, restartSent)
	switch {
	case errors.Is(unlockErr, errUnlockRestoreFailed):
		// First: the branches below would claim a restart that did not happen.
		return "restore-failed", ""
	case restarted && errors.Is(unlockErr, errBootstrapAccountRefused):
		// The generic restart advice would only send the owner round again.
		return "speaker-not-set-up", ""
	case restarted:
		return "restarting-after-unlock", ""
	case !onLAN():
		return "", ""
	case errors.Is(unlockErr, errUnlockRestartNotSeen):
		// Not the stick: the restart that opens the access did not happen.
		if strings.Contains(strings.ToLower(model), "portable") {
			return "speaker-did-not-restart", didNotRestartPortableAdvice
		}
		return "speaker-did-not-restart", didNotRestartAdvice
	}
	return "install-window-closed", ""
}

// installHandshake is step 0b: SSH itself reachable and authenticated.
func (a *App) installHandshake(r *installRun) bool {
	res, host := &r.res, r.host
	withFW := r.withFW
	// Step 0b: SSH itself reachable + authenticated? We do this as a
	// separate trivial command so a connect/auth/algorithm failure
	// surfaces with a specific message instead of looking like a
	// missing stick. The probe also doubles as a warmup so the next
	// SSH call reuses the negotiated host key.
	//
	// On failure we return (res, nil), NOT a wrapped error: Wails delivers
	// only the error to the frontend when the error is non-nil and drops the
	// res value, so the carefully classified res.Message would be lost and the
	// user would see the raw "ssh handshake: exit status 255" again. The
	// frontend renders res.Message + res.Log on res.OK == false.
	res.Step = "ssh-handshake"
	// 4 spaced attempts; see sshHandshake for the #114 sshd-warmup rationale.
	hello, helloErr := sshHandshake(host, 4)
	if helloErr != nil || !strings.Contains(hello, "STR_SSH_OK") {
		res.Log = hello
		res.Code = "ssh-handshake"
		hint := classifySSHError(hello, helloErr)
		res.Message = withFW("SSH handshake to speaker failed: " + hint)
		a.logger.Warn("install_str: ssh handshake failed after retries", "host", host, "err", helloErr, "hint", hint)
		return true
	}
	a.logger.Info("install_str: ssh ok", "host", host)
	// Before the first write: a Deezer login the speaker holds is saved now.
	a.preserveDeezerLogin(host)
	// The next two copies ask the Bose software, which starts after SSH.
	a.awaitBoseService(host)
	// And the speaker's own presets, before STR's first start can lose
	// them to the firmware's first account sync (#2124).
	a.preserveBoxPresets(host)
	// And everything else Bose keeps on the speaker (#2829).
	a.preserveBoseSettings(host)
	return false
}

// installProbeStick is step 1: find install.sh on the mounted stick, or,
// with SSH open and no stick, install over the network from here.
func (a *App) installProbeStick(r *installRun) bool {
	res, host, model := &r.res, r.host, r.model
	withFW, fwNote := r.withFW, r.fwNote
	// Step 1: stick mounted, install.sh present. Retry up to ~60 s
	// because sshd answers before the USB stack has finished
	// mounting the stick on first boot. The probe checks a broad
	// set of candidate paths (see stickProbePaths) and additionally
	// scans /media + /mnt + /run/media for *any* directory that
	// holds an install.sh — so even an entirely new firmware variant
	// is recoverable without a code change.
	res.Step = "check-stick"
	probeCmd := buildStickProbeCmd(stickProbePaths)
	var probe string
	var probeErr error
	stickPath := ""
	for attempt := 0; attempt < 20; attempt++ {
		// 14 s per attempt (was 8 s): on slower boxes the SSH session can stall
		// mid-probe right after boot, and an 8 s cap turned that into
		// "ssh probe failed after retries err=ssh timeout after 8s" even though
		// the box was up (#114). 20 attempts x (14 s + 3 s) still backstops a
		// genuinely dead box.
		probe, probeErr = boxSSHOutput(host, probeCmd, 14*time.Second)
		if probeErr == nil && strings.Contains(probe, "STICKPATH=") {
			for _, line := range strings.Split(probe, "\n") {
				line = strings.TrimSpace(line)
				if strings.HasPrefix(line, "STICKPATH=") {
					stickPath = strings.TrimPrefix(line, "STICKPATH=")
					break
				}
			}
			if stickPath != "" {
				break
			}
		}
		if attempt == 19 {
			res.Log = probe
			if probeErr != nil {
				res.Code = "ssh-probe"
				hint := classifySSHError(probe, probeErr)
				res.Message = withFW("ssh probe failed after retries: " + hint)
				a.logger.Warn("install_str: ssh probe failed after retries", "host", host, "err", probeErr, "hint", hint)
				// (res, nil): keep res.Message reaching the frontend, see ssh-handshake.
				return true
			}
			// No stick mounted, but SSH is open and the box is reachable: this is the
			// stick-free / OTA network-install case (a SoundTouch 300 that does not
			// read a stick at boot, or any box reached with SSH already open). Do NOT
			// ask the user for a stick they may not have - stage STR's embedded files
			// onto NAND over SSH and install from there. Only on a release build with
			// a real embedded agent.
			if len(agentbin.Bytes()) > 0 {
				// Same guard as before install.sh: the network install writes
				// the same boot scripts and restarts the speaker.
				if a.installRefusedSTRRunning(r, "before the network install") {
					return true
				}
				a.logger.Info("install_str: no stick mounted but SSH is open; installing STR over SSH (no stick needed)", "host", host)
				res.Step = "repair-ssh"
				// RepairInstallViaSSH reboots and returns before the agent is up. The
				// helper waits for :8888 so a network install returns OK only once
				// STR is running.
				instRes, _, instErr := a.repairAndAwaitAgent(*res, host, model, fwNote, repairPlan{
					site:             "no stick, SSH open",
					keepRepairResult: true,
					notUpMsg:         "STR was installed over the network, but the speaker did not bring up the STR agent on port 8888 in time. It may still be rebooting; refresh the speaker list in a minute.",
				})
				r.res, r.err = instRes, instErr
				return true
			}
			res.Code = "stick-missing"
			res.Message = withFW("install.sh did not appear under /media, /mnt or /run/media within 60 s. " +
				"On a SoundTouch 30, if no stick mounts at all: try a small plain USB 2.0 stick (4 to 32 GB), avoid SD-card adapters and USB 3 / large drives, and try BOTH USB ports:" +
				"the rear USB-A port and the micro-USB port via a micro-USB OTG adapter. Reboot the speaker after inserting it." +
				"If several sticks in both ports still do not mount, the speaker's USB port may be faulty.")
			res.Log = res.Log + "\n\n--- box install diagnostics (SSH up) ---\n" + boxInstallDiag(host)
			return true
		}
		time.Sleep(3 * time.Second)
	}
	a.logger.Info("install_str: stick found", "host", host, "path", stickPath)
	r.stickPath = stickPath
	return false
}

// stickBypassPossible says whether STR can go onto the speaker without the
// stick. A variable because a test build carries no agent.
var stickBypassPossible = func(host string) bool {
	return len(agentbin.Bytes()) > 0 && tcpReachable(host, 22, 4*time.Second)
}

// installRunScript is step 2: run install.sh from the stick, classify a
// failure, and bypass an unreadable stick over the network.
func (a *App) installRunScript(r *installRun) bool {
	res, host, model := &r.res, r.host, r.model
	withFW, fwNote, stickPath := r.withFW, r.fwNote, r.stickPath
	// Step 2: run install.sh install. The timeout is model-aware: install.sh
	// does heavy on-box work (copy the agent to NAND, rewrite wpa_supplicant,
	// regenerate TLS) and on the bigger/slower models, or over a weak Wi-Fi
	// link, that routinely takes well over a minute. The original flat 60 s
	// cut ST30 first installs off mid-script ("install.sh ssh timeout after
	// 1m0s", #119) even though the SSH session was healthy.
	res.Step = "run-install"
	// STR_STICK, because install.sh does not derive its source directory
	// from $0: it hardcodes STICK="${STR_STICK:-/media/sda1}". We probed
	// sixteen mount points plus a scan of /media, /mnt and /run/media to
	// find this stick, and then used to run the script without telling it
	// where that was, so on any box whose stick is not at /media/sda1 it
	// read from a path that does not exist. Same unquoted form the staged
	// install path already uses a few hundred lines below; stickPath is also
	// already interpolated unquoted in the command itself.
	out, err := boxSSHOutput(host, "STR_STICK="+stickPath+" sh "+stickPath+"/install.sh install 2>&1", installRunBudget(model))
	res.Log = out
	if err != nil {
		res.Code = "install-error"
		lowOut := strings.ToLower(out)
		// Gather the box diagnostics now, before classifying: the kernel dmesg in
		// here is what lets us tell a genuinely unreadable/oversized stick apart
		// from a USB power dropout (see detectUSBPowerFailure).
		diag := boxInstallDiag(host)
		switch {
		case strings.Contains(err.Error(), "timeout"):
			res.Code = "install-timeout"
		// Before the I/O-error case on purpose: install.sh's own failure text
		// guesses "(stick I/O error?)" even when the copy died on ENOSPC, so an
		// out-of-space box was blamed on the stick (live case 2026-08-20: 4.7 MB
		// free of 31.6 MB on a stock ST10, stick perfectly readable).
		case strings.Contains(lowOut, "no space left on device"):
			res.Code = "nand-full"
		case strings.Contains(lowOut, "input/output error"), strings.Contains(lowOut, "i/o error"):
			// Media-level read failure of install.sh. Distinguish the two causes:
			// a USB power/enumeration dropout (the ST30's port cannot keep VBUS up
			// for a slightly higher-draw stick, so it disconnects mid-read) vs a
			// genuinely unreadable or faulty stick. In the power case the SAME stick
			// installs fine on ST10/ST20, so blaming the stick is misleading; the
			// dmesg VBUS_ERROR / error -110 signature is the discriminator
			// (multiple independent ST30 users, 13.06.2026).
			if detectUSBPowerFailure(diag) {
				res.Code = "stick-usb-power"
			} else {
				res.Code = "stick-io-error"
			}
		}
		hint := classifySSHError(out, err)
		if res.Code == "stick-usb-power" {
			hint = usbPowerHint
		}
		if res.Code == "nand-full" {
			hint = "the speaker's internal storage is full, so STR does not fit (the stick is fine). Something besides the Bose firmware already occupies it, often an earlier third-party SoundTouch tool. The diagnostic in this report lists the largest folders under '# nv usage'."
		}
		res.Message = withFW("install.sh execution failed: " + hint)
		// The rich diagnostics must also reach str.log, not only res.Log:
		// a remote user's str.log is often all we get, and without this it
		// showed just the one-line hint (no kernel/stick/dmesg evidence).
		a.logger.Warn("install_str: install.sh execution failed",
			"host", host, "model", model, "err", err, "code", res.Code,
			"hint", hint, "installOutput", truncForLog(out, 4000), "boxDiag", truncForLog(diag, 8000))

		// The stick could not be read for install.sh, but our SSH session runs
		// over Wi-Fi, independent of the stick's USB power: we already have
		// "ssh ok" by this point. So instead of sending the user off to find a
		// different stick or a powered hub, bypass the stick automatically, the
		// exact reason RepairInstallViaSSH exists: it stages STR's embedded files
		// onto NAND over SSH and installs from there, never touching the stick.
		// Applied up front for any media read failure, whether a USB power dropout
		// (ST30 VBUS) or a genuinely unreadable stick. The classified
		// power/faulty-stick message stays as the fallback for when even the
		// bypass cannot complete (SSH dropped, or a dev build with no embedded
		// binary). Mirrors the post-reboot auto-repair in the wait-agent step.
		if (res.Code == "stick-usb-power" || res.Code == "stick-io-error") && stickBypassPossible(host) {
			a.logger.Info("install_str: media read failed but SSH up, auto NAND-install over SSH (bypassing the stick)",
				"host", host, "code", res.Code)
			res.Step = "stick-copy-repair"
			// Installed over the network (stick bypassed) but the agent not up:
			// the helper does NOT tell the user to swap sticks, this is now a
			// plain slow boot. When the bypass itself could not complete, the
			// classified cause and the manual Repair-over-SSH offer stay, with the
			// repair output attached to the log.
			if out, done, _ := a.repairAndAwaitAgent(*res, host, model, fwNote, repairPlan{
				site:       "stick read failed",
				successMsg: "The USB stick could not be read during install, so STR was installed directly over the network instead. The agent is up on port 8888.",
				notUpMsg:   "STR was installed directly over the network because the USB stick could not be read, but the speaker did not bring up the STR agent on port 8888 in time. It may still be rebooting; refresh the speaker list in a minute.",
				diag:       diag,
				logSection: "SSH NAND-install repair",
			}); done {
				r.res = out
				return true
			} else {
				*res = out
			}
		}

		res.Log = res.Log + "\n\n--- box install diagnostics (SSH up) ---\n" + diag
		// (res, nil): keep res.Message reaching the frontend, see ssh-handshake.
		return true
	}
	if strings.Contains(out, "FEHLER") || strings.Contains(out, "ERROR") {
		res.Code = "install-script-error"
		res.Message = withFW("install.sh reported an error. See log.")
		return true
	}
	a.logger.Info("install_str: install.sh ran", "host", host, "outBytes", len(out))
	return false
}

// installRestartAndWait is steps 3 and 4: reboot, wait for the agent, and
// when it does not come up, find out why (an unreadable stick, a lost boot
// race, a speaker not back on the network) and word the result.
func (a *App) installRestartAndWait(r *installRun) {
	res, host, model := &r.res, r.host, r.model
	withFW, fwNote := r.withFW, r.fwNote
	// Step 3: reboot. The ssh call ends with the box dropping the
	// connection, which manifests as a non-zero exit — that is the
	// expected success path here, not an error.
	res.Step = "reboot"
	a.emitPhase("restart")
	_ = boxReboot(host)
	a.logger.Info("install_str: reboot signal sent", "host", host)

	// Step 4: poll port 8888 (the STR agent webui), model-aware (240 s for
	// Series-I/BCO/unknown, 180 s for Series-II). Series-I/BCO boxes boot
	// slowly and the boot-race watchdog (run-override.sh re-fire loop) needs
	// time to win against Bose's service manager; cutting that off early was
	// the main first-install failure (#114).
	res.Step = "wait-agent"
	a.emitPhase("wait")
	if _, err := a.waitForAgent(host, model); err != nil {
		// Specific message + finalize for the "stick read failed, so the agent
		// binary never reached NAND" case. Defined once; used from both the
		// pre-retry detection and the post-retry re-check below.
		const stickCopyMsg = "The speaker started but could not copy the STR program from the USB stick into its memory (stick read error), so it never finished starting up. The stick is most likely faulty or was not plugged in firmly. Re-create the stick, ideally on a different USB 2.0 stick (4 to 32 GB), plug it in firmly, then install again."
		finishStickCopyFailed := func() {
			res.Step = "wait-agent"
			res.Code = "stick-copy-failed"
			res.Message = stickCopyMsg + fwNote
			res.Log = res.Log + "\n\n--- box install diagnostics (SSH up) ---\n" + boxInstallDiag(host)
		}

		// Shared "how to get help" line, used by every failure branch below.
		logHint := "To get help, save the diagnostic logs (the Save logs button in Speaker Settings, or the link at the bottom of the app window) and attach them to the GitHub issue or email them to str@sichtbar-app.de."

		// If SSH is still reachable the install window is open. Before the blind
		// reboot-retry, check the box's own run.sh log for a deterministic cause a
		// reboot cannot fix: the agent binary never reached the NAND cache because
		// the USB stick read failed mid-copy (flaky/failing stick) and there was
		// no prior cache. A plain reboot just hits the same unreadable stick. The
		// fix is to bypass the stick entirely: stage STR's embedded agent onto
		// NAND over SSH and boot from there. Guarded on SSH still being up so we
		// never double-reboot a box that already left the install window.
		if tcpReachable(host, 22, 4*time.Second) {
			if a.agentLogShowsStickCopyFailure(host) {
				a.logger.Warn("install_str: agent not up, stick->NAND copy failed (unreadable stick)", "host", host)
				if len(agentbin.Bytes()) > 0 {
					a.logger.Info("install_str: auto NAND-copy repair over SSH, bypassing the unreadable stick", "host", host)
					res.Step = "stick-copy-repair"
					// When the over-the-network install succeeded (the stick was
					// bypassed) and the agent just has not bound :8888 yet, the
					// helper does NOT tell the user to recreate the stick: this is
					// now a plain slow/failed boot, so it returns the agent-not-up
					// guidance. When the repair could not even complete (SSH
					// copy/install failed), the stick-copy diagnosis + manual repair
					// offer below stay.
					if out, done, _ := a.repairAndAwaitAgent(*res, host, model, fwNote, repairPlan{
						site:       "stick copy failed",
						successMsg: "The USB stick could not be read, so STR was installed directly over the network instead. The agent is up on port 8888.",
						notUpMsg:   "STR was installed directly over the network because the USB stick could not be read, but the speaker did not bring up the STR agent on port 8888 in time. It may still be rebooting; refresh the speaker list in a minute. " + logHint,
						logSection: "SSH NAND-copy repair",
					}); done {
						r.res = out
						return
					} else {
						*res = out
					}
				}
				// No embedded binary (dev build) or the auto-repair could not
				// complete: report the specific stick-copy cause. The manual
				// Repair-over-SSH button is also offered for this code.
				finishStickCopyFailed()
				return
			}

			// Generic boot-race self-heal: reboot once and retry. This covers the
			// common "shim lost the boot race" case with no user action.
			a.logger.Info("install_str: agent not up, SSH still open, rebooting once and retrying", "host", host)
			res.Step = "reboot-and-retry"
			_ = boxReboot(host)
			if _, werr := a.waitForAgent(host, model); werr == nil {
				res.Step = "done"
				res.OK = true
				res.Message = withFW("STR agent is up on port 8888 (after an automatic retry).")
				return
			}
			// The first wait may have timed out before run.sh logged the copy
			// failure; re-check after the retry so a stick-copy failure that only
			// surfaced now still gets the specific cause, not the generic message.
			if tcpReachable(host, 22, 4*time.Second) && a.agentLogShowsStickCopyFailure(host) {
				finishStickCopyFailed()
				return
			}
		}
		res.Step = "wait-agent"
		generic := "The speaker did not bring up the STR agent on port 8888 in time. " +
			"It may still be rebooting; refresh the speaker list in a minute. " + logHint
		if slowBootModel(model) {
			generic = "The speaker is still starting. On Portable / BCO models this can take 2 to 3 minutes. " +
				"Keep the STR stick plugged in, power-cycle the speaker (unplug for 10 seconds, plug back in with the stick in place), " +
				"wait 2 to 3 minutes, then refresh the speaker list. " + logHint
		}
		// "Did not bring up the agent" is only said when the speaker shows a
		// sign of life; a speaker silent at every layer is reported as not
		// back on the network yet, with a background re-check (installwait.go).
		*res = a.agentNotUp(*res, host, model, generic)
		res.Message += fwNote
		return
	}
	res.Step = "done"
	res.OK = true
	res.Message = withFW("STR agent is up on port 8888.")
}

// buildStickProbeCmd returns a single-line shell command (BusyBox-
// compatible) that prints STICKPATH=<path> for the first candidate
// that holds an executable install.sh, then falls back to scanning
// /media, /mnt and /run/media for *any* directory containing one.
// MISSING is printed if nothing matches so the caller can
// distinguish "no stick" from "ssh died".
func buildStickProbeCmd(paths []string) string {
	var b strings.Builder
	for _, p := range paths {
		b.WriteString(`if [ -e `)
		b.WriteString(p)
		b.WriteString(`/install.sh ]; then echo "STICKPATH=`)
		b.WriteString(p)
		b.WriteString(`"; exit 0; fi; `)
	}
	// Fallback wide scan: any subdir directly under /media /mnt
	// /run/media that holds an install.sh. -maxdepth 2 keeps the
	// scan cheap even on a busy /mnt with many bind mounts.
	b.WriteString(
		`for d in /media /mnt /run/media; do ` +
			`if [ -d "$d" ]; then ` +
			`for cand in $d/*; do ` +
			`if [ -e "$cand/install.sh" ]; then ` +
			`echo "STICKPATH=$cand"; exit 0; ` +
			`fi; done; fi; done; echo MISSING`)
	return b.String()
}

// margeUUIDFromInfo pulls the <margeAccountUUID> value out of a Bose /info body.
// found is false when the tag is absent (so callers can tell "no such tag" from
// "tag present but empty"); value is the trimmed inner text otherwise. A
// factory-fresh box reports the empty form <margeAccountUUID></margeAccountUUID>,
// which returns value="" found=true.
func margeUUIDFromInfo(body string) (value string, found bool) {
	const openTag = "<margeAccountUUID>"
	i := strings.Index(body, openTag)
	if i < 0 {
		return "", false
	}
	rest := body[i+len(openTag):]
	j := strings.Index(rest, "<")
	if j < 0 {
		return "", false
	}
	return strings.TrimSpace(rest[:j]), true
}

// boxHasResidualMargeUUID reports whether the speaker still carries a Bose
// margeAccountUUID from before the cloud shutdown. Only such a box runs the
// periodic marge check the simple :17000 SSH injection rides on; an empty-UUID
// (factory-reset / cloud-cleared) box never checks on its own, so the simple
// unlock can only time out. Probing this up front lets the install skip the
// simple path's multi-minute :22 wait (and the reboot it costs) and go straight
// to the bootstrap. On any read error it returns true, so an unknown box keeps
// the old simple-then-bootstrap order and a probe failure never skips a path
// that might have worked.
func (a *App) boxHasResidualMargeUUID(host string) bool {
	body, err := a.boseGet(host, "/info")
	if err != nil {
		return true
	}
	v, found := margeUUIDFromInfo(body)
	if !found {
		return true
	}
	return v != ""
}

// boxMargeAccountEmpty positively confirms the speaker carries NO marge account:
// /info answered AND it contains a <margeAccountUUID> tag whose value is empty
// (the factory-fresh / cloud-cleared state). Unlike boxHasResidualMargeUUID it
// returns false on any read error or missing tag, so the account-REPLACING
// factory-reset bootstrap only runs on a box we have positively read as having
// no account to overwrite. A used box that still carries an account must never
// be handed the dummy account the bootstrap POSTs (project_bootstrap_used_box_deadend).
func (a *App) boxMargeAccountEmpty(host string) bool {
	body, err := a.boseGet(host, "/info")
	if err != nil {
		return false
	}
	v, found := margeUUIDFromInfo(body)
	return found && v == ""
}

// repairPlan is how one of the four auto-repair sites in installSTROnBox wants
// the outcome of "RepairInstallViaSSH, then wait for the agent" shaped. The
// four sites used to spell that sequence out themselves and had drifted: two
// appended the firmware note and the box diagnostics to an agent-not-up
// result, two did not. repairAndAwaitAgent does it once, the same way for all.
type repairPlan struct {
	// site names the caller in the log lines ("stick-free unlock", "no stick,
	// SSH open", "stick read failed", "stick copy failed").
	site string
	// keepRepairResult hands back RepairInstallViaSSH's own result (its Step,
	// its message, its Log) instead of the caller's res. The stick-free unlock
	// site and the no-stick site do that: the repair IS the install there, and
	// a repair that did not complete is the final answer. The two stick-bypass
	// sites keep their own res, whose Log carries the failed stick attempt the
	// user needs to see, and go on to their own classification when the
	// bypass could not complete.
	keepRepairResult bool
	// successMsg is the message once the agent answers, for the sites that do
	// not keep the repair's own message.
	successMsg string
	// successNote is appended to the repair's own message on success: the
	// stick-free site's "cloud URLs could not be fully restored" note. It is
	// not carried into an agent-not-up result, which agentNotUp words itself.
	successNote string
	// notUpMsg is the agentNotUp wording when the repair ran but :8888 stayed
	// silent, the strict "did not bring up the agent" sentence agentNotUp keeps
	// only for a speaker that is demonstrably on the network.
	notUpMsg string
	// diag is pre-gathered box diagnostics to attach to an agent-not-up
	// result; empty gathers them now. The stick-read site passes the
	// diagnostics it took before the bypass, because they carry the kernel
	// dmesg of the I/O error that caused it.
	diag string
	// logSection labels the repair output appended to res.Log when the bypass
	// itself did not complete and the caller goes on to its own cause.
	logSection string
}

// repairAndAwaitAgent runs the SSH NAND install and waits for the agent to
// answer, then shapes the result per plan. done reports whether the caller's
// install ends here (true: return the result) or goes on to its own
// classification with the repair output attached to its Log (false, only
// without keepRepairResult).
//
// Every result that ends an install here carries the firmware note, success
// and agent-not-up alike (#854: an install can run to the end on a speaker
// whose firmware is years old and leave it unusable afterwards; the stick-free
// and no-stick sites skipped the note because they returned the repair's own
// result, which the source-reading test did not see). An agent-not-up result
// also carries the box diagnostics, as every install failure with SSH up does
// (boxInstallDiag), so a saved log holds the evidence in one shot.
func (a *App) repairAndAwaitAgent(res InstallResult, host, model, fwNote string, p repairPlan) (out InstallResult, done bool, err error) {
	// The unexported repair: this runs inside an install, which already holds
	// the speaker's write claim (the exported one would refuse itself).
	rr, rerr := a.repairInstallViaSSH(host, model)
	if rr.Code == "repair-box-restarted" {
		// The speaker went down under install.sh. RepairInstallViaSSH has
		// already worded the wait-and-send-logs advice (and restarted the
		// speaker itself when it had stopped the old agent), so that is the
		// final answer on every site: falling through to the stick sites'
		// own classification would bury it under stick or network advice and
		// probe a speaker that is restarting right now. The stick sites' own
		// Log goes in front, it holds the failed stick attempt.
		if !p.keepRepairResult {
			rr.Log = res.Log + "\n\n--- SSH NAND install (speaker restarted) ---\n" + rr.Log
		}
		rr.Message += fwNote
		return rr, true, rerr
	}
	diagOf := func() string {
		if p.diag != "" {
			return p.diag
		}
		return boxInstallDiag(host)
	}
	if p.keepRepairResult {
		// RepairInstallViaSSH reboots and returns before the agent is up. Wait
		// for :8888 so the network install returns OK only once STR is actually
		// running; a repair that did not complete is returned as it is.
		if !rr.OK || rerr != nil {
			return rr, true, rerr
		}
		rr.Message += p.successNote
		a.emitPhase("wait")
		if _, werr := a.waitForAgent(host, model); werr != nil {
			a.logger.Warn("install_str: network install ran but the agent did not come up in time", "host", host, "site", p.site, "err", werr)
			rr = a.agentNotUp(rr, host, model, p.notUpMsg)
			rr.Message += fwNote
			rr.Log = rr.Log + "\n\n--- box install diagnostics (SSH up) ---\n" + diagOf()
			return rr, true, nil
		}
		rr.Message += fwNote
		return rr, true, nil
	}
	if rr.OK {
		a.emitPhase("wait")
		if _, werr := a.waitForAgent(host, model); werr == nil {
			res.Step = "done"
			res.OK = true
			res.Message = p.successMsg + fwNote
			return res, true, nil
		}
		// Installed over the network (stick bypassed); the agent just has not
		// bound :8888 yet. This is now a plain slow boot, so the agent-not-up
		// guidance, never the stick advice.
		a.logger.Warn("install_str: NAND-install over network ran but agent not up yet", "host", host, "site", p.site)
		res.Step = "wait-agent"
		res = a.agentNotUp(res, host, model, p.notUpMsg)
		res.Message += fwNote
		res.Log = res.Log + "\n\n--- box install diagnostics (SSH up) ---\n" + diagOf()
		return res, true, nil
	}
	// The bypass itself could not complete (SSH copy/install failed): the
	// caller keeps its classified cause and the manual Repair-over-SSH offer,
	// with the repair output attached.
	res.Log = res.Log + "\n\n--- " + p.logSection + " ---\n" + rr.Message + "\n" + rr.Log
	a.logger.Warn("install_str: auto NAND-install over SSH did not complete", "host", host, "site", p.site, "repairMsg", rr.Message)
	return res, false, nil
}

// neverReadsStickAtBoot reports whether a speaker is one of the models that
// never read a USB stick at boot, so advice to "boot it with the STR stick" is
// advice its owner cannot follow. The list is docs/MODELS.md's: SoundTouch 300
// (ginger), Wave, SA-4 and CineMate 520/SoundTouch 520 (lisa), SA-5 (burns),
// the Lifestyle consoles (bardeen or lisa), and the Wireless Link Adapter
// (binky). Both the model name and the variant are read, because an old
// firmware can report no variant at all (a Wave on 2.1.51, 2026-10-22) and a
// stock box found by discovery may carry only a model name.
//
// The SoundTouch 10, 20, 30 and Portable read the stick and return false; so
// does an unknown model, which keeps the stick advice that has always been
// shown to it.
func neverReadsStickAtBoot(model, variant string) bool {
	switch strings.ToLower(strings.TrimSpace(variant)) {
	case "lisa", "ginger", "burns", "bardeen", "binky":
		return true
	}
	m := strings.ToLower(model)
	for _, k := range []string{"wave", "300", "sa-4", "sa-5", "sa4", "sa5", "cinemate", "lifestyle", "adapter", "520"} {
		if strings.Contains(m, k) {
			return true
		}
	}
	return false
}

// unlockMinFirmwareMajor is the oldest Bose firmware major on which the
// install still tries the stick-free :17000 unlock. Every unlock this project
// has seen succeed ran on 27.0.6, and every one seen on a far older firmware
// failed after restarting the speaker twice per attempt: a Wave on 2.1.51
// (seven attempts, 2026-10-22), a SoundTouch 30 on 10.0.11 (three attempts,
// 2026-08-04) and a CineMate on 10.0.11 (2026-08-25). There is no report at
// all from majors 15 to 26, so the line is drawn just above the oldest known
// failures instead of at 27: a firmware in that unknown range still gets its
// try, and is told about the firmware update either way.
const unlockMinFirmwareMajor = 15

// speakerStartingAdvice is what the install says when it stops at
// speaker-starting.
const speakerStartingAdvice = "Give it two minutes, until its display or lights show it is ready, then refresh the speaker list and press Install again."

// settledFirmware reads the speaker's firmware and, while it answers with
// neither a model nor a firmware (a speaker in the middle of its boot does),
// reads again every `every` until `budget` is used up. booting reports that
// it never named either. A read that fails outright is returned as it is:
// that is a network case, which the preflight tells apart on its own.
func settledFirmware(ctx context.Context, read func() (FirmwareInfo, error), budget, every time.Duration) (FirmwareInfo, error, bool) {
	deadline := time.Now().Add(budget)
	for {
		fw, err := read()
		if err != nil || !fw.Reachable || fw.Model != "" || fw.Firmware != "" {
			return fw, err, false
		}
		if !time.Now().Add(every).Before(deadline) {
			return fw, nil, true
		}
		select {
		case <-ctx.Done():
			return fw, nil, true
		case <-time.After(every):
		}
	}
}

// unlockNeedsNewerFirmware reports whether a short firmware version ("2.1.51")
// is clearly too old for the stick-free unlock. An unparsable version returns
// false: no evidence is no reason to block.
func unlockNeedsNewerFirmware(short string) bool {
	major, _, _ := strings.Cut(strings.TrimSpace(short), ".")
	n, err := strconv.Atoi(major)
	if err != nil || n <= 0 {
		return false
	}
	return n < unlockMinFirmwareMajor
}

// unlockReboots remembers when a failed stick-free unlock last made us restart
// a speaker, per host. rebootedByUs in installSTROnBox only covers the attempt
// that did it; a second press of Install a minute later used to find :22
// closed (because the speaker was still booting), run the unlock again, and
// restart it once more.
var unlockReboots sync.Map // host -> time.Time

// unlockRebootGrace is how long after our own restart a closed :22 is put
// down to the speaker still booting. A SoundTouch is back on the network
// within about two to three minutes of a soft restart.
const unlockRebootGrace = 3 * time.Minute

// unlockRebootMemory is how long a restart after a failed unlock still
// explains a speaker that answers nothing at all. Past the grace it is no
// longer "still booting", but a speaker that has not come back since is
// hanging in its start, not hidden by the network (knownUnlockReboot).
const unlockRebootMemory = 2 * time.Hour

// markUnlockReboot remembers, as of the restart that was actually SENT (not as
// of when the recovery finished watching), that STR restarted host after a
// failed unlock. The grace a second Install press is held off for has to run
// from the restart itself, or a box told to "wait a minute and try again" is
// turned away for the minutes the watch spent after that restart.
func markUnlockReboot(host string) {
	at := time.Now()
	if since, ok := sinceTAPReboot(host); ok {
		at = time.Now().Add(-since)
	}
	unlockReboots.Store(host, at)
}

// knownUnlockReboot reports how long ago we restarted host after a failed
// unlock, when that was within unlockRebootMemory.
func knownUnlockReboot(host string) (time.Duration, bool) {
	v, ok := unlockReboots.Load(host)
	if !ok {
		return 0, false
	}
	since := time.Since(v.(time.Time))
	if since < 0 || since > unlockRebootMemory {
		return 0, false
	}
	return since, true
}

// recentUnlockReboot reports how long ago we restarted host after a failed
// unlock, when that was within unlockRebootGrace.
func recentUnlockReboot(host string) (time.Duration, bool) {
	v, ok := unlockReboots.Load(host)
	if !ok {
		return 0, false
	}
	since := time.Since(v.(time.Time))
	if since < 0 || since > unlockRebootGrace {
		return 0, false
	}
	return since, true
}

// slowBootModel reports whether a box model boots slowly enough to need the
// longer agent-up budget. Series-I / BCO (Portable) is slow, and an empty model
// (discovery had no /info yet, i.e. a freshly bootstrapped box) is treated as
// slow too so a real BCO box is never cut off early (#114, fallback-first).
func slowBootModel(model string) bool {
	m := strings.ToLower(model)
	// "" = discovery had no /info yet (a freshly bootstrapped box). "portable"
	// and "20" are the Series-I/BCO models whose externally reachable :17008
	// REDIRECT comes up late and flaky after the install reboot. An ST20 (the
	// spotty/scm variant is BCO) therefore needs the longer budget and the
	// "still starting, can take a few minutes" messaging too: on #155 an agent
	// that was actually up but not yet reachable was reported as a failed install
	// and the user re-ran the installer. Being generous only costs wait time on a
	// genuine failure; a successful probe returns immediately.
	return m == "" || strings.Contains(m, "portable") ||
		m == "20" || strings.Contains(m, " 20") || strings.Contains(m, "st20") || strings.Contains(m, "_20")
}

// agentWaitBudget is how long to wait for the STR agent to come up on :8888
// after the install reboot, by model. Slow models get 240 s, the rest 180 s.
func agentWaitBudget(model string) time.Duration {
	if slowBootModel(model) {
		return 240 * time.Second
	}
	return 180 * time.Second
}

// installRunBudget is how long install.sh may run over SSH before we give up.
// install.sh does heavy on-box work (copy the agent to NAND, rewrite
// wpa_supplicant, regenerate TLS); on the bigger/slower models, or over a weak
// Wi-Fi link, that routinely takes longer than a minute. The original flat
// 60 s was the main first-install timeout on ST30 (#119), so even the
// "fast" Series-II models now get a generous 180 s here and slow-boot models
// (Series-I / BCO / unknown) get 240 s. This is independent of slowBootModel's
// boot-time messaging: ST30 is not flagged slow-boot but still needs the
// headroom on install.sh itself.
func installRunBudget(model string) time.Duration {
	if slowBootModel(model) {
		return 240 * time.Second
	}
	return 180 * time.Second
}

// InstallProgress is a live, mid-install status pushed to the UI over the
// Wails "install:progress" event. It currently carries the load-settle phase
// so the user sees "speaker reachable but still finishing its boot routine"
// instead of a frozen "installing" line while STR waits for the box's CPU to
// calm down.
type InstallProgress struct {
	Phase       string  `json:"phase"`               // "settle" | "access" | "copy" | "restart" | "wait"
	Label       string  `json:"label,omitempty"`     // optional human label (frontend usually maps phase->label itself)
	Load        float64 `json:"load"`                // box 1-min load average
	Threshold   float64 `json:"threshold"`           // calm threshold (per-core scaled)
	Busy        bool    `json:"busy"`                // true while still waiting to settle
	RemainingMs int     `json:"remainingMs"`         // until the safety cap fires; in "access", what is left of the extra wait
	ElapsedMs   int     `json:"elapsedMs,omitempty"` // since install start, drives the live timer
	MargeHits   *int    `json:"margeHits,omitempty"` // factory-reset bootstrap: box->PC callbacks so far (0 => firewall?). A POINTER, not an int with omitempty: only the bootstrap sets it, so it is null (not 0) on a plain unlock and the frontend firewall hint, which keys on margeHits===0, never fires there; during the bootstrap a genuine 0 IS sent.
	Unplug      bool    `json:"unplug,omitempty"`    // true while the unlock is asking the owner to pull the speaker's power because it ignored the restart (H1)
}

func (a *App) emitInstallProgress(p InstallProgress) {
	if a.progressSink != nil {
		a.progressSink(p)
	}
	if a.ctx != nil {
		wailsrt.EventsEmit(a.ctx, "install:progress", p)
	}
}

// emitPhase records the current install phase and pushes a phase-labeled,
// elapsed-stamped progress event so the UI checklist advances a row.
func (a *App) emitPhase(phase string) {
	a.installPhase = phase
	a.emitInstallHeartbeat()
}

// emitInstallHeartbeat re-emits the CURRENT phase with a fresh elapsed (and the
// bootstrap marge-callback count while a factory-reset unlock is running). The
// shared waitForSSHOpen/waitForAgent poll loops call it every few seconds so the
// long silent stretches keep the checklist visibly alive. No-op before an install
// has set a phase.
func (a *App) emitInstallHeartbeat() { a.emitInstallHeartbeatFor("") }

// emitInstallHeartbeatFor is the heartbeat for a known speaker: it carries that
// speaker's recovery countdown, so two speakers in recovery at once never show
// each other's minutes (M3). host "" carries no countdown, for the callers that
// are not inside a per-host recovery wait.
func (a *App) emitInstallHeartbeatFor(host string) {
	if a.installPhase == "" {
		return
	}
	p := InstallProgress{Phase: a.installPhase}
	if !a.installStart.IsZero() {
		p.ElapsedMs = int(time.Since(a.installStart) / time.Millisecond)
	}
	if a.installMargeHits != nil {
		hits := int(a.installMargeHits())
		p.MargeHits = &hits
	}
	if left := a.installWaitRemaining(host); left > 0 {
		p.RemainingMs = int(left / time.Millisecond)
	}
	if a.unplugHintActive(host) {
		p.Unplug = true
	}
	a.emitInstallProgress(p)
}

// waitForAgent polls until the STR agent actually answers as STR, or the
// model-aware budget elapses. It uses probeSTR, which verifies the agent on
// :8888 AND on the :17008 REDIRECT, so a BCO box (ST20 scm/spotty, Portable)
// whose :8888 is loopback-only and is reachable only via :17008 is recognised
// as up. The old version polled bare TCP on :8888 only, so it declared a
// genuinely running agent "not up" and the install reported failure even though
// the box had come up fine (#114, Baehr ST20). It also verifies the STR agent
// rather than just an open port, so the Bose SoftwareUpdate service that also
// listens on :17008 is not mistaken for the agent.
// agentWaitResult is what the wait learned about the SPEAKER while it ran,
// beyond the one question it was asked. Both fields exist because the app is
// blind to them at every other moment: after the wait ends the speaker may be
// answering nothing at all, and then nothing can be established any more.
type agentWaitResult struct {
	// SawSetupPhase: the speaker reported its own out-of-box setup at least
	// once during the wait (/setup said state=SETUP_AP*, or a systemstate that
	// is genuinely unset). That is the state that takes its Wi-Fi down, and it
	// is the reason the wait can end with a speaker that answers nothing. A
	// source merely stuck on SETUP (#367) is NOT this and does not set it.
	SawSetupPhase bool
	// BoxAnsweredOwnPorts: the speaker's own Bose web API answered a real GET
	// at least once during the wait, so it demonstrably WAS on the network and
	// reachable from this PC while the wait ran.
	BoxAnsweredOwnPorts bool
}

func (a *App) waitForAgent(host, model string) (agentWaitResult, error) {
	budget := agentWaitBudget(model)
	sleep := 2 * time.Second
	if slowBootModel(model) {
		sleep = 3 * time.Second
	}
	var res agentWaitResult
	// a.installSawSetup is NOT cleared here: it is the install's memory, not
	// this wait's, and installSTROnBox clears it once per install.
	//
	// Said once per wait, not once per poll: #367's stuck source is forensics,
	// not an event.
	loggedStuckSetupSource := false
	forcedReboot := false
	deadline := time.Now().Add(budget)
	i := 0
	for time.Now().Before(deadline) {
		a.emitInstallHeartbeat()
		ctx, cancel := context.WithTimeout(a.appCtx(), 5*time.Second)
		_, ok := probeSTR(ctx, host)
		cancel()
		if ok {
			return res, nil
		}
		// The HTTP probe failed. On SoundTouch 10 (rhino) the desktop cannot
		// reach the agent's HTTP API at all, even when it is running fine: the
		// Bose firewall blocks the agent ports (the WORKING ST10 shows the same
		// reachable8888=False). A pure HTTP probe therefore reports a healthy box
		// as "agent not up" and the install wrongly fails. So every few polls,
		// confirm over SSH whether the agent PROCESS is actually up; that is the
		// authoritative success signal where the API is unreachable from the LAN.
		//
		// The same slot carries the speaker's own :8090 read (#873). No new
		// cadence: this is the one poll in four that already talks to the box,
		// and what it learns there cannot be learned afterwards.
		if i%4 == 3 {
			if a.boxAnswersBoseAPI(host) {
				res.BoxAnsweredOwnPorts = true
				oob, stuckSource := a.readBoxSetupState(host)
				if oob {
					if !res.SawSetupPhase {
						a.logger.Info("install_str: the speaker is running its OWN out-of-box setup while we wait for the agent; it drops off the network for minutes at a time in that state", "host", host)
					}
					res.SawSetupPhase = true
					a.installSawSetup = true
				} else if stuckSource && !loggedStuckSetupSource {
					// A DIFFERENT bug, said so once. The speaker is on the
					// network and answering; only its source is stuck on SETUP
					// (#367), which the agent clears by itself. It must never
					// be reported as the out-of-box setup above.
					loggedStuckSetupSource = true
					a.logger.Info("install_str: the speaker's source is stuck on SETUP (#367) but it is fully on the network; not an out-of-box setup", "host", host)
				}
			}
			if a.agentRunningViaSSH(host) {
				a.logger.Info("install_str: agent process is running on the box; treating as up despite the HTTP API being unreachable from the desktop (e.g. ST10 firewall)", "host", host)
				return res, nil
			}
			// A restart that stalled in init's shutdown scripts leaves the
			// speaker on its old boot with STR's files waiting on the NAND
			// (install_hungreboot.go). Forced once per wait; the boot only
			// starts now, so the speaker gets a fresh budget for it.
			if !forcedReboot && a.forceRebootIfHung(host) {
				forcedReboot = true
				deadline = time.Now().Add(budget)
			}
		}
		i++
		time.Sleep(sleep)
	}
	// Final SSH check before declaring failure, so a running agent on a box whose
	// HTTP API never became desktop-reachable is still recognised as installed.
	if a.agentRunningViaSSH(host) {
		a.logger.Info("install_str: agent process running on the box at the deadline; HTTP API unreachable from the desktop, treating as up", "host", host)
		return res, nil
	}
	return res, fmt.Errorf("STR agent on %s not reachable within %s", host, budget)
}

// agentRunningViaSSH reports whether the STR agent process is alive on the box,
// checked over SSH. This is the ground-truth "is the agent up" signal for boxes
// whose HTTP API is not reachable from the desktop (ST10 rhino: the Bose
// firewall blocks the agent ports even when the agent runs). Best-effort: SSH
// down or any error reads as "not running" so it never fakes success.
func (a *App) agentRunningViaSSH(host string) bool {
	if !tcpReachable(host, 22, 3*time.Second) {
		return false
	}
	// [s] keeps the grep from matching its own process line. -c counts matches.
	out, err := boxSSHOutput(host, "ps 2>/dev/null | grep -c '[s]treborn-armv7l'", 8*time.Second)
	if err != nil {
		return false
	}
	n := strings.TrimSpace(out)
	return n != "" && n != "0"
}

// ensureSpeakerLanguage sets the speaker's language when it was never set
// (sysLanguage 0). That is the last step of Bose's own out-of-box setup, and
// until it is done the speaker keeps showing its setup screen ("start the
// SoundTouch app") with STR installed and working. Two ways of joining the
// Wi-Fi skip it: Bose's own setup page on 192.168.1.1, which sets only the
// name and the network, and the app's chipset (goform) provisioning, which
// returns before its language step. Found on a second-hand Portable,
// 2026-10-13. Same value the app's own provisioning uses: the app's language,
// English when unknown. Best-effort: a read or write that fails is logged
// and the install goes on.
func (a *App) ensureSpeakerLanguage(host string) {
	cur, err := a.GetBoxLanguage(host)
	if err != nil || !languageUnset(cur) {
		return
	}
	lang := sticksetup.SysLanguageForLocale(a.appLocale())
	if err := a.SetBoxLanguage(host, lang); err != nil {
		a.logger.Warn("install_str: the speaker's language was never set and setting it failed", "host", host, "sysLanguage", lang, "err", err)
		return
	}
	a.logger.Info("install_str: set the speaker's language, its out-of-box setup had left it unset", "host", host, "sysLanguage", lang, "locale", a.appLocale())
}

// languageUnset reports whether a /language value is the firmware's "never
// set" 0. An empty or unreadable value is not evidence and is left alone.
func languageUnset(v string) bool { return strings.TrimSpace(v) == "0" }

// ensureSpeakerClock switches the speaker's clock display on when it is off,
// so a speaker shows the time in standby from the moment STR is on it (Jens,
// 2026-10-13: "should be on by default as soon as STR is installed"). The
// firmware ships it off and only the Bose app used to offer the switch. It
// keeps the speaker's own time zone and 12/24-hour format; a speaker with no
// zone set gets the desktop's current offset, as the settings page does. A
// speaker without a clock (no clockConfig to read) and a read that fails are
// left alone. Runs once, at install; switching it off again in the settings
// stays off.
func (a *App) ensureSpeakerClock(host string) {
	body, err := a.boseGet(host, "/clockDisplay")
	if err != nil || !clockDisplayOff(xmlTagOrAttr(body, "clockConfig", "userEnable")) {
		return
	}
	tz := xmlTagOrAttr(body, "clockConfig", "timezoneInfo")
	format24 := !strings.Contains(xmlTagOrAttr(body, "clockConfig", "timeFormat"), "12HOUR")
	offMin := 0
	if tz == "" || tz == "NOT_SET" {
		tz = ""
		_, off := time.Now().Zone()
		offMin = off / 60
	}
	if err := a.SetClockDisplay(host, true, tz, offMin, format24); err != nil {
		a.logger.Warn("install_str: could not switch the speaker's clock display on", "host", host, "err", err)
		return
	}
	a.logger.Info("install_str: switched the speaker's clock display on", "host", host, "timezone", tz, "offsetMin", offMin, "format24", format24)
}

// clockDisplayOff reports whether a clockConfig userEnable value says the
// clock is off. Only an explicit "false" counts.
func clockDisplayOff(v string) bool { return strings.TrimSpace(v) == "false" }
