package spotify

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// The busy-account check (busyaccount.go) against a fake engine that logs in
// as whatever state.json names (so an account switch is real), a fake Web API
// that answers per token, and a fake oEmbed that knows the public playlists.

const (
	busyKeyAcct   = "keyowneraccount1" // the key's account, the one listening elsewhere
	busyOtherAcct = "otheraccount0002" // another household account
	busyThirdAcct = "thirdaccount0003" // a third one
	publicList    = "spotify:playlist:0publicplaylist0000001"
	privateList   = "spotify:playlist:0privateplaylist000002"
	phonePlaying  = `{"active_device_id":"phone","devices":[{"id":"phone","type":"smartphone"},{"id":"me","type":"speaker","is_self":true}],"now_playing":{"context_uri":"spotify:album:x","track_uri":"spotify:track:p","playing":true}}`
	phonePaused   = `{"active_device_id":"phone","devices":[{"id":"phone","type":"smartphone"},{"id":"me","type":"speaker","is_self":true}],"now_playing":{"context_uri":"spotify:album:x","track_uri":"spotify:track:p","playing":false,"paused":true}}`
	speakerTookIt = `{"active_device_id":"kitchen","devices":[{"id":"kitchen","type":"speaker"},{"id":"me","type":"speaker","is_self":true}],"now_playing":{"context_uri":"spotify:album:x","track_uri":"spotify:track:p","playing":true}}`
	nothingPlays  = `{"active_device_id":"","devices":[{"id":"me","type":"speaker","is_self":true}]}`
	webPlaying    = `{"is_playing":true,"device":{"name":"Phone","type":"Smartphone"},"item":{"uri":"spotify:track:p"}}`
	webPaused     = `{"is_playing":false,"device":{"name":"Phone","type":"Smartphone"}}`
)

type busyEngine struct {
	mu       sync.Mutex
	m        *Manager
	noMint   bool              // an engine without POST /token/account
	clusters map[string]string // logged-in account -> /connect/devices answer ("" = 404)
	plays    []map[string]any
	mints    []string
	paused   bool
	track    string
	// relogin is how many more /connect/devices questions find the engine
	// between two logins: no cluster and no token until they are used up.
	// Negative: it never comes back.
	relogin int
	// mintCode, when set for an account, is what /token/account answers for it.
	mintCode map[string]int
	// hang delays every /connect/devices answer; stuck, when set, is the
	// account the engine stays on whatever login it is given.
	hang  time.Duration
	stuck string
}

func (e *busyEngine) user() string {
	if e.stuck != "" {
		return e.stuck
	}
	cred, ok := e.m.readStateCredential()
	if !ok {
		return ""
	}
	return cred.Username
}

func (e *busyEngine) handler(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/connect/devices" && e.hang > 0 {
		time.Sleep(e.hang)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	user := e.user()
	switch r.URL.Path {
	case "/":
		features := []string{engineFeaturePlayShuffleContext}
		if !e.noMint {
			features = append(features, engineFeatureTokenForAccount)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"playback_ready": true, "features": features})
	case "/status":
		_ = json.NewEncoder(w).Encode(map[string]any{
			"username": user, "paused": e.paused, "buffering": false, "shuffle_context": false,
			"track": map[string]string{"uri": e.track, "name": "Song"},
		})
	case "/connect/devices":
		if e.relogin != 0 {
			e.relogin--
			w.WriteHeader(http.StatusNoContent)
			return
		}
		c := e.clusters[user]
		if c == "" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(c))
	case "/token":
		if e.relogin != 0 {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"token": "tok-" + user})
	case "/token/account":
		if e.noMint {
			http.NotFound(w, r)
			return
		}
		var cred storedCredential
		_ = json.NewDecoder(r.Body).Decode(&cred)
		e.mints = append(e.mints, cred.Username)
		if code := e.mintCode[cred.Username]; code != 0 {
			w.WriteHeader(code)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"token": "tok-" + cred.Username})
	case "/player/play":
		body := map[string]any{}
		_ = json.NewDecoder(r.Body).Decode(&body)
		e.plays = append(e.plays, body)
		e.track, e.paused = "spotify:track:first", true
		if s, _ := body["skip_to_uri"].(string); s != "" {
			e.track = s
		}
		waitForClockTick()
		e.m.noteLibrespotLine(`level=info msg="loaded track \"Song\" (paused: true, position: 0ms, duration: 200000ms, prefetched: false)"`)
	case "/player/pause":
		e.paused = true
	case "/player/resume":
		e.paused = false
	}
}

