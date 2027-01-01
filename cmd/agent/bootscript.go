// Checking and installing the scripts that start STR on a speaker
// (run-override.sh and rc.local). A wrong one keeps STR down until a good
// stick is inserted, so both writers in bootstrap.go go through here.

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/JRpersonal/streborn/internal/webui"
)

// Variables so the tests can watch or break them.
var (
	bootScriptWrite    = (*os.File).Write
	bootScriptSync     = (*os.File).Sync
	bootScriptTimeout  = 20 * time.Second
	bootScriptRegister = webui.RegisterDebugSection
)

// bootScriptShell is what the boot scripts' own "#!/bin/sh" line runs.
const bootScriptShell = "/bin/sh"

// bootScriptSyntaxError says why script must not become a boot script, or ""
// when nothing speaks against it. shell parses it without running it.
//
// A start script the speaker cannot parse leaves it without STR on the next
// boot, and the CI gate parses with BusyBox while a speaker's /bin/sh is bash.
//
// A NUL byte is refused before the shell is asked: no script has one, a
// damaged stick copy often does, and shells disagree on what to do with it.
//
// So is one that stops in the middle of a line: a copy cut off there often
// still parses, and without its end the script never starts the agent.
//
// Beyond that only the shell's own verdict on the script counts: "syntax
// error", "unexpected EOF", or bash's "cannot execute binary file". A shell
// that is missing, hangs, is killed or fails for any other reason says nothing
// about the script, and a good script must still get in. The copy it reads
// lies in RAM (/tmp), so a refusal repeated on every boot costs no NAND write.
func bootScriptSyntaxError(shell string, script []byte) string {
	if i := bytes.IndexByte(script, 0); i >= 0 {
		return fmt.Sprintf("damaged copy: NUL byte at offset %d", i)
	}
	if n := len(script); n > 0 && script[n-1] != '\n' {
		return fmt.Sprintf("cut off: stops in the middle of a line after %d bytes", n)
	}
	f, err := os.CreateTemp("", "str-boot-script-*")
	if err != nil {
		return ""
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, werr := bootScriptWrite(f, script)
	if cerr := f.Close(); werr != nil || cerr != nil {
		return "" // a short copy would fail the check for the wrong reason
	}
	ctx, cancel := context.WithTimeout(context.Background(), bootScriptTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, shell, "-n", f.Name())
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	cmd.WaitDelay = time.Second
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || !exit.Exited() {
		return ""
	}
	msg := strings.TrimSpace(string(out))
	low := strings.ToLower(msg)
	if !strings.Contains(low, "syntax error") && !strings.Contains(low, "unexpected eof") &&
		!strings.Contains(low, "cannot execute binary file") {
		return ""
	}
	if len(msg) > 300 {
		msg = msg[:300]
	}
	return msg
}

// installBootScript puts script at target, executable, by way of tmp beside it.
// On any failure target keeps its old content and tmp is gone.
//
// tmp is removed first because a leftover from an interrupted run would hand
// its own mode on, and rc.local skips a script that is not executable. The
// data is flushed before the rename: speakers lose power without warning, and
// a rename that reaches the NAND before the data leaves an empty script.
func installBootScript(tmp, target string, script []byte) error {
	_ = os.Remove(tmp)
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	n, err := bootScriptWrite(f, script)
	if err == nil && n != len(script) {
		err = io.ErrShortWrite
	}
	if err == nil {
		err = f.Chmod(0o755) // whatever the umask left of it
	}
	if err == nil {
		err = bootScriptSync(f)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, target)
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	// Makes the rename itself durable. Best effort: not every file system can
	// sync a directory, and either script is whole without it.
	if d, derr := os.Open(filepath.Dir(target)); derr == nil {
		_ = bootScriptSync(d)
		_ = d.Close()
	}
	return nil
}

// Where a boot script came from, as /api/debug/state names it.
const (
	bootScriptFromStick = "stick"
	bootScriptFromAgent = "embedded"
)

// bootScriptNotWritten starts the reason when the script itself was fine but
// did not get onto the NAND (full, or a write or flush error).
const bootScriptNotWritten = "could not be written: "

type bootScriptKey struct{ target, source string }

type bootScriptRefusal struct {
	reason string
	at     time.Time
}

var (
	bootScriptMu       sync.Mutex
	bootScriptRefusals = map[bootScriptKey]bootScriptRefusal{}
)

// noteBootScript records why the script from source is not in place at target:
// refused, or not written (reason "" means it is in place). The first reason
// adds the boot_scripts_refused section to /api/debug/state; without one the
// section is absent.
func noteBootScript(target, source, reason string) {
	bootScriptMu.Lock()
	defer bootScriptMu.Unlock()
	k := bootScriptKey{target, source}
	if reason == "" {
		delete(bootScriptRefusals, k)
		return
	}
	bootScriptRefusals[k] = bootScriptRefusal{reason, time.Now()}
	bootScriptRegister("boot_scripts_refused", bootScriptsRefused)
}

// bootScriptsRefused is that section. since is the refusal in this run of the
// agent, which repeats it at every start; keptSince, the age of the script that
// stayed, tells how long the speaker has been without the new one.
func bootScriptsRefused() any {
	bootScriptMu.Lock()
	defer bootScriptMu.Unlock()
	out := []map[string]string{}
	for k, r := range bootScriptRefusals {
		e := map[string]string{
			"file": k.target, "source": k.source, "reason": r.reason,
			// Counted back from now: the refusal comes before the clock is
			// set, and a speaker without power starts years in the past.
			"since": time.Now().Add(-time.Since(r.at)).Format(time.RFC3339),
		}
		if fi, err := os.Stat(k.target); err == nil {
			e["keptSince"] = fi.ModTime().Format(time.RFC3339)
		}
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i]["file"]+out[i]["source"] < out[j]["file"]+out[j]["source"]
	})
	return out
}

