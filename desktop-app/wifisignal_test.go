package main

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

// Shapes of /networkInfo the speakers answer, reduced to what parseWifiLink
// reads. Addresses are documentation placeholders.
const (
	netInfoWpaWifi = `<networkInfo wifiProfileCount="1"><interfaces>` +
		`<interface type="WIFI_INTERFACE" name="wlan0" macAddress="AABBCCDDEEFF" ipAddress="192.0.2.10" ssid="MyNet" frequencyKHz="2437000" state="NETWORK_WIFI_CONNECTED" signal="GOOD_SIGNAL" mode="STATION"/>` +
		`<interface type="WIFI_INTERFACE" name="wlan1" macAddress="AABBCCDDEEF0" state="NETWORK_WIFI_DISCONNECTED"/>` +
		`</interfaces></networkInfo>`
	netInfoWpaCable = `<networkInfo wifiProfileCount="1"><interfaces>` +
		`<interface type="WIFI_INTERFACE" name="wlan0" macAddress="AABBCCDDEEFF" state="NETWORK_WIFI_DISCONNECTED"/>` +
		`<interface type="ETHERNET_INTERFACE" name="eth0" macAddress="AABBCCDDEEF1" ipAddress="192.0.2.11" state="NETWORK_ETHERNET_CONNECTED"/>` +
		`</interfaces></networkInfo>`
	netInfoCoprocessor = `<networkInfo wifiProfileCount="1"><interfaces>` +
		`<interface type="ETHERNET_INTERFACE" name="eth0" macAddress="AABBCCDDEEFF" ipAddress="192.0.2.12" state="NETWORK_ETHERNET_CONNECTED"/>` +
		`</interfaces></networkInfo>`
)

func TestParseWifiLink(t *testing.T) {
	cases := []struct {
		name, body, signal, link string
		coprocIP                 string
	}{
		{"wpa speaker on Wi-Fi", netInfoWpaWifi, "GOOD_SIGNAL", "wifi", ""},
		{"wpa speaker on a cable", netInfoWpaCable, "", "wired", ""},
		// eth0 is the Wi-Fi chip here, or a cable: /networkInfo cannot tell,
		// so the caller goes on to /netStats for this address.
		{"coprocessor without a signal", netInfoCoprocessor, "", "", "192.0.2.12"},
		{"coprocessor with a signal", `<networkInfo><interfaces><interface type="ETHERNET_INTERFACE" ipAddress="192.0.2.12" state="NETWORK_ETHERNET_CONNECTED" signal="poor_signal"/></interfaces></networkInfo>`, "POOR_SIGNAL", "wifi", ""},
		{"not connected", `<networkInfo><interfaces><interface type="WIFI_INTERFACE" state="NETWORK_WIFI_DISCONNECTED" signal="GOOD_SIGNAL"/></interfaces></networkInfo>`, "", "", ""},
		{"garbage", `not xml`, "", "", ""},
	}
	for _, c := range cases {
		sig, link, ip := parseWifiLink([]byte(c.body))
		if sig != c.signal || link != c.link || ip != c.coprocIP {
			t.Errorf("%s: got (%q, %q, %q), want (%q, %q, %q)", c.name, sig, link, ip, c.signal, c.link, c.coprocIP)
		}
	}
}

// /netStats in the shape an ST30 and two Portables answered (FW 27.0.6).
func netStatsBody(ip, kind, rssi string) string {
	return `<?xml version="1.0" encoding="UTF-8" ?><network-data><devices><device deviceID="AABBCCDDEEFF">` +
		`<deviceSerialNumber>serial-here</deviceSerialNumber><interfaces><interface><name>eth0</name>` +
		`<mac-addr>AABBCCDDEEFF</mac-addr><bindings><ipv4address>` + ip + `</ipv4address></bindings>` +
		`<running>true</running><kind>` + kind + `</kind><ssid>HomeNet</ssid><rssi>` + rssi + `</rssi>` +
		`<frequencyKHz>0</frequencyKHz></interface></interfaces></device></devices></network-data>`
}

