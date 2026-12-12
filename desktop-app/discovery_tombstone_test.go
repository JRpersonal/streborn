package main

import (
	"testing"
	"time"
)

// A speaker that was just reset goes on answering for a few seconds while it
// goes down into setup mode. Discovery must not bring it back in that window,
// at its address or at another one, but a different speaker at that address,
// and the same speaker once the window is over (set up again), must appear.
func TestResetSpeakerIsIgnoredWhileItRestarts(t *testing.T) {
	const host, elsewhere = "192.0.2.110", "192.0.2.111"
	const id, otherID = "DEV-RESET", "DEV-NEWLEASE"
	a := moveTestApp()
	a.discCache[host] = discEntry{box: BoxInfo{Host: host, DeviceID: id, BoxDeviceID: "BOX-RESET", Kind: "str", Port: 8888}, seen: time.Now()}
	a.strKnown = map[string]discEntry{id: a.discCache[host]}

	a.tombstoneResetSpeaker(host)
	a.forgetSTRDeviceByHost(host)
	now := time.Now()

	merge := func(at time.Time, seen map[string]BoxInfo, presenceOnly map[string]bool) map[string]BoxInfo {
		a.discMu.Lock()
		defer a.discMu.Unlock()
		a.mergeDiscoveryCacheLocked(at, seen, presenceOnly)
		return seen
	}
	cached := func(h string) bool {
		a.discMu.Lock()
		defer a.discMu.Unlock()
		_, ok := a.discCache[h]
		return ok
	}

	// Inside the window: the same speaker at its address (with its id, with
	// only the firmware's id, and without any id) and at another address.
	for name, sighting := range map[string]struct {
		key string
		box BoxInfo
	}{
		"same id at its address":     {host, BoxInfo{Host: host, DeviceID: id, Kind: "str", Port: 8888, PortVerified: true}},
		"firmware id at its address": {host, BoxInfo{Host: host, DeviceID: "BOX-RESET", Kind: "stock", Port: 8090}},
		"no id at its address":       {host, BoxInfo{Host: host, Kind: "stock", Port: 8090}},
		"same id at another address": {elsewhere, BoxInfo{Host: elsewhere, DeviceID: id, Kind: "str", Port: 8888}},
	} {
		seen := map[string]BoxInfo{sighting.key: sighting.box}
		presence := map[string]bool{sighting.key: true}
		got := merge(now.Add(30*time.Second), seen, presence)
		if _, ok := got[sighting.key]; ok {
			t.Errorf("%s: the reset speaker came back into the list", name)
		}
		if presence[sighting.key] {
			t.Errorf("%s: the sighting still counted as presence", name)
		}
		if cached(sighting.key) {
			t.Errorf("%s: the reset speaker was cached again", name)
		}
		if _, known := a.strKnown[id]; known {
			t.Errorf("%s: the reset speaker's STR identity came back", name)
		}
	}

	// Inside the window, another speaker that got the address: it appears.
	seen := merge(now.Add(40*time.Second), map[string]BoxInfo{host: {Host: host, DeviceID: otherID, Kind: "stock", Port: 8090}}, nil)
	if b, ok := seen[host]; !ok || b.DeviceID != otherID {
		t.Errorf("another speaker at the address was hidden: %+v %v", b, ok)
	}
	a.forgetSTRDeviceByHost(host)

	// After the window (the speaker was set up again): it appears as usual,
	// and the tombstone is gone.
	later := now.Add(resetTombstoneTTL + time.Minute)
	seen = merge(later, map[string]BoxInfo{host: {Host: host, DeviceID: id, Kind: "str", Port: 8888, PortVerified: true}}, nil)
	if _, ok := seen[host]; !ok || !cached(host) {
		t.Error("the speaker did not come back after the window")
	}
	a.discMu.Lock()
	left := len(a.resetTombstones)
	a.discMu.Unlock()
	if left != 0 {
		t.Errorf("tombstones left after the window: %d", left)
	}
}

// The full merge path (mDNS, sweep and RefreshKnownBoxes all end in
// mergeDiscoveryCacheWith) honours the tombstone too, before anything else.
func TestResetTombstoneHoldsOnTheFullMergePath(t *testing.T) {
	const host = "192.0.2.112"
	a := moveTestApp()
	a.discCache[host] = discEntry{box: BoxInfo{Host: host, DeviceID: "DEV-R", Kind: "str", Port: 8888}, seen: time.Now()}
	a.tombstoneResetSpeaker(host)
	a.forgetSTRDeviceByHost(host)

	seen := map[string]BoxInfo{host: {Host: host, DeviceID: "DEV-R", Kind: "str", Port: 8888, PortVerified: true}}
	a.mergeDiscoveryCacheWith(seen, map[string]bool{})
	if _, ok := seen[host]; ok {
		t.Error("the full merge served the reset speaker")
	}
	a.discMu.Lock()
	_, inCache := a.discCache[host]
	a.discMu.Unlock()
	if inCache {
		t.Error("the full merge cached the reset speaker")
	}
}

// A speaker with no id on record: everything at its address is ignored inside
// the window, nothing elsewhere.
func TestResetTombstoneWithoutAnID(t *testing.T) {
	const host, elsewhere = "192.0.2.113", "192.0.2.114"
	a := moveTestApp()
	a.discCache[host] = discEntry{box: BoxInfo{Host: host, Kind: "stock", Port: 8090}, seen: time.Now()}
	a.tombstoneResetSpeaker(host)
	a.forgetSTRDeviceByHost(host)
	seen := map[string]BoxInfo{
		host:      {Host: host, DeviceID: "DEV-X", Kind: "stock", Port: 8090},
		elsewhere: {Host: elsewhere, DeviceID: "DEV-Y", Kind: "stock", Port: 8090},
	}
	a.discMu.Lock()
	a.mergeDiscoveryCacheLocked(time.Now(), seen, nil)
	a.discMu.Unlock()
	if _, ok := seen[host]; ok {
		t.Error("a sighting at the reset address came back although no id could tell it apart")
	}
	if _, ok := seen[elsewhere]; !ok {
		t.Error("a speaker at another address was hidden")
	}
}
