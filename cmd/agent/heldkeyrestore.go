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
	"github.com/JRpersonal/streborn/internal/boxurl"
	"github.com/JRpersonal/streborn/internal/marge"
	"github.com/JRpersonal/streborn/internal/presets"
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
	if h.restoreKeys == nil || !strings.EqualFold(strings.TrimSpace(item.Source), "LOCAL_INTERNET_RADIO") {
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
		if keys := h.restoreKeys(item); len(keys) > 0 {
			h.logger.Info("hold-to-store: the speaker had put the refused station on the key, wrote the keys' own presets to it, its list is not read back",
				"slot", item.Slot, "written", keys, "refused", item.ItemName)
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

// speakerKeyRestorer returns holdSaver.restoreKeys: it reads the speaker's list
// once and has write put back each key the refused store left wrong.
func speakerKeyRestorer(boxHost string, store *presets.Store, write func(slot int, source, location string) bool) func(marge.HeldItem) []int {
	return func(item marge.HeldItem) (written []int) {
		for _, slot := range speakerKeysToRestore(boxHost, store, item) {
			if write(slot, item.Source, item.Location) {
				written = append(written, slot)
			}
		}
		return written
	}
}

// speakerKeysToRestore lists the keys the refused store of item left wrong on
// the speaker: the held one while it has a station from elsewhere than its own
// address, or another station's name than the store (the station was started
// from this key and has moved since), and the one the station was started from
// when it is gone. The speaker keeps an item on one key only, so it takes it
// off that one.
func speakerKeysToRestore(boxHost string, store *presets.Store, item marge.HeldItem) []int {
	entries, err := fetchBoxPresetsFullFn(boxHost)
	if err != nil || len(entries) == 0 {
		return nil
	}
	var keys []int
	st, _ := webui.DecodeNativeStation(item.Location)
	gone := st.ProxySlot
	for _, e := range entries {
		if e.Slot == item.Slot && isNativeRadioLocation(e.Location) {
			p, ok := store.Get(e.Slot)
			own := webui.OrionStationLocation(boxurl.StreamSlot(e.Slot), p.Name, "")
			if !webui.NativeLocationIsOwnSlotProxy(e.Location, e.Slot) ||
				(ok && !webui.NativeLocationsNameSameStation(e.Location, own)) {
				keys = append(keys, e.Slot)
			}
		}
		if e.Slot == gone {
			gone = 0
		}
	}
	if presets.IsBoxSlot(gone) {
		keys = append(keys, gone)
	}
	return keys
}
