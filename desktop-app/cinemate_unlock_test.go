package main

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

// The CineMate 220 (lisa/sm2/SMSC) install failed at restarting-after-unlock on
// every attempt from 2026-12-27 to 2026-12-31. The stick-free unlock DID open
// :22 (the 2026-12-29 v1.26.2 report caught port 22 answering
// SSH-2.0-OpenSSH_6.6), but at a delay no fixed budget bounds, and STR's
// recovery restart closed the port again just as it came up. These tests pin
// the fix: the plain unlock's recovery no longer restarts the speaker, it keeps
// watching :22, and the install reports an up-but-not-yet-open box honestly.

// recoveryNeedsReboot is the safety invariant: only the live-responder
// bootstrap (a LAN-IP marge URL the box must stop dialing) restarts the
// speaker. The plain unlock injects a dead str-setup.invalid host, harmless to
// leave in place, so it must NOT restart - a restart is what closed the
// late-opening :22.
func TestRecoveryNeedsReboot(t *testing.T) {
	if recoveryNeedsReboot(false) {
		t.Error("the plain .invalid unlock must NOT restart the speaker on recovery")
	}
	if !recoveryNeedsReboot(true) {
		t.Error("the live-responder bootstrap must restart the speaker off its LAN-IP marge URL")
	}
}

// The box-up verdict is its own sentinel: the box is up and answering, not
// booting, so it must not be mistaken for errUnlockDidNotOpenSSH (which the
// install narrates as "still booting").
func TestUnlockBoxUpErrorIsDistinct(t *testing.T) {
	if errors.Is(errUnlockDidNotOpenSSHBoxUp, errUnlockDidNotOpenSSH) {
		t.Error("the box-up verdict must not satisfy errors.Is(errUnlockDidNotOpenSSH)")
	}
	if errors.Is(errUnlockDidNotOpenSSH, errUnlockDidNotOpenSSHBoxUp) {
		t.Error("errUnlockDidNotOpenSSH must not satisfy errors.Is(the box-up verdict)")
	}
}

// The watch after the plain unlock has to comfortably cover the delays actually
// seen: :22 opened near 180 s on the 2026-12-29 attempt and had not opened by
// 240 s on 2026-12-31. The total budget (the unlock's own wait plus the late
// watch) must leave real headroom past 240 s, since not restarting means a
// longer watch costs only wait time on a genuine failure.
func TestPlainUnlockWatchCoversTheObservedDelays(t *testing.T) {
	total := agentWaitBudget("Cinemate") + unlockExtraWait + lateSSHWait + unlockLateWatch
	if total < 300*time.Second {
		t.Errorf("plain-unlock :22 watch is only %s; it must comfortably exceed the 240 s a CineMate 220 was seen to need", total)
	}
}

func readSrc(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	return string(b)
}

// The fix is a control-flow choice that needs a live speaker in a precise state
// to exercise, so it is asserted on the source, the way the other preflight
// tests are. The plain (non-bootstrap) recovery must route to the no-restart
// watch, and the restart memory must only be taken when the recovery actually
// restarts.
func TestPlainUnlockRecoveryDoesNotRestart(t *testing.T) {
	code := funcBody(t, readSrc(t, "sshunlock.go"), "func (a *App) ensureSSHOpen(")

	watch := strings.Index(code, "a.restoreStockBoseURLsWatchingSSH(host)")
	reboot := strings.Index(code, "a.restoreStockBoseURLsAndReboot(host)")
	if watch < 0 {
		t.Fatal("the plain recovery no longer watches :22 without restarting (restoreStockBoseURLsWatchingSSH is gone)")
	}
	if reboot < 0 {
		t.Fatal("the bootstrap recovery no longer restarts (restoreStockBoseURLsAndReboot is gone)")
	}
	// The reboot recovery must be gated behind recoveryNeedsReboot, and the
	// watch recovery behind its else.
	gate := strings.Index(code, "if recoveryNeedsReboot(ranBootstrap) {")
	if gate < 0 || gate > reboot {
		t.Error("the restart recovery must be gated behind recoveryNeedsReboot(ranBootstrap)")
	}

	// markUnlockReboot (which makes a later press report "still starting up")
	// must only run when the recovery actually restarted the box; on the plain
	// no-restart path the box is up and a retry must be allowed.
	mark := strings.Index(code, "markUnlockReboot(host)")
	if mark < 0 {
		t.Fatal("markUnlockReboot is gone from ensureSSHOpen")
	}
	if mark < gate {
		t.Error("markUnlockReboot must sit under the recoveryNeedsReboot gate, not before it")
	}

	// The plain path must flip the verdict to the box-up sentinel.
	if !strings.Contains(code, "failErr = errUnlockDidNotOpenSSHBoxUp") {
		t.Error("the plain no-restart recovery must report errUnlockDidNotOpenSSHBoxUp")
	}
}

// The box-up verdict must map to the install-access-late advice, which carries
// no stick, power-cut or firewall step (none applies: the box is up, it just
// opens its access a little late), and it must be classified before the
// rebootedByUs blocks whose "still booting" wording would otherwise win.
func TestInstallAccessLateMessage(t *testing.T) {
	code := readInstallSrc(t)

	sentinel := strings.Index(code, "errors.Is(unlockErr, errUnlockDidNotOpenSSHBoxUp)")
	if sentinel < 0 {
		t.Fatal("the install no longer handles the box-up verdict (errUnlockDidNotOpenSSHBoxUp)")
	}
	rebooted := strings.Index(code, "if rebootedByUs && errors.Is(unlockErr, errBootstrapAccountRefused) {")
	if rebooted < 0 || sentinel > rebooted {
		t.Error("the box-up verdict must be classified before the rebootedByUs blocks")
	}
	if !strings.Contains(code, `res.Code = "install-access-late"`) {
		t.Error("the box-up verdict must carry the install-access-late code")
	}
	if !strings.Contains(code, "installAccessLateAdvice") {
		t.Error("the box-up verdict must use installAccessLateAdvice")
	}

	// The advice itself must not send the owner after a stick, a power cut or a
	// firewall: on this path the box is up and none of those is the problem.
	adv := readSrc(t, "app_transport.go")
	body := funcBodyConst(adv, "installAccessLateAdvice")
	for _, banned := range []string{"stick", "without power", "firewall", "antivirus"} {
		if strings.Contains(strings.ToLower(body), banned) {
			t.Errorf("installAccessLateAdvice must not mention %q: the box is up, that is not the fix", banned)
		}
	}
}

// funcBodyConst returns the single-line (or quoted) value of a top-level const
// declaration, enough to assert what a piece of advice does and does not say.
func funcBodyConst(src, name string) string {
	i := strings.Index(src, name+" = ")
	if i < 0 {
		return ""
	}
	rest := src[i:]
	if j := strings.Index(rest, "\n\n"); j > 0 {
		return rest[:j]
	}
	return rest
}
