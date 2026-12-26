package spotify

import (
	"context"
	"strings"
	"time"
)

// What the other STR speakers of the household know about the stored accounts.
//
// The speaker an account usually plays on knows its plan, and a speaker that
// plays an account right now knows that better than anybody. Both are answers
// Spotify's Web API refuses most of the time (429 on the client id all these
// engines share, field 2026-12-26), and both are one short call on the LAN away.
// The call itself is webui's (spotifyspeakers.go), which has the peer list and
// the checks around it.
//
// What a speaker says is only looked up for accounts this one stores itself; a
// name it does not know is never taken over.

// speakersPressTimeout is how long a key press waits for the other speakers,
// all asked at once.
const speakersPressTimeout = time.Second

// SpeakerAccount is what one other speaker says about one account. Active is
// the account it is logged in as, Playing whether it plays it right now.
type SpeakerAccount struct {
	Account string
	Plan    string
	Active  bool
	Playing bool
}

// SpeakerAccounts is what the other speakers said. Asked and Answered count
// speakers, for the log.
type SpeakerAccounts struct {
	Asked, Answered int
	Accounts        []SpeakerAccount
}

// SetSpeakerAccounts wires the question to the other speakers.
func (m *Manager) SetSpeakerAccounts(fn func(ctx context.Context) SpeakerAccounts) {
	m.mu.Lock()
	m.speakerAccounts = fn
	m.mu.Unlock()
}

// busyOnSpeaker is the answer for an account another speaker says it plays.
var busyOnSpeaker = busyAnswer{verdict: busyYes, source: "str-speaker", deviceType: "speaker"}

// accountKey is the form accounts of two speakers are compared in.
func accountKey(account string) string { return strings.ToLower(strings.TrimSpace(account)) }

// speakersSeen is SpeakerAccounts by account (accountKey).
type speakersSeen struct {
	asked, answered int
	plans           map[string]string
	playing         map[string]bool
}

// speakersLook asks the other speakers at most once, when the first answer is
// needed, so one decision never asks them twice and one that does not need them
// asks nobody. Used by one goroutine.
type speakersLook struct {
	ask     func(ctx context.Context) SpeakerAccounts
	timeout time.Duration
	seen    *speakersSeen
}

func (m *Manager) newSpeakersLook(timeout time.Duration) *speakersLook {
	m.mu.Lock()
	defer m.mu.Unlock()
	return &speakersLook{ask: m.speakerAccounts, timeout: timeout}
}

// get is what the other speakers say. Empty without a look, without speakers
// and when none answered in time.
func (l *speakersLook) get(ctx context.Context) speakersSeen {
	if l == nil || l.ask == nil {
		return speakersSeen{}
	}
	if l.seen == nil {
		if ctx.Err() != nil {
			return speakersSeen{}
		}
		sctx, cancel := context.WithTimeout(ctx, l.timeout)
		defer cancel()
		seen := sortSpeakerAccounts(l.ask(sctx))
		l.seen = &seen
	}
	return *l.seen
}

// sortSpeakerAccounts files the answers by account. When two speakers disagree
// about a plan, the one logged in as the account is right (its engine heard it
// at login), and between equals a free plan wins: a free account must never be
// picked to stand in for another one.
func sortSpeakerAccounts(got SpeakerAccounts) speakersSeen {
	out := speakersSeen{asked: got.Asked, answered: got.Answered, plans: map[string]string{}, playing: map[string]bool{}}
	fromActive := map[string]bool{}
	for _, a := range got.Accounts {
		key := accountKey(a.Account)
		if key == "" {
			continue
		}
		if a.Playing {
			out.playing[key] = true
		}
		plan := cleanPlan(a.Plan)
		if plan == "" {
			continue
		}
		free := plan == keyAcctFree || plan == keyAcctOpen
		if out.plans[key] == "" || (a.Active && !fromActive[key]) || (a.Active == fromActive[key] && free) {
			out.plans[key], fromActive[key] = plan, a.Active
		}
	}
	return out
}

// feedingSpeaker reports whether the box is being handed the engine's audio
// right now, for the other speakers' question (/spotify/info "playing").
func (m *Manager) feedingSpeaker(now time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sink != nil && !m.sinkLastPageAt.IsZero() && now.Sub(m.sinkLastPageAt) < switchAwayPlayingWithin
}
