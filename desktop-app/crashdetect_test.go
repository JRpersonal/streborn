package main

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const crashTrace = "goroutine 42 [running]:\nmain.work()\n\tC:/app/work.go:12 +0x1d\ncreated by main.main in goroutine 1\n\tC:/app/main.go:9 +0x2a\nexit status 2\n"

func TestCrashInLog(t *testing.T) {
	line := func(sec int, msg string) string {
		return fmt.Sprintf("time=2026-01-02T03:04:%02d.000+01:00 level=INFO msg=%q\n", sec, msg)
	}
	many := strings.Repeat(line(9, "still running"), crashTrailingLines+1)
	for _, tc := range []struct {
		name, log string
		want      bool
	}{
		{"empty", "", false},
		{"just ends", line(1, "started") + line(2, "status"), false},
		{"cut off mid line", line(1, "started") + "time=2026-01-02T03:04:05 lev", false},
		{"panic in a goroutine", line(1, "started") + "panic: boom\n\n" + crashTrace, true},
		{"CRLF", strings.ReplaceAll(line(1, "started")+"panic: boom\n\n"+crashTrace, "\n", "\r\n"), true},
		{"re-panic", line(1, "x") + "panic: boom [recovered]\n\tpanic: boom\n\n" + crashTrace, true},
		{"nil dereference", line(1, "x") + "panic: runtime error: invalid memory address or nil pointer dereference\n[signal SIGSEGV: segmentation violation code=0x2 addr=0x0 pc=0x1]\n\n" + crashTrace, true},
		{"fatal error", line(1, "x") + "fatal error: concurrent map writes\n\ngoroutine 7 gp=0xc000 m=3 mp=0xc001 [running]:\nmain.f()\n", true},
		{"native crash on macOS", line(1, "x") + "SIGSEGV: segmentation violation\nPC=0x18 m=0 sigcode=2\nsignal arrived during cgo execution\n\ngoroutine 1 gp=0x1 m=0 mp=0x2 [syscall]:\nruntime.cgocall()\n", true},
		{"native crash on Windows", line(1, "x") + "Exception 0xc0000005 0x0 0x0 0x7ff\nPC=0x7ff\nsignal arrived during external code execution\n\ngoroutine 1 [syscall, locked to thread]:\nruntime.cgocall()\n", true},
		{"PANIC record", line(1, "x") + "time=2026-01-02T03:04:05+01:00 level=ERROR msg=PANIC where=\"main\" value=boom\n" + crashTrace, true},
		{"a few lines race the crash", line(1, "x") + "panic: boom\n\n" + crashTrace + line(2, "late"), true},

		{"recovered panic logged by a guard", line(1, "x") + "time=2026-01-02T03:04:05+01:00 level=WARN msg=\"CheckAppUpdate recovered from panic\" panic=\"boom\"\n" + line(6, "on"), false},
		{"recovered panic with a quoted stack", line(1, "x") + "time=2026-01-02T03:04:05+01:00 level=ERROR msg=recovered stack=\"panic: boom\\ngoroutine 5 [running]:\\nmain.f()\"\n", false},
		{"recovered panic with a raw stack", line(1, "x") + "recovered: boom\n" + crashTrace, false},
		{"net/http recovers a handler", line(1, "x") + "2026/01/02 03:04:05 http: panic serving 192.0.2.1:5000: boom\n" + crashTrace, false},
		{"marker without a traceback", line(1, "x") + "panic: quoted in some output\n" + line(2, "y"), false},
		{"another launch crashed into a session that went on", line(1, "x") + "panic: boom\n\n" + crashTrace + many, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id, when, got := crashInLog([]byte(tc.log))
			if got != tc.want {
				t.Fatalf("crashed = %v, want %v", got, tc.want)
			}
			if got != (id != "") || got != (when != "") {
				t.Errorf("id = %q, when = %q for crashed = %v", id, when, got)
			}
		})
	}
}

