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
// start. That give-up shows in more than one way, and a source change alone is
// not enough: a speaker that already sat on INVALID_SOURCE, or that never
// tried, reports none, and every press then ran into the cap (discussion
// #2862, SoundTouch 20: waitedMs=5000 on each press of a key that only sets
// the volume). What releases the webhook, whichever comes first:
//
//   - the source falls to INVALID_SOURCE or STANDBY: right away;
//   - STR's proxy refused the speaker's fetch of the key: takeoverRefusedMargin
//     later, because the speaker drops its source only a moment after the
//     refusal. A repeated fetch starts the margin again;
//   - after such a refusal the speaker reported AUDIO_ERROR_BAD_URL:
//     takeoverErrorMargin later;
//   - the speaker was on and nothing at all happened: takeoverIdleUPnP after
//     the press of a key stored in STR's UPnP form (every key without a
//     station), which the speaker does not play by itself, and
//     takeoverIdleInvalid after the press of a native station when the speaker
//     already sat on INVALID_SOURCE;
//   - a double press plays the key's second row, which replaces the start.
//
// takeoverSettleMax stays the last resort. Out of standby the give-up came
// 3.0 s after the press on the same Portable and the speaker may still be
// waking, so silence proves nothing there and only the cap, which leaves room
// above that, ends the wait.
var (
	takeoverSettleMax     = 5 * time.Second
	takeoverRefusedMargin = 600 * time.Millisecond
	takeoverErrorMargin   = 300 * time.Millisecond
	takeoverIdleUPnP      = time.Second
	takeoverIdleInvalid   = 2 * time.Second
)

// What released a takeover webhook, as logged in releasedBy.
const (
	settledBySource   = "source-changed"
	settledByRefusal  = "stream-refused"
	settledByBoxError = "speaker-error"
	settledByIdle     = "speaker-started-nothing"
	settledByNewPress = "newer-press"
	settledByRow2     = "second-row"
	settledByCap      = "cap"
	settledByShutdown = "shutdown"
)

// boxErrBadURL is the speaker's AUDIO_ERROR_BAD_URL.
const boxErrBadURL = "3101"

// takeoverSettle hands what the speaker does after a takeover press to the
// webhook of the latest one. The zero value is ready to use.
type takeoverSettle struct {
	mu   sync.Mutex
	wait *takeoverWait

	// source is the speaker's source after the last change seen, prevSource
	// and changedAt the change itself. leftStandbyAt is the last change out
	// of standby. The change a press causes arrives before the press.
	source, prevSource string
	changedAt          time.Time
	leftStandbyAt      time.Time
}

// takeoverWait is one webhook waiting. Everything but done is guarded by
// takeoverSettle.mu; by is written before done is closed.
type takeoverWait struct {
	slot    int
	done    chan struct{}
	by      string
	refused bool
	// gen moves with every new deadline, so a timer that has already fired
	// while it was being replaced releases nothing.
	gen   int
	timer *time.Timer
}

// arm starts waiting for the speaker to give up the start of the key it was
// just told to play. location is what the speaker holds on the key. A press
// that arms again releases the earlier waiter: its webhook fires right away
// instead of holding on to a start that is no longer the speaker's latest.
func (t *takeoverSettle) arm(slot int, location string) *takeoverWait {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.releaseLocked(settledByNewPress)
	w := &takeoverWait{slot: slot, done: make(chan struct{})}
	t.wait = w
	now := time.Now()
	if t.source == "STANDBY" || (!t.leftStandbyAt.IsZero() && now.Sub(t.leftStandbyAt) <= pressSourceLink) {
		return w
	}
	before := t.source
	if !t.changedAt.IsZero() && now.Sub(t.changedAt) <= time.Second {
		before = t.prevSource
	}
	switch {
	case !isOwnBoxPresetLocation(location):
		// The speaker's own preset (Deezer, TuneIn): it plays that without
		// STR, so silence here is no sign that it did not start it.
	case !isNativeRadioLocation(location):
		t.deadlineLocked(w, takeoverIdleUPnP, settledByIdle)
	case before == srcInvalid:
		t.deadlineLocked(w, takeoverIdleInvalid, settledByIdle)
	}
	return w
}

// deadlineLocked releases w after d unless a later signal sets another
// deadline or releases it first.
func (t *takeoverSettle) deadlineLocked(w *takeoverWait, d time.Duration, by string) {
	t.clearDeadlineLocked(w)
	gen := w.gen
	w.timer = time.AfterFunc(d, func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		if t.wait == w && w.gen == gen {
			t.releaseLocked(by)
		}
	})
}

func (t *takeoverSettle) clearDeadlineLocked(w *takeoverWait) {
	w.gen++
	if w.timer != nil {
		w.timer.Stop()
		w.timer = nil
	}
}

func (t *takeoverSettle) releaseLocked(by string) bool {
	w := t.wait
	if w == nil {
		return false
	}
	t.clearDeadlineLocked(w)
	w.by = by
	close(w.done)
	t.wait = nil
	return true
}

// release lets the waiting webhook go now, if there is one.
func (t *takeoverSettle) release(by string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.releaseLocked(by)
}

// sourceChanged releases the waiter when the speaker has left the key's start:
// INVALID_SOURCE is the give-up after the refused fetch, STANDBY a speaker that
// went off instead. Any other source is still the start, or something the
// user picked, and releases nothing.
func (t *takeoverSettle) sourceChanged(from, to string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now()
	t.source, t.prevSource, t.changedAt = to, from, now
	if from == "STANDBY" {
		t.leftStandbyAt = now
		// The press turns out to have woken the speaker: it may start the
		// key much later than one that was on.
		if w := t.wait; w != nil && !w.refused {
			t.clearDeadlineLocked(w)
		}
	}
	if to != srcInvalid && to != "STANDBY" {
		return false
	}
	return t.releaseLocked(settledBySource)
}

// streamRefused notes that the stream proxy refused the speaker's fetch of
// slot, i.e. the speaker did start the key and is about to give it up.
func (t *takeoverSettle) streamRefused(slot int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if w := t.wait; w != nil && w.slot == slot {
		w.refused = true
		t.deadlineLocked(w, takeoverRefusedMargin, settledByRefusal)
	}
}

// boxError notes an error the speaker reported. Only AUDIO_ERROR_BAD_URL after
// a refused fetch is the give-up: before one it belongs to what played until
// the press, and 1036 also comes on every wake, ahead of the real start.
func (t *takeoverSettle) boxError(value string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if w := t.wait; w != nil && w.refused && value == boxErrBadURL {
		t.deadlineLocked(w, takeoverErrorMargin, settledByBoxError)
	}
}

// waitSettled blocks until w is released or takeoverSettleMax has passed, and
// reports how long it waited and what ended the wait.
func (t *takeoverSettle) waitSettled(w *takeoverWait, done <-chan struct{}) (time.Duration, string) {
	start := time.Now()
	timer := time.NewTimer(takeoverSettleMax)
	defer timer.Stop()
	by := settledByCap
	select {
	case <-w.done:
	case <-timer.C:
	case <-done:
		by = settledByShutdown
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.wait == w {
		t.releaseLocked(by)
	}
	return time.Since(start), w.by
}

// speakerGaveUp reports whether by is a sign that the speaker started the key
// and gave it up.
func speakerGaveUp(by string) bool {
	return by == settledBySource || by == settledByRefusal || by == settledByBoxError
}
