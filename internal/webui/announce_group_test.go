package webui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
	"github.com/JRpersonal/streborn/internal/zones"
)

func TestPlanGroupAnnouncement(t *testing.T) {
	t.Parallel()
	a := zones.Member{DeviceID: "AAAA", IP: "192.168.1.11"}
	b := zones.Member{DeviceID: "BBBB", IP: "192.168.1.12"}
	lead := zones.Zone{Master: "SELF", Slaves: []zones.Member{a, b}, Permanent: true}
	cases := []struct {
		name    string
		doc     *zones.Zone
		live    boxapi.Zone
		pair    StereoFollower
		self    string
		grouped bool
		stereo  bool
		leader  string
		carried string
		pushed  string
	}{
		{name: "no group", self: "SELF"},
		{name: "own id unknown", doc: &lead, self: ""},
		{name: "stored group, nothing live: every member plays its own",
			doc: &lead, self: "SELF", grouped: true, pushed: "AAAA,BBBB"},
		{name: "live native group: the live member is carried, the other pushed",
			doc: &lead, self: "self", grouped: true,
			live:    boxapi.Zone{Master: "SELF", Members: []boxapi.ZoneMember{{DeviceID: "aaaa", IP: "192.168.1.21"}}},
			carried: "aaaa", pushed: "BBBB"},
		{name: "live group without a document: all carried",
			self: "SELF", grouped: true,
			live:    boxapi.Zone{Master: "SELF", Members: []boxapi.ZoneMember{{DeviceID: "CCCC", IP: "192.168.1.13"}}},
			carried: "CCCC"},
		{name: "mirror group: every member plays its own",
			doc: &zones.Zone{Master: "SELF", Mode: "mirror", Slaves: []zones.Member{a}}, self: "SELF",
			grouped: true, pushed: "AAAA"},
		{name: "stereo pair main speaker: the other half is carried",
			doc:  &zones.Zone{Master: "SELF", Stereo: true, Slaves: []zones.Member{{DeviceID: "PART", IP: "192.168.1.30", Role: "RIGHT"}}},
			self: "SELF", grouped: true, stereo: true, carried: "PART"},
		{name: "live follower: handed to the main speaker",
			self: "SELF", grouped: true, leader: "192.168.1.10",
			live: boxapi.Zone{Master: "LEAD", SenderIP: "192.168.1.10", Members: []boxapi.ZoneMember{{DeviceID: "SELF"}}}},
		{name: "stored member: handed to the main speaker",
			doc:  &zones.Zone{Master: "LEAD", MasterIP: "192.168.1.10", Slaves: []zones.Member{{DeviceID: "SELF"}}},
			self: "SELF", grouped: true, leader: "192.168.1.10"},
		{name: "stereo follower: handed to the pair's main speaker",
			pair: StereoFollower{Follower: true, MasterID: "LEAD", MasterIP: "192.168.1.10"},
			self: "SELF", grouped: true, stereo: true, leader: "192.168.1.10"},
		{name: "stereo follower that leads a group of its own leads it",
			doc:  &zones.Zone{Master: "SELF", Slaves: []zones.Member{a}},
			pair: StereoFollower{Follower: true, MasterID: "LEAD", MasterIP: "192.168.1.10"},
			self: "SELF", grouped: true, pushed: "AAAA"},
	}
	ids := func(ms []boxapi.ZoneMember) string {
		out := make([]string, 0, len(ms))
		for _, m := range ms {
			out = append(out, m.DeviceID)
		}
		return strings.Join(out, ",")
	}
	for _, c := range cases {
		var doc zones.Zone
		if c.doc != nil {
			doc = *c.doc
		}
		p := planGroupAnnouncement(c.self, doc, c.doc != nil, c.live, c.pair)
		if p.grouped != c.grouped || p.stereo != c.stereo || p.leaderIP != c.leader ||
			ids(p.carried) != c.carried || ids(p.pushed) != c.pushed {
			t.Errorf("%s: plan grouped=%v stereo=%v leader=%q carried=%q pushed=%q; want %v %v %q %q %q",
				c.name, p.grouped, p.stereo, p.leaderIP, ids(p.carried), ids(p.pushed),
				c.grouped, c.stereo, c.leader, c.carried, c.pushed)
		}
	}
}

