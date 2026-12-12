package main

// Reset tombstones: a speaker this app just reset to factory settings
// (TrueFactoryReset) is taken off the list at once, but it goes on answering
// for a few seconds while it goes down into setup mode. A discovery cycle in
// that window (an mDNS announcement the OS still serves, the /24 sweep, a
// peer's speaker list, RefreshKnownBoxes) would put it straight back, and the
// entry would then sit in the list as unreachable again, polled like before.
//
// For resetTombstoneTTL every sighting of that speaker is ignored: one at its
// old address, unless it provably is another speaker (it carries a deviceID
// that is not the reset one's: a router handed the address on), and one of
// its deviceID at any other address. After that it is an ordinary speaker
// again, so once the Bose app has set it up it is found as usual.

import (
	"strings"
	"time"
)

// resetTombstoneTTL is how long discovery ignores a speaker that was just
// reset. A restart into setup mode takes well under a minute; setting a
// speaker up again with the Bose app takes longer than this.
const resetTombstoneTTL = 3 * time.Minute

// resetTombstone is one reset speaker: when, and the ids it went by.
type resetTombstone struct {
	at  time.Time
	ids []string
}

// tombstoneResetSpeaker records that the speaker at host was just reset. Call
// it before its entry is forgotten: the ids are read from the entry and from
// the STR identity memory.
func (a *App) tombstoneResetSpeaker(host string) {
	if host == "" {
		return
	}
	a.discMu.Lock()
	defer a.discMu.Unlock()
	var ids []string
	add := func(b BoxInfo) {
		for _, id := range []string{b.DeviceID, b.BoxDeviceID} {
			if id == "" {
				continue
			}
			dup := false
			for _, have := range ids {
				if strings.EqualFold(have, id) {
					dup = true
				}
			}
			if !dup {
				ids = append(ids, id)
			}
		}
	}
	for key, e := range a.discCache {
		if key == host || e.box.Host == host {
			add(e.box)
		}
	}
	for _, e := range a.strKnown {
		if e.box.Host == host {
			add(e.box)
		}
	}
	if a.resetTombstones == nil {
		a.resetTombstones = map[string]resetTombstone{}
	}
	a.resetTombstones[host] = resetTombstone{at: time.Now(), ids: ids}
	if a.logger != nil {
		a.logger.Info("discovery: ignoring the reset speaker while it restarts",
			"host", host, "deviceIDs", strings.Join(ids, ","), "for", resetTombstoneTTL.String())
	}
}

// matches reports whether the sighting b at key is the speaker of the
// tombstone at host.
func (t resetTombstone) matches(host, key string, b BoxInfo) bool {
	for _, id := range t.ids {
		if boxIsDevice(b, id) {
			return true
		}
	}
	if key != host && b.Host != host {
		return false
	}
	// At the reset speaker's address: it, unless it names another speaker. A
	// sighting without an id cannot, and with no id on record none can be
	// told apart.
	if len(t.ids) == 0 {
		return true
	}
	return b.DeviceID == "" && b.BoxDeviceID == ""
}

// dropResetSpeakersLocked takes every sighting of a just-reset speaker out of
// this cycle's seen (and presenceOnly), and lets expired tombstones go.
// Caller holds discMu.
func (a *App) dropResetSpeakersLocked(now time.Time, seen map[string]BoxInfo, presenceOnly map[string]bool) {
	for host, t := range a.resetTombstones {
		if now.Sub(t.at) > resetTombstoneTTL {
			delete(a.resetTombstones, host)
		}
	}
	if len(a.resetTombstones) == 0 {
		return
	}
	for key, b := range seen {
		for host, t := range a.resetTombstones {
			if !t.matches(host, key, b) {
				continue
			}
			delete(seen, key)
			delete(presenceOnly, key)
			if a.logger != nil {
				a.logger.Info("discovery: ignored a sighting of the speaker reset a moment ago",
					"host", key, "resetHost", host, "deviceID", b.DeviceID)
			}
			break
		}
	}
}
