package main

import (
	"sync"
	"time"
)

// ownStoreLag is how long after the last key write the firmware's own PUT of a
// written key may still reach marge (Portable, 2026-12-29: 1 to 5 s after the
// writes began, all of them before the pass had read the list back).
const ownStoreLag = 3 * time.Second

// keyWriteBacks remembers, per hardware key, the last time STR wrote back a key
// the speaker had lost. A press that came while the key was still gone reads
// the list only seconds later, and the wake's own pass may have refilled it by
// then: such a press is still one on a dead key (deadkey.go).
var keyWriteBacks struct {
	sync.Mutex
	bySlot map[int]keyWriteBack
}

type keyWriteBack struct {
	from, until time.Time // until is zero while the writes run
}

// noteKeyWriteBack is called right before keys missing on the speaker are
// written. The returned func ends it, once they are on the speaker.
func noteKeyWriteBack(slots []int) (done func()) {
	from := reonboardNow()
	set := func(until time.Time) {
		keyWriteBacks.Lock()
		defer keyWriteBacks.Unlock()
		if keyWriteBacks.bySlot == nil {
			keyWriteBacks.bySlot = map[int]keyWriteBack{}
		}
		for _, slot := range slots {
			keyWriteBacks.bySlot[slot] = keyWriteBack{from, until}
		}
	}
	set(time.Time{})
	return func() { set(reonboardNow()) }
}

// keyWasGoneAt reports whether STR wrote key slot back at or after at, so a
// press at that moment met a key the speaker did not hold.
func keyWasGoneAt(slot int, at time.Time) bool {
	keyWriteBacks.Lock()
	defer keyWriteBacks.Unlock()
	w, ok := keyWriteBacks.bySlot[slot]
	return ok && (w.until.IsZero() || !w.until.Before(at))
}

// ownKeyStore reports whether a preset store reaching marge now is the echo of
// STR's own write-back of key slot, and so no hold on the speaker.
func ownKeyStore(slot int) bool { return keyWasGoneAt(slot, reonboardNow().Add(-ownStoreLag)) }
