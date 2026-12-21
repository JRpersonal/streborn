package main

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestIsWingetManagedPath(t *testing.T) {
	cases := []struct {
		name string
		path string
		want bool
	}{
		{"user scope", `C:\Users\someone\AppData\Local\Microsoft\WinGet\Packages\JRpersonal.STReborn_Microsoft.Winget.Source_8wekyb3d8bbwe\STR-Windows.exe`, true},
		{"user scope command alias hardlink", `C:\Users\someone\AppData\Local\Microsoft\WinGet\Packages\JRpersonal.STReborn_Microsoft.Winget.Source_8wekyb3d8bbwe\streborn.exe`, true},
		{"machine scope", `C:\Program Files\WinGet\Packages\JRpersonal.STReborn_Microsoft.Winget.Source_8wekyb3d8bbwe\STR-Windows.exe`, true},
		{"machine scope x86", `C:\Program Files (x86)\WinGet\Packages\JRpersonal.STReborn_Microsoft.Winget.Source_8wekyb3d8bbwe\STR-Windows.exe`, true},
		{"local manifest source", `C:\Users\someone\AppData\Local\Microsoft\WinGet\Packages\JRpersonal.STReborn__DefaultSource\STR-Windows.exe`, true},
		{"moved package root", `D:\Tools\Portable\JRpersonal.STReborn_Microsoft.Winget.Source_8wekyb3d8bbwe\STR-Windows.exe`, true},
		{"different case", `c:\users\someone\appdata\local\microsoft\winget\packages\jrpersonal.streborn_microsoft.winget.source_8wekyb3d8bbwe\str-windows.exe`, true},
		{"versioned exe name", `C:\Users\someone\AppData\Local\Microsoft\WinGet\Packages\JRpersonal.STReborn_Microsoft.Winget.Source_8wekyb3d8bbwe\STR-Windows-v1.0.1.exe`, true},
		{"forward slashes", `C:/Program Files/WinGet/Packages/JRpersonal.STReborn_Microsoft.Winget.Source_8wekyb3d8bbwe/STR-Windows.exe`, true},
		{"downloads folder", `C:\Users\someone\Downloads\STR-Windows.exe`, false},
		{"versioned in downloads", `C:\Users\someone\Downloads\STR-Windows-v1.0.1.exe`, false},
		{"winget links alias", `C:\Users\someone\AppData\Local\Microsoft\WinGet\Links\streborn.exe`, false},
		{"another winget package", `C:\Users\someone\AppData\Local\Microsoft\WinGet\Packages\Other.Tool_Microsoft.Winget.Source_8wekyb3d8bbwe\tool.exe`, false},
		{"id without source suffix", `C:\Users\someone\AppData\Local\Microsoft\WinGet\Packages\JRpersonal.STReborn\STR-Windows.exe`, false},
		{"id prefix but different package", `C:\Users\someone\AppData\Local\Microsoft\WinGet\Packages\JRpersonal.STRebornBeta_x\STR-Windows.exe`, false},
		{"bare underscore folder", `C:\WinGet\Packages\JRpersonal.STReborn_\STR-Windows.exe`, false},
		{"nested below the package folder", `C:\WinGet\Packages\JRpersonal.STReborn_src\sub\STR-Windows.exe`, false},
		{"the folder itself", `C:\WinGet\Packages\JRpersonal.STReborn_src\`, false},
		{"empty", ``, false},
		{"bare file", `STR-Windows.exe`, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := isWingetManagedPath(c.path); got != c.want {
				t.Errorf("isWingetManagedPath(%q) = %v, want %v", c.path, got, c.want)
			}
		})
	}
}

func TestWingetCommands(t *testing.T) {
	want := "winget upgrade --id JRpersonal.STReborn --exact --silent --accept-source-agreements --accept-package-agreements"
	if got := wingetManualCommand(); got != want {
		t.Errorf("manual command = %q, want %q", got, want)
	}
	for _, v := range []string{"v1.0.3", "1.0.3", " V1.0.3 "} {
		got := wingetShowArgs(v)
		exp := []string{"show", "--id", "JRpersonal.STReborn", "--exact", "--version", "1.0.3", "--accept-source-agreements"}
		if !reflect.DeepEqual(got, exp) {
			t.Errorf("wingetShowArgs(%q) = %v, want %v", v, got, exp)
		}
	}
}

func TestWingetUpgradeScript(t *testing.T) {
	s := wingetUpgradeScript(4242, `C:\Users\o'neil\AppData\Local\Microsoft\WindowsApps\winget.exe`,
		`C:\Users\o'neil\AppData\Local\Microsoft\WinGet\Packages\JRpersonal.STReborn_x\STR-Windows.exe`,
		`C:\Users\o'neil\AppData\Roaming\ST Reborn\winget-upgrade-failed`)
	for _, want := range []string{
		"Wait-Process -Id 4242",
		`& 'C:\Users\o''neil\AppData\Local\Microsoft\WindowsApps\winget.exe' 'upgrade' '--id' 'JRpersonal.STReborn' '--exact' '--silent' '--accept-source-agreements' '--accept-package-agreements'`,
		`Set-Content -LiteralPath 'C:\Users\o''neil\AppData\Roaming\ST Reborn\winget-upgrade-failed'`,
		`Start-Process -FilePath 'C:\Users\o''neil\AppData\Local\Microsoft\WinGet\Packages\JRpersonal.STReborn_x\STR-Windows.exe'`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("script lacks %q:\n%s", want, s)
		}
	}
	// The relaunch comes after winget, whatever winget answered.
	if strings.Index(s, "Start-Process") < strings.Index(s, "'upgrade'") {
		t.Errorf("app is started before the upgrade ran:\n%s", s)
	}
}

