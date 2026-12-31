// Stick-free SSH unlock over the Bose :17000 TAP diagnostic shell.
//
// The stock firmware exposes a telnet-style command shell on TCP 17000 that
// accepts `envswitch boseurls set "<marge>" "<swupdate>"` and
// `sys configuration <key> "<value>"`. Writing a shell payload into the cloud
// URLs makes the firmware run it the next time it re-parses those URLs (a
// marge/boseurls check, or a boot): the payload touches the remote_services
// marker sshd gates on and starts sshd. Once :22 is open, RepairInstallViaSSH
// pushes STR over SSH with no USB stick at all - so a SoundTouch 300, Portable
// or SA-4 (none of which reliably read the stick at boot) can be converted
// without a stick or an adapter.
//
// Credit: the technique is from the gesellix/Bose-SoundTouch community
// (issues #471, #515, #519). This is an independent Go port for STR.
//
// Reliability, from live testing on ST300 (ginger) and Portable (taigan): the
// payload only fires when the box actually does a marge/boseurls check, and a
// box only checks when it has a marge account. A used box that still carries a
// Bose margeAccountUUID checks on its own; a factory-fresh box (empty UUID -
// every new Portable/ST20) never does. enableSSHViaTelnet therefore SEEDS a
// throwaway account over :17000 first (`envswitch accountid set`, see
// unlockAccountID) so every box checks, then injects and sends `sys reboot` to
// trigger the check on the next boot without the user touching the speaker. This
// account seed - firewall-free, no local responder - is what opened :22 on the
// taigan Portable, whose empty UUID had made every prior injection inert. A
// heavier local-responder variant (enableSSHViaTelnetBootstrap,
// telnet_bootstrap_marge.go) remains as a fallback for the uninstall path.

package main

import (
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/JRpersonal/streborn/anonymise"
)

// remoteServicesInjection is appended to the marge URL. When the firmware next
// shells out that URL it runs these commands: touch the remote_services marker
// sshd checks for, then start sshd. The whole value is double-quoted in the
// telnet command because it contains spaces and semicolons. The trailing " #"
// is defensive: if a firmware build shells out the URL with a path appended
// (curl $margeServerUrl/streaming/...), the "#" comments out that suffix so the
// last command stays `/etc/init.d/sshd start` instead of becoming
// `/etc/init.d/sshd start/streaming/...` (which would not start sshd). It is
// harmless on builds that append nothing.
const remoteServicesInjection = ";touch /tmp/remote_services;/etc/init.d/sshd start #"

// remoteServicesInjectionCore is remoteServicesInjection WITHOUT the defensive
// trailing " #". A read-back is matched against this, not the whole string: the
// firmware drops the trailing " #" when it reloads the value into its running
// config, so a reloaded injection no longer contains remoteServicesInjection
// verbatim and would otherwise read as clean (Low).
const remoteServicesInjectionCore = ";touch /tmp/remote_services;/etc/init.d/sshd start"

// unlockAccountID is a throwaway marge account id STR seeds over :17000 with
// `envswitch accountid set` before injecting. It is the key to a stick-free
// unlock on a box with no residual Bose account (every factory-fresh Portable /
// ST20, whose /info shows an empty margeAccountUUID): the SSH injection only
// fires when the box actually runs its periodic marge check, and a box with no
// account never checks on its own. Seeding an account makes the box populate
// margeAccountUUID (verified live: /info reflects it immediately) and start
// checking, so on the next boot it shells out the injected margeServerUrl and
// sshd comes up. Proven on a taigan Portable: with an account seeded, :22 opened
// ~60 s after reboot; without it, the identical injection never fired. Seven
// digits stays within the id length every SoundTouch firmware accepts (gesellix
// IsValidAccountID); STR's autopair later replaces it with the real STR account,
// and it is a dead post-cloud-shutdown id regardless.
const unlockAccountID = "9999999"

