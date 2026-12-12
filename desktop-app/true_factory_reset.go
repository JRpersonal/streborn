// True factory reset: SSH into the speaker and wipe the persistence
// files that Bose's hardware factory reset (Preset 1 + Vol-) leaves
// behind. Without this, /mnt/nv/BoseApp-Persistence/1/NetworkProfiles.xml
// keeps the speaker auto-rejoining its last Wi-Fi within seconds of
// every reboot, and the Bose iOS app's WAC discovery sees an
// "already-configured" speaker and disengages — making it impossible
// for the user to re-onboard via the official Bose app.
//
// Findings that drive this: live capture on rhino/sm2 ST10
// 2026-05-29 — the iPhone briefly joined the speaker's setup-AP,
// GET'd /info, saw <ipAddress>192.0.2.66</ipAddress> (already on
// <home Wi-Fi> from a leftover NetworkProfiles.xml), and disconnected without
// posting any credentials. Wiping NetworkProfiles.xml +
// SystemConfigurationDB.xml + STR's NAND wlan-creds and rebooting
// puts the speaker into pure OOB state so WAC can run end-to-end.

package main

import (
	"fmt"
	"strings"
	"time"
)

// TrueFactoryResetResult is the JSON-serialisable outcome of a true
// factory-reset attempt. Step lets the frontend show where we
// stopped on failure; WipedFiles is shown to the user so they can
// see what was actually cleared.
type TrueFactoryResetResult struct {
	Step       string   `json:"step"`
	OK         bool     `json:"ok"`
	Message    string   `json:"message"`
	Log        string   `json:"log"`
	WipedFiles []string `json:"wipedFiles"`
	// ButtonReset is true on a speaker whose Wi-Fi lives in its radio chip
	// (the BCO chassis: scm ST20 and ST30, Portable; no wlan0). Nothing here
	// can clear that store, but Bose's own button reset does (verified on a
	// scm ST20, 2026-11-15). There only STR's own Wi-Fi copies are removed,
	// so the agent cannot put the old network back, the speaker is not
	// restarted, and the owner is told to press the buttons.
	ButtonReset bool `json:"buttonReset,omitempty"`
	// Removed is true when the speaker was wiped and restarted, and the app
	// therefore took its entry off the speaker list: it comes up in setup
	// mode and leaves the network, and the Bose app sets it up again as a
	// new speaker, usually at another address. Kept on the button-reset path
	// and on every failure, where the speaker stays where it was.
	Removed bool `json:"removed,omitempty"`
}

// The seams of TrueFactoryReset, so a test can run it without a speaker.
var (
	tfrHandshake = sshHandshake
	tfrSSHOutput = boxSSHOutput
	tfrReboot    = boxReboot
	tfrEnableSSH = func(a *App, host string) bool { return a.enableSSHViaAgent(host) }
)

