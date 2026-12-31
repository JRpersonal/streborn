package main

import (
	"context"
	"encoding/xml"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
	"github.com/JRpersonal/streborn/internal/boxcli"
	"github.com/JRpersonal/streborn/internal/presets"
	"github.com/JRpersonal/streborn/internal/streamproxy"
	"github.com/JRpersonal/streborn/internal/webui"
)

// Native presets: storing a slot as a LOCAL_INTERNET_RADIO station rather than
// a UPnP stream, so the speaker can activate its own hardware key.
//
// Measured on an ST10 (FW 27.0.6, 2026-08-02): a UPNP preset makes the box
// answer its OWN key press with 1036 UNABLE_TO_PROCESS_NOT_LOGGED_IN /
// UpnpRcvdContentItemInWrongState, then flap UPNP -> INVALID_SOURCE -> UPNP,
// and only STR's recovery (clear the transport, push again, verify) gets audio
// out, about eight seconds after the press. The same station stored as a
// native radio item plays in about two seconds and logs nothing, because the
// firmware accepts it.
//
// The cause is not a login. UPNP is the box's local MediaRenderer and reports
// status="UNAVAILABLE" in GET /sources even WHILE it is the actively playing
// source, so the firmware's availability check can never pass. Registering
// UPNP in the emulated account does not change that (tried, no effect) and is
// actively wrong: it is a device-local slot the firmware answers with
// INVALID_SOURCE.
//
// Every preset STR stores is already an HTTP URL on our own stream proxy -
// radio, playlist queues and Spotify alike - so the conversion is uniform and
// needs no per-type handling: the same URL simply travels inside an orion
// station descriptor instead of a UPnP ContentItem.
//
// This migrates the installed base without asking anything of anyone: the next
// preset sync after an agent update rewrites the slots in place. It is gated on
// the box actually reporting the radio source as registered, and falls back to
// the UPnP form otherwise, so a speaker where the emulated account did not take
// keeps exactly the behaviour it has today.

const nativeReadyTTL = 2 * time.Minute

var nativeReady struct {
	sync.Mutex
	checked time.Time
	ok      bool
	// disabled latches native presets off for the rest of this agent run once
	// the box has proven it will not store them. The failure mode is silent
	// (the CLI reports success and the slot stays empty), so something has to
	// stop the agent retrying a write that never lands.
	disabled bool
	why      string
	// failures counts CONSECUTIVE sweeps whose native writes did not land.
	// Latching on the first one was wrong: measured on an ST10 (2026-08-03),
	// six seconds after a reboot three of six slots silently failed to store,
	// which permanently disabled native presets for that whole agent run even
	// though the box was fine moments later. The firmware is documented as
	// accepting GET /presets while still rejecting writes for a while after
	// boot, so a single miss is a timing artefact, not a verdict. Nothing is
	// at risk while we retry: every sweep that finds a native slot the box
	// cannot take puts it straight back on the UPnP form, so the hardware keys
	// keep working throughout.
	failures int
	// disabledAt is when the latch went on. A latch that never comes off needs
	// a reboot to clear, and two field bundles showed exactly what that costs:
	// the fallback is only better than native if the fallback WORKS, and on
	// those two speakers it did not (one answered 1036 to every recall, the
	// other 404 to every UPnP push, from install day). Both owners lost all six
	// keys, one for two days and one for a week, on speakers whose native form
	// had been fine. So the latch is a timeout now, not a verdict.
	disabledAt time.Time
}

// nativeFailureBudget is how many consecutive sweeps may fail to store a native
// preset before the agent stops trying for this run.
const nativeFailureBudget = 3

