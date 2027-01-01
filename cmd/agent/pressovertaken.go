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

	"github.com/JRpersonal/streborn/internal/boxlog"
)

// powerKeyStandbyWindow is how far apart the POWER press and the standby line it
// caused can be read, in either order: the analytics line of a key may trail.
const powerKeyStandbyWindow = 10 * time.Second

// ringPowerOff is the newest standby the system log reported. Zero value ready.
type ringPowerOff struct {
	mu sync.Mutex
	at time.Time // zero: none, or the speaker is on again
	// latched: the standby handler read this one as a person's power-off.
	latched bool
}

func (r *ringPowerOff) note(at time.Time) {
	r.mu.Lock()
	r.at, r.latched = at, false
	r.mu.Unlock()
}

func (r *ringPowerOff) latch(at time.Time) {
	r.mu.Lock()
	if r.at.Equal(at) {
		r.latched = true
	}
	r.mu.Unlock()
}

// enterRingStandby is enterStandby for a standby read from the system log.
func (h *presetWsHandler) enterRingStandby(ev boxlog.PowerEvent) {
	before := time.Now()
	h.enterStandby()
	if h.standbyStopAfter != nil && h.standbyStopAfter(before) {
		h.ringOff.latch(ev.At)
	}
}

// powerKeySince reports whether the system log shows a person switching the
// speaker off after t. A speaker also goes to standby by itself when it cannot
// play the key that was just pressed, and that press must not be dropped for
// it, so the newest key pressed has to be POWER. On a speaker whose log names no
// keys the standby handler's own reading stands in.
func (h *presetWsHandler) powerKeySince(t time.Time) bool {
	h.ringOff.mu.Lock()
	at, latched := h.ringOff.at, h.ringOff.latched
	h.ringOff.mu.Unlock()
	if !at.After(t) {
		return false
	}
	if h.keyTrace != nil {
		if key, ok := h.keyTrace.LastPhysicalPress(); ok {
			return key.Name == "POWER" && at.Sub(key.At).Abs() < powerKeyStandbyWindow
		}
	}
	return latched
}

// pressOvertaken reports whether the user stopped the music or switched the
// speaker off after the press of key came in, on one of the ways that do not
// wait in the bus's queue.
func (h *presetWsHandler) pressOvertaken(key int, arrived time.Time) bool {
	by := ""
	switch {
	case h.appStoppedSince != nil && h.appStoppedSince(arrived):
		by = "stopped in the app"
	case h.switchedOffSince != nil && h.switchedOffSince(arrived):
		by = "switched off in the app"
	case h.powerKeySince(arrived):
		by = "switched off at the speaker"
	default:
		return false
	}
	h.logger.Info("preset press waited and was overtaken, not playing it",
		"key", key, "by", by, "waitedMs", time.Since(arrived).Milliseconds())
	return true
}