func TestGroupMemberFromPush(t *testing.T) {
	t.Parallel()
	m := boxapi.ZoneMember{DeviceID: "AAAA", IP: "192.168.1.11"}
	cases := []struct {
		res    announcePushResult
		status string
	}{
		{announcePushResult{status: 200, body: map[string]any{"ok": true}}, groupAnnouncePlaying},
		{announcePushResult{status: 409, body: map[string]any{"error": "box-grouped"}}, groupAnnounceCarried},
		{announcePushResult{err: errors.New("dial tcp: i/o timeout")}, groupAnnounceUnreachable},
		{announcePushResult{status: 200, body: map[string]any{}}, groupAnnounceRefused},
		{announcePushResult{status: 503, body: map[string]any{}}, groupAnnounceRefused},
	}
	for _, c := range cases {
		if got := groupMemberFromPush(m, c.res); got.Status != c.status || got.IP != m.IP {
			t.Errorf("%+v -> %+v, want status %s", c.res, got, c.status)
		}
	}
}

// pushRecord is one clip a test speaker pushed to another agent.
type pushRecord struct {
	ip     string
	audio  string
	volume int
	group  bool
}

type pushRecorder struct {
	mu      sync.Mutex
	pushes  []pushRecord
	answers map[string]announcePushResult
}

func (p *pushRecorder) push(_ context.Context, ip string, clip announceClip, group bool) announcePushResult {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.pushes = append(p.pushes, pushRecord{ip: ip, audio: string(clip.audio), volume: clip.volume, group: group})
	if a, ok := p.answers[ip]; ok {
		return a
	}
	return announcePushResult{err: errors.New("no route to host")}
}

func (p *pushRecorder) all() []pushRecord {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]pushRecord(nil), p.pushes...)
}

// volumeRecorder stands in for the member speakers' volume reads and writes.
type volumeRecorder struct {
	mu     sync.Mutex
	levels map[string]int
	writes []string
}

func (v *volumeRecorder) read(_ context.Context, host string) (boxapi.Volume, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return boxapi.Volume{Target: v.levels[host]}, nil
}

func (v *volumeRecorder) write(_ context.Context, addr netip.Addr, pct int) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.writes = append(v.writes, fmt.Sprintf("%s=%d", addr, pct))
	return nil
}

func (v *volumeRecorder) seen() string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return strings.Join(v.writes, ",")
}

// clipSource serves the announcement audio the agent fetches.
func clipSource(t *testing.T, body string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/clip.mp3"
}

// newGroupAnnounceServer is a speaker that leads doc (or follows it) with
// the live firmware zone live.
func newGroupAnnounceServer(t *testing.T, b *announceBox, doc *zones.Zone, live boxapi.Zone) (*Server, *pushRecorder, *volumeRecorder) {
	t.Helper()
	s := newAnnounceServer(t, b)
	s.boxHost = "speaker.invalid"
	s.announceHTTP = &http.Client{} // clipSource is on loopback
	store, err := zones.Load(filepath.Join(t.TempDir(), "zones.json"))
	if err != nil {
		t.Fatal(err)
	}
	s.zones = store
	if doc != nil {
		if err := s.zones.Set(*doc); err != nil {
			t.Fatal(err)
		}
	}
	s.rejoinSelfDeviceIDFn = func(context.Context) string { return "SELF" }
	s.fetchZoneFn = func(context.Context, string) (boxapi.Zone, error) { return live, nil }
	p := &pushRecorder{answers: map[string]announcePushResult{}}
	s.announcePushFn = p.push
	v := &volumeRecorder{levels: map[string]int{}}
	s.readMemberVolumeFn = v.read
	s.setMemberVolumeFn = v.write
	return s, p, v
}

