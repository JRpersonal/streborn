package webui

import (
	"context"
	"encoding/base64"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/presets"
)

// fakeNet is a network the test switches on: until then the probe answers
// "not ready" the way a speaker straight out of a power cut does. Driven by
// the test, not by a clock, so a loaded machine cannot let the network come
// up before the resume even looked.
type fakeNet struct {
	mu      sync.Mutex
	ready   bool
	upAt    time.Time
	probes  int
	probed  chan struct{} // closed on the first probe
	onceCls sync.Once
}

func newFakeNet(ready bool) *fakeNet {
	return &fakeNet{ready: ready, probed: make(chan struct{})}
}

func (f *fakeNet) probe(_ context.Context, _ string) (bool, string) {
	f.onceCls.Do(func() { close(f.probed) })
	f.mu.Lock()
	defer f.mu.Unlock()
	f.probes++
	if f.ready {
		return true, ""
	}
	return false, "no network interface with carrier and an address yet"
}

// comeUp switches the network on.
func (f *fakeNet) comeUp() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ready, f.upAt = true, time.Now()
}

func (f *fakeNet) cameUp() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.upAt
}

// awaitProbe waits until the resume asked for the network the first time.
func (f *fakeNet) awaitProbe(t *testing.T, d time.Duration) {
	t.Helper()
	select {
	case <-f.probed:
	case <-time.After(d):
		t.Fatal("the resume never checked the network")
	}
}

// netWaitServer is resumeTestServer with a fast network wait and a captured
// log.
func netWaitServer(t *testing.T, nowPlaying string, fn *fakeNet, waitCap time.Duration) (*Server, *soapRecorder, *syncBuf) {
	t.Helper()
	s, rec := resumeTestServer(t, nowPlaying)
	timing := *s.resumeTiming
	timing.netWaitCap = waitCap
	timing.netWaitStep = 20 * time.Millisecond
	s.resumeTiming = &timing
	s.resumeNetProbeFn = fn.probe
	logs := &syncBuf{}
	s.logger = slog.New(slog.NewTextHandler(logs, nil))
	return s, rec, logs
}

// Field case (ST10 + ST30, agent v1.16.0, 2026-12-12): after a power cut the
// power-on resume pushed the last station about 4 s after boot, with no Wi-Fi
// carrier and no DNS, and the speaker answered with a decoder error. The push
// must wait until the network is up, and say once that it is waiting.
func TestTheWakeResumeWaitsForTheNetworkAfterAPowerCut(t *testing.T) {
	t.Parallel()
	fn := newFakeNet(false)
	s, rec, logs := netWaitServer(t, `<nowPlaying source="INVALID_SOURCE"/>`, fn, 30*time.Second)

	s.ResumeLastPlay()
	fn.awaitProbe(t, 10*time.Second)
	if waitForSOAP(rec, 500*time.Millisecond) {
		t.Fatalf("pushed while the network was down: %v\n%s", rec.list(), logs.String())
	}
	fn.comeUp()
	if !waitForSOAP(rec, 10*time.Second) {
		t.Fatalf("the resume never pushed once the network was up:\n%s", logs.String())
	}
	if first := rec.firstAt(); first.Before(fn.cameUp()) {
		t.Fatalf("pushed at %s, before the network came up at %s", first.Format("15:04:05.000"), fn.cameUp().Format("15:04:05.000"))
	}
	out := logs.String()
	if n := strings.Count(out, "the network is not up yet, waiting for it before resuming"); n != 1 {
		t.Errorf("want exactly one waiting line, got %d:\n%s", n, out)
	}
	if !strings.Contains(out, "the network is up, resuming") {
		t.Errorf("no line saying the wait ended:\n%s", out)
	}
}

// A speaker whose network is already up resumes without waiting or logging.
func TestTheWakeResumeDoesNotWaitOnAWorkingNetwork(t *testing.T) {
	t.Parallel()
	fn := newFakeNet(true)
	s, rec, logs := netWaitServer(t, `<nowPlaying source="INVALID_SOURCE"/>`, fn, 10*time.Second)
	s.ResumeLastPlay()
	if !waitForSOAP(rec, 6*time.Second) {
		t.Fatalf("no push on a working network:\n%s", logs.String())
	}
	if strings.Contains(logs.String(), "waiting for it") {
		t.Errorf("waited on a working network:\n%s", logs.String())
	}
}