// disableNativePresets latches the native preset form off after the box was
// measured to ignore it, so the next sweep restores the UPnP form and the
// hardware keys work again.
func disableNativePresets(reason string) {
	nativeReady.Lock()
	already := nativeReady.disabled
	nativeReady.failures++
	n := nativeReady.failures
	if n >= nativeFailureBudget {
		nativeReady.disabled = true
		nativeReady.why = reason
		nativeReady.disabledAt = nativeNow()
	}
	nativeReady.Unlock()
	l := nativeLogger()
	if l == nil || already {
		return
	}
	if n >= nativeFailureBudget {
		l.Warn("native presets: the box keeps accepting the command without storing it, falling back to UPnP presets for this run so the hardware keys keep working",
			"reason", reason, "consecutiveFailures", n)
		return
	}
	// Not a verdict yet: right after a boot the firmware accepts preset writes
	// it does not actually keep. Say so, and retry on the next sweep.
	l.Warn("native presets: a native write did not land, retrying on the next sweep (the slots are on the UPnP form meanwhile, so the keys work)",
		"reason", reason, "attempt", n, "of", nativeFailureBudget)
}

// nativeDropBudget is how many times the box may abandon a native station it
// just accepted before the agent stops storing presets that way on this
// speaker.
const nativeDropBudget = 4

// nativeDropOwnMissWindow is how recently our own stream proxy must have
// refused a slot for the drop that follows to be read as our fault rather than
// the speaker's. The chain is sub-second in the field (404 at 07:25:00.651,
// source back to INVALID_SOURCE at 07:25:01.396); a speaker that genuinely
// abandons a station it accepted does so after playing, with no refusal of ours
// in front of it.
const nativeDropOwnMissWindow = 10 * time.Second

// lastSlotMiss is the proxy's own record of the last slot it could not serve,
// as a variable so a test can say "we refused one 200 ms ago" without standing
// up a proxy and a preset store to make it happen.
var lastSlotMiss = streamproxy.LastSlotMiss

// nothingDelivered is the proxy's record of a station it is serving for which
// not one byte has ever arrived. Same shape as lastSlotMiss, and a variable
// for the same reason.
var nothingDelivered = streamproxy.NothingDeliveredYet

// nativeDropWindow is how far back a drop still counts. Without it the counter
// only ever grows, so four drops spread over a week read the same as four in a
// minute and latch the speaker just as hard. "Repeatedly abandoned a station it
// had accepted" has to mean repeatedly, and a speaker that drops once a day is
// not the storm this budget was measured against (twelve presses, twelve drops,
// SoundTouch 20, v0.9.30).
const nativeDropWindow = 30 * time.Minute

var nativeDrops struct {
	sync.Mutex
	at []time.Time
}

// resetNativeDrops clears the drop history, so a speaker coming off a latch
// starts with a full budget instead of latching again on its first stumble.
func resetNativeDrops() {
	nativeDrops.Lock()
	nativeDrops.at = nil
	nativeDrops.Unlock()
}

