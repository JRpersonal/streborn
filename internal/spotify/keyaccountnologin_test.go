package spotify

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

const likedKeyURI = "spotify:playlist:" + likedSongsAlias

// Discussion #1077, issue 38: a key holding its account's own list must not
// play with another account when the speaker has no login of its own account.
func TestKeyAccountWithoutLogin(t *testing.T) {
	m, _ := resetManager(t)
	m.rememberAccountName("grace", "Grace")

	if name, missing := m.keyAccountWithoutLogin("grace", likedKeyURI, "owner"); !missing || name != "Grace" {
		t.Fatalf("Liked Songs key without its login: missing=%v name=%q", missing, name)
	}
	if _, missing := m.keyAccountWithoutLogin("grace", "spotify:user:grace:collection", "owner"); !missing {
		t.Fatal("a collection key without its login was let through")
	}
	if _, missing := m.keyAccountWithoutLogin("grace", "spotify:playlist:abc", "owner"); missing {
		t.Fatal("a playlist key was refused: other accounts can open it")
	}
	if _, missing := m.keyAccountWithoutLogin("grace", likedKeyURI, "grace"); missing {
		t.Fatal("a key of the logged-in account was refused")
	}
	if _, missing := m.keyAccountWithoutLogin("", likedKeyURI, "owner"); missing {
		t.Fatal("a key without an account was refused")
	}

	login := storedCredential{Username: "grace", Data: []byte("blob-grace")}
	writeJSON(t, filepath.Join(m.credStore, "grace.json"), login)
	if _, missing := m.keyAccountWithoutLogin("grace", likedKeyURI, "owner"); missing {
		t.Fatal("a key whose account has a stored login was refused")
	}
	// The stored login is the one Spotify refuses now: no login to switch to.
	writeJSON(t, filepath.Join(m.configDir, rejectedCredentialFile), login)
	if _, missing := m.keyAccountWithoutLogin("grace", likedKeyURI, "owner"); !missing {
		t.Fatal("a refused stored login counted as one the key can switch to")
	}
}

// The press that got past the gates is refused in PlayAccount itself: no play
// reaches the engine under the other account.
func TestPlayAccountRefusesOwnListKeyWithoutItsLogin(t *testing.T) {
	m, calls, cleanup := mockLibrespot(t)
	defer cleanup()
	err := m.PlayAccount(context.Background(), likedKeyURI, "grace", PlayOptions{})
	if !errors.Is(err, ErrKeyAccountNoLogin) {
		t.Fatalf("PlayAccount = %v, want the key-account refusal", err)
	}
	var e interface{ KeyAccountNoLogin() string }
	if !errors.As(err, &e) {
		t.Fatal("the refusal does not carry the account's name for the apps")
	}
	for _, c := range calls() {
		if c.path == "/player/play" {
			t.Fatalf("the key was played with another account: %v", pathsOf(calls()))
		}
	}
}