// The listener switching the speaker off while the resume waits wins.
func TestTheWakeResumeStandsDownWhenStoppedDuringTheNetworkWait(t *testing.T) {
	t.Parallel()
	fn := newFakeNet(false)
	s, rec, logs := netWaitServer(t, `<nowPlaying source="INVALID_SOURCE"/>`, fn, 30*time.Second)
	s.ResumeLastPlay()
	fn.awaitProbe(t, 10*time.Second)
	time.Sleep(50 * time.Millisecond)
	s.NoteUserStop()
	fn.comeUp()
	if waitForSOAP(rec, 2*time.Second) {
		t.Fatalf("resumed a speaker the listener stopped during the wait: %v\n%s", rec.list(), logs.String())
	}
	if !strings.Contains(logs.String(), "stopped while the resume waited for the network") {
		t.Errorf("no stand-down line:\n%s", logs.String())
	}
}

// A network that never comes up costs the wait, never the resume: after the
// cap STR pushes as it always did and says so.
func TestTheWakeResumeGoesAheadAfterTheCap(t *testing.T) {
	t.Parallel()
	fn := newFakeNet(false)
	s, rec, logs := netWaitServer(t, `<nowPlaying source="INVALID_SOURCE"/>`, fn, 300*time.Millisecond)
	s.ResumeLastPlay()
	if !waitForSOAP(rec, 15*time.Second) {
		t.Fatalf("the resume gave up instead of going ahead after the cap:\n%s", logs.String())
	}
	if !strings.Contains(logs.String(), "the network is still not ready, resuming anyway") {
		t.Errorf("no line for the expired wait:\n%s", logs.String())
	}
}

// The reconnect recovery is the path a rebooted speaker takes when its wake
// frame beat the agent's first gabbo connect: same wait.
func TestTheReconnectRecoveryWaitsForTheNetwork(t *testing.T) {
	t.Parallel()
	fn := newFakeNet(false)
	s, rec, logs := netWaitServer(t, `<nowPlaying source="INVALID_SOURCE"/>`, fn, 30*time.Second)
	s.RecoverAfterReconnect()
	fn.awaitProbe(t, 15*time.Second)
	if waitForSOAP(rec, 500*time.Millisecond) {
		t.Fatalf("pushed while the network was down: %v", rec.list())
	}
	fn.comeUp()
	if !waitForSOAP(rec, 10*time.Second) {
		t.Fatalf("the reconnect recovery never pushed:\n%s", logs.String())
	}
	if first := rec.firstAt(); first.Before(fn.cameUp()) {
		t.Fatalf("pushed before the network came up")
	}
	if !strings.Contains(logs.String(), "reconnect recovery: the network is not up yet") {
		t.Errorf("no waiting line:\n%s", logs.String())
	}
}

// The DNS half of the check needs the station's own host, behind each of the
// shapes a resume target takes.
func TestResumeStreamHostNamesTheStationHost(t *testing.T) {
	t.Parallel()
	store, err := presets.Load(filepath.Join(t.TempDir(), "presets.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetSlot(presets.Preset{Slot: 3, Name: "R", StreamURL: "http://stream.example.net:8000/live", Type: "radio"}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetSlot(presets.Preset{Slot: 4, Name: "IP", StreamURL: "http://192.0.2.9/live", Type: "radio"}); err != nil {
		t.Fatal(err)
	}
	s := &Server{presets: store, boxHost: "192.0.2.1"}
	raw := "http://127.0.0.1:8888/stream/raw?u=" + base64.RawURLEncoding.EncodeToString([]byte("https://radio.example.org/a.mp3"))
	cases := []struct{ url, want string }{
		{"http://127.0.0.1:8888/stream/3", "stream.example.net"},
		{"http://192.0.2.1:17008/stream/3", "stream.example.net"},
		{"http://127.0.0.1:8888/stream/4", ""},
		{"http://127.0.0.1:8888/stream/5", ""},
		{raw, "radio.example.org"},
		{"http://media.example.com/a.mp3", "media.example.com"},
		{"http://192.0.2.28:9000/disk/t.flac", ""},
		{"http://127.0.0.1:8888/spotify/stream.ogg", ""},
		{"::not a url", ""},
	}
	for _, c := range cases {
		if got := s.resumeStreamHost(c.url); got != c.want {
			t.Errorf("resumeStreamHost(%q) = %q, want %q", c.url, got, c.want)
		}
	}
}
