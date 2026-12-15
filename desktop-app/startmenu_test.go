package main

import (
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

const (
	tWingetExe   = `C:\Users\someone\AppData\Local\Microsoft\WinGet\Packages\JRpersonal.STReborn_Microsoft.Winget.Source_8wekyb3d8bbwe\STR-Windows.exe`
	tDownloadExe = `C:\Users\someone\Downloads\STR-Windows.exe`
	tTemp        = `C:\Users\someone\AppData\Local\Temp`
)

func TestDecideStartMenuShortcut(t *testing.T) {
	temps := []string{tTemp}
	cases := []struct {
		name string
		in   startMenuInputs
		want shortcutDecision
	}{
		{"winget first start", startMenuInputs{Exe: tWingetExe, Version: "v1.18.0"}, shortcutCreate},
		{"direct download first start", startMenuInputs{Exe: tDownloadExe, Version: "v1.18.0"}, shortcutCreate},
		{"copy on another drive", startMenuInputs{Exe: `D:\Apps\STR.exe`, Version: "1.18.0"}, shortcutCreate},
		{"unstamped dev build", startMenuInputs{Exe: tDownloadExe, Version: "1.0.0"}, shortcutSkip},
		{"unstamped dev build with v", startMenuInputs{Exe: tDownloadExe, Version: "v1.0.0"}, shortcutSkip},
		{"no version at all", startMenuInputs{Exe: tDownloadExe, Version: ""}, shortcutSkip},
		{"running file unknown", startMenuInputs{Exe: "", Version: "v1.18.0"}, shortcutSkip},
		{"started from a zip (Explorer)", startMenuInputs{Exe: tTemp + `\Temp1_STR-Windows.zip\STR-Windows.exe`, Version: "v1.18.0"}, shortcutSkip},
		{"started from a zip (7-Zip)", startMenuInputs{Exe: tTemp + `\7zO4A1B\STR-Windows.exe`, Version: "v1.18.0"}, shortcutSkip},
		{"temp with entry dead", startMenuInputs{Exe: tTemp + `\x\STR-Windows.exe`, Version: "v1.18.0", Exists: true, Target: targetDead}, shortcutSkip},
		{"Outlook attachment", startMenuInputs{Exe: `C:\Users\someone\AppData\Local\Microsoft\Windows\INetCache\Content.Outlook\AB12CD34\STR-Windows.exe`, Version: "v1.18.0"}, shortcutSkip},
		{"flag set, user deleted the entry", startMenuInputs{Exe: tDownloadExe, Version: "v1.18.0", Done: true}, shortcutSkip},
		{"flag set, entry opens this copy", startMenuInputs{Exe: tDownloadExe, Version: "v1.18.0", Done: true, Exists: true, Target: targetSelf}, shortcutSkip},
		{"flag set, entry opens a live other copy", startMenuInputs{Exe: tDownloadExe, Version: "v1.18.0", Done: true, Exists: true, Target: targetLive}, shortcutSkip},
		{"flag set, entry target gone", startMenuInputs{Exe: tDownloadExe, Version: "v1.18.0", Done: true, Exists: true, Target: targetDead}, shortcutRetarget},
		{"flag set, entry target unknown", startMenuInputs{Exe: tDownloadExe, Version: "v1.18.0", Done: true, Exists: true, Target: targetUnknown}, shortcutSkip},
		{"entry opens this copy", startMenuInputs{Exe: tDownloadExe, Version: "v1.18.0", Exists: true, Target: targetSelf}, shortcutRecordExisting},
		{"entry opens the winget copy, still there", startMenuInputs{Exe: tDownloadExe, Version: "v1.18.0", Exists: true, Target: targetLive}, shortcutRecordExisting},
		{"entry opens a moved file", startMenuInputs{Exe: tDownloadExe, Version: "v1.18.0", Exists: true, Target: targetDead}, shortcutRetarget},
		{"entry target unreadable", startMenuInputs{Exe: tWingetExe, Version: "v1.18.0", Exists: true, Target: targetUnknown}, shortcutRecordExisting},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			c.in.TempDirs = temps
			got, why := decideStartMenuShortcut(c.in)
			if got != c.want {
				t.Errorf("decideStartMenuShortcut(%+v) = %v (%s), want %v", c.in, got, why, c.want)
			}
			if why == "" {
				t.Error("every decision needs a reason for the log")
			}
		})
	}
}

func TestStartMenuShortcutDone(t *testing.T) {
	cases := []struct {
		flags map[string]bool
		want  bool
	}{
		{map[string]bool{}, false},
		{map[string]bool{startMenuShortcutFlag: true}, true},
		// A winget copy that set the old flag (and whose user may have deleted
		// the entry since) is done as well: the update must not bring it back.
		{map[string]bool{wingetShortcutFlag: true}, true},
		{map[string]bool{"somethingElse": true}, false},
	}
	for _, c := range cases {
		if got := startMenuShortcutDone(func(n string) bool { return c.flags[n] }); got != c.want {
			t.Errorf("startMenuShortcutDone(%v) = %v, want %v", c.flags, got, c.want)
		}
	}
}

