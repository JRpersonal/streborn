package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/dlna"
)

// fakeListingSpeaker is a speaker whose /api/box/mediaservers answers with h.
func fakeListingSpeaker(t *testing.T, h http.HandlerFunc) (BoxInfo, *atomic.Int32) {
	t.Helper()
	var asked atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/api/box/mediaservers", func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		h(w, r)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	host, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	p, _ := strconv.Atoi(port)
	return BoxInfo{Name: "Kitchen", Host: host, Port: p, Kind: "str"}, &asked
}

// listing answers with a server list naming the given locations.
func listing(locations ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		servers := []map[string]any{}
		for i, loc := range locations {
			servers = append(servers, map[string]any{"id": fmt.Sprintf("id-%d", i), "friendlyName": "NAS", "location": loc})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"servers": servers})
	}
}

// fakeNAS serves a media server description and returns its location.
func fakeNAS(t *testing.T, udn, name string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `<?xml version="1.0"?><root xmlns="urn:schemas-upnp-org:device-1-0"><device>`+
			`<deviceType>urn:schemas-upnp-org:device:MediaServer:1</deviceType><friendlyName>`+name+`</friendlyName>`+
			`<UDN>`+udn+`</UDN><serviceList><service><serviceType>urn:schemas-upnp-org:service:ContentDirectory:1</serviceType>`+
			`<controlURL>/control</controlURL></service></serviceList></device></root>`)
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/desc/device.xml"
}

// goneLocation is an address nothing listens at any more.
func goneLocation(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.NotFoundHandler())
	loc := srv.URL + "/desc/device.xml"
	srv.Close()
	return loc
}

// libraryApp is an app that knows boxes and whose SSDP sweep finds ssdp.
func libraryApp(t *testing.T, ssdp []dlna.Server, boxes ...BoxInfo) (*App, *bytes.Buffer) {
	t.Helper()
	isolateConfigDir(t)
	oldDiscover, oldAllowed := discoverServersFn, speakerServerAddrAllowed
	t.Cleanup(func() { discoverServersFn, speakerServerAddrAllowed = oldDiscover, oldAllowed })
	discoverServersFn = func(context.Context, time.Duration) ([]dlna.Server, error) { return ssdp, nil }
	speakerServerAddrAllowed = func(ip net.IP) bool { return ip.IsPrivate() || ip.IsLoopback() }
	var log bytes.Buffer
	a := &App{
		logger:         slog.New(slog.NewTextHandler(&log, nil)),
		httpClient:     &http.Client{Timeout: 2 * time.Second},
		libraryServers: map[string]dlna.Server{},
		discCache:      map[string]discEntry{},
	}
	for i, b := range boxes {
		a.discCache[strconv.Itoa(i)] = discEntry{box: b}
	}
	return a, &log
}

// listed returns the scan's entries with this UDN, in any case. The computer
// running the test may have a media server of its own, so nothing here counts
// the whole list.
func listed(t *testing.T, a *App, udn string) []LibraryServer {
	t.Helper()
	all, err := a.ListMediaServers(5)
	if err != nil {
		t.Fatal(err)
	}
	var out []LibraryServer
	for _, s := range all {
		if mediaServerKey(s.UDN) == mediaServerKey(udn) {
			out = append(out, s)
		}
	}
	return out
}

// The report: a full-tunnel VPN on the PC, no SSDP answer on any interface,
// while every speaker listed both music servers and both answered over HTTP.
func TestTheLibraryFindsAServerTheSpeakersSeeWhenSSDPIsDead(t *testing.T) {
	loc := fakeNAS(t, "uuid:nas-1", "Music NAS")
	box, _ := fakeListingSpeaker(t, listing(loc))
	a, log := libraryApp(t, nil, box)

	got := listed(t, a, "uuid:nas-1")
	if len(got) != 1 || got[0].FriendlyName != "Music NAS" || got[0].NotAnswering {
		t.Fatalf("listed %+v", got)
	}
	if _, ok := a.libraryServers["uuid:nas-1"]; !ok {
		t.Error("the server cannot be browsed")
	}
	known := readKnownServers()
	found := false
	for _, k := range known {
		found = found || (k.UDN == "uuid:nas-1" && k.Location == loc)
	}
	if !found {
		t.Errorf("not remembered: %+v", known)
	}
	for _, want := range []string{"speakersAsked=1 speakersAnswered=1 named=1 answering=1", "speakers=1 onlySpeakers=1"} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("log has no %q:\n%s", want, log.String())
		}
	}
}

