package main

// Firmware flashes in the OTA journal (ota-history.log).
//
// A firmware ladder run used to leave its trace only in the rolling app log:
// a field bundle of 2026-12-12 (a SoundTouch 10 taken from 9.0.41 to 27.0.6
// in three network steps) showed the whole run in app.log and nothing in
// ota-history.log, the file that survives an app restart and is always in the
// diagnostic bundle. Every flash the app starts on a speaker, a ladder step
// over the network (FlashFirmwareStep), Bose's last file by the one-click
// update (FlashBoseFirmware) and a ladder step written to a USB stick
// (PrepareFirmwareStick), now ends in one journal line: the step, the version
// before and after, the route, the bytes, how long it took and the outcome.

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"streborn-app/bosefw"
)

// fwJournal writes one journal line for host; a var so tests can record what
// a flash journals without a journal file.
var fwJournal = func(a *App, host, event string) { a.recordOTA(host, event) }

// fwNow is the clock of a flash's duration; a var for tests.
var fwNow = time.Now

// fwTrace collects what the journal says about one flash while it runs. A nil
// trace takes every call and records nothing.
type fwTrace struct {
	mu    sync.Mutex
	start time.Time
	route string // "network" or "stick"
	phase string // the last phase reached (fwPhase*, or "check" before any)
	file  string // the file's name as it goes to the speaker or the stick
	size  int64  // the file's size in bytes
	// sent is the bytes the update page has taken so far: the request body,
	// so the form's few hundred bytes of framing count too.
	sent int64
}

func newFwTrace(route string) *fwTrace {
	return &fwTrace{start: fwNow(), route: route, phase: "check"}
}

func (tr *fwTrace) setPhase(phase string) {
	if tr == nil {
		return
	}
	tr.mu.Lock()
	tr.phase = phase
	tr.mu.Unlock()
}

func (tr *fwTrace) setFile(name string, size int64) {
	if tr == nil {
		return
	}
	tr.mu.Lock()
	tr.file, tr.size = name, size
	tr.mu.Unlock()
}

// countSent records a byte count of the upload; the largest one wins.
func (tr *fwTrace) countSent(n int64) {
	if tr == nil {
		return
	}
	tr.mu.Lock()
	if n > tr.sent {
		tr.sent = n
	}
	tr.mu.Unlock()
}

// observe wraps an upload progress callback so the trace counts the bytes too.
func (tr *fwTrace) observe(next func(int64)) func(int64) {
	return func(n int64) {
		tr.countSent(n)
		if next != nil {
			next(n)
		}
	}
}

// fwFlashOutcome is the journal's word for how a flash ended.
//   - "ok": the speaker came back on the step's version (or newer)
//   - "same-version": it came back, but still on the version from before
//   - "back-on-<version>": it came back on another version than the step's
//   - "failed:<code>": a coded flash error (fwErrToken), "failed" otherwise
func fwFlashOutcome(res FirmwareFlashResult, target string, err error) string {
	if err != nil {
		var fe *fwError
		if errors.As(err, &fe) {
			return "failed:" + fe.code
		}
		if strings.HasPrefix(err.Error(), errBoxBusyToken) {
			return "failed:busy"
		}
		return "failed"
	}
	switch {
	case res.After == "":
		return "no-version"
	case target != "" && bosefw.CompareVersions(res.After, target) >= 0:
		return "ok"
	case res.Before != "" && bosefw.CompareVersions(res.After, res.Before) == 0:
		return "same-version"
	case target == "":
		return "ok"
	default:
		return "back-on-" + res.After
	}
}

// fwJournalLine is the journal entry of one flash. kind names what ran
// ("firmware-step" or "firmware-bose"); id is the ladder step or Bose's file.
func fwJournalLine(kind, id, target string, res FirmwareFlashResult, tr *fwTrace, err error) string {
	var b strings.Builder
	b.WriteString(kind)
	fmt.Fprintf(&b, " step=%s", orDash(id))
	if target != "" {
		fmt.Fprintf(&b, " version=%s", target)
	}
	route, phase, file := "network", "", ""
	var size, sent int64
	dur := time.Duration(0)
	if tr != nil {
		tr.mu.Lock()
		route, phase, file, size, sent = tr.route, tr.phase, tr.file, tr.size, tr.sent
		dur = fwNow().Sub(tr.start).Round(time.Second)
		tr.mu.Unlock()
	}
	fmt.Fprintf(&b, " route=%s", orDash(route))
	if res.Via != "" {
		fmt.Fprintf(&b, " via=%s", res.Via)
	}
	fmt.Fprintf(&b, " before=%s after=%s", orDash(res.Before), orDash(res.After))
	if file != "" {
		fmt.Fprintf(&b, " file=%s", file)
	}
	fmt.Fprintf(&b, " bytes=%d sent=%d duration=%s", size, sent, dur)
	outcome := fwFlashOutcome(res, target, err)
	fmt.Fprintf(&b, " outcome=%s", outcome)
	if err != nil {
		fmt.Fprintf(&b, " phase=%s err=%q", orDash(phase), journalErr(err))
	}
	return b.String()
}

// journalErr keeps the journal line short: the first 200 characters of the
// error, on one line.
func journalErr(err error) string {
	s := strings.Join(strings.Fields(err.Error()), " ")
	if len(s) > 200 {
		s = s[:200] + "..."
	}
	return s
}

func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}

// journalFirmware writes the journal line of a finished flash for host. A
// flash refused before it began (no address, another write on the speaker)
// is journaled as well: "I pressed Update and nothing happened" is exactly
// what support looks for.
func (a *App) journalFirmware(host, kind, id, target string, res FirmwareFlashResult, tr *fwTrace, err error) {
	fwJournal(a, orDash(strings.TrimSpace(host)), fwJournalLine(kind, id, target, res, tr, err))
}

// fwStickJournalLine is the journal entry of a ladder step written to a USB
// stick. The stick has no speaker yet, so the line goes under host "-"; the
// version the speaker reports afterwards follows as a "firmware-recheck" line
// under its address (RecheckFirmware).
func fwStickJournalLine(step bosefw.Step, fromFile bool, res FirmwareStickResult, start time.Time) string {
	outcome := "stick-ready"
	if !res.OK {
		outcome = "failed:" + orDash(res.Code)
	}
	line := fmt.Sprintf("firmware-step step=%s version=%s route=stick fromFile=%t bytes=%d duration=%s outcome=%s",
		step.ID, step.Version, fromFile, step.InnerSize, fwNow().Sub(start).Round(time.Second), outcome)
	if !res.OK && res.Detail != "" {
		line += fmt.Sprintf(" detail=%q", journalErr(errors.New(res.Detail)))
	}
	return line
}
