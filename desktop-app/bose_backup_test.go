package main

import (
	"encoding/base64"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

type fakeBoseSpeaker struct {
	id    string
	out   string
	wrote []byte
	reply string
	reads int
	dir   string
	// first, when set, answers the first read only.
	first   string
	sources string
}

func newFakeBoseSpeaker(t *testing.T) *fakeBoseSpeaker {
	t.Helper()
	f := &fakeBoseSpeaker{id: "AABBCCDDEEFF", sources: "<sources/>", dir: filepath.Join(t.TempDir(), "bose-backups")}
	r, w, d, i := boseBackupSSHRead, boseBackupSSHWrite, boseBackupDirFn, boseBackupIDFn
	src, pause := boseBackupSources, boseBackupPause
	boseBackupSources, boseBackupPause = func(string) []byte { return []byte(f.sources) }, 0
	boseBackupSSHRead = func(_, _ string, _ time.Duration) (string, error) {
		f.reads++
		if f.reads == 1 && f.first != "" {
			return f.first, nil
		}
		return f.out, nil
	}
	boseBackupSSHWrite = func(_, _ string, in io.Reader, _ time.Duration) (string, error) {
		f.wrote, _ = io.ReadAll(in)
		return f.reply, nil
	}
	boseBackupDirFn = func() (string, error) { return f.dir, nil }
	boseBackupIDFn = func(string) (string, string, string) { return f.id, "Kitchen", "SoundTouch 10" }
	t.Cleanup(func() {
		boseBackupSSHRead, boseBackupSSHWrite, boseBackupDirFn, boseBackupIDFn = r, w, d, i
		boseBackupSources, boseBackupPause = src, pause
	})
	return f
}

// speakerAnswer is what boseBackupReadCmd prints for these files, wrapped at
// 76 columns the way base64 does it, with an ssh banner in front.
func speakerAnswer(t *testing.T, files map[string][]byte) string {
	t.Helper()
	blob, _, err := writeBoseArchive(files, func(string) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	enc := base64.StdEncoding.EncodeToString(blob)
	var b strings.Builder
	b.WriteString("Warning: banner\n" + boseBackupBegin + "\n")
	for len(enc) > 76 {
		b.WriteString(enc[:76] + "\n")
		enc = enc[76:]
	}
	b.WriteString(enc + "\n" + boseBackupEnd + "\n")
	return b.String()
}

func boseFiles() map[string][]byte {
	return map[string][]byte{
		"1/Sources.xml":                 []byte(`<sources><source secret="test-secret"/></sources>`),
		"1/Presets.xml":                 []byte(`<presets/>`),
		"1/SystemConfigurationDB.xml":   []byte(`<SystemConfiguration/>`),
		"1/Deezer.user@example.com.xml": []byte(`<d/>`),
		"1/AudioVolume.xml":             []byte(`<v/>`),
		"1/NetworkProfiles.xml":         []byte(`wifi`),
		"1/AirplayConfiguration.xml":    []byte(`wifi`),
		"../rc.local":                   []byte(`evil`),
		"1/Keys/default.pem":            []byte(`key`),
	}
}

func TestPreserveBoseSettingsKeepsOneCleanCopy(t *testing.T) {
	f := newFakeBoseSpeaker(t)
	f.out = speakerAnswer(t, boseFiles())
	a := preinstallTestApp()
	if !a.preserveBoseSettings("192.0.2.1") {
		t.Fatal("no copy")
	}
	archive := filepath.Join(f.dir, "AABBCCDDEEFF.tar.gz")
	first, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	files, err := readBoseArchive(first)
	if err != nil {
		t.Fatal(err)
	}
	if string(files["1/Sources.xml"]) != string(boseFiles()["1/Sources.xml"]) {
		t.Errorf("Sources.xml = %q", files["1/Sources.xml"])
	}
	if len(files) != 5 {
		t.Errorf("%d files, want the 5 without Wi-Fi, keys and foreign paths: %v", len(files), files)
	}
	if st, _ := os.Stat(archive); runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, want 0600", st.Mode())
	}

	// The first copy stays, a reinstall does not even read the speaker.
	f.out = speakerAnswer(t, map[string][]byte{"1/Sources.xml": []byte("later")})
	if !a.preserveBoseSettings("192.0.2.1") || f.reads != 1 {
		t.Errorf("a second install read the speaker again (reads=%d)", f.reads)
	}
	if now, _ := os.ReadFile(archive); string(now) != string(first) {
		t.Error("the first copy was replaced")
	}
	info := a.BoseBackupFor("192.0.2.1")
	if _, err := time.Parse(time.RFC3339, info.SavedAt); !info.Found || err != nil {
		t.Errorf("info = %+v", info)
	}
}

func TestPreserveBoseSettingsWithoutAUsableAnswer(t *testing.T) {
	for name, out := range map[string]string{
		"nothing":    "",
		"no end":     boseBackupBegin + "\nAAAA\n",
		"not gzip":   boseBackupBegin + "\nAAAA\n" + boseBackupEnd,
		"not base64": boseBackupBegin + "\n!!!\n" + boseBackupEnd,
	} {
		f := newFakeBoseSpeaker(t)
		f.out = out
		if preinstallTestApp().preserveBoseSettings("192.0.2.1") {
			t.Errorf("%s: reported a copy", name)
		}
		if e, _ := os.ReadDir(f.dir); len(e) != 0 {
			t.Errorf("%s: left %d files", name, len(e))
		}
	}
	// A speaker that does not say who it is gets no copy at all.
	f := newFakeBoseSpeaker(t)
	f.id, f.out = "", speakerAnswer(t, boseFiles())
	if preinstallTestApp().preserveBoseSettings("192.0.2.1") || f.reads != 0 {
		t.Error("kept a copy without a device ID")
	}
}

func TestRestoreBoseSettingsWritesOnlyWhatGoesBack(t *testing.T) {
	f := newFakeBoseSpeaker(t)
	f.out = speakerAnswer(t, boseFiles())
	a := preinstallTestApp()
	a.preserveBoseSettings("192.0.2.1")
	f.reply = "STR_BOSE_RESTORE_DONE:4\n"
	if err := a.restoreBoseSettings("192.0.2.1", "aabbccddeeff"); err != nil {
		t.Fatal(err)
	}
	files, err := readBoseArchive(f.wrote)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"1/Sources.xml", "1/Presets.xml", "1/SystemConfigurationDB.xml", "1/Deezer.user@example.com.xml"} {
		if files[want] == nil {
			t.Errorf("%s did not go back", want)
		}
	}
	if len(files) != 4 {
		t.Errorf("%d files went back, want 4: %v", len(files), files)
	}
	f.reply = "STR_BOSE_RESTORE_FAILED\n"
	if a.restoreBoseSettings("192.0.2.1", "AABBCCDDEEFF") == nil {
		t.Error("a failed write passed as done")
	}
	if a.restoreBoseSettings("192.0.2.1", "112233445566") == nil {
		t.Error("another speaker's copy was found")
	}
}

