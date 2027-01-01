package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// A fall from a quarter of the memory to nothing, read every minute, must
// leave a handful of lines and not one per reading: the log on the speaker is
// a small ring.
func TestMemUseGateIsBounded(t *testing.T) {
	const total = 122484
	var g memUseGate
	t0 := time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC)

	if why := g.due(52000, total, 30, t0); why != "" {
		t.Fatalf("a speaker still starting gave a %q line", why)
	}
	if why := g.due(34000, total, 300, t0.Add(4*time.Minute)); why != "baseline" {
		t.Fatalf("settled speaker: why=%q, want baseline", why)
	}
	if why := g.due(34000, total, 360, t0.Add(5*time.Minute)); why != "" {
		t.Fatalf("a second healthy reading gave a %q line", why)
	}
	lines := 0
	now := t0.Add(6 * time.Minute)
	for avail := int64(24000); avail > 0; avail -= 100 {
		if g.due(avail, total, 600, now) != "" {
			lines++
		}
		now = now.Add(10 * time.Second)
	}
	if lines < 8 || lines > 12 {
		t.Errorf("a fall from 24 MB to nothing wrote %d lines, want 8 to 12", lines)
	}
}

// Staying low says so once an hour, and going up and down around one level
// adds nothing in between.
func TestMemUseGateStaysQuietAtOneLevel(t *testing.T) {
	const total = 122484
	var g memUseGate
	t0 := time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC)
	if why := g.due(19000, total, 600, t0); why != "low-memory" {
		t.Fatalf("first low reading: why=%q", why)
	}
	for m := 1; m < 60; m++ {
		avail := int64(18000)
		if m%2 == 0 {
			avail = 26000
		}
		if why := g.due(avail, total, 600, t0.Add(time.Duration(m)*time.Minute)); why != "" {
			t.Fatalf("minute %d at %d KB wrote a %q line", m, avail, why)
		}
	}
	if why := g.due(19000, total, 4200, t0.Add(time.Hour)); why != "still-low" {
		t.Errorf("after an hour: why=%q, want still-low", why)
	}
	if why := g.due(-1, total, 4200, t0.Add(3*time.Hour)); why != "" {
		t.Errorf("an unreadable meminfo wrote a %q line", why)
	}
}

// A speaker that recovered and falls again has to leave its lines again, also
// when the second fall ends above the first one's lowest reading.
func TestMemUseGateLogsASecondFall(t *testing.T) {
	const total = 122484
	var g memUseGate
	now := time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC)
	fall := func() (lines int) {
		for _, avail := range []int64{34000, 22000, 16000, 12000, 9500, 7500} {
			if g.due(avail, total, 600, now) != "" {
				lines++
			}
			now = now.Add(time.Minute)
		}
		return lines
	}
	if n := fall(); n != 5 { // the baseline and four steps of 2 MB or more
		t.Fatalf("first fall: %d lines, want 5", n)
	}
	now = now.Add(memUseFallGap)
	if n := fall(); n != 4 {
		t.Errorf("second fall: %d lines, want 4", n)
	}
	// Falling and recovering without a pause stays bounded by the gap.
	lines := 0
	for range 60 {
		for _, avail := range []int64{34000, 7500} {
			if g.due(avail, total, 600, now) != "" {
				lines++
			}
			now = now.Add(time.Minute)
		}
	}
	if most := int(2*time.Hour/memUseFallGap) + 1; lines > most {
		t.Errorf("two hours of ups and downs wrote %d lines, want at most %d", lines, most)
	}
}

// 27.2 MB is all the speaker of #3016 had after its first play, so that has
// to count as recovered.
func TestMemUseGateRecoversAtAPlayingSpeakersLevel(t *testing.T) {
	const total = 122484
	var g memUseGate
	now := time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC)
	if why := g.due(9000, total, 600, now); why != "low-memory" {
		t.Fatalf("first fall: why=%q", why)
	}
	for range 57 {
		now = now.Add(time.Minute)
		if why := g.due(27196, total, 600, now); why != "" {
			t.Fatalf("a recovered speaker wrote a %q line", why)
		}
	}
	lines := 0
	for _, avail := range []int64{22000, 16000, 12000, 9500, 7500} {
		now = now.Add(time.Minute)
		if g.due(avail, total, 600, now) == "low-memory" {
			lines++
		}
	}
	if lines != 4 { // the last step is under 2 MB
		t.Errorf("the second fall wrote %d lines, want 4", lines)
	}
}

func TestCollectMemUseReadsNamesAndSizes(t *testing.T) {
	proc := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		p := filepath.Join(proc, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("meminfo", "MemTotal: 122484 kB\nMemFree: 3000 kB\nMemAvailable: 11516 kB\nCached: 20000 kB\nAnonPages: 70000 kB\nShmem: 900 kB\nSUnreclaim: 5000 kB\n")
	write("net/sockstat", "sockets: used 200\nTCP: inuse 30 orphan 0 tw 2 alloc 40 mem 3\nUDP: inuse 9 mem 1\n")
	write("10/status", "Name:\tBoseApp\nVmRSS:\t   30000 kB\nThreads:\t60\n")
	write("10/comm", "BoseApp\n")
	write("10/cmdline", "/opt/BoseApp\x00--secret")
	write("11/status", "Name:\tAPServer\nVmRSS:\t   9000 kB\n")
	write("11/comm", "APServer\n")
	write("12/status", "Name:\tkworker\n")
	write("12/comm", "kworker/0:1\n")

	u := collectMemUse(proc, "low-memory")
	want := []sizedName{{"BoseApp", 30000}, {"APServer", 9000}}
	if !reflect.DeepEqual(u.Procs, want) {
		t.Errorf("processes = %v, want %v", u.Procs, want)
	}
	if u.AvailKB != 11516 || u.AnonKB != 70000 || u.ShmemKB != 900 || u.SlabKB != 5000 {
		t.Errorf("meminfo fields read wrong: %+v", u)
	}
	if want := 4 * int64(os.Getpagesize()) / 1024; u.SocketKB != want {
		t.Errorf("socketKB = %d, want %d", u.SocketKB, want)
	}
	for _, a := range u.logAttrs() {
		if s, ok := a.(string); ok && strings.Contains(s, "secret") {
			t.Errorf("a command line reached the log: %q", s)
		}
	}
	if empty := collectMemUse(filepath.Join(proc, "none"), "x"); empty.AvailKB != -1 || len(empty.Procs) != 0 {
		t.Errorf("without /proc: %+v", empty)
	}
}

func TestBiggestKeepsTheFirstNonEmpty(t *testing.T) {
	in := []sizedName{{"a", 0}, {"b", 5}, {"c", 9}, {"d", 1}}
	if got := sizedNames(biggest(in, 2)); got != "c=9 b=5" {
		t.Errorf("top two = %q", got)
	}
	if got := sizedNames(biggest([]sizedName{{"b", 5}, {"a", 0}}, 9)); got != "b=5" {
		t.Errorf("empty entries kept: %q", got)
	}
}

func TestTmpfsMounts(t *testing.T) {
	got := tmpfsMounts("rootfs / rootfs rw 0 0\ndevtmpfs /dev devtmpfs rw 0 0\nubi1:x /mnt/nv ubifs rw 0 0\ntmpfs /dev/shm tmpfs rw 0 0\n\n")
	if want := []string{"/dev", "/dev/shm"}; !reflect.DeepEqual(got, want) {
		t.Errorf("mounts = %v, want %v", got, want)
	}
}