func TestFindWinget(t *testing.T) {
	notOnPath := func(string) (string, error) { return "", errors.New("not found") }
	onPath := func(string) (string, error) { return `C:\Tools\winget.exe`, nil }
	alias := filepath.Join(`LAD`, "Microsoft", "WindowsApps", "winget.exe")
	existsOnly := func(p string) func(string) bool { return func(q string) bool { return q == p } }

	if got := findWinget(onPath, "LAD", existsOnly(alias)); got != `C:\Tools\winget.exe` {
		t.Errorf("PATH should win, got %q", got)
	}
	if got := findWinget(notOnPath, "LAD", existsOnly(alias)); got != alias {
		t.Errorf("alias fallback: got %q, want %q", got, alias)
	}
	if got := findWinget(notOnPath, "LAD", existsOnly("")); got != "" {
		t.Errorf("nothing there should be empty, got %q", got)
	}
	if got := findWinget(notOnPath, "", func(string) bool { return true }); got != "" {
		t.Errorf("no LOCALAPPDATA should be empty, got %q", got)
	}
}

// Everything except a started helper falls back to the download, so no
// outcome leaves the user waiting for winget or holding a terminal command.
func TestWingetOutcome(t *testing.T) {
	cmd := wingetManualCommand()
	cases := map[string]WingetUpdateResult{
		wingetReasonStarted:      {Started: true, Command: cmd, Reason: wingetReasonStarted},
		wingetReasonNotOffered:   {Fallback: true, Command: cmd, Reason: wingetReasonNotOffered},
		wingetReasonNotFound:     {Fallback: true, Command: cmd, Reason: wingetReasonNotFound},
		wingetReasonStartFailed:  {Fallback: true, Command: cmd, Reason: wingetReasonStartFailed},
		wingetReasonNotManaged:   {Fallback: true, Command: cmd, Reason: wingetReasonNotManaged},
		wingetReasonFailedBefore: {Fallback: true, Command: cmd, Reason: wingetReasonFailedBefore},
		wingetReasonUnsupported:  {Fallback: true, Command: cmd, Reason: wingetReasonUnsupported},
	}
	for reason, want := range cases {
		if got := wingetOutcome(reason); got != want {
			t.Errorf("wingetOutcome(%q) = %+v, want %+v", reason, got, want)
		}
	}
}

