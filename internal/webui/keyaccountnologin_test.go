package webui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/presets"
)

// keyAccountNoLoginErr stands in for spotify.KeyAccountNoLoginError, which
// webui recognises by its method.
type keyAccountNoLoginErr struct{ name string }

func (e keyAccountNoLoginErr) Error() string {
	return "spotify: the key's account has no login on this speaker, and the key holds that account's own list"
}
func (e keyAccountNoLoginErr) KeyAccountNoLogin() string { return e.name }

// Discussion #1077, issue 38: a Liked Songs key whose account has no login on
// the speaker played the logged-in person's Liked Songs. The gate refuses it
// before the wake, with its own code and the account's display name; a key
// whose list other accounts can open is let through as before.
func TestRecallGateRefusesAnOwnListKeyWithoutItsLogin(t *testing.T) {
	s, _ := newPlayTestServer(t)
	s.spotifyPlay = func(context.Context, string, string, bool, bool) error { return nil }
	s.spotifyCanRecall = func(context.Context) bool { return true }
	s.spotifyPremiumRequired = func(string, string) (bool, string) { return false, "" }
	s.spotifyKeyAccountWithoutLogin = func(account, uri string) (string, bool) {
		return "Grace", account == "grace" && strings.Contains(uri, "collection")
	}

	liked := presets.Preset{Slot: 11, Name: "Liked Songs (G)", Type: "spotify", URI: "spotify:user:grace:collection", Account: "grace"}
	ref := s.recallRefusal(11, &liked)
	if ref == nil {
		t.Fatal("a Liked Songs key without its account's login was let through")
	}
	if body, _ := ref.JSON.(map[string]any); ref.Code != "spotify-key-account-no-login" || body["account"] != "Grace" {
		t.Fatalf("refusal = %+v, want the key-account code with the account's name", ref)
	}
	playlist := presets.Preset{Slot: 12, Name: "Mix (G)", Type: "spotify", URI: "spotify:playlist:abc", Account: "grace"}
	if ref := s.recallRefusal(12, &playlist); ref != nil {
		t.Fatalf("a playlist key of the same account was refused: %+v", ref)
	}
}

// Discussion #1587: a playlist key whose account has no login while no account
// here can play it is refused before the wake, ahead of the plan gate, which
// would speak of the logged-in account.
func TestRecallGateAsksForTheKeysLogin(t *testing.T) {
	s, _ := newPlayTestServer(t)
	s.spotifyPlay = func(context.Context, string, string, bool, bool) error { return nil }
	s.spotifyCanRecall = func(context.Context) bool { return true }
	s.spotifyPremiumRequired = func(string, string) (bool, string) { return true, "" }
	s.spotifyKeyNeedsItsLogin = func(account, _ string) (string, bool) { return "Grace", account == "grace" }

	key := presets.Preset{Slot: 5, Name: "Mix (G)", Type: "spotify", URI: "spotify:playlist:abc", Account: "grace"}
	ref := s.recallRefusal(5, &key)
	if ref == nil {
		t.Fatal("the key was let through")
	}
	body, _ := ref.JSON.(map[string]any)
	if ref.Code != "spotify-key-account-no-login" || body["account"] != "Grace" || body["reason"] != keyLoginMissingReason {
		t.Fatalf("refusal = %+v", ref)
	}
	key.Account = "owner"
	if ref := s.recallRefusal(5, &key); ref == nil || ref.Code != "spotify-premium-required" {
		t.Fatalf("another account's key = %+v, want the plan gate's answer", ref)
	}
}

// The press that got past the gate ends with a note naming the account, which
// both apps read from /api/status, and is recognised as no play at all.
func TestKeyAccountNoLoginOutcome(t *testing.T) {
	s := keyOutcomeServer()
	err := error(keyAccountNoLoginErr{name: "Grace"})
	if !isKeyAccountNoLogin(err) || !isKeyAccountNoLogin(errors.Join(errors.New("wrapped"), err)) {
		t.Fatal("the key-account refusal is not recognised")
	}
	if isKeyAccountNoLogin(errors.New("spotify: no live device session for recall")) {
		t.Fatal("a missing session read as a key-account refusal")
	}
	if state, code, _ := spotifyPlayOutcome(err, false); state != "failed" || code != "spotify-not-logged-in" {
		t.Fatalf("a start without a key ends as %q %q", state, code)
	}
	s.NoteSpotifyKeyOutcome(11, err, time.Now())
	o := outcomeOf(s, 11)
	if o.Code != KeyOutcomeKeyAccountNoLogin || o.Account != "Grace" {
		t.Fatalf("outcome = %+v", o)
	}
	body := string(s.withKeyNotes([]byte(`<nowPlaying source="UPNP"></nowPlaying>`)))
	if !strings.Contains(body, `code="key-account-no-login"`) || !strings.Contains(body, `account="Grace"`) {
		t.Fatalf("status body %s", body)
	}
}
