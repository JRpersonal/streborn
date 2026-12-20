package main

import (
	"net"
	"strings"
)

// Connecting to a speaker by its address ("Connect by IP"): what the owner
// typed, and what to tell them when nothing answered.
//
// #2671: a Mac found its SoundTouch 10 for an hour on v1.20.4, then, after the
// app was opened again, every connection to it failed at once with "no route
// to host" while the speaker answered the browser and the phone. That is the
// fingerprint of the macOS Local Network permission, and the app already
// knows how to say so for a failed speaker request (pcSideAdvice). The manual
// add only ever answered "Check the address", so the owner tried the address
// again, then with the port added, and got nowhere.

// manualAddHost reduces what was typed in the address field to the host. A
// pasted link ("http://192.0.2.27:8888/") or an address with the port added
// ("192.0.2.27:8888") is the same speaker: the probes pick the ports
// themselves, and a port left on the host made the stock probe build
// "http://192.0.2.27:8888:8090/info", which is no address at all.
func manualAddHost(in string) string {
	s := strings.TrimSpace(in)
	if i := strings.Index(s, "://"); i >= 0 {
		s = s[i+3:]
	}
	if i := strings.IndexAny(s, "/?#"); i >= 0 {
		s = s[:i]
	}
	if h, _, err := net.SplitHostPort(s); err == nil && h != "" {
		return h
	}
	return strings.Trim(s, "[]")
}

// manualAddAdvice is pcSideAdvice for an address the owner typed in. Their
// typing it stands in for a sighting: they connect by address because they
// know the speaker is there (#2671 had it open in the browser at the time).
// Without that, "no route to host" alone never names the Mac permission,
// because macOS says the same about a speaker that is switched off; the
// advice still ends by asking to check that the speaker is on and awake.
func manualAddAdvice(host string, err error, ifaces []localIface, r pcRoutes, ev pcEvidence) string {
	if err == nil || host == "" {
		return ""
	}
	ev.TargetAlive = true
	adv, _ := pcSideAdvice(host, err, ifaces, r, ev)
	return adv
}

// manualAddHint reads this PC's interfaces and routes for manualAddAdvice.
func (a *App) manualAddHint(host string, err error) string {
	if err == nil || host == "" {
		return ""
	}
	routes := probePCRoutes(host)
	return manualAddAdvice(host, err, listPCIfaces(), routes, a.pcSideEvidence(host, routes.SpeakerSrc))
}
