package main

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// multiLoginBox is a speaker whose agent keeps every login: ?accounts=1 and
// ?all=1 list them, POST ?store=1 keeps a copy without changing the active
// one. old makes it an agent before stored copies, which ignores the queries.
type multiLoginBox struct {
	mu       sync.Mutex
	old      bool
	active   string
	logins   map[string]string // id -> data (base64 as JSON carries it)
	names    map[string]string
	plans    map[string]string // the plan the speaker knows, id -> plan
	rejected string
	plain    []string // ids a plain POST made active
}

func (f *multiLoginBox) server() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/spotify/credential" {
			http.NotFound(w, r)
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		q := r.URL.Query()
		newRoute := !f.old
		switch {
		case r.Method == http.MethodGet && newRoute && (q.Get("all") == "1" || q.Get("accounts") == "1"):
			list := []map[string]any{}
			ids := []string{}
			if f.active != "" {
				ids = append(ids, f.active)
			}
			for id := range f.logins {
				if id != f.active {
					ids = append(ids, id)
				}
			}
			for _, id := range ids {
				e := map[string]any{"username": id, "active": id == f.active, "name": f.names[id]}
				if p := f.plans[id]; p != "" {
					e["plan"] = p
				}
				if q.Get("all") == "1" {
					e["data"] = f.logins[id]
				}
				list = append(list, e)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"all": true, "accounts": list})
		case r.Method == http.MethodGet:
			if f.active == "" {
				http.Error(w, "no credential", http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", "application/octet-stream")
			_ = json.NewEncoder(w).Encode(map[string]any{"username": f.active, "data": f.logins[f.active]})
		case r.Method == http.MethodPost && newRoute && q.Get("store") == "1":
			var c struct {
				Username string `json:"username"`
				Data     string `json:"data"`
				Name     string `json:"name"`
				Plan     string `json:"plan"`
			}
			b, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(b, &c)
			if c.Username == f.rejected {
				w.WriteHeader(http.StatusConflict)
				_, _ = w.Write([]byte(`{"code":"rejected"}`))
				return
			}
			f.logins[c.Username] = c.Data
			if c.Name != "" {
				f.names[c.Username] = c.Name
			}
			if c.Plan != "" {
				f.plans[c.Username] = c.Plan
			}
			active := false
			if f.active == "" {
				f.active, active = c.Username, true
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "active": active})
		case r.Method == http.MethodPost:
			var c struct {
				Username string `json:"username"`
				Data     string `json:"data"`
			}
			b, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(b, &c)
			f.logins[c.Username] = c.Data
			f.active = c.Username
			f.plain = append(f.plain, c.Username)
			_, _ = w.Write([]byte(`{"ok":true}`))
		}
	}))
}

func newMultiBox(active string, logins map[string]string) *multiLoginBox {
	return &multiLoginBox{active: active, logins: logins, names: map[string]string{}, plans: map[string]string{}}
}

func multiApp(t *testing.T, boxes ...*multiLoginBox) (*App, []SpotifySyncTarget) {
	t.Helper()
	targets := make([]SpotifySyncTarget, len(boxes))
	for i, b := range boxes {
		srv := b.server()
		t.Cleanup(srv.Close)
		// Two speakers at most: they share a machine and the app tells
		// speakers apart by host, as on a LAN (loginPair).
		targets[i] = SpotifySyncTarget{Host: []string{"127.0.0.1", "localhost"}[i], Port: listenPort(t, srv), Name: []string{"Living Room", "Kitchen"}[i]}
	}
	a := newTestApp()
	a.logger = slog.New(slog.DiscardHandler)
	return a, targets
}

