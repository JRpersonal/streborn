package main

import (
	"bytes"
	"errors"
	"log/slog"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/boxlog"
	"github.com/JRpersonal/streborn/internal/presets"
	"github.com/JRpersonal/streborn/internal/webui"
)

// reonboardRig fakes STR's own account POST stamp and the clock the window is
// measured on. sleep advances that clock, so a wait can be measured.
type reonboardRig struct {
	now        time.Time
	sent, done time.Time
	slept      time.Duration
	reads      int
	reread     []boxPresetEntry
}

func newReonboardRig(t *testing.T) *reonboardRig {
	t.Helper()
	g := &reonboardRig{now: time.Date(2026, 12, 12, 5, 59, 51, 0, time.UTC)}
	origPost, origNow, origFetch, origSetup := lastAccountPostFn, reonboardNow, fetchBoxPresetsFullFn, boxSetupReadFn
	t.Cleanup(func() {
		lastAccountPostFn, reonboardNow, fetchBoxPresetsFullFn, boxSetupReadFn = origPost, origNow, origFetch, origSetup
	})
	lastAccountPostFn = func() (time.Time, time.Time) { return g.sent, g.done }
	reonboardNow = func() time.Time { return g.now }
	fetchBoxPresetsFullFn = func(string) ([]boxPresetEntry, error) {
		g.reads++
		return g.reread, nil
	}
	boxSetupReadFn = func(string) (string, bool) { return "SETUP_INACTIVE", false }
	return g
}

// assertedAgo puts STR's account POST at sent ago, answered after took.
func (g *reonboardRig) assertedAgo(sent, took time.Duration) {
	g.sent = g.now.Add(-sent)
	g.done = g.sent.Add(took)
}

func (g *reonboardRig) reconciler(t *testing.T, log *bytes.Buffer) *reconciler {
	t.Helper()
	r := newTestReconciler(t)
	r.logger = slog.New(slog.NewTextHandler(log, nil))
	r.sleep = func(d time.Duration) {
		g.slept += d
		g.now = g.now.Add(d)
	}
	return r
}

func sixKeys() []boxPresetEntry {
	out := make([]boxPresetEntry, 0, 6)
	for s := 1; s <= 6; s++ {
		out = append(out, boxPresetEntry{Slot: s, Location: proxyStreamURL(s)})
	}
	return out
}

