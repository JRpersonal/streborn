package main

// A copy of ST Reborn that winget installed (package JRpersonal.STReborn,
// InstallerType portable) lives in winget's package folder, and winget keeps a
// record of it.
//
// What winget does for a portable package (checked against winget-cli's
// PortableFlow.cpp, PortableInstaller.cpp and Runtime.cpp on 2026-10-06):
//   - it copies the exe into <root>\<PackageId>_<SourceId>\, where <root> is
//     %LOCALAPPDATA%\Microsoft\WinGet\Packages for user scope and
//     %ProgramFiles%\WinGet\Packages (or the x86 one) for machine scope. Both
//     roots can be moved with the portablePackageUserRoot /
//     portablePackageMachineRoot settings, the folder name stays the same;
//   - it links the command alias (streborn.exe) from ...\WinGet\Links, or puts
//     the package folder on PATH where it cannot create a symlink;
//   - it records the installed version in its own uninstall (ARP) entry, named
//     like the package folder, together with the file's path (TargetFullPath)
//     and its SHA256, which winget checks before it removes or replaces the file;
//   - it creates no Start menu entry.
//
// The update tries winget first, because then winget's record stays its own
// business: UpdateViaWinget asks winget whether it already offers the version
// and, if so, lets a hidden helper run `winget upgrade` once the app has quit.
// winget-pkgs lags behind the releases by days (and has missed some entirely),
// so whenever winget does not offer the version, cannot be found or asked, or
// the upgrade it ran last time failed, the app updates itself from the signed
// release download like every other Windows copy (DownloadUpdate, ApplyUpdate).
// The swap then happens in place in the package folder, and syncWingetRecord
// writes the new version and the new file's SHA256 into winget's record, so
// `winget list` shows the real version, `winget upgrade` only ever offers a
// newer one (never the older build winget-pkgs still carries), and winget
// later replaces or removes the file without calling it modified.
// The Start menu entry winget never makes comes from startmenu.go, as for every
// other Windows copy.
//
// v1.21.0 alone shipped the package as a zip (STR-Windows-winget.zip) with two
// nested portables, streborn.exe and strctl.exe. The zip also sat on the
// release page and people downloaded and unpacked it, so after v1.21.0 the
// package is the single portable exe again and strctl is a package of its own
// (JRpersonal.strctl). A copy installed from the 1.21.0 zip keeps that layout
// until winget upgrades it, and both layouts are handled here:
//   - For a package it unpacked from an archive winget keeps its file list and
//     checksums not in the uninstall record but in a small SQLite file in the
//     package folder, <PackageId>_<SourceId>.db (PortableInstaller.cpp,
//     RecordToIndex), and checks every file against that list before it
//     replaces or removes them. An in-place swap there writes the new checksum
//     into that list (wingetIndex) and the new version into the record.
//   - The single exe keeps file and checksum in the record (TargetFullPath,
//     SHA256), which the swap writes. A file list left behind in the folder
//     that does not hold the exe is not taken for the package's own.
// The file name is streborn.exe in both, the same as the command alias, so
// winget makes no hard link that would keep the old build alive next to the
// swapped file, and the path the Start menu entry points at stays the same
// across the switch.

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
)

// wingetPackageID is the identifier in microsoft/winget-pkgs. winget names the
// package folder after it, followed by "_" and the source identifier.
const wingetPackageID = "JRpersonal.STReborn"

// wingetUpgradeArgs is the one upgrade command STR runs, and the one it shows
// when it cannot run it. --exact keeps the id from matching anything else;
// --silent and the two agreement flags keep a hidden run from stopping at a
// question nobody can see.
var wingetUpgradeArgs = []string{
	"upgrade", "--id", wingetPackageID, "--exact", "--silent",
	"--accept-source-agreements", "--accept-package-agreements",
}

// wingetManualCommand is the command line a user can paste into a terminal when
// STR cannot start winget itself.
func wingetManualCommand() string {
	return "winget " + strings.Join(wingetUpgradeArgs, " ")
}

// wingetShowArgs asks winget whether it already offers version. The winget
// manifests carry the bare number ("1.0.3"), the update check may say "v1.0.3".
func wingetShowArgs(version string) []string {
	v := strings.TrimLeft(strings.TrimSpace(version), "vV")
	return []string{"show", "--id", wingetPackageID, "--exact", "--version", v, "--accept-source-agreements"}
}

