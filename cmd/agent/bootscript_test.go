package main

import (
	"bytes"
	"encoding/json"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"testing/fstest"
	"time"

	"github.com/JRpersonal/streborn/internal/webui"
	usbstick "github.com/JRpersonal/streborn/usb-stick"
)

// swap sets a package variable for one test.
func swap[T any](t *testing.T, p *T, v T) {
	t.Helper()
	old := *p
	*p = v
	t.Cleanup(func() { *p = old })
}

func put(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

func clearRefusals(t *testing.T) {
	t.Helper()
	swap(t, &bootScriptRefusals, map[bootScriptKey]bootScriptRefusal{})
}

func fakeShell(t *testing.T, body string) string {
	t.Helper()
	needShell(t)
	p := filepath.Join(t.TempDir(), "sh")
	put(t, p, "#!/bin/sh\n"+body, 0o700)
	return p
}

// bash answers "cannot execute binary file" and exit 126 here, not "syntax
// error", so the shell alone let these through and STR did not start again.
func TestBootScriptWithNULBytesIsRefusedByBothWriters(t *testing.T) {
	clearRefusals(t)
	whole, err := usbstick.BootFiles().Open("run.sh")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = whole.Close() }()
	good, err := io.ReadAll(whole)
	if err != nil {
		t.Fatal(err)
	}
	const old = "#!/bin/sh\necho old\n"
	for name, script := range map[string][]byte{
		"first 4 KB zeroed": append(make([]byte, 4096), good[4096:]...),
		"fully zeroed":      make([]byte, len(good)),
		"last byte zeroed":  append(bytes.Clone(good[:len(good)-1]), 0),
	} {
		t.Run(name, func(t *testing.T) {
			// No shell is needed, so one that cannot run must not matter.
			if bootScriptSyntaxError(filepath.Join(t.TempDir(), "none"), script) == "" {
				t.Error("the check lets it through")
			}
			dir := t.TempDir()
			stick, nand := filepath.Join(dir, "run.sh"), filepath.Join(dir, "run-override.sh")
			put(t, stick, string(script), 0o600)
			put(t, nand, old, 0o600)
			logger := slog.New(slog.DiscardHandler)
			syncRunOverride(logger, stick, nand)
			wantFile(t, nand, old)
			syncBootFiles(logger, fstest.MapFS{"run.sh": {Data: script}}, []bootstrapTarget{{"run.sh", nand, "a"}})
			wantFile(t, nand, old)
		})
	}
}

// Cut off in the middle of a line, a script can still parse. Neither writer may
// take it, and a refusal is no change, so it costs no reboot.
func TestBootScriptCutInALineIsRefusedByBothWriters(t *testing.T) {
	clearRefusals(t)
	swap(t, &bootScriptRegister, func(string, func() any) {})
	const old = "#!/bin/sh\necho old\n"
	none := filepath.Join(t.TempDir(), "none") // no shell is needed for this
	for _, name := range []string{"run.sh", "rc.local"} {
		whole, err := fs.ReadFile(usbstick.BootFiles(), name)
		if err != nil {
			t.Fatal(err)
		}
		if msg := bootScriptSyntaxError(none, whole); msg != "" {
			t.Errorf("the shipped %s is refused: %s", name, msg)
		}
		cut := whole[:len(whole)-1]
		if msg := bootScriptSyntaxError(none, cut); !strings.Contains(msg, "middle of a line") {
			t.Errorf("%s without its last byte: %q", name, msg)
		}
		dir := t.TempDir()
		stick, nand := filepath.Join(dir, "stick.sh"), filepath.Join(dir, "nand.sh")
		put(t, stick, string(cut), 0o600)
		put(t, nand, old, 0o600)
		logger := slog.New(slog.DiscardHandler)
		syncRunOverride(logger, stick, nand)
		wantFile(t, nand, old)
		if syncBootFiles(logger, fstest.MapFS{name: {Data: cut}}, []bootstrapTarget{{name, nand, "a"}}) {
			t.Errorf("%s: a refused script counts as a change, that would reboot the speaker", name)
		}
		wantFile(t, nand, old)
	}
}

