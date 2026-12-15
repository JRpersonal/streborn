package main

// The per-user Start menu entry "ST Reborn.lnk".
//
// The Windows release is a portable exe (STR-Windows.exe), not an installer.
// Neither a download from the website nor winget's portable install makes a
// Start menu entry, so after closing the app, pressing the Windows key and
// typing "ST Reborn" found nothing: the file sat wherever the browser saved
// it, usually Downloads. Every Windows copy therefore makes the entry itself,
// once, on its first start.
//
// The rules (decideStartMenuShortcut, table-tested in startmenu_test.go):
//
//   - Only a stamped release build makes or changes an entry. An unstamped dev
//     build reports the default "1.0.0" (see CLAUDE.md) and runs from a build
//     folder that is rebuilt or deleted at will.
//   - Never from a transient location: %TEMP% (where Explorer, 7-Zip and WinRAR
//     extract an exe started straight from inside a zip) or the browser and
//     Outlook attachment caches (INetCache). The entry would point at a file
//     that vanishes with the next cleanup. Nothing is recorded either, so the
//     real copy the user keeps afterwards still gets its entry.
//   - Created once: after the entry was made or found, the flag in
//     app-state.json is set, and an entry the user deletes is never recreated.
//   - An existing entry that opens a file which is still there is left alone,
//     whichever copy it opens. A PC with a winget copy and a downloaded copy
//     keeps the entry of whichever started first; two copies never take it
//     from each other on every start.
//   - An existing entry whose target is gone (the user moved or deleted that
//     file, or `winget uninstall` removed the package but not our entry) is
//     pointed at the running copy. That repairs a dead entry, it never
//     resurrects a deleted one, so it applies with the flag set as well. A
//     target on a drive that is not attached right now (a USB stick, a network
//     share) is not "gone" and stays as it is.
//   - An entry whose target cannot be read is left alone.
//
// A self-update that renames an old versioned file to STR-Windows.exe points
// this entry at the new file through the shortcut retargeter
// (shortcutRetargetScript searches the per-user Programs folder, where
// startMenuShortcutPath puts the entry); an in-place swap keeps the path.
//
// Everything here is best effort and runs off the startup path: it starts a
// hidden PowerShell, and a failure only costs the entry, logged, and is tried
// again on the next start.

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// startMenuShortcutFlag remembers in app-state.json that the Start menu entry
// was made (or found), so an entry the user deletes stays deleted.
const startMenuShortcutFlag = "startMenuShortcut"

// wingetShortcutFlag is the flag a winget copy set before every Windows copy
// made the entry (v1.18 and earlier). It still counts as done, so an entry
// such a user deleted is not recreated by the update.
const wingetShortcutFlag = "wingetStartMenuShortcut"

// startMenuShortcutDone reports whether the entry was already made or found,
// under the current flag or the older winget one.
func startMenuShortcutDone(flag func(string) bool) bool {
	return flag(startMenuShortcutFlag) || flag(wingetShortcutFlag)
}

type shortcutDecision int

const (
	shortcutSkip           shortcutDecision = iota // nothing to do
	shortcutCreate                                 // make the entry, then remember it
	shortcutRecordExisting                         // an entry is there already: only remember it
	shortcutRetarget                               // the entry's target is gone: point it at this copy, remember it
)

func (d shortcutDecision) String() string {
	switch d {
	case shortcutCreate:
		return "create"
	case shortcutRecordExisting:
		return "record-existing"
	case shortcutRetarget:
		return "retarget"
	default:
		return "skip"
	}
}

// shortcutTarget classifies what an existing entry opens.
type shortcutTarget int

const (
	targetUnknown shortcutTarget = iota // unreadable, empty, relative, or on a drive that is not attached
	targetSelf                          // the running copy
	targetLive                          // another file that exists
	targetDead                          // a file that is gone from a drive that is there
)

// startMenuInputs is everything decideStartMenuShortcut looks at.
type startMenuInputs struct {
	Exe      string   // the running copy (for winget: the file in its package folder)
	Version  string   // appVersion
	TempDirs []string // temp folders the exe must not run from
	Done     bool     // startMenuShortcutDone
	Exists   bool     // the .lnk is there
	Target   shortcutTarget
}