// noteNativeStreamDropped records the box leaving a native station on its own.
//
// This is the playback-side counterpart to the write-side latch. A speaker can
// accept the native preset perfectly and then refuse to KEEP it: measured on a
// SoundTouch 20 (2nd generation, v0.9.30), all twelve native presses ended in
// the box abandoning the station within seconds, rescued only by STR's re-push,
// while the same build on the owner's ST30 dropped once in eight presses. The
// write-side latch saw nothing, because the writes were fine.
//
// After a few drops the speaker is put back on the UPnP form, which works there.
// A slower path is a far better outcome than a station that keeps falling over.
func noteNativeStreamDropped() {
	// A station the box abandoned because OUR OWN proxy refused the fetch is not
	// evidence about the box. Three grouped SoundTouch 10s on 2026-09-13 spent
	// four presses on a slot the group master did not have; the master's proxy
	// 404ed each one, the box left the station each time, and the fourth strike
	// latched every slot on that speaker onto the slower form for good. The
	// speaker had done nothing wrong. Same reasoning as nativeDropIsOurOwnWrite
	// on the write side.
	if slot, ago, ok := lastSlotMiss(); ok && ago < nativeDropOwnMissWindow {
		if l := nativeLogger(); l != nil {
			l.Info("native presets: the station was dropped after our own proxy refused the fetch, not counting it against the speaker",
				"slot", slot, "ago", ago.Round(time.Millisecond))
		}
		return
	}
	// And a station that never produced a byte is not evidence about the box
	// either. The box gave up waiting on a fetch that never answered, which is
	// a fault somewhere upstream of the speaker: on a SoundTouch 20 whose own
	// resolver list made every lookup take ten seconds, about fifty attempts
	// produced no upstream response at all, and this latch read the resulting
	// drops as "the firmware rejects native stations" and moved four slots onto
	// the slower form for good (2026-09-27).
	//
	// Moving them cannot help: the failure is upstream of BOTH forms, so the
	// downgrade buys nothing and costs the speaker its native radio source,
	// which also makes its now-playing report isPresetable=false. The latch is
	// for a speaker that abandons audio it was actually given.
	if since, ok := nothingDelivered(); ok {
		if l := nativeLogger(); l != nil {
			l.Info("native presets: the station was dropped without a single byte ever arriving, so this is not the speaker refusing it",
				"waitingFor", since.Round(time.Second))
		}
		return
	}
	now := nativeNow()
	nativeDrops.Lock()
	kept := nativeDrops.at[:0]
	for _, t := range nativeDrops.at {
		if now.Sub(t) < nativeDropWindow {
			kept = append(kept, t)
		}
	}
	nativeDrops.at = append(kept, now)
	n := len(nativeDrops.at)
	nativeDrops.Unlock()
	if n < nativeDropBudget {
		return
	}
	if disabled, _ := nativePresetsDisabled(); disabled {
		return
	}
	if l := nativeLogger(); l != nil {
		l.Warn("native presets: this speaker keeps dropping the station it just started, switching its presets back to the slower form that works here",
			"drops", n)
	}
	// Latch immediately: unlike a lost write, this is not a boot-window
	// artefact that a retry fixes. The next reconcile sweep then sees native
	// unavailable and rewrites every slot in the UPnP form.
	forceDisableNativePresets("box repeatedly abandoned a native station it had accepted")
}

// forceDisableNativePresets latches native presets off at once, for evidence
// that does not improve on a retry.
func forceDisableNativePresets(reason string) {
	nativeReady.Lock()
	nativeReady.disabled = true
	nativeReady.why = reason
	nativeReady.disabledAt = nativeNow()
	nativeReady.Unlock()
}

// nativeLatchCoolOff is how long a latch stands before the native form is tried
// again.
//
// The latch was written as "off for this run", on the assumption that the UPnP
// fallback keeps the hardware keys working. That assumption failed in the field
// on two speakers at once, and when it fails the owner has no working keys at
// all until the agent is restarted. An hour bounds that to an hour. If the
// speaker really does keep abandoning stations, it earns its latch back after
// the next four drops, and a station that falls over and is re-pushed is a far
// better state than six keys that do nothing.
const nativeLatchCoolOff = time.Hour

// nativeNow is the clock, as a variable so the latch tests do not have to sleep.
var nativeNow = time.Now

// expireNativeLatchLocked lifts a latch that has stood longer than the cool-off
// and gives the speaker a clean slate: a fresh write budget, a fresh drop
// budget, and a re-probe of the source registration. Caller holds nativeReady.
func expireNativeLatchLocked() {
	if !nativeReady.disabled || nativeReady.disabledAt.IsZero() {
		return
	}
	if nativeNow().Sub(nativeReady.disabledAt) < nativeLatchCoolOff {
		return
	}
	was := nativeReady.why
	nativeReady.disabled = false
	nativeReady.why = ""
	nativeReady.disabledAt = time.Time{}
	nativeReady.failures = 0
	// Re-probe: the verdict that put the slots on the slower form is stale now.
	nativeReady.checked = time.Time{}
	resetNativeDrops()
	if l := nativeLogger(); l != nil {
		l.Info("native presets: the fallback has had its hour, trying the native form again",
			"coolOff", nativeLatchCoolOff, "latchedBecause", was)
	}
}

// noteNativeWriteLanded records a sweep whose native writes stuck, clearing the
// consecutive-failure count so an early-boot miss cannot accumulate across an
// otherwise healthy run.
func noteNativeWriteLanded() {
	nativeReady.Lock()
	nativeReady.failures = 0
	nativeReady.Unlock()
}