// After the previous run's winget upgrade failed, this run does not hand
// winget the same job again: UpdateViaWinget answers Fallback at once.
func TestUpdateViaWingetFallsBackAfterAFailedRun(t *testing.T) {
	t.Cleanup(func() { wingetFailedLastRun.Store(false) })
	a := &App{logger: slog.New(slog.DiscardHandler)}
	wingetFailedLastRun.Store(true)
	res, err := a.UpdateViaWinget("v1.20.1")
	if err != nil {
		t.Fatal(err)
	}
	if res.Started || !res.Fallback {
		t.Errorf("got %+v, want a fallback to the download", res)
	}
	if _, managed := wingetManagedExe(); managed && res.Reason != wingetReasonFailedBefore {
		t.Errorf("reason %q, want %q", res.Reason, wingetReasonFailedBefore)
	}
}

// fakeRecord is a winget ARP entry in memory.
type fakeRecord map[string]string

func (r fakeRecord) GetString(name string) (string, error) {
	v, ok := r[name]
	if !ok {
		return "", os.ErrNotExist
	}
	return v, nil
}

func (r fakeRecord) SetString(name, value string) error {
	r[name] = value
	return nil
}

const testWingetExe = `C:\Users\someone\AppData\Local\Microsoft\WinGet\Packages\JRpersonal.STReborn_Microsoft.Winget.Source_8wekyb3d8bbwe\streborn.exe`

func wingetRecordAsWritten() fakeRecord {
	return fakeRecord{
		"WinGetPackageIdentifier": "JRpersonal.STReborn",
		"WinGetInstallerType":     "portable",
		"DisplayVersion":          "1.3.0",
		"TargetFullPath":          testWingetExe,
		"SHA256":                  "fe5e6af67dbce9964fc971c28b85840ba1da9262df250bbccdc8f7dbf04232b2",
	}
}

