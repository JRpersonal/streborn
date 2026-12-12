package webui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/presets"
)

// A key that played with another household account because its own was
// playing elsewhere says so with both display names, and the refused-switch
// note keeps priority over it (it is the press's own failure).
func TestSpotifyKeyOutcomeAccountBusy(t *testing.T) {
	s := keyOutcomeServer()
	s.spotifyKeyAccountRefusedSince = func(time.Time) (string, bool) { return "", false }
	s.spotifyKeyAccountBusySince = func(time.Time) (string, string, bool) { return "Alex", "Sam", true }
	s.NoteSpotifyKeyOutcome(3, nil, time.Now())
	o := outcomeOf(s, 3)
	if o.Code != KeyOutcomeAccountBusyPlayedOther || o.Account != "Alex" || o.PlaysAs != "Sam" {
		t.Fatalf("outcome = %+v", o)
	}
	body := string(s.withKeyNotes([]byte(`<nowPlaying source="UPNP"></nowPlaying>`)))
	if !strings.Contains(body, `code="account-busy-played-other"`) || !strings.Contains(body, `account="Alex"`) || !strings.Contains(body, `playsAs="Sam"`) {
		t.Fatalf("status body %s", body)
	}

	s.spotifyKeyAccountRefusedSince = func(time.Time) (string, bool) { return "Grace", true }
	s.NoteSpotifyKeyOutcome(3, nil, time.Now())
	if o := outcomeOf(s, 3); o.Code != KeyOutcomeAccountRefusedPlayedCurrent || o.PlaysAs != "" {
		t.Fatalf("outcome = %+v, want the refusal", o)
	}
}

// Names ride only on the account codes.
func TestKeyOutcomeNamesOnlyOnAccountCodes(t *testing.T) {
	s := keyOutcomeServer()
	s.noteKeyOutcomeNames(5, KeyOutcomeNoLogin, "Alex", "Sam")
	if o := outcomeOf(s, 5); o.Account != "" || o.PlaysAs != "" {
		t.Fatalf("outcome = %+v", o)
	}
}

// The reverse note goes to the key holding the context the speaker went on
// with; a context no key holds gets no note.
func TestSpotifyBusyContinuedNotesTheKey(t *testing.T) {
	s := keyOutcomeServer()
	s.presets = presets.New()
	_ = s.presets.SetSlot(presets.Preset{Slot: 9, Type: "spotify", URI: "spotify:playlist:abc", Name: "Mix"})
	_ = s.presets.SetSlot(presets.Preset{Slot: 2, Type: "spotify", URI: "spotify:playlist:abc", Name: "Mix too"})
	s.NoteSpotifyBusyContinued("spotify:station:playlist:abc", "Alex", "Sam")
	if o := outcomeOf(s, 2); o.Code != KeyOutcomeAccountBusyContinued || o.Account != "Alex" || o.PlaysAs != "Sam" {
		t.Fatalf("outcome = %+v, want the lowest key holding the list", o)
	}
	s.NoteSpotifyBusyContinued("spotify:album:none", "Alex", "Sam")
	if n := len(s.KeyOutcomes()); n != 1 {
		t.Fatalf("%d outcomes, want only the one key note", n)
	}
}

// The debug switch reads and turns the check, LAN only, 404 without Spotify.
func TestSpotifyBusyCheckEndpoint(t *testing.T) {
	s := keyOutcomeServer()
	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/debug/spotify-busy-check", nil)
	req.RemoteAddr = "127.0.0.1:1234"
	s.handleSpotifyBusyCheck(rr, req)
	if rr.Code != http.StatusNotFound {
		t.Fatalf("without Spotify: %d", rr.Code)
	}
	on := true
	s.spotifyBusyCheckEnabled = func() bool { return on }
	s.spotifySetBusyCheck = func(v bool) error { on = v; return nil }
	rr = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/debug/spotify-busy-check", strings.NewReader(`{"enabled":false}`))
	req.RemoteAddr = "127.0.0.1:1234"
	s.handleSpotifyBusyCheck(rr, req)
	if rr.Code != http.StatusOK || on || !strings.Contains(rr.Body.String(), `"enabled":false`) {
		t.Fatalf("POST: %d %s on=%v", rr.Code, rr.Body.String(), on)
	}
	rr = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/debug/spotify-busy-check", strings.NewReader(`{}`))
	req.RemoteAddr = "127.0.0.1:1234"
	s.handleSpotifyBusyCheck(rr, req)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("empty POST: %d", rr.Code)
	}
}
