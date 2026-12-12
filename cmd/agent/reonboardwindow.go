// An empty preset list that is not evidence (#2479).
//
// Every boot logged "preset forensics: box reports an EMPTY preset list" a few
// seconds after the start-up account re-assert, followed by a full rewrite of
// every key, on speakers that had lost nothing. The re-assert (autopair's
// setMargeAccount) re-onboards the speaker with marge: the firmware drops its
// own preset list and its hardware-key registrations and reads the account
// document (/full) again, which carries the store's presets back. The
// reconcile's first pass runs a fixed 15 s after the agent starts, which on a
// normal boot is four to six seconds after that POST came back (field logs
// 2026-12-07 to 2026-12-12: ST10, Portable, ST20, every boot). The list it read
// was the firmware's half-way state, not a loss.
//
// The "SETUP_ENTER" lines a bundle shows in the same second are not the
// speaker entering setup: they are the firmware logging the reconcile's own
// GET /setup (readBoxSetup), answered SETUP_INACTIVE.
//
// So an empty list read inside that window, or while the speaker's /setup
// really reports a setup in progress, is not counted: not as a loss in the
// forensics line, not as a dead key, and not as keys missing at a hold
// ceiling. The reconcile waits the window out and reads the list once more,
// and only that read decides. The window is keyed to STR's OWN POST
// (autopair.LastAccountPost), the same way #2471 keys the wake-time 1036 to
// STR's own wake: the bus and the syslog around a re-onboarding say nothing
// reliable about it.

package main

import (
	"errors"
	"time"

	"github.com/JRpersonal/streborn/internal/autopair"
)

const (
	// accountReonboardSettle is how long after the setMargeAccount POST came
	// back the speaker's preset list still counts as being rebuilt. The
	// firmware's account reads land within about a second of the answer, and
	// it can read twice (accountresync.go); fifteen seconds covers both and
	// the rebuild after them.
	accountReonboardSettle = 15 * time.Second
	// accountPostInFlightCap bounds how long an unanswered POST counts as in
	// flight. autopair gives the POST 60 s; past that the stamp is stale.
	accountPostInFlightCap = 65 * time.Second
	// reonboardMaxWait bounds the reconcile's wait for the window to end, so
	// a stamp that keeps moving (a re-login storm) cannot park the loop.
	reonboardMaxWait = 90 * time.Second
	// reonboardPollStep is the longest single sleep of that wait: an
	// in-flight POST has no known end, so the wait looks again this often.
	reonboardPollStep = 2 * time.Second
)

// Seams for the tests: the stamp of STR's own account POST, the clock the
// window is measured on, and the reconcile's /setup read.
var (
	lastAccountPostFn = autopair.LastAccountPost
	reonboardNow      = time.Now
	boxSetupReadFn    = readBoxSetup
)

// errReonboarding is what a key-list read answers while the speaker is still
// re-onboarding: the list it got is the firmware's half-way state.
var errReonboarding = errors.New("the speaker's preset list read empty while it re-reads its account after STR's account re-assert")

// reonboardWindowLeft reports how much longer, at now, a preset list read
// still falls inside the re-onboarding that the setMargeAccount POST sent at
// sent and answered at done started. Zero means outside it. A POST still in
// flight (done before sent) counts as the full settle time, for as long as
// accountPostInFlightCap allows.
func reonboardWindowLeft(sent, done, now time.Time) time.Duration {
	if sent.IsZero() || now.Before(sent) {
		return 0
	}
	if done.Before(sent) {
		if now.Sub(sent) > accountPostInFlightCap {
			return 0
		}
		return accountReonboardSettle
	}
	if end := done.Add(accountReonboardSettle); now.Before(end) {
		return end.Sub(now)
	}
	return 0
}

// accountReonboarding is reonboardWindowLeft on STR's own last POST and the
// current time, plus how long ago that POST was sent (for the log).
func accountReonboarding() (left, sinceSent time.Duration) {
	sent, done := lastAccountPostFn()
	now := reonboardNow()
	left = reonboardWindowLeft(sent, done, now)
	if left > 0 {
		sinceSent = now.Sub(sent)
	}
	return left, sinceSent
}

