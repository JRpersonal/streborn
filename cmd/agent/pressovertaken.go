// A preset press that is overtaken while it waits.
//
// On a speaker short of memory a press can wait seconds behind another frame
// (#3016). A stop or a power-off that comes over the bus waits behind it in the
// same queue and is handled after it, so the recall's own checks see it. Three
// sources do not wait: a stop in the app or on the phone page, a switch-off
// there or by the sleep timer, and a power-off read from the speaker's system
// log. They are stamped at once, and by the time the press takes its turn they
// look older than it, so the recall started the music again or switched the
// speaker back on. Those three are compared with when the press came IN.

package main

import (
	"sync"
	"time"
)

// powerKeyStandbyWindow is how far apart the POWER press and the standby line it
// caused can be read, in either order: the analytics line of a key may trail.
const powerKeyStandbyWindow = 10 * time.Second

// ringPowerOff is the newest standby the system log reported. Zero value ready.
type ringPowerOff struct {
	mu sync.Mutex
	at time.Time // zero: none, or the speaker is on again
}

func (r *ringPowerOff) note(at time.Time) {
	r.mu.Lock()
	r.at = at
	r.mu.Unlock()
}

// powerKeySince reports whether the system log shows a person switching the
// speaker off after t: a standby, and POWER as the newest key pressed, both
// after t. A speaker also goes to standby by itself when it cannot play the key
// that was just pressed, and that press must not be dropped for it. Nor must the
// first press after switching the speaker on: an ST10 logs no preset key out of
// standby, so the POWER press before it stays the newest key. A speaker whose
// log names no keys gives no evidence, and no press is dropped there.
func (h *presetWsHandler) powerKeySince(t time.Time) bool {
	h.ringOff.mu.Lock()
	at := h.ringOff.at
	h.ringOff.mu.Unlock()
	if !at.After(t) || h.keyTrace == nil {
		return false
	}
	key, ok := h.keyTrace.LastPhysicalPress()
	return ok && key.Name == "POWER" && key.At.After(t) && at.Sub(key.At).Abs() < powerKeyStandbyWindow
}

// overtakenBy names what overtook a press that came in at arrived: the user
// stopped the music or switched the speaker off since, on one of the ways that
// do not wait in the bus's queue. "" when nothing did.
func (h *presetWsHandler) overtakenBy(arrived time.Time) string {
	switch {
	case h.appStoppedSince != nil && h.appStoppedSince(arrived):
		return "stopped in the app"
	case h.switchedOffSince != nil && h.switchedOffSince(arrived):
		return "switched off in the app"
	case h.powerKeySince(arrived):
		return "switched off at the speaker"
	}
	return ""
}

// pressOvertaken is overtakenBy for a press of key about to play, with the log
// line that says why it does not.
func (h *presetWsHandler) pressOvertaken(key int, arrived time.Time) bool {
	by := h.overtakenBy(arrived)
	if by == "" {
		return false
	}
	h.logger.Info("preset press waited and was overtaken, not playing it",
		"key", key, "by", by, "waitedMs", time.Since(arrived).Milliseconds())
	return true
}
