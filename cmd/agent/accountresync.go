package main

import (
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
)

// The firmware reads its account from marge
// (GET /streaming/account/<id>/full) and drops its hardware-key registrations
// each time it does. After a boot the reconcile re-registers them when the
// speaker then lists no keys, but the firmware does not always read the account
// just once: on an ST10 the keys were re-registered at boot+15 s, a SECOND
// account read at +16 s wiped them again, and they stayed empty until the
// five-minute maintenance check healed them.
//
// It also reads the account long after the boot: whenever the account of ANY
// speaker in the home changes. STR gives every speaker the same account id, and
// adding or removing a music server on one of them made each of the others read
// its own account within 0.4 s, 21 times out of 21 (three ST10, field bundle
// 2026-12-30). Each of those reads emptied the other speakers' keys, up to
// five minutes long.
//
// So every account read (re)arms one key check a few seconds later. Debounced:
// a burst of reads (the firmware typically sends two within a second) ends in
// ONE check after the LAST read. The check itself is the reconcile's ordinary
// pass: one read of the speaker's key list, and
// writes only for the keys that list is missing. Nothing is written when the
// keys survived the read, and writing the keys back makes no speaker read its
// account, so a check cannot cause the next one. After the boot window the
// checks keep lateResyncGap between them (lateResyncBrake when it goes on), and a sleeping speaker gets its keys
// once the account has settled (reconcile.go, asleepWriteQuiet).

const (
	// accountResyncDelay is how long after the last account read the keys are
	// checked. Long enough for a second read of the same burst to land first,
	// short enough that a press right after the speaker comes up finds them.
	accountResyncDelay = 5 * time.Second
	// accountResyncBootWindow is how long after the agent starts an account
	// read still counts as part of the boot. The agent starts with the
	// speaker, and the firmware's account reads of a boot fall within its
	// first minutes.
	accountResyncBootWindow = 10 * time.Minute
	// lateResyncGap is the least time between two checks after the boot
	// window. Somebody trying music servers out changes the account every few
	// seconds, and each change would otherwise cost a full key write.
	lateResyncGap = time.Minute
	// lateResyncBrake is that gap once lateGoneMax checks in a row found keys
	// gone: a firmware that keeps reading its account by itself must not get a
	// key write a minute. It ends with a check that finds every key, or after
	// lateReadCalm without an account read.
	lateResyncBrake = 5 * time.Minute
	lateGoneMax     = 3
	lateReadCalm    = 30 * time.Minute
	// lateLogEvery spaces the reports of account reads after the boot window.
	lateLogEvery = 30 * time.Minute
)

// presetRecheckAsk wakes the reconcile for one ordinary (missing-only) pass
// ahead of its maintenance cadence. Unlike the forced ask (resyncAsks) it never forces a
// full re-write: it only makes the next look at the speaker's key list happen
// now rather than in up to five minutes.
var presetRecheckAsk atomic.Bool

// lateAccountRead is when the speaker last read its account after the boot
// window (unix nanos, 0 for never). Keys dropped by it may be written back into
// a running station like those of STR's own re-assert (reassertdrop.go).
var lateAccountRead atomic.Int64

// lateChecksGone counts the key checks in a row that found keys gone.
var lateChecksGone atomic.Int64

// noteKeyCheck takes the outcome of a key check.
func noteKeyCheck(gone bool) {
	if gone {
		lateChecksGone.Add(1)
	} else {
		lateChecksGone.Store(0)
	}
}

// lastLateAccountRead is lateAccountRead as a time, zero for never.
func lastLateAccountRead() time.Time {
	if n := lateAccountRead.Load(); n != 0 {
		return time.Unix(0, n)
	}
	return time.Time{}
}

// accountResync debounces a burst of account reads into one key check.
type accountResync struct {
	mu     sync.Mutex
	start  time.Time
	window time.Duration
	delay  time.Duration
	now    func() time.Time // a seam for the boot-window test
	timer  *time.Timer
	gen    int // which arming the pending timer belongs to
	reads  int
	fire   func(reads int, late bool)
	gap    time.Duration // lateResyncGap, shorter in tests
	fired  time.Time     // when the last check ran
	// late counts the account reads that arrived after the boot window, and
	// lateLogged is when they were last reported: at most once per
	// lateLogEvery, so a firmware that reads its account all night does not
	// fill the NAND log.
	late       int
	lateLogged time.Time
	brake      time.Duration // lateResyncBrake, shorter in tests
	braked     bool          // the brake is on and was reported
}

// newAccountResync returns a debouncer whose boot window starts now. fire is
// called once per burst, with the number of account reads it covered.
func newAccountResync(window, delay time.Duration, fire func(reads int, late bool)) *accountResync {
	return &accountResync{
		start:  time.Now(),
		window: window,
		delay:  delay,
		gap:    lateResyncGap,
		brake:  lateResyncBrake,
		now:    time.Now,
		fire:   fire,
	}
}

// noteAccountRead is the marge hook: one account read just went out. It
// returns at once; the check runs on its own timer.
func (r *accountResync) noteAccountRead() {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	delay := r.delay
	late := now.Sub(r.start) > r.window
	if late {
		if prev := lastLateAccountRead(); prev.IsZero() || now.Sub(prev) > lateReadCalm {
			lateChecksGone.Store(0)
		}
		lateAccountRead.Store(now.UnixNano())
		r.late++
		if r.lateLogged.IsZero() || now.Sub(r.lateLogged) >= lateLogEvery {
			slog.Info("account read after the boot window: the firmware drops its key registrations on it, a key check follows",
				"readsSinceLastReport", r.late, "agentUpMin", int(now.Sub(r.start).Minutes()))
			r.late = 0
			r.lateLogged = now
		}
		gap := r.gap
		if gone := lateChecksGone.Load(); gone < lateGoneMax {
			r.braked = false
		} else {
			gap = r.brake
			if !r.braked {
				r.braked = true
				slog.Warn("account read: the speaker keeps reading its account and dropping its keys, checking them less often",
					"checksInARow", gone, "gap", gap.String())
			}
		}
		if wait := r.fired.Add(gap).Sub(now); !r.fired.IsZero() && wait > delay {
			delay = wait
		}
	}
	r.reads++
	if r.timer != nil {
		r.timer.Stop()
	}
	r.gen++
	gen := r.gen
	r.timer = time.AfterFunc(delay, func() { r.expire(gen, late) })
}

// expire runs the check for the burst that just went quiet. A timer that was
// already firing when a newer read re-armed it belongs to an older arming and
// does nothing, so the check never runs before the LAST read's delay is up.
func (r *accountResync) expire(gen int, late bool) {
	r.mu.Lock()
	if gen != r.gen {
		r.mu.Unlock()
		return
	}
	reads := r.reads
	r.reads = 0
	r.timer = nil
	r.fired = r.now()
	r.mu.Unlock()
	if reads == 0 {
		return
	}
	r.fire(reads, late)
}

// askPresetRecheckAfterAccountRead is the fire action wired in the agent:
// wake the reconcile for one ordinary pass. A late check logs nothing of its
// own: the read is reported above, and the pass says what it finds.
func askPresetRecheckAfterAccountRead(logger *slog.Logger) func(reads int, late bool) {
	return func(reads int, late bool) {
		presetRecheckAsk.Store(true)
		if logger != nil && !late {
			logger.Info("preset self-heal: the speaker read its account during boot, checking its keys once more",
				"accountReads", reads)
		}
	}
}