func postAnnounce(t *testing.T, s *Server, body string) (int, map[string]any) {
	t.Helper()
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/api/announce", strings.NewReader(body))
	r.RemoteAddr = "127.0.0.1:50000"
	s.handleAnnounce(w, r)
	out := map[string]any{}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func waitForEvents(t *testing.T, b *announceBox, want string) string {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !strings.Contains(b.seen(), want) && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	return b.seen()
}

func groupMembers(t *testing.T, out map[string]any) map[string]string {
	t.Helper()
	g, ok := out["group"].(map[string]any)
	if !ok {
		t.Fatalf("answer has no group part: %v", out)
	}
	got := map[string]string{}
	list, _ := g["members"].([]any)
	for _, raw := range list {
		m, _ := raw.(map[string]any)
		ip, _ := m["ip"].(string)
		st, _ := m["status"].(string)
		got[ip] = st
	}
	return got
}

// #2007: on the main speaker, a live member of the firmware group hears the
// main speaker's clip (its volume set and put back), a stored member that is
// not in the live group gets the clip pushed to its own agent, and a member
// whose agent does not answer is skipped and named.
func TestGroupAnnouncementReachesEveryMember(t *testing.T) {
	b := &announceBox{volume: 35, np: nowPlayingSnapshot{Source: "UPNP", Location: "http://127.0.0.1:8888/stream/1", PlayStatus: "PLAY_STATE"}}
	doc := zones.Zone{Master: "SELF", Permanent: true, Slaves: []zones.Member{
		{DeviceID: "AAAA", IP: "192.168.1.11"},
		{DeviceID: "BBBB", IP: "192.168.1.12"},
		{DeviceID: "CCCC", IP: "192.168.1.13"},
	}}
	live := boxapi.Zone{Master: "SELF", Members: []boxapi.ZoneMember{{DeviceID: "AAAA", IP: "192.168.1.11"}}}
	s, pushes, vols := newGroupAnnounceServer(t, b, &doc, live)
	vols.levels["192.168.1.11"] = 12
	pushes.answers["192.168.1.12"] = announcePushResult{status: 200, body: map[string]any{"ok": true, "queued": true}}

	code, out := postAnnounce(t, s, `{"url":"`+clipSource(t, "CLIP")+`","volume":30,"group":true}`)
	if code != http.StatusOK || out["ok"] != true {
		t.Fatalf("answer %d %v", code, out)
	}
	want := map[string]string{"192.168.1.11": "carried", "192.168.1.12": "playing", "192.168.1.13": "unreachable"}
	if got := groupMembers(t, out); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("members %v, want %v", got, want)
	}
	// The clip that travels is the fetched one, without this speaker's
	// lead-in, and with the volume asked for; never as a group hand-over.
	for _, p := range pushes.all() {
		if p.audio != "CLIP" || p.volume != 30 || p.group {
			t.Errorf("pushed %+v, want the raw clip at volume 30 for the member alone", p)
		}
	}
	if n := len(pushes.all()); n != 2 {
		t.Errorf("%d pushes, want 2 (the live member is carried)", n)
	}
	waitForEvents(t, b, "seturi:http://127.0.0.1:8888/stream/1")
	if got := b.seen(); !strings.Contains(got, "seturi:"+announceAudioURL) {
		t.Fatalf("the main speaker did not play the clip: %q", got)
	}
	deadline := time.Now().Add(3 * time.Second)
	for vols.seen() != "192.168.1.11=30,192.168.1.11=12" && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := vols.seen(); got != "192.168.1.11=30,192.168.1.11=12" {
		t.Errorf("carried member's volume writes %q, want raised to 30 and put back to 12", got)
	}
	if !s.groupFormHushed() {
		t.Error("the group re-form was not held off while the members play their own clip")
	}
}

// Without "group" an announcement plays here only, exactly as before.
func TestAnnouncementWithoutGroupStaysOnThisSpeaker(t *testing.T) {
	b := &announceBox{volume: 35, np: nowPlayingSnapshot{Source: "UPNP", Location: "http://127.0.0.1:8888/stream/1", PlayStatus: "PLAY_STATE"}}
	doc := zones.Zone{Master: "SELF", Slaves: []zones.Member{{DeviceID: "BBBB", IP: "192.168.1.12"}}}
	s, pushes, _ := newGroupAnnounceServer(t, b, &doc, boxapi.Zone{})
	code, out := postAnnounce(t, s, `{"url":"`+clipSource(t, "CLIP")+`"}`)
	if code != http.StatusOK || out["group"] != nil {
		t.Fatalf("answer %d %v", code, out)
	}
	waitForEvents(t, b, "seturi:http://127.0.0.1:8888/stream/1")
	if n := len(pushes.all()); n != 0 {
		t.Fatalf("%d pushes without group", n)
	}
}

// On a member, the announcement goes to the group's main speaker, which plays
// it on the whole group; this speaker does nothing of its own.
func TestGroupAnnouncementOnAMemberGoesToTheMainSpeaker(t *testing.T) {
	b := &announceBox{volume: 35, np: nowPlayingSnapshot{Source: "UPNP", Location: "http://127.0.0.1:8888/stream/1", PlayStatus: "PLAY_STATE"}}
	doc := zones.Zone{Master: "LEAD", MasterIP: "192.168.1.10", Slaves: []zones.Member{{DeviceID: "SELF", IP: "192.168.1.11"}}}
	s, pushes, _ := newGroupAnnounceServer(t, b, &doc, boxapi.Zone{})
	pushes.answers["192.168.1.10"] = announcePushResult{status: 200, body: map[string]any{
		"ok": true, "queued": true, "group": map[string]any{"grouped": true}}}
	code, out := postAnnounce(t, s, `{"url":"`+clipSource(t, "CLIP")+`","group":true}`)
	if code != http.StatusOK || out["forwardedTo"] != "192.168.1.10" || out["group"] == nil {
		t.Fatalf("answer %d %v", code, out)
	}
	if p := pushes.all(); len(p) != 1 || !p[0].group || p[0].ip != "192.168.1.10" {
		t.Fatalf("pushes %+v, want one group hand-over to the main speaker", p)
	}
	time.Sleep(50 * time.Millisecond)
	if got := b.seen(); got != "" {
		t.Fatalf("the member played on its own: %q", got)
	}
}

