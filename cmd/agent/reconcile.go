// Preset reconciliation between the local store and the box, and the
// resync-ask scheduler that gates writes on box wakefulness.

package main

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
	"github.com/JRpersonal/streborn/internal/boxcli"
	"github.com/JRpersonal/streborn/internal/boxurl"
	"github.com/JRpersonal/streborn/internal/boxwrites"
	"github.com/JRpersonal/streborn/internal/dnsboot"
	"github.com/JRpersonal/streborn/internal/presets"
	"github.com/JRpersonal/streborn/internal/recent"
	"github.com/JRpersonal/streborn/internal/webhooks"
	"github.com/JRpersonal/streborn/internal/webui"
)

// webhookPlaceholderName is what a "webhook only" key shows on the box display.
// The slot has no station behind it, so the name is all the user ever sees of
// it; anything longer is truncated by the firmware anyway.
const webhookPlaceholderName = "Webhook"

// boxRowPresets returns the presets that belong on the speaker's own keys:
// row 1, slots 1..6. The second row (7..12, #1110) lives only in STR's store
// and is reached by a double press, so every pass that maps the store onto
// the speaker's preset list starts from this, never from store.All(): a
// row-2 slot counted as "missing on the box" would be re-written (and
// refused) on every pass, forever.
func boxRowPresets(all []presets.Preset) []presets.Preset {
	out := make([]presets.Preset, 0, len(all))
	for _, p := range all {
		if presets.IsBoxSlot(p.Slot) {
			out = append(out, p)
		}
	}
	return out
}

// keyPlaceholder is a placeholder preset the reconcile keeps on a speaker key
// that has no row-1 preset but still has to report its press.
type keyPlaceholder struct {
	slot int
	// playsRow2 is set when a single press of the key plays its second row:
	// the second-row slot holds a preset and no replace-mode webhook withholds
	// the single press's playback.
	playsRow2 bool
}

// name is what the box shows for the key. One with nothing on its single press
// but a station on its double press (#1910) carries that station's name, 11 to
// 66, for the moment before the station's own name takes over. Nothing reads
// the name back: a placeholder is known by its location and the store
// (placeholderKeys, stampLostBoxPresets). So the "2x" that earlier agents
// wrote stays valid on a speaker, and goes with the next forced full re-sync;
// it is never a reason to write.
func (k keyPlaceholder) name() string {
	if k.playsRow2 {
		return presets.KeyName(presets.Row2Slot(k.slot))
	}
	return webhookPlaceholderName
}

// placeholderKeys returns, ascending, the keys 1..6 that need a placeholder:
// no row-1 preset in the store, yet a press of the key must reach STR because
// the key's second row holds a preset (#1910) or an enabled per-key webhook of
// either mode is configured for it (#536). all is the WHOLE store, both rows.
//
// The reason is the same for all of them. An EMPTY preset key is refused by
// the speaker itself: it blinks orange and emits no presetSelectionUpdated
// frame at all, so OnPresetSelected, which fires the per-key webhook and
// detects the double press, never runs. Two reporters hit it with webhook-only
// keys (an ST10 on 2026-08-05, an ST20 and an ST30 on 2026-08-22) and in both
// bundles the agent log carries no press event whatsoever, while the box's
// WebSocket bus is plainly connected and delivering other frames. An ST300
// bundle (#1910, 2026-11-15) showed the same silence for a station saved only
// on a key's double press: the first press never arrived, so there was no
// second one to pair it with.
//
// The fix is to keep something in the slot so the firmware treats the key as
// assigned and reports the press. ordinaryPress then makes sure the
// placeholder itself is never played: a replace-mode key withholds playback
// as the mode promised, a key with a second row plays that row, and a key
// with only an additional-mode webhook just fires it.
//
// A key with a row-1 preset is never listed: its real preset already makes
// the speaker report the press, and a placeholder must never replace it.
func placeholderKeys(wh *webhooks.Store, all []presets.Preset) []keyPlaceholder {
	row1 := make(map[int]bool, len(all))
	row2 := make(map[int]bool, len(all))
	for _, p := range all {
		switch {
		case presets.IsBoxSlot(p.Slot):
			row1[p.Slot] = true
		case presets.IsRow2(p.Slot):
			row2[presets.KeyOf(p.Slot)] = true
		}
	}
	hooked := map[int]bool{}
	for _, slot := range wh.PresetSlots() {
		hooked[slot] = true
	}
	replace := map[int]bool{}
	for _, slot := range wh.ReplacePresetSlots() {
		replace[slot] = true
	}
	var out []keyPlaceholder
	for key := 1; key <= presets.BoxSlots; key++ {
		if row1[key] || (!row2[key] && !hooked[key]) {
			continue
		}
		// A replace-mode key stays a webhook key on its single press even
		// with a second row: that press withholds playback, and its double
		// press plays the second row as on any other key.
		out = append(out, keyPlaceholder{slot: key, playsRow2: row2[key] && !replace[key]})
	}
	return out
}

// placeholderSlots is placeholderKeys reduced to the slot numbers, for the
// passes that only need to know which keys STR claims.
func placeholderSlots(wh *webhooks.Store, all []presets.Preset) []int {
	keys := placeholderKeys(wh, all)
	if len(keys) == 0 {
		return nil
	}
	out := make([]int, 0, len(keys))
	for _, k := range keys {
		out = append(out, k.slot)
	}
	return out
}

// placeholderWrites decides which of the placeholder keys this pass writes,
// given the box's current locations per slot. A key the box already holds in
// STR's own UPnP form is left alone outside a forced full re-sync, so a
// placeholder costs one write, not one per pass.
//
// foreignHeld names the keys whose speaker-owned preset STR preserves
// (foreignpresets.go). Such a key is never given a placeholder, also while
// the speaker's list reads empty: right after STR re-asserts its account the
// speaker drops every key and takes the preserved preset back from the
// account answer a moment later, and a placeholder written into that gap
// replaced the speaker's own Deezer key for good (field test of #2662 on a
// Portable with a webhook on every key, 2026-12-20).
func placeholderWrites(keys []keyPlaceholder, boxLocs map[int]string, forceFull bool, foreignHeld map[int]bool) []boxcli.PresetSpec {
	var out []boxcli.PresetSpec
	for _, k := range keys {
		loc, onBox := boxLocs[k.slot]
		switch {
		case foreignHeld[k.slot] && (!onBox || !isOwnBoxPresetLocation(loc)):
			// The speaker's own preset belongs on this key (preserved by
			// STR); its press still reaches the webhook once it is back.
			continue
		case onBox && !isOwnBoxPresetLocation(loc):
			// A foreign entry (a box-cached Deezer or TuneIn preset) already
			// occupies the key, so the firmware reports the press and the
			// webhook is reached. Never overwrite what the user has there.
			continue
		case onBox && isNativeRadioLocation(loc):
			// A leftover native station from an earlier install: the firmware
			// plays that form ITSELF, so STR could neither withhold it (replace
			// mode) nor put the second row in its place. Rewrite it in the
			// UPnP form STR drives.
		case onBox && !forceFull:
			continue
		}
		// NativeLocation is deliberately left empty. A native slot is played by
		// the box without asking STR, so the one thing the placeholder has to
		// leave to STR, deciding what the press plays, would be impossible.
		out = append(out, boxcli.PresetSpec{
			Slot: k.slot, Name: k.name(), StreamURL: boxurl.StreamSlot(k.slot),
		})
	}
	return out
}

// resyncAsks is the resync-ask scheduler: the one place a full box-preset
// re-sync is asked for, rate-limited and handed to the reconcile loop. The
// askers (the gabbo handler's goroutines, autopair's paired hook, the
// reconcile's own passes) and the loop that consumes the ask run on different
// goroutines, so every field is atomic.
//
// One scheduler belongs to one reconciler. It is built before the loop starts
// and handed to every asker; nothing here is a package variable, so a test
// builds its own and cannot see another test's ask.
//
// ask flags one forced full box-preset re-sync for the periodic reconcile
// (the #342 dead-key self-heal). last rate-limits the routine requests so
// repeated thumbs presses cannot cause a re-sync storm; urgentLast is a
// SEPARATE, shorter budget for the deterministic wipe moments (a 1036 source
// rejection that says the speaker lost its Bose session, and the re-onboarding is when the
// firmware drops its key registrations) so a routine ask consumed minutes
// earlier cannot starve the heal that is actually needed now (field bundles
// 2026-07-22: five dead-key presses produced no resync because the boot-time
// ask had eaten the 10-minute budget).
type resyncAsks struct {
	ask        atomic.Bool
	last       atomic.Int64 // unix seconds of the last accepted routine request
	urgentLast atomic.Int64 // unix seconds of the last accepted urgent request
	// asker names the origin of the pending ask (thumb / 1036 / paired /
	// power-wake / standby-exit / reconnect), so the standby deferral WARN and
	// the forced-pass log say WHICH trigger wanted to write - the one fact
	// overnight field bundles could never answer.
	asker atomic.Value // string
	// standbyThumbLast tracks the previous standby-read thumb frame so a
	// repeat within a minute reads as a human retrying a dead key, not a
	// phantom frame. standbyOK grants that ask ONE execution despite a STANDBY
	// reading (the user is demonstrably at the box).
	standbyThumbLast atomic.Int64
	standbyOK        atomic.Bool
	// keysDead marks the pending ask as one that came with evidence that keys
	// are dead although /presets still lists them (askerExpectsDeadKeys). It
	// travels with the ask: consumed with it, dropped with it by the standby
	// deferral.
	keysDead atomic.Bool
	// deadKeyAt (unix nanos) is the newest press on a key the speaker lost
	// while STR's store holds it (deadkey.go, #1931). That press is the
	// listener's consent to leave the source that plays, so for
	// deadKeyConsentWindow a forced pass is not held on a source the
	// listener chose (deadKeyConsent). Nothing else sets it. deadKeyLast is
	// the dead-key ask's own budget (unix seconds).
	deadKeyAt   atomic.Int64
	deadKeyLast atomic.Int64
	// sourceChanges counts the source changes and standby exits the speaker
	// reported, so two looks at a playing station can tell whether it left
	// that station in between (reassertdrop.go).
	sourceChanges atomic.Int64
}

// deadKeyConsentWindow bounds how long a dead-key press lets a forced pass
// run on a source the listener chose. The reconcile wakes for an ask within
// ten seconds and a held pass retries every forcedPlayHoldRetry, so the pass
// that answers the press runs well inside it; a source the listener picks
// again later is protected as before.
const deadKeyConsentWindow = 2 * time.Minute

func newResyncAsks() *resyncAsks { return &resyncAsks{} }

// askerExpectsDeadKeys reports whether a re-sync asker comes with evidence that
// the hardware keys are dead while the speaker still LISTS them: a press that
// produced no selection frame (thumb, thumb-repeat, #342; dead-key, a press on
// a key STR's store holds and the speaker's list lacks, #1931), or the re-login and
// pairing moments that wipe the key registrations (1036, paired). For those
// the forced pass runs at its hold ceiling even into STR's own music, because
// the list cannot show what is wrong. Every other asker (refused-rewrite,
// missing-slots-held, 1036-wake, the firmware's own power-on resume answering
// STR's wake toggle, #2269; the wake and reconnect re-asks, the insurance pass) only
// runs at the ceiling when a key is actually missing from the list.
func askerExpectsDeadKeys(asker string) bool {
	switch asker {
	case "thumb", "thumb-repeat", "dead-key", "1036", "paired":
		return true
	}
	return false
}

// noteAsker records the asker of an ask that has just armed.
func (a *resyncAsks) noteAsker(asker string) {
	a.asker.Store(asker)
	if askerExpectsDeadKeys(asker) {
		a.keysDead.Store(true)
	}
}

// request asks for one forced full re-sync on the routine budget.
//
// The three methods the gabbo handler calls (request, requestUrgent,
// standbyThumbRepeat) accept a nil scheduler and then do nothing: a handler
// built without a reconciler has nobody to ask. The agent always wires one;
// only tests of unrelated handler paths leave it out.
func (a *resyncAsks) request(logger *slog.Logger, asker string) {
	if a == nil {
		return
	}
	const minGapSec = 2 * 60
	now := time.Now().Unix()
	last := a.last.Load()
	if last != 0 && now-last < minGapSec {
		return
	}
	// Plain Store, not CAS: once the budget check passed, the ask MUST arm.
	// A CAS loser used to be safe because it always lost to another asker who
	// armed the flag; the standby deferral's budget reset introduced a
	// non-arming concurrent writer, and losing to IT dropped a wake re-ask.
	// Two concurrent askers both storing is harmless (one pending ask).
	a.last.Store(now)
	a.noteAsker(asker)
	a.ask.Store(true)
	if logger != nil {
		logger.Info("preset self-heal: scheduling a full box preset re-sync (#342)", "asker", asker)
	}
}

// requestUrgent is request for the moments where a box-side key wipe is
// EXPECTED (a 1036 from a lost Bose session, a fresh pairing): it uses its
// own short budget so it cannot be starved by a routine ask, and the
// reconcile's 10s wake bounds how often the forced pass can run.
func (a *resyncAsks) requestUrgent(logger *slog.Logger, asker string) {
	if a == nil {
		return
	}
	const minGapSec = 60
	now := time.Now().Unix()
	last := a.urgentLast.Load()
	if last != 0 && now-last < minGapSec {
		return
	}
	a.urgentLast.Store(now)
	a.noteAsker(asker)
	a.ask.Store(true)
	if logger != nil {
		logger.Info("preset self-heal: urgent full box preset re-sync scheduled (re-login/pairing wipes the key registrations)", "asker", asker)
	}
}

// requestDeadKey is request for a press on a key the speaker lost
// (deadkey.go). It stamps the press as the listener's consent to leave the
// source that plays (deadKeyConsent) every time, and arms the ask on a budget
// of its own, so a routine ask consumed minutes earlier cannot swallow it and
// a person pressing the key again and again cannot cause a re-sync storm. A
// forced pass that is already held does not need the ask: the stamp releases
// it at its next retry.
func (a *resyncAsks) requestDeadKey(logger *slog.Logger, slot int, source string) {
	if a == nil {
		return
	}
	a.deadKeyAt.Store(time.Now().UnixNano())
	const minGapSec = 60
	now := time.Now().Unix()
	if last := a.deadKeyLast.Load(); last != 0 && now-last < minGapSec {
		if logger != nil {
			logger.Info("preset self-heal: dead key pressed again, the re-sync asked for it is already on its way",
				"slot", slot, "source", source)
		}
		return
	}
	a.deadKeyLast.Store(now)
	a.noteAsker("dead-key")
	a.ask.Store(true)
	if logger != nil {
		logger.Info("preset self-heal: a press on a key the speaker lost asks for a full box preset re-sync; the press is consent to leave the source that plays",
			"slot", slot, "source", source)
	}
}

