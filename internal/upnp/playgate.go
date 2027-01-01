package upnp

import (
	"context"
	"errors"
)

// ErrPlayWithheld is what a play under a gate (WithPlayGate) answers when the
// gate closed after the URI was set: the speaker was not told to play.
var ErrPlayWithheld = errors.New("play withheld after the URI was set")

type playGateKey struct{}

// WithPlayGate makes every play under ctx ask gate between setting the URI and
// pressing Play. The first of the two can take seconds on a busy speaker, and
// Play switches a speaker on that went to standby meanwhile. gate returns false
// to withhold the Play. Only for a play nobody is waiting for.
func WithPlayGate(ctx context.Context, gate func() bool) context.Context {
	return context.WithValue(ctx, playGateKey{}, gate)
}

// PlayGated reports whether ctx carries a gate.
func PlayGated(ctx context.Context) bool {
	_, ok := ctx.Value(playGateKey{}).(func() bool)
	return ok
}

// playUnlessWithheld is Play behind the gate of ctx, if any.
func (r *Renderer) playUnlessWithheld(ctx context.Context) error {
	if gate, ok := ctx.Value(playGateKey{}).(func() bool); ok && !gate() {
		return ErrPlayWithheld
	}
	return r.Play(ctx)
}