func (e *busyEngine) snapshot() (plays []map[string]any, mints []string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]map[string]any(nil), e.plays...), append([]string(nil), e.mints...)
}

// busyWorld wires a manager to the three fakes. players maps an account to its
// Web API answer ("" = 204, nothing plays, "429" = Spotify's rate limit,
// "hang" = no answer), me an
// account to the plan /v1/me answers for it ("" = 404, "429" as above), state the
// same for the client endpoint's product state, where "403" is that status.
type busyWorld struct {
	active   string
	copies   []string
	plans    map[string]string
	clusters map[string]string
	players  map[string]string
	me       map[string]string
	state    map[string]string
	noMint   bool
}

func newBusyWorld(t *testing.T, w busyWorld) (*Manager, *busyEngine, *syncBuf) {
	t.Helper()
	fastConfirm(t)
	m := keyAcctManager(t, keyAcctWorld{copies: w.copies, plans: w.plans, active: w.active})
	var logBuf syncBuf
	m.logger = slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	if w.active != "" {
		if err := m.writeActiveCredential(storedCredential{Username: w.active, Data: []byte(w.active + "-login")}); err != nil {
			t.Fatal(err)
		}
	}
	e := &busyEngine{m: m, clusters: w.clusters, noMint: w.noMint}
	eng := httptest.NewServer(http.HandlerFunc(e.handler))
	t.Cleanup(eng.Close)
	m.apiAddr = strings.TrimPrefix(eng.URL, "http://")

	web := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		acct := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer tok-")
		body := w.players[acct]
		if body == "hang" {
			select {
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
			}
			return
		}
		if r.URL.Path == "/v1/me" || r.URL.Path == "/state" {
			body = w.me[acct]
			if r.URL.Path == "/state" {
				body = w.state[acct]
			}
			if body == "403" {
				rw.WriteHeader(http.StatusForbidden)
				return
			}
			if body == "" {
				http.NotFound(rw, r)
				return
			}
			if body != "429" {
				body = `{"product":"` + body + `"}`
			}
		}
		if body == "429" {
			rw.Header().Set("Retry-After", "60")
			rw.WriteHeader(http.StatusTooManyRequests)
			return
		}
		if body != "" {
			_, _ = rw.Write([]byte(body))
			return
		}
		rw.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(web.Close)
	oembed := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Query().Get("url"), "0publicplaylist0000001") {
			_, _ = rw.Write([]byte(`{"title":"Public mix"}`))
			return
		}
		http.NotFound(rw, r)
	}))
	t.Cleanup(oembed.Close)
	oldMe, oldState := storedPlanMeURL, productStateURL
	storedPlanMeURL, productStateURL = web.URL+"/v1/me", web.URL+"/state"
	t.Cleanup(func() { storedPlanMeURL, productStateURL = oldMe, oldState })
	oldPlayer, oldOEmbed, oldSettle := spotifyPlayerURL, busyOEmbedURL, takeoverSettle
	spotifyPlayerURL, busyOEmbedURL, takeoverSettle = web.URL+"/v1/me/player", oembed.URL+"/oembed", 100*time.Millisecond
	t.Cleanup(func() { spotifyPlayerURL, busyOEmbedURL, takeoverSettle = oldPlayer, oldOEmbed, oldSettle })
	t.Cleanup(func() {
		if t.Failed() {
			t.Log(logBuf.String())
		}
	})
	return m, e, &logBuf
}

var busyPremium = map[string]string{busyKeyAcct: "premium", busyOtherAcct: "premium", busyThirdAcct: "premium"}

