//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestInstalledBootScriptIsExecutableUnderAnyUmask(t *testing.T) {
	target := filepath.Join(t.TempDir(), "run-override.sh")
	old := syscall.Umask(0o177)
	defer syscall.Umask(old)
	if err := installBootScript(target+".new", target, []byte(goodScript)); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(target); err != nil || fi.Mode().Perm() != 0o755 {
		t.Errorf("mode %v (%v), want 0755", fi.Mode(), err)
	}
}
