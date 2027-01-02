package webui

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
	"github.com/JRpersonal/streborn/internal/groupkeys"
	"github.com/JRpersonal/streborn/internal/zones"
)

const (
	lockSelf   = "127.0.0.9"
	lockLeader = "DEV-MASTER"
)

func lockMember(id string) zones.Member {
	return zones.Member{DeviceID: "DEV-" + id, IP: map[string]string{"A": "192.0.2.21", "B": "192.0.2.22", "C": "192.0.2.23", "G": "192.0.2.24"}[id]}
}

// lockDoc is a record led by this speaker with the named members.
func lockDoc(permanent bool, members string) zones.Zone {
	z := zones.Zone{Master: lockLeader, MasterIP: "192.0.2.10", Mode: "native", Name: "Downstairs", Permanent: permanent}
	for _, id := range strings.Split(members, "") {
		z.Slaves = append(z.Slaves, lockMember(id))
	}
	return z
}

func lockLive(master, members string) boxapi.Zone {
	z := boxapi.Zone{Master: master, SenderIP: "192.0.2.10"}
	for _, id := range strings.Split(members, "") {
		if id != "" {
			m := lockMember(id)
			z.Members = append(z.Members, boxapi.ZoneMember{DeviceID: m.DeviceID, IP: m.IP})
		}
	}
	return z
}

// lockServer stores docs one after the other and answers live as the firmware.
func lockServer(t *testing.T, live *boxapi.Zone, docs ...zones.Zone) (*Server, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "zones.json")
	st, err := zones.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range docs {
		if err := st.Set(d); err != nil {
			t.Fatal(err)
		}
	}
	s := quietServer(lockSelf)
	s.zones = st
	s.boxNameFn = func() (string, string) { return "Living room", "SoundTouch 20" } // never asked for a pair
	s.fetchZoneFn = func(context.Context, string) (boxapi.Zone, error) {
		if live == nil {
			return boxapi.Zone{}, io.ErrUnexpectedEOF
		}
		return *live, nil
	}
	s.fetchDeviceIDFn = func(context.Context, string) string { return lockLeader }
	return s, path
}