// The forward decision on a key press, case by case.
func TestBusyKeyAccountChoice(t *testing.T) {
	both := []string{busyKeyAcct, busyOtherAcct}
	cases := []struct {
		name         string
		world        busyWorld
		key, uri     string
		wantCase     string
		wantSwitchTo string
		wantPlays    string
	}{
		{
			name:  "key account plays on a phone: another stored account that is free plays the key",
			world: busyWorld{active: busyKeyAcct, copies: both, plans: busyPremium, clusters: map[string]string{busyKeyAcct: phonePlaying}},
			key:   busyKeyAcct, uri: publicList,
			wantCase: keyAcctBusyUseStored, wantSwitchTo: busyOtherAcct, wantPlays: busyOtherAcct,
		},
		{
			name:  "key account paused on a phone: not busy, its own account",
			world: busyWorld{active: busyKeyAcct, copies: both, plans: busyPremium, clusters: map[string]string{busyKeyAcct: phonePaused}},
			key:   busyKeyAcct, uri: publicList,
			wantCase: keyAcctOwn, wantSwitchTo: busyKeyAcct, wantPlays: busyKeyAcct,
		},
		{
			name:  "this speaker is the one playing it: not busy",
			world: busyWorld{active: busyKeyAcct, copies: both, plans: busyPremium, clusters: map[string]string{busyKeyAcct: strings.Replace(phonePlaying, `"active_device_id":"phone"`, `"active_device_id":"me"`, 1)}},
			key:   busyKeyAcct, uri: publicList,
			wantCase: keyAcctOwn, wantSwitchTo: busyKeyAcct, wantPlays: busyKeyAcct,
		},
		{
			name:  "Liked Songs key: its own account even while busy",
			world: busyWorld{active: busyKeyAcct, copies: both, plans: busyPremium, clusters: map[string]string{busyKeyAcct: phonePlaying}},
			key:   busyKeyAcct, uri: likedList,
			wantCase: keyAcctOwn, wantSwitchTo: busyKeyAcct, wantPlays: busyKeyAcct,
		},
		{
			name:  "collection key: its own account",
			world: busyWorld{active: busyKeyAcct, copies: both, plans: busyPremium, clusters: map[string]string{busyKeyAcct: phonePlaying}},
			key:   busyKeyAcct, uri: "spotify:user:someone:collection",
			wantCase: keyAcctOwn, wantSwitchTo: busyKeyAcct, wantPlays: busyKeyAcct,
		},
		{
			name:  "private playlist (oEmbed does not know it): its own account",
			world: busyWorld{active: busyKeyAcct, copies: both, plans: busyPremium, clusters: map[string]string{busyKeyAcct: phonePlaying}},
			key:   busyKeyAcct, uri: privateList,
			wantCase: keyAcctOwn, wantSwitchTo: busyKeyAcct, wantPlays: busyKeyAcct,
		},
		{
			name:  "an album plays for anyone",
			world: busyWorld{active: busyKeyAcct, copies: both, plans: busyPremium, clusters: map[string]string{busyKeyAcct: phonePlaying}},
			key:   busyKeyAcct, uri: "spotify:album:0albumalbumalbumalbum1",
			wantCase: keyAcctBusyUseStored, wantSwitchTo: busyOtherAcct, wantPlays: busyOtherAcct,
		},
		{
			name: "the other account is playing too: no account qualifies, its own",
			world: busyWorld{active: busyKeyAcct, copies: both, plans: busyPremium, clusters: map[string]string{busyKeyAcct: phonePlaying},
				players: map[string]string{busyOtherAcct: webPlaying}},
			key: busyKeyAcct, uri: publicList,
			wantCase: keyAcctOwn, wantSwitchTo: busyKeyAcct, wantPlays: busyKeyAcct,
		},
		{
			name: "the other account is paused on its phone: it qualifies",
			world: busyWorld{active: busyKeyAcct, copies: both, plans: busyPremium, clusters: map[string]string{busyKeyAcct: phonePlaying},
				players: map[string]string{busyOtherAcct: webPaused}},
			key: busyKeyAcct, uri: publicList,
			wantCase: keyAcctBusyUseStored, wantSwitchTo: busyOtherAcct, wantPlays: busyOtherAcct,
		},
		{
			name: "the other account is free (no Premium): no account qualifies",
			world: busyWorld{active: busyKeyAcct, copies: both, plans: map[string]string{busyKeyAcct: "premium", busyOtherAcct: "free"},
				clusters: map[string]string{busyKeyAcct: phonePlaying}},
			key: busyKeyAcct, uri: publicList,
			wantCase: keyAcctOwn, wantSwitchTo: busyKeyAcct, wantPlays: busyKeyAcct,
		},
		{
			name:  "the other account's plan was never read: it does not qualify",
			world: busyWorld{active: busyKeyAcct, copies: both, plans: map[string]string{busyKeyAcct: "premium"}, clusters: map[string]string{busyKeyAcct: phonePlaying}},
			key:   busyKeyAcct, uri: publicList,
			wantCase: keyAcctOwn, wantSwitchTo: busyKeyAcct, wantPlays: busyKeyAcct,
		},
		{
			name: "an engine that cannot mint tokens cannot clear the other account: as before",
			world: busyWorld{active: busyKeyAcct, copies: both, plans: busyPremium, clusters: map[string]string{busyKeyAcct: phonePlaying},
				noMint: true},
			key: busyKeyAcct, uri: publicList,
			wantCase: keyAcctOwn, wantSwitchTo: busyKeyAcct, wantPlays: busyKeyAcct,
		},
		{
			name: "key of a stored account playing on its phone, the logged-in account is free: plays with it, no switch",
			world: busyWorld{active: busyOtherAcct, copies: both, plans: busyPremium, clusters: map[string]string{busyOtherAcct: nothingPlays},
				players: map[string]string{busyKeyAcct: webPlaying}},
			key: busyKeyAcct, uri: publicList,
			wantCase: keyAcctBusyUseLoggedIn, wantSwitchTo: "", wantPlays: busyOtherAcct,
		},
		{
			name:  "key of a stored account that is free: it switches to it as before",
			world: busyWorld{active: busyOtherAcct, copies: both, plans: busyPremium, clusters: map[string]string{busyOtherAcct: nothingPlays}},
			key:   busyKeyAcct, uri: publicList,
			wantCase: keyAcctOwn, wantSwitchTo: busyKeyAcct, wantPlays: busyKeyAcct,
		},
		{
			name: "the logged-in account plays on its own phone too: the third account plays",
			world: busyWorld{active: busyOtherAcct, copies: []string{busyKeyAcct, busyOtherAcct, busyThirdAcct}, plans: busyPremium,
				clusters: map[string]string{busyOtherAcct: phonePlaying}, players: map[string]string{busyKeyAcct: webPlaying}},
			key: busyKeyAcct, uri: publicList,
			wantCase: keyAcctBusyUseStored, wantSwitchTo: busyThirdAcct, wantPlays: busyThirdAcct,
		},
		{
			name:  "an engine without a cluster yet: nothing known, as before",
			world: busyWorld{active: busyKeyAcct, copies: both, plans: busyPremium},
			key:   busyKeyAcct, uri: publicList,
			wantCase: keyAcctOwn, wantSwitchTo: busyKeyAcct, wantPlays: busyKeyAcct,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m, _, _ := newBusyWorld(t, tc.world)
			c := m.chooseKeyAccount(tc.key, tc.uri, tc.world.active)
			c = m.avoidBusyKeyAccount(context.Background(), c, tc.uri)
			if c.kase != tc.wantCase || c.switchTo != tc.wantSwitchTo || c.plays != tc.wantPlays {
				t.Fatalf("got case=%q switchTo=%q plays=%q, want %q %q %q", c.kase, c.switchTo, c.plays, tc.wantCase, tc.wantSwitchTo, tc.wantPlays)
			}
			_, _, noted := m.KeyAccountBusySince(time.Now().Add(-time.Minute))
			if want := tc.wantCase != keyAcctOwn; noted != want {
				t.Fatalf("KeyAccountBusySince=%v, want %v", noted, want)
			}
		})
	}
}

