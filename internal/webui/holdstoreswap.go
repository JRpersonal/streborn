package webui

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/JRpersonal/streborn/internal/boxcli"
	"github.com/JRpersonal/streborn/internal/presets"
)

// Holding a preset key while the speaker plays a station by itself, and that
// station already sits on another key.
//
// The speaker stores such a station itself and asks marge to keep it
// (cmd/agent/holdstore.go). STR refuses that store and swaps the two keys here once the hold is
// confirmed (cmd/agent/holdswap.go): the same holdSwapKeys a held key uses for
// STR's own stream.

// SwapHeldKeys brings held, the preset on key held.Slot, over to key slot and
// gives that key what slot had. source and location are the item the speaker
// asked to store. Anything that no longer fits is an already-on-slot refusal
// and changes nothing.
func (s *Server) SwapHeldKeys(ctx context.Context, slot int, held presets.Preset, source, location string) (HoldSaved, error) {
	other := held.Slot
	if s.presets == nil || !presets.IsBoxSlot(slot) || !presets.ValidSlot(other) || slot == other {
		return HoldSaved{}, fmt.Errorf("invalid keys %d and %d", slot, other)
	}
	refuse := func(why string) (HoldSaved, error) {
		s.logger.Info("held key: not swapping, both keys stay as they are", "slot", slot, "otherSlot", other, "why", why)
		return HoldSaved{}, &HoldSaveError{Code: "already-on-slot", OtherSlot: other, OtherName: held.Name}
	}
	src, loc, ok := s.boxNowPlaying(ctx)
	if !ok {
		return refuse("the speaker's now-playing could not be read")
	}
	if !samePlayingItem(src, loc, source, location) {
		return refuse("the speaker no longer plays what it asked to store")
	}
	if cur, have := s.presets.Get(other); !have || !reflect.DeepEqual(cur, held) {
		return refuse("the other key changed meanwhile")
	}
	if _, have := s.presets.Get(slot); !have && !s.keyFreeOfForeignPreset(slot) {
		// What is on that key only the speaker knows, so it could not go to the
		// other one.
		return refuse("the held key has, or may have, a preset of the speaker's own")
	}
	kind := "stream"
	switch {
	case held.IsNative():
		kind = "native"
	case held.Type == presets.TypeQueue:
		kind = "queue"
	}
	saved, err := s.holdSwapKeys(ctx, slot, other, kind)
	if err == nil && kind == "queue" {
		s.NoteQueueSavedSlot(slot)
	}
	return saved, err
}

// RewriteSpeakerKey writes the station STR's store has on key slot onto the
// speaker again, after the speaker put the refused item (source, location) on
// it, and reports whether it sent the write; the speaker's list is not read
// back. Not on a group follower: its firmware refuses the write while the CLI
// answers OK. Only while the speaker still plays that item: into a standby the
// write would wake it, and another source could be interrupted. For the same
// reason only in the native radio form. Any other key is left to the reconcile.
func (s *Server) RewriteSpeakerKey(slot int, source, location string) bool {
	if s.presets == nil {
		return false
	}
	if follower, _ := s.GroupFollower(); follower {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	np, err := s.readBoxNow(ctx)
	if err != nil || np.Source != nativeRadioSource || np.PlayStatus == "BUFFERING_STATE" ||
		!samePlayingItem(np.Source, np.Location(), source, location) {
		return false
	}
	// Read after the question to the speaker: a save may have come meanwhile.
	p, ok := s.presets.Get(slot)
	if !ok || p.IsNative() || p.Type == "spotify" {
		return false
	}
	loc := s.nativePresetLocation(p.Name, boxPresetURL(slot, false), p.Art)
	if loc == "" {
		return false
	}
	write := s.addPresetNativeFn
	if write == nil {
		write = boxcli.AddPresetNative
	}
	if err := write(ctx, s.boxHost, slot, p.Name, loc); err != nil {
		s.logger.Warn("box preset sync failed", "slot", slot, "err", err)
		return false
	}
	return true
}

// samePlayingItem reports whether two items of the speaker's are the same one.
// A radio station's location may come bare or behind the adapter's address.
func samePlayingItem(srcA, locA, srcB, locB string) bool {
	if presets.NormalizeNativeSource(srcA) != presets.NormalizeNativeSource(srcB) {
		return false
	}
	locA, locB = strings.TrimSpace(locA), strings.TrimSpace(locB)
	if locA == locB {
		return locA != ""
	}
	a, okA := DecodeNativeStation(locA)
	b, okB := DecodeNativeStation(locB)
	return okA && okB && a.StreamURL == b.StreamURL && a.Name == b.Name
}

// keyFreeOfForeignPreset reports whether the speaker's own list is known and
// has nothing on key slot that STR did not put there.
func (s *Server) keyFreeOfForeignPreset(slot int) bool {
	s.boxPresetsMu.Lock()
	defer s.boxPresetsMu.Unlock()
	if !s.boxPresetsSeen {
		return false
	}
	for _, p := range s.boxPresets {
		if p.Slot == slot && !p.StrOrigin {
			return false
		}
	}
	return true
}

// PlayingKeyAfterMoves names the key that now holds what was started from the
// key location names, or 0 when it has not moved since.
func (s *Server) PlayingKeyAfterMoves(location string) int {
	if s.presets == nil {
		return 0
	}
	if n := s.swappedPlayingKey(location); n > 0 {
		return n
	}
	return s.movedPlayingKey(location)
}