func postLock(t *testing.T, s *Server, body string) map[string]any {
	t.Helper()
	w := httptest.NewRecorder()
	s.handleZonePermanent(w, httptest.NewRequest(http.MethodPost, "/api/box/zone/permanent", strings.NewReader(body)))
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// lockRecord describes a stored group, "ABC*" for a permanent one of A, B, C.
func lockRecord(z zones.Zone, ok bool) string {
	if !ok {
		return ""
	}
	out := ""
	for _, m := range z.Slaves {
		out += strings.TrimPrefix(m.DeviceID, "DEV-")
	}
	if z.Permanent {
		out += "*"
	}
	return out
}

func lockState(s *Server) string {
	a, b := lockRecord(s.zones.Get()), lockRecord(s.zones.Standing())
	if b != "" {
		return a + " over " + b
	}
	return a
}

func TestGroupLockAnswers(t *testing.T) {
	t.Parallel()
	zone := func(master, members string) *boxapi.Zone { z := lockLive(master, members); return &z }
	stereo := zones.Zone{Master: lockLeader, Stereo: true, Slaves: []zones.Member{lockMember("A")}}
	for _, tc := range []struct {
		name  string
		live  *boxapi.Zone
		docs  []zones.Zone
		want  bool
		code  string // "" is ok
		state string
	}{
		{"close", zone(lockLeader, "AB"), []zones.Zone{lockDoc(false, "AB")}, true, "", "AB*"},
		{"close keeps a member that is away", zone(lockLeader, "A"), []zones.Zone{lockDoc(false, "AB")}, true, "", "AB*"},
		{"close with a speaker the record does not know", zone(lockLeader, "AC"), []zones.Zone{lockDoc(false, "AB")}, true, "", "AC*"},
		{"close without any record", zone(lockLeader, "AB"), nil, true, "", "AB*"},
		{"close what is closed", zone(lockLeader, "A"), []zones.Zone{lockDoc(true, "AB")}, true, "", "AB*"},
		{"close another group over a fixed one", zone(lockLeader, "C"), []zones.Zone{lockDoc(true, "AB"), lockDoc(false, "C")}, true, "", "C*"},
		{"open", zone(lockLeader, "AB"), []zones.Zone{lockDoc(true, "AB")}, false, "", "AB"},
		{"open what is open", zone(lockLeader, "AB"), []zones.Zone{lockDoc(false, "AB")}, false, "", "AB"},
		{"open without any record", zone(lockLeader, "AB"), nil, false, "", ""},
		{"open with guests", zone(lockLeader, "ABG"), []zones.Zone{lockDoc(true, "AB"), lockDoc(false, "ABG")}, false, "", "ABG"},
		{"alone", zone("", ""), nil, true, "no-group", ""},
		{"saved group that does not play", zone("", ""), []zones.Zone{lockDoc(true, "AB")}, false, "no-group", "AB*"},
		{"main speaker without members", zone(lockLeader, ""), []zones.Zone{lockDoc(true, "AB")}, false, "no-group", "AB*"},
		{"follower", zone("DEV-A", "B"), []zones.Zone{lockDoc(true, "AB")}, false, "no-group", "AB*"},
		{"stereo pair", zone("", ""), []zones.Zone{stereo}, true, "stereo-pair", "A"},
		{"pair record under a live group", zone(lockLeader, "B"), []zones.Zone{stereo}, true, "stereo-pair", "A"},
		{"speaker silent", nil, []zones.Zone{lockDoc(false, "AB")}, true, "save-failed", "AB"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := lockServer(t, tc.live, tc.docs...)
			body := `{"permanent":false}`
			if tc.want {
				body = `{"permanent":true}`
			}
			got := postLock(t, s, body)
			if code, _ := got["code"].(string); code != tc.code || got["ok"] != (tc.code == "") {
				t.Fatalf("answer %v, want code %q", got, tc.code)
			}
			if tc.code == "" {
				if got["permanent"] != tc.want {
					t.Errorf("permanent = %v, want %v", got["permanent"], tc.want)
				}
				if m, ok := got["members"].([]any); !ok || len(m) != len(strings.Trim(tc.state, "*")) {
					t.Errorf("members = %v, want those of %q", got["members"], tc.state)
				}
			}
			if tc.code == "save-failed" && got["error"] == "" {
				t.Error("save-failed without a reason")
			}
			if st := lockState(s); st != tc.state {
				t.Errorf("stored %q, want %q", st, tc.state)
			}
		})
	}
}

func TestGroupLockKeepsNameAndMode(t *testing.T) {
	t.Parallel()
	live := lockLive(lockLeader, "C")
	s, _ := lockServer(t, &live, lockDoc(false, "AB"))
	postLock(t, s, `{"permanent":true}`)
	z, _ := s.zones.Get()
	if z.Name != "Downstairs" || z.Mode != "native" || z.MasterIP == "" {
		t.Fatalf("record from the live group lost what it had: %+v", z)
	}
}

func TestGroupLockBadRequests(t *testing.T) {
	t.Parallel()
	live := lockLive(lockLeader, "AB")
	s, _ := lockServer(t, &live)
	for _, tc := range []struct {
		method, body string
		want         int
	}{
		{http.MethodGet, "", http.StatusMethodNotAllowed},
		{http.MethodPost, "{", http.StatusBadRequest},
		{http.MethodPost, "{}", http.StatusBadRequest},
		{http.MethodPost, `{"permanent":true,"x":"` + strings.Repeat("a", 8*1024) + `"}`, http.StatusBadRequest},
	} {
		w := httptest.NewRecorder()
		s.handleZonePermanent(w, httptest.NewRequest(tc.method, "/api/box/zone/permanent", strings.NewReader(tc.body)))
		if w.Code != tc.want {
			t.Errorf("%s %.20s: %d, want %d", tc.method, tc.body, w.Code, tc.want)
		}
	}
	if code, ran := guardProbe(t, http.MethodPost, "192.0.2.10:8888", "/api/box/zone/permanent",
		map[string]string{"Origin": "http://other.example", "Sec-Fetch-Site": "cross-site"}); code != http.StatusForbidden || ran {
		t.Errorf("another website's POST: %d, ran %v", code, ran)
	}
}