// nativePresetsDisabled reports the latch state, for diagnostics.
func nativePresetsDisabled() (bool, string) {
	nativeReady.Lock()
	defer nativeReady.Unlock()
	expireNativeLatchLocked()
	return nativeReady.disabled, nativeReady.why
}

// nativePresetStatus is the /api/debug/state section that says, per speaker,
// whether the hardware keys run on the native path or still need the recovery
// machinery.
//
// This exists to answer one question with evidence rather than opinion: when
// can the 1036 recovery code be deleted? That is only safe once field bundles
// show the fallback never firing on any chassis, and nothing in a bundle says
// that today. Read-only, cheap, and it makes every incoming bundle a data point.
func nativePresetStatus(boxHost string) any {
	nativeReady.Lock()
	disabled, why, fails, ok, checked := nativeReady.disabled, nativeReady.why,
		nativeReady.failures, nativeReady.ok, nativeReady.checked
	nativeReady.Unlock()

	st := map[string]any{
		"sourceRegistered":    ok,
		"latchedOff":          disabled,
		"consecutiveFailures": fails,
	}
	if why != "" {
		st["latchReason"] = why
	}
	if !checked.IsZero() {
		st["lastCheck"] = checked.Format(time.RFC3339)
	}
	// The form each slot is ACTUALLY stored in on the box, which is the number
	// that decides whether the recovery paths are still load-bearing.
	if locs, err := fetchBoxPresets(boxHost); err == nil {
		native, upnp := 0, 0
		for _, loc := range locs {
			if isNativeRadioLocation(loc) {
				native++
			} else {
				upnp++
			}
		}
		st["slotsNative"] = native
		st["slotsUPnP"] = upnp
	}
	return st
}

// nativeRadioReady reports whether the box has LOCAL_INTERNET_RADIO registered
// and READY, which is the precondition for storing native presets. The answer
// is cached: this is consulted once per preset slot in a sync sweep, and the
// box only changes it at boot or re-association.
func nativeRadioReady(ctx context.Context, boxHost string) bool {
	nativeReady.Lock()
	defer nativeReady.Unlock()
	if nativeReady.disabled {
		return false
	}
	if !nativeReady.checked.IsZero() && time.Since(nativeReady.checked) < nativeReadyTTL {
		return nativeReady.ok
	}
	was, first := nativeReady.ok, nativeReady.checked.IsZero()
	nativeReady.checked = time.Now()
	nativeReady.ok = probeNativeRadioReady(ctx, boxHost)
	// A silent verdict here is unauditable from a diagnostic bundle: it decides
	// whether every hardware key on this box costs a recovery round or not, and
	// a bundle that only shows UPnP presets cannot say whether the box refused
	// the radio source or the agent never asked. Log every change, and the
	// first answer either way.
	if l := nativeLogger(); l != nil && (first || was != nativeReady.ok) {
		if nativeReady.ok {
			l.Info("native presets: the box has LOCAL_INTERNET_RADIO registered, storing hardware presets natively")
		} else {
			l.Warn("native presets: the box does NOT report LOCAL_INTERNET_RADIO as READY, keeping the UPnP preset form (hardware keys stay on the recovery path)")
		}
	}
	return nativeReady.ok
}

// nativeReadyLogger is set once at agent start. A package-level logger keeps
// nativePresetLocation callable from the three preset-sync sites without
// threading a logger through each of them.
//
// Atomic because "at agent start" is wireLate, and by then the preset
// reconcile and the initial sync (started in buildMedia) are already running
// and read it on every readiness verdict and every lost native write. Read it
// through nativeLogger.
var nativeReadyLogger atomic.Pointer[slog.Logger]

// setNativeReadyLogger wires the logger used for the native-preset verdict.
func setNativeReadyLogger(l *slog.Logger) { nativeReadyLogger.Store(l) }

// nativeLogger is the wired logger, nil until setNativeReadyLogger ran.
func nativeLogger() *slog.Logger { return nativeReadyLogger.Load() }

// invalidateNativeRadioReady drops the cached verdict so the next preset sync
// re-probes. Called when the box re-associates, since that is when the source
// registration changes.
func invalidateNativeRadioReady() {
	nativeReady.Lock()
	nativeReady.checked = time.Time{}
	nativeReady.Unlock()
}

