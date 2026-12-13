package spotify

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
)

// resetManager is a manager laid out like a speaker's NAND: the engine's
// config dir and the per-account store side by side under one agent dir.
func resetManager(t *testing.T) (*Manager, string) {
	t.Helper()
	root := t.TempDir()
	m := New(filepath.Join(root, "bin", "go-librespot"), filepath.Join(root, "sp-cache"), "", nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err := os.MkdirAll(m.configDir, 0o755); err != nil {
		t.Fatal(err)
	}
	return m, root
}

// An older engine's records (#2318): an account in refused.json and a login set
// aside as refused. The first start with this code forgets both, once.
func TestStaleRefusalsAreForgottenOnce(t *testing.T) {
	m, root := resetManager(t)
	m.markAccountRefused(refusedUser)
	rejected := filepath.Join(m.configDir, rejectedCredentialFile)
	if err := os.WriteFile(rejected, []byte(`{"username":"`+otherUser+`","data":"AQID"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := m.rejectedLoginAccount(""); got != otherUser {
		t.Fatalf("set-aside login before the reset = %q, want it listed", got)
	}

	if !m.ResetStaleRefusalsOnce() {
		t.Fatal("the reset did not run on the first start")
	}
	if ok, _ := m.accountRefusedFor(refusedUser); ok {
		t.Error("the refused account is still recorded after the reset")
	}
	if _, err := os.Stat(m.accountRefusedPath()); !os.IsNotExist(err) {
		t.Errorf("refused.json still on the NAND: %v", err)
	}
	if got := m.rejectedLoginAccount(""); got != "" {
		t.Errorf("set-aside login after the reset = %q, want none", got)
	}
	if _, err := os.Stat(rejected + refusalResetAside); err != nil {
		t.Errorf("the set-aside login was not kept for a hand restore: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, refusalResetMarker)); err != nil {
		t.Fatalf("no marker beside the engine's directories: %v", err)
	}

	// A refusal recorded after the reset is real and stays: the next start
	// sees the marker and leaves it alone.
	m.markAccountRefused(refusedUser)
	again := New(m.binPath, m.configDir, "", nil, m.logger)
	if again.ResetStaleRefusalsOnce() {
		t.Fatal("the reset ran a second time")
	}
	if ok, _ := again.accountRefusedFor(refusedUser); !ok {
		t.Error("a refusal recorded after the reset was forgotten on the next start")
	}
}

// A speaker that never recorded anything gets the marker too, so the check
// is one stat per start from then on.
func TestRefusalResetOnACleanSpeakerOnlyLeavesTheMarker(t *testing.T) {
	m, root := resetManager(t)
	if !m.ResetStaleRefusalsOnce() {
		t.Fatal("the reset did not run")
	}
	if _, err := os.Stat(filepath.Join(root, refusalResetMarker)); err != nil {
		t.Fatalf("no marker: %v", err)
	}
	if m.ResetStaleRefusalsOnce() {
		t.Fatal("the reset ran twice")
	}
}

// #2516: the second wipe. A speaker that already ran the first one still
// holds refused.json records filed before a refusal was tied to the engine run
// it happened in; they go once, the set-aside login stays where it is.
func TestRefusedAccountsAreForgottenOnceMoreAfterTheRunFix(t *testing.T) {
	m, root := resetManager(t)
	if err := os.WriteFile(filepath.Join(root, refusalResetMarker), []byte("2026-12-01T00:00:00Z\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m.markAccountRefused(refusedUser)
	rejected := filepath.Join(m.configDir, rejectedCredentialFile)
	if err := os.WriteFile(rejected, []byte(`{"username":"`+otherUser+`","data":"AQID"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	if !m.ResetStaleRefusalsOnce() {
		t.Fatal("the second wipe did not run")
	}
	if ok, _ := m.accountRefusedFor(refusedUser); ok {
		t.Error("the refused account is still recorded after the second wipe")
	}
	if _, err := os.Stat(m.accountRefusedPath()); !os.IsNotExist(err) {
		t.Errorf("refused.json still on the NAND: %v", err)
	}
	if got := m.rejectedLoginAccount(""); got != otherUser {
		t.Errorf("set-aside login after the second wipe = %q, want it kept", got)
	}
	if _, err := os.Stat(filepath.Join(root, refusedResetMarker)); err != nil {
		t.Fatalf("no marker for the second wipe: %v", err)
	}

	m.markAccountRefused(refusedUser)
	again := New(m.binPath, m.configDir, "", nil, m.logger)
	if again.ResetStaleRefusalsOnce() {
		t.Fatal("a wipe ran a second time")
	}
	if ok, _ := again.accountRefusedFor(refusedUser); !ok {
		t.Error("a refusal recorded after the second wipe was forgotten on the next start")
	}
}