// Nothing is written when the lock already is as asked: the file is removed
// behind the store's back, and a write would bring it back.
func TestGroupLockUnchangedWritesNothing(t *testing.T) {
	t.Parallel()
	live := lockLive(lockLeader, "AB")
	for _, permanent := range []bool{true, false} {
		s, path := lockServer(t, &live, lockDoc(permanent, "AB"))
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(map[string]bool{"permanent": permanent})
		if got := postLock(t, s, string(b)); got["ok"] != true {
			t.Fatalf("answer %v", got)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("permanent=%v: an unchanged lock was written", permanent)
		}
	}
}

// A lock that could not be saved is not shown as set.
func TestGroupLockSaveFailureChangesNothing(t *testing.T) {
	t.Parallel()
	live := lockLive(lockLeader, "AB")
	s, _ := lockServer(t, &live)
	s.zones = zones.New() // no path: every write fails
	if got := postLock(t, s, `{"permanent":true}`); got["code"] != "save-failed" || got["error"] == nil {
		t.Fatalf("answer %v", got)
	}
	if lockState(s) != "" {
		t.Errorf("stored %q after a failed write", lockState(s))
	}
}

func TestGroupLockUndo(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		live      string
		docs      []zones.Zone
		tap       bool
		undo      bool // the request carries undo
		changed   func(*Server, *boxapi.Zone)
		want      string
		permanent bool // the lock afterwards
	}{
		{name: "a member that is away", live: "A", docs: []zones.Zone{lockDoc(true, "AB")}, undo: true, want: "AB*", permanent: true},
		{name: "a member that is away, plain", live: "A", docs: []zones.Zone{lockDoc(true, "AB")}, want: "AB*", permanent: true},
		{name: "away, with a speaker the record never had", live: "AC", docs: []zones.Zone{lockDoc(true, "AB")}, undo: true, want: "AB*", permanent: true},
		{name: "guests stay guests", live: "ABG", docs: []zones.Zone{lockDoc(true, "AB"), lockDoc(false, "ABG")}, undo: true, want: "ABG over AB*", permanent: true},
		{name: "opened and closed takes the guest in", live: "ABG", docs: []zones.Zone{lockDoc(true, "AB"), lockDoc(false, "ABG")}, want: "ABG*", permanent: true},
		{name: "the fixed group another one replaced", live: "C", docs: []zones.Zone{lockDoc(true, "AB"), lockDoc(false, "C")}, tap: true, undo: true, want: "C over AB*"},
		{name: "a page that still drew the lock closed", live: "A", docs: []zones.Zone{lockDoc(true, "AB"), lockDoc(false, "A")}, undo: true, want: "A over AB*"},
		{name: "the stored group changed since", live: "C", docs: []zones.Zone{lockDoc(true, "AB"), lockDoc(false, "C")}, tap: true, undo: true,
			changed: func(s *Server, _ *boxapi.Zone) { _ = s.zones.Set(lockDoc(true, "CG")) }, want: "CG"},
		{name: "the playing group changed since", live: "ABG", docs: []zones.Zone{lockDoc(true, "AB"), lockDoc(false, "ABG")}, undo: true,
			changed: func(_ *Server, z *boxapi.Zone) { *z = lockLive(lockLeader, "AG") }, want: "ABG*", permanent: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			live := lockLive(lockLeader, tc.live)
			s, path := lockServer(t, &live, tc.docs...)
			body := func(permanent, undo bool) string {
				b, _ := json.Marshal(map[string]bool{"permanent": permanent, "undo": undo})
				return string(b)
			}
			if got := postLock(t, s, body(tc.tap, false)); got["ok"] != true || got["permanent"] != tc.tap {
				t.Fatalf("tap: %v", got)
			}
			if tc.changed != nil {
				tc.changed(s, &live)
			}
			got := postLock(t, s, body(!tc.tap, tc.undo))
			if got["ok"] != true || got["permanent"] != tc.permanent {
				t.Errorf("undo answered %v", got)
			}
			if st := lockState(s); st != tc.want {
				t.Errorf("stored %q, want %q", st, tc.want)
			}
			// What is on NAND is what the store says.
			re, err := zones.Load(path)
			if err != nil {
				t.Fatal(err)
			}
			s.zones = re
			if st := lockState(s); st != tc.want {
				t.Errorf("on NAND %q, want %q", st, tc.want)
			}
		})
	}
}