// Both install paths take the full copy, after the two older steps and before
// the first write of the install itself.
func TestInstallPathsPreserveBoseSettings(t *testing.T) {
	for _, file := range []string{"install_repair.go", "install_str.go"} {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		p := strings.Index(string(b), "a.preserveBoxPresets(host)")
		c := strings.Index(string(b), "a.preserveBoseSettings(host)")
		if p < 0 || c < p {
			t.Errorf("%s: preserveBoseSettings missing or in the wrong place", file)
		}
	}
}

// The scripts keep what the rules promise: no Wi-Fi file leaves the speaker,
// and the firmware is frozen before a file is replaced.
func TestBoseBackupScripts(t *testing.T) {
	for _, want := range []string{"NetworkProfiles", "AirplayConfiguration", "-X"} {
		if !strings.Contains(boseBackupReadCmd, want) {
			t.Errorf("the read command misses %q", want)
		}
	}
	stop, mv := strings.Index(boseRestoreCmd, "kill -STOP"), strings.Index(boseRestoreCmd, "mv -f")
	if stop < 0 || mv < stop {
		t.Error("the firmware is not frozen before the files are replaced")
	}
	if _, err := boseArchiveFromOutput("x"); err == nil || errors.Is(err, io.EOF) {
		t.Error("an answer without a copy must be an error")
	}
}

const deezerSources = `<sources><sourceItem source="DEEZER" sourceAccount="user@example.com" status="READY"/></sources>`

