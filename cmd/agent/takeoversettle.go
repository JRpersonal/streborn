package main

import (
	"sync"
	"time"
)

// A preset key whose webhook runs in replace mode hands the press to something
// else, typically a Home Assistant automation that starts a Music Assistant
// playlist on the same speaker (#2523). The speaker does not know that: it
// starts what the key holds by itself (the stored station, or the placeholder
// of an empty key), STR's stream proxy refuses that fetch (WithholdSlot), and
// the speaker gives up with AUDIO_ERROR_BAD_URL and lands on INVALID_SOURCE.
//
// That give-up arrives 0.5 to 3 s after the press (the longer ones out of
// standby, the speaker wakes first), and it takes down whatever was started on
// the speaker in the meantime. Measured on a Portable on
// 2026-12-14 with a Home Assistant automation: webhook at 03.958, the
// automation's stream started at 04.382, the give-up at 04.567, and the
// speaker sat on INVALID_SOURCE with nothing playing.
//
// So the webhook of such a press waits until the speaker has given up its own
// start, and fires at most takeoverSettleMax after the press when no give-up
// is seen (a speaker that never tried, or a double press that plays row 2).
// Out of standby the give-up came 3.0 s after the press on the same Portable,
// so the cap leaves room above that.
var takeoverSettleMax = 5 * time.Second

// takeoverSettle hands the source changes the read loop sees to the webhook of
// the latest takeover press. The zero value is ready to use.
type takeoverSettle struct {
	mu   sync.Mutex
	wait chan struct{}
}

// arm starts waiting for the speaker to give up the start of a key it was just
// told to play. A press that arms again releases the earlier waiter: its
// webhook fires right away instead of holding on to a start that is no longer
// the speaker's latest.
func (t *takeoverSettle) arm() <-chan struct{} {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.wait != nil {
		close(t.wait)
	}
	t.wait = make(chan struct{})
	return t.wait
}

// sourceChanged releases the waiter when the speaker has left the key's start:
// INVALID_SOURCE is the give-up after the refused fetch, STANDBY a speaker that
// went off instead. Any other source is still the start, or something the
// user picked, and leaves the waiter to its cap.
func (t *takeoverSettle) sourceChanged(to string) bool {
	if to != "INVALID_SOURCE" && to != "STANDBY" {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.wait == nil {
		return false
	}
	close(t.wait)
	t.wait = nil
	return true
}

// waitTakeoverSettled blocks until settled is released or takeoverSettleMax
// has passed since it was armed, and reports how long it waited and whether
// the speaker's give-up was seen.
func waitTakeoverSettled(settled <-chan struct{}, done <-chan struct{}) (time.Duration, bool) {
	start := time.Now()
	timer := time.NewTimer(takeoverSettleMax)
	defer timer.Stop()
	select {
	case <-settled:
		return time.Since(start), true
	case <-timer.C:
		return time.Since(start), false
	case <-done:
		return time.Since(start), false
	}
}
