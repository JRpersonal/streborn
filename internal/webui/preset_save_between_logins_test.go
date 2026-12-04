package webui

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/JRpersonal/streborn/internal/presets"
)

// #2254: Liked Songs held onto a key while the engine was logging back in
// (it does that after the Spotify app moves playback to the speaker's own
// entry). The live read named nobody, the key went in without an account, and
// an account-less Liked Songs collides with another member's Liked Songs key,
// so the hold was refused as "already on key 8". The same hold seconds later,
// with the engine logged in again, saved fine.

func newBetweenLoginsServer(t *testing.T, starting func() string) *Server {
	t.Helper()
	s := newAccountStampServer(t, likedTestURI, "")
	s.spotifyStartingAccount = starting
	if err := s.presets.SetSlot(presets.Preset{
		Slot: 8, Name: "Liked Songs (other member)", Type: "spotify", URI: likedTestURI, Account: "other-member",
	}); err != nil {
		t.Fatalf("SetSlot: %v", err)
	}
	return s
}

func putLikedOnKey1(s *Server) *httptest.ResponseRecorder {
	r := httptest.NewRequest("PUT", "/api/presets/1?save=live",
		strings.NewReader(`{"name":"Liked Songs","type":"spotify","uri":"`+likedTestURI+`","account":""}`))
	w := httptest.NewRecorder()
	s.handlePresetSlot(w, r)
	return w
}

func TestLikedSongsSavedBetweenLoginsTakesTheStartingAccount(t *testing.T) {
	s := newBetweenLoginsServer(t, func() string { return "me" })
	w := putLikedOnKey1(s)
	if w.Code != 200 {
		t.Fatalf("status = %d (body %s), want the own Liked Songs stored next to the other member's key", w.Code, w.Body.String())
	}
	if p, _ := s.presets.Get(1); p.Account != "me" {
		t.Fatalf("account = %q, want the account the engine logs back in with", p.Account)
	}
	if p, _ := s.presets.Get(8); p.Account != "other-member" || p.URI != likedTestURI {
		t.Fatalf("the other member's key changed: %+v", p)
	}
}

// The fallback only fills an unknown account: when the engine logs back in as
// the member whose key it is, it is the same list and the refusal stands.
func TestLikedSongsSavedBetweenLoginsStillRefusedForTheSameAccount(t *testing.T) {
	s := newBetweenLoginsServer(t, func() string { return "other-member" })
	w := putLikedOnKey1(s)
	if w.Code != 409 || !strings.Contains(w.Body.String(), "already-on-slot") {
		t.Fatalf("status = %d (body %s), want 409 already-on-slot", w.Code, w.Body.String())
	}
}

// Nothing known at all: the URI decides, as before.
func TestLikedSongsSavedWithNoAccountAnywhereIsRefused(t *testing.T) {
	s := newBetweenLoginsServer(t, func() string { return "" })
	w := putLikedOnKey1(s)
	if w.Code != 409 {
		t.Fatalf("status = %d (body %s), want 409", w.Code, w.Body.String())
	}
}

// A live login wins over the starting account.
func TestSpotifySaveLiveLoginWinsOverTheStartingAccount(t *testing.T) {
	s := newBetweenLoginsServer(t, func() string { return "stale" })
	s.spotifyUser = func(context.Context) string { return "me" }
	if w := putLikedOnKey1(s); w.Code != 200 {
		t.Fatalf("status = %d (body %s)", w.Code, w.Body.String())
	}
	if p, _ := s.presets.Get(1); p.Account != "me" {
		t.Fatalf("account = %q, want the live login", p.Account)
	}
}
