package main

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Every test in this package writes its speaker locks into a temp folder, never
// into the developer's own config folder.
func init() {
	dir := filepath.Join(os.TempDir(), "str-test-locks")
	speakerLockDir = func() string { return dir }
}

func TestSpeakerLockKeyKeepsOnlySafeCharacters(t *testing.T) {
	cases := map[string]string{
		"192.168.1.20":    "192.168.1.20",
		" Box.Local ":     "box.local",
		"fe80::1%en0":     "fe80__1_en0",
		"../../etc/passw": ".._.._etc_passw",
	}
	for in, want := range cases {
		if got := speakerLockKey(in); got != want {
			t.Errorf("speakerLockKey(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestSpeakerLockHelperProcess is not a test: it is the second process the
// cross-process test starts. It holds the lock for the host in its env until
// its stdin closes.
func TestSpeakerLockHelperProcess(t *testing.T) {
	host := os.Getenv("STR_LOCK_HELPER_HOST")
	if host == "" {
		t.Skip("helper process only")
	}
	processLabel = "strctl"
	release, err := acquireSpeakerLock(host, "an install")
	if err != nil {
		t.Fatalf("helper could not take the lock: %v", err)
	}
	defer release()
	os.Stdout.WriteString("ready\n")
	_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
}

func TestSpeakerLockRefusesWhileAnotherProcessHoldsIt(t *testing.T) {
	host := "198.51.100.7"
	cmd := exec.Command(os.Args[0], "-test.run=^TestSpeakerLockHelperProcess$")
	cmd.Env = append(os.Environ(), "STR_LOCK_HELPER_HOST="+host)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stdin.Close(); _ = cmd.Wait() }()
	ready := make(chan bool, 1)
	go func() {
		sc := bufio.NewScanner(stdout)
		for sc.Scan() {
			if strings.TrimSpace(sc.Text()) == "ready" {
				ready <- true
				return
			}
		}
		ready <- false
	}()
	select {
	case ok := <-ready:
		if !ok {
			t.Fatal("helper exited before taking the lock")
		}
	case <-time.After(30 * time.Second):
		t.Fatal("helper never took the lock")
	}

	_, err = acquireSpeakerLock(host, "an update")
	held, ok := err.(errSpeakerLockHeld)
	if !ok {
		t.Fatalf("lock taken while another process holds it: err=%v", err)
	}
	if !strings.Contains(held.holder, "strctl: an install") {
		t.Errorf("refusal does not name the holder: %q", held.holder)
	}
	// The in-process guard turns it into the busy token the window knows.
	if _, cerr := (&boxBusy{busy: map[string]string{}}).claim(host, "an update"); cerr == nil ||
		!strings.Contains(cerr.Error(), errBoxBusyToken) {
		t.Errorf("claim did not refuse with the busy token: %v", cerr)
	}

	// Once the other process lets go, the speaker is free again.
	_ = stdin.Close()
	_ = cmd.Wait()
	release, err := acquireSpeakerLock(host, "an update")
	if err != nil {
		t.Fatalf("lock still refused after the other process ended: %v", err)
	}
	release()
}

func TestSpeakerLockIsFreeAfterRelease(t *testing.T) {
	release, err := acquireSpeakerLock("198.51.100.8", "an update")
	if err != nil {
		t.Fatal(err)
	}
	release()
	release2, err := acquireSpeakerLock("198.51.100.8", "an install")
	if err != nil {
		t.Fatalf("second take after release refused: %v", err)
	}
	release2()
}
