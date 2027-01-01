// Package boxwrites is the box-write ledger: a tiny counter of every write
// STR performs against the speaker's own firmware (AddPreset/RemovePreset key
// registrations, setMargeAccount re-onboardings, autonomous UPnP pushes),
// keyed by the box's playback source at write time.
//
// It exists because "who wrote to the box at 3am, and was it asleep" is the
// question every overnight preset-loss bundle needs answered and none could:
// writes reset the firmware's deep-standby countdown and re-onboardings wipe
// the hardware-key registrations, so the ledger makes the write pattern a
// one-grep fact instead of an archaeology project. Counters only, no I/O of
// its own; the agent emits one aggregated WARN per hour at most and serves
// the running totals as a debug-state section.
package boxwrites

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	mu     sync.Mutex
	hour   = map[string]int{} // reset by SnapshotReset (the hourly WARN)
	totals = map[string]int{} // since agent start (the debug section)
	// lastAt is when a KIND was last written, ignoring the source suffix. The
	// ledger was a pure counter until a speaker started being blamed for STR's
	// own writes: an AddPreset sweep makes the firmware activate UPNP and the
	// box leaves whatever it was playing, which the native-preset watchdog then
	// counted as "this speaker cannot keep a native station" (ST20, 2026-08-22,
	// a station recorded as lasting 188 ms). Enough of those strikes latch the
	// native path off for a user whose speaker was never at fault. Knowing WHEN
	// we last wrote is what lets a watchdog tell its own footprint apart.
	lastAt = map[string]time.Time{}
	// slotAt is when STR last wrote a preset slot on the box, per kind and
	// slot. The firmware echoes every AddPreset as a marge preset PUT, which
	// looks exactly like a long press on that key; the marge stub uses this to
	// tell its own echo apart from an owner's hold (#1217).
	slotAt = map[slotKey]stamps{}
)

type slotKey struct {
	kind string
	slot int
}

// Note records one write of the given kind (e.g. "addpreset", "setmarge",
// "upnp-resume") with the box's playback source at write time. Pass source ""
// when it is unknown; it is recorded as "unknown" so the gap itself is
// visible.
func Note(kind, source string) {
	NoteN(kind, source, 1)
}

// NoteN records n writes at once (a full AddPreset sweep counts every slot).
func NoteN(kind, source string, n int) {
	if n <= 0 {
		return
	}
	src := strings.TrimSpace(source)
	if src == "" {
		src = "unknown"
	}
	key := kind + "@" + src
	mu.Lock()
	hour[key] += n
	totals[key] += n
	lastAt[kind] = time.Now()
	mu.Unlock()
}

// WroteWithin reports whether a write of this kind happened in the last d.
// A watchdog that reacts to what the BOX did calls this to recognise its own
// side effect: the firmware activates UPNP on an AddPreset and abandons the
// current source, milliseconds later, with no way to tell that apart from the
// speaker failing on its own.
func WroteWithin(kind string, d time.Duration) bool {
	mu.Lock()
	defer mu.Unlock()
	t, ok := lastAt[kind]
	return ok && time.Since(t) < d
}

// stamps are the last few moments of one slotKey, newest last. An echo looked at
// late belongs to the command it answers, not to a newer one.
type stamps []time.Time

// stampsKept is how many are kept: more than STR sends inside an echo window.
const stampsKept = 8

func (s stamps) newest() time.Time {
	if len(s) == 0 {
		return time.Time{}
	}
	return s[len(s)-1]
}

func (s stamps) with(t time.Time) stamps {
	s = append(s, t)
	if n := len(s); n > stampsKept {
		s = append(s[:0], s[n-stampsKept:]...)
	}
	return s
}

// NoteSlot records that STR wrote the given preset slot just now (kind e.g.
// "addpreset"). It does not count towards the ledger totals: the caller's own
// Note/NoteN does that, this only remembers the moment per slot.
func NoteSlot(kind string, slot int) {
	mu.Lock()
	k := slotKey{kind, slot}
	slotAt[k] = slotAt[k].with(time.Now())
	mu.Unlock()
}

// SlotWrittenWithin reports whether STR wrote this slot (kind "addpreset")
// in the last d.
func SlotWrittenWithin(slot int, d time.Duration) bool {
	mu.Lock()
	defer mu.Unlock()
	return time.Since(slotAt[slotKey{"addpreset", slot}].newest()) < d
}

// PresetWrittenWithin reports whether STR wrote any preset key on the speaker
// in the last d: a re-sync sweep (NoteN "addpreset") or a single slot
// (NoteSlot "addpreset", which every AddPreset variant stamps, the native
// service keys included, while those do not count towards the sweep's
// lastAt). The firmware answers such a write with a source frame of its own,
// which a hook reacting to source changes must not read as a person choosing
// something.
func PresetWrittenWithin(d time.Duration) bool {
	mu.Lock()
	defer mu.Unlock()
	if t, ok := lastAt["addpreset"]; ok && time.Since(t) < d {
		return true
	}
	for k, t := range slotAt {
		if k.kind == "addpreset" && time.Since(t.newest()) < d {
			return true
		}
	}
	return false
}

// SlotNotedWithin reports whether NoteSlot(kind, slot) was called in the last
// d. The double-press detector asks it whether a preset selection the speaker
// just announced is the echo of STR's own command ("presetkey": a key STR
// pressed over the CLI; "select" with slot 0: an item STR handed to /select)
// rather than a person at the keys (#1110).
func SlotNotedWithin(kind string, slot int, d time.Duration) bool {
	mu.Lock()
	defer mu.Unlock()
	return time.Since(slotAt[slotKey{kind, slot}].newest()) < d
}

// OwnSelectionWithin reports whether a preset selection of key the speaker
// announces now is the echo of STR's own command in the last d: a key STR
// pressed over the CLI ("presetkey" for that key) or any item it handed to
// the speaker's /select ("select", slot 0). The firmware announces both
// exactly like a person at the keys.
func OwnSelectionWithin(key int, d time.Duration) bool {
	return SlotNotedWithin("presetkey", key, d) || SlotNotedWithin("select", 0, d)
}

// OwnSelectionAt is OwnSelectionWithin for a selection frame that arrived at at
// and is looked at later. Both commands are noted before they are sent, so a
// frame from before one is not its echo.
func OwnSelectionAt(key int, at time.Time, d time.Duration) bool {
	mu.Lock()
	defer mu.Unlock()
	for _, k := range []slotKey{{"presetkey", key}, {"select", 0}} {
		for _, t := range slotAt[k] {
			if !at.Before(t) && at.Sub(t) < d {
				return true
			}
		}
	}
	return false
}

// SnapshotReset returns the writes since the last call and starts a fresh
// window. Empty map = a write-free window (the healthy overnight state).
func SnapshotReset() map[string]int {
	mu.Lock()
	defer mu.Unlock()
	out := hour
	hour = map[string]int{}
	return out
}

// Totals returns a copy of the running totals since agent start.
func Totals() map[string]int {
	mu.Lock()
	defer mu.Unlock()
	out := make(map[string]int, len(totals))
	for k, v := range totals {
		out[k] = v
	}
	return out
}

// Format renders a counter map as a stable, compact one-line summary
// (sorted, "kind@source=n" space-separated) for the hourly WARN.
func Format(m map[string]int) string {
	if len(m) == 0 {
		return ""
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%d", k, m[k]))
	}
	return strings.Join(parts, " ")
}