func TestBootScriptCheckReadsBashsBinaryFileVerdict(t *testing.T) {
	sh := fakeShell(t, "echo \"$2: cannot execute binary file\" >&2\nexit 126\n")
	if bootScriptSyntaxError(sh, []byte(goodScript)) == "" {
		t.Error("a script bash will not run was let through")
	}
}

// The verdict is read from English words, so the shell must speak English.
func TestBootScriptCheckAsksInEnglish(t *testing.T) {
	sh := fakeShell(t, "[ \"$LC_ALL\" = C ] && echo 'syntax error' >&2 || echo 'Syntaxfehler' >&2\nexit 2\n")
	t.Setenv("LC_ALL", "de_DE.UTF-8")
	if bootScriptSyntaxError(sh, []byte(brokenScript)) == "" {
		t.Error("a localized shell hides the syntax error")
	}
}

func TestBootScriptCheckGivesUpOnAHangingShell(t *testing.T) {
	if bootScriptTimeout < 5*time.Second || bootScriptTimeout > 30*time.Second {
		t.Errorf("timeout is %v; a slow speaker needs some seconds, and the agent start waits for it", bootScriptTimeout)
	}
	sh := fakeShell(t, "echo 'syntax error' >&2\nsleep 30\nexit 2\n")
	swap(t, &bootScriptTimeout, 200*time.Millisecond)
	start := time.Now()
	if msg := bootScriptSyntaxError(sh, []byte(goodScript)); msg != "" {
		t.Errorf("a good script was refused by a shell that hangs: %s", msg)
	}
	if d := time.Since(start); d > 15*time.Second {
		t.Errorf("the check waited %v", d)
	}
}

func TestBootScriptCheckLeavesNoTempFile(t *testing.T) {
	needShell(t)
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	for _, script := range []string{goodScript, brokenScript} {
		bootScriptSyntaxError("/bin/sh", []byte(script))
	}
	wantDir(t, dir)
}

// writeHalf is a full disk: half the data lands, then the write fails.
func writeHalf(f *os.File, b []byte) (int, error) {
	n, _ := f.Write(b[:len(b)/2])
	return n, syscall.ENOSPC
}

func TestShortWriteNeitherRefusesNorInstalls(t *testing.T) {
	needShell(t)
	swap(t, &bootScriptWrite, writeHalf)
	good := "if true; then\n" + strings.Repeat("  echo a\n", 9) + "fi\n"
	if msg := bootScriptSyntaxError("/bin/sh", []byte(good)); msg != "" {
		t.Errorf("a good script was refused for its cut-off copy: %s", msg)
	}
	for name, w := range map[string]func(*os.File, []byte) (int, error){
		"error": writeHalf,
		"no error": func(f *os.File, b []byte) (int, error) {
			return f.Write(b[:len(b)/2])
		},
	} {
		bootScriptWrite = w
		dir := t.TempDir()
		target := filepath.Join(dir, "rc.local")
		put(t, target, "old", 0o600)
		if installBootScript(target+".new", target, []byte(good)) == nil {
			t.Errorf("%s: a short write is not reported", name)
		}
		wantFile(t, target, "old")
		wantDir(t, dir, "rc.local")
	}
}

// Speakers lose power without warning. Both writers must flush the whole new
// script while the old one is still in place, and the directory afterwards.
func TestBootScriptIsFlushedBeforeItReplacesTheOldOne(t *testing.T) {
	needShell(t)
	clearRefusals(t)
	dir := t.TempDir()
	stick, nand := filepath.Join(dir, "stick.sh"), filepath.Join(dir, "run-override.sh")
	put(t, stick, goodScript, 0o600)
	logger := slog.New(slog.DiscardHandler)
	for name, run := range map[string]func(){
		"stick": func() { syncRunOverride(logger, stick, nand) },
		"embedded": func() {
			syncBootFiles(logger, fstest.MapFS{"run.sh": {Data: []byte(goodScript)}}, []bootstrapTarget{{"run.sh", nand, "a"}})
		},
	} {
		put(t, nand, "echo old\n", 0o600)
		var steps []string
		swap(t, &bootScriptSync, func(f *os.File) error {
			if f.Name() == dir {
				wantFile(t, nand, goodScript)
				steps = append(steps, "dir")
				return syscall.EINVAL // some file systems cannot, that is fine
			}
			wantFile(t, f.Name(), goodScript)
			wantFile(t, nand, "echo old\n")
			steps = append(steps, "file")
			return nil
		})
		run()
		if got := strings.Join(steps, ","); got != "file,dir" {
			t.Errorf("%s: flushed %q, want file,dir", name, got)
		}
		wantFile(t, nand, goodScript)

		put(t, nand, "echo old\n", 0o600)
		bootScriptSync = func(*os.File) error { return syscall.EIO }
		run()
		wantFile(t, nand, "echo old\n")
		wantDir(t, dir, "run-override.sh", "stick.sh")
	}
}

