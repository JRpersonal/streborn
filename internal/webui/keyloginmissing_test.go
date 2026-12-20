package webui

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/presets"
	"github.com/JRpersonal/streborn/internal/spotify"
)

// Discussion #1077 (ST10, v1.20.3): key 5, saved under an account whose login
// Spotify had ended, played with the speaker's other account, which may not
// open that account's playlist. The press used to re-point the speaker at a
// dead stream for half a minute and end in INVALID_SOURCE without a word.
// Now the background play ends the recall: the speaker is stopped, no retry
// is fired, and the key's note names the account for both apps.
func TestAppPressStopsWhenTheKeysLoginIsMissing(t *testing.T) {
	s, rec := newPlayTestServer(t)
	if err := s.presets.SetSlot(presets.Preset{
		Slot: 5, Name: "Mix (G)", Type: "spotify", URI: "spotify:playlist:6IIrc9Z46FQybADtN3PUlY", Account: "user-g",
	}); err != nil {
		t.Fatalf("SetSlot: %v", err)
	}
	s.spotifyCanRecall = func(context.Context) bool { return true }
	var plays atomic.Int32
	s.spotifyPlay = func(context.Context, string, string, bool, bool) error {
		plays.Add(1)
		return &spotify.KeyLoginMissingError{Name: "Grace", Cause: errors.New("go-librespot /player/play: status 500")}
	}
	w := httptest.NewRecorder()
	s.handlePlaySlot(w, httptest.NewRequest(http.MethodPost, "/api/play/5", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	deadline := time.Now().Add(5 * time.Second)
	for outcomeOf(s, 5).Code == "" && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	o := outcomeOf(s, 5)
	if o.Code != KeyOutcomeKeyLoginMissing || o.Account != "Grace" {
		t.Fatalf("outcome = %+v, want the missing login with the account's name", o)
	}
	for !rec.has("Stop") && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !rec.has("Stop") {
		t.Errorf("the speaker was not stopped: %v", rec.list())
	}
	// No verify re-Play into the dead stream.
	time.Sleep(200 * time.Millisecond)
	if n := plays.Load(); n != 1 {
		t.Errorf("plays = %d, want the press's one", n)
	}
	body := string(s.withKeyNotes([]byte(`<nowPlaying source="INVALID_SOURCE"></nowPlaying>`)))
	if !strings.Contains(body, `code="key-login-missing"`) || !strings.Contains(body, `account="Grace"`) {
		t.Fatalf("status body %s", body)
	}
	if strings.Contains(body, "user-g") {
		t.Fatal("the account id reached the status body")
	}
}

// webui recognises the error by its method, wrapped or not, and tells it
// apart from the own-list refusal and a missing session.
func TestKeyLoginMissingIsRecognised(t *testing.T) {
	err := error(&spotify.KeyLoginMissingError{Name: "Grace"})
	if name, ok := keyLoginMissingName(fmtWrap(err)); !ok || name != "Grace" {
		t.Fatalf("keyLoginMissingName = %q, %v", name, ok)
	}
	if isKeyAccountNoLogin(err) || isNoSpotifySession(err) || isSpotifyNotReachable(err) || isSpotifyKeyDenied(err) {
		t.Error("the missing login reads as another case")
	}
	if isKeyLoginMissing(errors.New("go-librespot /player/play: status 500")) {
		t.Error("a bare play failure reads as the missing login")
	}
}

func fmtWrap(err error) error { return errors.Join(errors.New("recall"), err) }
