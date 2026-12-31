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
	written  time.Time // when this key's last write was done, zero before it
	roundEnd time.Time // when the round it belongs to was, zero while it runs
}

// noteKeyWriteBack is called right before a round of writes for keys missing
// on the speaker. The returned func ends the round; each key is reported by
// noteKeyWritten in between.
func noteKeyWriteBack(slots []int) (done func()) {
	end := func() {
		keyWriteBacks.Lock()
		defer keyWriteBacks.Unlock()
		now := reonboardNow()
		for slot, w := range keyWriteBacks.bySlot {
			if w.roundEnd.IsZero() {
				w.roundEnd = now
				if w.written.IsZero() {
					w.written = now
				}
				keyWriteBacks.bySlot[slot] = w
			}
		}
	}
	end()
	keyWriteBacks.Lock()
	defer keyWriteBacks.Unlock()
	if keyWriteBacks.bySlot == nil {
		keyWriteBacks.bySlot = map[int]keyWriteBack{}
	}
	for _, slot := range slots {
		keyWriteBacks.bySlot[slot] = keyWriteBack{}
	}
	return end
}

// noteKeyWritten records that the speaker took the write of key slot, again
// when it had not kept the first one. A key that was not missing is ignored.
func noteKeyWritten(slot int) {
	keyWriteBacks.Lock()
	defer keyWriteBacks.Unlock()
	if w, ok := keyWriteBacks.bySlot[slot]; ok && w.roundEnd.IsZero() {
		w.written = reonboardNow()
		keyWriteBacks.bySlot[slot] = w
	}
}

// keyWasGoneAt reports whether STR wrote key slot back at or after at, so a
// press at that moment met a key the speaker did not hold.
func keyWasGoneAt(slot int, at time.Time) bool {
	keyWriteBacks.Lock()
	defer keyWriteBacks.Unlock()
	w, ok := keyWriteBacks.bySlot[slot]
	return ok && (w.written.IsZero() || !w.written.Before(at))
}

// ownKeyStore reports whether a preset store reaching marge now is the echo of
// STR's own write-back of key slot, and so no hold on the speaker. It goes by
// the round: the echoes trail the writes by seconds, in an order of their own.
func ownKeyStore(slot int) bool {
	keyWriteBacks.Lock()
	defer keyWriteBacks.Unlock()
	w, ok := keyWriteBacks.bySlot[slot]
	return ok && (w.roundEnd.IsZero() || reonboardNow().Sub(w.roundEnd) <= ownStoreLag)
}