// TrueFactoryReset performs a deeper reset than Bose's hardware
// reset (Preset 1 + Vol-). SSH must be available — that requires
// either an STR-installed speaker (passwordless root via the
// /media/sda1/remote_services marker the STR stick lays down) or a
// stick currently inserted with that marker.
//
// Wipes:
//   - /mnt/nv/BoseApp-Persistence/1/NetworkProfiles.xml (forces OOB)
//   - /mnt/nv/BoseApp-Persistence/1/SystemConfigurationDB.xml
//     (clears Marge account, device name, account-mode)
//   - /mnt/nv/BoseApp-Persistence/1/AirPlay2_Home.xml (clears the
//     old HomeKit/AirPlay home pairing; otherwise iOS reconnects to
//     a stale home and refuses to re-add the speaker)
//   - /mnt/nv/streborn/wlan-creds (so STR's NAND-replay does not
//     re-provision the old SSID on the next boot, before the iPhone
//     gets a chance to do WAC)
//
// Preserves:
//   - STR install (run-override.sh, agent binary, certs, presets).
//   - Box clock state, debug logs.
//   - Bose firmware itself.
//
// After this call the speaker reboots and comes up in pure
// Setup-AP OOB. The user then opens the Bose iOS app and follows
// the normal onboarding flow.
func (a *App) TrueFactoryReset(host string) TrueFactoryResetResult {
	res := TrueFactoryResetResult{Step: "start"}
	if host == "" {
		res.Message = "host is required"
		return res
	}
	a.logger.Info("true_factory_reset: starting", "host", host)

	// Step 1: confirm SSH reachable + authenticated. Same handshake
	// idiom as install_str.go so the error classification is
	// consistent with the install flow.
	res.Step = "ssh-handshake"
	hello, helloErr := tfrHandshake(host, 4)
	if helloErr != nil || !strings.Contains(hello, "STR_SSH_OK") {
		// Since v0.8.1 an installed speaker keeps SSH closed unless the stick
		// is in, so this reset failed on nearly every speaker with "SSH
		// handshake failed" (2026-11-15, a fresh ST20). The STR agent is root
		// there and opens SSH on request, exactly as Remove STR does; the
		// reboot at the end closes it again (the marker lives in /tmp).
		if tfrEnableSSH(a, host) {
			hello, helloErr = tfrHandshake(host, 4)
		}
	}
	if helloErr != nil || !strings.Contains(hello, "STR_SSH_OK") {
		res.Log = hello
		res.Message = "SSH handshake to speaker failed: " + classifySSHError(hello, helloErr)
		// Every failed step must land in the log: a field bundle showed only
		// "starting" for a reset that never ran, so support could not tell a
		// completed wipe from a dead SSH port.
		a.logger.Warn("true_factory_reset: ssh handshake failed", "host", host, "err", helloErr, "message", res.Message)
		return res
	}

	// Step 2: wipe the persistence files and STR's wlan-creds, then
	// re-seed SystemConfigurationDB.xml with the pristine post-OOB
	// shape Bose's NetManager expects. Without this re-seed BoseApp
	// re-creates the file but may also re-write the OLD device name
	// from another cache; the explicit empty values are a hard reset.
	res.Step = "wipe-persistence"
	const wipeScript = `set -u
PERSIST=/mnt/nv/BoseApp-Persistence/1
NV_STR=/mnt/nv/streborn
WIPED=""
# A speaker without wlan0 keeps its Wi-Fi in its radio chip, which these
# Bose files do not reach: there only STR's own copies below go, and Bose's
# button reset does the rest (TrueFactoryResetResult.ButtonReset).
if [ -d /sys/class/net/wlan0 ]; then
echo "TFR_CHASSIS:wpa"
for f in NetworkProfiles.xml AirPlay2_Home.xml SPOTIFY.SpotifyConnectUserName.xml SPOTIFY.SpotifyAlexaUserName.xml; do
  if [ -f "$PERSIST/$f" ]; then
    rm -f "$PERSIST/$f" && WIPED="$WIPED $PERSIST/$f"
  fi
done
if [ -f "$PERSIST/SystemConfigurationDB.xml" ]; then
  rm -f "$PERSIST/SystemConfigurationDB.xml" && WIPED="$WIPED $PERSIST/SystemConfigurationDB.xml"
fi
cat > "$PERSIST/SystemConfigurationDB.xml" <<'XML'
<?xml version="1.0" encoding="UTF-8" ?>
<SystemConfiguration>
    <Password />
    <DeviceName />
    <AccountAssociatedEMail />
    <AccountUUID />
    <Locale />
    <acctMode />
    <isMultiDeviceAccount>true</isMultiDeviceAccount>
    <margeAuthServerToken />
    <powerSavingSettings powersaving_en="true" />
</SystemConfiguration>
XML
WIPED="$WIPED ${PERSIST}/SystemConfigurationDB.xml(reseeded)"
else
echo "TFR_CHASSIS:bco"
fi
if [ -f "$NV_STR/wlan-creds" ]; then
  rm -f "$NV_STR/wlan-creds" && WIPED="$WIPED $NV_STR/wlan-creds"
fi
for f in wlan-creds.superseded wlan-known.json; do
  if [ -f "$NV_STR/$f" ]; then
    rm -f "$NV_STR/$f" && WIPED="$WIPED $NV_STR/$f"
  fi
done
sync
echo "TFR_WIPED:$WIPED"
`
	out, err := tfrSSHOutput(host, wipeScript, 30*time.Second)
	res.Log = out
	if err != nil {
		res.Message = "wipe failed: " + classifySSHError(out, err)
		a.logger.Warn("true_factory_reset: wipe failed", "host", host, "err", err, "message", res.Message)
		return res
	}
	bco := false
	for _, line := range strings.Split(out, "\n") {
		if strings.TrimSpace(line) == "TFR_CHASSIS:bco" {
			bco = true
		}
		if strings.HasPrefix(line, "TFR_WIPED:") {
			res.WipedFiles = append(res.WipedFiles, strings.Fields(strings.TrimPrefix(line, "TFR_WIPED:"))...)
		}
	}
	if bco {
		// Before the empty-list check: a speaker that never had an STR copy
		// of its Wi-Fi has nothing to remove here, and that is fine. It used
		// to be wiped and restarted like an ST10 and came straight back on
		// its old network while the app said "done" (2026-11-15).
		res.Step = "button-reset"
		res.OK = true
		res.ButtonReset = true
		res.Message = "This speaker keeps its Wi-Fi in its radio chip, which only Bose's own reset clears. " +
			"Hold Preset 1 and Volume - on the speaker for about 10 seconds until it restarts, " +
			"then set it up with the Bose app. STR stays installed."
		a.logger.Info("true_factory_reset: radio-chip speaker, STR's Wi-Fi copies removed, the owner finishes with the button reset",
			"host", host, "wipedCount", len(res.WipedFiles))
		return res
	}
	if len(res.WipedFiles) == 0 {
		res.Message = "wipe returned no file list — script may have failed silently. See log."
		a.logger.Warn("true_factory_reset: wipe returned no file list", "host", host)
		return res
	}
	a.logger.Info("true_factory_reset: persistence wiped",
		"host", host, "wipedCount", len(res.WipedFiles))

	// Step 3: reboot. The connection drops mid-command, which is
	// the expected non-zero exit — use fire-and-forget so we don't
	// treat the drop as failure.
	res.Step = "reboot"
	_ = tfrReboot(host)

	// The speaker comes up in setup mode and leaves the network, so its entry
	// would only sit in the list as unreachable while the app keeps polling
	// it (2026-12-12, an ST10). Forgotten without RemoveSpeakerFromList's
	// "does it answer" refusal: it may answer for a few seconds yet while it
	// goes down. An OTA pin would keep it shown as mid-update, so it goes too.
	// The tombstone keeps discovery from bringing it straight back while it is
	// still answering on its way down. Once the Bose app has set it up again,
	// discovery finds it as a new one.
	a.clearPostOTA(host)
	a.tombstoneResetSpeaker(host)
	a.forgetSpeakerEntry(host)
	res.Removed = true
	a.logger.Info("true_factory_reset: speaker taken off the list", "host", host)

	res.Step = "done"
	res.OK = true
	res.Message = fmt.Sprintf("Speaker wiped (%d entries) and rebooted. "+
		"Wait ~60 s, then open the Bose iOS app and follow the normal onboarding flow. "+
		"The speaker will appear as a brand-new device.",
		len(res.WipedFiles))
	a.logger.Info("true_factory_reset: done",
		"host", host, "wipedCount", len(res.WipedFiles))
	return res
}