// Two devices: the other one turned the lock after this one's tap. An Undo that
// asks for what already is changes nothing, and never turns it the other way.
func TestGroupLockUndoAfterAnotherDevice(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, live string
		docs       []zones.Zone
		posts      []string
		want       string
		closed     bool
	}{
		{"the other one opened it", "AB", []zones.Zone{lockDoc(false, "AB")},
			[]string{`{"permanent":true}`, `{"permanent":false}`, `{"permanent":false,"undo":true}`}, "AB", false},
		{"the other one closed it", "AB", []zones.Zone{lockDoc(true, "AB")},
			[]string{`{"permanent":false}`, `{"permanent":true}`, `{"permanent":true,"undo":true}`}, "AB*", true},
		{"both undo, guests stay guests", "ABG", []zones.Zone{lockDoc(true, "AB"), lockDoc(false, "ABG")},
			[]string{`{"permanent":false}`, `{"permanent":true,"undo":true}`, `{"permanent":true,"undo":true}`}, "ABG over AB*", true},
		{"both undo, the group set aside stays", "C", []zones.Zone{lockDoc(true, "AB"), lockDoc(false, "C")},
			[]string{`{"permanent":true}`, `{"permanent":false,"undo":true}`, `{"permanent":false,"undo":true}`}, "C over AB*", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			live := lockLive(lockLeader, tc.live)
			s, _ := lockServer(t, &live, tc.docs...)
			var got map[string]any
			for _, p := range tc.posts {
				got = postLock(t, s, p)
			}
			if got["ok"] != true || got["permanent"] != tc.closed || lockState(s) != tc.want {
				t.Errorf("answer %v, stored %q, want %q", got, lockState(s), tc.want)
			}
		})
	}
}

// A form that runs finishes first; the lock then acts on what it left.
func TestGroupLockWaitsForARunningForm(t *testing.T) {
	t.Parallel()
	live := lockLive(lockLeader, "A")
	s, _ := lockServer(t, &live, lockDoc(false, "A"))
	s.zoneFormSerial.Lock()
	done := make(chan zonePermanentAnswer, 1)
	go func() { done <- s.setGroupPermanent(context.Background(), "", true, false) }()
	select {
	case a := <-done:
		t.Fatalf("answered %+v while a form held the group", a)
	case <-time.After(50 * time.Millisecond):
	}
	_ = s.zones.Set(lockDoc(false, "ABC"))
	live = lockLive(lockLeader, "ABC")
	s.zoneFormSerial.Unlock()
	if a := <-done; !a.OK || len(a.Members) != 3 {
		t.Fatalf("answer %+v, want the three members the form left", a)
	}

	gone, cancel := context.WithCancel(context.Background())
	cancel()
	if a := s.setGroupPermanent(gone, "", false, false); a.OK || lockState(s) != "ABC*" {
		t.Errorf("a caller that gave up still changed the lock: %+v, %q", a, lockState(s))
	}
}

