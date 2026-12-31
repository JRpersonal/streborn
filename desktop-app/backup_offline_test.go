package main

import (
	"reflect"
	"sync"
	"testing"
	"time"
)

// backupHousehold is an app whose discovery cache holds the test household:
// the kitchen answers, the bedroom is in the state of bedroom.
func backupHousehold(bedroom discEntry) *App {
	hh := household()
	bedroom.box = hh[1]
	return &App{discCache: map[string]discEntry{hh[0].Host: {box: hh[0]}, hh[1].Host: bedroom}}
}

func offEntry() discEntry {
	return discEntry{firstMiss: time.Now().Add(-discoveryStickyTTL - time.Minute)}
}

// The mark for a speaker that is off lives on the cache entry, not on the
// record inside it. The backup read the record and so asked every such speaker
// and waited out its timeouts.
func TestABackupDoesNotAskASpeakerThatIsOff(t *testing.T) {
	for name, e := range map[string]discEntry{
		"off":        offEntry(),
		"remembered": {firstMiss: time.Now(), neverAnswered: true},
	} {
		var mu sync.Mutex
		var asked []string
		rd := backupReader{presets: func(b BoxInfo) ([]Preset, error) {
			mu.Lock()
			asked = append(asked, b.Host)
			mu.Unlock()
			return testPresets(), nil
		}}
		doc, _, skipped, err := buildBackup("", backupHousehold(e).backupBoxes(), rd)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(asked, []string{"192.0.2.10"}) {
			t.Errorf("%s: asked %v", name, asked)
		}
		if len(doc.Speakers) != 1 || !reflect.DeepEqual(skipped, []string{"Schlafzimmer"}) {
			t.Errorf("%s: speakers %d, skipped %v", name, len(doc.Speakers), skipped)
		}
	}
}

// A speaker that only missed a probe a moment ago is still asked.
func TestABackupAsksASpeakerThatMissedAProbe(t *testing.T) {
	a := backupHousehold(discEntry{firstMiss: time.Now().Add(-time.Second)})
	rd := backupReader{presets: func(BoxInfo) ([]Preset, error) { return testPresets(), nil }}
	doc, _, skipped, err := buildBackup("", a.backupBoxes(), rd)
	if err != nil || len(doc.Speakers) != 2 || len(skipped) != 0 {
		t.Fatalf("speakers %d, skipped %v, err %v", len(doc.Speakers), skipped, err)
	}
}

func TestARestoreOntoASpeakerThatIsOffSaysSo(t *testing.T) {
	boxes := backupHousehold(offEntry()).backupBoxes()
	doc := backupFile{Speakers: []backupSpeaker{{Name: "Schlafzimmer", DeviceID: idBedroom, Presets: testPresets()}}}
	h := &restoreHarness{speakers: map[string]*fakeSpeaker{}}
	res := restoreBackup(doc, []restoreRow{{Index: 0, Host: "192.0.2.11", Presets: true}}, boxes, h.deps())
	if len(res) != 1 || res[0].Error != "offline" || len(h.written) != 0 {
		t.Fatalf("result %+v, written %v", res, h.written)
	}
	// The dialog's list of targets marks it as well.
	marked := map[string]bool{}
	for _, v := range backupPreview(doc, boxes)["boxes"].([]backupBoxView) {
		marked[v.Host] = v.Offline
	}
	if want := map[string]bool{"192.0.2.10": false, "192.0.2.11": true}; !reflect.DeepEqual(marked, want) {
		t.Errorf("offline marks %v, want %v", marked, want)
	}
}

// The rule for "off" is the one the served list follows.
func TestOffInTheCacheIsOffInTheServedList(t *testing.T) {
	now := time.Now()
	for name, e := range map[string]discEntry{
		"answering":        {},
		"in grace":         {firstMiss: now.Add(-discoveryStickyTTL + time.Second)},
		"past grace":       {firstMiss: now.Add(-discoveryStickyTTL - time.Second)},
		"restarting":       {firstMiss: now.Add(-discoveryStickyTTL - time.Second), restarting: true},
		"past its restart": {firstMiss: now.Add(-discoveryRestartGrace - time.Second), restarting: true},
		"remembered":       {firstMiss: now, neverAnswered: true},
	} {
		e.box = household()[0]
		host := e.box.Host
		a := &App{discCache: map[string]discEntry{host: e}}
		seen := map[string]BoxInfo{}
		a.discMu.Lock()
		a.readdOrEvictLocked(now, seen, map[string]string{})
		a.discMu.Unlock()
		if got, want := e.offlineAt(now), seen[host].Offline; got != want {
			t.Errorf("%s: offlineAt %v, served Offline %v", name, got, want)
		}
	}
}
