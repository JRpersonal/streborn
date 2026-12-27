package main

// The Wi-Fi signal behind the speaker list's small symbol (one to three arcs).
//
// Where it comes from: the speaker's own firmware on :8090. First /networkInfo,
// the same document the update pre-flight and the settings screen read. The app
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
// ETHERNET interface without a signal, which on its own could as well be a
// cable. For exactly that shape the same read goes on to the firmware's
// /netStats, which names the link ("Wireless" or "Wired") and carries the live
// signal word (package netstats, measured on an ST30 and two Portables). It is
// the document the agent's settings answer uses for the same speakers, read
// here straight from the firmware so it works on a speaker without STR too and
// costs the agent nothing. When /netStats does not clearly say Wi-Fi or cable,
// the list draws nothing, which is the honest answer (netview.js has the same
// rules for the settings screen).
//
// One correction on top, from the speaker's STR agent where there is one. A
// SoundTouch 10's firmware reads its own signal as garbage while it plays: -79
// to -108 dBm next to the router, where the same speaker reads -40 in standby
// (discussion #1587), and the list drew the playing speaker red. The agent
// files the firmware's once-a-minute readings with what the speaker was doing
// then and reports the class its idle readings support (version envelope
// wifiSignal, internal/webui/wifiquality.go; BoxInfo.AgentWifiSignal). Where
// the firmware says the speaker is on Wi-Fi, that class wins; UNKNOWN_SIGNAL
// draws nothing. A speaker without STR, or with an older agent, keeps the
// firmware's class as before.

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/JRpersonal/streborn/wifilink"
)

// wifiReadMaxAge is how long one speaker's reading is reused before it is
// asked again. Five minutes: a signal class moves slowly (it is a band of
// about 10 dB, not a live dBm figure), and the list is a glance, not a meter.
// With the once-a-minute refresh this is one /networkInfo per speaker every
// five minutes, and on a coprocessor speaker one /netStats with it.
const wifiReadMaxAge = 5 * time.Minute

// wifiReadKeep is how long a reading survives failed re-reads: a speaker that
// is briefly busy keeps its symbol instead of blinking it away, and one that
// stays silent loses it after this.
const wifiReadKeep = 15 * time.Minute

// wifiReadTimeout bounds one document read, the same budget the /info
// enrichment uses. A coprocessor speaker takes two in a row.
const wifiReadTimeout = 1500 * time.Millisecond

type wifiReading struct {
	signal string
	link   string
	at     time.Time // when this reading was taken (or last attempted)
	got    time.Time // when signal/link were last actually read
	// agent is the last class the speaker's agent reported and agentAt when;
	// it counts for wifiReadKeep, so a cycle without an agent probe does not
	// flip the symbol back to the firmware's reading.
	agent   string
	agentAt time.Time
}

// applyAgentWifiLocked notes the agent's class from this cycle's record and
// applies the one still current to b. Called with a.wifiMu held, after b's
// firmware reading is set.
func (a *App) applyAgentWifiLocked(b *BoxInfo, now time.Time) {
	r := a.wifiReads[b.Host]
	if b.AgentWifiSignal != "" {
		r.agent, r.agentAt = b.AgentWifiSignal, now
		a.wifiReads[b.Host] = r
	}
	if r.agent == "" || now.Sub(r.agentAt) >= wifiReadKeep {
		return
	}
	b.WifiSignal = wifilink.ApplyAgentClass(b.WifiSignal, b.WifiLink, r.agent)
}

// fetchBoxDoc reads one small :8090 document ("/networkInfo", "/netStats").
func (a *App) fetchBoxDoc(ctx context.Context, host, path string) ([]byte, error) {
	if a.wifiFetchFn != nil {
		return a.wifiFetchFn(ctx, host, path)
	}
	return httpGetSmall(ctx, fmt.Sprintf("http://%s:8090%s", host, path), wifiReadTimeout, 8192)
}

// readWifiLink takes one reading of a speaker (package wifilink, shared with
// the agent's /api/wifi). An error means no reading this time (the caller keeps
// the last one for a while); an unknown answer is not one.
func (a *App) readWifiLink(ctx context.Context, host string) (signal, link string, err error) {
	return wifilink.Read(ctx, func(ctx context.Context, path string) ([]byte, error) {
		return a.fetchBoxDoc(ctx, host, path)
	})
}

// annotateWifiSignal sets WifiSignal and WifiLink on the served list, in
// place: from the cached reading while it is younger than wifiReadMaxAge,
// else from a fresh reading, all due speakers in parallel.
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
			a.applyAgentWifiLocked(b, now)
			continue
		}
		due = append(due, i)
	}
	a.wifiMu.Unlock()
	if len(due) == 0 {
		return
	}
	readCtx, cancel := context.WithTimeout(ctx, 2*wifiReadTimeout+500*time.Millisecond)
	defer cancel()
	var wg sync.WaitGroup
	for _, i := range due {
		wg.Add(1)
		go func(b *BoxInfo) {
			defer wg.Done()
			signal, link, err := a.readWifiLink(readCtx, b.Host)
			a.wifiMu.Lock()
			defer a.wifiMu.Unlock()
			prev, had := a.wifiReads[b.Host]
			r := wifiReading{at: now, agent: prev.agent, agentAt: prev.agentAt}
			if err == nil {
				r.signal, r.link = signal, link
				r.got = now
			} else if had && now.Sub(prev.got) < wifiReadKeep {
				r.signal, r.link, r.got = prev.signal, prev.link, prev.got
			}
			a.wifiReads[b.Host] = r
			b.WifiSignal, b.WifiLink = r.signal, r.link
			a.applyAgentWifiLocked(b, now)
		}(&boxes[i])
	}
	wg.Wait()
}