// Two accounts on two speakers end up on both, and what each speaker plays
// with stays as it was.
func TestSyncAllSpotifyLoginsCarriesEveryAccount(t *testing.T) {
	lr := newMultiBox("anna", map[string]string{"anna": "QUFB"})
	kit := newMultiBox("ben", map[string]string{"ben": "QkJC"})
	kit.names["ben"] = "Ben"
	kit.plans["ben"] = "premium" // anna's speaker is an agent that sends no plan
	a, targets := multiApp(t, lr, kit)
	res, err := a.SyncAllSpotifyLogins("", targets)
	if err != nil {
		t.Fatal(err)
	}
	if lr.active != "anna" || kit.active != "ben" {
		t.Fatalf("the active logins changed: %q %q", lr.active, kit.active)
	}
	for name, b := range map[string]*multiLoginBox{"Living Room": lr, "Kitchen": kit} {
		if b.logins["anna"] != "QUFB" || b.logins["ben"] != "QkJC" {
			t.Errorf("%s holds %v, want both accounts", name, b.logins)
		}
		if len(b.plain) != 0 {
			t.Errorf("%s got a plain copy, which would switch what it plays with", name)
		}
	}
	if lr.names["ben"] != "Ben" {
		t.Error("the account's name did not travel with its login")
	}
	if lr.plans["ben"] != "premium" || kit.plans["anna"] != "" {
		t.Errorf("plans after the copy: %v %v, want ben's to travel and none made up for anna", lr.plans, kit.plans)
	}
	if res["accounts"] != 2 || res["copies"] != 2 {
		t.Fatalf("res = %v", res)
	}
}

// A speaker without any login plays with the first one it receives and keeps
// the others.
func TestSyncAllSpotifyLoginsFillsAnEmptySpeaker(t *testing.T) {
	lr := newMultiBox("anna", map[string]string{"anna": "QUFB", "ben": "QkJC"})
	hall := newMultiBox("", map[string]string{})
	a, targets := multiApp(t, lr, hall)
	res, err := a.SyncAllSpotifyLogins("", targets)
	if err != nil {
		t.Fatal(err)
	}
	if hall.active != "anna" || hall.logins["ben"] != "QkJC" {
		t.Fatalf("hall active %q holds %v", hall.active, hall.logins)
	}
	tg := res["targets"].([]SpotifyLoginCopyTarget)
	if len(tg) != 2 || len(tg[1].Results) != 2 || tg[1].Results[0].Result != "active" || tg[1].Results[1].Result != "copied" {
		t.Fatalf("targets = %+v", tg)
	}
	if len(tg[0].Results) != 0 {
		t.Fatalf("the source was given its own logins: %+v", tg[0])
	}
}

// A login Spotify already rejected on one speaker is reported as refused
// there, and the rest still arrives.
func TestSyncAllSpotifyLoginsReportsARefusal(t *testing.T) {
	lr := newMultiBox("anna", map[string]string{"anna": "QUFB", "ben": "QkJC"})
	kit := newMultiBox("carl", map[string]string{"carl": "Q0ND"})
	kit.rejected = "ben"
	a, targets := multiApp(t, lr, kit)
	res, err := a.SyncAllSpotifyLogins("", targets)
	if err != nil {
		t.Fatal(err)
	}
	tg := res["targets"].([]SpotifyLoginCopyTarget)
	var got []string
	for _, r := range tg[1].Results {
		got = append(got, r.Account+":"+r.Result)
	}
	if strings.Join(got, ",") != "anna:copied,ben:refused" {
		t.Fatalf("kitchen results = %v", got)
	}
	if kit.logins["anna"] == "" || kit.logins["ben"] != "" {
		t.Fatalf("kitchen holds %v", kit.logins)
	}
}

// An older agent keeps only the login it plays with: it gets the chosen
// speaker's login the old way and is named as too old for the rest.
func TestSyncAllSpotifyLoginsFallsBackOnAnOlderAgent(t *testing.T) {
	lr := newMultiBox("anna", map[string]string{"anna": "QUFB", "ben": "QkJC"})
	old := newMultiBox("", map[string]string{})
	old.old = true
	a, targets := multiApp(t, lr, old)
	res, err := a.SyncAllSpotifyLogins(targets[0].Host, targets)
	if err != nil {
		t.Fatal(err)
	}
	if len(old.plain) != 1 || old.plain[0] != "anna" {
		t.Fatalf("the older speaker got %v, want the active login of the chosen speaker", old.plain)
	}
	tg := res["targets"].([]SpotifyLoginCopyTarget)
	if !tg[1].TooOld || len(tg[1].Results) != 1 {
		t.Fatalf("targets = %+v", tg)
	}
}