// emptyListIsNoEvidence reports whether a preset list read just now carries
// no evidence because the speaker is re-onboarding: it must be empty, read
// without error, inside the window.
func emptyListIsNoEvidence(entries []boxPresetEntry, err error) bool {
	if err != nil || len(entries) > 0 {
		return false
	}
	left, _ := accountReonboarding()
	return left > 0
}

// speakerInSetup reports whether a /setup state says a setup is in progress.
// SETUP_INACTIVE is a speaker in normal use, "" an unreadable or state-less
// answer (treated as not in setup, so a firmware whose /setup differs never
// stalls the reconcile), SETUP_AP_OOB the out-of-box setup the reconcile skips
// before it reads the list at all.
func speakerInSetup(state string) bool {
	return state != "" && state != "SETUP_INACTIVE"
}

// presetListEvidence decides what an empty preset list read of the reconcile
// pass is worth. entries is that read, setupState the /setup state the pass
// read just before it.
//
// hold true: the speaker reports a setup in progress; the pass stands down and
// the loop looks again (bounded by forcedSetupHoldCeiling, after which the
// empty list counts). Otherwise out is the list the pass goes on with: the same
// read, or, when it was taken inside the account re-onboarding window, a fresh
// read once that window has passed (settled true). A non-empty list is
// returned as it is.
func (r *reconciler) presetListEvidence(entries []boxPresetEntry, setupState string) (out []boxPresetEntry, hold, settled bool, err error) {
	inSetup := speakerInSetup(setupState)
	if !inSetup {
		r.setupEmptySince = time.Time{}
	}
	if len(entries) > 0 {
		return entries, false, false, nil
	}
	if inSetup {
		now := reonboardNow()
		if r.setupEmptySince.IsZero() {
			r.setupEmptySince = now
			r.logger.Info("preset forensics: the speaker's preset list reads empty while it reports a setup in progress; not counted as a loss, checking again after the setup",
				"setupState", setupState)
		}
		if now.Sub(r.setupEmptySince) < forcedSetupHoldCeiling {
			return nil, true, false, nil
		}
		r.logger.Warn("preset forensics: the speaker has reported a setup for the whole setup ceiling with an empty preset list, counting it now",
			"setupState", setupState, "ceiling", forcedSetupHoldCeiling.String())
		r.setupEmptySince = time.Time{}
		return entries, false, false, nil
	}
	left, sinceSent := accountReonboarding()
	if left <= 0 {
		return entries, false, false, nil
	}
	r.logger.Info("preset forensics: the speaker's preset list read empty while it re-reads its account after STR's account re-assert; not counted as a loss, reading it again once that has settled",
		"sinceAssert", sinceSent.Round(time.Millisecond).String(), "waitFor", left.Round(time.Millisecond).String())
	for waited := time.Duration(0); left > 0 && waited < reonboardMaxWait; left, _ = accountReonboarding() {
		step := min(left, reonboardPollStep)
		r.sleep(step)
		waited += step
	}
	out, err = fetchBoxPresetsFullFn(r.boxHost)
	if err != nil {
		return nil, false, true, err
	}
	r.logger.Info("preset forensics: read the speaker's preset list again after the account re-onboarding",
		"listed", len(out))
	return out, false, true, nil
}

// waitOutReonboardingPass holds the initial sync while the reconcile waits out
// an account re-onboarding (reonboardHold) or while that window is still open,
// bounded: both would otherwise write every slot, the initial sync blind into
// the firmware's half-way state, and the reconcile's full pass right behind
// it (the double write fullPresetWriteAt exists to prevent).
func (r *reconciler) waitOutReonboardingPass() {
	for waited := time.Duration(0); waited < reonboardMaxWait+30*time.Second; waited += time.Second {
		left, _ := accountReonboarding()
		if left <= 0 && !r.reonboardHold.Load() {
			return
		}
		r.sleep(time.Second)
	}
}
