package main

import (
	"log/slog"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/webui"
)

// #165 on the phone page: a speaker on the cable and on Wi-Fi sits in the
// roster under both addresses, one of them possibly still under its
// "str-<ip>" placeholder name. It must be listed once.
func TestCachedPeerLinksCollapsesSameDevice(t *testing.T) {
	now := time.Now()
	r := newTestPeerRegistry(t)
	r.mu.Lock()
	r.byIP = map[string]*peerEntry{
		// The app's seed (cable address), named, firmware id.
		"192.0.2.20": {name: "Wohnzimmer", boxDeviceID: "AABBCCDDEEFF", reachable: true, lastSeen: now, port: 8888},
		// mDNS at the Wi-Fi address, placeholder name, same firmware id plus the
		// agent's own (different case on purpose).
		"192.0.2.21": {name: "str-192.0.2.21", deviceID: "112233445566", boxDeviceID: "aabbccddeeff", reachable: true, lastSeen: now.Add(-time.Second), port: 8888},
		// Another speaker entirely.
		"192.0.2.30": {name: "Küche", deviceID: "665544332211", reachable: true, lastSeen: now, port: 8888},
	}
	r.mu.Unlock()

	links := r.cachedPeerLinks()
	got := map[string]string{}
	for _, l := range links {
		got[l.IP] = l.Name
	}
	if len(links) != 2 || got["192.0.2.20"] != "Wohnzimmer" || got["192.0.2.30"] != "Küche" {
		t.Fatalf("want Wohnzimmer once (fresher, cable) and Küche, got %v", got)
	}
}

// A dimmed entry for the same device never hides the reachable one.
func TestCachedPeerLinksSameDevicePrefersReachable(t *testing.T) {
	now := time.Now()
	r := newTestPeerRegistry(t)
	r.mu.Lock()
	r.byIP = map[string]*peerEntry{
		"192.0.2.20": {name: "Wohnzimmer", deviceID: "AABBCCDDEEFF", reachable: false, lastSeen: now, port: 8888},
		"192.0.2.21": {name: "str-192.0.2.21", deviceID: "AABBCCDDEEFF", reachable: true, lastSeen: now.Add(-time.Minute), port: 8888},
	}
	r.mu.Unlock()

	links := r.cachedPeerLinks()
	if len(links) != 1 || links[0].IP != "192.0.2.21" {
		t.Fatalf("want only the reachable address, got %+v", links)
	}
}

// The Pi flag belongs to the speaker, not to the IP address. When another
// speaker takes over the address, the stale flag must be cleared.
func TestAdoptPeerEntryResetsPiFlagOnDeviceChange(t *testing.T) {
	r := newTestPeerRegistry(t)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.byIP = map[string]*peerEntry{
		"192.0.2.40": {name: "Pi", deviceID: "PI40", boxDeviceID: "PI40", pi: true},
	}
	e := r.adoptPeerEntryLocked("192.0.2.40", "ST40", "ST40")
	if e.pi {
		t.Fatalf("the Pi flag survived a new device ID at the same IP: %+v", e)
	}
	if e.deviceID != "ST40" || e.boxDeviceID != "ST40" {
		t.Fatalf("device IDs were not updated: %+v", e)
	}
}

// A seed from the app follows the same rule: a different device at the IP
// clears the old Pi flag.
func TestSeedPeersClearsStalePiFlagForAnotherDevice(t *testing.T) {
	r := newTestPeerRegistry(t)
	r.mu.Lock()
	r.byIP = map[string]*peerEntry{
		"192.0.2.40": {name: "Pi", deviceID: "PI40", pi: true},
	}
	r.mu.Unlock()

	r.seedPeers([]webui.PeerSeed{{Name: "Küche", Host: "192.0.2.40", DeviceID: "ST40", Port: 8888}}, slog.Default())

	r.mu.Lock()
	defer r.mu.Unlock()
	if e := r.byIP["192.0.2.40"]; e == nil || e.pi {
		t.Fatalf("a SoundTouch seed at the Pi's old address kept the Pi flag: %+v", e)
	}
}

// A Raspberry Pi peer carries piSpeaker so the phone page lists it for
// switching but never offers to group it.
func TestCachedPeerLinksMarksPiSpeaker(t *testing.T) {
	now := time.Now()
	r := newTestPeerRegistry(t)
	r.mu.Lock()
	r.byIP = map[string]*peerEntry{
		"192.0.2.40": {name: "Pi", deviceID: "PI40", reachable: true, lastSeen: now, port: 8888, pi: true},
		"192.0.2.41": {name: "Küche", deviceID: "ST41", reachable: true, lastSeen: now, port: 8888},
	}
	r.mu.Unlock()

	links := r.cachedPeerLinks()
	if len(links) != 2 {
		t.Fatalf("want 2 links, got %+v", links)
	}
	for _, l := range links {
		if (l.Name == "Pi") != l.PiSpeaker {
			t.Fatalf("piSpeaker flag wrong on %+v", l)
		}
	}
}
