package main

// Foreign preset preservation.
//
// The box treats marge's /preset/list answer as the cloud's source of truth
// and REPLACES its own preset list with it on every re-onboarding. STR's
// answer used to contain only the STR store, so any slot the user still had
// from the Bose days - a Deezer Flow, a TuneIn station, a STORED_MUSIC album -
// silently fell out of the box's own list the next time the box re-read its
// cloud presets (field case 2026-08-17: the user edited STR slot 2, the box
// re-onboarded, and its Deezer slot 3 was gone, while the DEEZER source
// itself survived via the reflect-sources Path A).
//
// This store remembers the box's own presets that STR did NOT write, persisted
// on NAND, so marge can keep serving them alongside the STR slots and the
// firmware never sees a cloud answer that starves them out. Fed from the box's
// gabbo presetsUpdated frames (live) and from the boot-time :8090/presets seed
// read, i.e. from what the BOX says it has - not from the pre-takeover
// snapshot, which the app-side restore action already covers.

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"sync"

	"github.com/JRpersonal/streborn/internal/atomicfile"
	"github.com/JRpersonal/streborn/internal/boxsnapshot"
	"github.com/JRpersonal/streborn/internal/marge"
	"github.com/JRpersonal/streborn/internal/presets"
	"github.com/JRpersonal/streborn/internal/webui"
)

// foreignPreset is one box-owned preset slot STR did not write.
type foreignPreset struct {
	Slot          int    `json:"slot"`
	Source        string `json:"source"`
	Type          string `json:"type"`
	Location      string `json:"location"`
	SourceAccount string `json:"sourceAccount"`
	Name          string `json:"name"`
}

// foreignPresetStore persists the foreign slots across reboots. All values are
// stored UNESCAPED (plain text); escaping happens once, at serve time.
type foreignPresetStore struct {
	mu      sync.Mutex
	path    string
	logger  *slog.Logger
	entries map[int]foreignPreset
	// ownedByStore reports whether STR's own store holds the box item on this
	// slot (a native-service preset). Set once at agent start; nil means none.
	ownedByStore func(slot int, location string) bool
	// persisted is true when the NAND file existed at start: the store has
	// been fed before, so the install's pre-STR copy must not seed it again.
	persisted bool
}

func newForeignPresetStore(path string, logger *slog.Logger) *foreignPresetStore {
	s := &foreignPresetStore{path: path, logger: logger, entries: map[int]foreignPreset{}}
	data, err := os.ReadFile(path)
	if err != nil {
		return s
	}
	s.persisted = true
	var list []foreignPreset
	if err := json.Unmarshal(data, &list); err != nil {
		logger.Warn("foreign presets: persisted file unreadable, starting empty", "err", err)
		return s
	}
	for _, e := range list {
		if presets.IsBoxSlot(e.Slot) {
			s.entries[e.Slot] = e
		}
	}
	if len(s.entries) > 0 {
		logger.Info("foreign presets: loaded persisted box-owned slots", "count", len(s.entries))
	}
	return s
}

// isForeignBoxPreset reports whether a box preset was NOT written by STR: it
// carries a location that is neither STR's UPnP stream proxy nor a native
// orion radio form. isOwnBoxPresetLocation alone is not enough here: the box
// reports STR's own native slots with the RELATIVE "/station?data=" location
// (the baseUrl-relative form), which that strict predicate does not match, and
// preserving those would let a deleted STR preset resurrect itself as a
// "foreign" one. Old-cloud orion radio presets are excluded with them - they
// are the same station-descriptor shape, and the STR store, not this
// preservation, is the authority on radio slots. An empty location cannot be
// re-served and is skipped.
func isForeignBoxPreset(location string) bool {
	return location != "" && !isOwnBoxPresetLocation(location) && !isNativeRadioLocation(location)
}