// A coprocessor speaker (ST30, Portable, scm ST20): /networkInfo says only
// "eth0 connected", /netStats says Wi-Fi or cable and the signal. Only that
// shape costs the second read, and anything unsure stays unknown.
func TestAnnotateWifiSignalCoprocessorAsksNetStats(t *testing.T) {
	var mu sync.Mutex
	asked := map[string]int{}
	stats := map[string]string{
		"192.0.2.12": netStatsBody("192.0.2.12", "Wireless", "Good"),
		"192.0.2.13": netStatsBody("192.0.2.13", "Wired", ""),
		"192.0.2.14": netStatsBody("192.0.2.14", "Bridge", "Good"),
		"192.0.2.15": netStatsBody("192.0.2.99", "Wireless", "Good"),
		"192.0.2.16": "", // /netStats fails
	}
	a := &App{}
	a.wifiFetchFn = func(_ context.Context, host, path string) ([]byte, error) {
		mu.Lock()
		defer mu.Unlock()
		asked[host+path]++
		switch {
		case path == "/networkInfo" && host == "192.0.2.10":
			return []byte(netInfoWpaWifi), nil
		case path == "/networkInfo":
			return []byte(strings.ReplaceAll(netInfoCoprocessor, "192.0.2.12", host)), nil
		case path == "/netStats" && stats[host] != "":
			return []byte(stats[host]), nil
		}
		return nil, errors.New("HTTP 404")
	}
	boxes := []BoxInfo{{Host: "192.0.2.10"}, {Host: "192.0.2.12"}, {Host: "192.0.2.13"}, {Host: "192.0.2.14"}, {Host: "192.0.2.15"}, {Host: "192.0.2.16"}}
	a.annotateWifiSignal(context.Background(), boxes)
	want := map[string][2]string{
		"192.0.2.10": {"GOOD_SIGNAL", "wifi"},
		"192.0.2.12": {"GOOD_SIGNAL", "wifi"}, // the Wi-Fi chip: arcs
		"192.0.2.13": {"", "wired"},           // a real cable: the plug
		"192.0.2.14": {"", ""},                // unknown kind: nothing
		"192.0.2.15": {"", ""},                // another address: nothing
		"192.0.2.16": {"", ""},                // no /netStats: nothing
	}
	for _, b := range boxes {
		if got := [2]string{b.WifiSignal, b.WifiLink}; got != want[b.Host] {
			t.Errorf("%s: got %v, want %v", b.Host, got, want[b.Host])
		}
	}
	if asked["192.0.2.10/netStats"] != 0 {
		t.Error("a wpa speaker that names its signal was asked for /netStats")
	}
	if asked["192.0.2.12/netStats"] != 1 {
		t.Errorf("the coprocessor speaker was not asked for /netStats once: %v", asked)
	}
	// Cached with the rest: a second refresh asks nobody.
	reads := func() int {
		n := 0
		for _, c := range asked {
			n += c
		}
		return n
	}
	before := reads()
	a.annotateWifiSignal(context.Background(), boxes)
	if reads() != before {
		t.Errorf("a refresh inside wifiReadMaxAge asked again: %v", asked)
	}
	if boxes[1].WifiSignal != "GOOD_SIGNAL" || boxes[1].WifiLink != "wifi" {
		t.Errorf("cached coprocessor reading lost: (%q, %q)", boxes[1].WifiSignal, boxes[1].WifiLink)
	}
}

// The reading is cached: a second refresh inside wifiReadMaxAge asks no
// speaker again, an offline or unreachable one is never asked, and a failed
// re-read keeps the last good reading for a while instead of blinking it away.
func TestAnnotateWifiSignalCachesAndSkips(t *testing.T) {
	var mu sync.Mutex
	asked := map[string]int{}
	fail := false
	a := &App{}
	a.wifiFetchFn = func(_ context.Context, host, _ string) ([]byte, error) {
		mu.Lock()
		defer mu.Unlock()
		asked[host]++
		if fail {
			return nil, errors.New("busy")
		}
		return []byte(netInfoWpaWifi), nil
	}
	list := func() []BoxInfo {
		return []BoxInfo{
			{Host: "192.0.2.10"},
			{Host: "192.0.2.20", Offline: true},
			{Host: "192.0.2.21", Unreachable: true},
			{Host: "192.0.2.22", OTAPending: true},
		}
	}
	first := list()
	a.annotateWifiSignal(context.Background(), first)
	if first[0].WifiSignal != "GOOD_SIGNAL" || first[0].WifiLink != "wifi" {
		t.Fatalf("first read: got (%q, %q)", first[0].WifiSignal, first[0].WifiLink)
	}
	for _, b := range first[1:] {
		if b.WifiSignal != "" || b.WifiLink != "" {
			t.Errorf("%s was annotated although it is not to be asked", b.Host)
		}
	}
	second := list()
	a.annotateWifiSignal(context.Background(), second)
	if second[0].WifiSignal != "GOOD_SIGNAL" {
		t.Fatalf("cached read lost: %q", second[0].WifiSignal)
	}
	if asked["192.0.2.10"] != 1 || len(asked) != 1 {
		t.Fatalf("asked %v, want one read of 192.0.2.10 only", asked)
	}

	// Age the reading past wifiReadMaxAge and let the speaker fail once: the
	// last good reading stays.
	a.wifiMu.Lock()
	r := a.wifiReads["192.0.2.10"]
	r.at = r.at.Add(-wifiReadMaxAge - time.Second)
	a.wifiReads["192.0.2.10"] = r
	a.wifiMu.Unlock()
	fail = true
	third := list()
	a.annotateWifiSignal(context.Background(), third)
	if asked["192.0.2.10"] != 2 {
		t.Fatalf("stale reading not re-read: asked %v", asked)
	}
	if third[0].WifiSignal != "GOOD_SIGNAL" {
		t.Fatalf("a failed re-read dropped the last good reading: %q", third[0].WifiSignal)
	}

	// Past wifiReadKeep without a good read, the symbol goes.
	a.wifiMu.Lock()
	r = a.wifiReads["192.0.2.10"]
	r.at = r.at.Add(-wifiReadMaxAge - time.Second)
	r.got = r.got.Add(-wifiReadKeep - time.Second)
	a.wifiReads["192.0.2.10"] = r
	a.wifiMu.Unlock()
	fourth := list()
	a.annotateWifiSignal(context.Background(), fourth)
	if fourth[0].WifiSignal != "" || fourth[0].WifiLink != "" {
		t.Fatalf("a reading older than wifiReadKeep survived: (%q, %q)", fourth[0].WifiSignal, fourth[0].WifiLink)
	}
}