func TestPreserveBoseSettingsReadsASecondTime(t *testing.T) {
	f := newFakeBoseSpeaker(t)
	f.first, f.out = "ssh: connection reset", speakerAnswer(t, boseFiles())
	if !preinstallTestApp().preserveBoseSettings("192.0.2.1") || f.reads != 2 {
		t.Fatalf("no copy after a second read (reads=%d)", f.reads)
	}
}

// A copy without the file that holds the logins is no complete copy, and a
// later, better one replaces it as long as STR is not on the speaker (#2829).
func TestPreserveBoseSettingsReplacesAnIncompleteCopy(t *testing.T) {
	f := newFakeBoseSpeaker(t)
	a := preinstallTestApp()
	f.sources = deezerSources
	f.out = speakerAnswer(t, map[string][]byte{"1/Presets.xml": []byte("<presets/>")})
	if a.preserveBoseSettings("192.0.2.1") || f.reads != 2 {
		t.Fatalf("a copy without the logins counted as complete (reads=%d)", f.reads)
	}
	if i := a.BoseBackupFor("192.0.2.1"); !i.Found || !i.Incomplete {
		t.Errorf("info = %+v, want found and incomplete", i)
	}
	archive := filepath.Join(f.dir, "AABBCCDDEEFF.tar.gz")
	partial, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal("the partial copy was not kept")
	}
	full := speakerAnswer(t, boseFiles())
	f.out = "STR_BOSE_COPY_WITH_STR\n" + full
	if a.preserveBoseSettings("192.0.2.1") {
		t.Error("a copy taken with STR on the speaker replaced the first one")
	}
	if now, _ := os.ReadFile(archive); string(now) != string(partial) {
		t.Error("the first copy was changed with STR on the speaker")
	}
	f.out = full
	if !a.preserveBoseSettings("192.0.2.1") {
		t.Fatal("the complete copy was not taken")
	}
	b, _ := os.ReadFile(archive)
	if files, err := readBoseArchive(b); err != nil || !boseHasLogins(files) {
		t.Errorf("logins missing after the replacement (err=%v)", err)
	}
	reads := f.reads
	if !a.preserveBoseSettings("192.0.2.1") || f.reads != reads {
		t.Error("a complete copy was read again")
	}
}

func TestBoseListsAccounts(t *testing.T) {
	for in, want := range map[string]bool{
		deezerSources: true,
		`<sourceItem source="AUX" sourceAccount="AUX"/>`:                        false,
		`<sourceItem source="DEEZER" sourceAccount=""/>`:                        false,
		`<sourceItem source="SPOTIFY" sourceAccount="SpotifyConnectUserName"/>`: false,
	} {
		if got := boseListsAccounts([]byte(in)); got != want {
			t.Errorf("%s: %v", in, got)
		}
	}
}

// After a restart SSH answers before the Bose software does (#2829).
func TestAwaitBoseService(t *testing.T) {
	newFakeBoseSpeaker(t)
	limit := boseAwaitLimit
	t.Cleanup(func() { boseAwaitLimit = limit })
	a := preinstallTestApp()
	asked := 0
	boseBackupIDFn = func(string) (string, string, string) {
		asked++
		if asked < 3 {
			return "", "", ""
		}
		return "AABBCCDDEEFF", "", ""
	}
	boseBackupSources = func(string) []byte {
		if asked < 5 {
			return nil
		}
		return []byte("<sources/>")
	}
	if !a.awaitBoseService("192.0.2.1") || asked != 5 {
		t.Errorf("asked %d times, want it to wait for both answers", asked)
	}
	boseAwaitLimit = 0
	boseBackupSources = func(string) []byte { return nil }
	if a.awaitBoseService("192.0.2.1") {
		t.Error("a silent speaker counts as ready")
	}
}

func TestPreserveBoseSettingsWithoutAnAnswerAboutTheSources(t *testing.T) {
	f := newFakeBoseSpeaker(t)
	f.sources = ""
	files := boseFiles()
	delete(files, "1/Sources.xml")
	f.out = speakerAnswer(t, files)
	a := preinstallTestApp()
	if a.preserveBoseSettings("192.0.2.1") {
		t.Error("a copy without the logins counts as complete although the speaker said nothing about its sources")
	}
	if i := a.BoseBackupFor("192.0.2.1"); !i.Found || !i.Incomplete {
		t.Errorf("info = %+v, want found and incomplete", i)
	}
}
