package main

import (
	"context"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/discovery"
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
	t.Run("the household answers, but this computer is not in its network", func(t *testing.T) {
		rememberedHousehold(t)
		onNetworks(t, "198.51.100.")
		if got := search(restarted(), time.Now(), strAt(homeA, homeAID, "Kitchen")); len(got) != 1 {
			t.Errorf("list = %+v", got)
		}
	})
	t.Run("a new speaker answers first, then the household does", func(t *testing.T) {
		rememberedHousehold(t)
		a := restarted()
		bought := strAt("192.0.2.50", "DEV-NEW", "New")
		if got := search(a, time.Now(), bought); len(got) != 1 {
			t.Errorf("list = %+v", got)
		}
		if b := search(a, time.Now(), bought, strAt(homeA, homeAID, "Kitchen"))[homeB]; !b.Offline {
			t.Errorf("the missing one was forgotten: %+v", b)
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

// A remembered STR speaker that hangs may still announce itself with the stock
// Bose service. That must not turn it into a Bose original, in the list or in
// the file.
func TestHungRememberedSpeakerStaysAnSTRSpeaker(t *testing.T) {
	rememberedHousehold(t)
	announcedAnswers(t, nil)
	const moved = "192.0.2.78"
	for name, host := range map[string]string{"at its address": homeB, "at a new address": moved} {
		t.Run(name, func(t *testing.T) {
			rememberedHousehold(t)
			a := restarted()
			seen := map[string]BoxInfo{homeA: strAt(homeA, homeAID, "Kitchen")}
			silent := map[string]BoxInfo{host: {Host: host, Port: 8090, Kind: "stock", DeviceID: homeBID, Name: "SoundTouch"}}
			now := time.Now()
			a.noteSilentAnnouncements(now, seen, silent)
			a.joinRememberedSpeakers(now, seen)
			a.mergeDiscoveryCacheWith(seen, nil)
			b := seen[host]
			if b.Kind != "str" || !b.Offline || b.FriendlyName != "Porch" || b.Port != 8888 || b.Host != host || len(seen) != 2 {
				t.Fatalf("list = %+v", seen)
			}
			if !a.announcedSilently(host) {
				t.Error("the announcement is lost")
			}
			a.writeKnownSpeakers(false)
			list, _ := readKnownSpeakersFile(t)
			for _, k := range list {
				if k.DeviceID == homeBID && (k.Kind != "str" || k.Name != "Porch") {
					t.Errorf("saved as %+v", k)
				}
			}
			if _, confirmed := a.strKnown[homeBID]; confirmed {
				t.Error("an announcement confirms no STR")
			}
		})
	}
}

// missingInFile waits for the write in the background and says whether the file
// has the speaker as missing.
func missingInFile(t *testing.T, id string, want bool) bool {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		list, _ := readKnownSpeakersFile(t)
		for _, k := range list {
			if k.DeviceID == id && (k.MissingSince != nil) == want {
				return true
			}
		}
	}
	return false
}

// The whole search and the refresh, not only their parts: the file is read
// before the search rewrites it, the missing speaker is listed, and both write
// down what they found.
func TestSearchAndRefreshKeepTheRememberedList(t *testing.T) {
	isolateConfigDir(t)
	ownJournal(t)
	onNetworks(t, "127.0.0.")
	oldBrowse, oldSweep, oldKnown := browseFn, sweepSubnetsFn, probeKnownSpeakersFn
	t.Cleanup(func() { browseFn, sweepSubnetsFn, probeKnownSpeakersFn = oldBrowse, oldSweep, oldKnown })
	browseFn = func(context.Context, *slog.Logger) (<-chan discovery.Instance, error) {
		ch := make(chan discovery.Instance)
		close(ch)
		return ch, nil
	}
	sweepSubnetsFn = func(context.Context, []string, func(string)) {}
	here, gone := strAt("127.0.0.41", homeAID, "Kitchen"), strAt("127.0.0.42", homeBID, "Porch")
	here.SerialNumber, gone.SerialNumber = "serial-a", "serial-b"
	probeKnownSpeakersFn = func(_ context.Context, _ *slog.Logger, hits chan<- BoxInfo) {
		hits <- here
		close(hits)
	}
	if err := saveKnownSpeakersTo(configFile(t, "known-speakers.json"), []knownSpeaker{
		rememberSpeaker(discEntry{box: here}), rememberSpeaker(discEntry{box: gone}),
	}); err != nil {
		t.Fatal(err)
	}

	a := fastTestApp()
	out, err := a.DiscoverBoxes(1)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 2 || out[0].Offline || out[1].Host != gone.Host || !out[1].Offline {
		t.Fatalf("list after the search = %+v", out)
	}
	if !missingInFile(t, homeBID, true) {
		t.Error("the search did not write down who is missing")
	}

	a.portOpenFn = func(string, int, int) bool { return false }
	a.probeSTRFn = func(_ context.Context, host string) (BoxInfo, bool) {
		if host == gone.Host {
			return gone, true
		}
		return here, host == here.Host
	}
	if _, err := a.RefreshKnownBoxes(); err != nil {
		t.Fatal(err)
	}
	if !missingInFile(t, homeBID, false) {
		t.Error("the refresh did not write down that the speaker is back")
	}
}

// Windows refuses to replace a file somebody reads. A short refusal is waited
// out, and after a long one the next write brings the content, though nothing
// changed in between.
func TestRefusedRenameLosesNoSave(t *testing.T) {
	isolateConfigDir(t)
	refuse := 0
	renameKnownSpeakersFn = func(from, to string) error {
		if refuse > 0 {
			refuse--
			return os.ErrPermission
		}
		return os.Rename(from, to)
	}
	t.Cleanup(func() { renameKnownSpeakersFn = os.Rename })
	for name, c := range map[string]struct {
		refusals int
		first    bool
	}{
		"short": {knownSpeakersRenameTries - 1, true},
		"long":  {knownSpeakersRenameTries, false},
	} {
		t.Run(name, func(t *testing.T) {
			isolateConfigDir(t)
			a := moveTestApp()
			a.discCache[homeA] = discEntry{box: strAt(homeA, homeAID, "Kitchen"), seen: time.Now()}
			refuse = c.refusals
			a.writeKnownSpeakers(false)
			if _, ok := readKnownSpeakersFile(t); ok != c.first {
				t.Fatalf("written by the first save = %v, want %v", ok, c.first)
			}
			a.writeKnownSpeakers(false)
			if list, ok := readKnownSpeakersFile(t); !ok || len(list) != 1 {
				t.Errorf("after the second save: %v (present %v)", list, ok)
			}
		})
	}
}

// An uninstall forgets the speaker by its id too, at whatever address it was
// remembered.
func TestSpeakerForgottenByIDIsNotRemembered(t *testing.T) {
	rememberedHousehold(t)
	a := restarted()
	a.forgetSTRDevice(homeBID)
	if got := search(a, time.Now(), strAt(homeA, homeAID, "Kitchen")); len(got) != 1 {
		t.Errorf("list = %+v", got)
	}
}