// decideStartMenuShortcut decides about the Start menu entry once per start,
// along the rules at the top of this file. The reason goes to the log.
func decideStartMenuShortcut(in startMenuInputs) (shortcutDecision, string) {
	switch {
	case strings.TrimSpace(in.Exe) == "":
		return shortcutSkip, "running file unknown"
	case isUnstampedVersion(in.Version):
		return shortcutSkip, "unstamped dev build"
	case isTransientExePath(in.Exe, in.TempDirs):
		return shortcutSkip, "running from a temporary folder"
	case !in.Exists && in.Done:
		return shortcutSkip, "made once already; the user removed it"
	case !in.Exists:
		return shortcutCreate, "no entry yet"
	case in.Target == targetDead:
		return shortcutRetarget, "the entry opens a file that is gone"
	case in.Done:
		return shortcutSkip, "entry in place"
	case in.Target == targetSelf:
		return shortcutRecordExisting, "the entry already opens this copy"
	case in.Target == targetLive:
		return shortcutRecordExisting, "the entry opens another copy that still exists"
	default:
		return shortcutRecordExisting, "the entry's target is unknown"
	}
}

// isUnstampedVersion reports the default version of a build without -ldflags.
func isUnstampedVersion(v string) bool {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	return v == "" || v == "1.0.0"
}

