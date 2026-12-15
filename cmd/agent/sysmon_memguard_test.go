package main

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
)

// The field-test flag makes exactly one guard check act, and is gone before
// the restart it causes, so it can never restart a speaker twice.
func TestMemGuardTestFlagIsOneShot(t *testing.T) {
	flag := filepath.Join(t.TempDir(), "memguard-test")
	old := memGuardTestFlag
	memGuardTestFlag = flag
	t.Cleanup(func() { memGuardTestFlag = old })
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	if consumeMemGuardTestFlag(logger) {
		t.Fatal("no flag file, yet the guard was told to act")
	}
	if err := os.WriteFile(flag, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if !consumeMemGuardTestFlag(logger) {
		t.Fatal("the flag file was not seen")
	}
	if _, err := os.Stat(flag); !os.IsNotExist(err) {
		t.Fatal("the flag file is still there after the guard acted on it")
	}
	if consumeMemGuardTestFlag(logger) {
		t.Fatal("the flag acted twice")
	}
}
