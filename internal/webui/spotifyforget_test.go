package webui

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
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

// forgetWhilePlaying is a speaker whose now_playing shows location, with the
// stream it plays on record, for the removal-while-playing cases.
func forgetWhilePlaying(t *testing.T, location string) (*Server, *soapRecorder) {
	t.Helper()
	s, rec := newPlayTestServer(t)
	s.spotifyForgetLogins = func() (int, bool, error) { return 1, true, nil }
	s.boxNowReadFn = scriptNowPlayingDoc(`<nowPlaying source="UPNP"><ContentItem source="UPNP" location="` +
		location + `"/><playStatus>PLAY_STATE</playStatus></nowPlaying>`)
	s.setLastPlay(location, "Spotify", "", "audio/ogg")
	return s, rec
}

// #1077 Issue 40: the only login was removed while the Spotify app's session
// played. The stream is over for good, so the speaker stops at once, as a stop
// of the owner's, and the drop that follows brings nothing back.
func TestRemovingTheLoginsStopsTheSpotifyStream(t *testing.T) {
	s, rec := forgetWhilePlaying(t, "http://127.0.0.1:8888/spotify/stream.ogg")
	if code := deleteCredential(s, "127.0.0.1:5000").Code; code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	if !rec.has("Stop") {
		t.Fatalf("the speaker was not stopped: %v", rec.list())
	}
	if !s.userStoppedRecently() {
		t.Fatal("the stop is not noted as deliberate, the drop recovery would bring something back")
	}
	if s.play.tryClaimRePush() {
		t.Fatal("a later drop of the ended Spotify stream would still be recovered")
	}
}

// A key's Spotify stream ends the same way: its account is gone with the rest.
func TestRemovingTheLoginsStopsASpotifyKey(t *testing.T) {
	s, rec := forgetWhilePlaying(t, "http://127.0.0.1:8888/spotify/stream-3.ogg")
	deleteCredential(s, "127.0.0.1:5000")
	if !rec.has("Stop") {
		t.Fatalf("the speaker was not stopped: %v", rec.list())
	}
}

// Anything that is not STR's Spotify stream plays on.
func TestRemovingTheLoginsLeavesOtherSourcesAlone(t *testing.T) {
	s, rec := forgetWhilePlaying(t, "http://127.0.0.1:8888/stream/2")
	deleteCredential(s, "127.0.0.1:5000")
	if rec.count() != 0 {
		t.Fatalf("a radio station was touched: %v", rec.list())
	}
	if s.userStoppedRecently() {
		t.Fatal("a radio station was noted as stopped")
	}
}

// An engine that was not restarted changed nothing the speaker plays.
func TestRemovingNoLoginLeavesTheSpeakerAlone(t *testing.T) {
	s, rec := forgetWhilePlaying(t, "http://127.0.0.1:8888/spotify/stream.ogg")
	s.spotifyForgetLogins = func() (int, bool, error) { return 0, false, nil }
	deleteCredential(s, "127.0.0.1:5000")
	if rec.count() != 0 {
		t.Fatalf("the speaker was touched: %v", rec.list())
	}
}

// The x behind one account removes that account only (#2584).
func TestForgetOneSpotifyLogin(t *testing.T) {
	post := func(s *Server, remote, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/api/spotify/forget-login", strings.NewReader(body))
		r.RemoteAddr = remote
		rec := httptest.NewRecorder()
		s.handleSpotifyForgetLogin(rec, r)
		return rec
	}
	var asked []string
	s := forgetServer(func() (int, bool, error) { t.Error("every login was removed"); return 0, false, nil })
	s.spotifyForgetLogin = func(a string) (bool, bool, error) { asked = append(asked, a); return true, false, nil }
	if rec := post(s, "127.0.0.1:5000", `{"account":"anna"}`); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"removed":true`) {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if rec := post(s, "127.0.0.1:5000", `{}`); rec.Code != http.StatusBadRequest {
		t.Errorf("no account: status %d", rec.Code)
	}
	if rec := post(s, "203.0.113.9:5000", `{"account":"anna"}`); rec.Code != http.StatusForbidden {
		t.Errorf("from outside: status %d", rec.Code)
	}
	if len(asked) != 1 || asked[0] != "anna" {
		t.Fatalf("asked = %v", asked)
	}
}
