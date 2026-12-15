//go:build windows

package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

// runHiddenPowerShell runs script in a hidden PowerShell and returns its
// output. No COM binding in Go: go-ole is only an indirect dependency, and the
// retargeter after a rename already goes this way.
func runHiddenPowerShell(script string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden",
		"-Command", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd.CombinedOutput()
}

// createShortcut writes lnk pointing at exe, or rewrites an existing lnk.
func createShortcut(lnk, exe string) error {
	if out, err := runHiddenPowerShell(startMenuShortcutScript(lnk, exe)); err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	if !fileExists(lnk) {
		return errors.New("shortcut missing although PowerShell reported success")
	}
	return nil
}

// readShortcutTarget returns the file an existing lnk opens; "" for a
// shortcut without a file target.
func readShortcutTarget(lnk string) (string, error) {
	out, err := runHiddenPowerShell(shortcutTargetScript(lnk))
	if err != nil {
		return "", fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(out)))
	if err != nil {
		return "", fmt.Errorf("unexpected output: %w", err)
	}
	return strings.TrimSpace(string(b)), nil
}
