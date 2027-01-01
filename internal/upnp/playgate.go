package upnp

import (
	"context"
	"errors"
)

// ErrPlayWithheld is what a play under a gate (WithPlayGate) answers when the
// gate closed: the speaker was not told to play.
var ErrPlayWithheld = errors.New("play withheld")

type playGateKey struct{}

// WithPlayGate makes every play under ctx ask gate twice: right before the URI
// is set (uriSent false), and between that and Play. Setting the URI can take
// seconds on a busy speaker, and either call switches a speaker on that went to
// standby meanwhile. gate returns false to send nothing more. Only for a play
// nobody is waiting for.
func WithPlayGate(ctx context.Context, gate func(uriSent bool) bool) context.Context {
	return context.WithValue(ctx, playGateKey{}, gate)
}

// PlayGated reports whether ctx carries a gate.
func PlayGated(ctx context.Context) bool {
	_, ok := ctx.Value(playGateKey{}).(func(bool) bool)
	return ok
}

// gateOpen asks the gate of ctx, if any.
func gateOpen(ctx context.Context, uriSent bool) bool {
	gate, ok := ctx.Value(playGateKey{}).(func(bool) bool)
	return !ok || gate(uriSent)
}

// playUnlessWithheld is Play behind the gate of ctx.
func (r *Renderer) playUnlessWithheld(ctx context.Context) error {
	if !gateOpen(ctx, true) {
		return ErrPlayWithheld
	}
	return r.Play(ctx)
}