// A main speaker that does not answer: the member plays it alone and says so.
func TestGroupAnnouncementPlaysHereWhenTheMainSpeakerIsGone(t *testing.T) {
	b := &announceBox{volume: 35, np: nowPlayingSnapshot{Source: "UPNP", Location: "http://127.0.0.1:8888/stream/1", PlayStatus: "PLAY_STATE"}}
	doc := zones.Zone{Master: "LEAD", MasterIP: "192.168.1.10", Slaves: []zones.Member{{DeviceID: "SELF", IP: "192.168.1.11"}}}
	s, _, _ := newGroupAnnounceServer(t, b, &doc, boxapi.Zone{})
	code, out := postAnnounce(t, s, `{"url":"`+clipSource(t, "CLIP")+`","group":true}`)
	if code != http.StatusOK {
		t.Fatalf("answer %d %v", code, out)
	}
	if got := groupMembers(t, out); got["192.168.1.10"] != "unreachable" {
		t.Fatalf("members %v, want the main speaker reported unreachable", got)
	}
	if got := waitForEvents(t, b, "seturi:"+announceAudioURL); !strings.Contains(got, "seturi:"+announceAudioURL) {
		t.Fatalf("the clip did not play here: %q", got)
	}
}

// The following half of a stereo pair cannot play anything of its own: when
// the pair's main speaker does not take it, the answer says so.
func TestGroupAnnouncementOnAStereoFollowerWithoutItsMainSpeaker(t *testing.T) {
	b := &announceBox{volume: 35, np: nowPlayingSnapshot{Source: "UPNP", PlayStatus: "PLAY_STATE"}}
	s, _, _ := newGroupAnnounceServer(t, b, nil, boxapi.Zone{})
	s.stereoFollowerFn = func() StereoFollower {
		return StereoFollower{Follower: true, MasterID: "LEAD", MasterIP: "192.168.1.10", SelfID: "SELF"}
	}
	code, out := postAnnounce(t, s, `{"url":"`+clipSource(t, "CLIP")+`","group":true}`)
	if code != http.StatusBadGateway || out["code"] != "group-leader-unreachable" {
		t.Fatalf("answer %d %v", code, out)
	}
	time.Sleep(50 * time.Millisecond)
	if got := b.seen(); got != "" {
		t.Fatalf("the follower played on its own: %q", got)
	}
}

func postClip(t *testing.T, s *Server, remote, query, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/announce/clip?"+query, bytes.NewReader([]byte(body)))
	req.RemoteAddr = remote
	req.Header.Set("Content-Type", "audio/mpeg")
	w := httptest.NewRecorder()
	s.handleAnnounceClip(w, req)
	return w
}

// The clip endpoint plays the posted audio, only for a caller on the LAN.
func TestAnnounceClipPlaysThePostedAudio(t *testing.T) {
	b := &announceBox{volume: 35, np: nowPlayingSnapshot{Source: "UPNP", Location: "http://127.0.0.1:8888/stream/1", PlayStatus: "PLAY_STATE"}}
	s, _, _ := newGroupAnnounceServer(t, b, nil, boxapi.Zone{})
	if w := postClip(t, s, "203.0.113.9:4000", "title=Door", "CLIP"); w.Code != http.StatusForbidden {
		t.Fatalf("a caller outside the LAN got %d", w.Code)
	}
	if w := postClip(t, s, "192.168.1.50:4000", "volume=500", "CLIP"); w.Code != http.StatusBadRequest {
		t.Fatalf("volume 500 got %d", w.Code)
	}
	w := postClip(t, s, "192.168.1.50:4000", "title=Door&volume=20", "CLIP")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"queued":true`) {
		t.Fatalf("answer %d %s", w.Code, w.Body.String())
	}
	if got := waitForEvents(t, b, "setvolume:20,play"); !strings.Contains(got, "seturi:"+announceAudioURL+",setvolume:20,play") {
		t.Fatalf("speaker saw %q", got)
	}
	s.announceMu.Lock()
	audio := string(s.announceAudio)
	s.announceMu.Unlock()
	if audio != "CLIP" {
		t.Errorf("the speaker was served %q, want the posted clip", audio)
	}
}

// A speaker that follows a live firmware group answers a pushed clip with
// box-grouped and plays nothing: its main speaker's clip reaches it.
func TestAnnounceClipOnALiveFollowerIsRefused(t *testing.T) {
	b := &announceBox{volume: 35, np: nowPlayingSnapshot{Source: "UPNP", PlayStatus: "PLAY_STATE"}}
	live := boxapi.Zone{Master: "LEAD", SenderIP: "192.168.1.10", Members: []boxapi.ZoneMember{{DeviceID: "SELF"}}}
	s, _, _ := newGroupAnnounceServer(t, b, nil, live)
	w := postClip(t, s, "192.168.1.10:4000", "title=Door", "CLIP")
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"error":"box-grouped"`) {
		t.Fatalf("answer %d %s", w.Code, w.Body.String())
	}
	time.Sleep(50 * time.Millisecond)
	if got := b.seen(); got != "" {
		t.Fatalf("the follower played: %q", got)
	}
}

