package main

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// fakeLoginBox is a speaker's /spotify/credential: GET answers the stored
// login (404 when cred is empty), POST records what was copied onto it.
type fakeLoginBox struct {
	mu   sync.Mutex
	cred string
	got  string
}

func (f *fakeLoginBox) server() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/spotify/credential" {
			http.NotFound(w, r)
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		if r.Method == http.MethodPost {
			b, _ := io.ReadAll(r.Body)
			f.got = string(b)
			return
		}
		if f.cred == "" {
			http.Error(w, "no credential", http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(f.cred))
	}))
}

func (f *fakeLoginBox) received() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.got
}

// loginPair is two speakers with different accounts. They share a machine, so
// they are told apart by host name: the copy knows its source by host, as it
// does on a LAN.
func loginPair(t *testing.T, first, second string) (*App, []SpotifySyncTarget, []*fakeLoginBox) {
	t.Helper()
	boxes := []*fakeLoginBox{{cred: first}, {cred: second}}
	hosts := []string{"127.0.0.1", "localhost"}
	targets := make([]SpotifySyncTarget, len(boxes))
	for i, b := range boxes {
		srv := b.server()
		t.Cleanup(srv.Close)
		targets[i] = SpotifySyncTarget{Host: hosts[i], Port: listenPort(t, srv), Name: []string{"BoxA", "BoxB"}[i]}
	}
	a := newTestApp()
	a.logger = slog.New(slog.DiscardHandler)
	return a, targets, boxes
}

const (
	annaLogin = `{"username":"anna","data":"QUFB"}`
	benLogin  = `{"username":"ben","data":"QkJC"}`
)

// TestSpotifyStoredLoginsNamesTheAccountOnly: the list on screen gets each
// speaker's account id, in the order asked.
func TestSpotifyStoredLoginsNamesTheAccountOnly(t *testing.T) {
	a, targets, _ := loginPair(t, annaLogin, benLogin)
	got := a.SpotifyStoredLogins(targets)
	if len(got) != 2 || got[0].Account != "anna" || got[1].Account != "ben" {
		t.Fatalf("logins = %+v, want anna and ben", got)
	}
	if got[0].Host != targets[0].Host || got[1].Host != targets[1].Host {
		t.Errorf("hosts = %+v, want them in the order asked", got)
	}
}

// TestSpotifyStoredLoginsLeavesASpeakerWithoutLoginEmpty: no login and no
// answer both read as "no account", never as an error for the whole list.
func TestSpotifyStoredLoginsLeavesASpeakerWithoutLoginEmpty(t *testing.T) {
	a := newTestApp()
	empty := &fakeLoginBox{}
	srv := empty.server()
	defer srv.Close()
	got := a.SpotifyStoredLogins([]SpotifySyncTarget{
		{Host: "127.0.0.1", Port: listenPort(t, srv)},
		{Host: "127.0.0.1", Port: deadPort(t)},
		{},
	})
	if len(got) != 3 {
		t.Fatalf("rows = %d, want 3", len(got))
	}
	for i, g := range got {
		if g.Account != "" {
			t.Errorf("row %d account = %q, want empty", i, g.Account)
		}
	}
}

// TestSyncSpotifyLoginFromCopiesTheChosenLogin: with two accounts in the
// house the named speaker's login is the one that lands on the other, not the
// first speaker's.
func TestSyncSpotifyLoginFromCopiesTheChosenLogin(t *testing.T) {
	a, targets, boxes := loginPair(t, annaLogin, benLogin)
	res, err := a.SyncSpotifyLoginFrom("localhost", targets)
	if err != nil {
		t.Fatalf("SyncSpotifyLoginFrom: %v", err)
	}
	if boxes[0].received() != benLogin {
		t.Errorf("first speaker received %q, want the second speaker's login", boxes[0].received())
	}
	if boxes[1].received() != "" {
		t.Errorf("the source received a login %q, want it left alone", boxes[1].received())
	}
	if res["source"] != "BoxB" {
		t.Errorf("source = %v, want BoxB", res["source"])
	}
}

// TestSyncSpotifyLoginFromRefusesASourceWithoutLogin: a chosen speaker whose
// login is gone must not fall back to somebody else's account.
func TestSyncSpotifyLoginFromRefusesASourceWithoutLogin(t *testing.T) {
	a, targets, boxes := loginPair(t, "", annaLogin)
	_, err := a.SyncSpotifyLoginFrom("127.0.0.1", targets)
	if err == nil || !strings.Contains(err.Error(), "chosen speaker") {
		t.Fatalf("err = %v, want the chosen speaker named as having no login", err)
	}
	if boxes[0].received() != "" || boxes[1].received() != "" {
		t.Errorf("a login was copied, want none")
	}
	if _, err := a.SyncSpotifyLoginFrom(" ", targets); err == nil {
		t.Error("an empty source was accepted")
	}
}

// TestSyncSpotifyLoginStillTakesTheFirstLogin keeps the one-button copy as it
// was for callers that name no source.
func TestSyncSpotifyLoginStillTakesTheFirstLogin(t *testing.T) {
	a, targets, boxes := loginPair(t, annaLogin, benLogin)
	if _, err := a.SyncSpotifyLogin(targets); err != nil {
		t.Fatalf("SyncSpotifyLogin: %v", err)
	}
	if boxes[1].received() != annaLogin {
		t.Errorf("second speaker received %q, want the first speaker's login", boxes[1].received())
	}
}