// rc.local runs only a script with the x bit (its -x test).
func TestInstalledBootScriptIsExecutable(t *testing.T) {
	needShell(t)
	clearRefusals(t)
	logger := slog.New(slog.DiscardHandler)
	dir := t.TempDir()
	stick, nand := filepath.Join(dir, "stick.sh"), filepath.Join(dir, "run-override.sh")
	put(t, stick, goodScript, 0o600)
	check := func(what string) {
		t.Helper()
		wantFile(t, nand, goodScript)
		if fi, err := os.Stat(nand); err != nil || fi.Mode().Perm() != 0o755 {
			t.Errorf("%s: mode %v (%v), want 0755", what, fi.Mode(), err)
		}
	}
	put(t, nand, "echo old\n", 0o644)
	put(t, nand+".new", "leftover", 0o644)
	syncRunOverride(logger, stick, nand)
	check("stick")
	put(t, nand, "echo old\n", 0o644)
	put(t, nand+".str-bootstrap-sync", "leftover", 0o644)
	syncBootFiles(logger, fstest.MapFS{"run.sh": {Data: []byte(goodScript)}}, []bootstrapTarget{{"run.sh", nand, "a"}})
	check("embedded")
}

// The agent calls syncRunOverrideFromStick; without its call to syncRunOverride
// a stick would never update the script, and nothing else would notice.
func TestSyncRunOverrideFromStickDoesTheSync(t *testing.T) {
	needShell(t)
	clearRefusals(t)
	if stickRunScript != "/media/sda1/run.sh" || nandRunOverride != bootstrapTargets[0].target {
		t.Errorf("syncs %s to %s", stickRunScript, nandRunOverride)
	}
	dir := t.TempDir()
	swap(t, &stickRunScript, filepath.Join(dir, "run.sh"))
	swap(t, &nandRunOverride, filepath.Join(dir, "run-override.sh"))
	swap(t, &stickMountWait, 0)
	put(t, stickRunScript, goodScript, 0o600)
	put(t, nandRunOverride, "echo old\n", 0o600)
	syncRunOverrideFromStick(slog.New(slog.DiscardHandler))
	wantFile(t, nandRunOverride, goodScript)
}

func TestSyncRunOverrideLengthRule(t *testing.T) {
	needShell(t)
	clearRefusals(t)
	dir := t.TempDir()
	stick, nand := filepath.Join(dir, "run.sh"), filepath.Join(dir, "run-override.sh")
	script := func(n int) string { return strings.Repeat("#", n-1) + "\n" }
	for _, c := range []struct {
		name, stick, nand string
		installed         bool
	}{
		{"just under half", script(99), script(200), false},
		{"exactly half", script(100), script(200), true},
		{"a shorter release", script(120), script(200), true},
		// With nothing to lose, any script is better than none.
		{"empty script on the NAND", brokenScript, "", true},
	} {
		put(t, stick, c.stick, 0o600)
		put(t, nand, c.nand, 0o600)
		t.Log(c.name)
		syncRunOverride(slog.New(slog.DiscardHandler), stick, nand)
		want := c.nand
		if c.installed {
			want = c.stick
		}
		wantFile(t, nand, want)
	}
	fresh := filepath.Join(dir, "fresh.sh")
	syncRunOverride(slog.New(slog.DiscardHandler), stick, fresh)
	wantFile(t, fresh, brokenScript)
}