func TestGroupLockOnTheVolumeRead(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		docs []zones.Zone
		want string
	}{
		{"for now", []zones.Zone{lockDoc(false, "AB")}, "toggle"},
		{"fixed", []zones.Zone{lockDoc(true, "AB")}, "toggle permanent"},
		{"fixed with a guest", []zones.Zone{lockDoc(true, "AB"), lockDoc(false, "ABG")}, "toggle guests"},
		{"one taken out for now", []zones.Zone{lockDoc(true, "AB"), lockDoc(false, "A")}, "toggle"},
	} {
		z := lockLive(lockLeader, "AB")
		s, _ := lockServer(t, &z, tc.docs...)
		ctx, cancel := context.WithCancel(context.Background())
		cancel() // the members' levels are not the point
		w := httptest.NewRecorder()
		s.fetchZoneFn = func(context.Context, string) (boxapi.Zone, error) { return z, nil }
		s.zoneVolumeGet(w, httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx))
		var d struct {
			PermanentToggle, Permanent, PermanentWithGuests bool
		}
		if err := json.Unmarshal(w.Body.Bytes(), &d); err != nil {
			t.Fatal(err)
		}
		got := ""
		for _, x := range []struct {
			on   bool
			name string
		}{{d.PermanentToggle, " toggle"}, {d.Permanent, " permanent"}, {d.PermanentWithGuests, " guests"}} {
			if x.on {
				got += x.name
			}
		}
		if strings.TrimSpace(got) != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, strings.TrimSpace(got), tc.want)
		}
	}
}

// The saved groups on the keys follow the lock, so the next press does not take
// it back (#2777).
func TestGroupLockMovesTheAutomaticStart(t *testing.T) {
	t.Parallel()
	live := lockLive(lockLeader, "AB")
	s, _ := lockServer(t, &live, lockDoc(true, "AB"))
	gk, err := groupkeys.Load(filepath.Join(t.TempDir(), "group-keys.json"), s.logger)
	if err != nil {
		t.Fatal(err)
	}
	s.groupKeys = gk
	tpl := func(name, master string, permanent bool) groupkeys.Template {
		return groupkeys.Template{Name: name, Master: groupkeys.Member{DeviceID: master}, Members: []groupkeys.Member{{DeviceID: "DEV-A", IP: "192.0.2.21"}}, Permanent: permanent}
	}
	if err := gk.Set(groupkeys.Document{Templates: []groupkeys.Template{
		tpl("Downstairs", lockLeader, true), tpl("Dinner", lockLeader, false), tpl("Other house", "DEV-X", true)}}); err != nil {
		t.Fatal(err)
	}
	auto := func() string {
		out := ""
		for _, x := range gk.Get().Templates {
			if x.Permanent {
				out += x.Name + ";"
			}
		}
		return out
	}
	postLock(t, s, `{"permanent":false}`)
	if got := auto(); got != "Other house;" {
		t.Errorf("after opening, these start by themselves: %q", got)
	}
	postLock(t, s, `{"permanent":true}`)
	if got := auto(); got != "Downstairs;Other house;" {
		t.Errorf("after closing, these start by themselves: %q", got)
	}

	// Undo brings back what started by itself, not what the lock would pick:
	// here the fixed group has no saved group of its name.
	z := lockDoc(true, "AB")
	z.Name = ""
	_ = s.zones.Set(z)
	doc := gk.Get()
	doc.Templates[0].Permanent, doc.Templates[1].Permanent = false, true
	_ = gk.Set(doc)
	postLock(t, s, `{"permanent":false}`)
	if got := auto(); got != "Other house;" {
		t.Errorf("after opening, these start by themselves: %q", got)
	}
	postLock(t, s, `{"permanent":true,"undo":true}`)
	if got := auto(); got != "Dinner;Other house;" {
		t.Errorf("after the undo, these start by themselves: %q", got)
	}
}

