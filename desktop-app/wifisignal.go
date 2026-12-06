package main

// The Wi-Fi signal behind the speaker list's small symbol (one to three arcs).
//
// Where it comes from: the speaker's own firmware, :8090 /networkInfo, the
// same document the update pre-flight and the settings screen read. The app
// asks for it next to the speaker refresh it already runs (RefreshKnownBoxes
// once a minute, DiscoverBoxes on a search), but at most once every
// wifiReadMaxAge per speaker: the reading is cached here and the other
// refreshes reuse it. Nothing on the speaker changes and no timer is added,
// on the speaker or in the app. A speaker that is offline, unreachable this
// cycle or in the middle of an update from this app is not asked at all.
//
// What it says: the firmware's signal class on the connected Wi-Fi interface,
// and whether the speaker is on a cable instead. A coprocessor speaker (scm
// SoundTouch 20, SoundTouch 30, Portable) presents its Wi-Fi chip as an
// ETHERNET interface without a signal, so for it the class is usually empty
// and the list draws nothing, which is the honest answer (netview.js has the
// same rules for the settings screen).

import (
	"context"
	"encoding/xml"
	"fmt"
	"strings"
	"sync"
	"time"
)

// wifiReadMaxAge is how long one speaker's reading is reused before it is
// asked again. Five minutes: a signal class moves slowly (it is a band of
// about 10 dB, not a live dBm figure), and the list is a glance, not a meter.
// With the once-a-minute refresh this is one /networkInfo per speaker every
// five minutes.
const wifiReadMaxAge = 5 * time.Minute

// wifiReadKeep is how long a reading survives failed re-reads: a speaker that
// is briefly busy keeps its symbol instead of blinking it away, and one that
// stays silent loses it after this.
const wifiReadKeep = 15 * time.Minute

// wifiReadTimeout bounds one /networkInfo read, the same budget the /info
// enrichment uses.
const wifiReadTimeout = 1500 * time.Millisecond

type wifiReading struct {
	signal string
	link   string
	at     time.Time // when this reading was taken (or last attempted)
	got    time.Time // when signal/link were last actually read
}

// parseWifiLink reads a /networkInfo document into the signal class and the
// link kind, with the rules of netview.js networkView:
//
//   - a connected WIFI_INTERFACE: "wifi" and its signal;
//   - else a connected ETHERNET_INTERFACE with an address on a speaker that
//     also lists a WIFI_INTERFACE (a real radio beside the cable): "wired";
//   - else a connected ETHERNET_INTERFACE alone (a coprocessor's Wi-Fi chip
//     presented as eth0): "wifi" when it carries a signal, unknown otherwise,
//     since it may as well be a cable;
//   - else unknown.
func parseWifiLink(body []byte) (signal, link string) {
	var raw struct {
		Interfaces []struct {
			Type   string `xml:"type,attr"`
			IP     string `xml:"ipAddress,attr"`
			State  string `xml:"state,attr"`
			Signal string `xml:"signal,attr"`
		} `xml:"interfaces>interface"`
	}
	if err := xml.Unmarshal(body, &raw); err != nil {
		return "", ""
	}
	hasRadio := false
	for _, i := range raw.Interfaces {
		if i.Type == "WIFI_INTERFACE" {
			hasRadio = true
		}
	}
	for _, i := range raw.Interfaces {
		if i.Type == "WIFI_INTERFACE" && interfaceUp(i.State) {
			return strings.ToUpper(strings.TrimSpace(i.Signal)), "wifi"
		}
	}
	for _, i := range raw.Interfaces {
		if strings.TrimSpace(i.State) != "NETWORK_ETHERNET_CONNECTED" || strings.TrimSpace(i.IP) == "" {
			continue
		}
		if hasRadio {
			return "", "wired"
		}
		if sig := strings.ToUpper(strings.TrimSpace(i.Signal)); sig != "" {
			return sig, "wifi"
		}
		return "", ""
	}
	return "", ""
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

func (a *App) fetchNetworkInfo(ctx context.Context, host string) ([]byte, error) {
	if a.wifiFetchFn != nil {
		return a.wifiFetchFn(ctx, host)
	}
	return httpGetSmall(ctx, fmt.Sprintf("http://%s:8090/networkInfo", host), wifiReadTimeout, 8192)
}

// annotateWifiSignal sets WifiSignal and WifiLink on the served list, in
// place: from the cached reading while it is younger than wifiReadMaxAge,
// else from a fresh /networkInfo read, all due speakers in parallel.
func (a *App) annotateWifiSignal(ctx context.Context, boxes []BoxInfo) {
	now := time.Now()
	var due []int
	a.wifiMu.Lock()
	if a.wifiReads == nil {
		a.wifiReads = map[string]wifiReading{}
	}
	for i := range boxes {
		b := &boxes[i]
		if b.Host == "" || b.Offline || b.Unreachable || b.OTAPending {
			continue
		}
		if r, ok := a.wifiReads[b.Host]; ok && now.Sub(r.at) < wifiReadMaxAge {
			b.WifiSignal, b.WifiLink = r.signal, r.link
			continue
		}
		due = append(due, i)
	}
	a.wifiMu.Unlock()
	if len(due) == 0 {
		return
	}
	readCtx, cancel := context.WithTimeout(ctx, wifiReadTimeout+500*time.Millisecond)
	defer cancel()
	var wg sync.WaitGroup
	for _, i := range due {
		wg.Add(1)
		go func(b *BoxInfo) {
			defer wg.Done()
			body, err := a.fetchNetworkInfo(readCtx, b.Host)
			a.wifiMu.Lock()
			defer a.wifiMu.Unlock()
			prev, had := a.wifiReads[b.Host]
			r := wifiReading{at: now}
			if err == nil {
				r.signal, r.link = parseWifiLink(body)
				r.got = now
			} else if had && now.Sub(prev.got) < wifiReadKeep {
				r.signal, r.link, r.got = prev.signal, prev.link, prev.got
			}
			a.wifiReads[b.Host] = r
			b.WifiSignal, b.WifiLink = r.signal, r.link
		}(&boxes[i])
	}
	wg.Wait()
}
