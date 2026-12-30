package main

// Speakers that announce themselves over mDNS while nothing on them answers.
//
// On the coprocessor chassis (the Portable, the first-generation ST20 and
// ST30, see docs/MODEL-VARIANTS.md) the radio chip runs on its own. A Portable
// whose main board hung in its start after an update kept announcing itself
// now and then for days with every port closed, and the list offered it as
// "ready for STR" with the set-up button; the install could only fail (field
// case, December 2026). A healthy stock speaker answers on :8090, an STR one on
// :8888 or :17008 as well.
//
// Such a speaker is listed as not reachable (BoxInfo.Offline), which every
// view already shows without an install. A speaker that is only starting up
// looks the same for a minute. Nothing new polls for it: the refreshes that
// already run (RefreshKnownBoxes, once a minute)
// ask its ports, and the first answer makes it an ordinary entry.

import (
	"sync"
	"time"
)

// announcedPorts are asked before an announced speaker counts as silent: the
// ports a speaker answers on in any state worth offering something for. :8090
// is the stock Bose API, :8888 and :17008 are the STR agent, :22 the open
// install access, and the rest belong to a Bose firmware that is at least
// partly up.
var announcedPorts = append([]int{8888}, darkProbePorts...)

// announcedPortTimeout is per connection attempt. The search has already asked
// the speaker by then, so this is the patient last question to a slow one.
const announcedPortTimeout = 3 * time.Second

// announcedAnswersFn is a variable so the tests can decide who answers.
var announcedAnswersFn = func(host string) bool {
	return len(openPorts(host, announcedPorts, announcedPortTimeout)) > 0
}

// takeSilentAnnouncements removes from seen every speaker that no probe of
// this cycle reached and that accepts no connection now either, and returns
// them. A speaker that was only announced but accepts a connection stays, as
// before: the sweep can miss one that is there.
func takeSilentAnnouncements(seen map[string]BoxInfo, answered map[string]bool) map[string]BoxInfo {
	silent := map[string]BoxInfo{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for key, b := range seen {
		if answered[key] {
			continue
		}
		wg.Add(1)
		go func(key string, b BoxInfo) {
			defer wg.Done()
			if announcedAnswersFn(b.Host) {
				return
			}
			mu.Lock()
			silent[key] = b
			mu.Unlock()
		}(key, b)
	}
	wg.Wait()
	for key := range silent {
		delete(seen, key)
	}
	return silent
}

// noteSilentAnnouncements puts this cycle's silent announcements into the
// discovery cache, for the merge that follows to serve. A speaker the cache
// already holds keeps its entry and its miss streak: the announcement is not a
// sighting, so a speaker that answered a minute ago stays as it is through its
// grace and one that has been gone longer stays greyed out. seen is this
// cycle's genuine sightings: an announcement for the old address of a speaker
// that answers at another one is dropped.
func (a *App) noteSilentAnnouncements(now time.Time, seen, silent map[string]BoxInfo) {
	if len(silent) == 0 {
		return
	}
	a.discMu.Lock()
	defer a.discMu.Unlock()
	a.dropResetSpeakersLocked(now, silent, nil)
	if a.discCache == nil {
		a.discCache = map[string]discEntry{}
	}
	fresh := freshDeviceHosts(seen)
	for key, b := range silent {
		if _, elsewhere := movedHost(b, fresh); elsewhere {
			continue
		}
		if e, ok := a.discCache[key]; ok && !differentDevices(e.box, b) {
			e.announced = now
			a.discCache[key] = e
			continue
		}
		if other, ok := a.cachedElsewhereLocked(key, b); ok {
			e := a.discCache[other]
			e.announced = now
			a.discCache[other] = e
			continue
		}
		b = a.fillFromRememberedLocked(b)
		a.discCache[key] = discEntry{box: b, seen: now, firstMiss: now, announced: now, neverAnswered: true}
		if a.logger != nil {
			a.logger.Info("discovery: speaker announces itself but answers on no port; listed as not reachable",
				"host", b.Host, "kind", b.Kind, "deviceID", b.DeviceID)
		}
	}
}

// cachedElsewhereLocked finds the entry of b's speaker at another address than
// key. Caller holds discMu.
func (a *App) cachedElsewhereLocked(key string, b BoxInfo) (string, bool) {
	for host, e := range a.discCache {
		if host != key && (boxIsDevice(e.box, b.DeviceID) || boxIsDevice(e.box, b.BoxDeviceID)) {
			return host, true
		}
	}
	return "", false
}

// announcedSilently reports whether host announced itself in the last day
// while none of its ports answered, and has not answered since.
func (a *App) announcedSilently(host string) bool {
	if a == nil {
		return false
	}
	a.discMu.Lock()
	defer a.discMu.Unlock()
	e, ok := a.discCache[host]
	return ok && !e.announced.IsZero() && time.Since(e.announced) <= discoveryOfflineRetention
}
