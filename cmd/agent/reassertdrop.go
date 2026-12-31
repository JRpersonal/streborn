// Writing the keys back into a running station after STR's own account
// re-assert (discussion #2829).
//
// The start-up re-assert (autopair) waits while the speaker plays, so it can
// land minutes after the boot, on the first standby. The firmware drops its
// key list on it, the #119 guard kept the writes out of the sleeping
// speaker, and the wake that follows is usually a play. The forced pass was
// then held for forcedPlayHoldCeiling, and every short listening session
// started that wait again: a Wave (scm) showed "PRESET EMPTY" for a quarter of
// an hour although STR knew the keys were gone.
//
// Whether a preset write interrupts what plays depends on the two sources
// involved (field bundles, table in docs/FIRMWARE-NOTES.md): a key written in
// the native radio form leaves a native station that has been playing for a
// while alone, a write that names the other source switches the speaker to it,
// and any write in the first seconds of a start breaks the start.
//
// An account read the firmware makes long after the boot drops the keys the
// same way (accountresync.go: a music server added on another speaker of the
// home), so keys lost to one are written back under the same conditions.
//
// So these writes are a small pass of their own and not the reconcile's full
// one, which falls back to the UPnP form in three places (a fresh readiness
// probe, a refused native write, a native write that did not stick). Here a
// key goes out natively or not at all, each one only after a now_playing read
// that still shows the same running station, and whatever does not work out
// leaves the forced pass on its ordinary hold.

package main

import (
	"context"
	"strings"
	"time"

	"github.com/JRpersonal/streborn/internal/boxcli"
	"github.com/JRpersonal/streborn/internal/boxwrites"
	"github.com/JRpersonal/streborn/internal/presets"
)

// nativePlaySteadyFor is how long the same native station must have been
// playing, and how long the last play somebody asked for must be ago, before
// the keys are written into it. One hold retry, so it costs one more look.
const nativePlaySteadyFor = forcedPlayHoldRetry

// nativeStation is a native station seen playing: which one, since when, and
// the source-change count at that look (resyncAsks.sourceChanges), so a
// standby or another source between two looks starts the time over.
type nativeStation struct {
	location string
	since    time.Time
	changes  int64
}

// boxNativeStation reads what native station the speaker plays right now. ok
// only for PLAY_STATE: a buffering station has not settled.
func boxNativeStation(boxHost string) (location string, ok bool) {
	np, read := fetchNowPlaying(boxHost)
	if !read || np.Source != "LOCAL_INTERNET_RADIO" || np.Status() != "PLAY_STATE" || np.Location() == "" {
		return "", false
	}
	return np.Location(), true
}

// keyDropPending reports whether STR's last account re-assert, or a later
// account read of the speaker, may have dropped keys nothing has written back
// since, and when that was. Memory only. The settle time after either is left
// out: the speaker may still be re-reading its account.
func (r *reconciler) keyDropPending() (at time.Time, pending bool) {
	at, _ = lastAccountPostFn()
	if read := lastLateAccountRead(); read.After(at) {
		at = read
		if reonboardNow().Sub(read) < accountResyncDelay {
			return at, false
		}
	}
	pending = !at.IsZero() && !at.Equal(r.dropSettled) &&
		r.fullPresetWriteAt.Load() <= at.Unix() && accountReonboarding() <= 0
	return at, pending
}

// noteNativePlay keeps nativePlay, the station the held pass has seen running
// in the current unbroken run of looks. It reads the speaker only while a drop
// is pending.
func (r *reconciler) noteNativePlay(src string, playing, playKnown bool) {
	was := r.nativePlay
	r.nativePlay = nativeStation{}
	if src != "LOCAL_INTERNET_RADIO" || !playing || !playKnown {
		return
	}
	if _, pending := r.keyDropPending(); !pending {
		return
	}
	changes := r.asks.sourceChanges.Load()
	loc, ok := r.nativeStationNow(r.boxHost)
	if !ok {
		return
	}
	if was.location != loc || was.changes != changes {
		was = nativeStation{location: loc, since: reonboardNow(), changes: changes}
	}
	r.nativePlay = was
}

// stillOnNativePlay is the check right before each key write: the station the
// looks saw is still the one playing. It is what keeps the writes out of a
// speaker switched off meanwhile (#119).
func (r *reconciler) stillOnNativePlay() bool {
	loc, ok := r.nativeStationNow(r.boxHost)
	return ok && loc == r.nativePlay.location && r.asks.sourceChanges.Load() == r.nativePlay.changes
}

