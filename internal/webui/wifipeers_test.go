package webui

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

// wifiRig is a Server whose reads of other speakers come from docs, keyed by
// URL. asked counts every read.
type wifiRig struct {
	s     *Server
	mu    sync.Mutex
	docs  map[string]string
	asked map[string]int
	peers []PeerLink
}

func wifiInfoDoc(signal string) string {
	return `<networkInfo><interfaces><interface type="WIFI_INTERFACE" ipAddress="10.0.0.9" state="NETWORK_WIFI_CONNECTED" signal="` + signal + `"/></interfaces></networkInfo>`
}

const wifiCableDoc = `<networkInfo><interfaces><interface type="WIFI_INTERFACE" state="NETWORK_WIFI_DISCONNECTED"/>` +
	`<interface type="ETHERNET_INTERFACE" ipAddress="10.0.0.9" state="NETWORK_ETHERNET_CONNECTED"/></interfaces></networkInfo>`

func newWifiRig(t *testing.T) *wifiRig {
	t.Helper()
	rig := &wifiRig{docs: map[string]string{}, asked: map[string]int{}}
	s := &Server{boxHost: "127.0.0.1"}
	s.cachedPeersFn = func() []PeerLink { return rig.peers }
	s.peersFn = func(context.Context) []PeerLink {
		t.Error("/api/wifi must not browse for speakers")
		return nil
	}
	s.wifiDocFn = func(_ context.Context, u string) ([]byte, error) {
		rig.mu.Lock()
		defer rig.mu.Unlock()
		rig.asked[u]++
		if d, ok := rig.docs[u]; ok {
			return []byte(d), nil
		}
		return nil, errors.New("no answer")
	}
	rig.s = s
	return rig
}

func (rig *wifiRig) peer(name, ip, deviceID string, reachable bool) {
	rig.peers = append(rig.peers, PeerLink{Name: name, IP: ip, DeviceID: deviceID, URL: "http://" + ip + ":8888/", Reachable: reachable})
}

func (rig *wifiRig) reads() int {
	rig.mu.Lock()
	defer rig.mu.Unlock()
	n := 0
	for _, c := range rig.asked {
		n += c
	}
	return n
}

// age moves every cached reading into the past.
func (rig *wifiRig) age(d time.Duration) {
	rig.s.wifiPeersMu.Lock()
	defer rig.s.wifiPeersMu.Unlock()
	for k, r := range rig.s.wifiPeers {
		r.at, r.got, r.agentAt = r.at.Add(-d), r.got.Add(-d), r.agentAt.Add(-d)
		rig.s.wifiPeers[k] = r
	}
}

type wifiAnswerDoc struct {
	Self  map[string]string            `json:"self"`
	Peers map[string]map[string]string `json:"peers"`
}