func TestAServerFromASpeakersStaleListIsNotListed(t *testing.T) {
	gone := goneLocation(t)
	box, _ := fakeListingSpeaker(t, listing(gone, fakeNAS(t, "uuid:nas-1", "Music NAS")))
	a, log := libraryApp(t, nil, box)
	got := a.serversSeenBySpeakers(context.Background(), othersAreDone())
	if len(got) != 1 || got[0].UDN != "uuid:nas-1" {
		t.Fatalf("servers %+v", got)
	}
	if !strings.Contains(log.String(), "named=2 answering=1") {
		t.Errorf("log: %s", log.String())
	}
}

func TestAServerSeenByBothWaysIsListedOnceWithTheSSDPResult(t *testing.T) {
	box, _ := fakeListingSpeaker(t, listing(fakeNAS(t, "uuid:NAS-1", "From the speaker")))
	a, log := libraryApp(t, []dlna.Server{{UDN: "uuid:nas-1", FriendlyName: "From SSDP", Location: goneLocation(t)}}, box)
	got := listed(t, a, "uuid:nas-1")
	if len(got) != 1 || got[0].FriendlyName != "From SSDP" {
		t.Fatalf("listed %+v", got)
	}
	if !strings.Contains(log.String(), "speakers=1 onlySpeakers=0") {
		t.Errorf("log: %s", log.String())
	}
}

// A server pinned by address and named by a speaker in another case is one
// entry that keeps its remove control.
func TestAPinnedServerIsMergedWhateverTheCase(t *testing.T) {
	got := mergeLibraryEntries([]dlna.Server{{UDN: "uuid:NAS-1"}},
		[]manualServerProbe{{Server: dlna.Server{UDN: "uuid:nas-1"}, Answering: true}})
	if len(got) != 1 || !got[0].Manual || got[0].NotAnswering {
		t.Fatalf("entries %+v", got)
	}
}

// Agents without the endpoint, with an answer that is no list, or with one
// that never ends, are the same as a speaker that is off.
func TestASpeakerWithoutAUsableListIsHarmless(t *testing.T) {
	loc := fakeNAS(t, "uuid:nas-1", "Music NAS")
	cases := map[string]http.HandlerFunc{
		"404":      http.NotFound,
		"web page": func(w http.ResponseWriter, _ *http.Request) { _, _ = fmt.Fprint(w, "<html></html>") },
		"redirect": func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, loc, http.StatusFound) },
		"huge": func(w http.ResponseWriter, _ *http.Request) {
			_, _ = fmt.Fprint(w, `{"pad":"`+strings.Repeat("x", speakerServersMaxBody)+`","servers":[{"location":"`+loc+`"}]}`)
		},
	}
	for name, h := range cases {
		box, _ := fakeListingSpeaker(t, h)
		if locs, ok := fetchSpeakerServerLocations(context.Background(), http.DefaultClient, box); name != "redirect" && (ok || len(locs) != 0) {
			t.Errorf("%s: locs %v ok %v", name, locs, ok)
		}
		a, log := libraryApp(t, nil, box)
		if got := a.serversSeenBySpeakers(context.Background(), othersAreDone()); len(got) != 0 {
			t.Errorf("%s: servers %+v", name, got)
		}
		if !strings.Contains(log.String(), "speakersAsked=1 speakersAnswered=0") {
			t.Errorf("%s: log %s", name, log.String())
		}
	}
	// An agent from before the location field names servers without one.
	box, _ := fakeListingSpeaker(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `{"servers":[{"id":"nas-1","friendlyName":"NAS"}]}`)
	})
	a, _ := libraryApp(t, nil, box)
	if got := a.serversSeenBySpeakers(context.Background(), othersAreDone()); len(got) != 0 {
		t.Errorf("no location: servers %+v", got)
	}
}