// endDeadKeyConsent takes the consent of a dead-key press back when the
// speaker went to a source the listener chose at at, after the press. The
// consent was for the source the press left.
func (a *resyncAsks) endDeadKeyConsent(at time.Time) {
	if a == nil {
		return
	}
	if pressed := a.deadKeyAt.Load(); pressed != 0 && at.UnixNano() > pressed {
		a.deadKeyAt.CompareAndSwap(pressed, 0)
	}
}

// deadKeyConsent reports whether a dead-key press within deadKeyConsentWindow
// of now lets a forced pass leave a source the listener chose.
func (a *resyncAsks) deadKeyConsent(now time.Time) (ok bool, ago time.Duration) {
	if a == nil {
		return false, 0
	}
	at := a.deadKeyAt.Load()
	if at == 0 {
		return false, 0
	}
	ago = now.Sub(time.Unix(0, at))
	return ago >= 0 && ago < deadKeyConsentWindow, ago
}

// standbyThumbRepeat stamps a thumb frame read while the box reports STANDBY
// (now in unix seconds) and reports whether it repeats one from the last
// minute.
func (a *resyncAsks) standbyThumbRepeat(now int64) bool {
	if a == nil {
		return false
	}
	last := a.standbyThumbLast.Swap(now)
	return last != 0 && now-last <= 60
}

// grantStandbyOK lets the next ask run once although the box reads STANDBY.
func (a *resyncAsks) grantStandbyOK() {
	if a == nil {
		return
	}
	a.standbyOK.Store(true)
}

// deferForStandby drops a pending re-sync ask because the box is (or seems to
// be) in standby: a full AddPreset sweep into a sleeping box resets the
// firmware's deep-standby countdown and heals nothing a sleeping box can use
// (#119; the v0.9.17 reconnect writes provably kept boxes awake for days). The
// wake moment re-asks via OnStandbyExit/OnPowerWake, so the routine budget is
// reset here or a deferral seconds before a wake would swallow the wake's own
// re-ask.
func (a *resyncAsks) deferForStandby(logger *slog.Logger, src string) {
	asker, _ := a.asker.Load().(string)
	a.last.Store(0)
	// The urgent budget resets too: a 1036/paired asker fires on a box that is
	// ALREADY awake (no wake hook is coming for it), so when its ask was
	// dropped on a transient probe error the ONLY natural retrigger is the
	// next 1036 - which the still-burned 60s budget would silence. Urgent
	// triggers are external events that never fire autonomously on a sleeping
	// box, so this cannot create a standby write loop.
	a.urgentLast.Store(0)
	// The dropped ask takes its dead-key evidence with it; the wake re-ask
	// brings its own.
	a.keysDead.Store(false)
	reason := "box idles in STANDBY"
	if src == "" {
		reason = "box state unreadable, holding writes"
	}
	logger.Warn("preset re-sync deferred: "+reason+", holding the key writes for the wake (#119)",
		"asker", asker)
}

// retryHoldVerdict is what the steady-state retry gate decides for a box
// that reads STANDBY (or nothing at all).
type retryHoldVerdict int

const (
	// retryHoldDefer holds the pass: nothing is written, a pending ask is
	// consumed through the standby deferral, the loop sleeps a full tick.
	retryHoldDefer retryHoldVerdict = iota
	// retryHoldRunAsk lets the pass run despite the reading, because a
	// pending ask carries user-present evidence (repeated dead-key presses).
	retryHoldRunAsk
)

// retryHoldDecision is the retry gate's verdict for a STANDBY/unreadable
// reading, kept pure so the spin fixed on 2026-09-07 stays testable: a
// pending ask on a sleeping box is DEFERRED (consumed), never left armed for
// the wait loop to trip over, and only a standby-OK ask runs.
func retryHoldDecision(src string, askPending, standbyOK bool) retryHoldVerdict {
	if src != "STANDBY" && src != "" {
		// Not a hold at all; callers only ask for the two readings above.
		return retryHoldRunAsk
	}
	if askPending && standbyOK {
		return retryHoldRunAsk
	}
	return retryHoldDefer
}

// proxyStreamURL returns the stable loopback URL for a preset. The Bose
// UPnP player opens it — the stream proxy in the stick agent resolves the
// real station redirect behind it and reconnects on token expiry without
// Bose noticing.
func proxyStreamURL(slot int) string {
	return boxurl.StreamSlot(slot)
}

// boxPresetURL is the location stored in the box's OWN preset slot. On a
// hardware press the box first tries to activate this stored ContentItem itself
// (before STR's recall takes over). Radio uses the per-slot stream proxy.
// Spotify must use the single live Ogg stream STR actually serves, not
// /stream/<slot> (which has no Spotify source): otherwise the box's own
// activation fails with INVALID_SOURCE and the display flashes "service
// unavailable" / "select a preset" before the recall (#22). Pointing it at
// /spotify/stream.ogg makes the box's own activation attach cleanly (it shows
// the preset name + buffers) until STR loads the right playlist.
func boxPresetURL(p presets.Preset) string {
	return boxurl.Preset(p.Slot, p.Type == "spotify")
}

// initialSync waits for the box to boot and syncs all stick
// presets to the box's internal preset store. With a retry loop: failed
// slots are retried after 10s, up to 12 times. Background: the Bose
// firmware is sometimes not yet ready for AddPreset calls at boot (autopair
// not done, marge state not initialised). Without retries, slots would stay
// permanently without a box entry — hardware buttons 1-6 would then trigger
// nothing. Initial 30 s wait (was 12 s): measured in practice that the Bose
// firmware needs ~60 s after a cold boot before /info on 8090 responds and
// the marge state is ready. 12 s was optimistic.
// 12 retry slots with a 10 s pause each = ~2 minutes of total runway.
// fullPresetWriteWindow is how recently a full pass must have written every
// slot for the initial sync to stand down. Two minutes covers the measured
// fifteen-second overlap with room to spare, and is far short of anything that
// would suppress a legitimate sync after a reboot.
const fullPresetWriteWindow = 120 * time.Second

// noteFullWrite tells the initial sync it has nothing left to do when the pass
// about to write wrote every slot: a forced pass, or one whose list was empty
// because STR's own account re-assert dropped the keys (reassertDrop), forced
// or not.
func (r *reconciler) noteFullWrite(forceFull, reassertDrop bool) {
	if forceFull || reassertDrop {
		r.fullPresetWriteAt.Store(time.Now().Unix())
	}
}

// pairedAskSatisfied reports whether a pending "paired" ask has nothing left
// to do, and how long ago the write that did it landed. The asker stands for
// the key wipe of STR's own account re-assert (autopair fires it once the
// setMargeAccount POST lands). On every boot the reconcile's first pass reads
// the dropped list a few seconds after that POST and writes every key back
// (the reassert-drop pass); the urgent ask queued beside it then asked for the
// same full write again, and in standby the #119 guard dropped it with a WARN
// on every standby boot (ST10 field check, 2026-12-12).
//
// Satisfied means: a full write of every slot landed within
// fullPresetWriteWindow AND strictly after STR's last account POST went out,
// so the write came after the wipe it answers. A full write from before that
// POST, a pairing STR did not post (no stamp), or a write too old leaves the
// ask as it was. Seconds granularity on fullPresetWriteAt makes "same second
// as the POST" count as before it, the conservative side.
func (r *reconciler) pairedAskSatisfied() (ago time.Duration, ok bool) {
	if asker, _ := r.asks.asker.Load().(string); asker != "paired" {
		return 0, false
	}
	last := r.fullPresetWriteAt.Load()
	if last == 0 {
		return 0, false
	}
	ago = time.Since(time.Unix(last, 0))
	if ago < 0 || ago >= fullPresetWriteWindow {
		return 0, false
	}
	sent, _ := lastAccountPostFn()
	if sent.IsZero() || last <= sent.Unix() {
		return 0, false
	}
	return ago, true
}

// skipSatisfiedPairedAsk drops a consumed "paired" ask that a full write has
// already answered (pairedAskSatisfied): no forced pass, no standby deferral
// and its WARN, and no budget reset that would make the wake run it again. The
// ask's dead-key evidence goes with it. The caller has taken the ask off the
// scheduler. It reports whether the ask was dropped.
func (r *reconciler) skipSatisfiedPairedAsk() bool {
	ago, ok := r.pairedAskSatisfied()
	if !ok {
		return false
	}
	r.asks.keysDead.Store(false)
	r.logger.Info("preset re-sync skipped: every key was already written back after the account re-assert",
		"asker", "paired", "writtenAgo", ago.Round(time.Second).String())
	return true
}

// initialSyncShouldStandDown reports whether a full pass has just written every
// slot this sync would write.
func (r *reconciler) initialSyncShouldStandDown() bool {
	last := r.fullPresetWriteAt.Load()
	if last == 0 {
		return false
	}
	return time.Since(time.Unix(last, 0)) < fullPresetWriteWindow
}

func (r *reconciler) initialSync() {
	store, boxHost, logger := r.store, r.boxHost, r.logger
	r.sleep(30 * time.Second)
	specs := make([]boxcli.PresetSpec, 0, presets.BoxSlots)
	for _, p := range boxRowPresets(store.All()) {
		if p.IsNative() {
			// A Pandora or iHeartRadio key is the speaker's own item; the
			// reconcile writes it back if the speaker lost it (nativeslots.go).
			// The stream form would overwrite it with a key that plays nothing.
			continue
		}
		specs = append(specs, boxcli.PresetSpec{
			Slot: p.Slot, Name: p.Name, StreamURL: boxPresetURL(p),
			NativeLocation: nativePresetLocation(context.Background(), boxHost, p),
		})
	}
	if len(specs) == 0 {
		return
	}
	// The start-up account re-assert drops the speaker's keys, and the
	// reconcile may be writing every slot back right now or be about to:
	// let it, then see below whether anything is left to do.
	r.waitOutReonboardingPass()
	// A full pass in the last couple of minutes has already written every slot
	// this would write, and writing them again is pure NAND wear on hardware
	// nobody can replace. The retry runway below is untouched: it exists for a
	// firmware that is not ready at boot, which is a different problem.
	if r.initialSyncShouldStandDown() {
		logger.Info("initial box preset sync: a full re-sync just wrote every slot, standing down",
			"secondsAgo", time.Now().Unix()-r.fullPresetWriteAt.Load(), "slots", len(specs))
		return
	}
	logger.Info("starting initial box preset sync", "count", len(specs))

	pending := make(map[int]boxcli.PresetSpec, len(specs))
	for _, p := range specs {
		pending[p.Slot] = p
	}

	for attempt := 0; attempt < 12 && len(pending) > 0; attempt++ {
		if attempt > 0 {
			r.sleep(10 * time.Second)
		}
		// This sync writes unconditionally, so it would be the back door for
		// the very interruption the reconcile holds back (#1035): an agent
		// that starts while the speaker plays AirPlay or Bluetooth held its
		// first full pass, and this wrote six slots into the session 30 s in.
		// Stand down instead. The reconcile's held first pass writes every slot
		// as soon as the box leaves that source, so nothing is lost.
		if src, _, ok := boxSourceAndPlaying(boxHost); ok && userChosenSource(src) {
			logger.Info("initial box preset sync: the speaker is on a source the listener chose, leaving the slots to the held reconcile pass",
				"source", src, "pending", len(pending))
			return
		}
		retrySpecs := make([]boxcli.PresetSpec, 0, len(pending))
		for _, p := range pending {
			retrySpecs = append(retrySpecs, p)
		}
		// SyncAllPresets returns ONLY the failed slots; absence means the
		// slot landed. The old loop ranged over the error map and looked for
		// nil values, which never occur - so successes were re-pushed on all
		// 12 attempts and "all synced" could never log (#342).
		errs := boxcli.SyncAllPresets(context.Background(), boxHost, retrySpecs)
		for _, spec := range retrySpecs {
			err, failed := errs[spec.Slot]
			if !failed {
				delete(pending, spec.Slot)
				logger.Info("box preset synced", "slot", spec.Slot, "name", spec.Name, "attempt", attempt)
			} else if attempt == 5 {
				logger.Warn("box preset sync failed permanently", "slot", spec.Slot, "err", err)
			} else {
				logger.Debug("box preset sync fail, retry", "slot", spec.Slot, "attempt", attempt, "err", err)
			}
		}
	}
	if len(pending) == 0 {
		logger.Info("all box presets synced successfully")
	}
}