// telnetEnableBase is the placeholder cloud host used while unlocking SSH on a
// box that still does marge checks on its own. A reserved .invalid name
// (RFC 6761) fails DNS instantly, so the injected `<tool> <base>` fails fast and
// the `;touch;sshd` payload runs without waiting on a network timeout.
// resetBoseURLsViaTelnet restores the real hosts after. (The factory-reset path
// instead points the base at a live local marge; see telnet_bootstrap_marge.go.)
const telnetEnableBase = "https://str-setup.invalid"

// stockBoseURLs are the factory cloud URLs restored after a stick-free unlock,
// so no command injection lingers in the box config and STR's marge interception
// (which catches streaming.bose.com via /etc/hosts) works normally. Values read
// live from a stock SoundTouch 300 and Portable on FW 27.0.6.
var stockBoseURLs = struct{ marge, stats, swUpdate, bmx string }{
	marge:    "https://streaming.bose.com",
	stats:    "https://events.api.bosecm.com",
	swUpdate: "https://worldwide.bose.com/updates/soundtouch",
	bmx:      "https://content.api.bose.io/bmx/registry/v1/services",
}

// buildEnableSSHCommands returns the ordered :17000 command list that writes the
// enable-SSH injection. It writes BOTH the envswitch persistence layer (used by
// rhino/sm2 boxes, where it reflects in /info margeURL) AND all four
// `sys configuration` runtime keys (used by ginger/taigan, where envswitch does
// not reflect in getpdo/`/info` but sys configuration does) - the #519
// full-config superset, so one sequence covers every variant. Pure and
// hardware-free so it can be unit-tested.
func buildEnableSSHCommands(base string) []string {
	inj := base + remoteServicesInjection
	swu := base + "/updates/soundtouch"
	return []string{
		`sys configuration bmxRegistryUrl "` + base + `/bmx/registry/v1/services"`,
		`sys configuration statsServerUrl "` + base + `"`,
		`sys configuration margeServerUrl "` + inj + `"`,
		`sys configuration swUpdateUrl "` + swu + `"`,
		`envswitch boseurls set "` + inj + `" "` + swu + `"`,
	}
}

// buildResetBoseURLCommands returns the :17000 command list that restores stock
// cloud URLs (removing the injection).
//
// ORDER MATTERS, the same rule buildBootstrapEnableSSHCommands documents:
// `envswitch boseurls set` commits the runtime layer as it stands, and a
// `sys configuration` write issued AFTER it does not survive the restart. The
// old order (envswitch first, then the four sys configuration lines) therefore
// left statsServerUrl and bmxRegistryUrl, which have no envswitch form, on the
// injection's str-setup.invalid after the restart: seen in five of the CineMate
// 220 bundles, and once (2026-12-29 11:38) the whole injection was back. So the
// four sys configuration stock writes run FIRST and envswitch commits them LAST.
// envswitch is ALSO written first, so that a TAP session that drops mid-sequence
// still leaves the persistent marge/swUpdate layer clean rather than on the
// injection.
func buildResetBoseURLCommands() []string {
	return []string{
		`envswitch boseurls set "` + stockBoseURLs.marge + `" "` + stockBoseURLs.swUpdate + `"`,
		`sys configuration margeServerUrl "` + stockBoseURLs.marge + `"`,
		`sys configuration statsServerUrl "` + stockBoseURLs.stats + `"`,
		`sys configuration swUpdateUrl "` + stockBoseURLs.swUpdate + `"`,
		`sys configuration bmxRegistryUrl "` + stockBoseURLs.bmx + `"`,
		`envswitch boseurls set "` + stockBoseURLs.marge + `" "` + stockBoseURLs.swUpdate + `"`,
	}
}

// tapConn is a thin client for the Bose :17000 TAP command shell.
type tapConn struct {
	conn net.Conn
}

// dialTAP connects to :17000 and drains the initial "->" banner.
func dialTAP(host string, timeout time.Duration) (*tapConn, error) {
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, "17000"), timeout)
	if err != nil {
		return nil, err
	}
	t := &tapConn{conn: conn}
	t.drain(1500 * time.Millisecond)
	return t, nil
}

