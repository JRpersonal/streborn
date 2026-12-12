// An empty preset list right after STR's own account re-assert (#2479).
//
// Every boot logged "preset forensics: box reports an EMPTY preset list" a few
// seconds after the start-up account re-assert, followed by a full rewrite of
// every key. The re-assert (autopair's setMargeAccount) re-onboards the
// speaker with marge: the firmware reads its account document (/full) again
// and drops its own preset list and hardware-key registrations when it does.
//
// #2481 took the empty list for a half-way state the firmware would rebuild
// from the account document by itself, waited a window out and read again. A
// field test disproved that (Portable in standby, 2026-12-12): the speaker
// read its account once, the list read empty 5.9 s after the POST went out and
// was still empty 16 s after it, and only STR's full re-sync brought the six
// keys back. Two more speakers (a Portable and an ST30) showed the same after
// that day's updates. The firmware does not rebuild the list; STR has to write
// it back, and waiting only delayed that and still ended in the WARN.
//
// So an empty list read shortly after STR's own re-assert is the expected
// consequence of that re-assert: the reconcile writes every key back at once
// and says so in one INFO line, without the loss WARN. The WARN stays for an
// empty list no re-assert explains. A second account read of the same boot
// can wipe the keys again; accountresync.go rechecks after each one.
//
// The guards around the re-assert stay: an empty list read inside the short
// window after the POST does not make a pressed key "dead" (playing it then
// would only be refused 1036 by a speaker mid-login), does not count as keys
// missing at a hold ceiling (the reconcile's own pass writes them back, the
// forced pass must not run into the music for it), and the initial sync does
// not write every slot a second time behind the reconcile's pass.
//
// The "SETUP_ENTER" lines a bundle shows in the same second are not the
// speaker entering setup: they are the firmware logging the reconcile's own
// GET /setup (readBoxSetup), answered SETUP_INACTIVE. An empty list while
// /setup really reports a setup in progress is held until the setup ends.
//
// Everything here is keyed to STR's OWN POST (autopair.LastAccountPost), the
// same way #2471 keys the wake-time 1036 to STR's own wake: the bus and the
// syslog around a re-onboarding say nothing reliable about it.

package main

import (
	"errors"
	"time"

	"github.com/JRpersonal/streborn/internal/autopair"
)

const (
	// accountReonboardSettle is how long after the setMargeAccount POST came
	// back the speaker counts as still re-reading its account, for the guards:
	// the dead-key check, the hold ceiling's missing-keys read and the initial
	// sync's wait. The firmware's account reads land within about a second of
	// the answer, and it can read twice (accountresync.go); fifteen seconds
	// covers both and the reconcile's pass that writes the keys back.
	accountReonboardSettle = 15 * time.Second
	// accountPostInFlightCap bounds how long an unanswered POST counts as in
	// flight. autopair gives the POST 60 s; past that the stamp is stale.
	accountPostInFlightCap = 65 * time.Second
	// reassertExplainsEmptyFor is how long after STR's account POST went out an
	// empty preset list is put down to that POST rather than logged as a loss.
	// The reconcile's first pass runs 15 s after the agent starts and may be
	// held a while (playback, a group wake), and a second account read of the
	// boot wipes the keys again a little later (accountresync.go); two minutes
	// covers those and is far short of a loss that happens later.
	reassertExplainsEmptyFor = 2 * time.Minute
	// reonboardMaxWait bounds the initial sync's wait for the window and the
	// reconcile's pass to end, so a stamp that keeps moving (a re-login
	// storm) cannot park it.
	reonboardMaxWait = 90 * time.Second
)

// Seams for the tests: the stamp of STR's own account POST, the clock the
// window is measured on, and the reconcile's /setup read.
var (
	lastAccountPostFn = autopair.LastAccountPost
	reonboardNow      = time.Now
	boxSetupReadFn    = readBoxSetup
)

// errReonboarding is what a key-list read answers inside the window after
// STR's account re-assert: the speaker dropped its keys at the re-assert and
// the reconcile is writing them back, so the empty list proves nothing.
var errReonboarding = errors.New("the speaker's preset list read empty right after STR's account re-assert, which drops the keys until STR writes them back")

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
// current time.
func accountReonboarding() time.Duration {
	sent, done := lastAccountPostFn()
	return reonboardWindowLeft(sent, done, reonboardNow())
}