func TestIsTransientExePath(t *testing.T) {
	temps := []string{`C:\Users\LONGNA~1\AppData\Local\Temp\`, `C:\Windows\Temp`}
	cases := []struct {
		exe  string
		want bool
	}{
		{tDownloadExe, false},
		{tWingetExe, false},
		{`D:\Tools\STR-Windows.exe`, false},
		{`C:\Users\someone\Desktop\Temp stuff\STR-Windows.exe`, false},
		{`C:\Users\LONGNA~1\AppData\Local\Temp\Temp1_STR.zip\STR-Windows.exe`, true},
		// %TEMP% in 8.3 form, the exe path in long form.
		{`C:\Users\Long Name\AppData\Local\Temp\Temp1_STR.zip\STR-Windows.exe`, true},
		{`c:/windows/temp/STR-Windows.exe`, true},
		{`C:\Users\someone\AppData\Local\Microsoft\Windows\INetCache\IE\X1\STR-Windows.exe`, true},
		{`C:\Users\someone\AppData\Local\Microsoft\Windows\Temporary Internet Files\Content.Outlook\X\STR-Windows.exe`, true},
		{"", false},
	}
	for _, c := range cases {
		if got := isTransientExePath(c.exe, temps); got != c.want {
			t.Errorf("isTransientExePath(%q) = %v, want %v", c.exe, got, c.want)
		}
	}
}

func TestClassifyShortcutTarget(t *testing.T) {
	present := map[string]bool{
		`C:\`:                            true,
		`C:\Other\STR-Windows.exe`:       true,
		`\\nas\apps\`:                    true,
		`\\nas\apps\STR\STR-Windows.exe`: true,
	}
	stat := func(p string) error {
		if present[p] {
			return nil
		}
		return fs.ErrNotExist
	}
	cases := []struct {
		name, target string
		want         shortcutTarget
	}{
		{"this copy", tDownloadExe, targetSelf},
		{"this copy, other case and slashes", `c:/users/SOMEONE/downloads/str-windows.exe`, targetSelf},
		{"another live copy", `C:\Other\STR-Windows.exe`, targetLive},
		{"live copy on a share", `\\nas\apps\STR\STR-Windows.exe`, targetLive},
		{"moved away", `C:\Users\someone\Desktop\STR-Windows.exe`, targetDead},
		{"drive not attached", `E:\STR-Windows.exe`, targetUnknown},
		{"share not reachable", `\\other\share\STR-Windows.exe`, targetUnknown},
		{"empty", "", targetUnknown},
		{"relative", `STR-Windows.exe`, targetUnknown},
	}
	for _, c := range cases {
		if got := classifyShortcutTarget(c.target, tDownloadExe, stat); got != c.want {
			t.Errorf("%s: classifyShortcutTarget(%q) = %v, want %v", c.name, c.target, got, c.want)
		}
	}
	// A stat error other than "not there" (access denied, I/O) is no proof
	// that the file is gone.
	denied := func(p string) error {
		if p == `C:\` {
			return nil
		}
		return fs.ErrPermission
	}
	if got := classifyShortcutTarget(`C:\Locked\STR-Windows.exe`, tDownloadExe, denied); got != targetUnknown {
		t.Errorf("unreadable target = %v, want unknown", got)
	}
}

func TestStartMenuShortcut(t *testing.T) {
	if got := startMenuShortcutPath(""); got != "" {
		t.Errorf("no APPDATA should give no path, got %q", got)
	}
	want := filepath.Join("AD", "Microsoft", "Windows", "Start Menu", "Programs", "ST Reborn.lnk")
	if got := startMenuShortcutPath("AD"); got != want {
		t.Errorf("path = %q, want %q", got, want)
	}
	s := startMenuShortcutScript(`C:\x\ST Reborn.lnk`, `C:\pkg\o'k\STR-Windows.exe`)
	for _, w := range []string{"WScript.Shell", `$l.TargetPath='C:\pkg\o''k\STR-Windows.exe'`, `$l.IconLocation='C:\pkg\o''k\STR-Windows.exe,0'`, "$l.Save()"} {
		if !strings.Contains(s, w) {
			t.Errorf("shortcut script lacks %q:\n%s", w, s)
		}
	}
	r := shortcutTargetScript(`C:\Users\O'Brien\ST Reborn.lnk`)
	for _, w := range []string{"CreateShortcut('C:\\Users\\O''Brien\\ST Reborn.lnk')", "ToBase64String", "UTF8", "TargetPath"} {
		if !strings.Contains(r, w) {
			t.Errorf("target script lacks %q:\n%s", w, r)
		}
	}
	if strings.Contains(r, "Save()") {
		t.Error("reading the target must never write the shortcut")
	}
}

// The self-update that renames an old versioned file to STR-Windows.exe
// retargets shortcuts in the per-user Programs folder, recursively. The Start
// menu entry lives there, so it follows the rename.
func TestStartMenuEntryIsCoveredByUpdateRetarget(t *testing.T) {
	s := shortcutRetargetScript(`C:\a\STR-Windows-v0.9.95.exe`, `C:\a\STR-Windows.exe`)
	if !strings.Contains(s, "GetFolderPath('Programs'),$true") {
		t.Fatalf("the update retargeter no longer searches the Programs folder recursively:\n%s", s)
	}
	if !strings.HasSuffix(filepath.Dir(startMenuShortcutPath("AD")), "Programs") {
		t.Fatal("the Start menu entry is no longer in the Programs folder")
	}
}

func TestWindowsVolumeRoot(t *testing.T) {
	cases := map[string]string{
		`C:\x\y.exe`:           `C:\`,
		`d:/x/y.exe`:           `d:\`,
		`\\nas\apps\STR\y.exe`: `\\nas\apps\`,
		`\\nas`:                "",
		`relative\y.exe`:       "",
		`C:y.exe`:              "",
		"":                     "",
	}
	for in, want := range cases {
		if got := windowsVolumeRoot(in); got != want {
			t.Errorf("windowsVolumeRoot(%q) = %q, want %q", in, got, want)
		}
	}
}