// Off means off: the key plays as before however busy its account is.
func TestBusyCheckCanBeSwitchedOff(t *testing.T) {
	m, _, _ := newBusyWorld(t, busyWorld{active: busyKeyAcct, copies: []string{busyKeyAcct, busyOtherAcct}, plans: busyPremium,
		clusters: map[string]string{busyKeyAcct: phonePlaying}})
	if !m.BusyCheckEnabled() {
		t.Fatal("the check must be on by default")
	}
	if err := m.SetBusyCheckEnabled(false); err != nil {
		t.Fatal(err)
	}
	if m.BusyCheckEnabled() {
		t.Fatal("switched off, still on")
	}
	if got := m.storedAccounts(); len(got) != 2 {
		t.Fatalf("the switch file must not read as a stored login: %v", got)
	}
	c := m.avoidBusyKeyAccount(context.Background(), m.chooseKeyAccount(busyKeyAcct, publicList, busyKeyAcct), publicList)
	if c.kase != keyAcctOwn {
		t.Fatalf("case %q with the check off", c.kase)
	}
	if err := m.SetBusyCheckEnabled(true); err != nil || !m.BusyCheckEnabled() {
		t.Fatalf("switching back on: %v", err)
	}
}

// The whole key press: the key's account plays on a phone, so the engine ends
// up on the other account and the key's list plays there, and the apps learn
// both names.
func TestBusyKeyPressPlaysWithTheOtherAccount(t *testing.T) {
	m, e, _ := newBusyWorld(t, busyWorld{active: busyKeyAcct, copies: []string{busyKeyAcct, busyOtherAcct}, plans: busyPremium,
		clusters: map[string]string{busyKeyAcct: phonePlaying, busyOtherAcct: nothingPlays}})
	m.rememberAccountName(busyKeyAcct, "Alex")
	m.rememberAccountName(busyOtherAcct, "Sam")
	pressAt := time.Now()
	if err := m.PlayAccount(context.Background(), publicList, busyKeyAcct, PlayOptions{}); err != nil {
		t.Fatalf("PlayAccount: %v", err)
	}
	if got := e.user(); got != busyOtherAcct {
		t.Fatalf("engine logged in as %q, want the other account", got)
	}
	plays, mints := e.snapshot()
	if len(plays) == 0 || plays[0]["uri"] != publicList {
		t.Fatalf("plays %v, want the key's list", plays)
	}
	if len(mints) != 1 || mints[0] != busyOtherAcct {
		t.Fatalf("minted %v, want one token for the other account only (the key's account was read from the cluster)", mints)
	}
	busy, as, ok := m.KeyAccountBusySince(pressAt)
	if !ok || busy != "Alex" || as != "Sam" {
		t.Fatalf("KeyAccountBusySince = %q %q %v", busy, as, ok)
	}
}

