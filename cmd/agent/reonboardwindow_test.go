package main

import (
	"bytes"
	"errors"
	"log/slog"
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

// TestEmptyListAfterOwnReassertIsWrittenBackAtOnce replays the field test of
// #2479 (Portable in standby, 2026-12-12): STR re-asserts the account, the
// POST comes back, and the reconcile's first pass reads the speaker's preset
// list 5.9 s after the POST went out. The speaker has dropped its keys and will
// not rebuild them, so the pass goes on with the empty list at once (it writes
// every key back), with no wait, no second read, one INFO line, and no WARN.
func TestEmptyListAfterOwnReassertIsWrittenBackAtOnce(t *testing.T) {
	g := newReonboardRig(t)
	g.assertedAgo(5900*time.Millisecond, 2*time.Second)
	var log bytes.Buffer
	r := g.reconciler(t, &log)

	hold, drop := r.presetListEvidence(nil, "SETUP_INACTIVE", 6)
	if hold || !drop {
		t.Fatalf("hold=%v reassertDrop=%v, want the re-assert drop and no hold", hold, drop)
	}
	if g.reads != 0 || g.slept != 0 {
		t.Errorf("reads=%d slept=%v, want the write-back to start at once", g.reads, g.slept)
	}
	for _, want := range []string{"level=INFO", "the speaker dropped its keys when STR re-asserted its account; writing them back", "sinceAssert=5.9s", "storeCount=6"} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("log lacks %q:\n%s", want, log.String())
		}
	}
	if strings.Contains(log.String(), "level=WARN") || strings.Contains(log.String(), "EMPTY") {
		t.Errorf("the expected drop after STR's own re-assert must not log the loss WARN:\n%s", log.String())
	}
	if n := strings.Count(log.String(), "\n"); n != 1 {
		t.Errorf("logged %d lines, want one:\n%s", n, log.String())
	}

	// Past the short guard window the drop is still the re-assert's: the
	// first pass can be held, and a second account read wipes the keys again.
	log.Reset()
	g.now = g.now.Add(accountReonboardSettle + 30*time.Second)
	if _, drop := r.presetListEvidence(nil, "SETUP_INACTIVE", 6); !drop || strings.Contains(log.String(), "level=WARN") {
		t.Fatalf("a minute after the re-assert: reassertDrop=%v, log:\n%s", drop, log.String())
	}
}

// TestEmptyListWithoutReassertWarns: an empty list no re-assert explains is
// the real loss and keeps the WARN: none was sent in this process, the last one
// is long past, or it lies in the future of the read.
func TestEmptyListWithoutReassertWarns(t *testing.T) {
	for name, setup := range map[string]func(g *reonboardRig){
		"no re-assert in this process": func(*reonboardRig) {},
		"the re-assert is long past": func(g *reonboardRig) {
			g.assertedAgo(reassertExplainsEmptyFor+time.Second, 2*time.Second)
		},
		"a read before the re-assert": func(g *reonboardRig) {
			g.sent, g.done = g.now.Add(time.Second), time.Time{}
		},
	} {
		g := newReonboardRig(t)
		setup(g)
		var log bytes.Buffer
		r := g.reconciler(t, &log)
		hold, drop := r.presetListEvidence(nil, "SETUP_INACTIVE", 6)
		if hold || drop || g.reads != 0 || g.slept != 0 {
			t.Errorf("%s: hold=%v reassertDrop=%v reads=%d slept=%v, want the empty list counted at once", name, hold, drop, g.reads, g.slept)
		}
		if !strings.Contains(log.String(), "level=WARN") || !strings.Contains(log.String(), "box reports an EMPTY preset list") || !strings.Contains(log.String(), "storeCount=6") {
			t.Errorf("%s: want the loss WARN:\n%s", name, log.String())
		}
		if strings.Contains(log.String(), "re-asserted its account") {
			t.Errorf("%s: a loss must not be put down to a re-assert:\n%s", name, log.String())
		}
	}
}

