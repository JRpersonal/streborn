package spotify

import "context"

// ActivateReason says why the Manager asks for the speaker to be pointed at
// the Spotify stream (the SetOnActivate callback). The callback reads it with
// ActivateReasonOf.
//
// The callback pushes the slot-less stream every time, but the cases are not
// the same to the rest of STR. A skip or a seek in the Spotify app goes on
// with the session the speaker already plays, a key's playlist included. The
// other two start what the Spotify app chose: from then on the speaker no
// longer plays the key, station or library track STR started before, and
// whatever recovers a dropped stream must not bring that one back (#1077: a
// stream started in the Spotify app dropped, and the recovery recalled the
// Spotify key the speaker had played hours earlier; the same drop after an app
// session that followed a library album started the album).
type ActivateReason int

const (
	// ActivateRepoint re-points a speaker that plays the session already: a
	// skip or a seek made in the Spotify app, or a switch while one of STR's
	// own recalls is in flight (that recall records its own play).
	ActivateRepoint ActivateReason = iota
	// ActivateTakeover: the Spotify app started playback on this speaker
	// while it was on another source or on nothing.
	ActivateTakeover
	// ActivateContextChange: the Spotify app switched the speaker to another
	// playlist, album or radio.
	ActivateContextChange
)

func (r ActivateReason) String() string {
	switch r {
	case ActivateTakeover:
		return "takeover"
	case ActivateContextChange:
		return "context-change"
	default:
		return "repoint"
	}
}

type activateReasonKey struct{}

// withActivateReason carries the reason to the SetOnActivate callback.
func withActivateReason(ctx context.Context, r ActivateReason) context.Context {
	return context.WithValue(ctx, activateReasonKey{}, r)
}

// ActivateReasonOf reads the reason the SetOnActivate callback was called
// for. A context without one reads as ActivateRepoint, the case that changes
// nothing about what the speaker plays.
func ActivateReasonOf(ctx context.Context) ActivateReason {
	if r, ok := ctx.Value(activateReasonKey{}).(ActivateReason); ok {
		return r
	}
	return ActivateRepoint
}

// AppTookOver reports whether the switch starts what the Spotify app chose,
// so the speaker's play on record has to become the app's session.
func AppTookOver(ctx context.Context) bool {
	r := ActivateReasonOf(ctx)
	return r == ActivateTakeover || r == ActivateContextChange
}