// reconciler keeps the speaker's own preset list in line with STR's store. It
// owns two goroutines, both started by the agent right after newReconciler:
// initialSync, which writes every slot once after boot, and run, the periodic
// loop that checks every 5 minutes whether the box still has all stick presets
// in its own list and restores missing slots via boxcli.AddPreset. This way
// the fix applies automatically without user action when, e.g., the Bose
// firmware has lost individual entries after a standby cycle.
//
// Everything the loop needs is a field. The fields come in four groups, and
// the group says who may touch a field and when:
//
//   - dependencies, set by newReconciler and never assigned again, so both
//     goroutines read them without synchronisation;
//   - the three late-bound seams, which answer for things that do not exist
//     yet when the loop starts (the webui server, the marge pair record) and
//     are therefore atomics behind setters;
//   - fullPresetWriteAt, the one value the two goroutines share;
//   - the loop state, read and written by the run goroutine only.
type reconciler struct {
	// Dependencies. Set by newReconciler before either goroutine starts and
	// never assigned afterwards (a test swaps the seams on a reconciler it has
	// not started).
	store   *presets.Store
	boxHost string
	logger  *slog.Logger
	wh      *webhooks.Store
	// asks is where a forced full re-sync is asked for; the loop consumes it.
	asks *resyncAsks
	// recheck is the account-read recheck ask (accountresync.go): an ordinary
	// pass ahead of the maintenance cadence, never a forced one.
	recheck *atomic.Bool
	// started is when the agent built this. Inside accountResyncBootWindow of
	// it an ordinary pass may write into STANDBY, which is what a speaker that
	// just booted reads (#4).
	started time.Time
	// The seams to the speaker and to the rest of the agent. The ports are
	// fixed by the firmware, so a test cannot hand the loop an httptest
	// listener; it replaces these instead.
	sleep              func(time.Duration)
	nowPlayingSource   func(boxHost string) string
	isPlaying          func(boxHost string) bool
	sourcePlayState    func(boxHost string) (src string, playing, paused, ok bool)
	recallActiveWithin func(time.Duration) bool
	defaultGateway     func() string
	// keysMissing is the /presets read the hold ceiling decides on, pass is
	// one reconcile pass; both default to the reconciler's own methods.
	// nativeStationNow is the now_playing read the writes into a running
	// native station go by (reassertdrop.go).
	keysMissing      func() ([]int, error)
	pass             func(forceFull bool) bool
	nativeStationNow func(boxHost string) (location string, ok bool)

	// The late-bound seams. The agent starts the loop in buildMedia; the
	// webui server and the marge pair record these three ask are built later
	// (buildWebui), and starting the loop later instead would move its first
	// pass. So they are bound through setters after the goroutine is running,
	// and are atomic for that reason: the loop reads them while the agent
	// binds them. Unset (tests, the seconds before the webui exists) each
	// reads as "no": no play starting, no group wake, not a follower.
	lastUserPlayStart      atomic.Pointer[func() time.Time]
	quietWakeEpisodeActive atomic.Pointer[func() bool]
	groupFollower          atomic.Pointer[func() (bool, string)]
	libraryQueueBusy       atomic.Pointer[func() bool]
	grouped                atomic.Pointer[func() bool]
	// libraryHoldLogged: the line saying STR's library queue held a write
	// was logged for the current stretch of it.
	libraryHoldLogged atomic.Bool

	// fullPresetWriteAt is when a full pass last wrote every slot to the box.
	// Two writers exist and neither knew about the other: the reconcile, which
	// compares against the box first, and initialSync, which writes
	// unconditionally 30 s after start. They landed fifteen seconds apart and
	// stored every preset twice, on every speaker, on every start (2026-09-29).
	// Atomic because the pass stamps it on the run goroutine and initialSync
	// reads it on its own.
	fullPresetWriteAt atomic.Int64
	// reonboardHold is set while a pass that read an empty preset list runs
	// (reonboardwindow.go), until it ends: it is writing every key back.
	// initialSync waits on it, so the two do not both write every slot.
	// Shared like fullPresetWriteAt, hence atomic.
	reonboardHold atomic.Bool

	// Loop state. Only the run goroutine touches anything below.
	//
	// fullDone tracks whether we have done a full re-sync since the box
	// last became ready. The boot-time preset sync can run before the
	// box's preset / hardware-button subsystem is fully up; the slots
	// then show in /presets (so the missing-only path skips them) yet
	// the physical buttons do not recognise them until a fresh AddPreset
	// re-registers them once the box is ready. So the FIRST reconcile
	// after the box leaves OOB re-pushes ALL slots, not just missing
	// ones. Resets when the box drops back to OOB so a re-provision
	// re-registers the buttons. Live-confirmed on a taigan Portable
	// 2026-06-01: buttons 1/2 stayed "empty" until a full re-sync even
	// though /presets listed them.
	fullDone       bool
	everFullDone   bool
	lastAwakeForce time.Time
	// forceHeld carries a forced pass across iterations while it waits for
	// playback to stop. The ask that armed it has already been consumed, so
	// without this the deferral would DROP the re-sync instead of delaying it,
	// and nothing would re-ask when the music ends. forceHeldSince anchors the
	// ceiling to the first hold, not to the latest retry.
	forceHeld      bool
	forceHeldSince time.Time
	// forceKeysDead is set when the forced pass was asked for by an asker that
	// saw dead keys the list still shows (askerExpectsDeadKeys). Such a pass
	// runs at the hold ceiling without consulting the list.
	forceKeysDead bool
	// nativePlay is the native station the held pass has seen running in the
	// current unbroken run of looks. dropSettled is the account POST or read
	// (keyDropPending) whose dropped keys need no more early writes: they are
	// listed, or one try did not work out. Both: reassertdrop.go.
	nativePlay  nativeStation
	dropSettled time.Time
	// keysHeld: the last ordinary pass found keys missing and wrote none of
	// them, because the speaker sleeps (#119) or something had just started on
	// it. Asleep, passes then end at one now_playing read until a write is due
	// (asleepWriteDue); awake, the next pass is forced, so every hold of a
	// forced pass applies. Unlike an ask it survives a group wake.
	keysHeld bool
	// startHeldAsleep: the last pass held its writes on a sleeping speaker for a
	// play or key press of a moment ago. That hold ends by itself, so the next
	// look comes right after it (startHoldRelook). Consumed by the wait.
	startHeldAsleep bool
	// asleepWrites counts the passes that wrote lost keys into the current
	// sleep, asleepWriteAt is when the last one did and asleepHolders its
	// placeholder keys (placeholderSig).
	asleepWrites  int
	asleepWriteAt time.Time
	asleepHolders string
	// keysGone: the last pass read a list that lacks a key it should hold.
	keysGone bool
	// userHeldSrc is the listener's source the forced pass is currently held
	// on (#1035), "" when it is not. It keeps the hold line to one per source
	// and lets the release say what was protected.
	userHeldSrc string
	// setupHeldSrc is the setup source the forced pass was held on, "" when
	// it was not. One hold line per stretch in setup, and the release names it.
	setupHeldSrc string
	// setupNetSince is when the speaker, still in setup, was first seen with a
	// default gateway in the current stretch; zero while it has none. Only that
	// time counts towards forcedSetupHoldCeiling (see setupWriteHold).
	setupNetSince time.Time
	// setupEmptySince is when a pass first read an empty preset list while the
	// speaker's /setup reported a setup in progress; zero otherwise. Such a
	// list is not counted until forcedSetupHoldCeiling has passed
	// (presetListEvidence).
	setupEmptySince time.Time
	// groupWakeHeld keeps the group-wake hold line to one per episode, the
	// same way retryHoldLogged does for the playback hold.
	groupWakeHeld bool
	// startHoldLogged does the same for the hold on a play that is starting.
	startHoldLogged bool
	// ceilingListedLogged keeps the "ceiling passed, every key listed" line
	// to one per hold episode.
	ceilingListedLogged bool
	// retryHoldLogged keeps the "retry pass held" line to ONE per hold
	// episode: the hold is re-evaluated every maintenance tick for as long as
	// the box sleeps, and a line per tick is noise in the NAND log.
	retryHoldLogged bool
}

// newReconciler builds the reconciler with everything it needs. Nothing runs
// yet: the caller starts initialSync and run, and binds the three late seams
// once the webui server exists.
func newReconciler(store *presets.Store, boxHost string, logger *slog.Logger, wh *webhooks.Store) *reconciler {
	r := &reconciler{
		store:              store,
		boxHost:            boxHost,
		logger:             logger,
		wh:                 wh,
		asks:               newResyncAsks(),
		recheck:            &presetRecheckAsk,
		started:            time.Now(),
		sleep:              time.Sleep,
		nowPlayingSource:   boxNowPlayingSource,
		isPlaying:          boxIsPlaying,
		sourcePlayState:    boxSourcePlayState,
		recallActiveWithin: recallActiveWithin,
		defaultGateway:     dnsboot.DefaultGateway,
	}
	r.keysMissing = r.keysMissingOnBox
	r.nativeStationNow = boxNativeStation
	r.pass = r.reconcileOnce
	return r
}

// run is the periodic reconcile loop. It never returns.
//
// Converge FAST after a cold boot, then idle. A blind 90s pre-wait
// meant the hardware buttons stayed unregistered for ~90s+ after every
// reboot, so an early press hit "button not assigned" (#4). The box
// /info / preset subsystem comes up ~20-45s in, so polling every 10s from
// 15s wins that first full re-sync as soon as the box is ready, then the
// loop drops to a 5 min maintenance cadence. reconcileOnce is gated on the
// box being out of OOB and reachable, so the early polls are cheap no-ops
// until it is ready. The fast interval re-tightens automatically if the
// box later drops back to OOB (ready=false -> fullDone=false).
func (r *reconciler) run() {
	r.sleep(15 * time.Second)
	r.lastAwakeForce = time.Now()
	for {
		r.step()
	}
}

// step is one iteration of the loop: decide whether this pass is forced, hold
// it where a write would do harm, run it, and wait for the next one. The
// phases run in this order and each is a method of its own:
//
//  1. gateRetryForce: a steady-state retry force is held on a sleeping box
//  2. consumeAsk: a pending ask becomes a forced pass, or is deferred
//  3. awakeInsurance: the 20-minute dead-key insurance on an awake box
//  4. waitOutRetryHold: the held retry sleeps a maintenance tick (ends the step)
//  5. forcedPassMayRun: the forced pass waits for a recall, a group wake, a
//     starting play, playback or a source somebody chose (may end the step)
//  6. the pass itself
//  7. waitForNextPass: maintenance cadence, or the fast retry
func (r *reconciler) step() {
	force := !r.fullDone || r.forceHeld
	retryDeferred, retryHeldSrc := r.gateRetryForce(force)
	if !retryDeferred {
		r.retryHoldLogged = false
		force = !r.fullDone || r.forceHeld // the gate may have dropped the hold
	}
	if !retryDeferred && !force && r.asks.ask.CompareAndSwap(true, false) {
		force = r.consumeAsk()
	}
	force = r.awakeInsurance(force)
	if !force && r.keysHeld {
		src := r.nowPlayingSource(r.boxHost)
		switch {
		case !sourceAsleep(src):
			// Awake without a wake signal, or the wake's ask was dropped by a
			// group wake: the keys go out with every guard of a forced pass.
			force = true
		case !r.asleepWriteDue(src):
			r.recheck.Store(false)
			r.waitForNextPass()
			return
		}
	}
	if force {
		r.lastAwakeForce = time.Now()
	}
	if retryDeferred {
		r.waitOutRetryHold(retryHeldSrc)
		return
	}
	if force && !r.forcedPassMayRun() {
		return
	}
	// This pass is the look an account-read recheck asked for
	// (accountresync.go), so consume that ask here: a recheck arriving
	// DURING the pass stays armed and wakes the wait below once more.
	check := r.recheck.Swap(false)
	r.keysHeld, r.keysGone = false, false // the pass sets them again
	ready := r.pass(force)
	if check && ready {
		noteKeyCheck(r.keysGone)
	}
	r.fullDone = ready
	if ready {
		r.everFullDone = true
	}
	r.waitForNextPass()
}

// dropHoldAsleep ends the hold of a forced pass on a speaker that was switched
// off while its music held it. No write has failed here, so it is no retry:
// the wake asks for the full write again, and until then the ordinary pass
// looks after lost keys (asleepWriteDue). The speaker was awake until now, so
// this is a new sleep.
func (r *reconciler) dropHoldAsleep() {
	r.logger.Info("preset reconcile: the speaker went to standby while its forced pass was held, the wake asks for it again")
	r.forceHeld = false
	r.forceHeldSince = time.Time{}
	r.userHeldSrc = ""
	r.setupHeldSrc = ""
	r.ceilingListedLogged = false
	r.forceKeysDead = false
	r.nativePlay = nativeStation{}
	r.asleepWrites = 0
	// The ask that armed the pass must not use up the wake's own.
	r.asks.last.Store(0)
	r.asks.urgentLast.Store(0)
}

// gateRetryForce is phase 1. It reports whether this iteration's forced pass
// is a steady-state retry that must be held because the box sleeps or cannot
// be read, and the reading it was held on.
func (r *reconciler) gateRetryForce(force bool) (retryDeferred bool, retryHeldSrc string) {
	if force && r.everFullDone {
		// A steady-state retry force (failed AddPresets, a transient
		// /presets read error) is NOT the boot window: gate it like any
		// other write, or a box whose BoseApp rejects AddPreset overnight
		// gets hammered with write attempts every 10s all night. Skipping
		// the pass entirely also keeps the missing-only heal from doing
		// the same writes through the back door. The BOOT force stays
		// ungated on purpose: a just-booted box legitimately reads
		// STANDBY before the first press, and gating it would regress the
		// first-press-after-reboot registration (#4).
		if src := r.nowPlayingSource(r.boxHost); src == "STANDBY" || src == "" {
			if src == "STANDBY" && r.fullDone {
				r.dropHoldAsleep()
				return false, ""
			}
			switch retryHoldDecision(src, r.asks.ask.Load(), r.asks.standbyOK.Load()) {
			case retryHoldRunAsk:
				// User-present evidence (repeated dead-key presses): the
				// pending ask runs despite the STANDBY reading, exactly as
				// the routine path below grants it.
				r.asks.standbyOK.Store(false)
				r.asks.ask.Store(false)
				r.forceKeysDead = r.asks.keysDead.Swap(false) || r.forceKeysDead
			default:
				retryDeferred = true
				retryHeldSrc = src
				if !r.retryHoldLogged {
					r.logger.Info("preset reconcile: retry pass held, box in standby or unreadable; resuming on wake or the next maintenance tick")
					r.retryHoldLogged = true
				}
			}
		}
	}
	return retryDeferred, retryHeldSrc
}

