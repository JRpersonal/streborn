package webui

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// clientWake is startVolumeWake (start volume 25, level 50 before standby)
// with a log the test reads.
func clientWake(t *testing.T) (*Server, *fakeWakingBox, *syncBuffer, func(bool)) {
	t.Helper()
	box := &fakeWakingBox{level: 50}
	s := newWakingServer(t, box)
	buf := &syncBuffer{}
	s.logger = slog.New(slog.NewTextHandler(buf, nil))
	s.startVolumePath = filepath.Join(t.TempDir(), "start-volume")
	if err := os.WriteFile(s.startVolumePath, []byte("25"), 0o644); err != nil {
		t.Fatal(err)
	}
	s.newPlayRestoreT = &newPlayRestoreTiming{wait: 50 * time.Millisecond, poll: 5 * time.Millisecond, echo: 2 * time.Second}
	s.noteAwakeLevel(50)
	playSent := s.ensureBoxReadyForNewPlay(context.Background(), nowPlayingSnapshot{Source: "STANDBY"}, radioTarget)
	return s, box, buf, playSent
}

func waitForLog(t *testing.T, buf *syncBuffer, want string) string {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if out := buf.String(); strings.Contains(out, want) {
			return out
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("log never said %q:\n%s", want, buf.String())
	return ""
}

// #2181, bundle of 2026-12-09 09:48: an ST20 with a start volume of 30 was
// found at 19 before the restore and left there. The 19 was a client's write
// through STR's volume API (the app sending its slider's last level again
// after the play), and nothing in the bundle said so. A level a client sets
// during the wake stays, and the restore's log line now names the client.
func TestNewPlayWakeNamesTheClientThatChangedTheLevel(t *testing.T) {
	t.Parallel()
	s, box, buf, playSent := clientWake(t)
	putBoxVolume(t, s, 19)
	playSent(true)
	out := waitForLog(t, buf, "leaving it")
	if !strings.Contains(out, `msg="volume set by a client" vol=19 remote=192.0.2.1:1234`) ||
		!strings.Contains(out, "duringWake=true") {
		t.Fatalf("the client's write was not logged with its address:\n%s", out)
	}
	if !strings.Contains(out, `changedBy="a client through STR's volume API: 192.0.2.1:1234`) {
		t.Fatalf("the restore did not name the client:\n%s", out)
	}
	box.mu.Lock()
	lvl := box.level
	box.mu.Unlock()
	if lvl != 19 {
		t.Fatalf("level %d, the client's 19 was overwritten", lvl)
	}
}

// A level nobody wrote through STR is named as such, so a bundle tells the
// two apart.
func TestNewPlayWakeSaysWhenNoClientChangedTheLevel(t *testing.T) {
	t.Parallel()
	_, box, buf, playSent := clientWake(t)
	box.setLevel(12)
	playSent(true)
	out := waitForLog(t, buf, "leaving it")
	if !strings.Contains(out, `changedBy="not through STR's volume API`) {
		t.Fatalf("the restore did not say the level came from elsewhere:\n%s", out)
	}
}

// A client write the restore did not see in its own wake is not named: a
// write from an earlier wake, or another level than the one found.
func TestNewPlayWakeNamesOnlyTheLevelTheClientWrote(t *testing.T) {
	t.Parallel()
	s, box, buf, playSent := clientWake(t)
	putBoxVolume(t, s, 19)
	box.setLevel(17) // a key step after the client's write
	playSent(true)
	out := waitForLog(t, buf, "leaving it")
	if strings.Contains(out, `changedBy="a client`) {
		t.Fatalf("the restore named a client for a level it did not write:\n%s", out)
	}
}

// Outside a wake a slider drag logs its first write at Info and the rest at
// Debug only.
func TestClientVolumeWritesAreLoggedOncePerBurst(t *testing.T) {
	t.Parallel()
	box := &fakeWakingBox{level: 20}
	s := newWakingServer(t, box)
	buf := &syncBuffer{}
	s.logger = slog.New(slog.NewTextHandler(buf, nil))
	for _, v := range []int{21, 22, 23} {
		putBoxVolume(t, s, v)
	}
	if n := strings.Count(buf.String(), "volume set by a client"); n != 1 {
		t.Fatalf("%d Info lines for one drag, want 1:\n%s", n, buf.String())
	}
	if !strings.Contains(buf.String(), "vol=21") || !strings.Contains(buf.String(), "duringWake=false") {
		t.Fatalf("the drag's first write was not the one logged:\n%s", buf.String())
	}
}