// refusedEmbedded lists the targets whose embedded script this run refused or
// could not write.
func refusedEmbedded() []string {
	bootScriptMu.Lock()
	defer bootScriptMu.Unlock()
	var out []string
	for k := range bootScriptRefusals {
		if k.source == bootScriptFromAgent {
			out = append(out, k.target)
		}
	}
	sort.Strings(out)
	return out
}

// claimBootstrapReboot says whether the one reboot for this set of embedded
// boot files is still free, and takes it. The stamp file at path holds the
// fingerprint and, one per line below it, the scripts refused or not written
// at that time.
func claimBootstrapReboot(logger *slog.Logger, path, stamp string) bool {
	refused := refusedEmbedded()
	content := strings.Join(append([]string{stamp}, refused...), "\n") + "\n"
	prev, _ := os.ReadFile(path)
	lines := strings.Fields(string(prev))
	rebooted := len(lines) > 0 && lines[0] == stamp
	if rebooted {
		// A script refused or not written back then and in place only now differs
		// for that reason, not because the NAND lost it. Forget it here, so a
		// write that really does not persist is still reported at the next start.
		var accepted []string
		for _, l := range lines[1:] {
			if i := sort.SearchStrings(refused, l); i == len(refused) || refused[i] != l {
				accepted = append(accepted, l)
			}
		}
		if len(accepted) == 0 {
			logger.Error("bootstrap reboot: on-NAND boot files STILL differ after a prior reboot for this exact version - the NAND write is not persisting; refusing to reboot again to avoid a boot loop, continuing on the stale boot path",
				"stamp", stamp)
			return false
		}
		logger.Warn("bootstrap reboot: a boot script this speaker refused or could not write earlier is now in place; no second reboot for this version, it runs from the next boot on",
			"scripts", accepted, "stamp", stamp)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		logger.Warn("bootstrap reboot: could not persist loop-guard stamp, refusing to reboot",
			"path", path, "err", err)
		return false
	}
	return !rebooted
}