// drain reads until an idle gap after a "->"-terminated reply, or maxWindow
// elapses. The TAP shell echoes the command, an optional result, then "->".
func (t *tapConn) drain(maxWindow time.Duration) string {
	var sb strings.Builder
	buf := make([]byte, 4096)
	deadline := time.Now().Add(maxWindow)
	for time.Now().Before(deadline) {
		_ = t.conn.SetReadDeadline(time.Now().Add(400 * time.Millisecond))
		n, err := t.conn.Read(buf)
		if n > 0 {
			sb.Write(buf[:n])
			// The prompt is the end of the reply, so once it has arrived there is
			// nothing more to wait for. Returning here instead of only after the
			// next 400 ms read-timeout shortens every :17000 command: the unlock
			// sends dozens of them, so this is most of its wall-clock time.
			if strings.HasSuffix(strings.TrimSpace(sb.String()), "->") {
				break
			}
		}
		if err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				if sb.Len() > 0 && strings.HasSuffix(strings.TrimSpace(sb.String()), "->") {
					break
				}
				continue
			}
			break
		}
	}
	return sb.String()
}

// send writes a command and returns the drained reply.
func (t *tapConn) send(cmd string) (string, error) {
	if _, err := t.conn.Write([]byte(cmd + "\r\n")); err != nil {
		return "", err
	}
	return t.drain(2500 * time.Millisecond), nil
}

func (t *tapConn) close() { _ = t.conn.Close() }

// sendAndLog runs one TAP command, appends a "-> cmd\nreply" line to log, and
// returns the transport error (nil on a clean round-trip). A firmware that does
// not expose a given key replies "Command not found" / "Invalid Command"; that
// is not a transport error, so the caller keeps going with the remaining
// commands (best-effort, fallback-first). Shared by every :17000 command loop so
// the log format and abort semantics live in one place.
func sendAndLog(t *tapConn, log *strings.Builder, cmd string) error {
	reply, err := t.send(cmd)
	fmt.Fprintf(log, "-> %s\n%s\n", cmd, strings.TrimSpace(reply))
	return err
}

// unlockExtraWait is what the unlock waits beyond an ordinary restart. SSH only
// opens once the speaker's own marge check has run the injection, some time
// after its ports answer again. A CineMate 220 answered on :8090 after 70 s, had
// no SSH when the 180 s were up, and was seen with it open a few seconds later,
// after the stock addresses were back and the next restart was sent (2026-12-29).
// On 12-31 it had not opened after 240 s either; see unlockwatch.go.
const unlockExtraWait = 60 * time.Second

// waitForSSHOpen polls TCP :22 until it accepts a connection or budget elapses.
// Used by the bootstrap; the plain unlock waits with awaitShell.
func (a *App) waitForSSHOpen(host string, budget time.Duration) bool {
	deadline := time.Now().Add(budget)
	for time.Now().Before(deadline) {
		if tcpReachable(host, 22, 2*time.Second) {
			return true
		}
		a.emitInstallHeartbeat()
		time.Sleep(4 * time.Second)
	}
	return false
}