func probeNativeRadioReady(ctx context.Context, boxHost string) bool {
	if boxHost == "" {
		return false
	}
	c, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	body, err := boxapi.New(boxHost).GetRaw(c, "/sources")
	if err != nil {
		return false
	}
	var doc struct {
		Items []struct {
			Source string `xml:"source,attr"`
			Status string `xml:"status,attr"`
		} `xml:"sourceItem"`
	}
	if err := xml.Unmarshal(body, &doc); err != nil {
		return false
	}
	for _, it := range doc.Items {
		if strings.EqualFold(it.Source, "LOCAL_INTERNET_RADIO") &&
			strings.EqualFold(it.Status, "READY") {
			return true
		}
	}
	return false
}

// nativeRetryWait is the pause before the single re-write of a slot that did not
// land. Measured on an ST10: the first native writes of the first sweep after a
// boot vanish while the same command succeeds a second or two later, so the
// wait is deliberately short - the goal is to ride out a settling
// firmware, not to hammer it.
var nativeRetryWait = 1 * time.Second

// verifyNativeWrites reads the slots back and re-writes the native ones that
// did not land, returning the slots that never made it.
//
// One readback covers the whole batch, so a healthy sweep costs a single extra
// HTTP call; only a sweep that actually lost something pays for retries. That
// matters because the Bose firmware app cannot sustain a high request rate on
// some chassis, which is why this does not verify slot by slot.
//
// stillWanted is asked before every re-write (nil = always). The specs are a
// snapshot from the start of the sweep, and the owner can delete or replace a
// key in the app while it runs: re-writing the snapshot then brought a deleted
// key back on the box, and the firmware's echo of that stale write was
// refused by the preset keeper and reported as a failed long press (#1217).
func verifyNativeWrites(boxHost string, specs []boxcli.PresetSpec, stillWanted func(slot int, spec boxcli.PresetSpec) bool, logger *slog.Logger) []int {
	pending := map[int]boxcli.PresetSpec{}
	for _, s := range specs {
		if s.NativeLocation != "" {
			pending[s.Slot] = s
		}
	}
	if len(pending) == 0 {
		return nil
	}

	missingNow := func() []int {
		after, err := fetchBoxPresets(boxHost)
		if err != nil {
			return nil // cannot tell; treat as "no evidence of loss"
		}
		var out []int
		for slot := range pending {
			if loc, ok := after[slot]; !ok || !isNativeRadioLocation(loc) {
				out = append(out, slot)
			}
		}
		sort.Ints(out)
		return out
	}

	lost := missingNow()
	if len(lost) == 0 {
		return nil
	}
	// A native write that did not land leaves the slot EMPTY, not on its old
	// value, so every one of these slots is a dead hardware key right now. That
	// is why this retries once, quickly, and then stops: measured across four
	// reboots on an ST10, a single re-write after one second recovered every
	// loss (always slots 2 and 3, the first two in the write order). Waiting out
	// a longer backoff would only extend the window in which a key does nothing.
	logger.Info("preset write: some slots did not keep the native form, re-writing them once",
		"slots", lost)
	time.Sleep(nativeRetryWait)
	lost = keepStillWanted(lost, pending, stillWanted, logger)
	for _, slot := range lost {
		spec := pending[slot]
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		if err := boxcli.AddPresetNative(ctx, boxHost, slot, spec.Name, spec.NativeLocation); err != nil {
			logger.Warn("preset write: the box refused a native re-write", "slot", slot, "err", err)
		} else {
			noteKeyWritten(slot)
		}
		cancel()
		// Space the commands out: each one is its own TAP connection, and six
		// back-to-back connects is what the losing sweeps looked like.
		time.Sleep(boxcli.WriteGap)
	}
	if lost = missingNow(); len(lost) == 0 {
		logger.Info("preset write: every slot kept the native form after one re-write")
		return nil
	}

	// Still empty. Put the UPnP form in NOW rather than leaving dead keys while
	// the next sweep comes around: a key that costs a recovery round is far
	// better than one that does nothing. The next sweep sees a UPnP slot on a
	// box that can take native and tries the upgrade again, and the
	// consecutive-failure latch stops that repeating forever.
	if lost = keepStillWanted(lost, pending, stillWanted, logger); len(lost) == 0 {
		return nil
	}
	logger.Warn("preset write: slots still not stored, restoring the UPnP form so the keys are not dead",
		"slots", lost)
	for _, slot := range lost {
		spec := pending[slot]
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		if err := boxcli.AddPreset(ctx, boxHost, slot, spec.Name, spec.StreamURL); err != nil {
			logger.Warn("preset write: could not restore the UPnP form either", "slot", slot, "err", err)
		} else {
			noteKeyWritten(slot)
		}
		cancel()
		time.Sleep(boxcli.WriteGap)
	}
	return lost
}