// A guest added while a fixed member is away leaves the group the fixed one;
// a member taken out does not. steps are forms: who played before, who is asked
// for.
func TestGroupLockGuestWhileAMemberIsAway(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		steps  [][2]string
		closed bool
		opened string // the record once the lock was opened, or closed if it was open
	}{
		{"away, then a guest", [][2]string{{"A", "AG"}}, true, "AGB"},
		{"away, two guests", [][2]string{{"A", "AG"}, {"AG", "AGC"}}, true, "AGCB"},
		{"away, guest leaves", [][2]string{{"A", "AG"}, {"AG", "A"}}, true, "AB"},
		{"away, then back", [][2]string{{"A", "AG"}, {"AG", "AGB"}}, true, "AGB"},
		{"taken out, then a guest", [][2]string{{"AB", "A"}, {"A", "AG"}}, false, "AG*"},
		{"taken out after it came back", [][2]string{{"A", "AG"}, {"AG", "AGB"}, {"AGB", "AG"}, {"AG", "AGC"}}, false, "AGC*"},
		{"another group", [][2]string{{"C", "CG"}}, false, "CG*"},
		{"nothing played", [][2]string{{"", "AG"}}, false, "AG*"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var live boxapi.Zone
			s, _ := lockServer(t, &live, lockDoc(true, "AB"))
			for _, st := range tc.steps {
				run := &zoneFormRun{mode: "native", master: boxapi.ZoneMember{DeviceID: lockLeader, IP: "192.0.2.10"},
					prevLive: lockLive(lockLeader, st[0]), slaves: lockLive(lockLeader, st[1]).Members}
				s.zoneFormPersist(run)
				live = lockLive(lockLeader, st[1])
			}
			if got := s.zones.PermanentWithGuests(); got != tc.closed {
				t.Fatalf("lock closed %v, want %v", got, tc.closed)
			}
			b, _ := json.Marshal(map[string]bool{"permanent": !tc.closed})
			postLock(t, s, string(b))
			if st := lockState(s); st != tc.opened {
				t.Errorf("stored %q, want %q", st, tc.opened)
			}
			if tc.closed {
				postLock(t, s, `{"permanent":true}`)
				if st := lockState(s); st != tc.opened+"*" {
					t.Errorf("closed again: stored %q, want %q", st, tc.opened+"*")
				}
			}
		})
	}
}

// The lock is opened while the permanent group is being formed: the round ends
// without touching the firmware.
func TestGroupLockOpenedWhileTheGroupForms(t *testing.T) {
	t.Parallel()
	z := lockDoc(true, "AB")
	for _, tc := range []struct {
		name string
		live string
		run  func(*Server)
	}{
		{"on play", "", func(s *Server) { s.formDefaultGroupOnPlay(z) }},
		{"taking a member back", "A", func(s *Server) { s.rejoinMissingMembers(context.Background(), z) }},
		{"after a member restarted", "", func(s *Server) {
			s.zoneDissolvedAt = time.Now()
			s.reformAfterMemberReboot(context.Background(), z)
		}},
		{"once more after it fell apart", "", func(s *Server) {
			_, _ = s.zones.MakeTemporary()
			s.holdDefaultGroupOnce(boxapi.ZoneMember{DeviceID: lockLeader}, lockLive(lockLeader, "AB").Members)
		}},
	} {
		for _, open := range []bool{true, false} {
			if !open && tc.name == "once more after it fell apart" {
				continue // the hold tests have it
			}
			s := newRejoinServer()
			st, err := zones.Load(filepath.Join(t.TempDir(), "zones.json"))
			if err != nil {
				t.Fatal(err)
			}
			s.zones = st
			_ = st.Set(z)
			sets := 0
			s.rejoinReadNowPlayingFn = func(_ context.Context, ip string) nowPlayingSnapshot {
				if ip == s.boxHost {
					return nowPlayingSnapshot{Source: "UPNP", PlayStatus: "PLAY_STATE"}
				}
				if open {
					_, _ = st.MakeTemporary() // the tap, while the members are asked
				}
				return nowPlayingSnapshot{Source: "INVALID_SOURCE"}
			}
			s.rejoinReadZoneMasterFn = func(context.Context, string) string { return "" }
			s.rejoinSelfDeviceIDFn = func(context.Context) string { return lockLeader }
			s.rejoinReadAgentUptimeFn = func(context.Context, string) int { return 30 }
			s.rejoinLiveZoneFn = func(context.Context, string) (boxapi.Zone, error) {
				if sets > 0 {
					return lockLive(lockLeader, "AB"), nil
				}
				if tc.live == "" {
					return boxapi.Zone{}, nil
				}
				return lockLive(lockLeader, tc.live), nil
			}
			s.rejoinSetZoneFn = func(context.Context, string, boxapi.ZoneMember, []boxapi.ZoneMember) error { sets++; return nil }
			tc.run(s)
			if (sets == 0) != open {
				t.Errorf("%s, opened %v: %d setZone", tc.name, open, sets)
			}
		}
	}
}
