package webui

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

// #2434: a save of what plays that no account on the speaker could play is
// refused with a code the apps translate, and nothing is written.

const saveGateURI = "spotify:playlist:0abcdefghijklmnopqrstu"

type saveGateWorld struct {
	user      string // the engine's live account
	canRecall bool
	block     string // KeySaveBlock's answer
	premium   bool   // PremiumRequiredFor's answer
}

func newSaveGateEngineServer(t *testing.T, w saveGateWorld) *Server {
	t.Helper()
	s := newAccountStampServer(t, saveGateURI, w.user)
	s.spotifyCanRecall = func(context.Context) bool { return w.canRecall }
	s.spotifyKeySaveBlock = func(string, string) string { return w.block }
	s.spotifyPremiumRequired = func(string, string) (bool, string) { return w.premium, "test" }
	return s
}

func putSpotifyKey(s *Server, query, account string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("PUT", "/api/presets/2"+query,
		strings.NewReader(`{"name":"Creed Popular","type":"spotify","uri":"`+saveGateURI+`","account":"`+account+`"}`))
	w := httptest.NewRecorder()
	s.handlePresetSlot(w, r)
	return w
}

func refusalCodeOf(t *testing.T, w *httptest.ResponseRecorder) (code, reason string) {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("refusal body is not JSON: %v (%s)", err, w.Body.String())
	}
	code, _ = body["code"].(string)
	reason, _ = body["reason"].(string)
	if msg, _ := body["error"].(string); !strings.Contains(msg, "(STR)") {
		t.Errorf("the refusal does not say where to connect: %q", msg)
	}
	return code, reason
}

func TestSpotifyLiveSaveRefusedWhenNoAccountCouldPlayIt(t *testing.T) {
	cases := []struct {
		name       string
		world      saveGateWorld
		account    string
		wantCode   string
		wantReason string
	}{
		{"no account anywhere", saveGateWorld{user: "", canRecall: true}, "", spotifyKeyNoLogin, "no-account"},
		{"no usable login", saveGateWorld{user: "me", canRecall: false}, "", spotifyKeyNoLogin, "no-usable-login"},
		{"the login was rejected", saveGateWorld{user: "me", canRecall: true, block: "login-rejected"}, "", spotifyKeyNoLogin, "login-rejected"},
		{"a refused account, no fallback", saveGateWorld{user: "me", canRecall: true, block: "refused"}, "", spotifyKeyAccountCannotPlay, "refused"},
		{"a free account, no fallback", saveGateWorld{user: "me", canRecall: true, block: "free"}, "", spotifyKeyAccountCannotPlay, "free"},
		{"the plan gate refuses", saveGateWorld{user: "me", canRecall: true, premium: true}, "", spotifyKeyAccountCannotPlay, "free"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := newSaveGateEngineServer(t, c.world)
			w := putSpotifyKey(s, "?save=live", c.account)
			if w.Code != 422 {
				t.Fatalf("status = %d (body %s), want 422", w.Code, w.Body.String())
			}
			code, reason := refusalCodeOf(t, w)
			if code != c.wantCode || reason != c.wantReason {
				t.Fatalf("code %q reason %q, want %q %q", code, reason, c.wantCode, c.wantReason)
			}
			if _, ok := s.presets.Get(2); ok {
				t.Fatal("the refused key was stored anyway")
			}
		})
	}
}

// The case that must not break: an account that plays is stored as before.
func TestSpotifyLiveSaveStoredWhenTheAccountPlays(t *testing.T) {
	s := newSaveGateEngineServer(t, saveGateWorld{user: "me", canRecall: true})
	w := putSpotifyKey(s, "?save=live", "")
	if w.Code != 200 {
		t.Fatalf("status = %d (body %s), want 200", w.Code, w.Body.String())
	}
	if p, ok := s.presets.Get(2); !ok || p.Account != "me" {
		t.Fatalf("stored = %+v (ok %v), want the key under the live account", p, ok)
	}
}

// A restore, copy or rename re-writes a key the user already has: never
// judged, so a backup of Spotify keys still goes back onto a speaker that has
// nobody logged in yet.
func TestSpotifyRewriteNotJudged(t *testing.T) {
	s := newSaveGateEngineServer(t, saveGateWorld{user: "", canRecall: false, block: "refused", premium: true})
	w := putSpotifyKey(s, "", "someone")
	if w.Code != 200 {
		t.Fatalf("status = %d (body %s), want 200 for a plain re-write", w.Code, w.Body.String())
	}
}

// A speaker without the Spotify engine has nothing to judge with.
func TestSpotifyLiveSaveWithoutEngineNotJudged(t *testing.T) {
	s := newAccountStampServer(t, saveGateURI, "")
	w := putSpotifyKey(s, "?save=live", "")
	if w.Code != 200 {
		t.Fatalf("status = %d (body %s), want 200 without an engine", w.Code, w.Body.String())
	}
}
