package spotify

import (
	"context"
	"time"

	"github.com/JRpersonal/streborn/anonymise"
)

// A key whose own account was passed over tries that account again now and
// then (discussion #1077, issue 36).
//
// A key whose account is known not to stream on (STR), refused or on a free
// plan, plays with an account that is known to (keyaccount.go). What the
// speaker knows against the account only changes when that account plays on
// the speaker again: its first audio clears the refusal, and a login of it
// reads its plan afresh. But while another account plays its keys, the
// account never gets that chance. A Premium subscription that had lapsed to
// Free and was renewed, or a refusal Spotify (or an engine fix) has lifted
// since, left the key on the other account for good, until the owner happened
// to pick the speaker's (STR) entry from their own phone. The tester behind
// issue 36 re-saved the keys instead, and suggested telling everybody to do
// that.
//
// So once the evidence against the account is a day old, the next press of
// one of its keys plays it with its own account again, once:
//
//   - it plays: the first audio clears the refusal (accountrefused.go), the
//     plan the engine reports at login replaces the remembered one, and the
//     key stays on its own account from then on;
//   - Spotify still refuses it: the same press plays the key with the account
//     it used before (keyrefusedreplay.go, or the fallback below), and the
//     next retry is a day later;
//   - the engine reports the plan as still free: the key goes straight back
//     to the account it used before, without asking Spotify for audio.
//
// The cost is one slower press a day per such account (an account switch and
// back). Only what the speaker remembered is retried: a free plan the engine
// reported in this run is fresh and stands. The retry times live in memory,
// so a restarted agent may retry once more than that, and nothing is written
// to the flash for them.

// ownAccountRetestAfter is how old the evidence against a key's account has to
// be, and how long since the last retry, before a press tries the account
// again. A var so tests can shorten it.
var ownAccountRetestAfter = 24 * time.Hour

// retestPlanWait bounds how long a retry waits for the engine to report the
// plan of the account it just logged in as (Spotify's access point sends it
// right after the login).
var retestPlanWait = 2 * time.Second

// ownAccountRetestDue reports whether the press that made choice should try
// the key's own account again instead of the fallback, and when it should,
// marks the retry as made now.
func (m *Manager) ownAccountRetestDue(c keyAccountChoice, now time.Time) bool {
	if !c.fallback() || c.noLogin() || c.key == "" {
		return false
	}
	return m.retestDue(c.key, c.active, c.reason, now, true)
}

// retestDue reports whether account, passed over for reason, is due for a
// retry: the evidence is a day old and so is the last retry. claim marks the
// retry as made now. active is the account logged in now.
func (m *Manager) retestDue(account, active, reason string, now time.Time, claim bool) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	var since time.Time
	switch reason {
	case keyAcctRefused:
		m.loadRefusedAccountsLocked()
		since = m.refusedAccounts[account]
	case keyAcctFree, keyAcctOpen:
		if account == active && ((m.productUser == account && m.productType != "") || m.sawFreeAccountLog) {
			// Read in this engine run: fresh, nothing to retry.
			return false
		}
		m.loadAccountPlansLocked()
		since = m.accountPlans[account].CheckedAt
	default:
		return false
	}
	if last := m.ownAccountRetestAt[account]; last.After(since) {
		since = last
	}
	if now.Sub(since) < ownAccountRetestAfter {
		return false
	}
	if !claim {
		return true
	}
	if m.ownAccountRetestAt == nil {
		m.ownAccountRetestAt = map[string]time.Time{}
	}
	m.ownAccountRetestAt[account] = now
	return true
}

// ownAccountChoice is the choice of a press that plays the key with its own
// account again, made from the fallback choice c.
func ownAccountChoice(c keyAccountChoice) keyAccountChoice {
	return keyAccountChoice{key: c.key, active: c.active, switchTo: c.key, plays: c.key, kase: keyAcctOwn}
}

// retestPlanStillFree reads the plan the engine reports for account, which
// the retry has just logged in, and reports whether it is free or open. The
// plan is taken as the fresh one (and remembered), exactly as the background
// plan check would take it. An engine that reports no plan in time, or is not
// logged in as account, says nothing: false.
func (m *Manager) retestPlanStillFree(ctx context.Context, account string) bool {
	deadline := time.Now().Add(retestPlanWait)
	for {
		user, product, ok := m.engineAccount(ctx)
		if ok && user == account && product != "" {
			m.noteEngineAccount(user)
			m.mu.Lock()
			gen := m.productGen
			m.mu.Unlock()
			m.takeEnginePlan(user, product, gen)
			return product == keyAcctFree || product == keyAcctOpen
		}
		if !time.Now().Before(deadline) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(250 * time.Millisecond):
		}
	}
}

// playWithPassedOverChoice plays the key the way it played before the retry:
// with the account c fell back to. Used when the retry showed the key's own
// account still cannot stream.
func (m *Manager) playWithPassedOverChoice(ctx context.Context, uri string, c keyAccountChoice, opts PlayOptions, why string) error {
	m.logger.Info("spotify: the key's own account still cannot stream on this speaker's engine; playing the key with the account it used before",
		"keyAccount", anonymise.MaskAccount(c.key), "playsAs", anonymise.MaskAccount(c.plays), "why", why)
	if m.startOvertaken(ctx) {
		return m.standDown(ctx, uri)
	}
	m.noteRefusalReplay()
	began := time.Now()
	cur := m.currentUsername(ctx)
	if _, err := m.switchAccountFrom(ctx, cur, c.plays); err != nil {
		m.logger.Warn("spotify: the switch back after the retry failed, playing with the current account",
			"account", anonymise.MaskAccount(c.plays), "err", err)
	}
	if err := m.ensureSessionWith(ctx, "", began); err != nil {
		m.clearSkipCut()
		return err
	}
	m.noteRefusalReplay()
	return m.playIfWanted(ctx, uri, opts)
}
