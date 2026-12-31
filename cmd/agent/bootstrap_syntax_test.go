package main

import (
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/fstest"

	usbstick "github.com/JRpersonal/streborn/usb-stick"
)

func needShell(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("needs /bin/sh")
	}
}

const (
	goodScript   = "#!/bin/sh\nif true; then\n  echo new\nfi\n"
	brokenScript = "#!/bin/sh\nif true; then\n  echo new\n"
)

// Every shell that may stand behind /bin/sh words a syntax error its own way.
func TestBootScriptSyntaxErrorAcrossShells(t *testing.T) {
	needShell(t)
	broken := map[string]string{
		"missing fi":       brokenScript,
		"stray paren":      "echo a\n)\n",
		"open quote":       "echo 'a\necho b\n",
		"open double":      "echo \"a\necho b\n",
		"open brace":       "f() {\n  echo a\n",
		"open substitute":  "a=$(echo b\n",
		"done without for": "done\n",
	}
	for _, name := range []string{"sh", "bash", "dash"} {
		shell, err := exec.LookPath(name)
		if err != nil {
			t.Logf("%s is not installed here", name)
			continue
		}
		if msg := bootScriptSyntaxError(shell, []byte(goodScript)); msg != "" {
			t.Errorf("%s refused a good script: %s", name, msg)
		}
		for what, script := range broken {
			if bootScriptSyntaxError(shell, []byte(script)) == "" {
				t.Errorf("%s: %s was let through", name, what)
			}
		}
		for _, target := range bootstrapTargets {
			b, err := usbstick.BootFiles().Open(target.embedded)
			if err != nil {
				t.Fatal(err)
			}
			script, err := io.ReadAll(b)
			_ = b.Close()
			if err != nil {
				t.Fatal(err)
			}
			if msg := bootScriptSyntaxError(shell, script); msg != "" {
				t.Errorf("%s refuses the shipped %s: %s", name, target.embedded, msg)
			}
		}
	}
}

// A shell that cannot do its job must not keep a good script out.
func TestBootScriptSyntaxErrorIgnoresABrokenShell(t *testing.T) {
	needShell(t)
	dir := t.TempDir()
	fake := func(name, body string, mode os.FileMode) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
		return p
	}
	for what, shell := range map[string]string{
		"missing":        filepath.Join(dir, "nothing-here"),
		"not executable": fake("noexec", "#!/bin/sh\nexit 2\n", 0o600),
		"out of memory":  fake("oom", "#!/bin/sh\necho 'xmalloc: cannot allocate 64 bytes' >&2\nexit 2\n", 0o700),
		"no option -n":   fake("opt", "#!/bin/sh\necho 'illegal option -n' >&2\nexit 2\n", 0o700),
		"killed":         fake("killed", "#!/bin/sh\necho 'syntax error' >&2\nkill -9 $$\n", 0o700),
		"exit 0":         fake("fine", "#!/bin/sh\necho 'syntax error'\n", 0o700),
	} {
		if msg := bootScriptSyntaxError(shell, []byte(goodScript)); msg != "" {
			t.Errorf("%s: a good script was refused: %s", what, msg)
		}
	}
	t.Setenv("TMPDIR", filepath.Join(dir, "no-such-dir"))
	if msg := bootScriptSyntaxError("/bin/sh", []byte(brokenScript)); msg != "" {
		t.Errorf("without a temp file the check must stand aside, got %s", msg)
	}
}

func TestSyncBootFilesKeepsTheOldScriptWhenTheNewOneDoesNotParse(t *testing.T) {
	needShell(t)
	dir := t.TempDir()
	run, rc := filepath.Join(dir, "run-override.sh"), filepath.Join(dir, "rc.local")
	fresh := filepath.Join(dir, "sub", "fresh.sh")
	for _, p := range []string{run, rc} {
		if err := os.WriteFile(p, []byte("echo old\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	files := fstest.MapFS{"run.sh": {Data: []byte(brokenScript)}, "rc.local": {Data: []byte(goodScript)}}
	targets := []bootstrapTarget{{"run.sh", run, "a"}, {"rc.local", rc, "b"}}
	var log strings.Builder
	logger := slog.New(slog.NewTextHandler(&log, nil))
	if !syncBootFiles(logger, files, targets) {
		t.Error("the good script must count as a change")
	}
	wantFile(t, run, "echo old\n")
	wantFile(t, rc, goodScript)
	if !strings.Contains(log.String(), "keeping the old one") {
		t.Errorf("the refusal is not logged: %s", log.String())
	}
	if syncBootFiles(logger, files, targets) {
		t.Error("a refused script must not count as a change, that would reboot the speaker")
	}
	// Nothing there yet: any script is better than none.
	syncBootFiles(logger, files, []bootstrapTarget{{"run.sh", fresh, "c"}})
	wantFile(t, fresh, brokenScript)
}

func TestSyncRunOverrideRefusesADamagedStickCopy(t *testing.T) {
	needShell(t)
	dir := t.TempDir()
	stick, nand := filepath.Join(dir, "run.sh"), filepath.Join(dir, "run-override.sh")
	old := "#!/bin/sh\n" + strings.Repeat("echo old\n", 20)
	logger := slog.New(slog.DiscardHandler)
	for _, c := range []struct{ name, stick, want string }{
		{"does not parse", old + "if true; then\n", old},
		{"cut off, still parses", "#!/bin/sh\necho old\n", old},
		{"good", old + "echo new\n", old + "echo new\n"},
	} {
		for p, s := range map[string]string{stick: c.stick, nand: old} {
			if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		t.Log(c.name)
		syncRunOverride(logger, stick, nand)
		wantFile(t, nand, c.want)
	}
}

func wantFile(t *testing.T, path, want string) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != want {
		t.Errorf("%s: got %q, want %q", filepath.Base(path), b, want)
	}
}
