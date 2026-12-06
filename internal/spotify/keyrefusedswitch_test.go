package spotify

import (
	"context"
	"strings"
	"testing"
	"time"
)

// #2318: the app is told that a key played with the speaker's current account
// because Spotify refused the key's own. KeyAccountRefusedSince carries that
// with the account's display name, never its id.
func TestKeyAccountRefusedSinceNamesTheAccountNotItsID(t *testing.T) {
	prev := storedCredential{Username: "user-a", Data: []byte("a-blob")}
	target := storedCredential{Username: "user-b", Data: []byte("b-blob")}
	m, restarts := switchManager(t, &prev, target)
	m.rememberAccountName("user-b", "Grace")

	before := time.Now()
	if _, ok := m.KeyAccountRefusedSince(before); ok {
		t.Fatal("a refusal is reported before any switch")
	}
	go refuseActiveLogin(t, m, restarts)
	if _, err := m.switchAccountFrom(context.Background(), "user-a", "user-b"); err == nil {
		t.Fatal("the refused switch reported no error")
	}
	name, ok := m.KeyAccountRefusedSince(before)
	if !ok || name != "Grace" {
		t.Fatalf("KeyAccountRefusedSince = (%q, %v), want (Grace, true)", name, ok)
	}
	if strings.Contains(name, "user-b") {
		t.Fatal("the account id leaked")
	}
	// A press after the refusal does not inherit it.
	if _, ok := m.KeyAccountRefusedSince(time.Now().Add(time.Millisecond)); ok {
		t.Fatal("a later press sees the earlier refusal")
	}
}

// An account the speaker never learned the name of is reported without one,
// and the apps say "another account".
func TestKeyAccountRefusedSinceWithoutName(t *testing.T) {
	prev := storedCredential{Username: "user-a", Data: []byte("a-blob")}
	target := storedCredential{Username: "user-b", Data: []byte("b-blob")}
	m, restarts := switchManager(t, &prev, target)

	before := time.Now()
	go refuseActiveLogin(t, m, restarts)
	_, _ = m.switchAccountFrom(context.Background(), "user-a", "user-b")
	name, ok := m.KeyAccountRefusedSince(before)
	if !ok || name != "" {
		t.Fatalf("KeyAccountRefusedSince = (%q, %v), want (\"\", true)", name, ok)
	}
}

// With no login to go back to the key does not play with the current account,
// so nothing is reported here: the recall ends with no session instead.
func TestKeyAccountRefusedSinceNotWithoutPreviousLogin(t *testing.T) {
	target := storedCredential{Username: "user-b", Data: []byte("b-blob")}
	m, restarts := switchManager(t, nil, target)

	before := time.Now()
	go refuseActiveLogin(t, m, restarts)
	_, _ = m.switchAccountFrom(context.Background(), "", "user-b")
	if _, ok := m.KeyAccountRefusedSince(before); ok {
		t.Fatal("a refusal with no login to go back to was reported as played with the current account")
	}
}