func TestAHostileLocationFromASpeakerIsNotFetched(t *testing.T) {
	var hits atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	t.Cleanup(target.Close)
	redirect := httptest.NewServer(http.RedirectHandler(target.URL, http.StatusFound))
	t.Cleanup(redirect.Close)
	box, _ := fakeListingSpeaker(t, listing("http://192.0.2.1/desc.xml", "file:///etc/passwd", redirect.URL+"/desc.xml"))
	a, _ := libraryApp(t, nil, box)
	start := time.Now()
	if got := a.serversSeenBySpeakers(context.Background(), othersAreDone()); len(got) != 0 {
		t.Fatalf("servers %+v", got)
	}
	if hits.Load() != 0 {
		t.Error("a redirect was followed")
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("took %s, the public address was dialled", took)
	}
	// The rule the app ships with: private addresses only.
	speakerServerAddrAllowed = net.IP.IsPrivate
	box, _ = fakeListingSpeaker(t, listing(target.URL+"/desc.xml"))
	a.discCache["0"] = discEntry{box: box}
	if got := a.serversSeenBySpeakers(context.Background(), othersAreDone()); len(got) != 0 || hits.Load() != 0 {
		t.Errorf("servers %+v, requests %d", got, hits.Load())
	}
}

// othersAreDone is a scan whose other sources have finished already.
func othersAreDone() <-chan struct{} {
	c := make(chan struct{})
	close(c)
	return c
}

// All speakers up to the limit are asked, and none beyond it. The first ones
// may name only the router, or servers that are long gone, which used to end
// the search before a speaker that sees the NAS was asked.
func TestNamedAddressesDoNotEndTheSearch(t *testing.T) {
	router := fakeNAS(t, "uuid:router", "Router")
	gone := goneLocation(t)
	nas := fakeNAS(t, "uuid:nas-1", "Music NAS")
	a, _ := libraryApp(t, nil)
	// The fakes share the loopback address, so the port decides the order the
	// speakers are asked in. What each one lists is set once that is known.
	var ports []int
	lists := map[int]http.HandlerFunc{}
	var total atomic.Int32
	for i := range speakerServersMaxAsked + 2 {
		b, _ := fakeListingSpeaker(t, func(w http.ResponseWriter, r *http.Request) {
			total.Add(1)
			_, port, _ := net.SplitHostPort(r.Host)
			p, _ := strconv.Atoi(port)
			lists[p](w, r)
		})
		ports = append(ports, b.Port)
		a.discCache[strconv.Itoa(i)] = discEntry{box: b}
	}
	slices.Sort(ports)
	for i, p := range ports {
		switch i {
		case 1, 2:
			lists[p] = listing(gone)
		case speakerServersMaxAsked - 1:
			lists[p] = listing(router, nas)
		default:
			lists[p] = listing(router)
		}
	}
	got := map[string]bool{}
	for _, s := range a.serversSeenBySpeakers(context.Background(), othersAreDone()) {
		got[s.UDN] = true
	}
	if len(got) != 2 || !got["uuid:nas-1"] || !got["uuid:router"] {
		t.Errorf("servers %v", got)
	}
	if n := total.Load(); n != speakerServersMaxAsked {
		t.Errorf("%d speakers asked, want %d", n, speakerServersMaxAsked)
	}
}