// slowPeer is a member agent that takes a clip at rate bytes a second, or never
// accepts a connection when rate is 0: each try then costs the connect limit.
type slowPeer struct{ rate int }

func (p slowPeer) RoundTrip(r *http.Request) (*http.Response, error) {
	wait := announcePushAttempt
	if p.rate > 0 {
		wait = time.Duration(r.ContentLength) * time.Second / time.Duration(p.rate)
	}
	select {
	case <-time.After(wait):
	case <-r.Context().Done():
		return nil, r.Context().Err()
	}
	if p.rate == 0 {
		return nil, errors.New("connect timed out")
	}
	w := httptest.NewRecorder()
	_, _ = w.WriteString(`{"ok":true}`)
	return w.Result(), nil
}

// A long clip gets the time it needs to travel, up to a cap, and a speaker
// that is off is given up on as fast as with a short one.
func TestAnnouncePushTimeGrowsWithTheClip(t *testing.T) {
	for _, c := range []struct {
		name       string
		size, rate int
		ok         bool
		within     time.Duration
	}{
		{"20 s of converted speech", 1764044, 600 << 10, true, 4 * time.Second},
		{"the same to three members at once", 1764044, 250 << 10, true, 8 * time.Second},
		{"the longest clip", maxAnnounceBytes, 600 << 10, true, 15 * time.Second},
		{"the longest clip, a stuck transfer", maxAnnounceBytes, 1, false, 60 * time.Second},
		{"a short clip, a stuck transfer", 1000, 1, false, 2*announcePushAttempt + 100*time.Millisecond},
		{"the longest clip, speaker off", maxAnnounceBytes, 0, false, 2 * announcePushAttempt},
	} {
		synctest.Test(t, func(t *testing.T) {
			s := &Server{announcePeerHTTP: &http.Client{Transport: slowPeer{c.rate}}}
			ctx, cancel := context.WithTimeout(context.Background(), groupAnnounceLimit(c.size))
			defer cancel()
			began := time.Now()
			res := s.pushAnnounceClip(ctx, "192.168.1.12", announceClip{audio: make([]byte, c.size), mime: "audio/wav"}, false)
			if ok := res.err == nil && res.status == http.StatusOK; ok != c.ok {
				t.Errorf("%s: %+v, want ok=%v", c.name, res, c.ok)
			}
			if took := time.Since(began); took > c.within {
				t.Errorf("%s: took %v, want at most %v", c.name, took, c.within)
			}
		})
	}
}

func TestAnnouncePushLimits(t *testing.T) {
	t.Parallel()
	if got := announcePushLimit(0, false); got != announcePushAttempt {
		t.Errorf("empty clip: %v, want today's %v", got, announcePushAttempt)
	}
	if got := groupAnnounceLimit(0); got != groupAnnounceBudget {
		t.Errorf("empty clip: budget %v, want today's %v", got, groupAnnounceBudget)
	}
	for _, size := range []int{50_000, 1764044, maxAnnounceBytes, 1 << 30} {
		one, handover, budget := announcePushLimit(size, false), announcePushLimit(size, true), groupAnnounceLimit(size)
		if one > 30*time.Second || budget > time.Minute {
			t.Errorf("%d bytes: push %v, budget %v, above the cap", size, one, budget)
		}
		if handover <= one || handover >= budget {
			t.Errorf("%d bytes: push %v, hand-over %v, budget %v; want them in this order", size, one, handover, budget)
		}
	}
	// The client itself may not cut a transfer short.
	if announcePeerClient.Timeout != 0 {
		t.Errorf("the client still ends every push after %v", announcePeerClient.Timeout)
	}
}