// writeDroppedKeys writes the keys an account read dropped back into the running
// station when that is known to leave it alone. True means every missing key
// is on the speaker again and the held pass is answered; false leaves the hold
// as it is. The cheap conditions come first, and the speaker's list is read
// only when all of them hold.
func (r *reconciler) writeDroppedKeys(src string) bool {
	if r.nativePlay.since.IsZero() || reonboardNow().Sub(r.nativePlay.since) < nativePlaySteadyFor {
		return false
	}
	if r.userPlayIsFresh() {
		return false
	}
	dropped, pending := r.keyDropPending()
	if !pending {
		return false
	}
	if busy := r.libraryQueueBusy.Load(); busy != nil && (*busy)() {
		return false
	}
	keys, ok := r.nativeKeySpecs()
	if !ok || r.maybeGrouped() {
		return false
	}
	missing, err := r.keysMissing()
	if err != nil {
		return false
	}
	if len(missing) == 0 {
		r.dropSettled = dropped
		return false
	}
	if r.forceKeysDead && len(missing) < len(keys) {
		// The held pass has evidence of dead keys the list still shows. These
		// writes would leave those alone and use the evidence up.
		return false
	}
	// A dead-key ask that arrived during the hold is answered by these writes,
	// as at the ceiling. Taken now, so one that arrives while they run stays.
	if len(missing) == len(keys) && r.asks.keysDead.Load() && r.asks.ask.CompareAndSwap(true, false) {
		r.forceKeysDead = r.asks.keysDead.Swap(false) || r.forceKeysDead
	}
	start := reonboardNow()
	defer noteKeyWriteBack(missing)()
	for i, slot := range missing {
		if i > 0 {
			r.sleep(boxcli.WriteGap)
		}
		// The store may have changed since the sweep began.
		p, have := r.store.Get(slot)
		loc := ""
		if have {
			loc = nativePresetLocation(context.Background(), r.boxHost, p)
		}
		if loc == "" {
			return false
		}
		if r.userPlayIsFresh() {
			r.logger.Info("preset reconcile: something else was started while the dropped keys were written, the rest waits",
				"written", i, "missing", missing)
			return false
		}
		if !r.stillOnNativePlay() {
			disturbed := i > 0 && r.writesDisturbedStation()
			if disturbed {
				r.dropSettled = dropped
			}
			r.logger.Info("preset reconcile: the station the dropped keys were written into no longer plays, the rest waits",
				"written", i, "missing", missing, "earlyWritesOver", disturbed)
			return false
		}
		boxwrites.NoteN("addpreset", src, 1)
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		err := boxcli.AddPresetNative(ctx, r.boxHost, slot, p.Name, loc)
		cancel()
		if err != nil {
			// No UPnP form here: it would take the speaker off the station.
			r.dropSettled = dropped
			r.logger.Warn("preset reconcile: the speaker refused a dropped key while a station plays, the forced pass waits as usual",
				"slot", slot, "err", err)
			return false
		}
		noteKeyWritten(slot)
	}
	if left, err := r.keysMissing(); err != nil || len(left) > 0 {
		r.dropSettled = dropped
		r.logger.Warn("preset reconcile: not every dropped key is on the speaker after the writes, the forced pass waits as usual",
			"missing", left, "err", err)
		return false
	}
	// The start of the writes, so a re-assert that went out meanwhile counts as
	// not answered.
	r.fullPresetWriteAt.Store(start.Unix())
	r.fullDone = true
	noteNativeWriteLanded()
	noteKeysRestored(len(missing))
	r.logger.Info("preset reconcile: wrote the keys the speaker dropped with its account read back into the running station",
		"slots", missing, "playingFor", reonboardNow().Sub(r.nativePlay.since).Round(time.Second).String())
	return true
}

// userPlayIsFresh reports whether somebody started a play a moment ago. The
// writes begin only when it is false, so between two of them it means a play
// that was started since.
func (r *reconciler) userPlayIsFresh() bool {
	since := r.sinceLastUserPlay()
	return since >= 0 && since < nativePlaySteadyFor
}

// disturbedCheckDelay lets now_playing catch up with a power-off whose source
// frame arrived first.
const disturbedCheckDelay = 2 * time.Second

// writesDisturbedStation tells, once the station is gone after at least one
// key write, whether the writes have to be taken for the cause. A speaker that
// was switched off or given another play was not disturbed by them. Anything
// else might have been, and then the early writes must not come round again.
func (r *reconciler) writesDisturbedStation() bool {
	r.sleep(disturbedCheckDelay)
	return r.nowPlayingSource(r.boxHost) != "STANDBY" && !r.userPlayIsFresh()
}

// nativeKeySpecs returns the store's keys when every one of them is a radio
// station that goes out in the native form. A Spotify key, a placeholder key
// and a speaker-owned service key (Pandora, iHeartRadio) do not, and one of
// them is enough to take the speaker off the station. A folder key does, but
// no field log shows such a write into a running station.
func (r *reconciler) nativeKeySpecs() ([]presets.Preset, bool) {
	all := r.store.All()
	if len(placeholderKeys(r.wh, all)) > 0 {
		return nil, false
	}
	keys := boxRowPresets(all)
	for _, p := range keys {
		if t := strings.TrimSpace(p.Type); t != "" && !strings.EqualFold(t, "radio") {
			return nil, false
		}
		if nativePresetLocation(context.Background(), r.boxHost, p) == "" {
			return nil, false
		}
	}
	return keys, len(keys) > 0
}

// maybeGrouped reports whether the speaker leads or follows a group or stereo
// pair, or cannot say. A follower refuses preset writes, and what one does to
// a playing leader is not known. Unbound, it reads as grouped.
func (r *reconciler) maybeGrouped() bool {
	fn := r.grouped.Load()
	return fn == nil || (*fn)()
}

// setGrouped binds the group check. Late-bound like setLastUserPlayStart.
func (r *reconciler) setGrouped(fn func() bool) {
	if fn == nil {
		r.grouped.Store(nil)
		return
	}
	r.grouped.Store(&fn)
}

// noteSourceChange counts a source change or a standby exit the speaker
// reported.
func (a *resyncAsks) noteSourceChange() {
	if a != nil {
		a.sourceChanges.Add(1)
	}
}
