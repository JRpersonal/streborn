// Package netstats reads the speaker firmware's :8090 /netStats document: the
// one place where a coprocessor speaker (scm SoundTouch 20, SoundTouch 30,
// Portable) says that its link is Wi-Fi and how good the signal is. It lives
// outside internal/ because the desktop app is its own Go module and reads the
// same document for its speaker list.
//
// Why it exists: on those speakers the Wi-Fi radio sits on a separate chip
// that the main processor sees as a network cable (eth0), so /networkInfo
// reports ETHERNET_INTERFACE / NETWORK_ETHERNET_CONNECTED with no signal at
// all, and nothing in it tells the Wi-Fi chip from a real cable. /netStats
// answers both questions. Measured on FW 27.0.6, 2026-12-06, on an ST30 (mojo)
// and two Portables (taigan), all three on Wi-Fi:
//
//	<network-data><devices><device deviceID="..."><interfaces><interface>
//	  <name>eth0</name><mac-addr>...</mac-addr>
//	  <bindings><ipv4address>192.0.2.21</ipv4address></bindings>
//	  <running>true</running><kind>Wireless</kind><ssid>HomeNet</ssid>
//	  <rssi>Excellent</rssi><frequencyKHz>0</frequencyKHz>
//	</interface></interfaces></device></devices></network-data>
//
// The reading is live: one Portable answered Marginal and then Good on reads a
// few seconds apart, while the gabbo connectionState snapshot still held what
// it had at the last connection change. It answers in 30 to 70 ms, so it is a
// stored value, not a scan, and asking for it disturbs nothing.
//
// The rssi words are the firmware's own classes, the same ones /networkInfo
// carries as EXCELLENT_SIGNAL and so on: four SoundTouch 10s (wpa chassis)
// reported Excellent/EXCELLENT_SIGNAL and Poor/POOR_SIGNAL pairwise in the two
// documents in the same minute. The kind is "Wireless" on Wi-Fi; the reference
// client library (thlucas1/bosesoundtouchapi) documents "Wired" for a cable,
// which no STR speaker has shown yet, so anything else counts as unknown.
package netstats

import (
	"encoding/xml"
	"strings"
)

// Interface is one <interface> of /netStats.
type Interface struct {
	Name         string   `xml:"name"`
	MAC          string   `xml:"mac-addr"`
	IPs          []string `xml:"bindings>ipv4address"`
	Running      bool     `xml:"running"`
	Kind         string   `xml:"kind"`
	SSID         string   `xml:"ssid"`
	RSSI         string   `xml:"rssi"`
	FrequencyKHz int      `xml:"frequencyKHz"`
}

// Doc is the /netStats document, reduced to its interfaces.
type Doc struct {
	XMLName    xml.Name    `xml:"network-data"`
	Interfaces []Interface `xml:"devices>device>interfaces>interface"`
}

// Parse reads a /netStats body.
func Parse(body []byte) (Doc, error) {
	var d Doc
	err := xml.Unmarshal(body, &d)
	return d, err
}

// Link kinds, in the words the desktop app's speaker list uses.
const (
	LinkWiFi  = "wifi"
	LinkWired = "wired"
)

// Link maps the firmware's kind to LinkWiFi, LinkWired or "" (unknown).
func (i Interface) Link() string {
	switch strings.ToLower(strings.TrimSpace(i.Kind)) {
	case "wireless", "wifi", "wi-fi", "wlan":
		return LinkWiFi
	case "wired", "ethernet":
		return LinkWired
	}
	return ""
}

// Signal maps the firmware's rssi word to its signal class
// (EXCELLENT_SIGNAL, GOOD_SIGNAL, MARGINAL_SIGNAL, POOR_SIGNAL), "" for
// anything else. Only a Wi-Fi interface has one.
func (i Interface) Signal() string {
	if i.Link() != LinkWiFi {
		return ""
	}
	w := strings.ToUpper(strings.TrimSpace(i.RSSI))
	w = strings.TrimSuffix(w, "_SIGNAL")
	switch w {
	case "EXCELLENT", "GOOD", "MARGINAL", "POOR":
		return w + "_SIGNAL"
	}
	return ""
}

// HasIP reports whether ip is one of the interface's addresses.
func (i Interface) HasIP(ip string) bool {
	ip = strings.TrimSpace(ip)
	if ip == "" {
		return false
	}
	for _, a := range i.IPs {
		if strings.TrimSpace(a) == ip {
			return true
		}
	}
	return false
}

// Pick returns the running interface that carries ip. With ip empty it
// returns the only running interface that has an address. ok is false when
// that is not one clear interface: better no reading than another
// interface's.
func (d Doc) Pick(ip string) (Interface, bool) {
	ip = strings.TrimSpace(ip)
	var withAddr []Interface
	for _, i := range d.Interfaces {
		if !i.Running {
			continue
		}
		if ip != "" {
			if i.HasIP(ip) {
				return i, true
			}
			continue
		}
		for _, a := range i.IPs {
			if strings.TrimSpace(a) != "" {
				withAddr = append(withAddr, i)
				break
			}
		}
	}
	if len(withAddr) == 1 {
		return withAddr[0], true
	}
	return Interface{}, false
}
