// Pressing a preset key twice quickly plays the second row of presets (#1110).
//
// STR keeps twelve presets: slots 1..6 are the speaker's own keys, slots 7..12
// (the second row) live only in STR's store, and slot 6+n is "key n pressed
// twice". The speaker knows nothing about this. What it does give us, measured
// with a gabbo :8080 watcher on a Portable (taigan), an ST30 and an ST10 (sm2)
// on 2026-10-27:
//
//   - Every physical press of a preset key on a speaker that is not grouped
//     emits exactly one nowSelectionUpdated <preset id="N"> about 0.13 s
//     after the release, a re-press of the key that already plays included.
//     Double presses on the top keys arrived 151 to 322 ms apart.
//   - After each frame the speaker buffers and reaches PLAY 2 to 3 s later, so
//     switching to row 2 on the second frame happens before row 1 is heard.
//   - Inside a group (an ST10 member of a fixed group led by an ST30) every
//     single press emitted the frame for that key TWICE, about 350 ms apart.
//     So in a zone two frames prove nothing; only the key trace
//     (internal/boxlog: the IrDevice/ConsoleButtons lines, or the sm2
//     analytics line) can say whether a person pressed twice.
//
// So the rule is: a second frame for the same key within doublePressWindow of
// the first is a double press. Standalone that is enough. In a zone (or while
// STR does not know yet whether the speaker is in one) the key trace has to
// show two physical presses of that key; without such evidence the double
// press is off and row 1 plays exactly as it does today.
//
// A selection STR caused itself (its own `sys presetkey`, an item it handed to
// /select) never counts, neither as a first nor as a second press.
//
// The frames are measured by when they ARRIVED (boxws.FrameTime), never by when
// they are handled: on a speaker short of memory the second frame can wait
// seconds behind the first (#3016). The key trace is no stand-in for that time:
// its lines carry whole seconds only, so two lines one second apart can be two
// presses 0.1 s or 1.9 s apart.
//
// A single press is never delayed: row 1 starts on the first frame as it
// always has, and row 2 supersedes it on the second.

package main

import (
	"context"
	"fmt"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
	"github.com/JRpersonal/streborn/internal/boxwrites"
	"github.com/JRpersonal/streborn/internal/boxws"
	"github.com/JRpersonal/streborn/internal/oled"
	"github.com/JRpersonal/streborn/internal/presets"
	"github.com/JRpersonal/streborn/internal/recallintent"
)

const (
	// doublePressWindow is the longest gap between the two selection frames
	// of a double press. Measured double presses were 151 to 322 ms apart;
	// the firmware's hold-to-save gesture needs a key down for about 1.5 s,
	// so a window well under that never reads a hold as a double press.
	doublePressWindow = 700 * time.Millisecond
	// ownSelectionWindow is how long after STR pressed a key itself (or
	// handed the speaker an item) a selection frame is taken for that echo.
	ownSelectionWindow = 2 * time.Second
	// doublePressTraceLookback is how far before the first frame the key
	// trace is searched for the first press: the key goes down before the
	// release the frame follows, and a tap is well under this.
	doublePressTraceLookback = 800 * time.Millisecond
)

// doublePressTraceWait bounds how long a double press inside a group waits
// for the key trace to show the second press. The trace line was measured to
// trail its press by up to about a second on the Portable (keyTraceWait). A
// var so the tests can shorten it.
var doublePressTraceWait = keyTraceWait

// doublePressTracePoll is how often that wait looks at the trace.
var doublePressTracePoll = 100 * time.Millisecond

// doublePressDetector pairs selection frames into double presses. Zero value
// ready.
type doublePressDetector struct {
	mu sync.Mutex
	// key and at are the newest frame that can still become the first half
	// of a double press; armed is false once it was used or invalidated.
	key   int
	at    time.Time
	armed bool
}

// observe records a selection frame for key at t and reports whether it is the
// second half of a double press, and the gap to the first half. own frames
// (STR's own selections) disarm the detector and are never a second press.
func (d *doublePressDetector) observe(key int, t time.Time, own bool) (second bool, first time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if own {
		d.armed = false
		return false, time.Time{}
	}
	if d.armed && d.key == key && !t.Before(d.at) && t.Sub(d.at) <= doublePressWindow {
		// A third quick press starts a new pair rather than extending this one.
		d.armed = false
		return true, d.at
	}
	d.key, d.at, d.armed = key, t, true
	return false, time.Time{}
}

// Group state as the zone and pair frames report it.
const (
	groupUnknown int32 = iota
	groupAlone
	groupMember
)

// groupMembership remembers whether the speaker is in a zone or stereo pair,
// from the gabbo zone and group frames, seeded by one /getZone read per bus
// connect. Zero value: unknown.
type groupMembership struct {
	zone atomic.Int32
	pair atomic.Int32
}