func TestUpdateWingetRecord(t *testing.T) {
	const sum = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	t.Run("own portable record", func(t *testing.T) {
		rec := wingetRecordAsWritten()
		// Same file, spelled the way another caller might.
		exe := strings.ToLower(strings.ReplaceAll(testWingetExe, `\`, "/"))
		if err := updateWingetRecord(rec, nil, exe, "1.20.1", sum); err != nil {
			t.Fatal(err)
		}
		if rec["DisplayVersion"] != "1.20.1" || rec["SHA256"] != sum {
			t.Errorf("record = %v", rec)
		}
		if rec["TargetFullPath"] != testWingetExe {
			t.Errorf("the file path must stay as winget wrote it, got %q", rec["TargetFullPath"])
		}
	})
	refuse := map[string]func(fakeRecord){
		"another file":           func(r fakeRecord) { r["TargetFullPath"] = `C:\Elsewhere\streborn.exe` },
		"not portable":           func(r fakeRecord) { r["WinGetInstallerType"] = "msi" },
		"no installer type":      func(r fakeRecord) { delete(r, "WinGetInstallerType") },
		"no file in the record":  func(r fakeRecord) { delete(r, "TargetFullPath") },
		"empty file in a record": func(r fakeRecord) { r["TargetFullPath"] = "" },
	}
	for name, spoil := range refuse {
		t.Run(name, func(t *testing.T) {
			rec := wingetRecordAsWritten()
			spoil(rec)
			if err := updateWingetRecord(rec, nil, testWingetExe, "1.20.1", sum); err == nil {
				t.Fatal("a record that is not winget's for this file was changed")
			}
			if rec["DisplayVersion"] != "1.3.0" {
				t.Errorf("version changed to %q", rec["DisplayVersion"])
			}
		})
	}
	t.Run("nothing to record", func(t *testing.T) {
		rec := wingetRecordAsWritten()
		if err := updateWingetRecord(rec, nil, testWingetExe, "", sum); err == nil {
			t.Error("empty version accepted")
		}
		if err := updateWingetRecord(rec, nil, testWingetExe, "1.20.1", ""); err == nil {
			t.Error("empty checksum accepted")
		}
		if rec["DisplayVersion"] != "1.3.0" || rec["SHA256"] != wingetRecordAsWritten()["SHA256"] {
			t.Errorf("record changed: %v", rec)
		}
	})
}

// fakeIndex is winget's file list of an archive package in memory, keyed by
// the lower-cased path as its COLLATE NOCASE column compares.
type fakeIndex map[string]string

func (x fakeIndex) FileMatches(path, sha string) (bool, error) {
	v, ok := x[strings.ToLower(path)]
	return ok && strings.EqualFold(v, sha), nil
}

func (x fakeIndex) SetFileSHA256(path, sha string) error {
	k := strings.ToLower(path)
	if _, ok := x[k]; !ok {
		return os.ErrNotExist
	}
	x[k] = sha
	return nil
}

const testWingetCtl = `C:\Users\someone\AppData\Local\Microsoft\WinGet\Packages\JRpersonal.STReborn_Microsoft.Winget.Source_8wekyb3d8bbwe\strctl.exe`

// archiveRecordAsWritten is winget's record of the zip package (v1.21.0 on):
// no file, no checksum, only the folder. A record carried over from the
// single-exe package keeps its old TargetFullPath and SHA256, which winget
// ignores once the file list exists.
func archiveRecordAsWritten() fakeRecord {
	return fakeRecord{
		"WinGetPackageIdentifier": "JRpersonal.STReborn",
		"WinGetInstallerType":     "portable",
		"DisplayVersion":          "1.21.0",
		"InstallLocation":         wingetFolderOf(testWingetExe),
	}
}

func archiveIndexAsWritten() fakeIndex {
	return fakeIndex{
		strings.ToLower(testWingetExe): strings.Repeat("aa", 32),
		strings.ToLower(testWingetCtl): strings.Repeat("cc", 32),
	}
}

// TestUpdateWingetRecordArchive: for the zip package the new checksum goes into
// winget's file list (strctl's stays), the version into the record.
func TestUpdateWingetRecordArchive(t *testing.T) {
	sum := strings.Repeat("01", 32)
	rec, idx := archiveRecordAsWritten(), archiveIndexAsWritten()
	if err := updateWingetRecord(rec, idx, testWingetExe, "1.21.1", sum); err != nil {
		t.Fatal(err)
	}
	if rec["DisplayVersion"] != "1.21.1" {
		t.Errorf("version %q", rec["DisplayVersion"])
	}
	if _, ok := rec["SHA256"]; ok {
		t.Error("a checksum was written into an archive package's record")
	}
	if ok, _ := idx.FileMatches(testWingetExe, sum); !ok {
		t.Errorf("file list = %v", idx)
	}
	if ok, _ := idx.FileMatches(testWingetCtl, strings.Repeat("cc", 32)); !ok {
		t.Error("strctl's checksum changed")
	}
	if wingetRecordStale(rec, idx, testWingetExe, "1.21.1", sum) {
		t.Error("the mended record is still stale")
	}
	if !wingetRecordStale(archiveRecordAsWritten(), archiveIndexAsWritten(), testWingetExe, "1.21.0", sum) {
		t.Error("a file list with another checksum is not stale")
	}

	refuse := map[string]func(fakeRecord){
		"another folder":    func(r fakeRecord) { r["InstallLocation"] = `C:\Elsewhere` },
		"no folder":         func(r fakeRecord) { delete(r, "InstallLocation") },
		"not portable":      func(r fakeRecord) { r["WinGetInstallerType"] = "zip" },
		"no installer type": func(r fakeRecord) { delete(r, "WinGetInstallerType") },
	}
	for name, spoil := range refuse {
		t.Run(name, func(t *testing.T) {
			rec, idx := archiveRecordAsWritten(), archiveIndexAsWritten()
			spoil(rec)
			if err := updateWingetRecord(rec, idx, testWingetExe, "1.21.1", sum); err == nil {
				t.Fatal("a record that is not winget's for this folder was changed")
			}
			if rec["DisplayVersion"] != "1.21.0" || !reflect.DeepEqual(idx, archiveIndexAsWritten()) {
				t.Errorf("changed: %v %v", rec, idx)
			}
		})
	}
	t.Run("file not listed", func(t *testing.T) {
		rec, idx := archiveRecordAsWritten(), fakeIndex{}
		if err := updateWingetRecord(rec, idx, testWingetExe, "1.21.1", sum); err == nil {
			t.Fatal("accepted a file the list does not hold")
		}
		if rec["DisplayVersion"] != "1.21.0" {
			t.Error("the version moved on without the checksum")
		}
	})
}

// TestUpdateWingetRecordAcrossTheSwitch: the package went from the single exe
// to the zip (v1.21.0) and back to the single exe. A record carried over to
// the zip still names the file: the file list wins and the record's checksum
// follows along. A single-exe record next to a file list left behind that no
// longer holds the exe: the record is the package's own.
func TestUpdateWingetRecordAcrossTheSwitch(t *testing.T) {
	sum := strings.Repeat("01", 32)
	t.Run("zip layout, record carried over from the single exe", func(t *testing.T) {
		rec, idx := archiveRecordAsWritten(), archiveIndexAsWritten()
		rec["TargetFullPath"] = testWingetExe
		rec["SHA256"] = strings.Repeat("ee", 32)
		if err := updateWingetRecord(rec, idx, testWingetExe, "1.21.1", sum); err != nil {
			t.Fatal(err)
		}
		if ok, _ := idx.FileMatches(testWingetExe, sum); !ok {
			t.Errorf("file list = %v", idx)
		}
		if rec["SHA256"] != sum || rec["DisplayVersion"] != "1.21.1" {
			t.Errorf("record = %v", rec)
		}
		if wingetRecordStale(rec, idx, testWingetExe, "1.21.1", sum) {
			t.Error("the mended record is still stale")
		}
	})
	t.Run("single exe after the zip, file list left behind", func(t *testing.T) {
		rec := wingetRecordAsWritten()
		rec["InstallLocation"] = wingetFolderOf(testWingetExe)
		left := fakeIndex{strings.ToLower(testWingetCtl): strings.Repeat("cc", 32)}
		if !wingetRecordStale(rec, left, testWingetExe, "1.22.0", sum) {
			t.Error("a record with the old version and checksum is not stale")
		}
		if err := updateWingetRecord(rec, left, testWingetExe, "1.22.0", sum); err != nil {
			t.Fatal(err)
		}
		if rec["SHA256"] != sum || rec["DisplayVersion"] != "1.22.0" {
			t.Errorf("record = %v", rec)
		}
		if !reflect.DeepEqual(left, fakeIndex{strings.ToLower(testWingetCtl): strings.Repeat("cc", 32)}) {
			t.Errorf("the list left behind was changed: %v", left)
		}
		if wingetRecordStale(rec, left, testWingetExe, "1.22.0", sum) {
			t.Error("the mended record is still stale")
		}
	})
	t.Run("single exe, no file list", func(t *testing.T) {
		rec := wingetRecordAsWritten()
		if err := updateWingetRecord(rec, nil, testWingetExe, "1.22.0", sum); err != nil {
			t.Fatal(err)
		}
		if rec["SHA256"] != sum || rec["DisplayVersion"] != "1.22.0" {
			t.Errorf("record = %v", rec)
		}
	})
}

func TestWingetIndexPath(t *testing.T) {
	want := `C:\Users\someone\AppData\Local\Microsoft\WinGet\Packages\JRpersonal.STReborn_Microsoft.Winget.Source_8wekyb3d8bbwe\JRpersonal.STReborn_Microsoft.Winget.Source_8wekyb3d8bbwe.db`
	if got := wingetIndexPath(testWingetExe); got != want {
		t.Errorf("got %q", got)
	}
	if got := wingetIndexPath("streborn.exe"); got != "" {
		t.Errorf("bare file: got %q", got)
	}
}

func TestWingetRecordKey(t *testing.T) {
	if got := wingetRecordKey(testWingetExe); got != "JRpersonal.STReborn_Microsoft.Winget.Source_8wekyb3d8bbwe" {
		t.Errorf("got %q", got)
	}
	if got := wingetRecordKey("streborn.exe"); got != "" {
		t.Errorf("bare file: got %q", got)
	}
}

func TestWingetVersion(t *testing.T) {
	for in, want := range map[string]string{
		"v1.20.1":  "1.20.1",
		"1.20.1":   "1.20.1",
		" v2.0.10": "2.0.10",
		"":         "",
		"v1.20":    "",
		"latest":   "",
	} {
		if got := wingetVersion(in); got != want {
			t.Errorf("wingetVersion(%q) = %q, want %q", in, got, want)
		}
	}
}

// The checksum is the one winget records: lower-case hex SHA256 of the file.
func TestFileSHA256(t *testing.T) {
	p := filepath.Join(t.TempDir(), "streborn.exe")
	if err := os.WriteFile(p, []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := fileSHA256(p)
	if err != nil {
		t.Fatal(err)
	}
	if got != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Errorf("got %s", got)
	}
}

func TestReadWingetFailMarker(t *testing.T) {
	p := filepath.Join(t.TempDir(), wingetFailMarkerName)
	if _, ok := readWingetFailMarker(p); ok {
		t.Fatal("missing marker reported as present")
	}
	if err := os.WriteFile(p, []byte("-1978335189\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, ok := readWingetFailMarker(p)
	if !ok || code != "-1978335189" {
		t.Errorf("got %q %v", code, ok)
	}
	if _, ok := readWingetFailMarker(p); ok {
		t.Error("marker reported twice")
	}
}

// Off Windows there is no winget install, so the download and install steps
// stay exactly as they were.
func TestWingetNeverManagedOffWindows(t *testing.T) {
	if _, ok := wingetManagedExe(); ok && filepath.Separator != '\\' {
		t.Error("a non-Windows build reported a winget install")
	}
}

// TestWingetRecordStale: the record the v1.20.2/v1.20.3 update left behind
// (new checksum, old version) is stale and gets mended at start; a record that
// names this build exactly is left alone.
func TestWingetRecordStale(t *testing.T) {
	sum := strings.Repeat("ab", 32)
	left := fakeRecord{"DisplayVersion": "1.20.3", "SHA256": sum}
	if !wingetRecordStale(left, nil, testWingetExe, "1.20.4", sum) {
		t.Error("a record naming the old version over the new checksum is not stale")
	}
	if !wingetRecordStale(fakeRecord{"DisplayVersion": "1.20.4", "SHA256": "00"}, nil, testWingetExe, "1.20.4", sum) {
		t.Error("a record with another checksum is not stale")
	}
	if !wingetRecordStale(fakeRecord{"SHA256": sum}, nil, testWingetExe, "1.20.4", sum) {
		t.Error("a record without a version is not stale")
	}
	if wingetRecordStale(fakeRecord{"DisplayVersion": "1.20.4", "SHA256": strings.ToUpper(sum)}, nil, testWingetExe, "1.20.4", sum) {
		t.Error("a record that names this build is stale")
	}
}

// TestApplyWindowsReadsTheDownloadedVersion guards the v1.20.4 finding: after
// the rename, the loader still answers the old version for the running exe's
// path, so the winget record must get the version of the downloaded file.
func TestApplyWindowsReadsTheDownloadedVersion(t *testing.T) {
	src, err := os.ReadFile("update_app.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(src), "a.syncWingetRecord(wingetExe, updateVersionOf(newExe))") {
		t.Error("applyWindows no longer reads the winget record's version from the downloaded file")
	}
	if strings.Contains(string(src), "a.syncWingetRecord(wingetExe, updateVersionOf(exe))") {
		t.Error("applyWindows reads the winget record's version from the running path again")
	}
}