// keepStillWanted drops the slots whose sweep snapshot no longer matches what
// the owner wants on that key, and forgets them from pending so a later
// readback does not count them as lost.
func keepStillWanted(slots []int, pending map[int]boxcli.PresetSpec, stillWanted func(int, boxcli.PresetSpec) bool, logger *slog.Logger) []int {
	if stillWanted == nil {
		return slots
	}
	out := slots[:0:0]
	for _, slot := range slots {
		if stillWanted(slot, pending[slot]) {
			out = append(out, slot)
			continue
		}
		logger.Info("preset write: slot changed in the store during the sweep, not re-writing the old snapshot",
			"slot", slot)
		delete(pending, slot)
	}
	return out
}

// specStillWanted reports whether the store still holds, on spec.Slot, the
// preset the spec was built from: same name, same box-side stream and the
// same native station location. A deleted or replaced key returns false.
func specStillWanted(store *presets.Store, spec boxcli.PresetSpec) bool {
	if store == nil {
		return true
	}
	p, ok := store.Get(spec.Slot)
	if !ok {
		return false
	}
	if p.Name != spec.Name || boxPresetURL(p) != spec.StreamURL {
		return false
	}
	if spec.NativeLocation != "" {
		if !nativeStorable(p) ||
			webui.OrionStationLocation(boxPresetURL(p), p.Name, p.Art) != spec.NativeLocation {
			return false
		}
	}
	return true
}

// wroteNative reports whether a sync batch contained at least one native
// slot, i.e. whether the readback below is worth an HTTP call.
func wroteNative(specs []boxcli.PresetSpec) bool {
	for _, s := range specs {
		if s.NativeLocation != "" {
			return true
		}
	}
	return false
}

// nativePresetLocation returns the orion station location for a preset, or ""
// when the slot must keep the UPnP form. The location is relative to the BMX
// service baseUrl on purpose: a full URL makes the firmware concatenate the
// two and resolve nothing.
func nativePresetLocation(ctx context.Context, boxHost string, p presets.Preset) string {
	if !nativeStorable(p) {
		return ""
	}
	if !nativeRadioReady(ctx, boxHost) {
		return ""
	}
	stream := boxPresetURL(p)
	if stream == "" {
		return ""
	}
	return webui.OrionStationLocation(stream, p.Name, p.Art)
}

// nativeStorable reports whether a preset may be stored on the native radio
// source.
//
// Spotify presets may NOT, and the reason is the very property that makes the
// native form good for radio: the box activates it entirely by itself, so STR
// stands back and does not run its recall path. A radio stream needs nothing
// more than that. A Spotify preset does: something has to tell the local
// Spotify engine WHICH playlist to load, and that only happens on STR's recall
// path. Stored natively, the box would faithfully play the Spotify proxy URL
// and get whatever the engine happened to be playing before - or silence.
//
// Everything else STR stores (radio stations and play queues) is a plain
// stream from the box's point of view and converts cleanly.
//
// A native-service preset (Pandora, iHeartRadio) is not one either: it already
// IS the speaker's own item and has no stream STR could describe.
func nativeStorable(p presets.Preset) bool {
	typ := strings.TrimSpace(p.Type)
	return !strings.EqualFold(typ, "spotify") && !strings.EqualFold(typ, presets.TypeNative)
}