func TestAgentWifiOverride(t *testing.T) {
	cases := []struct {
		firmware, link, agent, want string
	}{
		{"POOR_SIGNAL", "wifi", "EXCELLENT_SIGNAL", "EXCELLENT_SIGNAL"}, // #1587: playing ST10
		{"POOR_SIGNAL", "wifi", "UNKNOWN_SIGNAL", ""},                   // agent cannot tell: draw nothing
		{"GOOD_SIGNAL", "wifi", "POOR_SIGNAL", "POOR_SIGNAL"},           // weak in standby too
		{"POOR_SIGNAL", "wifi", "", "POOR_SIGNAL"},                      // older agent: firmware's
		{"", "wired", "GOOD_SIGNAL", ""},                                // a cable stays a cable
		{"", "", "GOOD_SIGNAL", ""},                                     // link unknown: nothing
	}
	for _, c := range cases {
		if got := agentWifiOverride(c.firmware, c.link, c.agent); got != c.want {
			t.Errorf("agentWifiOverride(%q, %q, %q) = %q, want %q", c.firmware, c.link, c.agent, got, c.want)
		}
	}
}

// The agent's class wins over the firmware's on a Wi-Fi speaker, and is kept
// across a cycle whose record carries none (no agent probe this time) until
// wifiReadKeep is up.
func TestAnnotateWifiSignalPrefersTheAgentsClass(t *testing.T) {
	poor := strings.ReplaceAll(netInfoWpaWifi, `signal="GOOD_SIGNAL"`, `signal="POOR_SIGNAL"`)
	a := &App{}
	a.wifiFetchFn = func(context.Context, string, string) ([]byte, error) { return []byte(poor), nil }

	first := []BoxInfo{{Host: "192.0.2.10", AgentWifiSignal: "EXCELLENT_SIGNAL"}}
	a.annotateWifiSignal(context.Background(), first)
	if first[0].WifiSignal != "EXCELLENT_SIGNAL" || first[0].WifiLink != "wifi" {
		t.Fatalf("first: got (%q, %q), want the agent's EXCELLENT_SIGNAL on wifi", first[0].WifiSignal, first[0].WifiLink)
	}
	second := []BoxInfo{{Host: "192.0.2.10"}}
	a.annotateWifiSignal(context.Background(), second)
	if second[0].WifiSignal != "EXCELLENT_SIGNAL" {
		t.Fatalf("a cycle without the agent's class flipped back to %q", second[0].WifiSignal)
	}
	// Age the agent's class past wifiReadKeep and the firmware reading past
	// wifiReadMaxAge: the firmware's class is all there is.
	a.wifiMu.Lock()
	r := a.wifiReads["192.0.2.10"]
	r.agentAt = r.agentAt.Add(-wifiReadKeep - time.Second)
	r.at = r.at.Add(-wifiReadMaxAge - time.Second)
	a.wifiReads["192.0.2.10"] = r
	a.wifiMu.Unlock()
	third := []BoxInfo{{Host: "192.0.2.10"}}
	a.annotateWifiSignal(context.Background(), third)
	if third[0].WifiSignal != "POOR_SIGNAL" {
		t.Fatalf("an expired agent class still won: %q", third[0].WifiSignal)
	}
	// And a fresh re-read keeps a fresh agent class.
	fourth := []BoxInfo{{Host: "192.0.2.10", AgentWifiSignal: "UNKNOWN_SIGNAL"}}
	a.wifiMu.Lock()
	r = a.wifiReads["192.0.2.10"]
	r.at = r.at.Add(-wifiReadMaxAge - time.Second)
	a.wifiReads["192.0.2.10"] = r
	a.wifiMu.Unlock()
	a.annotateWifiSignal(context.Background(), fourth)
	if fourth[0].WifiSignal != "" || fourth[0].WifiLink != "wifi" {
		t.Fatalf("UNKNOWN_SIGNAL: got (%q, %q), want no class on wifi", fourth[0].WifiSignal, fourth[0].WifiLink)
	}
}