// consumeAsk is phase 2, entered with the ask already taken off the
// scheduler. It reports whether the ask forces this pass; a deferred ask does
// not.
//
// Dead-key self-heal (#342): a hardware press produced no
// selection frame, so the box's key layer likely lost its
// registrations even though /presets still lists them.
//
// Standby gate at the EXECUTION, for every asker (#119): the
// OnConnected gate covered only its own ask, while 1036-urgent,
// paired-urgent, thumb and late standby-exit asks all wrote into a
// sleeping box, and a failed probe used to count as awake. A
// deferred ask is DROPPED, not re-armed - the wake itself re-asks
// via OnStandbyExit/OnPowerWake (the deferral resets both ask
// budgets so those re-asks are accepted), and re-arming would
// turn the 10s wake-poll into an all-night probe loop.
//
// The routine budget is cleared at CONSUME time, before the
// up-to-4s probe: a wake re-ask landing DURING the probe must not
// be swallowed by the consumed ask's stale rate-limit stamp. On
// the awake path the stamp is restored via CAS - if a re-ask
// already overwrote the 0, its own fresh stamp wins.
func (r *reconciler) consumeAsk() (force bool) {
	lastConsumed := r.asks.last.Swap(0)
	if r.asks.standbyOK.CompareAndSwap(true, false) {
		// User-present evidence (repeated dead-key presses): this ask
		// runs even when the box still reads STANDBY.
		r.asks.last.CompareAndSwap(0, lastConsumed)
		r.forceKeysDead = r.asks.keysDead.Swap(false) || r.forceKeysDead
		force = true
	} else if r.skipSatisfiedPairedAsk() {
		// Already written; the consumed ask's routine budget stands as it was.
		r.asks.last.CompareAndSwap(0, lastConsumed)
	} else if src := r.nowPlayingSource(r.boxHost); src == "STANDBY" || src == "" {
		r.asks.deferForStandby(r.logger, src)
	} else {
		r.asks.last.CompareAndSwap(0, lastConsumed)
		r.forceKeysDead = r.asks.keysDead.Swap(false) || r.forceKeysDead
		force = true
	}
	return force
}

// awakeInsurance is phase 3. It takes whether the pass is forced so far and
// returns whether it is forced now.
//
// Periodic dead-key insurance while the box is AWAKE (#487): the
// firmware can silently de-register the hardware key layer while
// /presets still lists every slot, and on some boxes a dead press
// emits no frame at all - so no event-driven heal ever fires. Before
// v0.9.21 the accidental every-11-min reconnect re-sync papered over
// this; the keepalive fix removed it and one ST10's remote went dead
// within an hour. A forced pass every 20 minutes restores that
// insurance, gated on the box NOT being in standby: writes to an
// awake box never touch the deep-standby countdown (#119), and a box
// in standby gets its re-sync from the standby-exit hook the moment
// it wakes.
func (r *reconciler) awakeInsurance(force bool) bool {
	if !force && time.Since(r.lastAwakeForce) > 20*time.Minute {
		src := r.nowPlayingSource(r.boxHost)
		switch {
		case src == "" || src == "STANDBY":
			// asleep or unreadable: the standby-exit hook owns the wake
		case r.isPlaying(r.boxHost):
			// The source NAME alone stopped being enough when presets moved
			// to the native form. UPNP used to mean "STR's leftover source,
			// nothing playing" and is on the allowlist for that reason; on a
			// native box UPNP is STR's own LIVE stream, so the allowlist was
			// waving the insurance pass straight through a running station.
			// The allowlist stays (a PAUSED Bluetooth session must still be
			// left alone, which a play test alone would not catch); this is
			// the second condition, not a replacement for it.
			r.logger.Info("preset reconcile: periodic awake re-sync skipped, the speaker is playing", "source", src)
		case !resyncSafeSource(src):
			// The box is on a source the USER chose. AddPreset names
			// UPNP, and the firmware activates that source on the write:
			// a field bundle caught the insurance pass yanking a running
			// BLUETOOTH session to UPNP 43 ms after the re-sync line
			// (2026-08-02). Dead-key insurance is not worth interrupting
			// what someone is listening to; the next wake, press or
			// maintenance tick on our own source re-registers the keys.
			r.logger.Info("preset reconcile: periodic awake re-sync skipped, the box is on a user-chosen source", "source", src)
		default:
			force = true
			r.logger.Info("preset reconcile: periodic awake re-sync (dead-key insurance, #487)")
		}
		// Stamp even when skipped in standby: re-check 20 min later, not
		// every 10 s tick, and the standby-exit hook owns the wake moment.
		r.lastAwakeForce = time.Now()
	}
	return force
}

// waitOutRetryHold is phase 4, the whole rest of an iteration whose retry pass
// was held.
//
// Held pass: no reconcile at all this round (the missing-only
// heal would write the same failed slots right back).
//
// A pending ask cannot run into the sleeping box either, so it is
// consumed through the standby deferral (which resets the budgets
// so the wake re-asks) BEFORE the wait starts. Until 2026-09-07 the
// wait below exited at once on a pending ask this branch never
// consumed, and the loop spun: one /now_playing read per pass, some
// 25 a second, for as long as the box slept. A field bundle showed
// two ST10s in that state for hours, the firmware's syslog ring
// and the NAND agent log flooded (4 MB agent.log of one line). The
// wait therefore also has a floor of one tick no matter what: an
// asker that re-arms straight after the deferral (its budget was
// just reset) must not shorten it to zero.
func (r *reconciler) waitOutRetryHold(retryHeldSrc string) {
	if r.asks.ask.CompareAndSwap(true, false) && !r.skipSatisfiedPairedAsk() {
		r.asks.deferForStandby(r.logger, retryHeldSrc)
	}
	// The ceiling bounds a wait on STR's own playback. A night in
	// standby is not that: counted, it fired the pass three seconds
	// into the morning's wake resume ("heldFor=9h51m36s", #1322) and
	// pulled the box off the song. The wait starts over after a wake.
	r.forceHeldSince = time.Time{}
	r.nativePlay = nativeStation{}
	r.sleep(10 * time.Second)
	// Maintenance cadence, but wake early on a fresh ask (= the box
	// woke up).
	for waited := 10 * time.Second; waited < 5*time.Minute && !r.asks.ask.Load(); waited += 10 * time.Second {
		r.sleep(10 * time.Second)
	}
}

// forcedPassMayRun is phase 5. It reports whether the forced pass runs in this
// iteration; false means it was held, has already slept its retry interval,
// and the iteration is over. The holds are checked in this order, and each
// one that holds ends the check:
//
//	waitOutRecall, heldForGroupWake, heldForStartingPlay, heldForPlaybackOrSource
//
// A pass that gets past all of them is released by releaseForcedPass.
func (r *reconciler) forcedPassMayRun() bool {
	r.waitOutRecall()
	if r.heldForGroupWake() {
		r.nativePlay = nativeStation{}
		return false
	}
	// ... and it must not run into live AUDIO either, nor into a
	// source somebody is using. A recall is over in seconds; a
	// station plays for hours and a pairing session is mid-handshake,
	// and the write ends both.
	src, playing, paused, playKnown := r.sourcePlayStateNow(r.boxHost)
	r.noteNativePlay(src, playing, playKnown)
	if r.heldForStartingPlay(src, playing, playKnown) {
		return false
	}
	if r.heldForPlaybackOrSource(src, playing, paused, playKnown) {
		return false
	}
	r.releaseForcedPass(src)
	return true
}

// waitOutRecall waits, bounded, for a live hardware recall to finish.
//
// A forced full pass must not run INTO a live hardware recall: the six
// AddPresets activate sources and yank the transport the recall is
// driving (live ST30 2026-08-19: the wake-press recall and the
// box-became-ready full re-sync interleaved, the source flapped
// UPNP/LOCAL_INTERNET_RADIO/INVALID_SOURCE, and the press ended in
// silence plus a skip storm). Wait the recall out, bounded: the verify
// loops stamp activity for at most ~25 s, and the re-sync still runs
// right afterwards, so nothing is lost, only ordered.
func (r *reconciler) waitOutRecall() {
	waitedForRecall := false
	for waited := time.Duration(0); r.recallActiveWithin(15*time.Second) && waited < 60*time.Second; waited += 2 * time.Second {
		waitedForRecall = true
		r.sleep(2 * time.Second)
	}
	if waitedForRecall {
		r.logger.Info("preset reconcile: forced pass waited for a live hardware recall to finish before writing")
	}
}

// heldForGroupWake holds the forced pass while a group wake settles.
//
// ... and it must not run into a GROUP WAKE either. Writing the
// native preset elements makes the firmware select
// LOCAL_INTERNET_RADIO and start playing. On a speaker that was
// already idle nobody ever noticed. On one STR just woke for a
// group, the quiet wake's mute has been lifted by the zone join a
// second earlier, so the same write is a room full of music nobody
// asked for (#900, re-confirmed on v0.9.79: reconcile at 06:26:55.857,
// source change to LOCAL_INTERNET_RADIO at 06:26:56.025).
//
// The window is a deadline, so this can hold for at most half a
// minute. What follows it depends on where the forced pass came from.
// The boot force is still set, so that pass runs straight after. A
// pass forced by an ask (standby-exit after the wake, for one) is NOT
// carried over: the ask was consumed before this hold, and this is the
// only hold that does not set forceHeld. So, unless keys are known to be
// missing (keysHeld), the forced re-sync is dropped, an ordinary pass follows, and the keys get their full write
// with the next ask or the awake insurance. That is kept on purpose:
// the carried-over pass would write the native presets on a speaker
// that just joined a group, which is the write #900 is about.
// TestStepGroupWakeHoldDropsAConsumedAsk pins it.
func (r *reconciler) heldForGroupWake() bool {
	if r.groupWakeSettling() {
		if !r.groupWakeHeld {
			r.groupWakeHeld = true
			r.logger.Info("preset reconcile: forced pass held, this speaker was just woken for a group and the write would start music")
		}
		r.sleep(forcedPlayHoldRetry)
		return true
	}
	r.groupWakeHeld = false
	return false
}

// heldForStartingPlay holds the forced pass while a play the user just asked
// for is still on its way (#1322). Bounded by the start window, so the pass
// runs at the latest once the play has had its chance.
func (r *reconciler) heldForStartingPlay(src string, playing, playKnown bool) bool {
	if since := r.sinceLastUserPlay(); userPlayStartingHold(src, playing, playKnown, since) {
		if !r.startHoldLogged {
			r.startHoldLogged = true
			r.logger.Info("preset reconcile: forced pass held, a play the user asked for is still starting",
				"source", src, "sinceUserPlaySec", int(since.Seconds()))
		}
		r.forceHeld = true
		r.sleep(userPlayStartHoldRetry)
		return true
	}
	r.startHoldLogged = false
	return false
}

// heldForPlaybackOrSource holds the forced pass while audio flows, while the
// speaker is on a source the listener chose, or while it is in setup, and
// decides what happens when the hold ceiling passes. False means the pass
// runs now.
func (r *reconciler) heldForPlaybackOrSource(src string, playing, paused, playKnown bool) bool {
	userSrc := userChosenSource(src)
	setupSrc := isSetupSource(src)
	if userSrc && !setupSrc {
		// A press on a key the speaker lost (#1931) asked to leave this
		// source: STR plays the key itself, and the keys are written now
		// instead of whenever the listener leaves it. Only that press
		// opens this hold; every other asker still waits.
		if ok, ago := r.asks.deadKeyConsent(time.Now()); ok {
			r.logger.Info("preset reconcile: forced pass runs on a source the listener chose, a press on a dead key asked to leave it",
				"source", src, "playing", playing, "pressAgoMs", ago.Milliseconds(), "heldOn", r.userHeldSrc)
			return false
		}
	}
	if userSrc || setupSrc {
		// The ceiling bounds a wait on STR's own playback only. Time
		// spent on the listener's AirPlay or Bluetooth, or in the
		// speaker's setup, must not count towards it, or the moment
		// the speaker moves on to an STR station the pass would write
		// straight into it.
		r.forceHeldSince = time.Time{}
	}
	// A paused play holds the pass like a running one: the listener
	// will resume it, and the write would switch the speaker off it
	// (see boxSourcePlayState). The same ceiling bounds a speaker
	// left paused for hours, and runs the pass there only when keys
	// are actually missing.
	hold, ceilingHit := forcedWriteHold(src, playing || paused, playKnown, r.everFullDone, r.forceHeldSince, time.Now())
	setupHold := false
	if setupSrc {
		// One /proc/net/route read per retry, and only while a forced
		// pass is held on a speaker in setup.
		setupHold, r.setupNetSince = setupWriteHold(r.defaultGateway(), r.setupNetSince, time.Now())
	} else {
		r.setupNetSince = time.Time{}
	}
	switch {
	case setupSrc && setupHold:
		// One line per stretch in setup, not per retry.
		if r.setupHeldSrc == "" {
			r.logger.Info("preset reconcile: forced pass held, the speaker is in setup; it runs once the speaker leaves setup",
				"source", src, "firstPass", !r.everFullDone)
		}
		r.setupHeldSrc = src
		r.forceHeld = true
		r.sleep(forcedPlayHoldRetry)
		return true
	case setupSrc:
		// The speaker is on the network and has still not left setup
		// after the setup ceiling: a Portable that finished Bose's
		// setup page keeps reporting SETUP, and so do #873 speakers.
		// Waiting longer would leave its keys unregistered for good.
		r.logger.Warn("preset reconcile: forced pass ran anyway, the speaker has had a network for the whole setup ceiling but still reports setup",
			"source", src, "ceiling", forcedSetupHoldCeiling.String(),
			"onNetworkFor", time.Since(r.setupNetSince).Round(time.Second).String())
		r.setupNetSince = time.Time{}
		r.setupHeldSrc = "" // it has not left setup; no release line
	case hold && userSrc:
		// One line per source, not per retry: a held pass re-reads the
		// box every 30 s for as long as the session lasts.
		if r.userHeldSrc != src {
			r.userHeldSrc = src
			r.logger.Info("preset reconcile: forced pass held until the speaker leaves a source the listener chose, writing presets now would interrupt it",
				"source", src, "playing", playing, "firstPass", !r.everFullDone)
		}
		r.forceHeld = true
		r.sleep(forcedPlayHoldRetry)
		return true
	case hold:
		r.userHeldSrc = ""
		if r.writeDroppedKeys(src) {
			// Answered. The next iteration is an ordinary pass.
			r.releaseForcedPass(src)
			return true
		}
		if r.forceHeldSince.IsZero() {
			r.forceHeldSince = time.Now()
			r.logger.Info("preset reconcile: forced pass held, the write would take the box off what it is doing",
				"reason", forcedHoldReason(src, playing, paused, playKnown),
				"source", src, "ceiling", forcedPlayHoldCeiling.String())
		}
		r.forceHeld = true
		// Short retry, not the maintenance cadence: the moment the
		// music stops the keys should be registered, and one
		// now_playing read per interval only happens while a pass is
		// actually waiting.
		r.sleep(forcedPlayHoldRetry)
		return true
	case ceilingHit:
		// The ceiling exists for keys that are NOT registered. When the
		// speaker still lists every key, nothing is missing that a
		// write into the music would give back, and the pass waits
		// for the next idle or standby moment instead (2026-10-26:
		// a forced pass every five minutes, each one flipping a
		// playing speaker to LOCAL_INTERNET_RADIO and back, on a box
		// that listed all six keys throughout). The list is read once
		// per ceiling, not per retry, so the wait costs no extra
		// polling beyond the hold's own now_playing read.
		//
		// The list only speaks for keys that are gone. A press on a
		// dead key (#342) or a re-login wipe kills keys the list still
		// shows, so a pass asked for by one of those runs at the
		// ceiling as it always did. Such an ask may also have arrived
		// while this pass was held; the pass about to run answers it.
		if r.asks.keysDead.Load() && r.asks.ask.CompareAndSwap(true, false) {
			r.forceKeysDead = r.asks.keysDead.Swap(false) || r.forceKeysDead
		}
		run, missing, listErr := ceilingRunsPass(r.forceKeysDead, r.keysMissing)
		if !run {
			if !r.ceilingListedLogged {
				r.ceilingListedLogged = true
				why := "the speaker lists every key"
				if listErr != nil {
					why = "the speaker's key list is unreadable"
				}
				r.logger.Info("preset reconcile: hold ceiling passed, but "+why+"; the forced pass waits for the music to stop instead of interrupting it",
					"reason", forcedHoldReason(src, playing, paused, playKnown), "source", src,
					"heldFor", time.Since(r.forceHeldSince).Round(time.Second).String())
			}
			r.forceHeld = true
			r.forceHeldSince = time.Now()
			r.sleep(forcedPlayHoldRetry)
			return true
		}
		if r.forceKeysDead {
			r.logger.Warn("preset reconcile: forced pass ran anyway, the hold ceiling passed and a dead key or a re-login asked for it",
				"reason", forcedHoldReason(src, playing, paused, playKnown), "source", src,
				"heldFor", time.Since(r.forceHeldSince).Round(time.Second).String())
		} else {
			r.logger.Warn("preset reconcile: forced pass ran anyway, the hold ceiling passed and the speaker is missing hardware keys",
				"reason", forcedHoldReason(src, playing, paused, playKnown),
				"source", src, "missing", missing,
				"heldFor", time.Since(r.forceHeldSince).Round(time.Second).String())
		}
	}
	return false
}

