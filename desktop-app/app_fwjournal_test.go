package main

// Firmware flashes in the OTA journal (app_fwjournal.go). The field bundle of
// 2026-12-12 (an ST10 taken 9.0.41 -> 14.0.33 -> 15.0.20 -> 27.0.6 over the
// network) had the whole ladder run in app.log and nothing in ota-history.log.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"streborn-app/bosefw"
)

// journalRecorder swaps the journal for a list of lines; the clock moves one
// minute per read, so a flash has a duration to report.
type journalRecorder struct {
	mu    sync.Mutex
	lines []string
}

func (r *journalRecorder) all() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.lines...)
}

func recordJournal(t *testing.T) *journalRecorder {
	t.Helper()
	rec := &journalRecorder{}
	savedJ, savedNow := fwJournal, fwNow
	fwJournal = func(_ *App, host, event string) {
		rec.mu.Lock()
		rec.lines = append(rec.lines, "host="+host+" "+event)
		rec.mu.Unlock()
	}
	clock := time.Date(2026, 12, 12, 14, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	fwNow = func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		clock = clock.Add(time.Minute)
		return clock
	}
	t.Cleanup(func() { fwJournal, fwNow = savedJ, savedNow })
	return rec
}

func TestFwFlashOutcome(t *testing.T) {
	cases := []struct {
		name   string
		res    FirmwareFlashResult
		target string
		err    error
		want   string
	}{
		{"reached the step", FirmwareFlashResult{Before: "9.0.41", After: "14.0.33"}, "14.00.33", nil, "ok"},
		{"went past it", FirmwareFlashResult{Before: "15.0.20", After: "27.0.6"}, "16.00.09", nil, "ok"},
		{"back on the old version", FirmwareFlashResult{Before: "14.0.33", After: "14.0.33"}, "15.00.20", nil, "same-version"},
		{"back on another version", FirmwareFlashResult{Before: "9.0.41", After: "12.0.1"}, "14.00.33", nil, "back-on-12.0.1"},
		{"no version read back", FirmwareFlashResult{Before: "9.0.41"}, "14.00.33", nil, "no-version"},
		{"a coded error", FirmwareFlashResult{}, "14.00.33", fwErrf(fwErrNoPage, "no page"), "failed:noPage"},
		{"busy", FirmwareFlashResult{}, "14.00.33", errors.New(errBoxBusyToken + " an install runs"), "failed:busy"},
		{"anything else", FirmwareFlashResult{}, "14.00.33", errors.New("boom"), "failed"},
	}
	for _, c := range cases {
		if got := fwFlashOutcome(c.res, c.target, c.err); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// A ladder step over the network ends in one journal line with the step, the
// versions, the route, the bytes, the duration and the outcome.
func TestFlashStepIsJournaled(t *testing.T) {
	rec := recordJournal(t)
	inner := fakeStu(120_000)
	z := fakeZip(t, map[string][]byte{"Update.stu": inner}, "Update.stu")
	step, _, _ := ladderEnv(t, z, inner)
	var uploaded atomic.Bool
	stepUpdatePage(t, http.StatusOK, &uploaded)
	a := restartingSpeaker(t, &uploaded, "SoundTouch 10", "sm2", "9.0.41.1 epdbuild", "14.0.33.34225.2189603 epdbuild")

	tr := newFwTrace("network")
	res, err := a.runFlashStepTraced(context.Background(), "192.0.2.10", step, FirmwareFlashResult{Before: "9.0.41"}, tr)
	if err != nil {
		t.Fatal(err)
	}
	a.journalFirmware("192.0.2.10", "firmware-step", step.ID, "14.00.33", res, tr, err)
	lines := rec.all()
	if len(lines) != 1 {
		t.Fatalf("want one journal line, got %q", lines)
	}
	line := lines[0]
	for _, want := range []string{
		"host=192.0.2.10 firmware-step", "step=" + step.ID, "version=14.00.33", "route=network", "via=page",
		"before=9.0.41", "after=14.0.33", "file=Update.stu", fmt.Sprintf("bytes=%d", len(inner)), "outcome=ok",
	} {
		if !strings.Contains(line, want) {
			t.Errorf("the line lacks %q: %s", want, line)
		}
	}
	// Every byte went to the page, the form's framing on top.
	var sent int64
	if _, err := fmt.Sscanf(line[strings.Index(line, "sent="):], "sent=%d", &sent); err != nil || sent < int64(len(inner)) {
		t.Errorf("sent %d of %d bytes: %s", sent, len(inner), line)
	}
	if strings.Contains(line, "duration=0s") || strings.Contains(line, "err=") {
		t.Errorf("a finished step has a duration and no error: %s", line)
	}
}

// A step the update page does not take is journaled with the phase it stopped
// in and the coded error, the case support needs most.
func TestFlashStepRefusalIsJournaled(t *testing.T) {
	rec := recordJournal(t)
	inner := fakeStu(60_000)
	z := fakeZip(t, map[string][]byte{"Update.stu": inner}, "Update.stu")
	step, _, _ := ladderEnv(t, z, inner)
	stepUpdatePage(t, http.StatusBadRequest, nil)
	var uploaded atomic.Bool
	a := restartingSpeaker(t, &uploaded, "SoundTouch 10", "sm2", "9.0.41.1 epdbuild", "")
	tr := newFwTrace("network")
	res, err := a.runFlashStepTraced(context.Background(), "192.0.2.10", step, FirmwareFlashResult{Before: "9.0.41"}, tr)
	if err == nil {
		t.Fatal("the page refused the file")
	}
	a.journalFirmware("192.0.2.10", "firmware-step", step.ID, step.Version, res, tr, err)
	line := strings.Join(rec.all(), "\n")
	for _, want := range []string{"outcome=failed:refused", "phase=upload", "before=9.0.41", "after=-", `err="FW_ERR:refused:`} {
		if !strings.Contains(line, want) {
			t.Errorf("the line lacks %q: %s", want, line)
		}
	}
}

// The public binding journals too, also a step that never started.
func TestFlashFirmwareStepBindingJournals(t *testing.T) {
	rec := recordJournal(t)
	saved := fwStepRead
	t.Cleanup(func() { fwStepRead = saved })
	fwStepRead = func(*App, string) (FirmwareInfo, error) { return FirmwareInfo{}, errors.New("no route") }
	if _, err := (&App{}).FlashFirmwareStep("192.0.2.10", "st10-sm2-14.00.33"); err == nil {
		t.Fatal("an unreachable speaker is an error")
	}
	lines := rec.all()
	if len(lines) != 1 || !strings.Contains(lines[0], "host=192.0.2.10 firmware-step step=st10-sm2-14.00.33 version=14.00.33 route=network") ||
		!strings.Contains(lines[0], "outcome=failed:unreachable") || !strings.Contains(lines[0], "phase=check") {
		t.Fatalf("journal %q", lines)
	}
}

// Bose's one-click update journals under its own kind.
func TestFlashBoseFirmwareJournals(t *testing.T) {
	rec := recordJournal(t)
	a := &App{httpClient: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("dial tcp: connection refused")
	})}}
	if _, err := a.FlashBoseFirmware("192.0.2.11", false); err == nil {
		t.Fatal("an unreachable speaker is an error")
	}
	lines := rec.all()
	if len(lines) != 1 || !strings.HasPrefix(lines[0], "host=192.0.2.11 firmware-bose step=bose-"+latestBoseFirmware) ||
		!strings.Contains(lines[0], "outcome=failed:unreachable") {
		t.Fatalf("journal %q", lines)
	}
}

