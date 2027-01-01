package spotify

import (
	"context"
	"time"

	"github.com/JRpersonal/streborn/anonymise"
)

// The press that finds out Spotify refuses the key's own account (discussion
// #2534).
//
// A key whose account is KNOWN not to stream on (STR) plays with an account
// that is known to (keyaccount.go). "Known" means a refusal recorded in
// refused.json, and the speaker only records one once Spotify has refused that
// account's audio keys on its engine. Until then the key switches to its own
// account as it always did, Spotify refuses the keys, the engine stops, and
// the press stays silent with the speaker's indicator amber, although the
// account the engine ran on a second earlier, or another stored one, plays the
// key fine. Only the NEXT press of the key played it.
//
// That first refused press is not rare: it is every key's first press after
// its account joined the PlayPlay cohort (docs/streaming/spotify.md "Known
// limitation"), and every refused key's first press after an update forgot the
// recorded refusals once (refusalreset.go). Field case #2534, ST10, v1.17.3:
// the update to v1.17.3 forgot the refusal of the key's account, the next
// press switched the engine away from the household's working Premium account
// to the key's refused one and stayed silent; the second press, eleven minutes
// later, played with the working account at once.
//
// So when the play of a key's own account comes back refused, and the engine
// that refused it was logged in as that account, the refusal is recorded now
// (the background record would follow a moment later anyway, from the same
// engine run), and the key's account is chosen again. If another stored
// account is now the choice, the press switches to it and plays the key once
// more. Exactly once: the replay's own result is final, whatever it is.
//
// Never a replay under the refused account itself: each play asks for an
// audio key per track again and feeds the throttle that keeps a refusal alive
// (keydenied.go audioKeyDeniedError). The replay runs under a different
// account, which the speaker already knows to stream.

// engineRunNow is the engine run playing now and the account it was last seen
// logged in as, for accountOfRun.
func (m *Manager) engineRunNow() engineRunAccount {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.engineRunNowLocked()
}

// engineRunNowLocked is engineRunNow for a caller that holds m.mu.
func (m *Manager) engineRunNowLocked() engineRunAccount {
	return engineRunAccount{run: m.engineRun, switches: m.accountSwitches, user: m.productUser, at: time.Now()}
}

// replayKeyAfterOwnAccountRefused is the replay described above. key is the
// key's account, first the account choice the press played with, run the
// engine run the play went to, and playErr what that play returned. It
// reports whether it replayed, and then the replay's result, which stands in
// for playErr.
func (m *Manager) replayKeyAfterOwnAccountRefused(ctx context.Context, uri, key string, first keyAccountChoice, run engineRunAccount, opts PlayOptions, playErr error) (bool, error) {
	if playErr == nil || !IsAudioKeyDenied(playErr) || key == "" {
		return false, nil
	}
	// Only a press that played the key under its own account, because nothing
	// was known against it. A fallback that was refused is not this case.
	if first.kase != keyAcctOwn || first.key != key || first.plays != key || first.busy != "" {
		return false, nil
	}
	if ctx.Err() != nil {
		return false, nil
	}
	// A newer press can switch the account while this play still waits, and
	// the refusal that ended the wait is then the other account's. An engine
	// restart alone changes no account: a press that takes a lost session back
	// (reclaimLostLoad) plays again in whatever run the engine is in by then.
	if !isKeyDenialHint(m.denialHint(run.coversAccount)) {
		return false, nil
	}
	// The refusal belongs to the account of the engine run the play went to.
	// A switch that failed left the engine on another account: that one was
	// refused, not the key's.
	if refused := m.accountOfRun(run); refused != key {
		m.logger.Info("spotify: Spotify refused the key's play, but the engine was not logged in as the key's account; no replay with another account",
			"keyAccount", anonymise.MaskAccount(key), "engine", anonymise.MaskAccount(refused))
		return false, nil
	}
	m.markAccountRefused(key)
	next := m.chooseKeyAccount(key, uri, key)
	if next.kase != keyAcctUseStored || next.switchTo == "" || next.switchTo == key {
		// The key holds the account's own list, or no account the speaker
		// knows to work is stored: the refusal stands, as before.
		return false, nil
	}
	m.noteKeyAccountChoice(next)
	next = m.avoidBusyKeyAccount(ctx, next, uri)
	if m.startOvertaken(ctx) {
		return true, m.standDown(ctx, uri)
	}
	if next.switchTo == "" || next.switchTo == key {
		return false, nil
	}
	m.logger.Info("spotify: Spotify refused the key's own account on this press; playing the key once more with a stored account that can",
		"keyAccount", anonymise.MaskAccount(key), "playsAs", anonymise.MaskAccount(next.plays))
	m.noteRefusalReplay()
	began := time.Now()
	if _, err := m.switchAccountFrom(ctx, key, next.switchTo); err != nil {
		m.logger.Warn("spotify: the switch for the replay after the refused key account failed; the press stays refused",
			"account", anonymise.MaskAccount(next.switchTo), "err", err)
		if next.busy != "" {
			m.forgetBusyKeyChoice()
		}
		return false, nil
	}
	if err := m.ensureSessionWith(ctx, next.switchTo, began); err != nil {
		m.clearSkipCut()
		return true, err
	}
	m.noteRefusalReplay()
	return true, m.playIfWanted(ctx, uri, opts)
}
