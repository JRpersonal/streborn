package spotify

import (
	"testing"
	"time"
)

// Another account can log in inside one engine process (a tap in the Spotify
// app), so nothing that was learned about the account before may be read as
// the new one's.

const (
	freeAccountLine = `level=warning msg="this engine does not support free accounts"`
	authLine        = `level=info msg="authenticated AP" username="somebody"`
)

func TestTheFreeAccountLineEndsWithItsAccount(t *testing.T) {
	m := keyAcctManager(t, keyAcctWorld{copies: []string{keyOwner, loggedIn}})
	m.noteLibrespotLine(authLine)
	m.noteLibrespotLine(freeAccountLine)
	m.noteEngineAccount(keyOwner)
	if !m.PremiumRequired() {
		t.Fatal("the free account that logged the line does not gate")
	}
	m.noteLibrespotLine(authLine)
	m.noteEngineAccount(loggedIn)
	if m.PremiumRequired() {
		t.Fatal("the next account is gated by the free-account line of the one before")
	}
	if _, why := m.accountWorks(loggedIn, loggedIn); why == keyAcctFree {
		t.Fatal("the next account's keys are judged free by the line of the one before")
	}
}

// The engine logs the line right after the login, before any /status read has
// named the new account: that line is the new account's own and stays.
func TestTheNewAccountsOwnFreeLineSurvivesTheChange(t *testing.T) {
	m := keyAcctManager(t, keyAcctWorld{copies: []string{keyOwner, loggedIn}})
	m.noteLibrespotLine(authLine)
	m.noteEngineAccount(loggedIn)
	m.noteLibrespotLine(authLine)
	m.noteLibrespotLine(freeAccountLine)
	m.noteEngineAccount(keyOwner)
	if !m.PremiumRequired() {
		t.Fatal("the free account that just logged in is not gated")
	}
}

func TestTheNameTriesAreThoseOfOneAccount(t *testing.T) {
	m := keyAcctManager(t, keyAcctWorld{})
	m.noteEngineAccount(keyOwner)
	gen := m.productGen
	for range len(nameRetryBackoff) + 1 {
		m.scheduleNameRetry(keyOwner, gen, "test")
	}
	m.nameBurstStarted = true
	if at, _ := retryState(m); !at.IsZero() {
		t.Fatal("the first account still has a try left; the test is wrong")
	}
	m.noteEngineAccount(loggedIn)
	m.scheduleNameRetry(loggedIn, gen, "test")
	if at, n := retryState(m); at.IsZero() || n != 1 {
		t.Fatalf("the second account got no try of its own: at %v, retry %d", at, n)
	}
	if m.nameBurstStarted {
		t.Fatal("the second account's short burst counts as used")
	}
	// The same account gone for a moment and back is no new account.
	m.noteEngineAccount("")
	m.noteEngineAccount(loggedIn)
	if _, n := retryState(m); n != 1 {
		t.Fatalf("a moment without a login gave the account new tries (retry %d)", n)
	}
}

// A plan remembered as free from before the owner upgraded, no fresh one yet
// (Spotify answers 429), and the account's music is playing: the key must be
// saved, and nothing may call the account blocked.
func TestAPlayingAccountIsNotJudgedByARememberedFreePlan(t *testing.T) {
	m := keyAcctManager(t, keyAcctWorld{copies: []string{keyOwner}, plans: map[string]string{keyOwner: "free"}, active: keyOwner})
	if got := m.KeySaveBlock(keyOwner, plainList); got != keyAcctFree {
		t.Fatalf("before any audio the remembered plan stands: got %q", got)
	}
	m.noteAccountStreamed()
	if got := m.KeySaveBlock(keyOwner, plainList); got != "" {
		t.Fatalf("the save of what plays was refused with %q", got)
	}
	if list := m.blockedAccounts(keyOwner); len(list) != 0 {
		t.Fatalf("the account that plays is listed as blocked: %+v", list)
	}

	// A fresh free plan is no memory and stands.
	m.mu.Lock()
	m.productType, m.productCheckedAt = "free", time.Now()
	m.mu.Unlock()
	if got := m.KeySaveBlock(keyOwner, plainList); got != keyAcctFree {
		t.Fatalf("a free plan read in this engine run no longer counts: %q", got)
	}

	// Another account's audio says nothing about this one.
	m.noteEngineAccount(loggedIn)
	m.noteEngineAccount(keyOwner)
	if got := m.KeySaveBlock(keyOwner, plainList); got != keyAcctFree {
		t.Fatalf("after an account change the remembered plan stands again: got %q", got)
	}
}
