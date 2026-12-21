//go:build windows

package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"syscall"
	"time"

	"golang.org/x/sys/windows/registry"
)

// lstatExists accepts winget's app execution alias, a reparse point that
// os.Stat cannot always follow.
func lstatExists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

// runWingetUpgrade asks winget whether it offers version yet, then arms the
// hidden upgrade helper and quits. Any step that fails leaves the app running
// and answers Fallback, so the update continues from the download.
func (a *App) runWingetUpgrade(exe, version string) WingetUpdateResult {
	winget := findWinget(exec.LookPath, os.Getenv("LOCALAPPDATA"), lstatExists)
	if winget == "" {
		a.logger.Info("app update via winget: winget.exe not found on PATH or in WindowsApps")
		return wingetOutcome(wingetReasonNotFound)
	}
	if version != "" {
		ctx, cancel := context.WithTimeout(a.appCtx(), 90*time.Second)
		cmd := exec.CommandContext(ctx, winget, wingetShowArgs(version)...)
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		started := time.Now()
		err := cmd.Run()
		cancel()
		var exitErr *exec.ExitError
		switch {
		case err == nil:
			a.logger.Info("app update via winget: winget offers the version", "version", version,
				"ms", time.Since(started).Milliseconds())
		case errors.As(err, &exitErr):
			a.logger.Info("app update via winget: winget does not offer the version yet", "version", version,
				"exitCode", exitErr.ExitCode(), "ms", time.Since(started).Milliseconds())
			return wingetOutcome(wingetReasonNotOffered)
		default:
			// winget could not be asked at all (timeout, start error). Do not
			// guess: show the command rather than quitting on a maybe.
			a.logger.Info("app update via winget: could not ask winget", "err", err)
			return wingetOutcome(wingetReasonStartFailed)
		}
	}
	marker, err := wingetFailMarkerPath()
	if err != nil {
		a.logger.Info("app update via winget: no config folder for the failure note", "err", err)
		return wingetOutcome(wingetReasonStartFailed)
	}
	_ = os.Remove(marker) // an old note must not be read as this run's
	pid := os.Getpid()
	cmd := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden",
		"-Command", wingetUpgradeScript(pid, winget, exe, marker))
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := cmd.Start(); err != nil {
		a.logger.Warn("app update via winget: helper failed to start", "err", err)
		return wingetOutcome(wingetReasonStartFailed)
	}
	a.logger.Info("app update via winget: helper armed, quitting so winget can replace the app",
		"winget", winget, "command", wingetManualCommand(), "exe", exe)
	a.quitAfterRelaunchArmed(pid)
	return wingetOutcome(wingetReasonStarted)
}

// wingetUninstallKey is where winget keeps its record of a portable package,
// under HKCU for user scope and HKLM for machine scope.
const wingetUninstallKey = `Software\Microsoft\Windows\CurrentVersion\Uninstall\`

// registryRecord adapts a registry key to wingetRecord.
type registryRecord struct{ k registry.Key }

func (r registryRecord) GetString(name string) (string, error) {
	v, _, err := r.k.GetStringValue(name)
	return v, err
}

func (r registryRecord) SetString(name, value string) error {
	return r.k.SetStringValue(name, value)
}

// healWingetRecord runs once at start for a copy in winget's package folder:
// when winget's record names another version or checksum than the build now
// running from that file, it writes this build's into it, the same way
// syncWingetRecord does after an update. It mends the records the v1.20.2 and
// v1.20.3 updates left at the old version. An unstamped build (1.0.0) and a
// record that already agrees are left alone; it never writes anything else.
func (a *App) healWingetRecord() {
	exe, ok := wingetManagedExe()
	if !ok || appVersion == "1.0.0" {
		return
	}
	v := wingetVersion(appVersion)
	if v == "" {
		return
	}
	sum, err := fileSHA256(exe)
	if err != nil {
		a.logger.Info("winget record check: the app's own file cannot be read", "exe", exe, "err", err)
		return
	}
	name := wingetRecordKey(exe)
	for _, root := range []registry.Key{registry.CURRENT_USER, registry.LOCAL_MACHINE} {
		k, err := registry.OpenKey(root, wingetUninstallKey+name, registry.QUERY_VALUE|registry.SET_VALUE)
		if err != nil {
			continue
		}
		rec := registryRecord{k}
		idx := openWingetIndex(exe)
		if !wingetRecordStale(rec, idx, exe, v, sum) {
			_ = k.Close()
			return
		}
		old, _ := rec.GetString("DisplayVersion")
		err = updateWingetRecord(rec, idx, exe, v, sum)
		_ = k.Close()
		if err != nil {
			a.logger.Info("winget record check: record left alone", "key", name, "err", err)
			continue
		}
		a.logger.Info("winget record check: record mended to the running build", "key", name, "was", old, "now", v)
		return
	}
}

// syncWingetRecord tells winget's record about the build the swap just put at
// exe: its version and its SHA256 (see winget.go for why both). version is the
// update's version as updateVersionOf reads it from the new file. Best-effort:
// the update itself already succeeded, so a record that cannot be written is
// logged and nothing else.
func (a *App) syncWingetRecord(exe, version string) {
	v := wingetVersion(version)
	sum, err := fileSHA256(exe)
	if err != nil || v == "" {
		a.logger.Warn("app update: winget record not updated, the new file's version or checksum is unknown",
			"exe", exe, "version", version, "err", err)
		return
	}
	name := wingetRecordKey(exe)
	for _, root := range []struct {
		key   registry.Key
		label string
	}{{registry.CURRENT_USER, "HKCU"}, {registry.LOCAL_MACHINE, "HKLM"}} {
		k, err := registry.OpenKey(root.key, wingetUninstallKey+name, registry.QUERY_VALUE|registry.SET_VALUE)
		if err != nil {
			if !errors.Is(err, registry.ErrNotExist) {
				a.logger.Info("app update: winget record cannot be opened for writing", "root", root.label, "key", name, "err", err)
			}
			continue
		}
		err = updateWingetRecord(registryRecord{k}, openWingetIndex(exe), exe, v, sum)
		_ = k.Close()
		if err != nil {
			a.logger.Info("app update: winget record left alone", "root", root.label, "key", name, "err", err)
			continue
		}
		a.logger.Info("app update: winget record now names the new version", "root", root.label, "key", name,
			"version", v, "sha256", sum)
		return
	}
	a.logger.Warn("app update: no winget record found to update; winget may still list the old version", "key", name)
}