// enableSSHViaTelnet performs the full stick-free unlock over :17000: it seeds a
// throwaway marge account (so a box with no residual account still runs the
// marge check the injection rides on), writes the enable-SSH injection, reboots
// the box to trigger it, and polls :22 up to a model-aware budget. Returns
// whether SSH came up and a redaction-free command log for diagnostics. This one
// path now covers both used boxes (residual Bose UUID) and factory-fresh ones
// (empty UUID): the account seed is what made the previously-stuck taigan
// Portable open :22 (its /info UUID was empty, so it never checked marge, so the
// injection never fired - see unlockAccountID). The placeholder .invalid base
// means nothing on the LAN is left pointed at a live host on failure, so this
// path needs no recovery reset.
func (a *App) enableSSHViaTelnet(host, model string, w *sshWatch) (bool, string) {
	var log strings.Builder
	env := a.unlockEnv()
	t, err := env.dial(host)
	if err != nil {
		a.logger.Info("telnet-enable: :17000 not reachable, cannot unlock SSH stick-free", "host", host, "err", err)
		return false, "port 17000 not reachable: " + err.Error()
	}
	// Read the configuration BEFORE writing anything. A box that does not
	// come back from the reboot below cannot be asked afterwards, so this is
	// the only record of what it was carrying: #966 (SoundTouch 20 dark,
	// 2026-09-15) could say what STR sent and not what the speaker held.
	// Bracketing the write also shows which of the five values changed.
	if v, _ := t.send("getpdo CurrentSystemConfiguration"); strings.TrimSpace(v) != "" {
		fmt.Fprintf(&log, "-> getpdo CurrentSystemConfiguration (before)\n%s\n", strings.TrimSpace(v))
	}
	// Seed a throwaway marge account first so a box with no residual Bose account
	// still runs the marge check the injection rides on (see unlockAccountID).
	// Best-effort: a firmware that rejects `envswitch accountid` still gets the
	// injection written below, so log and keep going rather than abort.
	//
	// Not on a speaker that has its own account and lists Deezer: it checks by
	// itself, and its Deezer login cannot be replaced once lost, so its account
	// stays untouched until the install has saved that login (deezer_backup.go).
	if a.boxCarriesDeezerAccount(host) {
		fmt.Fprintf(&log, "-> (no account seed: the speaker has its own account and a Deezer entry)\n")
		a.logger.Info("telnet-enable: speaker has its own account and a Deezer entry, unlocking without the placeholder account", "host", host)
	} else if serr := sendAndLog(t, &log, "envswitch accountid set "+unlockAccountID); serr != nil {
		a.logger.Warn("telnet-enable: seeding marge account failed (continuing to inject anyway)", "host", host, "err", serr)
	}
	for _, cmd := range buildEnableSSHCommands(telnetEnableBase) {
		if serr := sendAndLog(t, &log, cmd); serr != nil {
			t.close()
			a.logger.Warn("telnet-enable: command transport failed", "host", host, "cmd", cmd, "err", serr)
			return false, log.String()
		}
	}
	if v, _ := t.send("getpdo CurrentSystemConfiguration"); strings.TrimSpace(v) != "" {
		fmt.Fprintf(&log, "-> getpdo CurrentSystemConfiguration (after)\n%s\n", strings.TrimSpace(v))
	}
	// Reboot to trigger the boot-time URL re-parse without the user touching the
	// speaker. This is STR's advantage over the manual CLI flow.
	w.enter(unlockPhaseFirstStart)
	// Tell the watch a restart was sent, so it credits the :17000 ledger when it
	// actually sees the speaker go down. The command alone is not proof it
	// restarted (H1); the watch does not block the wait for :22 that follows.
	w.rebootSent()
	sendTAPReboot(t, host)
	t.close()
	boxSSHClients.invalidateHost(host)
	a.logger.Info("telnet-enable: injection written and sys reboot sent; polling for SSH", "host", host, "model", model)

	opened := a.awaitShell(w, env.firstStart(model), 0)
	if !opened {
		// Open but not answering as a shell yet: the install's own handshake
		// has more patience, and always got its turn here.
		opened, _ = w.openFor()
	}
	// Prove whether the account seed actually took. The injection rides on the
	// box's periodic marge check, which a box with an empty margeAccountUUID
	// never runs, and the seed (`envswitch accountid set`) is meant to populate
	// it. getpdo CurrentSystemConfiguration (logged above) does NOT contain
	// margeAccountUUID, so a transcript from a failed Wave could not say whether
	// the seed landed (2026-11-15). Read /info now - after the seed and the
	// reboot - and record margeAccountUUID (present/empty, value hashed the way
	// the bundle scrubber hashes it) so the next diagnostic is conclusive.
	state := a.margeUUIDState(host)
	fmt.Fprintf(&log, "-> GET :8090/info margeAccountUUID (after seed+reboot)\n%s\n", state)
	a.logger.Info("telnet-enable: margeAccountUUID after account seed and reboot", "host", host, "state", state)
	if opened {
		a.logger.Info("telnet-enable: SSH opened stick-free via :17000 unlock", "host", host)
		return true, log.String()
	}
	a.logger.Info("telnet-enable: SSH did not open within budget (box may need a physical power cycle; a factory-fresh box whose account seed did not take never checks in with marge and does not run the injection, see the margeAccountUUID line in the unlock log)", "host", host)
	return false, log.String()
}

