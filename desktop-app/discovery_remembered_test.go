package main

import (
	"testing"
	"time"
)

const (
	homeA, homeAID = "192.0.2.41", "DEV-A"
	homeB, homeBID = "192.0.2.42", "DEV-B"
)

func strAt(host, id, name string) BoxInfo {
	return BoxInfo{Host: host, DeviceID: id, Kind: "str", Port: 8888, PortVerified: true, FriendlyName: name, Model: "SoundTouch 10"}
}

func onNetworks(t *testing.T, nets ...string) {
	t.Helper()
	old := localSubnetsFn
	localSubnetsFn = func() []string { return nets }
	t.Cleanup(func() { localSubnetsFn = old })
}

// restarted is the app after a restart: only known-speakers.json is left.
func restarted() *App {
	a := moveTestApp()
	a.loadRememberedSpeakers()
	return a
}

// search replays what one full search does with its genuine sightings.
func search(a *App, now time.Time, found ...BoxInfo) map[string]BoxInfo {
	seen := map[string]BoxInfo{}
	for _, b := range found {
		seen[b.Host] = b
	}
	a.joinRememberedSpeakers(now, seen)
	a.discMu.Lock()
	a.mergeDiscoveryCacheLocked(now, seen, nil)
	a.discMu.Unlock()
	a.writeKnownSpeakers(false) // without telling the speakers
	return seen
}

// rememberedHousehold leaves A and B in known-speakers.json, seen by an earlier run.
func rememberedHousehold(t *testing.T) {
	t.Helper()
	isolateConfigDir(t)
	ownJournal(t)
	onNetworks(t, "192.0.2.")
	search(restarted(), time.Now(), strAt(homeA, homeAID, "Kitchen"), strAt(homeB, homeBID, "Porch"))
}

// A speaker unplugged before the app started was missing from the list, while
// the phone page listed it as not reachable (discussion #1587).
func TestRememberedSpeakerIsListedOfflineAfterTheFirstSearch(t *testing.T) {
	rememberedHousehold(t)
	a := restarted()
	if len(a.discCache) != 0 {
		t.Fatal("nothing is listed before the search")
	}
	got := search(a, time.Now(), strAt(homeA, homeAID, "Kitchen"))
	b, ok := got[homeB]
	if !ok || !b.Offline || !b.Unreachable || b.FriendlyName != "Porch" || b.Model != "SoundTouch 10" || b.Kind != "str" || b.Port != 8888 {
		t.Fatalf("remembered speaker = %+v (listed %v)", b, ok)
	}
	if _, confirmed := a.strKnown[homeBID]; confirmed {
		t.Error("remembering a speaker confirms no STR on it")
	}
	// It answers: an ordinary entry again.
	if b := search(a, time.Now(), strAt(homeA, homeAID, "Kitchen"), strAt(homeB, homeBID, "Porch"))[homeB]; b.Offline || b.Unreachable {
		t.Errorf("still offline after an answer: %+v", b)
	}
}

// It stays for one day of silence, counted across restarts of the app.
func TestRememberedSpeakerLeavesAfterADayAcrossRestarts(t *testing.T) {
	rememberedHousehold(t)
	start := time.Now()
	a := strAt(homeA, homeAID, "Kitchen")
	for _, h := range []int{0, 10, 23} {
		if _, ok := search(restarted(), start.Add(time.Duration(h)*time.Hour), a)[homeB]; !ok {
			t.Fatalf("gone after %d h", h)
		}
	}
	if _, ok := search(restarted(), start.Add(25*time.Hour), a)[homeB]; ok {
		t.Fatal("still listed after a day of silence")
	}
	if list, _ := readKnownSpeakersFile(t); len(list) != 1 {
		t.Errorf("the file still remembers it: %+v", list)
	}
}

func TestRememberedSpeakerIsNotListedElsewhere(t *testing.T) {
	stranger := strAt(homeA, "DEV-X", "Hotel")
	t.Run("another network", func(t *testing.T) {
		rememberedHousehold(t)
		onNetworks(t, "198.51.100.")
		if got := search(restarted(), time.Now(), strAt("198.51.100.7", "DEV-X", "Hotel")); len(got) != 1 {
			t.Errorf("list = %+v", got)
		}
	})
	t.Run("same address range, strange speaker at a known address", func(t *testing.T) {
		rememberedHousehold(t)
		if got := search(restarted(), time.Now(), stranger); len(got) != 1 {
			t.Errorf("list = %+v", got)
		}
	})
	t.Run("nobody answers, then the household does", func(t *testing.T) {
		rememberedHousehold(t)
		a := restarted()
		if got := search(a, time.Now()); len(got) != 0 {
			t.Errorf("list = %+v", got)
		}
		if got := search(a, time.Now(), strAt(homeA, homeAID, "Kitchen")); len(got) != 2 {
			t.Errorf("list = %+v", got)
		}
	})
}

func TestRememberedSpeakerIsNotListedTwice(t *testing.T) {
	rememberedHousehold(t)
	const moved = "192.0.2.77"
	got := search(restarted(), time.Now(), strAt(homeA, homeAID, "Kitchen"), strAt(moved, homeBID, "Terrace"))
	if _, old := got[homeB]; old || len(got) != 2 || got[moved].FriendlyName != "Terrace" {
		t.Errorf("moved and renamed: %+v", got)
	}
	// Found at the new address only later, after the old entry was listed.
	rememberedHousehold(t)
	a := restarted()
	search(a, time.Now(), strAt(homeA, homeAID, "Kitchen"))
	got = search(a, time.Now(), strAt(homeA, homeAID, "Kitchen"), strAt(moved, homeBID, "Terrace"))
	if _, old := got[homeB]; old || len(got) != 2 {
		t.Errorf("moved later: %+v", got)
	}
}

func TestRemovedSpeakerIsNotRemembered(t *testing.T) {
	rememberedHousehold(t)
	answersAt(t)
	a := restarted()
	search(a, time.Now(), strAt(homeA, homeAID, "Kitchen"))
	if res, err := a.RemoveSpeakerFromList(homeB); res != speakerRemoved || err != nil {
		t.Fatalf("RemoveSpeakerFromList = %q, %v", res, err)
	}
	for name, app := range map[string]*App{"this run": a, "next start": restarted()} {
		if _, ok := search(app, time.Now(), strAt(homeA, homeAID, "Kitchen"))[homeB]; ok {
			t.Errorf("%s: the removed speaker is back", name)
		}
	}
	// Removed (or reset) before the remembered ones were listed.
	rememberedHousehold(t)
	b := restarted()
	b.forgetSpeakerEntry(homeB)
	if _, ok := search(b, time.Now(), strAt(homeA, homeAID, "Kitchen"))[homeB]; ok {
		t.Error("forgotten before the first find, listed all the same")
	}
}

// A file of an older version has no names: such a line is asked at the start
// as before and never listed as a bare address.
func TestRememberedSpeakerWithoutNameIsNotListed(t *testing.T) {
	rememberedHousehold(t)
	if err := saveKnownSpeakersTo(configFile(t, "known-speakers.json"), []knownSpeaker{
		{Host: homeA, DeviceID: homeAID, Kind: "str"}, {Host: homeB, DeviceID: homeBID, Kind: "str"},
	}); err != nil {
		t.Fatal(err)
	}
	if got := search(restarted(), time.Now(), strAt(homeA, homeAID, "Kitchen")); len(got) != 1 {
		t.Errorf("list = %+v", got)
	}
}
