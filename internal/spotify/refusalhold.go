package spotify

import (
	"context"
	"errors"
	"time"
)

// /spotify/info while a refused key is played once more with another account.
//
// A press whose own account Spotify refuses plays the key again with a stored
// account that can (keyrefusedreplay.go, and playWithPassedOverChoice for the
// daily retry). The refusal is recorded the moment the engine reports it, so
// the apps said "Spotify won't stream this account" over a key that was about
// to play (discussion #1077, issue 46).
//
// The account-switch rule of accountswitchinfo.go covers only part of that
// time. It counts ten seconds from the replay's engine restart, and before
// the restart it only acts on a free account. So the refusal of a Premium
// account showed from the engine's report until the restart (the play has to
// give up, and the other speakers may be asked who is busy), and
// audioKeyRefused came back when the first audio took longer than those ten
// seconds.
//
// The hold below spans the whole press: set before the play when a refusal
// would be answered with another account, and over when the replay delivers
// audio, when it fails, or when it turns out there is none. Only the reply of
// /spotify/info asks for it. AudioKeyRefused and the per-account record are
// untouched, so the key's account choice, the restart hint and the idle guard
// see every refusal as before.

// refusalReplayAudioWait bounds how long the refusal stays held back after
// the replay was started and no audio has come out of the engine yet.
const refusalReplayAudioWait = 15 * time.Second

// refusalHold is one press whose refusal is held back.
type refusalHold struct {
	// replayAt is when the replay with another account began, moved up to
	// its play once the engine runs as that account. Zero before a replay.
	replayAt time.Time
	// until is set once the replay's play has gone through: from then on the
	// hold waits for its audio, no longer than this.
	until time.Time
}

// refusalWouldReplay reports whether a refusal of this play would be answered
// with another account: the questions replayKeyAfterOwnAccountRefused asks
// afterwards, as far as they can be answered before.
func (m *Manager) refusalWouldReplay(key, uri string, first keyAccountChoice) bool {
	return first.kase == keyAcctOwn && first.key == key && first.plays == key && first.busy == "" &&
		!accountBoundKeyURI(uri) && m.workingStoredAccount(key, key) != ""
}

// beginRefusalHold holds back the refusal of the press that is about to play.
func (m *Manager) beginRefusalHold() *refusalHold {
	h := &refusalHold{}
	m.mu.Lock()
	m.refusalHold = h
	m.mu.Unlock()
	return h
}

// noteRefusalReplay marks that the replay with another account is under way.
func (m *Manager) noteRefusalReplay() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.refusalHold != nil {
		m.refusalHold.replayAt = time.Now()
	}
}

// endRefusalHold ends the hold of a press that returned err. Only a replay
// that went through keeps it, until its audio (refusalHeldLocked). A nil h,
// or a hold a newer press has replaced, changes nothing.
func (m *Manager) endRefusalHold(ctx context.Context, h *refusalHold, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if h == nil || m.refusalHold != h {
		return
	}
	now := time.Now()
	if err == nil && !h.replayAt.IsZero() {
		h.until = now.Add(refusalReplayAudioWait)
		return
	}
	m.refusalHold = nil
	// A press that was called off did not fail: whatever called it off is
	// what the apps should show.
	if !h.replayAt.IsZero() && !errors.Is(ctx.Err(), context.Canceled) {
		m.refusalReplayFailedAt = now
	}
}

// refusalHeldLocked reports whether /spotify/info must hold the refusal back
// at now. Caller holds m.mu.
func (m *Manager) refusalHeldLocked(now time.Time) bool {
	h := m.refusalHold
	if h == nil {
		return false
	}
	if h.until.IsZero() {
		return true // the press is still at it
	}
	switch {
	case m.keyRefusalClearedAt.After(h.replayAt):
		m.refusalHold = nil // it plays, and that ended the refusal itself
	case m.engineKeyDeniedAt.After(h.replayAt), m.keyRefusalGaveUpAt.After(h.replayAt), !now.Before(h.until):
		m.refusalHold = nil
		m.refusalReplayFailedAt = now
	default:
		return true
	}
	return false
}