// releaseForcedPass clears every hold marker once the forced pass is about to
// run, and says what it had been held on.
func (r *reconciler) releaseForcedPass(src string) {
	r.ceilingListedLogged = false
	r.forceKeysDead = false
	r.keysHeld = false
	if !sourceAsleep(src) {
		r.asleepWrites = 0
	}
	// The pass about to run answers the dead-key press; its consent is
	// used up with it.
	r.asks.deadKeyAt.Store(0)
	if r.setupHeldSrc != "" {
		r.logger.Info("preset reconcile: the speaker left setup, running the held pass",
			"heldOn", r.setupHeldSrc, "source", src)
		r.setupHeldSrc = ""
	}
	if r.userHeldSrc != "" {
		r.logger.Info("preset reconcile: the speaker left the listener's source, running the held pass",
			"heldOn", r.userHeldSrc, "source", src)
	}
	r.userHeldSrc = ""
	r.forceHeld = false
	r.forceHeldSince = time.Time{}
	r.nativePlay = nativeStation{}
}

// placeholderSig names the placeholder keys the store and the webhook config
// call for right now, in a form two calls can compare: "" when there are none
// (and on a reconciler without a store).
func (r *reconciler) placeholderSig() string {
	if r.store == nil {
		return ""
	}
	return fmt.Sprint(placeholderKeys(r.wh, r.store.All()))
}

// waitForNextPass is phase 7.
func (r *reconciler) waitForNextPass() {
	until := 5 * time.Minute
	if r.startHeldAsleep {
		r.startHeldAsleep = false
		until = startHoldRelook
	}
	if r.fullDone {
		// Maintenance cadence, but wake early when the self-heal asked
		// for a forced re-sync so a dead key recovers in seconds, not
		// after up to five minutes, and when the speaker re-read its
		// account (an ordinary pass, see accountresync.go).
		//
		// Also wake when the set of placeholder keys changed: a station saved
		// on a key's double press while its single press is empty (#1910), or
		// a webhook set up for an empty key, writes nothing to the speaker by
		// itself, and the key stays silent until its placeholder is on the
		// box. Memory reads only, no speaker poll.
		holders := r.placeholderSig()
		for waited := time.Duration(0); waited < until && !r.asks.ask.Load() && !r.recheck.Load(); waited += 10 * time.Second {
			r.sleep(10 * time.Second)
			if r.placeholderSig() != holders {
				r.logger.Info("preset reconcile: the keys that need a placeholder changed, checking the speaker's keys now")
				break
			}
		}
	} else {
		r.sleep(10 * time.Second)
	}
}

// reconcileOnce returns true once the box is out of OOB and reachable.
// When forceFull is set it re-pushes EVERY stick preset rather than only
// the slots missing from the box's /presets list (see fullDone above).
// resyncSafeSource reports whether a preset re-sync may run while the box is
// on this source. AddPreset names UPNP and the firmware activates that source
// on the write, so a re-sync is only safe when the box is idle or already on
// STR's own source. Anything the user picked would be yanked away mid-listen.
//
// Deliberately an ALLOWLIST, never a list of sources to avoid: the input
// sources are named differently per model and we do not know them all. A
// CineMate reports its TV input as LOCAL where an ST10 says AUX, an SA-5
// answers AUX with sourceAccount AUX1..AUX3, and the Wave's tuner sources are
// invisible to STR entirely. With an allowlist an unknown name is treated as
// "the user chose this", which costs at most one deferred key refresh; a
// denylist would silently interrupt every model whose source name we forgot.
func resyncSafeSource(src string) bool {
	switch src {
	case "UPNP", "INVALID_SOURCE":
		return true
	default:
		return false
	}
}

// setLastUserPlayStart binds the webui's LastUserPlayStart, so a forced pass
// does not write into a play that is still starting (#1322). Bound by the
// agent once the webui server exists, which is after the loop has started;
// see the late-bound seams in reconciler for why that is an atomic.
func (r *reconciler) setLastUserPlayStart(fn func() time.Time) {
	if fn == nil {
		r.lastUserPlayStart.Store(nil)
		return
	}
	r.lastUserPlayStart.Store(&fn)
}

// setQuietWakeEpisodeActive binds the webui's QuietWakeEpisodeActive: whether
// STR woke this speaker for a group moments ago (#900). Late-bound like
// setLastUserPlayStart.
func (r *reconciler) setQuietWakeEpisodeActive(fn func() bool) {
	if fn == nil {
		r.quietWakeEpisodeActive.Store(nil)
		return
	}
	r.quietWakeEpisodeActive.Store(&fn)
}

// setGroupFollower binds the check whether this speaker follows a group or
// stereo pair (#1077): the stereo-pair record STR keeps in marge first (a
// pair formed through STR leaves the zone store empty), the speaker's own
// zone second. Late-bound like setLastUserPlayStart.
func (r *reconciler) setGroupFollower(fn func() (bool, string)) {
	if fn == nil {
		r.groupFollower.Store(nil)
		return
	}
	r.groupFollower.Store(&fn)
}

// setLibraryQueueBusy binds the webui's LibraryQueueBusy: whether STR's
// library queue has the speaker, or just saw it drop one of its tracks.
// Late-bound like setLastUserPlayStart.
func (r *reconciler) setLibraryQueueBusy(fn func() bool) {
	if fn == nil {
		r.libraryQueueBusy.Store(nil)
		return
	}
	r.libraryQueueBusy.Store(&fn)
}

// sourcePlayStateNow is sourcePlayState with STR's own library queue counted
// as a play. A folder track the speaker dropped in a Wi-Fi outage leaves it
// on INVALID_SOURCE, which reads as idle, while the queue watcher is about to
// hand the track over again (webui queuemiddrop.go). Field diagnostic, ST20,
// v1.20.1: a held forced re-sync was released by exactly that read and
// rewrote all six keys in the middle of the repair. So while the queue is
// active, or for a minute after the watcher saw such a drop, both write
// paths read the speaker as playing (forcedWriteBusy), with the hold's usual
// ceiling.
func (r *reconciler) sourcePlayStateNow(boxHost string) (src string, playing, paused, ok bool) {
	src, playing, paused, ok = r.sourcePlayState(boxHost)
	if ok && (playing || paused) {
		return src, playing, paused, ok
	}
	if fn := r.libraryQueueBusy.Load(); fn == nil || !(*fn)() {
		r.libraryHoldLogged.Store(false)
		return src, playing, paused, ok
	}
	if r.libraryHoldLogged.CompareAndSwap(false, true) {
		r.logger.Info("preset reconcile: STR's library queue has the speaker, counting it as playing for preset writes",
			"source", src)
	}
	return src, true, paused, true
}

// groupWakeSettling reports whether STR woke this speaker for a group
// operation moments ago. See webui.QuietWakeEpisodeActive for why the preset
// reconcile has to know. Unbound, it reads as "no group wake in progress".
func (r *reconciler) groupWakeSettling() bool {
	fn := r.quietWakeEpisodeActive.Load()
	return fn != nil && (*fn)()
}

// presetWriteGroupFollower reports whether the preset writes must be skipped
// because this speaker follows a group, and why. A follower's firmware refuses
// every AddPreset while it is in GroupSlave, so writing presets into it is
// wasted NAND writes and, worse, a log that claims keys were healed when
// nothing was stored. Unbound, it reads as "not a follower".
func (r *reconciler) presetWriteGroupFollower() (bool, string) {
	fn := r.groupFollower.Load()
	if fn == nil {
		return false, ""
	}
	return (*fn)()
}

// userPlayStartWindow is how long after an app or phone play the speaker may
// still be on its way to the stream: woken from standby, switching off its
// own source, buffering. A wake that the firmware takes its time over plus a
// push, measured on a Wave (#1322), fits inside it.
const userPlayStartWindow = 45 * time.Second

// startHoldRelook is when a sleeping speaker whose keys were held for a play of
// a moment ago is looked at again: once that play's start window is over. The
// look passes every guard anew, so a wake or a newer play still holds it.
const startHoldRelook = userPlayStartWindow + 5*time.Second

// userPlayStartingHold reports whether a forced key write must wait because a
// play the user asked for is still starting. The box then reads a transitional
// source that looks free (INVALID_SOURCE, UPNP not yet playing, STANDBY while
// it wakes), and writing the native presets there switches it to
// LOCAL_INTERNET_RADIO and kills the start. A #1322 bundle shows exactly that:
// a Wave woken for a folder, the held pass released the moment the source
// went INVALID_SOURCE, two full re-syncs, and the first track never played.
// Audio that already flows is forcedWriteHold's business, not this one's.
func userPlayStartingHold(src string, playing, playKnown bool, sinceUserPlay time.Duration) bool {
	if sinceUserPlay < 0 || sinceUserPlay >= userPlayStartWindow {
		return false
	}
	if playKnown && playing {
		return false
	}
	switch src {
	case "INVALID_SOURCE", "UPNP", "STANDBY", "":
		return true
	}
	return false
}

// sinceLastUserPlay is how long ago a user last asked for playback, -1 when
// unknown or never.
func (r *reconciler) sinceLastUserPlay() time.Duration {
	fn := r.lastUserPlayStart.Load()
	if fn == nil {
		return -1
	}
	at := (*fn)()
	if at.IsZero() {
		return -1
	}
	return time.Since(at)
}

// forcedPlayHoldCeiling bounds how long a forced re-sync may wait for playback
// to stop. Hardware keys that are not registered are silent damage nobody sees
// until they press one, so the wait must end. Five minutes is long enough to
// cover a track, short enough that a key is never dead for a whole album.
const forcedPlayHoldCeiling = 5 * time.Minute

// forcedPlayHoldRetry is how often the held pass re-asks the box. One
// now_playing read per interval, and only while a forced pass is actually
// waiting, so a speaker that is not being written to is never polled for this.
const forcedPlayHoldRetry = 30 * time.Second

// userPlayStartHoldRetry is the re-check while a play is starting: short,
// because the window itself is short and the keys should register right after.
const userPlayStartHoldRetry = 5 * time.Second

// forcedWriteHold decides whether a forced full re-sync must wait because audio
// is flowing right now.
//
// The write itself is the problem, not the source it happens on: six AddPresets
// name UPNP and the firmware activates that source, so the box leaves whatever
// it is rendering. Until now only the 20-minute insurance pass was gated at all
// (resyncSafeSource, on the source NAME), while every FORCED asker - power-wake,
// standby-exit, reconnect, paired, 1036 - wrote unconditionally.
//
// Field evidence, ST20 on v0.9.55, 2026-08-22 20:55: the user switched the box
// on, STR resumed his station over UPnP and it was playing (ICY titles at
// :27.5 and :29.4), then the power-wake re-sync wrote six slots at :32.4. The
// source flipped UPNP -> LOCAL_INTERNET_RADIO -> STANDBY within 290 ms and the
// music was gone after six seconds. STR's own forensics line names it:
// "the box changed source across a preset write, before=UPNP after=STANDBY".
//
// A hold, never a skip: the keys still have to end up registered, so the wait
// on STR's OWN playback is bounded and the pass runs anyway once the ceiling
// passes, provided the speaker is actually missing a key or the ask came from a
// dead-key press or a re-login wipe (ceilingRunsPass, checked by the caller).
// Otherwise a speaker that lists every key keeps holding until
// the music stops: a rewrite of listed keys is not worth an interruption, and
// writing them into a playing speaker every five minutes is what the
// 2026-10-26 bundles caught.
//
// One case does not wait for the ceiling: keys STR's own account re-assert or
// a later account read dropped, all in the native form, on a native station
// that has settled. They are written on their own (writeDroppedKeys,
// reassertdrop.go, #2829).
//
// The FIRST full registration after the agent starts is not held for STR's own
// playback. A just-started agent may find the box already playing, and holding
// there would leave the hardware keys unregistered for the whole session - the
// regression #4 was about. everFullDone false means that first pass has not
// happened yet.
//
// A source the listener chose outside STR (userChosenSource) is the exception
// to both rules (#1035). A field bundle's write ledger recorded two complete
// six-slot sweeps while the speaker played AirPlay: the ceiling ran out and
// wrote anyway, and the first pass after an agent start was never held at all.
// Each write makes the firmware touch its source, so the listener drops out of
// AirPlay, Bluetooth or AUX mid-stream. Nothing STR does will ever end that
// session, so a ceiling there only means "interrupt it in five minutes". The
// pass is held for as long as the box stays there instead, and runs the moment
// it leaves: the held pass re-reads the box every forcedPlayHoldRetry, and
// STANDBY or STR's own idle source release it. A box that never leaves such a
// source keeps the registrations it already has; the firmware stores them.
//
// Audio is not the only thing a write interrupts, which is what #961 cost. A
// speaker in Bluetooth pairing mode reports playStatus INVALID, so the play
// test above says "not playing" and the hold waved the write through. That
// reporter's ledger reads addpreset@BLUETOOTH 3, and his box flipped
// BLUETOOTH -> LOCAL_INTERNET_RADIO -> BLUETOOTH four times inside six seconds
// while his PC was searching for it. So the source NAME decides too, exactly as
// it has for the insurance pass since 2026-08-02.
func forcedWriteHold(src string, playing, playKnown, everFullDone bool, heldSince, now time.Time) (hold, ceilingHit bool) {
	if isSetupSource(src) {
		// No playback ceiling and no first-pass exception: see isSetupSource.
		// The setup hold has its own ceiling, setupWriteHold, which only runs
		// once the speaker is on a network.
		return true, false
	}
	if !forcedWriteBusy(src, playing, playKnown) {
		return false, false
	}
	if userChosenSource(src) {
		// No ceiling, and the first pass too: see above.
		return true, false
	}
	if !everFullDone {
		return false, false
	}
	if heldSince.IsZero() {
		return true, false
	}
	if now.Sub(heldSince) >= forcedPlayHoldCeiling {
		return false, true
	}
	return true, false
}

