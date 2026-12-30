package main

// Speakers an earlier run of the app knew and that do not answer now.
//
// A speaker that was unplugged when the app started was missing from the list,
// while the phone page, whose speakers keep a list of their own, named it as
// not reachable (#1587). known-speakers.json was only read to ask those
// addresses directly, and the first search then rewrote it without the silent
// one.
//
// After the first search that finds the household, its missing speakers join
// the list as not reachable, with "Remove from list" like every other one. The
// household counts as found when a speaker on the remembered list answers, told
// by its id, not its address. A remembered speaker joins only when its address
// is in the network (the /24) of one that answered and this computer is in that
// network too. So a laptop elsewhere shows none of them, not even in a network
// that uses the same addresses. When nobody answers, none is listed: the empty
// list and its help say more then.
//
// It stays as long as one that went silent while the app was open:
// discoveryOfflineRetention from the first search that missed it, also across
// restarts of the app (knownSpeaker.MissingSince). Time in which the app was
// closed before that does not count, nobody looked for the speaker then.
//
// Nothing asks more often for it: the address was probed at every start anyway,
// and the refresh of the known speakers covers whatever is listed.

import (
	"strings"
	"time"
)

// localSubnetsFn is a variable so the tests can decide where the computer is.
var localSubnetsFn = localIPv4Subnets

// rememberSpeaker is the line known-speakers.json keeps for a cache entry.
func rememberSpeaker(e discEntry) knownSpeaker {
	k := knownSpeaker{
		Host: e.box.Host, DeviceID: e.box.DeviceID, Kind: e.box.Kind,
		BoxDeviceID: e.box.BoxDeviceID, Name: e.box.FriendlyName, Model: e.box.Model,
		Port: e.box.Port, PiSpeaker: e.box.PiSpeaker,
	}
	if !e.firstMiss.IsZero() {
		since := e.firstMiss.UTC().Truncate(time.Second)
		k.MissingSince = &since
	}
	return k
}

// box is the record a remembered speaker is listed with.
func (k knownSpeaker) box() BoxInfo {
	return BoxInfo{
		Host: k.Host, DeviceID: k.DeviceID, BoxDeviceID: k.BoxDeviceID, Kind: k.Kind,
		Name: k.Name, FriendlyName: k.Name, Model: k.Model, Port: k.Port, PiSpeaker: k.PiSpeaker,
	}
}

// loadRememberedSpeakers reads the file once, before the first search can
// rewrite it.
func (a *App) loadRememberedSpeakers() {
	a.discMu.Lock()
	defer a.discMu.Unlock()
	if a.rememberedLoaded {
		return
	}
	a.rememberedLoaded = true
	if path, err := knownSpeakersPath(); err == nil {
		a.remembered = loadKnownSpeakersFrom(path)
	}
}

// joinRememberedSpeakers puts the missing speakers of the household into the
// discovery cache, for the merge that follows to serve as not reachable. seen
// is this search's genuine sightings. It acts once, on the first search that
// finds the household: a new speaker that answers first does not end the wait.
func (a *App) joinRememberedSpeakers(now time.Time, seen map[string]BoxInfo) {
	if len(seen) == 0 {
		return
	}
	a.discMu.Lock()
	defer a.discMu.Unlock()
	remembered := a.remembered
	if len(remembered) == 0 {
		return
	}
	fresh := freshDeviceHosts(seen)
	here := map[string]bool{}
	for _, subnet := range localSubnetsFn() {
		here[subnet] = true
	}
	home := map[string]bool{}
	for _, k := range remembered {
		if host, ok := movedHost(k.box(), fresh); ok && here[subnetOf(host)] {
			home[subnetOf(host)] = true
		}
	}
	if len(home) == 0 {
		return
	}
	a.remembered = nil
	missing := map[string]BoxInfo{}
	since := map[string]time.Time{}
	for _, k := range remembered {
		// Without an id it could not be told from the same speaker at a new
		// address, and without a name (a file of an older version, a speaker
		// that never told its own) it would be a bare address.
		if k.DeviceID == "" || k.Name == "" || !home[subnetOf(k.Host)] {
			continue
		}
		first := now
		if k.MissingSince != nil && k.MissingSince.Before(now) {
			first = *k.MissingSince
		}
		if now.Sub(first) > discoveryOfflineRetention {
			continue
		}
		b := k.box()
		if _, answered := movedHost(b, fresh); answered {
			continue
		}
		if _, taken := seen[k.Host]; taken {
			continue
		}
		missing[k.Host], since[k.Host] = b, first
	}
	a.dropResetSpeakersLocked(now, missing, nil)
	if a.discCache == nil {
		a.discCache = map[string]discEntry{}
	}
	for host, b := range missing {
		if _, listed := a.discCache[host]; listed {
			continue
		}
		if _, elsewhere := a.cachedElsewhereLocked(host, b); elsewhere {
			continue
		}
		a.discCache[host] = discEntry{box: b, seen: since[host], firstMiss: since[host], neverAnswered: true}
		if a.logger != nil {
			a.logger.Info("discovery: a speaker known from before does not answer; listed as not reachable",
				"host", host, "deviceID", b.DeviceID, "missingSince", since[host].Format(time.RFC3339))
		}
	}
}

// fillFromRememberedLocked completes the record of a speaker that only announces
// itself with what is remembered of it. One that hangs announces itself with
// the stock Bose service, and would be listed and saved as a Bose original.
// Caller holds discMu.
func (a *App) fillFromRememberedLocked(b BoxInfo) BoxInfo {
	for _, k := range a.remembered {
		known := k.box()
		if !boxIsDevice(known, b.DeviceID) && !boxIsDevice(known, b.BoxDeviceID) {
			continue
		}
		out := mergeBoxInfo(known, b)
		if k.Kind == "str" && k.Port != 0 {
			out.Port = k.Port // the announcement carries the stock port
		}
		return out
	}
	return b
}

// dropRememberedLocked forgets remembered speakers that are not listed yet.
// Caller holds discMu.
func (a *App) dropRememberedLocked(drop func(knownSpeaker) bool) {
	var kept []knownSpeaker
	for _, k := range a.remembered {
		if !drop(k) {
			kept = append(kept, k)
		}
	}
	a.remembered = kept
}

// persistAfterRefresh keeps known-speakers.json in step with a refresh of the
// known speakers: one that went silent or answers again. Not before the first
// search, which reads the file.
func (a *App) persistAfterRefresh() {
	a.discMu.Lock()
	loaded := a.rememberedLoaded
	a.discMu.Unlock()
	if loaded {
		go a.persistKnownSpeakers()
	}
}

// subnetOf is the /24 of an IPv4 address in localIPv4Subnets' spelling.
func subnetOf(host string) string {
	return host[:strings.LastIndex(host, ".")+1]
}
