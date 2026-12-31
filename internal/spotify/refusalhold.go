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
// audio, when it fails, or when it turns out there is none.
//
// A key that plays with another account than the one signed in is held the
// same way, from the start of the press (HoldKeyRefusal, before the speaker is
// woken: the desktop app reads /spotify/info from the click on). Until the
// switch, the refusal on record is that of the account being left. The switch
// comes seconds after the choice (the busy check asks Spotify first), and with
// a refused Premium account signed in the notice stood over a key that was
// about to play (issue 46 again, v1.26.4: six seconds). Such a play is the
// press's last one unless a replay may follow, so a refusal of it shows at
// once. Any other failure of it is no refusal of that account, and the quiet
// seconds after the switch (accountswitchinfo.go) go on. Only the reply of
// /spotify/info asks for it. AudioKeyRefused and the per-account record are
// untouched, so the key's account choice, the restart hint and the idle guard
// see every refusal as before.

// refusalReplayAudioWait bounds how long the refusal stays held back after
// the replay was started and no audio has come out of the engine yet.
const refusalReplayAudioWait = 15 * time.Second

// refusalHoldMax bounds the hold of a press that has not come back: more than
// a press takes with a busy check, two account switches and two plays.
const refusalHoldMax = time.Minute

// refusalHold is one press whose refusal is held back.
type refusalHold struct {
	// replayAt is when the replay with another account began, moved up to
	// its play once the engine runs as that account. Zero before a replay.
	replayAt time.Time
	// playAt is when the first play began on the account the key switched to.
	playAt time.Time
	// until is when the hold ends whatever happens.
	until time.Time
	// last says that nothing answers a refusal of the play begun at replayAt
	// with yet another account: it ends the hold.
	last bool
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
	h := &refusalHold{until: time.Now().Add(refusalHoldMax)}
	m.mu.Lock()
	m.refusalHold = h
	m.mu.Unlock()
	return h
}

// switchesAccount reports whether a key saved under account is about to play
// with another account than the one signed in, as far as the speaker can tell
// before it has asked the engine.
func (m *Manager) switchesAccount(account, uri string) bool {
	active := m.activeAccount()
	return account != "" && active != "" && m.chooseKeyAccount(account, uri, active).plays != active
}

// noteRefusalReplay marks that the replay with another account is under way.
func (m *Manager) noteRefusalReplay() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.refusalHold != nil {
		m.refusalHold.replayAt = time.Now()
	}
}

// noteHeldPlay marks that the first play after the switch starts now, and
// whether it is the press's last one whatever comes of it.
func (m *Manager) noteHeldPlay(h *refusalHold, last bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	h.playAt = time.Now()
	if last {
		h.replayAt, h.last = h.playAt, true
	}
}

// HoldKeyRefusal holds the refusal back from the press of a key saved under
// account on, when the key is to play with another account than the one signed
// in. PlayAccount then puts its own hold in its place; release ends this one
// when it did not, or was never called.
func (m *Manager) HoldKeyRefusal(account, uri string) (release func()) {
	if !m.switchesAccount(account, uri) {
		return func() {}
	}
	h := m.beginRefusalHold()
	return func() { m.endRefusalHold(context.Background(), h, nil) }
}

// refusedSinceLocked reports whether Spotify refused a play begun at t. Caller
// holds m.mu.
func (m *Manager) refusedSinceLocked(t time.Time) bool {
	return !m.engineKeyDeniedAt.Before(t) || !m.keyRefusalGaveUpAt.Before(t)
}

// endRefusalHold ends the hold of a press that returned err. A play that went
// through keeps it, until its audio (refusalHeldLocked), and so does Spotify
// not being reachable yet: the press is tried once more, and by then the
// account it switched to may count as the one signed in. A nil h, or a hold a
// newer press has replaced, changes nothing.
func (m *Manager) endRefusalHold(ctx context.Context, h *refusalHold, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if h == nil || m.refusalHold != h {
		return
	}
	now := time.Now()
	if h.replayAt.IsZero() && !h.playAt.IsZero() {
		h.replayAt, h.last = h.playAt, true // no replay came
	}
	if errors.Is(err, ErrSpotifyNotReachable) {
		h.replayAt = now // only a refusal from here on is the second try's
	}
	if (err == nil || errors.Is(err, ErrSpotifyNotReachable)) && !h.replayAt.IsZero() {
		h.last, h.until = true, now.Add(refusalReplayAudioWait)
		return
	}
	m.refusalHold = nil
	// A press that was called off did not fail: whatever called it off is
	// what the apps should show. Nor is a press's last play a refusal when the
	// engine reported none for it: the one on record is another account's.
	// Asked of the engine's reports and not of err, which names any refusal
	// of the last seconds (playDenialHint), the other account's included.
	if !h.replayAt.IsZero() && (!h.last || m.refusedSinceLocked(h.replayAt)) &&
		!errors.Is(ctx.Err(), context.Canceled) && !errors.Is(err, ErrStartSuperseded) {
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
	switch {
	case h.last && m.keyRefusalClearedAt.After(h.replayAt):
		m.refusalHold = nil // it plays
	case h.last && m.refusedSinceLocked(h.replayAt), !now.Before(h.until):
		m.refusalHold = nil
		m.refusalReplayFailedAt = now
	default:
		return true
	}
	return false
}