func TestSyncAllSpotifyLoginsWithoutAnyLogin(t *testing.T) {
	a, targets := multiApp(t, newMultiBox("", map[string]string{}), newMultiBox("", map[string]string{}))
	if _, err := a.SyncAllSpotifyLogins("", targets); err == nil || !strings.Contains(err.Error(), "no speaker is logged into Spotify") {
		t.Fatalf("err = %v", err)
	}
}

// The list names every login a speaker keeps on a new agent, and the one
// login an older agent plays with.
func TestSpotifyStoredLoginsListsEveryAccount(t *testing.T) {
	lr := newMultiBox("ben", map[string]string{"anna": "QUFB", "ben": "QkJC"})
	lr.names["anna"] = "Anna"
	old := newMultiBox("carl", map[string]string{"carl": "Q0ND"})
	old.old = true
	a, targets := multiApp(t, lr, old)
	got := a.SpotifyStoredLogins(targets)
	if !got[0].All || got[0].Account != "ben" || len(got[0].Accounts) != 2 || !got[0].Accounts[0].Active {
		t.Fatalf("new agent = %+v", got[0])
	}
	if got[0].Accounts[1].Account != "anna" || got[0].Accounts[1].Name != "Anna" {
		t.Fatalf("stored login = %+v", got[0].Accounts[1])
	}
	if got[1].All || got[1].Account != "carl" || got[1].Accounts != nil {
		t.Fatalf("older agent = %+v", got[1])
	}
}

// A copied key carries the login of the account it was saved with, stored
// beside the target's own: the target keeps playing with its login (Jens,
// 2026-12-20, the key share sent the source's active login instead).
func TestTransferSpotifyLoginsCarriesTheKeysOwnAccount(t *testing.T) {
	src := newMultiBox("anna", map[string]string{"anna": "QUFB", "ben": "QkJC"})
	dst := newMultiBox("carl", map[string]string{"carl": "Q0ND"})
	a, tg := multiApp(t, src, dst)
	a.transferSpotifyLogins(tg[0].Host, tg[0].Port, tg[1].Host, tg[1].Port, spotifyAccountsOf([]Preset{
		{Slot: 1, Type: "spotify", Account: "ben"},
		{Slot: 2, Type: "radio", Account: "anna"},
	}))
	if dst.active != "carl" || len(dst.plain) != 0 {
		t.Fatalf("the target's own login was replaced: active %q plain %v", dst.active, dst.plain)
	}
	if dst.logins["ben"] != "QkJC" || dst.logins["anna"] != "" {
		t.Fatalf("target holds %v, want carl and the key's account ben only", dst.logins)
	}
}

// A key saved without an account takes the source's active login, stored.
func TestTransferSpotifyLoginsWithoutAnAccountTakesTheActiveLogin(t *testing.T) {
	src := newMultiBox("anna", map[string]string{"anna": "QUFB", "ben": "QkJC"})
	dst := newMultiBox("carl", map[string]string{"carl": "Q0ND"})
	a, tg := multiApp(t, src, dst)
	a.transferSpotifyLogins(tg[0].Host, tg[0].Port, tg[1].Host, tg[1].Port, nil)
	if dst.active != "carl" || dst.logins["anna"] != "QUFB" || dst.logins["ben"] != "" {
		t.Fatalf("target active %q holds %v", dst.active, dst.logins)
	}
}

// An older target keeps today's transfer: the source's active login, plainly.
func TestTransferSpotifyLoginsFallsBackOnAnOlderTarget(t *testing.T) {
	src := newMultiBox("anna", map[string]string{"anna": "QUFB", "ben": "QkJC"})
	dst := newMultiBox("", map[string]string{})
	dst.old = true
	a, tg := multiApp(t, src, dst)
	a.transferSpotifyLogins(tg[0].Host, tg[0].Port, tg[1].Host, tg[1].Port, []string{"ben"})
	if len(dst.plain) != 1 || dst.plain[0] != "anna" {
		t.Fatalf("older target got %v, want today's copy of the source's active login", dst.plain)
	}
}