// The marks for a speaker that is off live on the cache entry, not on the
// record inside it, so this goes through the cache the way discovery fills it.
func TestSpeakersThatAreOffAreNotAsked(t *testing.T) {
	now := time.Now()
	a, _ := libraryApp(t, nil)
	add := func(name, host string, e discEntry) {
		e.box.Name, e.box.Host = name, host
		if e.box.Port == 0 {
			e.box.Port = 8888
		}
		if e.box.Kind == "" {
			e.box.Kind = "str"
		}
		a.discCache[host] = e
	}
	add("missed", "192.0.2.1", discEntry{firstMiss: now.Add(-discoveryStickyTTL / 2)})
	add("off", "192.0.2.2", discEntry{firstMiss: now.Add(-discoveryStickyTTL - time.Second)})
	add("remembered", "192.0.2.3", discEntry{firstMiss: now, neverAnswered: true})
	add("restarting", "192.0.2.4", discEntry{firstMiss: now.Add(-discoveryStickyTTL - time.Second), restarting: true})
	add("restarting too long", "192.0.2.5", discEntry{firstMiss: now.Add(-discoveryRestartGrace - time.Second), restarting: true})
	add("pi", "192.0.2.6", discEntry{box: BoxInfo{PiSpeaker: true}})
	add("stock", "192.0.2.7", discEntry{box: BoxInfo{Kind: "stock"}})
	add("ready b", "192.0.2.9", discEntry{})
	add("ready a", "192.0.2.8", discEntry{})
	want := []string{"ready a", "ready b", "missed", "restarting", "remembered"}
	for range 20 { // a map has another order each time
		var got []string
		for _, b := range a.speakersToAsk(now) {
			got = append(got, b.Name)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("asked %v, want %v", got, want)
		}
	}
}

// With more speakers than one scan asks, the scans take turns, so a NAS only
// one of them sees is found sooner or later.
func TestEverySpeakerGetsItsTurn(t *testing.T) {
	now := time.Now()
	for _, c := range []struct{ ready, missed int }{{speakerServersMaxAsked + 2, 0}, {3, 6}, {speakerServersMaxAsked * 2, 1}} {
		a, _ := libraryApp(t, nil)
		add := func(host string, e discEntry) {
			e.box = BoxInfo{Host: host, Port: 8888, Kind: "str"}
			a.discCache[host] = e
		}
		for i := range c.ready {
			add(fmt.Sprintf("192.0.2.%d", 10+i), discEntry{})
		}
		for i := range c.missed {
			add(fmt.Sprintf("192.0.2.%d", 100+i), discEntry{firstMiss: now})
		}
		asked := map[string]int{}
		for range 4 {
			boxes := a.speakersToAsk(now)
			once := map[string]bool{}
			for _, b := range boxes {
				once[b.Host] = true
				asked[b.Host]++
			}
			if len(boxes) != speakerServersMaxAsked || len(once) != len(boxes) {
				t.Errorf("%+v: asked %d, %d different ones", c, len(boxes), len(once))
			}
		}
		want := c.ready
		if c.ready < speakerServersMaxAsked {
			want += c.missed
		}
		if len(asked) != want {
			t.Errorf("%+v: %d speakers got a turn, want %d: %v", c, len(asked), want, asked)
		}
	}
}

// The rule for "off" is the one the served list follows.
func TestOfflineAtAgreesWithTheServedList(t *testing.T) {
	now := time.Now()
	for name, e := range map[string]discEntry{
		"answering":        {},
		"in grace":         {firstMiss: now.Add(-discoveryStickyTTL + time.Second)},
		"past grace":       {firstMiss: now.Add(-discoveryStickyTTL - time.Second)},
		"restarting":       {firstMiss: now.Add(-discoveryStickyTTL - time.Second), restarting: true},
		"past its restart": {firstMiss: now.Add(-discoveryRestartGrace - time.Second), restarting: true},
		"remembered":       {firstMiss: now, neverAnswered: true},
	} {
		e.box = BoxInfo{Name: "Kitchen", Host: "192.0.2.1", Port: 8888, Kind: "str"}
		a, _ := libraryApp(t, nil)
		a.discCache["192.0.2.1"] = e
		seen := map[string]BoxInfo{}
		a.discMu.Lock()
		a.readdOrEvictLocked(now, seen, map[string]string{})
		a.discMu.Unlock()
		if got, want := e.offlineAt(now), seen["192.0.2.1"].Offline; got != want {
			t.Errorf("%s: offlineAt %v, served Offline %v", name, got, want)
		}
	}
}