// margeUUIDState reads GET :8090/info and returns a one-line, log-safe
// description of margeAccountUUID: whether it is populated and, when it is, a
// hashed form of its value (MARGE#<hash>, the same anonymise.HashShort the
// diagnostic-bundle exporter uses in anonymizeBoseInfoXML), so no raw account id
// is ever written to a transcript. On a read error (box still booting, off the
// LAN) it says so rather than guessing, so the transcript distinguishes "seed
// did not take" from "could not ask".
func (a *App) margeUUIDState(host string) string {
	body, err := a.boseGet(host, "/info")
	if err != nil {
		return "unknown (/info unreachable: " + err.Error() + ")"
	}
	v, found := margeUUIDFromInfo(body)
	switch {
	case !found:
		return "unknown (no margeAccountUUID element in /info)"
	case v == "":
		return "empty (the account seed did NOT populate margeAccountUUID on this box)"
	default:
		return "present MARGE#" + anonymise.HashShort(v)
	}
}

// errRestoreNotConfirmed: the restore commands went out cleanly but a read-back
// still did not show all four stock addresses (or still showed the injection),
// so STR cannot say the speaker's own settings are back. A firmware that does
// not accept `sys configuration` answers each write without an error AND without
// "OK" (envswitch can too, gesellix #515), so the only honest check is to read
// the configuration back; this is returned when that read does not agree.
var errRestoreNotConfirmed = errors.New("the stock cloud addresses were written but a read-back did not confirm them")

// resetBoseURLsViaTelnet restores stock cloud URLs over :17000 after a stick-free
// unlock, removing the command injection so STR's own marge interception takes
// over and no injection lingers. Retried, because leaving the box pointed at the
// injection URL is the worst outcome of this whole flow: retries take a
// just-reachable box and make the restore reliable.
//
// A clean write is NOT taken as success (M1): a chassis that does not expose
// `sys configuration` answers every write without a transport error and often
// without "OK", so the stock values would silently not land. The configuration
// is therefore read back with `getpdo` and all four stock addresses must be
// present, and the injection gone, before this returns nil. If the writes land
// but the read-back never agrees, it returns errRestoreNotConfirmed so the
// caller tells the owner the settings are NOT back rather than claiming they are.
func (a *App) resetBoseURLsViaTelnet(host string) error {
	var lastErr error
	retry := a.unlockEnv().restoreRetry
	if retry == 0 {
		retry = 3 * time.Second
	}
	for attempt := 0; attempt < 4; attempt++ {
		if attempt > 0 {
			time.Sleep(retry)
		}
		t, err := a.unlockEnv().dial(host)
		if err != nil {
			lastErr = err
			continue
		}
		var log strings.Builder
		ok := true
		for _, cmd := range buildResetBoseURLCommands() {
			if serr := sendAndLog(t, &log, cmd); serr != nil {
				lastErr = serr
				ok = false
				break
			}
		}
		if ok {
			// Confirm by reading the configuration back, in the same session and
			// before the caller's closing restart. "OK" alone is not trusted.
			reply, _ := t.send("getpdo CurrentSystemConfiguration")
			t.close()
			if boseURLsAreStock(reply) {
				return nil
			}
			lastErr = errRestoreNotConfirmed
			a.logger.Warn("telnet-enable: wrote the stock boseurls but the read-back did not confirm them; retrying", "host", host, "reply", strings.TrimSpace(reply))
			continue
		}
		t.close()
	}
	return lastErr
}

// boseURLsAreStock reports whether a getpdo read-back shows all four stock cloud
// addresses and no trace of the unlock injection. The sshd payload is matched by
// its core (remoteServicesInjectionCore), since the firmware drops the trailing
// " #" when it reloads the value (Low).
func boseURLsAreStock(reply string) bool {
	if strings.Contains(reply, telnetEnableBase) || strings.Contains(reply, remoteServicesInjectionCore) {
		return false
	}
	for _, u := range []string{stockBoseURLs.marge, stockBoseURLs.stats, stockBoseURLs.swUpdate, stockBoseURLs.bmx} {
		if !strings.Contains(reply, u) {
			return false
		}
	}
	return true
}
