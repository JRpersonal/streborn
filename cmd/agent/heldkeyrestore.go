// Putting a key of the speaker's back after STR refused the store on it.
//
// The refusal keeps STR's own store, not the speaker's list: the firmware has
// the playing item on the key before marge answers and leaves it there, with
// the address of the key it was started from (Portable and SoundTouch 10,
// 2027-01-02). Until the next reconcile the key would start that station. So
// the key is looked at once, shortly after, and written back when it differs.

package main

import (
	"strings"
	"time"

	"github.com/JRpersonal/streborn/internal/boxlog"
	"github.com/JRpersonal/streborn/internal/marge"
	"github.com/JRpersonal/streborn/internal/webui"
)

const (
	// heldKeyRestoreAfter is counted from the refused store. A swap the same
	// hold makes has written both keys by then.
	heldKeyRestoreAfter = 5 * time.Second
	// heldKeyEchoFor is how long the speaker may take to send the write back.
	heldKeyEchoFor = 10 * time.Second
)

// restoreRefusedKey looks after the key whose store item STR has just refused.
// A newer press or play calls it off, a write would break what starts; the
// reconcile repairs the key then.
func (h *holdSaver) restoreRefusedKey(item marge.HeldItem) {
	if h.restoreKey == nil || !strings.EqualFold(strings.TrimSpace(item.Source), "LOCAL_INTERNET_RADIO") {
		return
	}
	at := h.now()
	h.spawn(func() {
		h.sleep(heldKeyRestoreAfter)
		h.mu.Lock()
		p := h.press
		// On sm2 the line of the hold itself follows its store.
		late := p.slot == item.Slot && p.origin == boxlog.OriginStats && p.at.Sub(at) < holdPairWindow
		newer := p.at.After(at) && !late
		h.mu.Unlock()
		if newer || (h.userPlayedSince != nil && h.userPlayedSince(at)) {
			return
		}
		h.mu.Lock()
		h.restoredSlot, h.restoredAt = item.Slot, h.now()
		h.mu.Unlock()
		if h.restoreKey(item) {
			h.logger.Info("hold-to-store: the speaker had put the refused station on the key, the key's own preset is back on it",
				"slot", item.Slot, "refused", item.ItemName)
		}
	})
}

// restoreEcho reports whether a store of key slot is the speaker sending the
// write of restoreRefusedKey back. It is no save of the press before it.
func (h *holdSaver) restoreEcho(slot int) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.restoredSlot == slot && !h.press.at.After(h.restoredAt) && h.now().Sub(h.restoredAt) <= heldKeyEchoFor
}

// speakerKeyIsForeign reports whether the speaker's own list has a station on
// key slot that plays from elsewhere than the key's own address.
func speakerKeyIsForeign(boxHost string, slot int) bool {
	entries, err := fetchBoxPresetsFullFn(boxHost)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if e.Slot == slot {
			return isNativeRadioLocation(e.Location) && !webui.NativeLocationIsOwnSlotProxy(e.Location, slot)
		}
	}
	return false
}
