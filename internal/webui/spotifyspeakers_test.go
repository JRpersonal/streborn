package webui

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// speakersOnLoopback lets the tests' speakers, which sit on loopback, pass the
// LAN check and the dial guard, and names ports as the agent ports.
func speakersOnLoopback(t *testing.T, ports ...int) {
	t.Helper()
	allowed, client, agentPorts := spotifySpeakerAllowed, spotifySpeakerClient, fleetAgentPorts
	spotifySpeakerAllowed = func(ip string) bool { return ip == "127.0.0.1" }
	spotifySpeakerClient = &http.Client{Timeout: 4 * time.Second}
	fleetAgentPorts = ports
	t.Cleanup(func() { spotifySpeakerAllowed, spotifySpeakerClient, fleetAgentPorts = allowed, client, agentPorts })
}

func speakerAt(ip string) func() []PeerLink {
	return func() []PeerLink { return []PeerLink{{Name: "Kitchen", IP: ip, URL: "http://" + ip + ":8888/"}} }
}

// blackHole accepts a connection and never answers, like the wrong agent port of
// a chassis.
func blackHole(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	return l.Addr().(*net.TCPAddr).Port
}

// The account in use with its state, the stored ones with their plans, from the
// port that answers while the other one swallows the call.
func TestSpotifyOnOtherSpeakers(t *testing.T) {
	var mu sync.Mutex
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.Method+" "+r.URL.String())
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		switch r.URL.Path {
		case "/spotify/info":
			_, _ = w.Write([]byte(`{"account":"account-a","product":"premium","playing":true}`))
		case "/spotify/credential":
			_, _ = w.Write([]byte(`{"all":true,"accounts":[{"username":"account-a","active":true,"plan":"premium"},{"username":"account-b","plan":"free"}]}`))
		}
	}))
	t.Cleanup(srv.Close)
	speakersOnLoopback(t, blackHole(t), portOf(t, srv))
	s := &Server{cachedPeersFn: speakerAt("127.0.0.1")}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	began := time.Now()
	got := s.SpotifyOnOtherSpeakers(ctx)
	if took := time.Since(began); took > 900*time.Millisecond {
		t.Fatalf("took %s, the silent port was waited for", took)
	}
	if got.Asked != 1 || got.Answered != 1 || len(got.Accounts) != 3 {
		t.Fatalf("got %+v", got)
	}
	if a := got.Accounts[0]; a.Account != "account-a" || a.Plan != "premium" || !a.Active || !a.Playing {
		t.Fatalf("the account in use: %+v", a)
	}
	if b := got.Accounts[2]; b.Account != "account-b" || b.Plan != "free" || b.Active || b.Playing {
		t.Fatalf("the stored account: %+v", b)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, p := range paths {
		if p != "GET /spotify/info" && p != "GET /spotify/credential?accounts=1" {
			t.Errorf("asked for %q", p)
		}
	}
}

// Older agents: no plan and no playing state in what they say, and the oldest
// answer the account list with their login, which is not taken.
func TestSpotifyOnAnOlderSpeaker(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/spotify/info" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"account":"account-a"}`))
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write([]byte(`{"all":true,"username":"account-a","data":"YQ==","accounts":[{"username":"account-x","plan":"premium"}]}`))
	}))
	t.Cleanup(srv.Close)
	speakersOnLoopback(t, portOf(t, srv))
	got := (&Server{cachedPeersFn: speakerAt("127.0.0.1")}).SpotifyOnOtherSpeakers(context.Background())
	if got.Answered != 1 || len(got.Accounts) != 1 || got.Accounts[0].Plan != "" || got.Accounts[0].Playing {
		t.Fatalf("got %+v", got)
	}
}

// A speaker that does not answer costs no more than the time given, and an
// address outside the LAN, or this speaker's own, is never dialled.
func TestSpotifyOnOtherSpeakersIsBounded(t *testing.T) {
	speakersOnLoopback(t, blackHole(t))
	s := &Server{cachedPeersFn: speakerAt("127.0.0.1")}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	began := time.Now()
	if got := s.SpotifyOnOtherSpeakers(ctx); got.Asked != 1 || got.Answered != 0 || len(got.Accounts) != 0 {
		t.Fatalf("got %+v", got)
	}
	if took := time.Since(began); took > time.Second {
		t.Fatalf("took %s", took)
	}
	spotifySpeakerAllowed = isLANPeer
	for _, ip := range []string{"203.0.113.7", "127.0.0.1"} {
		if got := (&Server{cachedPeersFn: speakerAt(ip)}).SpotifyOnOtherSpeakers(context.Background()); got.Asked != 0 {
			t.Errorf("%s was asked", ip)
		}
	}
	own := "192.0.2.1"
	spotifySpeakerAllowed = func(string) bool { return true }
	if got := (&Server{boxHost: own, cachedPeersFn: speakerAt(own)}).SpotifyOnOtherSpeakers(context.Background()); got.Asked != 0 {
		t.Error("asked itself")
	}
}

// The list other speakers read carries the plans, never a login.
func TestSpotifyAccountListCarriesThePlanWithoutTheLogin(t *testing.T) {
	s, _ := credStoreServer(&credStoreFake{logins: []SpotifyAccountLogin{{Username: "account-b", Data: []byte("blob-b"), Plan: "premium"}}})
	rec := credRequest(s, http.MethodGet, "/spotify/credential?accounts=1", nil)
	if b := rec.Body.String(); !strings.Contains(b, `"plan":"premium"`) || strings.Contains(b, `"data"`) {
		t.Fatalf("answer %s", b)
	}
}
