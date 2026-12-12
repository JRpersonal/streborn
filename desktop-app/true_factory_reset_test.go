package main

import (
	"errors"
	"testing"
	"time"
)

// tfrFake replaces the speaker side of TrueFactoryReset: the handshake answers
// (or not), the wipe script prints wipeOut (or fails), and the restart is
// only counted.
type tfrFake struct {
	handshakeOK bool
	wipeOut     string
	wipeErr     error
	reboots     int
}

func stubTFR(t *testing.T, f *tfrFake) {
	t.Helper()
	oldHS, oldOut, oldReboot, oldEnable := tfrHandshake, tfrSSHOutput, tfrReboot, tfrEnableSSH
	tfrHandshake = func(string, int) (string, error) {
		if f.handshakeOK {
			return "STR_SSH_OK", nil
		}
		return "", errors.New("connection refused")
	}
	tfrSSHOutput = func(string, string, time.Duration) (string, error) { return f.wipeOut, f.wipeErr }
	tfrReboot = func(string) error { f.reboots++; return nil }
	tfrEnableSSH = func(*App, string) bool { return false }
	t.Cleanup(func() {
		tfrHandshake, tfrSSHOutput, tfrReboot, tfrEnableSSH = oldHS, oldOut, oldReboot, oldEnable
	})
}

// tfrTestApp lists the speaker being reset and one other, both remembered in
// known-speakers.json, with an OTA pin on the one being reset. The other one
// is stock, so the list write pushes no peer seed to a speaker.
func tfrTestApp(t *testing.T, host, other string) *App {
	t.Helper()
	isolateConfigDir(t)
	a := moveTestApp()
	a.discCache[host] = discEntry{box: BoxInfo{Host: host, DeviceID: "DEV-RESET", Kind: "str", Port: 8888}, seen: time.Now()}
	a.discCache[other] = discEntry{box: BoxInfo{Host: other, DeviceID: "DEV-OTHER", Kind: "stock", Port: 8090}, seen: time.Now()}
	a.rememberPort(host, 8888)
	a.notePostOTA(host)
	a.persistKnownSpeakers()
	if list, ok := readKnownSpeakersFile(t); !ok || len(list) != 2 {
		t.Fatalf("setup: known-speakers.json should list both speakers, got %v (present=%v)", list, ok)
	}
	return a
}

func (a *App) tfrListed(host string) bool {
	a.discMu.Lock()
	defer a.discMu.Unlock()
	_, ok := a.discCache[host]
	return ok
}

// A speaker that was wiped and restarted goes into setup mode and leaves the
// network: its entry leaves the list at once, everywhere it could come back
// from, and nothing else does (2026-12-12, an ST10 that stayed listed as
// unreachable and kept being polled).
func TestTrueFactoryResetTakesTheRestartedSpeakerOffTheList(t *testing.T) {
	const host, other = "192.0.2.90", "192.0.2.91"
	a := tfrTestApp(t, host, other)
	f := &tfrFake{handshakeOK: true, wipeOut: "TFR_CHASSIS:wpa\nTFR_WIPED: /mnt/nv/a /mnt/nv/b\n"}
	stubTFR(t, f)

	res := a.TrueFactoryReset(host)
	if !res.OK || res.ButtonReset || !res.Removed {
		t.Fatalf("result = %+v, want ok and removed", res)
	}
	if f.reboots != 1 {
		t.Errorf("reboots = %d, want 1", f.reboots)
	}
	if a.tfrListed(host) {
		t.Error("the reset speaker kept its discovery entry")
	}
	if !a.tfrListed(other) {
		t.Error("the other speaker lost its entry")
	}
	if _, ok := a.cachedPort(host); ok {
		t.Error("the port remembered for the reset speaker was kept")
	}
	a.discMu.Lock()
	_, pinned := a.otaPinned[host]
	a.discMu.Unlock()
	if pinned {
		t.Error("the OTA pin of the reset speaker was kept")
	}
	if list, ok := readKnownSpeakersFile(t); !ok || len(list) != 1 || list[0].Host != other {
		t.Errorf("known-speakers.json = %v (present=%v), want only the other speaker", list, ok)
	}
	seen := map[string]BoxInfo{}
	a.mergeDiscoveryCache(seen)
	if _, ok := seen[host]; ok {
		t.Error("the reset speaker came back from the cache on the next cycle")
	}
	// Still answering on its way down: a live sighting does not bring it back
	// either (the reset tombstone, discovery_tombstone.go).
	seen = map[string]BoxInfo{host: {Host: host, DeviceID: "DEV-RESET", Kind: "str", Port: 8888, PortVerified: true}}
	a.mergeDiscoveryCache(seen)
	if _, ok := seen[host]; ok || a.tfrListed(host) {
		t.Error("a sighting during the restart brought the reset speaker back")
	}
}

// A radio-chip speaker has not restarted and is still on the network: the
// owner finishes with Bose's button reset, so its entry stays.
func TestTrueFactoryResetKeepsTheEntryWhenTheButtonResetIsLeft(t *testing.T) {
	const host, other = "192.0.2.92", "192.0.2.93"
	a := tfrTestApp(t, host, other)
	f := &tfrFake{handshakeOK: true, wipeOut: "TFR_CHASSIS:bco\nTFR_WIPED: /mnt/nv/streborn/wlan-creds\n"}
	stubTFR(t, f)

	res := a.TrueFactoryReset(host)
	if !res.OK || !res.ButtonReset || res.Removed {
		t.Fatalf("result = %+v, want ok with the button reset left, not removed", res)
	}
	if f.reboots != 0 {
		t.Errorf("reboots = %d, want none", f.reboots)
	}
	if !a.tfrListed(host) {
		t.Error("the speaker lost its entry although it was not restarted")
	}
	if list, ok := readKnownSpeakersFile(t); !ok || len(list) != 2 {
		t.Errorf("known-speakers.json = %v (present=%v), want both speakers", list, ok)
	}
}

// Every failure keeps the entry: the speaker is still where it was.
func TestTrueFactoryResetKeepsTheEntryOnFailure(t *testing.T) {
	cases := map[string]*tfrFake{
		"ssh handshake":   {handshakeOK: false},
		"wipe error":      {handshakeOK: true, wipeErr: errors.New("exit status 1")},
		"nothing wiped":   {handshakeOK: true, wipeOut: "TFR_CHASSIS:wpa\n"},
		"no wiped marker": {handshakeOK: true, wipeOut: ""},
	}
	for name, f := range cases {
		t.Run(name, func(t *testing.T) {
			const host, other = "192.0.2.94", "192.0.2.95"
			a := tfrTestApp(t, host, other)
			stubTFR(t, f)

			res := a.TrueFactoryReset(host)
			if res.OK || res.Removed {
				t.Fatalf("result = %+v, want a failure that keeps the entry", res)
			}
			if f.reboots != 0 {
				t.Errorf("reboots = %d, want none", f.reboots)
			}
			if !a.tfrListed(host) {
				t.Error("the speaker lost its entry on a failed reset")
			}
			if _, ok := a.cachedPort(host); !ok {
				t.Error("the remembered port went on a failed reset")
			}
		})
	}
}
