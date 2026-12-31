package spotify

import (
	"context"
	"errors"
	"strings"

	"github.com/JRpersonal/streborn/anonymise"
)

// A key whose own account is on Spotify Free, played while the Premium account
// signed in on the speaker is one Spotify refuses.
//
// Such a press ended as "Spotify refuses this account", which was true for the
// account the engine ran as and said nothing about the key: the owner had
// pressed a key of another account and read about one that has nothing to do
// with it (discussion #1077, issue 42). Neither half alone is the answer. The
// key's account needs Premium, and signing the other one in again changes
// nothing, so what helps is a third account, or Spotify's support for the
// second.
//
// The speaker often does not know the key account's plan itself. It learns a
// plan while that account is logged in here, and in the reported case the key's
// account had no login on the pressed speaker at all, only on another one of
// the household. So the other speakers are asked, once, and only on a press
// that has already failed.

// KeyAccountFreeError is the refused play of such a key. It keeps the play's
// own error, so everything that asks for a refused audio key (IsAudioKeyDenied)
// still gets its answer and no recall path behaves differently.
type KeyAccountFreeError struct {
	// Name is the display name of the key's account, "" when unknown. Never
	// the account id.
	Name  string
	Cause error
}

func (e *KeyAccountFreeError) Error() string { return e.Cause.Error() }
func (e *KeyAccountFreeError) Unwrap() error { return e.Cause }

// KeyAccountFree is how the webui recognises the error without importing this
// package: the display name of the key's account.
func (e *KeyAccountFreeError) KeyAccountFree() string { return e.Name }

func planIsFree(plan string) bool { return plan == keyAcctFree || plan == keyAcctOpen }

// keyAccountFree turns the refused play of a key saved under account into a
// KeyAccountFreeError when that account is on a free plan and the account the
// speaker was signed in with is a Premium one Spotify refuses. Any other error,
// and any doubt about either half, is returned as it is. before is the account
// the engine was logged in as when the press began: a key whose free account
// has a login here switches the engine to it, and the refused one is then the
// account it switched away from.
func (m *Manager) keyAccountFree(ctx context.Context, account, before string, err error) error {
	account = strings.TrimSpace(account)
	if err == nil || account == "" || errors.Is(err, ErrStartSuperseded) {
		return err
	}
	denied := IsAudioKeyDenied(err)
	now := m.activeAccount()
	other := now
	if now == account {
		other = strings.TrimSpace(before)
		// An engine on a free account can fail a play without a refused key.
		noSession := errors.Is(err, ErrSpotifyNotReachable) || errors.Is(err, ErrNoSpotifySession)
		denied = denied || (!noSession && m.PremiumRequired())
	}
	if !denied || other == "" || other == account {
		return err
	}
	m.mu.Lock()
	m.loadRefusedAccountsLocked()
	_, refused := m.refusedAccounts[other]
	keyPlan := m.accountPlanLocked(account, now)
	otherPlan := m.accountPlanLocked(other, now)
	m.mu.Unlock()
	// The account the engine runs as was refused by this very press; one it
	// switched away from has to be on record.
	if (now == account && !refused) || (otherPlan != "" && otherPlan != keyAcctPremium) {
		return err
	}
	// The plan of an account without a login here cannot have been read
	// lately, so a speaker that holds its login knows better.
	if keyPlan == "" || otherPlan == "" || (now != account && !m.hasUsableAccountCopy(account)) {
		plans := m.newSpeakersLook(speakersPressTimeout).get(ctx).plans
		if p := plans[accountKey(account)]; p != "" && now != account {
			keyPlan = p
		}
		if otherPlan == "" {
			otherPlan = plans[accountKey(other)]
		}
	}
	if !planIsFree(keyPlan) || otherPlan != keyAcctPremium {
		return err
	}
	m.logger.Info("spotify: the key's account is on a free plan and Spotify refuses the Premium account signed in on this speaker; the apps say both",
		"keyAccount", anonymise.MaskAccount(account), "refused", anonymise.MaskAccount(other))
	return &KeyAccountFreeError{Name: m.AccountNames()[account], Cause: err}
}