func TestCrashIDsTellCrashesApart(t *testing.T) {
	log := func(at string) []byte {
		return []byte("time=" + at + " level=INFO msg=x\npanic: boom\n\n" + crashTrace)
	}
	a, when, _ := crashInLog(log("2026-01-02T03:04:05Z"))
	again, _, _ := crashInLog(log("2026-01-02T03:04:05Z"))
	b, _, _ := crashInLog(log("2026-01-03T03:04:05Z"))
	if a != again || a == b {
		t.Errorf("ids: %q, %q again, %q for another day", a, again, b)
	}
	if when != "2026-01-02T03:04:05Z" {
		t.Errorf("when = %q", when)
	}
}

func TestReadLogTailIsBounded(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x.log")
	if err := os.WriteFile(p, []byte("0123456789"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := string(readLogTail(p, 4)); got != "6789" {
		t.Errorf("tail = %q", got)
	}
	if got := string(readLogTail(p, 100)); got != "0123456789" {
		t.Errorf("whole = %q", got)
	}
	if got := readLogTail(p+".missing", 4); got != nil {
		t.Errorf("missing file = %q", got)
	}
}

func TestLastCrashIsReportedUntilSeen(t *testing.T) {
	p := withTempLogDir(t)
	withUIPrefsAt(t)
	writeLog(t, p, "time=2026-01-02T03:04:05Z level=INFO msg=x\npanic: boom\n\n"+crashTrace)

	start := func() *App {
		logger, s := newTestSessionLog(t)
		a := &App{logger: logger, logSink: s}
		a.claimSessionLog()
		return a
	}
	a := start()
	got := a.LastCrash()
	if !got.Crashed || got.ID == "" || got.When != "2026-01-02T03:04:05Z" || got.System == "" {
		t.Fatalf("LastCrash = %+v", got)
	}
	// A page reload asks again; an open note must survive that.
	if again := a.LastCrash(); again != got {
		t.Errorf("second read = %+v, want %+v", again, got)
	}
	if err := a.MarkCrashSeen(got.ID); err != nil {
		t.Fatal(err)
	}
	if after := a.LastCrash(); after.Crashed {
		t.Errorf("still reported after it was seen: %+v", after)
	}
	// The session after that ended normally.
	if next := start().LastCrash(); next.Crashed {
		t.Errorf("reported again on the next start: %+v", next)
	}
}

// The child process of the test below: a session like the shipped app's that
// dies in a goroutine nobody guards.
func TestCrashingSessionHelper(t *testing.T) {
	kind := os.Getenv("STR_TEST_CRASH")
	if kind == "" {
		t.Skip("only as a child process")
	}
	logger, s := newFileLogger(slog.LevelInfo)
	if s.claim() == nil {
		t.Fatal("could not open the log")
	}
	logger.Info("session started")
	if kind == "exit" {
		os.Exit(3)
	}
	go func() { panic("boom") }()
	time.Sleep(10 * time.Second)
}

// The runtime's own traceback really reaches str.log, also when the process
// was started with the null device as stderr, which is what the Finder and the
// app's relaunch after an update do.
func TestARealCrashReachesTheLogAndIsDetected(t *testing.T) {
	for _, tc := range []struct {
		kind string
		pipe bool
		want bool
	}{{"panic", false, true}, {"panic", true, true}, {"exit", false, false}} {
		t.Run(fmt.Sprintf("%s pipe=%v", tc.kind, tc.pipe), func(t *testing.T) {
			p := withTempLogDir(t)
			cmd := exec.Command(os.Args[0], "-test.run=^TestCrashingSessionHelper$")
			cmd.Env = append(os.Environ(), "STR_TEST_CRASH="+tc.kind)
			var piped strings.Builder
			if tc.pipe {
				cmd.Stderr = &piped // nil means the null device
			}
			var exit *exec.ExitError
			if err := cmd.Run(); !errors.As(err, &exit) {
				t.Fatalf("the child did not die: %v", err)
			}
			body := readOrEmpty(p)
			if !strings.Contains(body, "session started") {
				t.Fatalf("no session in the log:\n%s", body)
			}
			if _, _, got := crashInLog(readLogTail(p, crashTailBytes)); got != tc.want {
				t.Errorf("crashed = %v, want %v; log:\n%s", got, tc.want, body)
			}
		})
	}
}