func TestReonboardWindowLeft(t *testing.T) {
	t0 := time.Date(2026, 12, 12, 5, 59, 45, 0, time.UTC)
	done := t0.Add(2 * time.Second)
	for _, tc := range []struct {
		name       string
		sent, done time.Time
		now        time.Time
		want       time.Duration
	}{
		{"no POST in this process", time.Time{}, time.Time{}, t0, 0},
		{"a read before the POST", t0, done, t0.Add(-time.Second), 0},
		{"POST in flight", t0, time.Time{}, t0.Add(10 * time.Second), accountReonboardSettle},
		{"POST in flight past the cap is stale", t0, time.Time{}, t0.Add(accountPostInFlightCap + time.Second), 0},
		{"an older answer while a new POST is in flight", t0, t0.Add(-time.Minute), t0.Add(time.Second), accountReonboardSettle},
		// The field case: answered at +2 s, the reconcile read 4 s later.
		{"four seconds after the answer", t0, done, done.Add(4 * time.Second), accountReonboardSettle - 4*time.Second},
		{"the window has passed", t0, done, done.Add(accountReonboardSettle), 0},
	} {
		if got := reonboardWindowLeft(tc.sent, tc.done, tc.now); got != tc.want {
			t.Errorf("%s: left = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestEmptyListAfterOwnReassertIsReadAgain replays the boot of #2479: STR
// re-asserts the account, the POST comes back two seconds later, and the
// reconcile's first pass reads the speaker's preset list four seconds after
// that. The empty list must not count: the pass waits the window out, reads
// once more, and goes on with what that read says.
func TestEmptyListAfterOwnReassertIsReadAgain(t *testing.T) {
	g := newReonboardRig(t)
	g.assertedAgo(6*time.Second, 2*time.Second)
	g.reread = sixKeys()
	var log bytes.Buffer
	r := g.reconciler(t, &log)

	out, hold, settled, err := r.presetListEvidence(nil, "SETUP_INACTIVE")
	if err != nil || hold {
		t.Fatalf("err=%v hold=%v, want neither", err, hold)
	}
	if !settled || !reflect.DeepEqual(out, sixKeys()) {
		t.Fatalf("settled=%v out=%v, want the re-read's six keys", settled, out)
	}
	if g.reads != 1 {
		t.Errorf("list read %d times after the window, want exactly once", g.reads)
	}
	if want := accountReonboardSettle - 4*time.Second; g.slept != want {
		t.Errorf("waited %v, want the rest of the window (%v)", g.slept, want)
	}
	for _, want := range []string{"not counted as a loss", "sinceAssert=6s", "read the speaker's preset list again", "listed=6"} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("log lacks %q:\n%s", want, log.String())
		}
	}
}

// TestEmptyListAfterTheWindowStillCounts: a list that is still empty after the
// window is the real thing, and so is one read when STR sent no account POST
// at all. Neither waits, and the second is not even read again.
func TestEmptyListAfterTheWindowStillCounts(t *testing.T) {
	g := newReonboardRig(t)
	g.assertedAgo(6*time.Second, 2*time.Second)
	var log bytes.Buffer
	r := g.reconciler(t, &log)
	out, hold, settled, err := r.presetListEvidence(nil, "SETUP_INACTIVE")
	if err != nil || hold || !settled || len(out) != 0 {
		t.Fatalf("still empty after the window: out=%v hold=%v settled=%v err=%v, want an empty settled list", out, hold, settled, err)
	}

	g = newReonboardRig(t)
	log.Reset()
	r = g.reconciler(t, &log)
	out, hold, settled, err = r.presetListEvidence(nil, "SETUP_INACTIVE")
	if err != nil || hold || settled || len(out) != 0 || g.reads != 0 || g.slept != 0 {
		t.Fatalf("no POST: out=%v hold=%v settled=%v err=%v reads=%d slept=%v, want the empty list at once", out, hold, settled, err, g.reads, g.slept)
	}
	if log.Len() != 0 {
		t.Errorf("an ordinary empty list must leave the logging to the pass:\n%s", log.String())
	}
}

// TestNonEmptyListIsTakenAsIs: a list with keys on it is evidence whatever the
// window says, and costs no second read.
func TestNonEmptyListIsTakenAsIs(t *testing.T) {
	g := newReonboardRig(t)
	g.assertedAgo(3*time.Second, time.Second)
	var log bytes.Buffer
	r := g.reconciler(t, &log)
	in := sixKeys()[:2]
	out, hold, settled, err := r.presetListEvidence(in, "SETUP_INACTIVE")
	if err != nil || hold || settled || !reflect.DeepEqual(out, in) || g.reads != 0 || g.slept != 0 {
		t.Fatalf("out=%v hold=%v settled=%v err=%v reads=%d slept=%v", out, hold, settled, err, g.reads, g.slept)
	}
}

// TestEmptyListReReadErrorIsReported: the read after the window can fail like
// any other; the pass must see the error, not an empty list.
func TestEmptyListReReadErrorIsReported(t *testing.T) {
	g := newReonboardRig(t)
	g.assertedAgo(3*time.Second, time.Second)
	fetchBoxPresetsFullFn = func(string) ([]boxPresetEntry, error) { return nil, errors.New("timeout") }
	var log bytes.Buffer
	r := g.reconciler(t, &log)
	if _, _, _, err := r.presetListEvidence(nil, "SETUP_INACTIVE"); err == nil {
		t.Fatal("a failed re-read must be reported")
	}
}

// TestEmptyListWhileTheSpeakerIsInSetupHolds: a speaker whose /setup reports a
// setup in progress lists nothing that counts; the pass stands down until it
// leaves setup, bounded by the setup ceiling. A normal answer, or none, holds
// nothing.
func TestEmptyListWhileTheSpeakerIsInSetupHolds(t *testing.T) {
	g := newReonboardRig(t)
	var log bytes.Buffer
	r := g.reconciler(t, &log)
	for _, st := range []string{"SETUP_INACTIVE", ""} {
		if _, hold, _, _ := r.presetListEvidence(nil, st); hold {
			t.Errorf("state %q held the pass", st)
		}
	}
	if _, hold, _, _ := r.presetListEvidence(nil, "SETUP_WIFI"); !hold {
		t.Fatal("an empty list in setup must hold the pass")
	}
	g.now = g.now.Add(forcedSetupHoldCeiling - time.Second)
	if _, hold, _, _ := r.presetListEvidence(nil, "SETUP_WIFI"); !hold {
		t.Fatal("still inside the setup ceiling, the pass must hold")
	}
	if n := strings.Count(log.String(), "reports a setup in progress"); n != 1 {
		t.Errorf("the setup hold logged %d times, want once per stretch:\n%s", n, log.String())
	}
	g.now = g.now.Add(2 * time.Second)
	if _, hold, _, _ := r.presetListEvidence(nil, "SETUP_WIFI"); hold {
		t.Fatal("past the setup ceiling the empty list must count")
	}
	// A list with keys on it is never held, setup or not.
	if _, hold, _, _ := r.presetListEvidence(sixKeys(), "SETUP_WIFI"); hold {
		t.Fatal("a list with keys must not be held")
	}
}

// TestKeysMissingInsideReonboardingIsUnreadable: at a hold ceiling, an empty
// list inside the window would run the forced pass into the music for keys
// the speaker is about to list again. It reads as unreadable instead, which
// makes the pass wait (ceilingRunsPass).
func TestKeysMissingInsideReonboardingIsUnreadable(t *testing.T) {
	g := newReonboardRig(t)
	g.assertedAgo(3*time.Second, time.Second)
	r := newReconciler(presets.New(), "192.0.2.1", slog.Default(), nil)
	if _, err := r.keysMissingOnBox(); !errors.Is(err, errReonboarding) {
		t.Fatalf("err = %v, want errReonboarding", err)
	}
	run, _, _ := ceilingRunsPass(false, r.keysMissingOnBox)
	if run {
		t.Fatal("the ceiling ran the pass on a list read inside the re-onboarding")
	}

	g.sent, g.done = time.Time{}, time.Time{}
	missing, err := r.keysMissingOnBox()
	if err != nil || len(missing) != 0 {
		t.Fatalf("outside the window with an empty store: missing=%v err=%v", missing, err)
	}
}

// TestDeadKeyInsideReonboardingIsNoEvidence: a press while the speaker
// re-reads its account finds an empty list. That is not a dead key.
func TestDeadKeyInsideReonboardingIsNoEvidence(t *testing.T) {
	g := newReonboardRig(t)
	origSrc := boxNowPlayingSourceFn
	t.Cleanup(func() { boxNowPlayingSourceFn = origSrc })
	boxNowPlayingSourceFn = func(string) string { return "STANDBY" }
	store := presets.New()
	_ = store.SetSlot(presets.Preset{Slot: 1, Name: "WDR2", StreamURL: "http://radio.example/one", Type: "radio"})

	g.assertedAgo(3*time.Second, time.Second)
	v := deadKeyOnBox(store, "192.0.2.1", 1)
	if v.Dead || !v.Reonboarding {
		t.Fatalf("inside the window: %+v, want Reonboarding and not Dead", v)
	}

	g.sent, g.done = time.Time{}, time.Time{}
	v = deadKeyOnBox(store, "192.0.2.1", 1)
	if !v.Dead || v.Reonboarding {
		t.Fatalf("outside the window an empty list is a dead key: %+v", v)
	}
}

// TestDeadKeyPressInsideReonboardingIsNoHold: the analytics-line press reads
// as a hold when the dead-key check says "not dead". Inside the window that
// would save what plays over a key that is fine, so the press is answered as
// decided and nothing is played or saved.
func TestDeadKeyPressInsideReonboardingIsNoHold(t *testing.T) {
	r := newDeadRig(t, "UPNP")
	r.hs.deadKey = func(int) deadKeyVerdict {
		return deadKeyVerdict{Reonboarding: true, Why: "re-onboarding"}
	}
	r.result = webui.HoldSaved{Kind: "spotify", Name: "Mix"}
	r.press("PRESET_1", boxlog.ProducerConsole, boxlog.OriginStats, 0)
	r.fireAfter(holdConfirmAfter)
	if got := r.savedSlots(); len(got) != 0 {
		t.Fatalf("a press inside the re-onboarding was saved onto: %v\n%s", got, r.log.String())
	}
	if got := r.playedSlots(); len(got) != 0 {
		t.Fatalf("a press inside the re-onboarding was played: %v", got)
	}
	if !strings.Contains(r.log.String(), "neither as a dead key nor as a hold") {
		t.Fatalf("missing the line that says why:\n%s", r.log.String())
	}
}

// TestInitialSyncWaitsForTheReonboardingPass: the initial sync must not write
// every slot while the reconcile waits out the window to write them itself.
func TestInitialSyncWaitsForTheReonboardingPass(t *testing.T) {
	g := newReonboardRig(t)
	g.assertedAgo(3*time.Second, time.Second)
	var log bytes.Buffer
	r := g.reconciler(t, &log)
	r.reonboardHold.Store(true)
	sleeps := 0
	r.sleep = func(d time.Duration) {
		sleeps++
		g.now = g.now.Add(d)
		if sleeps == 20 {
			// The reconcile's pass is done (and has stamped its full write).
			r.reonboardHold.Store(false)
		}
	}
	r.waitOutReonboardingPass()
	if sleeps != 20 {
		t.Fatalf("slept %d times, want to wait exactly until the held pass ended (20)", sleeps)
	}

	// Window over, no pass held: no wait at all.
	sleeps = 0
	r.waitOutReonboardingPass()
	if sleeps != 0 {
		t.Fatalf("waited %d times with nothing to wait for", sleeps)
	}
}

func TestSetupStateAttr(t *testing.T) {
	for body, want := range map[string]string{
		`<?xml version="1.0" encoding="UTF-8" ?><setupStateResponse state="SETUP_INACTIVE" systemstate="SETUP_LANG_SET" />`: "SETUP_INACTIVE",
		`<setupStateResponse systemstate="SETUP_LANG_NOT_SET" state="SETUP_AP_OOB" />`:                                      "SETUP_AP_OOB",
		`<setupStateResponse systemstate="SETUP_LANG_SET" />`:                                                               "",
		``: "",
	} {
		if got := setupStateAttr(body); got != want {
			t.Errorf("setupStateAttr(%q) = %q, want %q", body, got, want)
		}
	}
}
