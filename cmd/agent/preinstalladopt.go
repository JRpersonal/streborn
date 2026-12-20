package main

// Service keys from the install's copy of the speaker's presets (#2124).
//
// When STR pairs a freshly installed speaker with its account, the firmware
// drops every key it holds, and it does not ask for the preset list again:
// STR's account answer carries no presets, so nothing brings a speaker-owned
// Deezer key back by itself (field test of #2662 on a Portable, 2026-12-20).
// Only a key STR writes back survives. STR already writes back the keys of a
// service the speaker plays with its own client (Deezer, Pandora,
// iHeartRadio; nativeslots.go), verbatim and only while the speaker offers
// the service. So on the first start after an install, the service keys of the
// install's copy go into STR's store as exactly those native presets, the same
// thing the speaker's own hold gesture records (holdstore.go). Every other
// speaker-owned key (TuneIn, a music library album) stays with the foreign
// preservation, which keeps it in the account's preset answer.
//
// Once only: a marker on NAND records the adoption, so a key the owner clears
// later is not brought back from the old copy on the next start.

import (
	"log/slog"
	"os"
	"path/filepath"

	"github.com/JRpersonal/streborn/internal/atomicfile"
	"github.com/JRpersonal/streborn/internal/boxsnapshot"
	"github.com/JRpersonal/streborn/internal/presets"
)

// preinstallAdoptedMarker is written once the service keys were taken over.
var preinstallAdoptedMarker = "/mnt/nv/streborn/preinstall-adopted"

// adoptPreinstallServiceKeys stores the native-service keys of the install's
// copy on the slots STR's store does not hold yet, and reports how many. It
// runs only while the store is empty (the first start after an install) and
// only once per speaker.
func adoptPreinstallServiceKeys(store *presets.Store, list []boxsnapshot.Preset, logger *slog.Logger) int {
	if _, err := os.Stat(preinstallAdoptedMarker); err == nil {
		return 0
	}
	if len(store.All()) > 0 {
		return 0
	}
	n := 0
	for _, p := range list {
		if !presets.IsBoxSlot(p.Slot) {
			continue
		}
		if _, have := store.Get(p.Slot); have {
			continue
		}
		cand, ok := presets.NewNativePreset(p.Slot, presets.NativeItem{
			Source:        p.Source,
			SourceAccount: p.SourceAccount,
			Location:      p.Location,
			ItemType:      p.Type,
			ItemName:      p.Name,
		}, p.Name)
		if !ok {
			continue
		}
		dup := false
		for _, other := range store.All() {
			if other.IsNative() && presets.SameNativeItem(other.Native, cand.Native) {
				dup = true
				break
			}
		}
		if dup {
			continue
		}
		if err := store.SetSlot(cand); err != nil {
			logger.Warn("preinstall: a service key of the install's copy could not be stored", "slot", p.Slot, "source", cand.Native.Source, "err", err)
			continue
		}
		logger.Info("preinstall: kept a service key of the speaker as a native preset, written back after STR pairs the speaker",
			"slot", p.Slot, "source", cand.Native.Source, "name", cand.Name)
		n++
	}
	_ = os.MkdirAll(filepath.Dir(preinstallAdoptedMarker), 0o755)
	if err := atomicfile.WriteFile(preinstallAdoptedMarker, []byte("1\n"), 0o644); err != nil {
		logger.Warn("preinstall: the adoption marker could not be written", "err", err)
	}
	return n
}
