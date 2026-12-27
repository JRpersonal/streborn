// Package wifilink reads what a SoundTouch speaker's own firmware says about
// its network link: Wi-Fi with a signal class, a network cable, or nothing it
// can say for certain.
//
// It is shared by the desktop app's speaker list (desktop-app/wifisignal.go)
// and the agent's /api/wifi for the phone page (internal/webui/wifipeers.go),
// so both draw the same symbol from the same reading. It sits at the top level
// because the desktop app is its own module and cannot import internal/.
//
// The first document is :8090 /networkInfo. A coprocessor speaker (scm
// SoundTouch 20, SoundTouch 30, Portable) presents its Wi-Fi chip there as an
// ETHERNET interface without a signal, which on its own could as well be a
// cable. For exactly that shape Read goes on to /netStats, which names the
// link and carries the live signal word (package netstats).
package wifilink

import (
	"context"
	"encoding/xml"
	"strings"

	"github.com/JRpersonal/streborn/netstats"
)

// The link kinds. An empty link is "unknown", and nothing is drawn for it.
const (
	LinkWifi  = "wifi"
	LinkWired = "wired"
)

// AgentUnknown is a speaker agent's "I have readings, but none I can stand
// behind" (version envelope wifiSignal, internal/webui/wifiquality.go).
const AgentUnknown = "UNKNOWN_SIGNAL"

// Fetch reads one of the speaker's :8090 documents by its path.
type Fetch func(ctx context.Context, path string) ([]byte, error)

// Read takes one reading of a speaker: /networkInfo, and on the coprocessor
// shape /netStats after it. An error means no reading this time; an unknown
// link is an answer, not an error.
func Read(ctx context.Context, fetch Fetch) (signal, link string, err error) {
	body, err := fetch(ctx, "/networkInfo")
	if err != nil {
		return "", "", err
	}
	signal, link, coprocIP := ParseNetworkInfo(body)
	if coprocIP == "" {
		return signal, link, nil
	}
	stats, err := fetch(ctx, "/netStats")
	if err != nil {
		return "", "", err
	}
	signal, link = ParseNetStats(stats, coprocIP)
	return signal, link, nil
}

// ApplyAgentClass is the class to draw: the agent's where the firmware says
// the speaker is on Wi-Fi and the agent has one, else the firmware's. The
// firmware of a SoundTouch 10 reads its own signal as garbage while it plays
// (discussion #1587); the agent's class comes from its idle readings.
func ApplyAgentClass(firmware, link, agent string) string {
	if link != LinkWifi || agent == "" {
		return firmware
	}
	if agent == AgentUnknown {
		return ""
	}
	return agent
}

// ParseNetworkInfo reads a /networkInfo document into the signal class and the
// link kind, with the rules of the desktop app's netview.js networkView:
//
//   - a connected WIFI_INTERFACE: "wifi" and its signal;
//   - else a connected ETHERNET_INTERFACE with an address on a speaker that
//     also lists a WIFI_INTERFACE (a real radio beside the cable): "wired";
//   - else a connected ETHERNET_INTERFACE alone (a coprocessor's Wi-Fi chip
//     presented as eth0): "wifi" when it carries a signal; otherwise unknown
//     here, and coprocIP is its address, so the caller can ask /netStats;
//   - else unknown.
func ParseNetworkInfo(body []byte) (signal, link, coprocIP string) {
	var raw struct {
		Interfaces []struct {
			Type   string `xml:"type,attr"`
			IP     string `xml:"ipAddress,attr"`
			State  string `xml:"state,attr"`
			Signal string `xml:"signal,attr"`
		} `xml:"interfaces>interface"`
	}
	if err := xml.Unmarshal(body, &raw); err != nil {
		return "", "", ""
	}
	hasRadio := false
	for _, i := range raw.Interfaces {
		if i.Type == "WIFI_INTERFACE" {
			hasRadio = true
		}
	}
	for _, i := range raw.Interfaces {
		if i.Type == "WIFI_INTERFACE" && interfaceUp(i.State) {
			return strings.ToUpper(strings.TrimSpace(i.Signal)), LinkWifi, ""
		}
	}
	for _, i := range raw.Interfaces {
		ip := strings.TrimSpace(i.IP)
		if strings.TrimSpace(i.State) != "NETWORK_ETHERNET_CONNECTED" || ip == "" {
			continue
		}
		if hasRadio {
			return "", LinkWired, ""
		}
		if sig := strings.ToUpper(strings.TrimSpace(i.Signal)); sig != "" {
			return sig, LinkWifi, ""
		}
		return "", "", ip
	}
	return "", "", ""
}

// ParseNetStats reads a /netStats document for the interface at ip into the
// signal class and the link kind: "wifi" with its class, "wired", or unknown
// when the document does not clearly name that interface's link.
func ParseNetStats(body []byte, ip string) (signal, link string) {
	d, err := netstats.Parse(body)
	if err != nil {
		return "", ""
	}
	st, ok := d.Pick(ip)
	if !ok {
		return "", ""
	}
	return st.Signal(), st.Link()
}

// interfaceUp is netview.js isUp: connected by its state alone, with care for
// NETWORK_WIFI_DISCONNECTED, which contains "CONNECTED".
func interfaceUp(state string) bool {
	s := strings.ToUpper(strings.TrimSpace(state))
	if strings.Contains(s, "DISCONNECT") || strings.Contains(s, "NOT_CONNECTED") {
		return false
	}
	return strings.HasSuffix(s, "_CONNECTED")
}
