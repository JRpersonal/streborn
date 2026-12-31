package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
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
	got := a.serversSeenBySpeakers(context.Background())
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
		if got := a.serversSeenBySpeakers(context.Background()); len(got) != 0 {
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
	if got := a.serversSeenBySpeakers(context.Background()); len(got) != 0 {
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
	if got := a.serversSeenBySpeakers(context.Background()); len(got) != 0 {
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
	if got := a.serversSeenBySpeakers(context.Background()); len(got) != 0 || hits.Load() != 0 {
		t.Errorf("servers %+v, requests %d", got, hits.Load())
	}
}

func TestOnlyAFewSpeakersAreAsked(t *testing.T) {
	loc := fakeNAS(t, "uuid:nas-1", "Music NAS")
	total := func(counts []*atomic.Int32) (n int32) {
		for _, c := range counts {
			n += c.Load()
		}
		return n
	}
	household := func(h http.HandlerFunc) ([]BoxInfo, []*atomic.Int32) {
		var boxes []BoxInfo
		var counts []*atomic.Int32
		for range speakerServersMaxAsked + 4 {
			b, c := fakeListingSpeaker(t, h)
			boxes, counts = append(boxes, b), append(counts, c)
		}
		return boxes, counts
	}

	boxes, counts := household(listing(loc))
	a, _ := libraryApp(t, nil, boxes...)
	if got := a.serversSeenBySpeakers(context.Background()); len(got) != 1 {
		t.Fatalf("servers %+v", got)
	}
	// Those already under way when the second list arrived may still count.
	if n := total(counts); n > speakerServersEnough+speakerServersParallel-1 {
		t.Errorf("%d speakers asked although two had named the server", n)
	}

	boxes, counts = household(listing())
	a, _ = libraryApp(t, nil, boxes...)
	a.serversSeenBySpeakers(context.Background())
	if n := total(counts); n != speakerServersMaxAsked {
		t.Errorf("%d speakers asked in a home without a server, want %d", n, speakerServersMaxAsked)
	}
}

func TestSpeakersToAskLeavesOutTheOnesThatAreOff(t *testing.T) {
	got := speakersToAsk([]BoxInfo{
		{Name: "missed", Host: "192.0.2.1", Port: 8888, Unreachable: true},
		{Name: "off", Host: "192.0.2.2", Port: 8888, Offline: true, Unreachable: true},
		{Name: "pi", Host: "192.0.2.3", Port: 8888, PiSpeaker: true},
		{Name: "no port", Host: "192.0.2.4"},
		{Name: "ready", Host: "192.0.2.5", Port: 8888},
	})
	if len(got) != 2 || got[0].Name != "ready" || got[1].Name != "missed" {
		t.Fatalf("speakers %+v", got)
	}
}
