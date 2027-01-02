// A held key whose station already sits on another key, while the speaker plays
// the station by itself.
//
// The speaker's own store of the key is refused in every such case
// (holdstore.go): nothing at that point proves a hold. Key syncs and STR's own
// writes come in the same way, and on the sm2 SoundTouch 10 the key's line in
// the log follows the store. The refusal leaves the speaker's list as it was.
// The keeper leaves a note here instead, and the hold saver swaps the two keys
// when it has confirmed the hold by all its own checks (confirmAndSave). One
// press swaps at most once.

package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/JRpersonal/streborn/internal/boxlog"
	"github.com/JRpersonal/streborn/internal/marge"
	"github.com/JRpersonal/streborn/internal/oled"
	"github.com/JRpersonal/streborn/internal/presets"
	"github.com/JRpersonal/streborn/internal/webui"
)

// holdSwapSettle is how long after the refused store the swap writes its first
// key: the speaker is still ending its own store until then.
const holdSwapSettle = time.Second

// errHeldAlreadyHere refuses a store of what STR has already put on that key:
// the speaker names it by the key it was started from, and would overwrite the
// entry STR wrote. Nothing was lost, so it is no refused long press.
var errHeldAlreadyHere = fmt.Errorf("the key already holds what plays: %w", marge.ErrHeldStoreHandled)

// heldSwap is a refused store that a confirmed hold turns into a swap.
type heldSwap struct {
	slot int
	// held is the preset the speaker plays, on the key it sits on.
	held             presets.Preset
	source, location string
	at               time.Time
	// name is set once the keys were swapped.
	name string
}

// swapHeldFunc is webui.Server.SwapHeldKeys.
type swapHeldFunc func(ctx context.Context, slot int, held presets.Preset, source, location string) (webui.HoldSaved, error)

// noteDuplicate takes the keeper's refusal of item and reports whether the hold
// saver answers for it on the display.
func (h *holdSaver) noteDuplicate(item marge.HeldItem, err error) bool {
	var dup *alreadyOnKeyError
	if h.swapHeld == nil || !errors.As(err, &dup) || !dup.swap {
		return false
	}
	d := heldSwap{slot: item.Slot, held: dup.held, source: item.Source, location: item.Location, at: h.now()}
	h.mu.Lock()
	p := h.press
	if p.slot != d.slot || p.combo || d.at.Sub(p.at) > heldNoticeWindow || !p.used {
		// No hold of this key so far. Its line may still come (sm2).
		h.dup = d
		h.mu.Unlock()
		return false
	}
	if p.dupTaken {
		h.mu.Unlock()
		return true
	}
	if !p.decided {
		// confirmAndSave is under way and looks for it.
		h.dup = d
		h.mu.Unlock()
		return true
	}
	if !p.native {
		h.mu.Unlock()
		return false
	}
	h.press.dupTaken = true
	h.mu.Unlock()
	h.spawn(func() {
		ctx, cancel := context.WithTimeout(context.Background(), holdSaveBudget)
		defer cancel()
		saved, err := h.swapDuplicate(ctx, p, d)
		h.reportSave(p, p.at, saved, err)
	})
	return true
}

// takeDuplicate ends the decision about press p and hands over the refused
// store that belongs to it. native says the hold is good and the speaker plays
// a source of its own, so a store that comes later may still swap.
func (h *holdSaver) takeDuplicate(p holdPress, native bool) (heldSwap, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.press.seq != p.seq || h.press.dupTaken {
		return heldSwap{}, false
	}
	h.press.decided, h.press.native = true, native
	d := h.dup
	// The store comes at least firmwareHoldMin after the key went down. Only
	// sm2's analytics line may follow it.
	earliest := p.at
	if p.origin == boxlog.OriginStats {
		earliest = p.at.Add(-holdPairWindow)
	}
	if d.slot != p.slot || d.at.Before(earliest) {
		return heldSwap{}, false
	}
	h.dup = heldSwap{}
	h.press.dupTaken = true
	return d, true
}

// swapDuplicate swaps the keys for the confirmed hold p.
func (h *holdSaver) swapDuplicate(ctx context.Context, p holdPress, d heldSwap) (webui.HoldSaved, error) {
	if wait := d.at.Add(holdSwapSettle).Sub(h.now()); wait > 0 {
		h.sleep(wait)
	}
	h.mu.Lock()
	stale := h.press.seq != p.seq || h.press.combo
	h.mu.Unlock()
	refused := &webui.HoldSaveError{Code: "already-on-slot", OtherSlot: d.held.Slot, OtherName: d.held.Name}
	if stale || (h.userPlayedSince != nil && h.userPlayedSince(p.at)) {
		return webui.HoldSaved{}, refused
	}
	// Set before the keys are written: the speaker sends each write back to the
	// keeper while the swap still runs.
	d.name = d.held.Name
	h.mu.Lock()
	h.swapped = d
	h.mu.Unlock()
	saved, err := h.swapHeld(ctx, d.slot, d.held, d.source, d.location)
	if err != nil {
		h.mu.Lock()
		h.swapped = heldSwap{}
		h.mu.Unlock()
	}
	return saved, err
}

// swapHandled reports whether item is the store a swap has just answered, sent
// once more.
func (h *holdSaver) swapHandled(item marge.HeldItem, at time.Time) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.swapped.slot == item.Slot && h.swapped.source == item.Source &&
		h.swapped.location == item.Location && at.Sub(h.swapped.at) <= heldNoticeWindow
}

// swapAnnounced reports whether the display already says that key slot took
// over name in a swap: the speaker's echo of the write is no save of its own.
func (h *holdSaver) swapAnnounced(slot int, name string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.swapped.slot == slot && h.swapped.name == name && h.now().Sub(h.swapped.at) <= heldNoticeWindow
}

// duplicateStays ends press p without a swap. A refused store of it that the
// display has said nothing about yet is shown now.
func (h *holdSaver) duplicateStays(p holdPress) bool {
	d, ok := h.takeDuplicate(p, false)
	if ok {
		h.notify(oled.AlreadyOnKey(d.held.Slot))
	}
	return ok
}
