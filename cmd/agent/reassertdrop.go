// Writing the keys back into a running station after STR's own account
// re-assert (discussion #2829).
//
// The start-up re-assert (autopair) waits while the speaker plays, so it can
// land minutes after the boot, on the first standby. The firmware drops its
// key list on it, the #119 guard rightly keeps the writes out of the sleeping
// speaker, and the wake that follows is usually a play. The forced pass was
// then held for forcedPlayHoldCeiling, and every short listening session
// started that wait again: a Wave (scm) showed "PRESET EMPTY" for a quarter of
// an hour although STR knew the keys were gone.
//
// Whether a preset write interrupts what plays depends on the two sources
// involved (field bundles, table in docs/FIRMWARE-NOTES.md): a key written in
// the native radio form leaves a native station that has been playing for a
// while alone, a write that names the other source switches the speaker to it,
// and any write in the first seconds of a start breaks the start. So the held
// pass runs early only when every one of these holds; anything else keeps the
// hold and its ceiling as they were.

package main

import (
	"context"
	"time"
)

// nativePlaySteadyFor is how long a native station must have been playing, and
// how long the last play somebody asked for must be ago, before the keys are
// written into it. One hold retry, so it costs one more look and no extra poll.
const nativePlaySteadyFor = forcedPlayHoldRetry

// noteNativePlay keeps nativePlaySince: when the held pass first saw the
// native station play in the current unbroken run of looks.
func (r *reconciler) noteNativePlay(src string, playing, playKnown bool) {
	switch {
	case src != "LOCAL_INTERNET_RADIO" || !playing || !playKnown:
		r.nativePlaySince = time.Time{}
	case r.nativePlaySince.IsZero():
		r.nativePlaySince = reonboardNow()
	}
}

// reassertDropWriteDue reports whether the held pass may write the keys back
// into the running station now, and which keys the speaker lacks.
//
// The cheap conditions come first. The speaker's list is read only when all of
// them hold, and once it lists every key that re-assert is settled
// (dropSettled), so a long play is not polled for it. A pass that wrote stamps
// fullPresetWriteAt, which ends the condition too: writes the speaker refused
// are retried on the ordinary hold, never every 30 s into the music.
func (r *reconciler) reassertDropWriteDue() (missing []int, due bool) {
	if r.nativePlaySince.IsZero() || reonboardNow().Sub(r.nativePlaySince) < nativePlaySteadyFor {
		return nil, false
	}
	if since := r.sinceLastUserPlay(); since >= 0 && since < nativePlaySteadyFor {
		return nil, false
	}
	sent, _ := lastAccountPostFn()
	if sent.IsZero() || sent.Equal(r.dropSettled) || r.fullPresetWriteAt.Load() > sent.Unix() || accountReonboarding() > 0 {
		return nil, false
	}
	if !r.keysAllNative() {
		return nil, false
	}
	missing, err := r.keysMissing()
	if err != nil {
		return nil, false
	}
	if len(missing) == 0 {
		r.dropSettled = sent
		return nil, false
	}
	return missing, true
}

// allKeysWriteNatively reports whether every key a full pass would write goes
// out in the native radio form. A Spotify key, a placeholder key and a
// speaker-owned service key (Pandora, iHeartRadio) do not, and one of them is
// enough to take the speaker off the station.
func (r *reconciler) allKeysWriteNatively() bool {
	all := r.store.All()
	if len(placeholderKeys(r.wh, all)) > 0 {
		return false
	}
	for _, p := range boxRowPresets(all) {
		if p.IsNative() || nativePresetLocation(context.Background(), r.boxHost, p) == "" {
			return false
		}
	}
	return true
}