// A step written to a USB stick has no speaker yet: it goes under "-", with
// the outcome, and a failure keeps its detail.
func TestFwStickJournalLine(t *testing.T) {
	recordJournal(t)
	step, ok := bosefw.StepByID("st10-sm2-15.00.20")
	if !ok {
		t.Fatal("no such step")
	}
	start := fwNow()
	ok1 := fwStickJournalLine(step, false, FirmwareStickResult{OK: true, Ejected: true}, start)
	if !strings.Contains(ok1, "step=st10-sm2-15.00.20 version=15.00.20 route=stick fromFile=false bytes=91956244 duration=1m0s outcome=stick-ready") {
		t.Errorf("stick ready: %s", ok1)
	}
	bad := fwStickJournalLine(step, true, FirmwareStickResult{Code: "stick", Detail: "not-fat32"}, start)
	if !strings.Contains(bad, "outcome=failed:stick") || !strings.Contains(bad, `detail="not-fat32"`) || !strings.Contains(bad, "fromFile=true") {
		t.Errorf("stick failed: %s", bad)
	}
}

// The real journal: the line lands in ota-history.log under the speaker's
// address, where the diagnostic bundle and the failure report read it.
func TestFirmwareLineLandsInTheJournalFile(t *testing.T) {
	path := useTempJournal(t)
	a := fastTestApp()
	a.journalFirmware("192.0.2.12", "firmware-step", "st10-sm2-27.0.6", "27.0.6",
		FirmwareFlashResult{Before: "15.0.20", After: "27.0.6", Via: "page"}, newFwTrace("network"), nil)
	got := readJournal(t, path)
	if !strings.Contains(got, "host=192.0.2.12 firmware-step step=st10-sm2-27.0.6 version=27.0.6 route=network via=page before=15.0.20 after=27.0.6") ||
		!strings.Contains(got, "outcome=ok") {
		t.Fatalf("journal file: %s", got)
	}
	if tail := a.otaHistoryTail("192.0.2.12", 5); !strings.Contains(tail, "firmware-step") {
		t.Errorf("the failure report's history misses the step: %q", tail)
	}
}
