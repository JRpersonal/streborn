package spotify

import (
	"context"
	"time"

	"github.com/JRpersonal/streborn/anonymise"
)

// Whether a start is still wanted once its account checks are through.
//
// The checks before a play (busyaccount.go) and an account switch take seconds
// when an account is busy. A start that comes, or a speaker that is switched
// away or stopped, in that time is what the person wants now; the older start
// must not load over it.
//
// Counted are the recall entry points (SetRecalling), another source (SwitchedAway)
// and a stop (UserStopped). Not counted: the mark Play sets itself, which belongs
// to the start that is running or to the speaker going on with another account,
// and an input the speaker reports (NoteInputChosen): one that wakes for this
// very start passes through its last input on the way, and the report can arrive
// late.

// ErrStartSuperseded is the outcome of a start that stood down because something
// newer was asked for. Nothing is wrong, and nothing is to be repeated or said.
var ErrStartSuperseded error = startSupersededError{}

type startSupersededError struct{}

func (startSupersededError) Error() string {
	return "spotify: something newer was asked for before this start loaded"
}

// StartSuperseded is how the webui recognises the error without importing this
// package.
func (startSupersededError) StartSuperseded() bool { return true }

type startWantedKey struct{}

// startMark is what the counters said when a start began.
type startMark struct{ asked, starts uint64 }

// withStartWanted marks ctx with what was asked for last, now.
func (m *Manager) withStartWanted(ctx context.Context) context.Context {
	m.mu.Lock()
	defer m.mu.Unlock()
	return context.WithValue(ctx, startWantedKey{}, startMark{m.busy.asked, m.busy.starts})
}

// startOfLocked is the start ctx belongs to, the newest one for a ctx without a
// mark. Caller holds m.mu.
func (m *Manager) startOfLocked(ctx context.Context) uint64 {
	if at, ok := ctx.Value(startWantedKey{}).(startMark); ok {
		return at.asked
	}
	return m.busy.asked
}

// startOvertaken reports whether something was asked for after ctx's start.
func (m *Manager) startOvertaken(ctx context.Context) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.startOfLocked(ctx) != m.busy.asked
}

// standDown ends the start of uri here, for what was asked for since.
func (m *Manager) standDown(ctx context.Context, uri string) error {
	m.mu.Lock()
	by := m.busy.askedBy
	m.mu.Unlock()
	return m.standDownFor(ctx, uri, by)
}

// standDownFor is standDown with what ended the start, for the log. The cut it armed (ArmRecallCut) waits
// for a song that will not come and goes with it, unless a newer start is under
// way: then the cut is that one's.
func (m *Manager) standDownFor(ctx context.Context, uri, by string) error {
	m.mu.Lock()
	if at, ok := ctx.Value(startWantedKey{}).(startMark); ok && at.starts == m.busy.starts {
		m.skipCutUntil = time.Time{}
	}
	m.mu.Unlock()
	m.logger.Info("spotify: something newer ended this start; not loading it", "endedBy", by, "uri", uri,
		"loggedIn", anonymise.MaskAccount(m.activeAccount()))
	return ErrStartSuperseded
}

// playIfWanted is Play for a start that may have been overtaken by now.
func (m *Manager) playIfWanted(ctx context.Context, uri string, opts PlayOptions) error {
	if m.startOvertaken(ctx) {
		return m.standDown(ctx, uri)
	}
	return m.Play(ctx, uri, opts)
}
