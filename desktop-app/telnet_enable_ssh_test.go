package main

import (
	"strings"
	"testing"
)

// TestBuildEnableSSHCommands asserts the exact stick-free unlock sequence: all
// four sys-configuration keys plus envswitch, with the remote_services/sshd
// injection present on BOTH margeServerUrl and the envswitch marge slot (the
// #519 full-config superset that covers every variant), and every value
// double-quoted so the box command parser keeps the injection as one argument.
func TestBuildEnableSSHCommands(t *testing.T) {
	base := "https://str-setup.invalid"
	cmds := buildEnableSSHCommands(base)
	if len(cmds) != 5 {
		t.Fatalf("want 5 commands, got %d: %v", len(cmds), cmds)
	}
	inj := base + remoteServicesInjection
	want := []string{
		`sys configuration bmxRegistryUrl "` + base + `/bmx/registry/v1/services"`,
		`sys configuration statsServerUrl "` + base + `"`,
		`sys configuration margeServerUrl "` + inj + `"`,
		`sys configuration swUpdateUrl "` + base + `/updates/soundtouch"`,
		`envswitch boseurls set "` + inj + `" "` + base + `/updates/soundtouch"`,
	}
	for i := range want {
		if cmds[i] != want[i] {
			t.Errorf("command %d:\n got %q\nwant %q", i, cmds[i], want[i])
		}
	}

	// The injection must ride the runtime margeServerUrl (the layer ginger/taigan
	// actually re-read in live testing) AND the envswitch layer (used by rhino).
	margeSysConfig, envswitch := cmds[2], cmds[4]
	if !strings.Contains(margeSysConfig, remoteServicesInjection) {
		t.Error("sys configuration margeServerUrl is missing the injection")
	}
	if !strings.Contains(envswitch, remoteServicesInjection) {
		t.Error("envswitch boseurls is missing the injection")
	}

	// Every command must be balanced-quoted so a value with spaces/semicolons
	// stays one argument on the box.
	for _, c := range cmds {
		if strings.Count(c, `"`)%2 != 0 {
			t.Errorf("unbalanced quotes in %q", c)
		}
	}
}

// TestBuildResetBoseURLCommands asserts the cleanup restores the stock hosts and
// carries no leftover injection.
func TestBuildResetBoseURLCommands(t *testing.T) {
	cmds := buildResetBoseURLCommands()
	joined := strings.Join(cmds, "\n")
	if strings.Contains(joined, remoteServicesInjection) {
		t.Error("reset commands must not contain the injection")
	}
	for _, want := range []string{stockBoseURLs.marge, stockBoseURLs.stats, stockBoseURLs.swUpdate, stockBoseURLs.bmx} {
		if !strings.Contains(joined, want) {
			t.Errorf("reset commands missing stock URL %q", want)
		}
	}
	if !strings.Contains(joined, `envswitch boseurls set "`+stockBoseURLs.marge+`"`) {
		t.Error("reset must also clear the envswitch layer")
	}
	// ORDER IS PART OF THE CONTRACT, the same rule as the bootstrap: envswitch
	// commits the runtime layer as it stands, so the stock sys configuration
	// writes (statsServerUrl and bmxRegistryUrl have no envswitch form) must be
	// committed by an envswitch written AFTER them, or they do not survive the
	// restart. The command list must therefore END with an envswitch, after the
	// four sys configuration lines.
	if !strings.HasPrefix(cmds[0], "envswitch boseurls set") {
		t.Errorf("reset must open with envswitch (clean layer if the session drops): %q", cmds[0])
	}
	last := cmds[len(cmds)-1]
	if !strings.HasPrefix(last, "envswitch boseurls set") {
		t.Errorf("reset must END with envswitch so the stock sys configuration writes are committed: %q", last)
	}
	lastEnv, lastBmx := -1, -1
	for i, c := range cmds {
		if strings.HasPrefix(c, "envswitch boseurls set") {
			lastEnv = i
		}
		if strings.HasPrefix(c, `sys configuration bmxRegistryUrl`) {
			lastBmx = i
		}
	}
	if lastBmx < 0 || lastEnv <= lastBmx {
		t.Errorf("the stock bmxRegistryUrl write (idx %d) must come before the final envswitch (idx %d)", lastBmx, lastEnv)
	}
}

// TestBuildBootstrapEnableSSHCommands asserts the factory-reset injection rides
// BOTH the envswitch layer (what ginger/taigan load at boot) and the runtime
// margeServerUrl, points at the live local marge base, keeps a reachable http
// base before the "/;" shell break, and stays balanced-quoted.
func TestBuildBootstrapEnableSSHCommands(t *testing.T) {
	base := "http://192.0.2.10:19080/"
	cmds := buildBootstrapEnableSSHCommands(base)
	if len(cmds) != 2 {
		t.Fatalf("want 2 commands, got %d: %v", len(cmds), cmds)
	}
	inj := base + remoteServicesInjection
	// ORDER IS PART OF THE CONTRACT: sys configuration first, envswitch last.
	// envswitch commits the runtime layer as it stands when it runs, so a
	// sys configuration write after it does not survive the reboot
	// (measured on a SoundTouch 20 with a poisoned box,
	// gesellix/Bose-SoundTouch#471). The old order made the second write
	// decorative.
	want := []string{
		`sys configuration margeServerUrl "` + inj + `"`,
		`envswitch boseurls set "` + inj + `" "` + base + `update"`,
	}
	for i := range want {
		if cmds[i] != want[i] {
			t.Errorf("command %d:\n got %q\nwant %q", i, cmds[i], want[i])
		}
	}
	for _, c := range cmds {
		if !strings.Contains(c, remoteServicesInjection) {
			t.Errorf("command missing injection: %q", c)
		}
		if strings.Count(c, `"`)%2 != 0 {
			t.Errorf("unbalanced quotes in %q", c)
		}
		// The reachable http base must survive intact before the shell break so the
		// box still connects to the responder (that is what keeps the check cycle
		// alive); the ";" starts the payload.
		if !strings.Contains(c, base+";") && !strings.Contains(c, base+`update`) {
			t.Errorf("command lost the reachable base before the shell break: %q", c)
		}
	}
}