// isSetupSource reports whether the speaker is in its setup: the SETUP source
// or any of the SETUP_* family. A forced pass is never written into it, however
// long it has been held. A preset write makes the firmware touch its source,
// and a speaker in setup is either being provisioned by the person at it
// (Bose's setup page) or raising its own setup access point because it has no
// network; the write helps neither and can end the setup. Field case,
// Series-I ST20 2026-10-28: "forced pass ran anyway, the hold ceiling passed
// ... source=SETUP heldFor=5m1s". The pass runs once the source leaves setup;
// the leave-setup watcher clears a merely stuck SETUP source within seconds,
// so a networked speaker is not held for long. Where the source stays SETUP on
// a speaker that is already on the network, setupWriteHold ends the wait.
func isSetupSource(src string) bool {
	return strings.HasPrefix(src, "SETUP")
}

// forcedSetupHoldCeiling bounds how long a forced pass waits on a speaker that
// reports a setup source while it HAS a default gateway. A Portable that
// finished Bose's setup page can keep reporting SETUP (its /setup stays at
// SETUP_AP_OOB), and so can a #873 speaker; without a ceiling its hardware
// keys would never be registered. Ten minutes leaves room for someone still
// working through the setup page after the speaker joined.
const forcedSetupHoldCeiling = 10 * time.Minute

// setupWriteHold decides whether a forced pass on a speaker in setup keeps
// waiting. gateway is the IPv4 default gateway ("" or "0.0.0.0" for none),
// netSince is when the speaker was first seen with a gateway in this stretch of
// setup (zero for not yet), and the updated value is returned for the next
// call. Without a gateway the speaker is being provisioned or is raising its
// own access point for lack of a network, and the hold has no ceiling: the
// clock restarts every time the gateway goes away. With one, the hold ends
// forcedSetupHoldCeiling after the gateway was first seen.
func setupWriteHold(gateway string, netSince, now time.Time) (hold bool, since time.Time) {
	if gateway == "" || gateway == "0.0.0.0" {
		return true, time.Time{}
	}
	if netSince.IsZero() {
		netSince = now
	}
	return now.Sub(netSince) < forcedSetupHoldCeiling, netSince
}

// userChosenSource reports whether src is a source the listener picked outside
// STR: AirPlay, Bluetooth, AUX, the speaker's own Spotify Connect, a TV input.
// It is the same allowlist logic as resyncSafeSource and for the same reason:
// the input sources are named differently per model, so everything that is not
// STR's own (UPNP, LOCAL_INTERNET_RADIO, INVALID_SOURCE) or not a session at
// all (STANDBY, unreadable, and the out-of-box SETUP source a box can be left
// on after a network install) counts as the listener's choice. A forced write
// is held on these without a ceiling, because STR's playback never ends them.
func userChosenSource(src string) bool {
	switch src {
	case "", "STANDBY", "SETUP", "LOCAL_INTERNET_RADIO":
		return false
	}
	return !resyncSafeSource(src)
}

// forcedWriteBusy reports whether the box is doing something the write would
// take away from it: audio is flowing, or it sits on a source somebody chose.
// Both write paths pass playing true for a PAUSED play too
// (boxSourcePlayState): a paused file on UPNP is still somebody's play, and the
// write switches the speaker off it (field bundle, ST10, 2026-10-31).
//
// STANDBY and an unreadable source are the two additions over resyncSafeSource.
// A sleeping box is the ideal moment to register hardware keys and holding
// there would delay every wake by the ceiling, and a now_playing read that
// failed says nothing at all: letting one slow answer defer the write for five
// minutes would strand the keys on a box that is merely busy booting.
func forcedWriteBusy(src string, playing, playKnown bool) bool {
	if playKnown && playing {
		return true
	}
	switch src {
	case "", "STANDBY":
		return false
	case "LOCAL_INTERNET_RADIO":
		// STR's OWN source on a native-preset box, and the same argument that
		// puts UPNP on the allowlist applies to it: a station that has stopped
		// is STR's leftover source, not something the user is listening to.
		// Without this a box idling on a stopped native station counts as busy
		// and defers the dead-key self-heal (#342) by the full ceiling, and
		// that heal's whole promise is that a dead key comes back in seconds.
		// Only when the play state was actually READ. An unreadable box on this
		// source may well be playing, and guessing wrong there is the #961
		// interruption again.
		return !playKnown || playing
	}
	return !resyncSafeSource(src)
}

// forcedHoldReason names which of the conditions held the pass, so a bundle
// says whether a stream, a paused play or a pairing session was protected.
func forcedHoldReason(src string, playing, paused, playKnown bool) string {
	if playKnown && playing {
		return "playing"
	}
	if playKnown && paused {
		return "paused"
	}
	if !forcedWriteBusy(src, playing, playKnown) {
		return "free"
	}
	return "user-chosen source"
}

// ceilingRunsPass decides whether a forced pass held on STR's own playback
// runs once the hold ceiling has passed. A pass whose ask saw dead keys the
// list still shows (keysDead, askerExpectsDeadKeys) runs without reading the
// list. Any other pass runs only when the list readably lacks a key; a list
// that lists every key, or cannot be read, keeps the pass waiting for the music
// to stop.
func ceilingRunsPass(keysDead bool, readMissing func() ([]int, error)) (run bool, missing []int, err error) {
	if keysDead {
		return true, nil, nil
	}
	missing, err = readMissing()
	return err == nil && len(missing) > 0, missing, err
}

// keysMissingOnBox reads the speaker's preset list and returns the keys STR
// wants on it that it does not list. The forced pass reads it when its hold
// ceiling passes, to tell keys that are gone from keys that are merely
// rewritten.
func (r *reconciler) keysMissingOnBox() ([]int, error) {
	entries, err := fetchBoxPresetsFullFn(r.boxHost)
	if err != nil {
		return nil, err
	}
	// Right after STR's account re-assert every key reads missing (#2479):
	// the re-assert dropped them and the reconcile's own pass writes them
	// back. At a hold ceiling that would run the forced pass into the music
	// for them. Unreadable instead: the pass waits.
	if emptyListIsNoEvidence(entries, nil) {
		return nil, errReonboarding
	}
	all := r.store.All()
	return slotsMissingOnBox(boxRowPresets(all), placeholderSlots(r.wh, all), entries), nil
}

// asleepWriteQuiet is how long the speaker must not have read its account
// before the first, second and third write of lost keys into one sleep. The
// keys have to be on a sleeping speaker: from standby an ST10, a Wave and a
// CineMate report no press on a preset key that STR could read, and an empty
// key does nothing by itself, so the morning's press would be lost. A write
// starts the deep-standby countdown over (#119), so there is one per loss at
// most, the pauses grow, and after the third the keys wait for the wake: an
// evening of trying out music servers costs two writes, and a firmware that
// keeps reading its account cannot keep the speaker from its deep sleep. The
// second and third are for later losses only: a write that failed is not
// tried again before the wake (gateRetryForce).
var asleepWriteQuiet = [...]time.Duration{2 * time.Minute, 30 * time.Minute, 2 * time.Hour}

// asleepWriteDue reports whether lost keys may be written into a speaker that
// reads src asleep: once, and again only after another account read or for a
// key that needs a placeholder since. An unreadable speaker gets nothing.
func (r *reconciler) asleepWriteDue(src string) bool {
	if src != "STANDBY" || r.asleepWrites >= len(asleepWriteQuiet) {
		return false
	}
	read := lastLateAccountRead()
	if r.asleepWrites > 0 && !read.After(r.asleepWriteAt) && r.placeholderSig() == r.asleepHolders {
		return false
	}
	return reonboardNow().Sub(read) >= asleepWriteQuiet[r.asleepWrites]
}

// startingUnderWrite names what has just begun on the speaker that a key write
// would break although the speaker reads idle, "" for nothing. The ordinary
// pass asks it; a forced one waits each of these out (forcedPassMayRun).
func (r *reconciler) startingUnderWrite(src string, playing, playKnown bool) string {
	switch {
	case r.groupWakeSettling():
		return "woken for a group"
	case r.recallActiveWithin(15 * time.Second):
		return "a preset key was just pressed"
	case userPlayStartingHold(src, playing, playKnown, r.sinceLastUserPlay()):
		return "a play is still starting"
	}
	return ""
}

// sourceAsleep reports whether a now_playing source means standby. An
// unreadable speaker counts too, as at every other gate of the key writes.
func sourceAsleep(src string) bool { return src == "STANDBY" || src == "" }

// keyLost reports whether the speaker's list lacks a key it should hold: one
// of the store's, or a placeholder. The key of a service the speaker does not
// offer (skips) is not one: it cannot be written back anyway.
func keyLost(want map[int]bool, boxLocs map[int]string, skips []nativeSlotSkip) bool {
	for slot := range want {
		skipped := slices.ContainsFunc(skips, func(s nativeSlotSkip) bool { return s.Slot == slot })
		if _, onBox := boxLocs[slot]; !onBox && !skipped {
			return true
		}
	}
	return false
}

// slotsMissingOnBox lists, sorted, the store's slots and placeholder keys
// (placeholderKeys) the box's list lacks. A native service key (Pandora, iHeartRadio) is left out:
// it is the speaker's own item, written back only while the speaker offers
// the service (nativeslots.go), so a forced pass could not restore it anyway.
func slotsMissingOnBox(stick []presets.Preset, hookSlots []int, entries []boxPresetEntry) []int {
	listed := make(map[int]bool, len(entries))
	for _, e := range entries {
		listed[e.Slot] = true
	}
	want := map[int]bool{}
	for _, p := range stick {
		if !p.IsNative() {
			want[p.Slot] = true
		}
	}
	for _, slot := range hookSlots {
		want[slot] = true
	}
	var missing []int
	for slot := 1; slot <= presets.BoxSlots; slot++ {
		if want[slot] && !listed[slot] {
			missing = append(missing, slot)
		}
	}
	return missing
}

