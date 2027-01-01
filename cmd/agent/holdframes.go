// A hold is judged from what the speaker said about the key, and the bus part
// of that (the tap's selection frame) can wait seconds behind another frame on
// a speaker short of memory (#3016). The key lines come from the system log and
// do not wait. Judged at once, the hold of a tap+hold looked like a plain hold
// and was saved over the key's own preset.

package main

import (
	"errors"
	"time"

	"github.com/JRpersonal/streborn/internal/oled"
)

const (
	// holdFramesMax bounds the wait for frames that are in but not handled.
	// What plays may have changed by then, so after it nothing is saved.
	holdFramesMax = 10 * time.Second
	// storeFramesMax is the same bound for the firmware's own store, whose
	// request waits for the answer.
	storeFramesMax = 4 * time.Second
	holdFramesPoll = 100 * time.Millisecond
)

// errHoldFramesWaiting refuses a store STR cannot judge yet. The firmware keeps
// its key as it was.
var errHoldFramesWaiting = errors.New("the speaker is too busy to tell whether the key was tapped before it was held, so the key keeps its preset")

// framesHandled waits until every frame that arrived up to until is handled, at
// most limit. false: one still waits.
func (h *holdSaver) framesHandled(until time.Time, limit time.Duration) bool {
	if h.framesWaiting == nil {
		return true
	}
	for waited := time.Duration(0); h.framesWaiting(until); waited += holdFramesPoll {
		if waited >= limit {
			return false
		}
		h.sleep(holdFramesPoll)
	}
	return true
}

// storeFramesHandled is framesHandled for the firmware's own store on slot at
// at. Only a store right after a person pressed that key waits: the speaker's
// own sync writes its keys through the same door.
func (h *holdSaver) storeFramesHandled(slot int, at time.Time) bool {
	return !h.recentPhysicalPress(slot, heldNoticeWindow) || h.framesHandled(at, storeFramesMax)
}

// tooBusyToSave ends a hold whose frames are still waiting after the limit.
func (h *holdSaver) tooBusyToSave(p holdPress) {
	h.logger.Info("hold-to-save: not saving, the speaker is too busy to tell a hold from a tap followed by a hold, the key keeps its preset",
		"slot", p.slot)
	h.notify(oled.NotSavedNow(p.slot))
}