func (rig *wifiRig) get(t *testing.T, target string) wifiAnswerDoc {
	t.Helper()
	w := httptest.NewRecorder()
	rig.s.handleWifi(w, httptest.NewRequest(http.MethodGet, target, nil))
	if w.Code != http.StatusOK {
		t.Fatalf("GET %s: %d %s", target, w.Code, w.Body)
	}
	var out wifiAnswerDoc
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestWifiAnswersSelfAndPeers(t *testing.T) {
	rig := newWifiRig(t)
	rig.docs["http://127.0.0.1:8090/networkInfo"] = wifiInfoDoc("GOOD_SIGNAL")
	rig.peer("Kitchen", "10.0.0.2", "A2", true)
	rig.docs["http://10.0.0.2:8090/networkInfo"] = wifiInfoDoc("POOR_SIGNAL")
	rig.docs["http://10.0.0.2:8888/api/agent/version"] = `{"version":"1.0","wifiSignal":"EXCELLENT_SIGNAL"}` // its idle readings: fine (#1587)
	rig.peer("Hall", "10.0.0.3", "A3", true)
	rig.docs["http://10.0.0.3:8090/networkInfo"] = wifiCableDoc
	rig.peer("Bath", "10.0.0.4", "A4", true)
	rig.docs["http://10.0.0.4:8090/networkInfo"] = wifiInfoDoc("GOOD_SIGNAL")
	rig.docs["http://10.0.0.4:17008/api/agent/version"] = `{"wifiSignal":"UNKNOWN_SIGNAL"}`
	rig.peer("Attic", "10.0.0.5", "A5", true)
	rig.docs["http://10.0.0.5:8090/networkInfo"] = wifiInfoDoc("POOR_SIGNAL")
	rig.docs["http://10.0.0.5:8888/api/agent/version"] = `{"version":"0.9"}` // an older agent: the firmware's class
	rig.peer("Off", "10.0.0.6", "A6", false)
	rig.peer("Silent", "10.0.0.7", "A7", true)
	rig.peer("Stale", "10.0.0.8", "A8", true)
	rig.docs["http://10.0.0.8:8090/networkInfo"] = wifiInfoDoc("INVALID_SIGNAL")

	got := rig.get(t, "/api/wifi")
	if got.Self["signal"] != "GOOD_SIGNAL" || got.Self["link"] != "wifi" {
		t.Errorf("self = %v", got.Self)
	}
	want := map[string][2]string{
		"10.0.0.2": {"EXCELLENT_SIGNAL", "wifi"},
		"10.0.0.3": {"", "wired"},
		"10.0.0.5": {"POOR_SIGNAL", "wifi"},
	}
	if len(got.Peers) != len(want) {
		t.Errorf("peers = %v, want only the known ones", got.Peers)
	}
	for ip, w := range want {
		if p := got.Peers[ip]; p["signal"] != w[0] || p["link"] != w[1] {
			t.Errorf("%s = %v, want %v", ip, p, w)
		}
	}
	for u := range rig.asked {
		if strings.Contains(u, "10.0.0.6") {
			t.Errorf("a speaker that is off was asked: %s", u)
		}
	}

	// A second request inside the five minutes asks nobody.
	before := rig.reads()
	rig.get(t, "/api/wifi")
	if rig.reads() != before {
		t.Errorf("asked again: %v", rig.asked)
	}
}

// The agent's own class for this speaker applies at answer time.
func TestWifiSelfUsesTheAgentsClass(t *testing.T) {
	rig := newWifiRig(t)
	rig.docs["http://127.0.0.1:8090/networkInfo"] = wifiInfoDoc("POOR_SIGNAL")
	now := time.Now()
	rig.s.wifiQ.known = true
	for i := 5; i > 0; i-- {
		rig.s.wifiQ.note(now.Add(-time.Duration(i)*time.Minute), -45)
	}
	if got := rig.get(t, "/api/wifi"); got.Self["signal"] != "EXCELLENT_SIGNAL" {
		t.Errorf("self = %v, want the class of the idle readings", got.Self)
	}
}

// Two SoundTouch 10s reach each other's firmware but not each other's agent:
// a weak reading counts only while the speaker is known not to play.
func TestWifiWeakWithoutTheAgentNeedsAnIdleSpeaker(t *testing.T) {
	rig := newWifiRig(t)
	rig.peer("Kitchen", "10.0.0.2", "A2", true)
	rig.docs["http://10.0.0.2:8090/networkInfo"] = wifiInfoDoc("POOR_SIGNAL")
	rig.docs["http://10.0.0.2:8090/now_playing"] = `<nowPlaying deviceID="A2" source="STANDBY"/>`
	if got := rig.get(t, "/api/wifi"); got.Peers["10.0.0.2"]["signal"] != "POOR_SIGNAL" {
		t.Errorf("idle: %v, want weak", got.Peers)
	}

	playing := newWifiRig(t)
	playing.peers = rig.peers
	playing.docs["http://10.0.0.2:8090/networkInfo"] = wifiInfoDoc("GOOD_SIGNAL")
	playing.get(t, "/api/wifi")
	playing.age(wifiPeerMaxAge + time.Second)
	playing.docs["http://10.0.0.2:8090/networkInfo"] = wifiInfoDoc("POOR_SIGNAL")
	playing.docs["http://10.0.0.2:8090/now_playing"] = `<nowPlaying deviceID="A2" source="UPNP"><playStatus>PLAY_STATE</playStatus></nowPlaying>`
	if got := playing.get(t, "/api/wifi"); got.Peers["10.0.0.2"]["signal"] != "GOOD_SIGNAL" {
		t.Errorf("playing: %v, want the last good reading", got.Peers)
	}
	playing.age(wifiPeerKeep)
	if got := playing.get(t, "/api/wifi"); len(got.Peers) != 0 {
		t.Errorf("playing for long: %v, want nothing", got.Peers)
	}
}

func TestWifiKeepsTheLastGoodReadingForAWhile(t *testing.T) {
	rig := newWifiRig(t)
	rig.peer("Kitchen", "10.0.0.2", "A2", true)
	const doc = "http://10.0.0.2:8090/networkInfo"
	rig.docs[doc] = wifiInfoDoc("MARGINAL_SIGNAL")
	rig.get(t, "/api/wifi")
	delete(rig.docs, doc)

	rig.age(wifiPeerMaxAge + time.Second)
	if got := rig.get(t, "/api/wifi"); got.Peers["10.0.0.2"]["signal"] != "MARGINAL_SIGNAL" {
		t.Errorf("one failed read: %v", got.Peers)
	}
	if rig.asked[doc] != 2 {
		t.Errorf("asked %d times, want 2", rig.asked[doc])
	}
	rig.age(wifiPeerKeep - wifiPeerMaxAge)
	if got := rig.get(t, "/api/wifi"); len(got.Peers) != 0 {
		t.Errorf("after 15 minutes: %v, want nothing", got.Peers)
	}
}

// Another speaker on the same address does not inherit the reading.
func TestWifiReadingFollowsTheSpeakerNotTheAddress(t *testing.T) {
	rig := newWifiRig(t)
	rig.peer("Kitchen", "10.0.0.2", "A2", true)
	rig.docs["http://10.0.0.2:8090/networkInfo"] = wifiInfoDoc("GOOD_SIGNAL")
	rig.get(t, "/api/wifi")
	rig.peers[0].DeviceID = "B2"
	delete(rig.docs, "http://10.0.0.2:8090/networkInfo")
	if got := rig.get(t, "/api/wifi"); len(got.Peers) != 0 {
		t.Errorf("peers = %v", got.Peers)
	}
}

// Nothing in the request names a speaker to ask, and only LAN addresses of
// the peer list are asked at all.
func TestWifiAsksOnlyThePeerList(t *testing.T) {
	rig := newWifiRig(t)
	rig.peer("Kitchen", "10.0.0.2", "A2", true)
	rig.peer("Public", "192.0.2.7", "A7", true)
	rig.peer("Loop", "127.0.0.1", "A8", true)
	rig.get(t, "/api/wifi?host=10.0.0.99&ip=10.0.0.99&peer=http://10.0.0.99:8090/")
	for u := range rig.asked {
		p, err := url.Parse(u)
		if err != nil {
			t.Fatal(err)
		}
		switch p.Host {
		case "127.0.0.1:8090", "10.0.0.2:8090", "10.0.0.2:8888", "10.0.0.2:17008":
		default:
			t.Errorf("asked %s", u)
		}
	}
	w := httptest.NewRecorder()
	rig.s.handleWifi(w, httptest.NewRequest(http.MethodPost, "/api/wifi", strings.NewReader(`{"host":"10.0.0.99"}`)))
	if w.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST: %d", w.Code)
	}
}