// grouped reports whether the speaker is (or may be) grouped: true when a
// zone or a pair is known, and when the zone state is not known at all yet.
func (g *groupMembership) grouped() (grouped, known bool) {
	z, p := g.zone.Load(), g.pair.Load()
	if z == groupMember || p == groupMember {
		return true, true
	}
	if z == groupUnknown {
		return true, false
	}
	return false, true
}

func membership(in bool) int32 {
	if in {
		return groupMember
	}
	return groupAlone
}

// ownSelection reports whether a selection of key that arrived at at is the echo of
// STR's own doing: a key it pressed over the CLI (the first-press rescue, the
// box-preset play) or an item it handed to the speaker's /select (a native
// station or service recall).
func ownSelection(key int, at time.Time) bool {
	return boxwrites.OwnSelectionAt(key, at, ownSelectionWindow)
}

// doublePressPlan is what OnPresetSelected does with a frame.
type doublePressPlan int

const (
	// planSingle: an ordinary press, handled exactly as before row 2 existed.
	planSingle doublePressPlan = iota
	// planRow2: a confirmed double press with row 2 set; play row 2 now.
	planRow2
	// planConfirm: a possible double press inside a group; the key trace
	// decides between row 2 and an ordinary press.
	planConfirm
)

// planPress classifies a selection frame of key that arrived at t. row2 is the preset on
// the key's second-row slot when the frame is a second press and that slot is
// set; first is when the first half arrived.
func (h *presetWsHandler) planPress(key int, t time.Time) (plan doublePressPlan, row2 presets.Preset, first time.Time) {
	if !presets.IsBoxSlot(key) {
		return planSingle, presets.Preset{}, time.Time{}
	}
	second, first := h.doublePress.observe(key, t, h.isOwnSelection(key, t))
	if !second {
		return planSingle, presets.Preset{}, time.Time{}
	}
	slot := presets.Row2Slot(key)
	gapMs := t.Sub(first).Milliseconds()
	p, ok := h.store.Get(slot)
	if !ok {
		h.logger.Info("double press on key "+strconv.Itoa(key)+": row 2 slot "+strconv.Itoa(slot)+" empty, staying on row 1",
			"key", key, "slot", slot, "gapMs", gapMs)
		return planSingle, presets.Preset{}, time.Time{}
	}
	if grouped, known := h.group.grouped(); grouped {
		h.logger.Info("double press on key "+strconv.Itoa(key)+": speaker may be grouped, asking the key trace",
			"key", key, "slot", slot, "gapMs", gapMs, "zoneKnown", known)
		return planConfirm, p, first
	}
	return planRow2, p, first
}

// tracePresses counts the physical presses of key the key trace read from since up to
// until.
// Seam-aware for the tests; 0 when no trace runs on this speaker.
func (h *presetWsHandler) tracePresses(key int, since, until time.Time) int {
	if h.tracePressesFn != nil {
		return h.tracePressesFn(key, since, until)
	}
	if h.keyTrace == nil {
		return 0
	}
	return h.keyTrace.PhysicalPressesBetween("PRESET_"+strconv.Itoa(key), since, until)
}

// confirmDoublePress decides a possible double press inside a group from the
// key trace: two physical presses of the key mean the person pressed twice
// and row 2 plays; one means the second frame was the group's echo; none means
// this speaker gives no evidence, and the double press stays off. In both of
// the latter cases the second frame is then handled as the ordinary press it
// was before row 2 existed. Blocking; runs on its own goroutine.
//
// Only presses up to the second frame's arrival count, plus the time the trace
// may trail it. On a speaker short of memory this runs seconds late, and a
// single press made since would otherwise be taken for the second one.
func (h *presetWsHandler) confirmDoublePress(ctx context.Context, key int, first, pressAt time.Time, row2 presets.Preset, location, title string) {
	arrived := boxws.FrameTime(ctx, pressAt)
	since, until := first.Add(-doublePressTraceLookback), arrived.Add(keyTraceWait)
	deadline := time.Now().Add(doublePressTraceWait)
	n := h.tracePresses(key, since, until)
	for n < 2 && time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return
		case <-time.After(doublePressTracePoll):
		}
		n = h.tracePresses(key, since, until)
	}
	if n >= 2 {
		if h.pressOvertaken(key, arrived) {
			return
		}
		seq := h.pressSeq.Add(1)
		h.playRow2(row2PressContext(ctx, first), seq, key, row2, arrived.Sub(first), true, "key trace confirms two presses")
		return
	}
	if n == 1 {
		h.logger.Info("double press on key "+strconv.Itoa(key)+": ignored, group echo (the key trace shows one press)",
			"key", key, "slot", row2.Slot)
	} else {
		h.logger.Info("double press on key "+strconv.Itoa(key)+": ignored, group echo without trace",
			"key", key, "slot", row2.Slot)
	}
	h.ordinaryPress(ctx, pressAt, key, location, title, false)
}

// row2PressContext marks the recall of a double press's second row with when
// its first half arrived. Row 1's recall ran on that first half, and when it
// is no Spotify key it paused the engine to switch the speaker away; with the
// mark, the Spotify engine tells that pause from one the listener made, so a
// double press for the playlist that plays moves on to its next track like
// every re-press of a playing playlist (recallintent.WithPressSince).
func row2PressContext(ctx context.Context, first time.Time) context.Context {
	return recallintent.WithPressSince(ctx, first)
}