// isWingetManagedPath reports whether exe sits directly in a winget package
// folder of STR, i.e. its folder is named "JRpersonal.STReborn_<source>". Only
// the folder name is checked, case-insensitively and with either separator, so
// both scopes and a moved package root are recognised; a copy the user keeps
// anywhere else, even inside a WinGet tree, is not.
func isWingetManagedPath(exe string) bool {
	p := strings.TrimSpace(strings.ReplaceAll(exe, `\`, "/"))
	if p == "" || strings.HasSuffix(p, "/") {
		return false
	}
	parts := strings.Split(p, "/")
	if len(parts) < 2 {
		return false
	}
	parent := strings.ToLower(parts[len(parts)-2])
	prefix := strings.ToLower(wingetPackageID) + "_"
	return strings.HasPrefix(parent, prefix) && len(parent) > len(prefix)
}

var (
	wingetOnce    sync.Once
	wingetExePath string
	wingetManaged bool
)

// wingetManagedExe returns the path of the running exe inside its winget
// package folder, and whether this is a winget-managed install at all. Both the
// path the process was started by and its resolved target are checked: started
// through the alias in WinGet\Links, the former is the link and only the latter
// is in the package folder. The answer cannot change while the app runs, so it
// is worked out once.
func wingetManagedExe() (string, bool) {
	wingetOnce.Do(func() {
		if runtime.GOOS != "windows" {
			return
		}
		exe, err := os.Executable()
		if err != nil {
			return
		}
		candidates := []string{exe}
		if r, e := filepath.EvalSymlinks(exe); e == nil && r != exe {
			candidates = append([]string{r}, candidates...)
		}
		for _, c := range candidates {
			if isWingetManagedPath(c) {
				wingetExePath, wingetManaged = c, true
				return
			}
		}
	})
	return wingetExePath, wingetManaged
}

// findWinget locates winget.exe: on PATH first, then the per-user app
// execution alias every Windows with App Installer has. Empty when neither is
// there. The alias is a zero-byte reparse point, so exists has to accept it
// (os.Lstat does, a plain open does not).
func findWinget(lookPath func(string) (string, error), localAppData string, exists func(string) bool) string {
	if p, err := lookPath("winget.exe"); err == nil && p != "" {
		return p
	}
	if localAppData != "" {
		c := filepath.Join(localAppData, "Microsoft", "WindowsApps", "winget.exe")
		if exists(c) {
			return c
		}
	}
	return ""
}

// WingetUpdateResult is UpdateViaWinget's answer to the frontend.
//
// Started means the helper is armed and the app is about to quit: winget
// replaces the exe once this process is gone and starts the new version.
// Fallback means winget is not the way this time, and the frontend goes on
// with the normal download and install (DownloadUpdate, ApplyUpdate) at once.
// Command and Reason are for the log; the user is never asked to run anything.
type WingetUpdateResult struct {
	Started  bool   `json:"started"`
	Fallback bool   `json:"fallback"`
	Command  string `json:"command"`
	Reason   string `json:"reason"`
}

// Reasons a winget update did not start, in WingetUpdateResult.Reason and the log.
const (
	wingetReasonStarted      = "started"
	wingetReasonNotManaged   = "not-winget"
	wingetReasonNotFound     = "winget-not-found"
	wingetReasonStartFailed  = "start-failed"
	wingetReasonNotOffered   = "not-offered"
	wingetReasonFailedBefore = "failed-last-run"
	wingetReasonUnsupported  = "unsupported-os"
)

// wingetOutcome builds the result for reason. Everything but a started helper
// is a fallback to the download.
func wingetOutcome(reason string) WingetUpdateResult {
	started := reason == wingetReasonStarted
	return WingetUpdateResult{
		Started:  started,
		Fallback: !started,
		Command:  wingetManualCommand(),
		Reason:   reason,
	}
}

// wingetFailedLastRun is set once ConsumeWingetUpgradeFailure found the note of
// a failed winget upgrade: for the rest of this run the update goes straight
// to the download instead of handing winget the same job again.
var wingetFailedLastRun atomic.Bool

// UpdateViaWinget updates a winget-managed install through winget when winget
// already offers version: it starts a hidden helper that waits for this
// process to end, runs the upgrade and starts the app again, and quits. In
// every other case it answers Fallback and the frontend updates from the
// download. winget is asked for exactly version, so an older build that
// winget-pkgs still carries is never installed over a newer one.
func (a *App) UpdateViaWinget(version string) (WingetUpdateResult, error) {
	exe, ok := wingetManagedExe()
	var res WingetUpdateResult
	switch {
	case !ok:
		res = wingetOutcome(wingetReasonNotManaged)
	case wingetFailedLastRun.Load():
		res = wingetOutcome(wingetReasonFailedBefore)
	default:
		res = a.runWingetUpgrade(exe, version)
	}
	if !res.Fallback {
		go a.reportUpdateDownload(version, updateViaWinget)
	}
	a.logger.Info("app update via winget", "version", version, "result", res.Reason,
		"fallbackToDownload", res.Fallback, "exe", exe)
	return res, nil
}

// wingetFailMarkerName is the note the upgrade helper leaves in the app's
// config folder when winget exits with an error. The app it starts again reads
// it once, so the user learns that the update did not happen and how to run it.
const wingetFailMarkerName = "winget-upgrade-failed"

func wingetFailMarkerPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "ST Reborn", wingetFailMarkerName), nil
}

// WingetUpgradeFailure reports a failed winget upgrade from the previous run.
type WingetUpgradeFailure struct {
	Failed   bool   `json:"failed"`
	ExitCode string `json:"exitCode"`
	Command  string `json:"command"`
}

// readWingetFailMarker reads and removes the marker. A marker that cannot be
// removed counts as absent, so a stuck file never reports on every start.
func readWingetFailMarker(path string) (string, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	if os.Remove(path) != nil {
		return "", false
	}
	return strings.TrimSpace(string(b)), true
}

// ConsumeWingetUpgradeFailure tells the frontend, once, that the winget upgrade
// started by the previous run failed, with winget's exit code. The frontend
// then continues the update from the download, and UpdateViaWinget no longer
// tries winget in this run.
func (a *App) ConsumeWingetUpgradeFailure() WingetUpgradeFailure {
	p, err := wingetFailMarkerPath()
	if err != nil {
		return WingetUpgradeFailure{}
	}
	code, ok := readWingetFailMarker(p)
	if !ok {
		return WingetUpgradeFailure{}
	}
	wingetFailedLastRun.Store(true)
	a.logger.Warn("app update via winget failed in the previous run, the update continues from the download",
		"exitCode", code, "command", wingetManualCommand())
	return WingetUpgradeFailure{Failed: true, ExitCode: code, Command: wingetManualCommand()}
}

// wingetUpgradeScript is the hidden PowerShell helper: wait for this process to
// end (the exe is locked while it runs), run the upgrade, leave the exit code
// in failMarker when winget reports an error, and start the app again from the
// same path either way, so the user is never left with nothing running.
func wingetUpgradeScript(pid int, winget, exe, failMarker string) string {
	quoted := make([]string, len(wingetUpgradeArgs))
	for i, a := range wingetUpgradeArgs {
		quoted[i] = psQuote(a)
	}
	return fmt.Sprintf("try { Wait-Process -Id %d -Timeout 60 } catch {}; Start-Sleep -Milliseconds 500; "+
		"$code = 0; try { & %s %s; $code = $LASTEXITCODE } catch { $code = 'not-started' }; "+
		"if ($code -ne 0) { try { New-Item -ItemType Directory -Force -Path %s | Out-Null; Set-Content -LiteralPath %s -Value $code } catch {} }; "+
		"Start-Process -FilePath %s",
		pid, psQuote(winget), strings.Join(quoted, " "),
		psQuote(filepath.Dir(failMarker)), psQuote(failMarker), psQuote(exe))
}

// wingetManagedFlag is wingetManagedExe's yes/no, for log lines.
func wingetManagedFlag() bool {
	_, ok := wingetManagedExe()
	return ok
}

// wingetRecordKey is the name of winget's uninstall (ARP) entry for the
// package folder exe sits in: winget names both after <PackageId>_<SourceId>.
func wingetRecordKey(exe string) string {
	p := strings.ReplaceAll(strings.TrimSpace(exe), `\`, "/")
	i := strings.LastIndex(p, "/")
	if i <= 0 {
		return ""
	}
	return path.Base(p[:i])
}

// wingetRecord is the part of a registry key syncWingetRecord needs; the
// Windows registry key satisfies it, the tests use a map.
type wingetRecord interface {
	GetString(name string) (string, error)
	SetString(name, value string) error
}

// wingetIndex is winget's file list of a package it unpacked from an archive,
// the SQLite file wingetIndexPath names: one row per file with its SHA256.
// The Windows build reads and writes it through the system's winsqlite3.dll;
// the tests use a map.
type wingetIndex interface {
	// FileMatches reports whether the list records sha for the file at path.
	FileMatches(path, sha string) (bool, error)
	// SetFileSHA256 records sha for the file at path, which must be listed.
	SetFileSHA256(path, sha string) error
}

// wingetIndexPath is where winget keeps the file list of the archive package
// exe sits in: <package folder>\<PackageId>_<SourceId>.db. Empty when exe has
// no folder.
func wingetIndexPath(exe string) string {
	p := strings.TrimSpace(exe)
	key := wingetRecordKey(p)
	i := strings.LastIndexAny(p, `\/`)
	if key == "" || i <= 0 {
		return ""
	}
	return p[:i+1] + key + ".db"
}

// wingetFolderOf is the folder exe sits in, as the record's InstallLocation
// names it.
func wingetFolderOf(exe string) string {
	p := strings.TrimSpace(exe)
	i := strings.LastIndexAny(p, `\/`)
	if i <= 0 {
		return ""
	}
	return p[:i]
}

// updateWingetRecord writes version and sha into winget's record of the file
// at exe, after the swap put the new build there. The record must be winget's
// own portable entry for exactly that file (or, for an archive package, idx not
// nil, for exactly that folder); anything else is left alone. version is the
// bare number winget uses ("1.20.1"), sha the lower-case hex SHA256 of the file
// now at exe.
func updateWingetRecord(rec wingetRecord, idx wingetIndex, exe, version, sha string) error {
	kind, err := rec.GetString("WinGetInstallerType")
	if err != nil {
		return fmt.Errorf("not a winget record: %w", err)
	}
	if !strings.EqualFold(kind, "portable") {
		return fmt.Errorf("winget record is for a %q package, not a portable one", kind)
	}
	// single: the record names exactly this file, as winget writes it for the
	// single portable exe (and leaves it behind in a record carried over to
	// the zip layout, where it ignores it).
	target, _ := rec.GetString("TargetFullPath")
	single := samePath(target, exe)
	if idx != nil {
		loc, err := rec.GetString("InstallLocation")
		switch {
		case err != nil && !single:
			return fmt.Errorf("winget record names no package folder: %w", err)
		case err == nil && !samePath(loc, wingetFolderOf(exe)) && !single:
			return fmt.Errorf("winget record is for %s, not the folder of %s", loc, exe)
		case err == nil && samePath(loc, wingetFolderOf(exe)):
			if version == "" || sha == "" {
				return errors.New("no version or checksum to record")
			}
			// The checksum first, as below: winget checks its file list, and a
			// version that moved on over an old checksum would make it call the
			// file modified.
			ierr := idx.SetFileSHA256(exe, sha)
			if ierr == nil {
				if single {
					// Harmless where winget ignores it, right where the file
					// list turns out not to be the package's own.
					if err := rec.SetString("SHA256", sha); err != nil {
						return err
					}
				}
				return rec.SetString("DisplayVersion", version)
			}
			if !single {
				return fmt.Errorf("winget's file list: %w", ierr)
			}
			// A file list that does not hold the exe, next to a record that
			// names it: the single exe after the zip, with the list left
			// behind. The record is the package's own.
		}
	}
	if target == "" {
		return errors.New("winget record names no file")
	}
	if !single {
		return fmt.Errorf("winget record is for %s, not %s", target, exe)
	}
	if version == "" || sha == "" {
		return errors.New("no version or checksum to record")
	}
	// The checksum first: a record whose version moved on but whose checksum
	// did not would make winget call the file modified.
	if err := rec.SetString("SHA256", sha); err != nil {
		return err
	}
	return rec.SetString("DisplayVersion", version)
}

// wingetRecordStale says whether winget's record disagrees with the build
// running from its file at exe: another version or another checksum (in the
// file list idx for an archive package, else in the record). An app update
// from v1.20.2 or v1.20.3 swapped the file and wrote the new checksum but the
// OLD version (applyWindows read the version through the loader, which still
// answered with the running image), so `winget list` kept naming the old
// version. healWingetRecord mends such a record at start.
func wingetRecordStale(rec wingetRecord, idx wingetIndex, exe, version, sha string) bool {
	have, err := rec.GetString("DisplayVersion")
	if err != nil || have != version {
		return true
	}
	sum, serr := rec.GetString("SHA256")
	recordMatches := serr == nil && strings.EqualFold(sum, sha)
	if idx != nil {
		if ok, err := idx.FileMatches(exe, sha); err == nil && ok {
			return false
		}
		// The file list does not hold this build: stale, unless the record
		// names this very file with its checksum (the single exe with a list
		// left behind from the zip).
		target, _ := rec.GetString("TargetFullPath")
		return !samePath(target, exe) || !recordMatches
	}
	return !recordMatches
}

// samePath compares two Windows paths the way the file system does:
// case-insensitive, either separator, no trailing separator.
func samePath(a, b string) bool {
	norm := func(p string) string {
		return strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(p), "/", `\`), `\`)
	}
	return norm(a) != "" && strings.EqualFold(norm(a), norm(b))
}

// wingetVersion is the bare version winget records ("1.20.1") for an update
// version as the release check spells it ("v1.20.1"). Empty when it is not one.
func wingetVersion(v string) string {
	maj, min, patch, ok := parseAppVersion(strings.TrimSpace(v))
	if !ok {
		return ""
	}
	return fmt.Sprintf("%d.%d.%d", maj, min, patch)
}

// fileSHA256 is the lower-case hex SHA256 of the file at p, as winget records it.
func fileSHA256(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
