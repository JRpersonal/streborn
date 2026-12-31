package spotify

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/JRpersonal/streborn/anonymise"
)

// The account another one stands in for.
//
// When an account is busy on a phone, a start plays with another household
// account (busyaccount.go), and that one stays logged in. A start that names no
// account plays with whoever is logged in, so without a memory the next one
// would run as the wrong person: Alex's private playlist would not open and
// Alex's Liked Songs would play Sam's. So the speaker remembers whom it set
// aside, and the next start that names no account goes back to that account
// when the list may be that account's own, or once it is free.
//
// The memory ends when somebody decides who is logged in: a pick in the Spotify
// app, a key that plays with its own account, or a login copied here from
// another speaker. It counts only while the
// stand-in is the one logged in, and it survives a restart of the agent, as the
// stand-in's login does.

// accountAsideFile keeps it, in the per-account store. Not a .json file, so it
// is never read as a stored login.
const accountAsideFile = "account-set-aside"

type accountAside struct {
	Account string `json:"account"` // set aside
	StandIn string `json:"standIn"` // logged in for it
}

// asideLocked is the memory, read from its file the first time. Caller holds
// m.mu.
func (m *Manager) asideLocked() accountAside {
	if !m.busy.asideLoaded {
		m.busy.asideLoaded, m.busy.aside = true, accountAside{}
		if m.credStore != "" {
			var a accountAside
			if b, err := os.ReadFile(filepath.Join(m.credStore, accountAsideFile)); err == nil &&
				json.Unmarshal(b, &a) == nil && a.Account != "" && a.StandIn != "" {
				m.busy.aside = a
			}
		}
	}
	return m.busy.aside
}

// setAccountAside remembers that standIn is logged in for account. With keep, an
// account that account itself stands in for stays the one to go back to; a key
// names its own account, so it passes false.
func (m *Manager) setAccountAside(account, standIn string, keep bool) {
	m.storeWriteMu.Lock()
	defer m.storeWriteMu.Unlock()
	m.mu.Lock()
	old := m.asideLocked()
	a := accountAside{Account: account, StandIn: standIn}
	if keep && old.StandIn == account {
		a.Account = old.Account
	}
	if a.Account == a.StandIn {
		a = accountAside{}
	}
	m.busy.aside = a
	m.mu.Unlock()
	if a != old {
		m.writeAside(a)
	}
}

// dropAccountAside forgets it. Cheap when there is nothing to forget.
func (m *Manager) dropAccountAside(why string) {
	m.storeWriteMu.Lock()
	defer m.storeWriteMu.Unlock()
	m.mu.Lock()
	old := m.asideLocked()
	m.busy.aside = accountAside{}
	m.mu.Unlock()
	if old == (accountAside{}) {
		return
	}
	m.writeAside(accountAside{})
	m.logger.Info("spotify: no account is set aside any more", "account", anonymise.MaskAccount(old.Account), "why", why)
}

// writeAside puts a on disk, no file for the zero value. Caller holds
// storeWriteMu.
func (m *Manager) writeAside(a accountAside) {
	if m.credStore == "" {
		return
	}
	path := filepath.Join(m.credStore, accountAsideFile)
	var err error
	if a == (accountAside{}) {
		if err = os.Remove(path); errors.Is(err, os.ErrNotExist) {
			err = nil
		}
	} else {
		var b []byte
		if b, err = json.Marshal(a); err == nil {
			err = writeFileAtomic(path, b, 0o600)
		}
	}
	if err != nil {
		m.logger.Warn("spotify: could not store which account is set aside; it is forgotten when the speaker restarts", "why", captureFailReason(err))
	}
}

// accountSetAside is the account active stands in for, "" when there is none
// the speaker could go back to.
func (m *Manager) accountSetAside(active string) string {
	m.mu.Lock()
	a := m.asideLocked()
	m.mu.Unlock()
	if a.Account == "" || a.StandIn != active || !m.hasUsableAccountCopy(a.Account) {
		return ""
	}
	if ok, why := m.accountWorks(a.Account, active); !ok && why != keyAcctPlanUnknown {
		return "" // refused or free by now: it cannot play here
	}
	return a.Account
}

// ownListAside is the account whose own list (Liked Songs, a collection) a start
// that names no account means while active stands in for it, "" when the start
// is no such case. The error says that this account cannot play here: active
// would play its own list instead.
func (m *Manager) ownListAside(uri, active string) (string, error) {
	if !accountBoundKeyURI(uri) {
		return "", nil
	}
	m.mu.Lock()
	a := m.asideLocked()
	m.mu.Unlock()
	if a.Account == "" || a.StandIn != active {
		return "", nil
	}
	if m.accountSetAside(active) == "" {
		return "", m.ownListRefused(a.Account, uri)
	}
	return a.Account, nil
}

// ownListReady checks, after the switch back to owner, that its own list would
// really play as owner.
func (m *Manager) ownListReady(ctx context.Context, owner, uri string) error {
	user := m.currentUsername(ctx)
	if user == "" {
		user = m.activeAccount()
	}
	if user == owner {
		return nil
	}
	if !m.hasUsableAccountCopy(owner) {
		return m.ownListRefused(owner, uri) // refused during the switch
	}
	m.logger.Warn("spotify: could not go back to the account whose own list this is; not playing it with another account",
		"uri", uri, "account", anonymise.MaskAccount(owner), "loggedIn", anonymise.MaskAccount(user))
	return ErrSpotifyNotReachable
}

func (m *Manager) ownListRefused(owner, uri string) error {
	m.logger.Warn("spotify: the start holds the own list of an account the speaker cannot log in to play it; not playing it with another account",
		"uri", uri, "account", anonymise.MaskAccount(owner))
	return NewKeyAccountNoLoginError(m.AccountNames()[owner])
}

// chooseLoggedIn is the account choice of a start that names none.
func (m *Manager) chooseLoggedIn(ctx context.Context, uri, active string) keyAccountChoice {
	own := m.chooseKeyAccount("", uri, active)
	aside := m.accountSetAside(active)
	if aside == "" {
		return m.avoidBusyKeyAccount(ctx, own, uri)
	}
	back := own
	back.plays, back.switchTo = aside, aside
	goBack := func(why string) keyAccountChoice {
		m.logger.Info("spotify: going back to the account this speaker is usually logged in as",
			"account", anonymise.MaskAccount(aside), "loggedIn", anonymise.MaskAccount(active), "why", why, "uri", uri)
		return back
	}
	if !m.BusyCheckEnabled() {
		return goBack("the busy check is switched off")
	}
	// The list first: a confirmed playlist is remembered, so the busy check
	// below does not ask again with whatever time it has left.
	lctx, lcancel := context.WithTimeout(ctx, listCheckBudget)
	anyone, whyNot := m.contextPlaysForAnyone(lctx, uri)
	lcancel()
	actx, cancel := context.WithTimeout(ctx, asideCheckBudget)
	defer cancel()
	c := m.avoidBusyKeyAccount(actx, back, uri)
	switch {
	case c.busy != "":
		return c // still listening elsewhere, and another account plays
	case c.verdict == busyNo:
		return goBack("it is free")
	case c.verdict == busyYes:
		return goBack("nobody else can play this")
	}
	// Not known whether it plays: only a list that may be its own is worth
	// taking it for.
	if !anyone {
		return goBack(whyNot)
	}
	return m.avoidBusyKeyAccount(ctx, own, uri)
}