// Several pages at once cost one round, and no more than wifiPeerParallel
// speakers are asked side by side.
func TestWifiOneRoundAtATimeAndBounded(t *testing.T) {
	rig := newWifiRig(t)
	for i := range 20 {
		rig.peer("P", "10.0.1."+string(rune('0'+i/10))+string(rune('0'+i%10)), "", true)
	}
	rig.peers = rig.peers[10:] // 10.0.1.10 to 10.0.1.19
	var mu sync.Mutex
	infoReads, now, peak := 0, 0, 0
	rig.s.wifiDocFn = func(_ context.Context, u string) ([]byte, error) {
		if !strings.HasSuffix(u, "/networkInfo") {
			return []byte(`{}`), nil
		}
		mu.Lock()
		infoReads++
		now++
		peak = max(peak, now)
		mu.Unlock()
		time.Sleep(10 * time.Millisecond)
		mu.Lock()
		now--
		mu.Unlock()
		return []byte(wifiInfoDoc("GOOD_SIGNAL")), nil
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			w := httptest.NewRecorder()
			rig.s.handleWifi(w, httptest.NewRequest(http.MethodGet, "/api/wifi", nil))
			if n := strings.Count(w.Body.String(), "GOOD_SIGNAL"); n != 11 {
				t.Errorf("%d speakers answered, want 11", n)
			}
		})
	}
	wg.Wait()
	if infoReads != 11 {
		t.Errorf("%d reads for four pages, want 11", infoReads)
	}
	if peak > wifiPeerParallel {
		t.Errorf("%d speakers asked at once, want at most %d", peak, wifiPeerParallel)
	}
}
