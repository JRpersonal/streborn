package main

import (
	"log/slog"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

// TestLiveBoseBackup takes the copy from a real speaker into a temp folder
// and, with STR_LIVE_BOSE_RESTORE=1, puts it back and restarts the speaker.
// STR_LIVE_BOX names the speaker; SSH has to be open on it.
func TestLiveBoseBackup(t *testing.T) {
	host := os.Getenv("STR_LIVE_BOX")
	if host == "" || os.Getenv("STR_LIVE_BOSE") == "" {
		t.Skip("needs STR_LIVE_BOX and STR_LIVE_BOSE=1")
	}
	dir := t.TempDir()
	old := boseBackupDirFn
	boseBackupDirFn = func() (string, error) { return dir, nil }
	t.Cleanup(func() { boseBackupDirFn = old })
	a := &App{logger: slog.New(slog.NewTextHandler(os.Stderr, nil))}
	start := time.Now()
	if !a.preserveBoseSettings(host) {
		t.Fatal("no copy")
	}
	t.Logf("copy took %s, info %+v", time.Since(start).Round(time.Millisecond), a.BoseBackupFor(host).Found)
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if b, err := os.ReadFile(dir + "/" + e.Name()); err == nil {
			if files, err := readBoseArchive(b); err == nil {
				for n, c := range files {
					t.Logf("  %s %d bytes, goes back: %v", n, len(c), boseRestoreNameRe.MatchString(n))
				}
			}
		}
	}
	if os.Getenv("STR_LIVE_BOSE_RESTORE") == "" {
		return
	}
	// A new name in between: the old one after the restart proves that the
	// files went back and that the firmware did not write over them.
	_, before, _ := boseBackupDeviceID(host)
	resp, err := http.Post("http://"+host+":8090/name", "application/xml", strings.NewReader("<name>STR restore test</name>"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	time.Sleep(4 * time.Second)
	if _, now, _ := boseBackupDeviceID(host); now != "STR restore test" {
		t.Fatalf("the speaker did not take the test name, it says %q", now)
	}
	if err := a.restoreBoseSettings(host, a.boseBackupIDForHost(host)); err != nil {
		t.Fatal(err)
	}
	if err := boxReboot(host); err != nil {
		t.Logf("reboot: %v", err)
	}
	time.Sleep(45 * time.Second)
	for end := time.Now().Add(4 * time.Minute); time.Now().Before(end); time.Sleep(5 * time.Second) {
		if _, now, _ := boseBackupDeviceID(host); now != "" {
			if now != before {
				t.Errorf("name after the restart = %q, want %q", now, before)
			}
			t.Logf("back after the restart as %q", now)
			return
		}
	}
	t.Error("the speaker did not come back")
}