// NoteBoxList ingests a box preset report (gabbo presetsUpdated frame or the
// boot seed read) and updates the foreign set from what the report says.
//
// A held foreign slot is dropped ONLY when the report assigns that slot to
// something else (the one gesture that exists: the slot was overwritten). A
// report that merely does not mention the slot keeps it: around a reboot or
// re-onboarding the box emits PARTIAL lists while it rebuilds its own store,
// and trusting one of those erased the memory this store exists to keep
// (field case 2026-08-24: the boot-window frame carried only the STR slots,
// the Deezer slot 3 fell out of the store and the next cloud re-read starved
// it off the box for good). The fully-empty firmware-wipe report is just the
// extreme partial list and is kept by the same rule.
func (s *foreignPresetStore) NoteBoxList(bps []webui.BoxPreset) {
	fresh := map[int]foreignPreset{}
	reported := map[int]bool{}
	for _, p := range bps {
		if !presets.IsBoxSlot(p.Slot) {
			continue
		}
		reported[p.Slot] = true
		loc := xmlEntityUnescape(p.Location)
		if !isForeignBoxPreset(loc) {
			continue
		}
		// A Pandora or iHeartRadio station STR's own store holds on this key
		// (a native preset) is STR's, not foreign: remembering it here would
		// bring it back through the marge answer after the user cleared the
		// key in the app.
		if s.ownedByStore != nil && s.ownedByStore(p.Slot, loc) {
			continue
		}
		fresh[p.Slot] = foreignPreset{
			Slot:          p.Slot,
			Source:        xmlEntityUnescape(p.Source),
			Type:          xmlEntityUnescape(p.Type),
			Location:      loc,
			SourceAccount: xmlEntityUnescape(p.SourceAccount),
			Name:          xmlEntityUnescape(p.Name),
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for slot, e := range s.entries {
		if !reported[slot] {
			fresh[slot] = e
		}
	}
	if reflect.DeepEqual(fresh, s.entries) {
		return // no change, no NAND write (presetsUpdated arrives in bursts)
	}
	s.entries = fresh
	s.persistLocked()
}

// SeedFromPreinstall feeds the store, once, from the presets the install read
// off the speaker before STR touched it (boxsnapshot.LoadPreinstall). It runs
// before marge answers anything, so the first preset list the firmware gets
// from the stand-in already carries the slots it owns (a Deezer key), instead
// of an empty answer it replaces its own list with (#2124: a Wireless Link
// Adapter lost every Deezer key on the first start after the install). Skipped
// when the store was ever persisted: from then on the box's own reports are
// the authority. The install's values are already entity-decoded.
func (s *foreignPresetStore) SeedFromPreinstall(list []boxsnapshot.Preset) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.persisted || len(s.entries) > 0 {
		return 0
	}
	for _, p := range list {
		if !presets.IsBoxSlot(p.Slot) || !isForeignBoxPreset(p.Location) {
			continue
		}
		if s.ownedByStore != nil && s.ownedByStore(p.Slot, p.Location) {
			continue
		}
		s.entries[p.Slot] = foreignPreset{
			Slot:          p.Slot,
			Source:        p.Source,
			Type:          p.Type,
			Location:      p.Location,
			SourceAccount: p.SourceAccount,
			Name:          p.Name,
		}
	}
	if len(s.entries) == 0 {
		return 0
	}
	s.persistLocked()
	s.persisted = true
	return len(s.entries)
}

func (s *foreignPresetStore) persistLocked() {
	list := make([]foreignPreset, 0, len(s.entries))
	for _, e := range s.entries {
		list = append(list, e)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Slot < list[j].Slot })
	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		s.logger.Warn("foreign presets: persist failed", "err", err)
		return
	}
	if err := atomicfile.WriteFile(s.path, data, 0o644); err != nil {
		s.logger.Warn("foreign presets: persist failed", "err", err)
		return
	}
	s.logger.Info("foreign presets: preserving box-owned slots in the marge preset answer", "count", len(list))
}

// MargePresets returns the foreign slots as marge presets, escaped for the
// verbatim preset renderer (see the marge.Preset escaping contract), skipping any slot in
// taken (the STR store owns those). Sorted by slot for a stable answer.
func (s *foreignPresetStore) MargePresets(taken map[int]bool) []marge.Preset {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]marge.Preset, 0, len(s.entries))
	for slot, e := range s.entries {
		if taken[slot] {
			continue
		}
		out = append(out, marge.Preset{
			ID:            e.Slot,
			Source:        margeXMLEscape(e.Source),
			Type:          margeXMLEscape(e.Type),
			Location:      margeXMLEscape(e.Location),
			SourceAccount: margeXMLEscape(e.SourceAccount),
			ItemName:      margeXMLEscape(e.Name),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// foreignHeldSlotsFn reports the keys whose speaker-owned preset STR
// preserves, for the reconcile's placeholder decision. The agent binds it to
// its store at start; nil-safe default for tests and early passes.
var foreignHeldSlotsFn = func() map[int]bool { return nil }

// HeldSlots is the set of keys this store preserves.
func (s *foreignPresetStore) HeldSlots() map[int]bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.entries) == 0 {
		return nil
	}
	out := make(map[int]bool, len(s.entries))
	for slot := range s.entries {
		out[slot] = true
	}
	return out
}

// DebugState is the /api/debug/state section: which box-owned slots STR is
// currently preserving, so a bundle answers "did STR know about the Deezer
// preset when the box dropped it" without SSH.
func (s *foreignPresetStore) DebugState() any {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := make([]foreignPreset, 0, len(s.entries))
	for _, e := range s.entries {
		list = append(list, e)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Slot < list[j].Slot })
	return map[string]any{"count": len(list), "slots": list}
}