func (r *reconciler) reconcileOnce(forceFull bool) bool {
	store, boxHost, logger, wh := r.store, r.boxHost, r.logger, r.wh
	dropped, dropPending := r.keyDropPending()
	all := store.All()
	stick := boxRowPresets(all)
	// Keys with a webhook or a second-row station need a placeholder even when
	// row 1 is completely empty, which is the shape the second #536 reporter
	// was in (no presets anywhere, six dead keys, and a webhook that could
	// never fire) and the #1910 one (stations saved only on double presses).
	holders := placeholderKeys(wh, all)
	if len(stick) == 0 && len(holders) == 0 {
		// Nothing to register, but the box may still list the keys of a
		// removed install (#882): read once, prune them, then idle at the
		// maintenance cadence. See preset_recovery.go.
		return pruneStaleKeysOnEmptyStore(store, wh, boxHost, logger)
	}
	// A forced full re-sync is exactly the moment the box's source registration
	// may have changed (it follows a re-association or a box that just became
	// ready), so do not decide the preset form from a stale cached verdict.
	if forceFull {
		invalidateNativeRadioReady()
	}
	// Do not push presets while the box is still in out-of-box setup.
	// In OOB the Marge state machine is NotAssociated, so every
	// AddPreset fails with "MargeHSM is in the wrong state" and just
	// spams BoseApp's log (and ours) once per cycle. Wait until the box
	// has joined a network. Live-observed on a taigan Portable in OOB,
	// 2026-05-31.
	setupState, oob := boxSetupReadFn(boxHost)
	if oob {
		logger.Debug("preset reconcile: box still in OOB setup (MargeHSM not associated), skipping until it joins a network")
		return false
	}
	entries, err := fetchBoxPresetsFullFn(boxHost)
	if err != nil {
		logger.Debug("preset reconcile: box presets not readable", "err", err)
		return false
	}
	// An empty list right after STR's own account re-assert is that
	// re-assert's doing: the speaker dropped its keys and this pass writes them
	// back at once, logged as such rather than as a loss (#2479). An empty list
	// while the speaker reports a setup in progress holds the pass. The hold
	// flag keeps initialSync from writing every slot meanwhile; it stays set
	// until this pass is done, so the full-write stamp below is in place before
	// initialSync looks at it.
	if len(entries) == 0 {
		r.reonboardHold.Store(true)
		defer r.reonboardHold.Store(false)
	}
	setupHold, reassertDrop := r.presetListEvidence(entries, setupState, len(stick))
	if setupHold {
		return false
	}
	// The read this pass makes anyway refreshes the webui's box-preset cache
	// (#882): that cache was fed only by gabbo frames and the boot seed, so it
	// could serve the desktop a list hours stale. No extra :8090 read, no
	// timer; the composition root decides what an empty list means.
	publishBoxPresetList(entries)
	boxLocs := make(map[int]string, len(entries))
	for _, e := range entries {
		boxLocs[e.Slot] = e.Location
	}
	// Add the STR store presets the box is missing (or all, on a forced full
	// re-sync). strSlots also drives the prune pass below.
	//
	// A slot the box already has is rewritten in one more case: it still holds
	// the old UPnP form while this box can take a native radio station. That is
	// the migration for every speaker installed before native presets existed.
	// Without it nothing would ever change on them, because the slot is present
	// and a present slot is never re-written.
	strSlots := map[int]bool{}
	var missing []boxcli.PresetSpec
	migrated, reverted, reowned := 0, 0, 0
	for _, p := range stick {
		strSlots[p.Slot] = true
		if p.IsNative() {
			// A Pandora or iHeartRadio key: never STR's stream form, see
			// nativeslots.go. Planned below, after this loop.
			continue
		}
		native := nativePresetLocation(context.Background(), boxHost, p)
		loc, onBox := boxLocs[p.Slot]
		boxHasNative := onBox && isNativeRadioLocation(loc)
		upgradable := onBox && native != "" && !boxHasNative && isOwnBoxPresetLocation(loc)
		// The reverse case matters just as much: the slot is stored natively but
		// this box can no longer take that form (the radio source did not
		// register on this boot, or the native write was latched off). Leaving it
		// would point a hardware key at a source the box cannot enter, which is a
		// DEAD key - strictly worse than the UPnP form it replaced. Put it back.
		stale := boxHasNative && native == ""
		// A slot the box already holds natively is otherwise left alone, and
		// that is right: every write wakes the speaker and restarts its standby
		// countdown. One case has to be an exception. Until v0.9.36 a station
		// logo was judged by the file extension of its URL, so stations whose
		// logo came from the icon fallback (it answers .ico URLs with PNG bytes)
		// had STR's stand-in written into the slot. The judgement is fixed, but
		// the slot keeps what it was given, and the owner sees one station with
		// a picture and the next without and cannot tell why.
		//
		// So: repair a slot that carries our stand-in when the preset now
		// resolves to a real picture. The condition stops holding as soon as the
		// rewrite lands, so this is one write per affected slot, once, and never
		// a recurring one.
		relogo := boxHasNative && native != "" &&
			webui.StationLocationCarriesStandInLogo(loc) &&
			!webui.StationLocationCarriesStandInLogo(native)
		// The second exception: a native slot the speaker stored ITSELF. Its
		// hold-to-store gesture keeps the playing item as is, so the slot
		// fetches whatever the station was playing from (the ad-hoc raw proxy
		// of an app play) rather than this slot's own stream proxy. STR's store
		// got the station from marge at that moment (holdstore.go); the slot
		// is rewritten once onto its own form, and the condition stops holding
		// as soon as that lands, so this too is one write per slot.
		//
		// The same goes for a slot under its own number with another station's
		// name: the write after a swap did not reach the speaker.
		reown := boxHasNative && native != "" &&
			(!webui.NativeLocationIsOwnSlotProxy(loc, p.Slot) || !webui.NativeLocationsNameSameStation(loc, native))
		switch {
		case upgradable:
			migrated++
		case stale:
			reverted++
		case reown:
			reowned++
		}
		if forceFull || !onBox || upgradable || stale || relogo || reown {
			missing = append(missing, boxcli.PresetSpec{
				Slot: p.Slot, Name: p.Name, StreamURL: boxPresetURL(p),
				NativeLocation: native,
			})
		}
	}
	// Claim the placeholder keys AFTER the store loop, so a slot that has a
	// real preset is never treated as one (placeholderKeys already excludes
	// those, this ordering just keeps strSlots authoritative for the prune).
	//
	// strSlots is set for every placeholder key, including the ones left alone
	// by placeholderWrites, so the prune cannot delete the placeholder it just
	// wrote. Turning the webhook off or clearing the second-row station drops
	// the key out of holders again, which drops it out of strSlots, and the
	// existing prune pass removes the placeholder by itself.
	for _, k := range holders {
		strSlots[k.slot] = true
	}
	if writes := placeholderWrites(holders, boxLocs, forceFull, foreignHeldSlotsFn()); len(writes) > 0 {
		missing = append(missing, writes...)
		slots := make([]int, 0, len(writes))
		for _, w := range writes {
			slots = append(slots, w.Slot)
		}
		logger.Info("preset reconcile: placing a placeholder on keys with only a webhook or a second-row station, an empty key is refused by the box and never reports its press (#536, #1910)",
			"slots", slots)
	}
	if migrated > 0 {
		logger.Info("preset migration: rewriting UPnP slots as native radio stations, so the box activates its own hardware keys instead of refusing them (1036)",
			"slots", migrated)
	}
	if reverted > 0 {
		logger.Warn("preset migration: the box no longer offers the native radio source, putting those slots back on the UPnP form so the keys keep working",
			"slots", reverted)
	}
	if reowned > 0 {
		logger.Info("preset reconcile: rewriting slots that hold another station than STR's store (a hold on the speaker, or a write it missed)",
			"slots", reowned)
	}
	// Native service keys (Pandora, iHeartRadio): written back as their own
	// ContentItem only when the speaker does not already hold it, and only
	// while it offers the service. Never deleted.
	nativeWrites, nativeSkips := planNativeSlots(stick, entries, lazySourceReady(boxHost))
	logNativeSkips(nativeSkips, logger)
	r.keysGone = keyLost(strSlots, boxLocs, nativeSkips)
	syncFailed := false
	// The FORCED pass is held while the box is on a source somebody picked
	// (forcedWriteHold, above). The routine pass was not, and it writes too:
	// a slot that falls out of the box's own /presets list is healed right
	// here, with no source check at all. So the #961 interruption could still
	// arrive through this door, on a speaker that happened to lose a key while
	// its owner was pairing a phone or listening on AUX.
	//
	// Hand it to the forced pass instead of writing now. That one already has
	// the bounded hold, the five-minute ceiling and the log line saying what
	// was protected, so the key is still registered shortly after the source
	// frees up, or at the ceiling at the latest.
	//
	// A sleeping speaker that LOST keys gets them a bounded number of times
	// (asleepWriteQuiet): each write starts its deep-standby countdown over
	// (#119), and the maintenance passes of one field hour put twenty of them
	// into a sleeping ST10. After that they wait for the wake, which asks for
	// the full write itself (standby-exit). Keys the speaker still lists are
	// rewritten as before: that is one write each, once.
	asleepWrite, held := false, false
	if (len(missing) > 0 || len(nativeWrites) > 0) && !forceFull {
		if src, playing, paused, playKnown := r.sourcePlayStateNow(boxHost); forcedWriteBusy(src, playing || paused, playKnown) {
			logger.Info("preset reconcile: missing slots held, the write would take the box off what it is doing",
				"reason", forcedHoldReason(src, playing, paused, playKnown), "source", src, "slots", len(missing)+len(nativeWrites))
			held = true
			if dropPending {
				// Not left to a budget a wake used up a moment ago: the keys
				// are known to be gone.
				r.asks.last.Store(0)
			}
			r.asks.request(logger, "missing-slots-held")
			missing = nil
			nativeWrites = nil
		} else if why := r.startingUnderWrite(src, playing || paused, playKnown); why != "" {
			logger.Info("preset reconcile: missing slots held, the write would break what has just started",
				"reason", why, "source", src, "slots", len(missing)+len(nativeWrites))
			held = true
			r.keysHeld = true
			// Awake, the forced pass takes over at once and waits it out. Asleep,
			// the wake's own ask ends the wait.
			r.recheck.Store(!sourceAsleep(src) || r.recheck.Load())
			// Switched off right after a play, no wake may follow for hours.
			// A group wake is not looked at again: its own ask comes.
			r.startHeldAsleep = src == "STANDBY" && !r.groupWakeSettling()
			missing = nil
			nativeWrites = nil
		} else if sourceAsleep(src) && r.keysGone &&
			reonboardNow().Sub(r.started) > accountResyncBootWindow {
			if asleepWrite = r.asleepWriteDue(src); !asleepWrite {
				logger.Info("preset reconcile: the speaker sleeps, its missing keys wait for its account to settle or for the wake (#119)",
					"source", src, "slots", len(missing)+len(nativeWrites), "writesThisSleep", r.asleepWrites)
				held = true
				r.keysHeld = true
				missing = nil
				nativeWrites = nil
			}
		}
	}
	// A group or stereo-pair FOLLOWER refuses every preset write: its firmware
	// logs "AddPreset - failed due to invalid SourceID" for each one while it
	// sits in GroupSlave. The forced full re-sync after the box became ready
	// still wrote all six into a follower of an ST10 pair, and because the
	// slots were already on the box, the readback found them and the log said
	// "healed" six times (#1077). Skip the writes while this speaker follows;
	// the box keeps the keys it has, and the regular pass writes whatever is
	// missing once it stands alone again. No extra polling: the check runs
	// only when this pass has something to write.
	if len(missing) > 0 || len(nativeWrites) > 0 {
		if follower, why := r.presetWriteGroupFollower(); follower {
			logger.Info("preset reconcile: writes skipped, this speaker follows a group and its firmware refuses preset writes until it stands alone",
				"reason", why, "slots", len(missing)+len(nativeWrites), "forced", forceFull)
			held = true
			missing = nil
			nativeWrites = nil
		}
	}
	// restored counts the store's keys this pass put back on a box that had
	// lost them, for the display notice after a reboot (displaynotices.go).
	restored := 0
	if asleepWrite && len(missing)+len(nativeWrites) > 0 {
		r.asleepWrites++
		r.asleepWriteAt, r.asleepHolders = reonboardNow(), r.placeholderSig()
		logger.Info("preset reconcile: the speaker sleeps and has lost keys, writing them back once so the next press on it plays",
			"slots", len(missing)+len(nativeWrites), "writesThisSleep", r.asleepWrites)
	}
	var lostSlots []int
	for _, spec := range missing {
		if _, onBox := boxLocs[spec.Slot]; !onBox {
			lostSlots = append(lostSlots, spec.Slot)
		}
	}
	for _, p := range nativeWrites {
		if _, onBox := boxLocs[p.Slot]; !onBox {
			lostSlots = append(lostSlots, p.Slot)
		}
	}
	writtenBack := noteKeyWriteBack(lostSlots)
	if len(nativeWrites) > 0 {
		took := writeNativeSlots(boxHost, nativeWrites, logger)
		for _, slot := range took {
			noteKeyWritten(slot)
		}
		restored += len(took)
	}
	if len(missing) > 0 {
		r.noteFullWrite(forceFull, reassertDrop)
		if forceFull {
			logger.Info("preset reconcile: full re-sync after box became ready (registers hardware buttons)", "slots", len(missing))
		} else {
			logger.Info("preset reconcile: missing slots on box, syncing", "missing", len(missing))
		}
		// SyncAllPresets returns ONLY failed slots; the old nil-check here
		// could never fire, so healed slots never logged and - worse -
		// persistent AddPreset failures were swallowed silently, invisible
		// in every diagnostic bundle (#342).
		// Forensics for the "the speaker turns itself on" reports (#486 and
		// the 2026-08-02 bundle): AddPreset names UPNP as its source, and the
		// firmware appears to ACTIVATE that source on the write, so a re-sync
		// into a sleeping box can wake it. The ledger already records the
		// source before the write; capture it again right after so a bundle
		// shows the flip as cause and effect instead of correlation, and name
		// which slot the batch started with (the flip lands ~23-43 ms in, i.e.
		// during the FIRST AddPreset, not the batch as a whole).
		srcBefore := r.nowPlayingSource(boxHost)
		// The firmware's refusal of a write arrives in its syslog, not in the
		// CLI answer; anything stamped from here on belongs to this sweep.
		sweepStart := time.Now()
		boxwrites.NoteN("addpreset", srcBefore, len(missing))
		errs := boxcli.SyncPresets(context.Background(), boxHost, missing, noteKeyWritten)
		writesDone := time.Now()
		if srcAfter := r.nowPlayingSource(boxHost); srcAfter != srcBefore {
			logger.Warn("preset forensics: the box changed source across a preset write",
				"before", srcBefore, "after", srcAfter, "slots", len(missing),
				"firstSlot", missing[0].Slot, "forced", forceFull)
		}
		// "Accepted by the CLI" is not "on the box". The firmware takes an
		// AddPreset it will not keep and stores nothing, and it does that in
		// bulk while it is between sources: a speaker whose write ledger reads
		// addpreset@INVALID_SOURCE eight times over had four slots logged as
		// healed and four dead hardware keys (2026-09-27). The log said the
		// opposite of the truth, which cost a day of looking in the wrong place.
		//
		// So nothing claims to have healed until the box has been read back. The
		// native path below does its own readback and re-write on top; this one
		// covers every form, which is what was missing, because the UPnP form
		// got no verification at all.
		var accepted []boxcli.PresetSpec
		for _, spec := range missing {
			if serr, failed := errs[spec.Slot]; failed {
				syncFailed = true
				logger.Warn("preset reconcile: AddPreset failed", "slot", spec.Slot, "err", serr)
				continue
			}
			accepted = append(accepted, spec)
		}
		if len(accepted) > 0 {
			landed, lost := splitWritesByWhatTheBoxKept(boxHost, accepted)
			healed, kept := splitHealedFromRewritten(landed, boxLocs)
			for _, slot := range healed {
				logger.Info("preset reconcile healed", "slot", slot)
				if _, inStore := store.Get(slot); inStore {
					restored++ // not a placeholder key
				}
			}
			// kept were on the box before the write, so finding them after it
			// proves nothing: a refused rewrite reads exactly the same. The
			// firmware's own refusal lines decide (presetwriteverify.go), matched
			// to the slots they can belong to: the expected account-copy refusal
			// of a UPnP-form key is not one, and re-asking for it looped a
			// forced pass every five minutes on a playing speaker (2026-10-26).
			//
			// Every spec the sweep sent counts for the UPnP-form refusals, the
			// ones the CLI rejected too, and the refusals are read only once
			// the last write's own refusal has had time to arrive (no timer: an
			// inline wait of at most a few seconds, only when the sweep ended
			// on a UPnP-form write and only when there is anything to judge).
			swept := sweptSpecs(missing)
			if len(kept) > 0 {
				if wait := refusalSettleWait(swept, writesDone, time.Now()); wait > 0 {
					r.sleep(wait)
				}
			}
			verdict := judgeSweepRefusals(swept, kept, firmwarePresetRefusalsSince(sweepStart))
			refused := reportRewrittenSlots(logger, kept, verdict)
			if len(kept) > 0 {
				if ask, streak, wait := noteRewriteOutcome(refused, time.Now()); ask {
					r.asks.request(logger, "refused-rewrite")
				} else if refused {
					logger.Info("preset reconcile: the speaker refused the rewrite again, backing off before asking for another re-sync",
						"streak", streak, "backoffLeft", wait.Round(time.Second).String())
				}
			}
			if len(lost) > 0 {
				syncFailed = true
				logger.Warn("preset reconcile: the box accepted these writes and kept none of them; the hardware keys for them are dead until a retry lands",
					"slots", lost, "source", r.nowPlayingSource(boxHost))
			}
		}
		// Read the slots back before believing the sweep, and re-write the ones
		// that did not land. A native AddPreset the firmware does not like is
		// accepted at the CLI and stores NOTHING, which reads as six healed
		// slots in the log while the hardware keys are dead.
		//
		// Retrying matters because the misses are not random: measured on an
		// ST10 across several reboots, it is the FIRST writes of the first
		// sweep after a boot that vanish (the store is written in a fixed
		// order and slots 2 and 3 lead it), while the UPnP form for the very
		// same slots succeeds moments later. So the firmware is briefly
		// willing to take a preset but not yet able to keep a native one, even
		// though it already advertises the radio source as READY. A short
		// backoff turns that into a non-event.
		if wroteNative(missing) {
			if lost := verifyNativeWrites(boxHost, missing, func(_ int, spec boxcli.PresetSpec) bool {
				return specStillWanted(store, spec)
			}, logger); len(lost) > 0 {
				disableNativePresets(fmt.Sprintf("slots %v stayed empty after a native write", lost))
				syncFailed = true // keep the fast cadence so UPnP is restored now
			} else {
				noteNativeWriteLanded()
			}
		}
	}
	writtenBack()
	if dropPending && !held && !syncFailed {
		// Every key the drop took is back, so nothing waits for a station to
		// write into any more.
		r.dropSettled = dropped
	}
	noteKeysRestored(restored)
	// Prune STR-owned box presets the store no longer backs, so a stale preset
	// from an earlier install does not linger as a dead button. The box's Bose
	// firmware keeps its preset list across an STR reinstall, but STR's store is
	// fresh, so those slots show a name yet cannot play (the store stream URL is
	// gone) - the reporter saw old presets reappear after a reinstall and not
	// work. Remove ONLY locations STR itself wrote (strict boxurl shape, not the
	// loose "/stream/" substring match, which could misread a foreign Icecast
	// URL containing /stream/ as STR-owned and delete a working box preset); a
	// foreign preset (e.g. a box-cached Deezer entry) or any slot STR does have
	// is left untouched. The selection is staleStrSlots (preset_recovery.go),
	// which since #882 also recognises the relative native form the speaker
	// reports STR's own keys in.
	pruneBoxSlots(boxHost, staleStrSlots(boxLocs, strSlots), logger)
	// A pass with failed AddPresets is NOT done: returning true here dropped
	// the loop to the 5-minute maintenance cadence while the box's key layer
	// stayed empty, which is exactly the "hardware keys dead for ~6.5 minutes
	// after every power cycle" window in the field bundles (a just-booted
	// BoseApp accepts GET /presets but rejects AddPreset for a while). Report
	// not-ready so the 10s fast cadence retries until every slot registered.
	if syncFailed {
		logger.Warn("preset reconcile: some AddPresets failed, keeping the fast retry cadence")
		return false
	}
	return true
}

