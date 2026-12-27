package wifilink

import (
	"context"
	"errors"
	"testing"
)

// Shapes of /networkInfo the speakers answer, reduced to what ParseNetworkInfo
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

func TestParseNetworkInfo(t *testing.T) {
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
		sig, link, ip := ParseNetworkInfo([]byte(c.body))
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

func TestApplyAgentClass(t *testing.T) {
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
		if got := ApplyAgentClass(c.firmware, c.link, c.agent); got != c.want {
			t.Errorf("ApplyAgentClass(%q, %q, %q) = %q, want %q", c.firmware, c.link, c.agent, got, c.want)
		}
	}
}

// Read asks /netStats only for the coprocessor shape, and a failed document is
// an error, not an unknown link.
func TestRead(t *testing.T) {
	stats := netStatsBody("192.0.2.12", "Wireless", "Good")
	cases := []struct {
		name, info, stats, signal, link string
		asks                            int
		fails                           bool
	}{
		{"wpa speaker", netInfoWpaWifi, "", "GOOD_SIGNAL", "wifi", 1, false},
		{"cable", netInfoWpaCable, "", "", "wired", 1, false},
		{"coprocessor", netInfoCoprocessor, stats, "GOOD_SIGNAL", "wifi", 2, false},
		{"coprocessor on a cable", netInfoCoprocessor, netStatsBody("192.0.2.12", "Wired", ""), "", "wired", 2, false},
		{"coprocessor, no netStats", netInfoCoprocessor, "", "", "", 2, true},
		{"silent", "", "", "", "", 1, true},
	}
	for _, c := range cases {
		asks := 0
		sig, link, err := Read(context.Background(), func(_ context.Context, path string) ([]byte, error) {
			asks++
			body := c.info
			if path == "/netStats" {
				body = c.stats
			}
			if body == "" {
				return nil, errors.New("no answer")
			}
			return []byte(body), nil
		})
		if sig != c.signal || link != c.link || asks != c.asks || (err != nil) != c.fails {
			t.Errorf("%s: got (%q, %q, %v) in %d reads", c.name, sig, link, err, asks)
		}
	}
}
