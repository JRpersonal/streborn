package main

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"
)

// pairedAskRig is a reconciler in the state of the 2026-12-12 ST10 field
// check: STR's account POST went out postAgo ago, a full pass wrote every key
// writeAgo ago (0 = never), the box reads src, and the urgent "paired" ask the
// re-assert queued has just been taken off the scheduler by the loop.
func pairedAskRig(t *testing.T, asker string, postAgo, writeAgo time.Duration, src string) (*reconciler, *bytes.Buffer, *int) {
	t.Helper()
	orig := lastAccountPostFn
	t.Cleanup(func() { lastAccountPostFn = orig })
	now := time.Now()
	sent := now.Add(-postAgo)
	lastAccountPostFn = func() (time.Time, time.Time) { return sent, sent.Add(time.Second) }

	var log bytes.Buffer
	r := newTestReconciler(t)
	r.logger = slog.New(slog.NewTextHandler(&log, nil))
	probes := 0
	r.nowPlayingSource = func(string) string { probes++; return src }
	if writeAgo > 0 {
		r.fullPresetWriteAt.Store(now.Add(-writeAgo).Unix())
	}
	r.asks.requestUrgent(nil, asker)
	if !r.asks.ask.CompareAndSwap(true, false) {
		t.Fatalf("the %s ask did not arm", asker)
	}
	return r, &log, &probes
}

// The field case: the reassert-drop pass wrote all six keys back six seconds
// after the POST, and the paired ask queued beside it came up on a box in
// standby. It is already answered: no forced pass, no standby WARN, nothing
// left for the wake, and the budgets stand.
func TestPairedAskRightAfterFullWriteIsSkipped(t *testing.T) {
	r, log, probes := pairedAskRig(t, "paired", 13*time.Second, 6*time.Second, "STANDBY")
	urgentBefore := r.asks.urgentLast.Load()

	if r.consumeAsk() {
		t.Fatal("an already written paired ask must not force a pass")
	}
	out := log.String()
	if strings.Contains(out, "level=WARN") || strings.Contains(out, "re-sync deferred") {
		t.Errorf("a satisfied paired ask must not log the standby deferral:\n%s", out)
	}
	if !strings.Contains(out, "already written back") {
		t.Errorf("the skip should say why, in one line:\n%s", out)
	}
	if *probes != 0 {
		t.Errorf("no standby probe is needed for an ask that has nothing to do, got %d", *probes)
	}
	if r.asks.ask.Load() {
		t.Error("nothing may stay pending for the wake")
	}
	if r.asks.keysDead.Load() || r.forceKeysDead {
		t.Error("the skipped ask's dead-key evidence must go with it")
	}
	if r.asks.urgentLast.Load() != urgentBefore || urgentBefore == 0 {
		t.Error("the urgent budget must stand; the deferral's reset is what lets the ask run again")
	}
}

// The same on an awake box: the forced pass would only write all six again.
func TestPairedAskRightAfterFullWriteIsSkippedAwake(t *testing.T) {
	r, log, _ := pairedAskRig(t, "paired", 13*time.Second, 6*time.Second, "UPNP")
	if r.consumeAsk() {
		t.Fatal("an already written paired ask must not force a pass on an awake box either")
	}
	if !strings.Contains(log.String(), "already written back") {
		t.Errorf("missing the skip line:\n%s", log.String())
	}
}

// The #119 guard stays for every paired ask the write did not answer.
func TestPairedAskNotSatisfiedIsDeferredInStandby(t *testing.T) {
	cases := []struct {
		name              string
		asker             string
		postAgo, writeAgo time.Duration
	}{
		{"no full write at all", "paired", 10 * time.Second, 0},
		{"full write too long ago", "paired", 10 * time.Minute, fullPresetWriteWindow + 5*time.Second},
		{"full write before the POST", "paired", 10 * time.Second, 30 * time.Second},
		{"full write in the POST's own second", "paired", 0, 0},
		{"another asker", "1036", 13 * time.Second, 6 * time.Second},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r, log, _ := pairedAskRig(t, tc.asker, tc.postAgo, tc.writeAgo, "STANDBY")
			if tc.name == "full write in the POST's own second" {
				sent, _ := lastAccountPostFn()
				r.fullPresetWriteAt.Store(sent.Unix())
			}
			if r.consumeAsk() {
				t.Fatal("an ask on a box in standby must not force a pass")
			}
			out := log.String()
			if !strings.Contains(out, "level=WARN") || !strings.Contains(out, "re-sync deferred") {
				t.Errorf("the ask must be deferred for the wake as before:\n%s", out)
			}
			if r.asks.urgentLast.Load() != 0 {
				t.Error("the deferral must reset the urgent budget as before")
			}
		})
	}
}

// A pairing STR did not post itself (no account POST stamp) is never taken as
// answered by an earlier write.
func TestPairedAskWithoutOwnPostIsNotSatisfied(t *testing.T) {
	r, _, _ := pairedAskRig(t, "paired", time.Second, 0, "STANDBY")
	lastAccountPostFn = func() (time.Time, time.Time) { return time.Time{}, time.Time{} }
	r.fullPresetWriteAt.Store(time.Now().Add(-5 * time.Second).Unix())
	if _, ok := r.pairedAskSatisfied(); ok {
		t.Fatal("without STR's own POST the write cannot be placed after the wipe")
	}
}

// The held-retry wait consumes a pending ask through the standby deferral too;
// an answered paired ask is dropped there without the WARN.
func TestHeldRetryWaitSkipsSatisfiedPairedAsk(t *testing.T) {
	r, log, _ := pairedAskRig(t, "paired", 13*time.Second, 6*time.Second, "STANDBY")
	r.asks.ask.Store(true) // still pending when the held retry's wait starts
	r.waitOutRetryHold("STANDBY")
	if strings.Contains(log.String(), "re-sync deferred") {
		t.Errorf("a satisfied paired ask must not log the standby deferral:\n%s", log.String())
	}
	if r.asks.ask.Load() {
		t.Error("nothing may stay pending for the wake")
	}

	r2, log2, _ := pairedAskRig(t, "paired", 10*time.Second, 0, "STANDBY")
	r2.asks.ask.Store(true)
	r2.waitOutRetryHold("STANDBY")
	if !strings.Contains(log2.String(), "re-sync deferred") {
		t.Errorf("an unanswered paired ask is deferred as before:\n%s", log2.String())
	}
}