// emptyListFromOwnReassert reports whether an empty preset list read now is
// explained by STR's own account POST: one went out in this process, no longer
// than reassertExplainsEmptyFor ago. sinceSent is how long ago, for the log.
func emptyListFromOwnReassert() (sinceSent time.Duration, ok bool) {
	sent, _ := lastAccountPostFn()
	now := reonboardNow()
	if sent.IsZero() || now.Before(sent) {
		return 0, false
	}
	sinceSent = now.Sub(sent)
	return sinceSent, sinceSent <= reassertExplainsEmptyFor
}

// emptyListIsNoEvidence reports whether a preset list read just now carries
// no evidence because the speaker is re-onboarding: it must be empty, read
// without error, inside the window.
func emptyListIsNoEvidence(entries []boxPresetEntry, err error) bool {
	if err != nil || len(entries) > 0 {
		return false
	}
	return accountReonboarding() > 0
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
// pass is worth, and logs it. entries is that read, setupState the /setup
// state the pass read just before it, storeCount the store's key count for the
// log.
//
// hold true: the speaker reports a setup in progress; the pass stands down and
// the loop looks again (bounded by forcedSetupHoldCeiling, after which the
// empty list counts). reassertDrop true: the list is empty because STR
// re-asserted its account a moment ago (emptyListFromOwnReassert); the pass
// writes every key back at once, and that is an INFO line, not the loss WARN.
// Any other empty list is the real thing and gets the WARN. A non-empty list
// is neither and logs nothing.
func (r *reconciler) presetListEvidence(entries []boxPresetEntry, setupState string, storeCount int) (hold, reassertDrop bool) {
	inSetup := speakerInSetup(setupState)
	if !inSetup {
		r.setupEmptySince = time.Time{}
	}
	if len(entries) > 0 {
		return false, false
	}
	if inSetup {
		now := reonboardNow()
		if r.setupEmptySince.IsZero() {
			r.setupEmptySince = now
			r.logger.Info("preset forensics: the speaker's preset list reads empty while it reports a setup in progress; not counted as a loss, checking again after the setup",
				"setupState", setupState)
		}
		if now.Sub(r.setupEmptySince) < forcedSetupHoldCeiling {
			return true, false
		}
		r.logger.Warn("preset forensics: the speaker has reported a setup for the whole setup ceiling with an empty preset list, counting it now",
			"setupState", setupState, "ceiling", forcedSetupHoldCeiling.String())
		r.setupEmptySince = time.Time{}
	} else if sinceSent, ok := emptyListFromOwnReassert(); ok {
		r.logger.Info("preset forensics: the speaker dropped its keys when STR re-asserted its account; writing them back",
			"sinceAssert", sinceSent.Round(time.Millisecond).String(), "storeCount", storeCount)
		return false, true
	}
	// A box-side EMPTY list while STR's store has presets is the "all presets
	// suddenly empty" field state (Wave 2026-07-25: keys dead by evening, a
	// plug pull did not restore them). WARN with the count so the bundle shows
	// the loss moment and whether the re-registration that follows healed it
	// or the per-slot AddPreset failures explain why the keys stayed dead.
	r.logger.Warn("preset forensics: box reports an EMPTY preset list while the STR store has presets (box lost its key registrations; re-registering now)",
		"storeCount", storeCount)
	return false, false
}

// waitOutReonboardingPass holds the initial sync while a reconcile pass that
// read an empty list is writing the keys back (reonboardHold), or while the
// window after STR's account re-assert is still open and that pass may yet
// come, bounded. Both would otherwise write every slot: the reconcile's pass
// and the initial sync right behind it (the double write fullPresetWriteAt
// exists to prevent). Once the wait ends, the pass has stamped its full write
// and the initial sync stands down.
func (r *reconciler) waitOutReonboardingPass() {
	for waited := time.Duration(0); waited < reonboardMaxWait; waited += time.Second {
		if accountReonboarding() <= 0 && !r.reonboardHold.Load() {
			return
		}
		r.sleep(time.Second)
	}
}