// The reverse direction: the owner started playing on the phone while the
// speaker played the key. The speaker goes on with the other account, on the
// same song from about where the room was, and tells the apps.
func TestTakeoverContinuesWithAnotherAccount(t *testing.T) {
	m, e, _ := newBusyWorld(t, busyWorld{active: busyKeyAcct, copies: []string{busyKeyAcct, busyOtherAcct}, plans: busyPremium,
		clusters: map[string]string{busyKeyAcct: phonePlaying, busyOtherAcct: nothingPlays}})
	var got []string
	m.SetOnAccountContinued(func(uri, busyName, playsName string) { got = append(got, uri) })
	snap := takeoverSnapshot{account: busyKeyAcct, uri: publicList, opts: PlayOptions{Shuffle: true},
		track: "spotify:track:mid", fromRecall: true, playing: true}
	ans := m.accountBusyElsewhere(context.Background(), busyKeyAcct, busyKeyAcct, true)
	if !m.continueWithOtherAccount(context.Background(), snap, ans, 95000) {
		t.Fatal("did not go on")
	}
	if u := e.user(); u != busyOtherAcct {
		t.Fatalf("engine on %q, want the other account", u)
	}
	plays, _ := e.snapshot()
	if len(plays) != 1 {
		t.Fatalf("plays %v", plays)
	}
	p := plays[0]
	if p["uri"] != publicList || p["skip_to_uri"] != "spotify:track:mid" || p["position"] != float64(95000) {
		t.Fatalf("play %v, want the same list on the same song at 95 s", p)
	}
	if len(got) != 1 || got[0] != publicList {
		t.Fatalf("apps told %v", got)
	}
}

// expectContinuation hooks the last step of a reverse continuation, which runs
// in the background after a transfer line, and returns the wait for it. The
// engine hears the play well before that step, and a test that ended there left
// the continuation running: it read the timings the next test was shortening.
func expectContinuation(t *testing.T, m *Manager) (wait func()) {
	t.Helper()
	through := make(chan struct{})
	m.mu.Lock()
	m.busy.onContinued = func(string, string, string) { close(through) }
	m.mu.Unlock()
	return func() {
		t.Helper()
		select {
		case <-through:
		case <-time.After(10 * time.Second):
			t.Fatal("the continuation never finished")
		}
	}
}