// fetchBoxPresets reads GET /presets from the Bose API and returns each set
// slot's ContentItem location (slot -> location URL). The location is what tells
// STR-owned presets (its own /stream/ or /spotify/ URLs) apart from foreign ones,
// so the reconcile can prune only its own stale entries and never a box-native
// preset.
func fetchBoxPresets(boxHost string) (map[int]string, error) {
	entries, err := fetchBoxPresetsFull(boxHost)
	if err != nil {
		return nil, err
	}
	out := map[int]string{}
	for _, e := range entries {
		out[e.Slot] = e.Location
	}
	return out, nil
}

// boxPresetEntry is one slot of the box's own :8090/presets list, with enough
// ContentItem detail to seed the webui's box-native snapshot and to identify a
// lost STR preset for the store recovery.
type boxPresetEntry struct {
	Slot     int
	Location string
	Name     string
	Source   string
	Type     string
	Account  string
}

// fetchBoxPresetsFull reads GET /presets and returns each set slot's
// ContentItem fields.
func fetchBoxPresetsFull(boxHost string) ([]boxPresetEntry, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	doc, err := boxapi.New(boxHost).Presets(ctx)
	if err != nil {
		return nil, err
	}
	return boxPresetEntries(doc), nil
}

// boxPresetEntries maps a /presets read (boxapi.Presets) onto the entries the
// reconcile, the store recovery and the webui's box-preset cache work on:
// hardware keys 1 to 6 only, in document order.
//
// The escaping is deliberately NOT what the typed reader hands out. Until that
// reader existed the list was read by regex, which left Location, Source, Type
// and Account exactly as the document spelled them (XML-escaped, "&amp;" for
// "&") and unescaped only Name. Everything downstream is written against that
// form: foreignpresets.NoteBoxList and nativeslots unescape the location
// themselves, and webui.BoxPreset carries it to the desktop as is. So the
// decoded attribute values are escaped again here, and a document the XML
// decoder refused (doc.Parsed false: the fields are the document's own bytes,
// salvaged by the same regexes) is passed through untouched, with the name
// unescaped as before.
//
// Follow-up: carry the decoded form in boxPresetEntry and webui.BoxPreset and
// drop this re-escape together with the xmlEntityUnescape calls in
// foreignpresets.go and nativeslots.go, in one change that touches all of
// them.
func boxPresetEntries(doc *boxapi.Presets) []boxPresetEntry {
	var out []boxPresetEntry
	for _, p := range doc.Items {
		if !presets.IsBoxSlot(p.ID) {
			continue
		}
		ci := p.ContentItem
		e := boxPresetEntry{Slot: p.ID}
		if doc.Parsed {
			e.Location = boxPresetAttrEscape(ci.Location)
			e.Name = ci.ItemName
			e.Source = boxPresetAttrEscape(ci.Source)
			e.Type = boxPresetAttrEscape(ci.Type)
			e.Account = boxPresetAttrEscape(ci.SourceAccount)
		} else {
			e.Location = ci.Location
			e.Name = xmlEntityUnescape(ci.ItemName)
			e.Source = ci.Source
			e.Type = ci.Type
			e.Account = ci.SourceAccount
		}
		out = append(out, e)
	}
	return out
}

// boxPresetAttrEscape puts a decoded /presets attribute value back into the
// escaped spelling the firmware writes it in (the five predefined entities),
// the exact inverse of xmlEntityUnescape. See boxPresetEntries for why.
func boxPresetAttrEscape(s string) string { return margeXMLEscape(s) }

// xmlEntityUnescape reverses the five predefined XML entities in text content
// (Bose escapes station names like "Pop & Rock" in /presets).
var xmlEntityReplacer = strings.NewReplacer(
	"&amp;", "&", "&lt;", "<", "&gt;", ">", "&quot;", `"`, "&apos;", "'")

func xmlEntityUnescape(s string) string { return xmlEntityReplacer.Replace(s) }

// margeXMLEscape escapes user-provided text (station names, art URLs) for the
// marge preset answer, which inserts field values verbatim and does not escape XML.
var margeXMLEscaper = strings.NewReplacer(
	"&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;")

func margeXMLEscape(s string) string { return margeXMLEscaper.Replace(s) }

// firstArtURL returns the first entry of a pipe-separated art fallback chain
// (how preset.Art is persisted); the box only ever gets one URL.
func firstArtURL(art string) string {
	if idx := strings.Index(art, "|"); idx >= 0 {
		return art[:idx]
	}
	return art
}

// seedBoxPresetsAndRecoverStore runs once in the background at agent start.
// Two jobs (#252, the ST20 whose presets showed "unassigned although they are
// assigned"):
//
//  1. Seed the webui's box-native preset snapshot from :8090/presets. The
//     snapshot otherwise stays empty until the box happens to emit a gabbo
//     presetsUpdated frame, so the app showed every slot as unassigned even
//     though the box's own list still held them.
//  2. If the NAND preset store came up EMPTY while the box still lists STR's
//     own /stream/ presets, the store was lost (the pre-v0.9.14 non-durable
//     save left presets.json at 0 bytes after a standby power-cut; the loss
//     surfaced when the OTA restarted the agent). Every hardware press then
//     404s at the stream proxy: the buttons are dead although the box's key
//     layer works. Restore what the recently-played history can identify by
//     exact station/playlist name, so the buttons come back without the user
//     re-saving every slot.
//
// firstAttempt (nil = none) is called exactly once, right after the FIRST
// :8090/presets read attempt returns, success or not. main gates autopair's
// first forced re-assert on it: that re-assert makes the box re-read its cloud
// presets from marge, and with an EMPTY stick store marge answers an empty
// list, which wipe-prone firmwares translate into dropping their own preset
// list within seconds - i.e. the re-onboarding at t=8s destroyed the very box
// list this recovery wanted to read at t=20s, and the presets were lost for
// good on exactly the warm-restart (#252/OTA) case the recovery targets.
// Reading first, then pairing, closes the race.
func seedBoxPresetsAndRecoverStore(store *presets.Store, recentStore *recent.Store, boxHost string, seed func([]webui.BoxPreset), logger *slog.Logger, firstAttempt func()) {
	// Whatever happens below, the empty-store prune may run once this returns
	// (preset_recovery.go): it must never delete the slots this recovery
	// reads its evidence from.
	defer presetRecoverySettled.Store(true)
	if boxHost == "" || store == nil {
		if firstAttempt != nil {
			firstAttempt()
		}
		return
	}
	// First read attempt runs IMMEDIATELY: on a warm agent restart (OTA) the
	// box answers right away, and the snapshot must be taken before autopair's
	// first forced re-assert (see firstAttempt above). Only a cold boot - where
	// :8090 needs ~60s to come up - falls back to the gentle 20s polling, which
	// gives up quietly after ~10 minutes (the periodic reconcile keeps running
	// regardless).
	var entries []boxPresetEntry
	for i := 0; i < 30; i++ {
		if i > 0 {
			time.Sleep(20 * time.Second)
		}
		var err error
		entries, err = fetchBoxPresetsFullFn(boxHost)
		if i == 0 && firstAttempt != nil {
			firstAttempt()
		}
		if err == nil {
			break
		}
		entries = nil
	}
	// The verdict goes to /api/debug/state (preset_recovery) whichever way
	// this ends, so a bundle can say what the recovery saw (#882: a bundle
	// from a reinstalled speaker could not tell whether the dead keys were
	// ever read, because a recovery that restored nothing logged nothing).
	verdict := presetRecoveryVerdict{At: time.Now().Format(time.RFC3339), BoxSlots: len(entries)}
	defer func() { setPresetRecoveryVerdict(verdict) }()
	if len(entries) == 0 {
		verdict.Reason = "no-box-list"
		return
	}
	if seed != nil {
		bps := boxPresetsFromEntries(entries)
		seed(bps)
		logger.Info("box preset snapshot seeded from :8090/presets", "slots", len(bps))
	}
	strOrigin := 0
	for _, e := range entries {
		if isOwnBoxPresetLocation(e.Location) {
			strOrigin++
		}
	}
	verdict.StrOriginSlots = strOrigin
	if len(store.All()) > 0 {
		verdict.Reason = "store-not-empty"
		return
	}
	if strOrigin == 0 {
		verdict.Reason = "no-str-origin-slots"
		return
	}
	var recents []recent.Entry
	if recentStore != nil {
		recents = recentStore.All()
	}
	verdict.HistoryEntries = len(recents)
	recovered := 0
	for _, e := range entries {
		if !isOwnBoxPresetLocation(e.Location) || e.Name == "" {
			continue
		}
		if _, exists := store.Get(e.Slot); exists {
			continue
		}
		wantSpotify := strings.Contains(e.Location, "/spotify/")
		// Newest matching history entry wins (the ring is oldest-first).
		for i := len(recents) - 1; i >= 0; i-- {
			r := recents[i]
			if r.CardName != e.Name || r.CardURL == "" {
				continue
			}
			if wantSpotify != (r.Source == "spotify") {
				continue
			}
			p := presets.Preset{Slot: e.Slot, Name: e.Name, Art: r.CardArt, Homepage: r.Homepage}
			if wantSpotify {
				p.Type = "spotify"
				p.URI = r.CardURL
				p.Account = r.Account
			} else {
				p.Type = "radio"
				p.StreamURL = r.CardURL
			}
			if err := store.SetSlot(p); err != nil {
				logger.Warn("preset store recovery: could not save recovered slot", "slot", e.Slot, "err", err)
			} else {
				// Warn on purpose: this must be visible in a diagnostic bundle.
				logger.Warn("preset store recovery: restored a lost preset from the recently-played history",
					"slot", e.Slot, "name", e.Name, "type", p.Type)
				recovered++
			}
			break
		}
	}
	verdict.Recovered = recovered
	// The seed above went out against the empty store, so its Lost verdicts
	// named the very slots that are back now. Publish the list once more
	// (a fresh slice: the cache holds the first one) so the desktop does not
	// call a recovered key dead until the next reconcile read.
	if recovered > 0 && seed != nil {
		seed(boxPresetsFromEntries(entries))
	}
	switch {
	case recovered > 0:
		verdict.Reason = "ok"
	case len(recents) == 0:
		verdict.Reason = "no-history"
	default:
		verdict.Reason = "no-name-match"
	}
	// WARN on purpose, and ALWAYS in this state: an empty store facing STR's
	// own keys on the box is either a wiped store (the pre-v0.9.14 standby
	// power-cut) or a removed-and-reinstalled STR (#882), and a bundle must
	// show which and what was done about it. "no-history" with an empty
	// store is the reinstall signature: the removal took the history too.
	logger.Warn("preset store recovery: store empty, box lists STR-origin slots",
		"boxSlots", len(entries), "strOriginSlots", strOrigin, "historyEntries", len(recents),
		"recovered", recovered, "reason", verdict.Reason)
}