func TestRefusedBootScriptShowsInDebugState(t *testing.T) {
	needShell(t)
	clearRefusals(t)
	sections := map[string]func() any{}
	swap(t, &bootScriptRegister, func(key string, fn func() any) { sections[key] = fn })
	section := func() []map[string]string {
		t.Helper()
		fn := sections["boot_scripts_refused"]
		if fn == nil {
			t.Fatal("no boot_scripts_refused section in /api/debug/state")
		}
		b, err := json.Marshal(fn())
		if err != nil {
			t.Fatal(err)
		}
		var out []map[string]string
		if err := json.Unmarshal(b, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	dir := t.TempDir()
	stick, nand := filepath.Join(dir, "run.sh"), filepath.Join(dir, "run-override.sh")
	old := strings.Repeat("echo old\n", 9)
	put(t, nand, old, 0o600)
	kept := time.Now().Add(-48 * time.Hour).Truncate(time.Second)
	if err := os.Chtimes(nand, kept, kept); err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.DiscardHandler)
	target := []bootstrapTarget{{"run.sh", nand, "a"}}
	syncBootFiles(logger, fstest.MapFS{"run.sh": {Data: []byte(brokenScript)}}, target)
	put(t, stick, "echo\n", 0o600)
	syncRunOverride(logger, stick, nand)

	got := section()
	if len(got) != 2 {
		t.Fatalf("got %v, want the embedded and the stick refusal", got)
	}
	for i, want := range []struct{ source, reason string }{
		{"embedded", "unexpected"}, {"stick", "far shorter than the working script: 5 of 81 bytes"},
	} {
		e := got[i]
		if e["file"] != nand || e["source"] != want.source || !strings.Contains(e["reason"], want.reason) {
			t.Errorf("entry %d is %v, want %v", i, e, want)
		}
		if at, err := time.Parse(time.RFC3339, e["since"]); err != nil || time.Since(at) > time.Minute {
			t.Errorf("since is %q (%v)", e["since"], err)
		}
		if at, err := time.Parse(time.RFC3339, e["keptSince"]); err != nil || !at.Equal(kept) {
			t.Errorf("keptSince is %q, want %v", e["keptSince"], kept)
		}
	}
	put(t, stick, old+brokenScript, 0o600)
	syncRunOverride(logger, stick, nand)
	if got := section(); len(got) != 2 || !strings.Contains(got[1]["reason"], "unexpected") {
		t.Errorf("the stick copy that does not parse is missing: %v", got)
	}
	put(t, stick, old+goodScript, 0o600)
	syncRunOverride(logger, stick, nand)
	syncBootFiles(logger, fstest.MapFS{"run.sh": {Data: []byte(goodScript)}}, target)
	if got := section(); len(got) != 0 {
		t.Errorf("an accepted script is still listed: %v", got)
	}
}

// One reboot per set of embedded files. A script refused then and accepted now
// is no sign of a NAND that loses writes; a file that differs again is.
func TestBootstrapRebootTellsALateAcceptanceFromALostWrite(t *testing.T) {
	clearRefusals(t)
	stampFile := filepath.Join(t.TempDir(), "stamp")
	claim := func(stamp string) (bool, string) {
		var log strings.Builder
		ok := claimBootstrapReboot(slog.New(slog.NewTextHandler(&log, nil)), stampFile, stamp)
		return ok, log.String()
	}
	const lost = "the NAND write is not persisting"
	noteBootScript("/nv/run.sh", bootScriptFromAgent, "syntax error")
	noteBootScript("/nv/run.sh", bootScriptFromStick, "syntax error")
	if ok, out := claim("v1"); !ok || out != "" {
		t.Fatalf("the first reboot is free: %v %s", ok, out)
	}
	if ok, out := claim("v1"); ok || !strings.Contains(out, lost) {
		t.Errorf("still refused, so another file was lost: %v %s", ok, out)
	}
	noteBootScript("/nv/run.sh", bootScriptFromAgent, "")
	if ok, out := claim("v1"); ok || strings.Contains(out, lost) || !strings.Contains(out, "/nv/run.sh") {
		t.Errorf("late acceptance: %v %s", ok, out)
	}
	if ok, out := claim("v1"); ok || !strings.Contains(out, lost) {
		t.Errorf("a write lost after that must be reported: %v %s", ok, out)
	}
	if ok, _ := claim("v2"); !ok {
		t.Error("a new version has its own reboot")
	}
	// The stamp an older agent wrote has one line only.
	put(t, stampFile, "v2\n", 0o600)
	if ok, out := claim("v2"); ok || !strings.Contains(out, lost) {
		t.Errorf("old stamp file: %v %s", ok, out)
	}
	stampFile = filepath.Join(t.TempDir(), "no-dir", "stamp")
	if ok, _ := claim("v3"); ok {
		t.Error("without a stamp nothing stops a reboot loop")
	}
}

// The test above swaps the registration out, so it cannot see where the real
// one goes.
func TestBootScriptRefusalsAreRegisteredWithTheDebugState(t *testing.T) {
	if reflect.ValueOf(bootScriptRegister).Pointer() != reflect.ValueOf(webui.RegisterDebugSection).Pointer() {
		t.Error("boot_scripts_refused does not go to webui.RegisterDebugSection, so /api/debug/state never shows it")
	}
}

// A good script that did not get onto the NAND is no refusal, and the section
// must say which of the two it was.
func TestFailedBootScriptInstallShowsInDebugState(t *testing.T) {
	needShell(t)
	clearRefusals(t)
	swap(t, &bootScriptRegister, func(string, func() any) {})
	dir := t.TempDir()
	stick, nand := filepath.Join(dir, "run.sh"), filepath.Join(dir, "run-override.sh")
	put(t, stick, goodScript, 0o600)
	logger := slog.New(slog.DiscardHandler)
	writers := map[string]func(){
		bootScriptFromStick: func() { syncRunOverride(logger, stick, nand) },
		bootScriptFromAgent: func() {
			changed := syncBootFiles(logger, fstest.MapFS{"run.sh": {Data: []byte(goodScript)}}, []bootstrapTarget{{"run.sh", nand, "a"}})
			b, _ := os.ReadFile(nand)
			if written := string(b) == goodScript; changed != written {
				t.Errorf("reports changed=%v, written=%v: a full NAND must not cost a reboot", changed, written)
			}
		},
	}
	realWrite, realSync := bootScriptWrite, bootScriptSync
	swap(t, &bootScriptWrite, realWrite)
	swap(t, &bootScriptSync, realSync)
	for source, run := range writers {
		for want, breakIt := range map[string]func(){
			syscall.ENOSPC.Error(): func() { bootScriptWrite = writeHalf },
			syscall.EIO.Error():    func() { bootScriptSync = func(*os.File) error { return syscall.EIO } },
		} {
			put(t, nand, "echo old\n", 0o600)
			breakIt()
			run()
			bootScriptWrite, bootScriptSync = realWrite, realSync
			got, _ := bootScriptsRefused().([]map[string]string)
			if len(got) != 1 || got[0]["source"] != source || got[0]["file"] != nand ||
				!strings.HasPrefix(got[0]["reason"], bootScriptNotWritten) || !strings.Contains(got[0]["reason"], want) {
				t.Errorf("%s, %s: the section says %v", source, want, got)
			}
			wantFile(t, nand, "echo old\n")
			run()
			if got, _ := bootScriptsRefused().([]map[string]string); len(got) != 0 {
				t.Errorf("%s, %s: still listed after it was written: %v", source, want, got)
			}
			wantFile(t, nand, goodScript)
		}
	}
}

// The call to claimBootstrapReboot is all that stands between a NAND that does
// not keep a write and a speaker that restarts at every start.
func TestBootstrapRebootsOnlyOncePerVersion(t *testing.T) {
	clearRefusals(t)
	dir := t.TempDir()
	swap(t, &stickReadMarkPath, filepath.Join(dir, "no-stick"))
	swap(t, &wlanModePath, filepath.Join(dir, "no-wlan-mode"))
	swap(t, &bootstrapRebootStampPath, filepath.Join(dir, "stamp"))
	reboots := 0
	swap(t, &bootstrapReboot, func(*slog.Logger) { reboots++ })
	logger := slog.New(slog.DiscardHandler)
	for start := 1; start <= 3; start++ {
		maybeRebootAfterBootstrapSync(logger)
		if reboots != 1 {
			t.Fatalf("start %d: %d reboots so far, want exactly 1", start, reboots)
		}
	}
	bootstrapRebootStampPath = filepath.Join(dir, "no-dir", "stamp")
	maybeRebootAfterBootstrapSync(logger)
	if reboots != 1 {
		t.Error("rebooted without a stamp, so nothing stops the next one")
	}
}

func wantDir(t *testing.T, dir string, want ...string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("%s holds %v, want %v (%s)", dir, got, want, runtime.GOOS)
	}
}