func TestDescriptionsPerScanAreCapped(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	var many []string
	for i := range 3 * speakerServersMaxLocations {
		many = append(many, fmt.Sprintf("%s/%d.xml", srv.URL, i))
	}
	one, _ := fakeListingSpeaker(t, listing(many...))
	two, _ := fakeListingSpeaker(t, listing(many...))
	a, log := libraryApp(t, nil, one, two)
	a.serversSeenBySpeakers(context.Background(), othersAreDone())
	if n := hits.Load(); n != speakerServersMaxLocations {
		t.Errorf("%d descriptions fetched, want %d", n, speakerServersMaxLocations)
	}
	if want := fmt.Sprintf("named=%d ", speakerServersMaxLocations); !strings.Contains(log.String(), want) {
		t.Errorf("log has no %q: %s", want, log.String())
	}
}

// A slow server may use the time the rest of the scan takes, and no more.
func TestASlowServerGetsTheTimeTheScanTakesAnyway(t *testing.T) {
	const slow = 600 * time.Millisecond
	oldBudget := speakerServersBudget
	speakerServersBudget = 100 * time.Millisecond
	t.Cleanup(func() { speakerServersBudget = oldBudget })
	fast := fakeNAS(t, "uuid:nas-1", "Slow NAS")
	nas := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(slow):
		case <-r.Context().Done():
			return
		}
		resp, err := http.Get(fast)
		if err != nil {
			return
		}
		defer resp.Body.Close()
		_, _ = io.Copy(w, resp.Body)
	}))
	t.Cleanup(nas.Close)
	box, _ := fakeListingSpeaker(t, listing(nas.URL+"/desc.xml"))
	a, _ := libraryApp(t, nil, box)

	discoverServersFn = func(context.Context, time.Duration) ([]dlna.Server, error) {
		time.Sleep(4 * slow)
		return nil, nil
	}
	if got := listed(t, a, "uuid:nas-1"); len(got) != 1 {
		t.Errorf("the scan was still running, listed %+v", got)
	}
	start := time.Now()
	if got := a.serversSeenBySpeakers(context.Background(), othersAreDone()); len(got) != 0 {
		t.Errorf("past the budget with nothing else running: %+v", got)
	}
	if took := time.Since(start); took >= slow {
		t.Errorf("held the scan up for %s", took)
	}
}

// The Library lists a pinned server under the UDN it answers with now, which
// may be in another case than the stored one: removing it has to work, and it
// has to be remembered once.
func TestMediaServerIDsAreComparedWithoutCaseWhenStored(t *testing.T) {
	a, _ := libraryApp(t, nil)
	if err := writeManualServers([]manualMediaServer{{Server: dlna.Server{UDN: "uuid:nas-1"}}, {Server: dlna.Server{UDN: "uuid:nas-2"}}}); err != nil {
		t.Fatal(err)
	}
	if err := a.RemoveManualMediaServer("uuid:NAS-1"); err != nil {
		t.Fatal(err)
	}
	if left := readManualServers(); len(left) != 1 || left[0].Server.UDN != "uuid:nas-2" {
		t.Errorf("left %+v", left)
	}
	known := mergeKnownServers([]knownMediaServer{{UDN: "uuid:nas-1", Location: "http://192.0.2.9/old.xml"}},
		[]dlna.Server{{UDN: "uuid:NAS-1", Location: "http://192.0.2.9/new.xml"}}, time.Now())
	if len(known) != 1 || known[0].Location != "http://192.0.2.9/new.xml" {
		t.Errorf("remembered %+v", known)
	}
}
