package main

import (
	"context"
	"errors"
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
	}{
		{"wpa speaker on Wi-Fi", netInfoWpaWifi, "GOOD_SIGNAL", "wifi"},
		{"wpa speaker on a cable", netInfoWpaCable, "", "wired"},
		// eth0 is the Wi-Fi chip here, or a cable: nobody can tell.
		{"coprocessor without a signal", netInfoCoprocessor, "", ""},
		{"coprocessor with a signal", `<networkInfo><interfaces><interface type="ETHERNET_INTERFACE" ipAddress="192.0.2.12" state="NETWORK_ETHERNET_CONNECTED" signal="poor_signal"/></interfaces></networkInfo>`, "POOR_SIGNAL", "wifi"},
		{"not connected", `<networkInfo><interfaces><interface type="WIFI_INTERFACE" state="NETWORK_WIFI_DISCONNECTED" signal="GOOD_SIGNAL"/></interfaces></networkInfo>`, "", ""},
		{"garbage", `not xml`, "", ""},
	}
	for _, c := range cases {
		sig, link := parseWifiLink([]byte(c.body))
		if sig != c.signal || link != c.link {
			t.Errorf("%s: got (%q, %q), want (%q, %q)", c.name, sig, link, c.signal, c.link)
		}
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
	a.wifiFetchFn = func(_ context.Context, host string) ([]byte, error) {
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