// The engine's transfer line starts the reverse path by itself when the
// speaker was playing a key STR started.
func TestTransferLineStartsTheContinuation(t *testing.T) {
	m, e, _ := newBusyWorld(t, busyWorld{active: busyKeyAcct, copies: []string{busyKeyAcct, busyOtherAcct}, plans: busyPremium,
		clusters: map[string]string{busyKeyAcct: phonePlaying, busyOtherAcct: nothingPlays}})
	m.mu.Lock()
	m.busy.lastPlayURI = publicList
	m.lastContext = "spotify:station:" + strings.TrimPrefix(publicList, "spotify:")
	m.curTrackURI = "spotify:track:mid"
	m.sink = io.Discard
	m.sinkLastPageAt = time.Now()
	m.mu.Unlock()
	waitContinued := expectContinuation(t, m)
	m.noteLibrespotLine(`level=info msg="playback was transferred to Alex's Phone"`)
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if plays, _ := e.snapshot(); len(plays) > 0 {
			if plays[0]["skip_to_uri"] != "spotify:track:mid" || e.user() != busyOtherAcct {
				t.Fatalf("play %v as %q", plays[0], e.user())
			}
			waitContinued()
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the speaker did not go on with the other account")
}

// The reverse direction with nothing that qualifies, or a move to another
// speaker: the speaker stays stopped, no switch, no play, no reclaim.
func TestTakeoverWithoutAQualifyingAccountStops(t *testing.T) {
	cases := []struct {
		name  string
		world busyWorld
		uri   string
	}{
		{"no other account", busyWorld{active: busyKeyAcct, copies: []string{busyKeyAcct}, plans: busyPremium,
			clusters: map[string]string{busyKeyAcct: phonePlaying}}, publicList},
		{"the other account is playing too", busyWorld{active: busyKeyAcct, copies: []string{busyKeyAcct, busyOtherAcct}, plans: busyPremium,
			clusters: map[string]string{busyKeyAcct: phonePlaying}, players: map[string]string{busyOtherAcct: webPlaying}}, publicList},
		{"Liked Songs", busyWorld{active: busyKeyAcct, copies: []string{busyKeyAcct, busyOtherAcct}, plans: busyPremium,
			clusters: map[string]string{busyKeyAcct: phonePlaying}}, likedList},
		{"moved to another speaker", busyWorld{active: busyKeyAcct, copies: []string{busyKeyAcct, busyOtherAcct}, plans: busyPremium,
			clusters: map[string]string{busyKeyAcct: speakerTookIt}}, publicList},
		{"nothing plays elsewhere", busyWorld{active: busyKeyAcct, copies: []string{busyKeyAcct, busyOtherAcct}, plans: busyPremium,
			clusters: map[string]string{busyKeyAcct: nothingPlays}}, publicList},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m, e, _ := newBusyWorld(t, tc.world)
			snap := takeoverSnapshot{account: busyKeyAcct, uri: tc.uri, track: "spotify:track:mid", fromRecall: true, playing: true}
			ans := m.accountBusyElsewhere(context.Background(), busyKeyAcct, busyKeyAcct, true)
			if m.continueWithOtherAccount(context.Background(), snap, ans, 1000) {
				t.Fatal("went on")
			}
			if plays, _ := e.snapshot(); len(plays) != 0 || e.user() != busyKeyAcct {
				t.Fatalf("plays %v as %q, want nothing", plays, e.user())
			}
		})
	}
}

// A context the listener picked in the Spotify app, not a key STR started, is
// never continued: the owner moving their own session is theirs to move.
func TestTransferOfAnAppSessionIsLeftAlone(t *testing.T) {
	m, e, _ := newBusyWorld(t, busyWorld{active: busyKeyAcct, copies: []string{busyKeyAcct, busyOtherAcct}, plans: busyPremium,
		clusters: map[string]string{busyKeyAcct: phonePlaying, busyOtherAcct: nothingPlays}})
	m.mu.Lock()
	m.busy.lastPlayURI = publicList
	m.lastContext = "spotify:album:0somethingtheapppicked1"
	m.sink = io.Discard
	m.sinkLastPageAt = time.Now()
	m.mu.Unlock()
	m.noteLibrespotLine(`level=info msg="playback was transferred to Alex's Phone"`)
	time.Sleep(takeoverSettle + 500*time.Millisecond)
	// The decision's goroutine is past the timings the cleanup puts back once it
	// has claimed the transfer.
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		m.mu.Lock()
		claimed := !m.busy.claimedTransfer.IsZero()
		m.mu.Unlock()
		if claimed {
			break
		}
		if time.Now().After(end) {
			t.Fatal("nobody decided about the transfer")
		}
	}
	if plays, _ := e.snapshot(); len(plays) != 0 {
		t.Fatalf("plays %v", plays)
	}
}