// normWinPath lower-cases p and gives it forward slashes, for prefix tests
// that must work the same in a test on any OS.
func normWinPath(p string) string {
	return strings.ToLower(strings.ReplaceAll(strings.TrimSpace(p), `\`, "/"))
}

// isTransientExePath reports whether exe runs from a place whose files are
// thrown away: one of tempDirs, any AppData\Local\Temp (also when %TEMP% is
// spelled as an 8.3 short path and the exe path is not, or the other way
// round), or the browser/Outlook cache an attachment opened in place lands in.
func isTransientExePath(exe string, tempDirs []string) bool {
	p := normWinPath(exe)
	if p == "" {
		return false
	}
	for _, d := range tempDirs {
		d = strings.TrimRight(normWinPath(d), "/")
		if d != "" && strings.HasPrefix(p, d+"/") {
			return true
		}
	}
	for _, marker := range []string{"/appdata/local/temp/", "/inetcache/", "/temporary internet files/"} {
		if strings.Contains(p, marker) {
			return true
		}
	}
	return false
}

// windowsVolumeRoot returns the drive ("C:\") or share ("\\server\share\")
// root of an absolute Windows path, "" for anything else.
func windowsVolumeRoot(p string) string {
	p = strings.ReplaceAll(p, "/", `\`)
	if len(p) >= 3 && p[1] == ':' && p[2] == '\\' &&
		((p[0] >= 'A' && p[0] <= 'Z') || (p[0] >= 'a' && p[0] <= 'z')) {
		return p[:3]
	}
	if strings.HasPrefix(p, `\\`) {
		parts := strings.SplitN(p[2:], `\`, 3)
		if len(parts) >= 2 && parts[0] != "" && parts[1] != "" {
			return `\\` + parts[0] + `\` + parts[1] + `\`
		}
	}
	return ""
}

// classifyShortcutTarget sorts the entry's target. stat is os.Stat's error;
// injected so the test needs no disk.
func classifyShortcutTarget(target, self string, stat func(string) error) shortcutTarget {
	target = strings.TrimSpace(target)
	root := windowsVolumeRoot(target)
	if target == "" || root == "" {
		return targetUnknown
	}
	if strings.EqualFold(strings.ReplaceAll(target, "/", `\`), strings.ReplaceAll(self, "/", `\`)) {
		return targetSelf
	}
	err := stat(target)
	switch {
	case err == nil:
		return targetLive
	case errors.Is(err, fs.ErrNotExist) && stat(root) == nil:
		return targetDead
	default:
		return targetUnknown
	}
}

func statErr(p string) error {
	_, err := os.Stat(p)
	return err
}

// startMenuShortcutPath is the per-user Start menu entry, in %APPDATA%.
func startMenuShortcutPath(appData string) string {
	if appData == "" {
		return ""
	}
	return filepath.Join(appData, "Microsoft", "Windows", "Start Menu", "Programs", "ST Reborn.lnk")
}

// startMenuShortcutScript writes the .lnk through WScript.Shell, the same COM
// object the shortcut retargeter after a rename already uses (see
// shortcutRetargetScript). The icon is the one embedded in the exe. Run on an
// existing entry it rewrites that entry in place.
func startMenuShortcutScript(lnk, exe string) string {
	return "$ErrorActionPreference='Stop';" +
		"New-Item -ItemType Directory -Force -Path " + psQuote(filepath.Dir(lnk)) + " | Out-Null;" +
		"$sh=New-Object -ComObject WScript.Shell;" +
		"$l=$sh.CreateShortcut(" + psQuote(lnk) + ");" +
		"$l.TargetPath=" + psQuote(exe) + ";" +
		"$l.WorkingDirectory=" + psQuote(filepath.Dir(exe)) + ";" +
		"$l.IconLocation=" + psQuote(exe+",0") + ";" +
		"$l.Description='ST Reborn';" +
		"$l.Save()"
}

// shortcutTargetScript prints the target of an existing .lnk as base64 of its
// UTF-8 bytes: PowerShell writes to a pipe in the OEM code page, which would
// garble a user folder like "C:\Users\Jürgen".
func shortcutTargetScript(lnk string) string {
	return "$ErrorActionPreference='Stop';" +
		"$l=(New-Object -ComObject WScript.Shell).CreateShortcut(" + psQuote(lnk) + ");" +
		"[Console]::Out.Write([Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes([string]$l.TargetPath)))"
}

// startMenuExe is the file the entry should open: for winget the file in its
// package folder (not the alias in WinGet\Links), else the running exe.
func startMenuExe() string {
	if exe, ok := wingetManagedExe(); ok {
		return exe
	}
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return exe
}

// startMenuTempDirs are the temp folders of this session.
func startMenuTempDirs() []string {
	dirs := []string{os.TempDir(), os.Getenv("TEMP"), os.Getenv("TMP")}
	if root := os.Getenv("SystemRoot"); root != "" {
		dirs = append(dirs, filepath.Join(root, "Temp"))
	}
	return dirs
}

// ensureStartMenuShortcut gives this Windows copy its Start menu entry, once.
// Called in the background at startup; every step is best effort.
func (a *App) ensureStartMenuShortcut() {
	if runtime.GOOS != "windows" {
		return
	}
	lnk := startMenuShortcutPath(os.Getenv("APPDATA"))
	if lnk == "" {
		return
	}
	in := startMenuInputs{
		Exe:      startMenuExe(),
		Version:  appVersion,
		TempDirs: startMenuTempDirs(),
		Done:     startMenuShortcutDone(a.GetAppFlag),
		Exists:   fileExists(lnk),
	}
	// Reading the target costs a hidden PowerShell, so only when the entry is
	// there and this copy could act on it at all.
	var target string
	if in.Exists && in.Exe != "" && !isUnstampedVersion(in.Version) && !isTransientExePath(in.Exe, in.TempDirs) {
		t, err := readShortcutTarget(lnk)
		if err != nil {
			a.logger.Info("start menu: could not read the entry's target", "shortcut", lnk, "err", err)
		}
		target = t
		in.Target = classifyShortcutTarget(t, in.Exe, statErr)
	}
	decision, why := decideStartMenuShortcut(in)
	if decision == shortcutSkip {
		a.logger.Debug("start menu: nothing to do", "why", why, "exe", in.Exe)
		return
	}
	attrs := []any{"why", why, "shortcut", lnk, "exe", in.Exe, "winget", wingetManagedFlag()}
	switch decision {
	case shortcutRecordExisting:
		a.logger.Info("start menu: entry already exists, leaving it alone", append(attrs, "target", target)...)
	case shortcutCreate, shortcutRetarget:
		if err := createShortcut(lnk, in.Exe); err != nil {
			a.logger.Info("start menu: could not write the entry, trying again next start", append(attrs, "decision", decision.String(), "err", err)...)
			return
		}
		a.logger.Info("start menu: entry written", append(attrs, "decision", decision.String(), "previousTarget", target)...)
	}
	if err := a.SetAppFlag(startMenuShortcutFlag); err != nil {
		a.logger.Info("start menu: could not remember the entry", "err", err)
	}
}
