package webui

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
)

func forgetServer(forget func() (int, bool, error)) *Server {
	return &Server{
		logger:              slog.New(slog.NewTextHandler(io.Discard, nil)),
		spotifyForgetLogins: forget,
	}
}

func deleteCredential(s *Server, remote string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodDelete, "/spotify/credential", nil)
	r.RemoteAddr = remote
	rec := httptest.NewRecorder()
	s.handleSpotifyCredential(rec, r)
	return rec
}

// DELETE /spotify/credential is the owner's "remove the Spotify logins" (#2533).
func TestDeleteSpotifyCredentialRemovesTheLogins(t *testing.T) {
	calls := 0
	s := forgetServer(func() (int, bool, error) { calls++; return 2, true, nil })
	rec := deleteCredential(s, "127.0.0.1:5000")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if calls != 1 {
		t.Fatalf("the removal ran %d times", calls)
	}
	var got struct {
		OK              bool `json:"ok"`
		Accounts        int  `json:"accounts"`
		EngineRestarted bool `json:"engineRestarted"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("answer: %v (%s)", err, rec.Body)
	}
	if !got.OK || got.Accounts != 2 || !got.EngineRestarted {
		t.Fatalf("answer = %+v", got)
	}
}

func TestDeleteSpotifyCredentialReportsWhatWasLeft(t *testing.T) {
	s := forgetServer(func() (int, bool, error) { return 1, false, errors.New("could not remove state.json") })
	rec := deleteCredential(s, "127.0.0.1:5000")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status %d, want 500", rec.Code)
	}
}

// Like the export, the removal is for the home network only.
func TestDeleteSpotifyCredentialIsLANOnly(t *testing.T) {
	calls := 0
	s := forgetServer(func() (int, bool, error) { calls++; return 0, false, nil })
	rec := deleteCredential(s, "203.0.113.9:5000")
	if rec.Code != http.StatusForbidden || calls != 0 {
		t.Fatalf("status %d, removal ran %d times", rec.Code, calls)
	}
}

// An engine without the removal answers as before.
func TestDeleteSpotifyCredentialWithoutTheEngineFeature(t *testing.T) {
	s := forgetServer(nil)
	rec := deleteCredential(s, "127.0.0.1:5000")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status %d, want 405", rec.Code)
	}
}