// playRow2 plays the second-row preset of key through the app's recall path,
// superseding the first press: seq was bumped for this press, so the first
// press's recall, verify, 1036 recovery and last-play record stand down, and
// the first-press rescue may no longer press key again. double is false for
// the single press of a key with nothing on row 1 (#1910), which plays its
// second row directly.
func (h *presetWsHandler) playRow2(ctx context.Context, seq uint64, key int, p presets.Preset, gap time.Duration, double bool, why string) {
	h.firstPress.cancel()
	// The second row replaces the start the first press's webhook waits on.
	h.takeover.release(settledByRow2)
	// The key now plays its row-2 slot: that is what a grab-back by the
	// speaker's own Bose Spotify gets replaced with (nativespotifyguard.go).
	if h.noteKeyPress != nil {
		h.noteKeyPress(p.Slot, boxws.FrameTime(ctx, time.Now()))
	}
	press := "single press"
	if double {
		press = "double press"
	}
	h.logger.Info(press+" on key "+strconv.Itoa(key)+" -> row 2 slot "+strconv.Itoa(p.Slot)+" '"+p.Name+"'",
		"key", key, "slot", p.Slot, "type", p.Type, "gapMs", gap.Milliseconds(), "why", why)
	showNotice(oled.PresetPlaying(key, "2x "+p.Name))
	if h.noteUserPlay != nil {
		h.noteUserPlay()
	}
	if h.playSlotFn == nil {
		h.logger.Warn(press+": no recall path wired, row 2 cannot play", "slot", p.Slot)
		return
	}
	if h.pressSeq.Load() != seq {
		h.logger.Info(press+" superseded by a newer press before row 2 started", "slot", p.Slot)
		return
	}
	playCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if _, err := h.playSlotFn(playCtx, p.Slot); err != nil {
		h.logger.Warn(press+": row 2 did not start", "key", key, "slot", p.Slot, "err", err)
	}
}

// placeholderPress reports whether a press of key landed on the placeholder
// the reconcile keeps on a key with nothing on row 1 (placeholderKeys): no
// row-1 preset in the store, the box's location in STR's own UPnP form (or
// none at all), and a second-row station or a per-key webhook behind the key.
// row2 is the key's second-row preset, nil when the key has only a webhook.
//
// A box location STR did not write (a speaker-cached Deezer or TuneIn key) or
// a native station is no placeholder: that key plays what it holds, exactly
// as before. Nor is an STR-form key with neither a second row nor a webhook:
// that is a key left over from a reinstall (#882), handled where it was.
func (h *presetWsHandler) placeholderPress(key int, location string) (row2 *presets.Preset, holder bool) {
	if !presets.IsBoxSlot(key) || h.store == nil {
		return nil, false
	}
	if _, ok := h.store.Get(key); ok {
		return nil, false
	}
	if location != "" && !ownBoxPresetLocRe.MatchString(location) {
		return nil, false
	}
	if p, ok := h.store.Get(presets.Row2Slot(key)); ok {
		return &p, true
	}
	if h.webhooks != nil {
		if _, ok := h.webhooks.Button(fmt.Sprintf("preset%d", key)); ok {
			return nil, true
		}
	}
	return nil, false
}

// row2SinglePress remembers the newest single press that played a key's
// second row because the key has nothing on row 1. Zero value ready.
type row2SinglePress struct {
	mu  sync.Mutex
	key int
	at  time.Time
}

// note records that the press of key at t started the key's second row.
func (r *row2SinglePress) note(key int, t time.Time) {
	r.mu.Lock()
	r.key, r.at = key, t
	r.mu.Unlock()
}

// startedBy reports whether the press of key at first already started the
// key's second row, i.e. the double press whose first half it was has
// nothing left to do.
func (r *row2SinglePress) startedBy(key int, first time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.key == key && !first.IsZero() && r.at.Equal(first)
}

// refreshGroupMembership reads the speaker's zone once, so the double-press
// detector knows the group state before the first zone frame arrives. Called
// on every bus (re)connect; a frame that arrives meanwhile is newer and wins.
func (h *presetWsHandler) refreshGroupMembership(ctx context.Context) {
	if h.boxHost == "" && h.zoneProbe == nil {
		return
	}
	probe := h.zoneProbe
	if probe == nil {
		probe = func(ctx context.Context) (bool, error) {
			z, err := boxapi.New(h.boxHost).GetZone(ctx)
			if err != nil {
				return false, err
			}
			return z.Master != "" || len(z.Members) > 0, nil
		}
	}
	rctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	before := h.group.zone.Load()
	in, err := probe(rctx)
	if err != nil {
		h.logger.Debug("double press: zone not readable, group state stays unknown", "err", err)
		return
	}
	h.group.zone.CompareAndSwap(before, membership(in))
}