// TestNonEmptyListIsTakenAsIs: a list with keys on it is evidence whatever the
// window says, logs nothing and costs no second read.
func TestNonEmptyListIsTakenAsIs(t *testing.T) {
	g := newReonboardRig(t)
	g.assertedAgo(3*time.Second, time.Second)
	var log bytes.Buffer
	r := g.reconciler(t, &log)
	hold, drop := r.presetListEvidence(sixKeys()[:2], "SETUP_INACTIVE", 6)
	if hold || drop || g.reads != 0 || g.slept != 0 || log.Len() != 0 {
		t.Fatalf("hold=%v reassertDrop=%v reads=%d slept=%v log=%q", hold, drop, g.reads, g.slept, log.String())
	}
}

// TestReassertDropPassStampsTheFullWrite: the pass that writes the dropped keys
// back writes every slot, forced or not, so the initial sync behind it must
// stand down instead of writing them all a second time.
func TestReassertDropPassStampsTheFullWrite(t *testing.T) {
	r := newTestReconciler(t)
	r.noteFullWrite(false, false)
	if r.initialSyncShouldStandDown() {
		t.Fatal("a missing-only pass must not stand the initial sync down")
	}
	r.noteFullWrite(false, true)
	if !r.initialSyncShouldStandDown() {
		t.Fatal("after the re-assert drop's write-back the initial sync must stand down")
	}
	r.fullPresetWriteAt.Store(0)
	r.noteFullWrite(true, false)
	if !r.initialSyncShouldStandDown() {
		t.Fatal("after a forced full pass the initial sync must stand down")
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
		if hold, _ := r.presetListEvidence(nil, st, 6); hold {
			t.Errorf("state %q held the pass", st)
		}
	}
	if hold, _ := r.presetListEvidence(nil, "SETUP_WIFI", 6); !hold {
		t.Fatal("an empty list in setup must hold the pass")
	}
	g.now = g.now.Add(forcedSetupHoldCeiling - time.Second)
	if hold, _ := r.presetListEvidence(nil, "SETUP_WIFI", 6); !hold {
		t.Fatal("still inside the setup ceiling, the pass must hold")
	}
	if n := strings.Count(log.String(), "reports a setup in progress"); n != 1 {
		t.Errorf("the setup hold logged %d times, want once per stretch:\n%s", n, log.String())
	}
	g.now = g.now.Add(2 * time.Second)
	if hold, _ := r.presetListEvidence(nil, "SETUP_WIFI", 6); hold {
		t.Fatal("past the setup ceiling the empty list must count")
	}
	// A list with keys on it is never held, setup or not.
	if hold, _ := r.presetListEvidence(sixKeys(), "SETUP_WIFI", 6); hold {
		t.Fatal("a list with keys must not be held")
	}
}

// TestKeysMissingInsideReonboardingIsUnreadable: at a hold ceiling, an empty
// list inside the window would run the forced pass into the music for keys
// the re-assert dropped and the reconcile's own pass writes back. It reads as
// unreadable instead, which makes the pass wait (ceilingRunsPass).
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

// TestDeadKeyInsideReonboardingIsNoEvidence: a press right after STR's account
// re-assert finds the empty list the re-assert left. That is not a dead key:
// the reconcile is writing the keys back, and playing one now would be
// refused 1036 by a speaker mid-login.
func TestDeadKeyInsideReonboardingIsNoEvidence(t *testing.T) {
	g := newReonboardRig(t)
	origSrc := boxNowPlayingSourceFn
	t.Cleanup(func() { boxNowPlayingSourceFn = origSrc })
	boxNowPlayingSourceFn = func(string) string { return "STANDBY" }
	store := presets.New()
	_ = store.SetSlot(presets.Preset{Slot: 1, Name: "WDR2", StreamURL: "http://radio.example/one", Type: "radio"})

	g.assertedAgo(3*time.Second, time.Second)
	v := deadKeyOnBox(store, "192.0.2.1", 1, time.Now())
	if v.Dead || !v.Reonboarding {
		t.Fatalf("inside the window: %+v, want Reonboarding and not Dead", v)
	}

	g.sent, g.done = time.Time{}, time.Time{}
	v = deadKeyOnBox(store, "192.0.2.1", 1, time.Now())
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
	r.hs.deadKey = func(int, time.Time) deadKeyVerdict {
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
