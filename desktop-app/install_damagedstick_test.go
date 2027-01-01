package main

import (
	"log/slog"
	"os"
	"regexp"
	"strings"
	"testing"

	"streborn-app/agentbin"
)

// install.sh refuses a damaged boot script on the stick with a line whose words
// the app must read as a stick failure, and then install over the network by
// itself. The line is taken from install.sh, so rewording it there fails here.
func TestDamagedStickScriptLeadsToTheNetworkInstall(t *testing.T) {
	if agentbin.Available() {
		t.Skip("with an embedded agent the network install would really start against the fake speaker")
	}
	src, err := os.ReadFile("../usb-stick/install.sh")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`echo "(ERROR: \$f is damaged [^"]*)" >&2`).FindSubmatch(src)
	if m == nil {
		t.Fatal("install.sh no longer refuses a damaged boot script")
	}
	// The test below replaces this one, and a test build carries no agent.
	if !strings.Contains(readInstallSrc(t), "return len(agentbin.Bytes()) > 0 && tcpReachable(host, 22, 4*time.Second)") {
		t.Error("stickBypassPossible must ask for an embedded agent and an open SSH port")
	}
	damaged := strings.ReplaceAll(string(m[1]), "$f", "/media/sda1/run.sh") + "\n"

	for _, c := range []struct {
		name, out, dmesg string
		code             string
		bypass           bool
	}{
		{"damaged script", damaged, "", "stick-io-error", true},
		{"damaged script, USB power dropped", damaged, "VBUS_ERROR in a_wait_vrise\n", "stick-usb-power", true},
		{"another failure", "ERROR while copying\n", "", "install-error", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			box := newFakeSSHBox()
			box.answer = func(cmd string) (string, int, bool) {
				switch {
				case strings.Contains(cmd, "/install.sh install"):
					return c.out, 1, true
				case strings.Contains(cmd, "# uname"):
					return c.dmesg, 0, true
				}
				return "", 0, false
			}
			startFakeSSHBox(t, box)
			old := stickBypassPossible
			stickBypassPossible = func(string) bool { return true }
			t.Cleanup(func() { stickBypassPossible = old })

			a := &App{logger: slog.New(slog.DiscardHandler)}
			r := &installRun{host: fakeBoxHost, model: "SoundTouch 10", stickPath: "/media/sda1"}
			if !a.installRunScript(r) {
				t.Fatal("the install went on to the restart")
			}
			if r.res.Code != c.code {
				t.Errorf("code %q, want %q", r.res.Code, c.code)
			}
			// A test build has no agent to install, so the attempt ends there,
			// and its section in the log is the proof that it was made.
			if got := strings.Contains(r.res.Log, "--- SSH NAND-install repair ---"); got != c.bypass {
				t.Errorf("network install attempted: %v, want %v\n%s", got, c.bypass, r.res.Log)
			}
		})
	}
}