// recallReclaim must never take the session back from a device that plays the
// account: that is its owner listening. Here the recall loses its session to a
// phone that plays, and no other account qualifies: one play, no repeat.
func TestRecallReclaimLeavesAPlayingPhoneAlone(t *testing.T) {
	fastReclaim(t)
	e := &transferEngine{track: "Old"}
	cluster := phonePlaying
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/connect/devices" {
			_, _ = w.Write([]byte(cluster))
			return
		}
		e.handler(w, r)
	}))
	defer ts.Close()
	m := newTestManagerAt(t, ts.URL)
	var logBuf syncBuf
	m.logger = slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	m.noteEngineAccount("u")
	e.m = m
	if err := m.Play(context.Background(), "spotify:playlist:abc", PlayOptions{}); err != nil {
		t.Fatalf("Play: %v", err)
	}
	time.Sleep(recallConfirmWindow + time.Second)
	if plays, _ := e.snapshot(); plays != 1 {
		t.Log(logBuf.String())
		t.Fatalf("plays=%d, want the original only: the phone that plays keeps the session", plays)
	}
	if !strings.Contains(logBuf.String(), "not taking it back") {
		t.Log(logBuf.String())
		t.Fatal("the decision was not logged")
	}
}

// A cluster whose active device is not among its devices is the session going
// astray ("transferred to <unknown>"), not somebody listening: not busy, so a
// starting recall still takes it back.
func TestClusterWithAnUnlistedActiveDeviceIsNotBusy(t *testing.T) {
	m, _, _ := newBusyWorld(t, busyWorld{active: busyKeyAcct, copies: []string{busyKeyAcct}, plans: busyPremium,
		clusters: map[string]string{busyKeyAcct: strings.Replace(phonePlaying, `"active_device_id":"phone"`, `"active_device_id":"gone"`, 1)}})
	if a := m.accountBusyElsewhere(context.Background(), busyKeyAcct, busyKeyAcct, false); a.verdict != busyNo {
		t.Fatalf("verdict %v, want free", a.verdict)
	}
}

// The reclaim rule on its own: a device that plays is left alone, a session
// that went astray is taken back, and when nobody can be asked a device the
// engine named is a person's.
func TestReclaimIsSafe(t *testing.T) {
	for _, tc := range []struct {
		v     busyVerdict
		named bool
		want  bool
	}{
		{busyYes, false, false},
		{busyYes, true, false},
		{busyNo, true, true},
		{busyNo, false, true},
		{busyUnknown, false, true},
		{busyUnknown, true, false},
	} {
		if got := reclaimIsSafe(busyAnswer{verdict: tc.v}, tc.named); got != tc.want {
			t.Errorf("reclaimIsSafe(%v, named=%v) = %v, want %v", tc.v, tc.named, got, tc.want)
		}
	}
}

func TestTransferTargetNamed(t *testing.T) {
	for line, want := range map[string]bool{
		`level=info msg="playback was transferred to <unknown>"`:                                   false,
		`level=info msg="playback was transferred to Kim's iPhone"`:                                true,
		`level=INFO msg=go-librespot line="level=info msg=\"playback was transferred to Laptop\""`: true,
		`something else`: false,
	} {
		if got := transferTargetNamed(line); got != want {
			t.Errorf("%s: %v, want %v", line, got, want)
		}
	}
}

// The debug section carries the switch and the last decision, masked.
func TestBusySnapshotIsMasked(t *testing.T) {
	m, _, _ := newBusyWorld(t, busyWorld{active: busyKeyAcct, copies: []string{busyKeyAcct, busyOtherAcct}, plans: busyPremium,
		clusters: map[string]string{busyKeyAcct: phonePlaying}})
	m.avoidBusyKeyAccount(context.Background(), m.chooseKeyAccount(busyKeyAcct, publicList, busyKeyAcct), publicList)
	snap := m.keyAccountSnapshot()
	raw, _ := json.Marshal(snap)
	if strings.Contains(string(raw), busyKeyAcct) || strings.Contains(string(raw), busyOtherAcct) {
		t.Fatalf("raw account in the debug section: %s", raw)
	}
	if snap["busyCheckEnabled"] != true || snap["busyCheckDecision"] != keyAcctBusyUseStored {
		t.Fatalf("snapshot %v", snap)
	}
	_ = os.Remove(filepath.Join(m.credStore, busyCheckOffFile))
}
