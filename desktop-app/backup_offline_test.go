package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/discovery"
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

// runningSpeaker is a speaker on the loopback address with one preset key, and
// the keys written to it. Every setting answers 404.
func runningSpeaker(t *testing.T) (BoxInfo, *atomic.Int32) {
	t.Helper()
	var writes atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == presetAPIPath:
			_ = json.NewEncoder(w).Encode(testPresets()[:1])
		case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, presetAPIPath+"/"):
			writes.Add(1)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	host, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	p, _ := strconv.Atoi(port)
	return BoxInfo{Host: host, Port: p, PortVerified: true, Kind: "str", DeviceID: idKitchen,
		FriendlyName: "Küche", Model: "SoundTouch 30", SerialNumber: "serial"}, &writes
}

// appKnowing is an app with box in its cache in the state of e. probes counts
// how often it was asked whether it is there, and up says whether it answers.
func appKnowing(t *testing.T, e discEntry, box BoxInfo, up bool) (a *App, probes *atomic.Int32) {
	t.Helper()
	isolateConfigDir(t)
	probes = &atomic.Int32{}
	a = fastTestApp()
	e.box = box
	a.discCache = map[string]discEntry{box.Host: e}
	a.peerCatchupAt = time.Now() // not part of this
	a.portOpenFn = func(string, int, int) bool { return false }
	a.probeSTRFn = func(_ context.Context, host string) (BoxInfo, bool) {
		probes.Add(1)
		return box, up && host == box.Host
	}
	return a, probes
}

// The marks for "off" that a running speaker carries: the refreshes paused (the
// computer slept, an update ran), or the app just started and its first search
// missed a speaker it remembers.
func staleMarks() map[string]discEntry {
	return map[string]discEntry{
		"refresh paused": {firstMiss: time.Now().Add(-3 * time.Hour)},
		"app start":      {firstMiss: time.Now(), neverAnswered: true},
	}
}

func TestARunningSpeakerWithAStaleMarkIsBackedUp(t *testing.T) {
	for name, e := range staleMarks() {
		box, _ := runningSpeaker(t)
		a, _ := appKnowing(t, e, box, true)
		doc, _, skipped, err := a.gatherBackup("[]")
		if err != nil || len(doc.Speakers) != 1 || len(skipped) != 0 {
			t.Errorf("%s: speakers %d, skipped %v, err %v", name, len(doc.Speakers), skipped, err)
		}
	}
}

func TestARunningSpeakerWithAStaleMarkIsRestored(t *testing.T) {
	for name, e := range staleMarks() {
		box, writes := runningSpeaker(t)
		a, _ := appKnowing(t, e, box, true)
		doc := backupFile{Speakers: []backupSpeaker{{Name: "Küche", DeviceID: idKitchen, Presets: testPresets()[:1]}}}
		openedBackup.mu.Lock()
		old := openedBackup.doc
		openedBackup.doc = &doc
		openedBackup.mu.Unlock()
		res, err := a.RestoreBackup(`[{"index":0,"host":"` + box.Host + `","presets":true}]`)
		openedBackup.mu.Lock()
		openedBackup.doc = old
		openedBackup.mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
		r := res["results"].([]speakerRestoreResult)
		if len(r) != 1 || r[0].Error != "" || r[0].PresetsWritten != 1 || writes.Load() != 1 {
			t.Errorf("%s: result %+v, writes %d", name, r, writes.Load())
		}
	}
}

// One round of questions, only when a speaker is marked as off, and a speaker
// that is really off keeps the mark.
func TestSpeakersAreAskedAgainOnceAndOnlyWhenOneIsOff(t *testing.T) {
	box, _ := runningSpeaker(t)
	a, probes := appKnowing(t, discEntry{}, box, true)
	if got := a.currentBackupBoxes(); len(got) != 1 || got[0].Offline || probes.Load() != 0 {
		t.Errorf("answering: %+v after %d probes", got, probes.Load())
	}
	a, probes = appKnowing(t, offEntry(), box, false)
	if got := a.currentBackupBoxes(); len(got) != 1 || !got[0].Offline || probes.Load() != 1 {
		t.Errorf("off: %+v after %d probes", got, probes.Load())
	}
}

// A backup made while the first search still runs waits for its speakers.
func TestABackupWaitsForTheFirstSearch(t *testing.T) {
	box, _ := runningSpeaker(t)
	a, _ := appKnowing(t, discEntry{}, box, true)
	found := a.discCache
	a.discCache = map[string]discEntry{}
	end := a.beginSearch()
	go func() {
		time.Sleep(200 * time.Millisecond)
		a.discMu.Lock()
		a.discCache = found
		a.discMu.Unlock()
		end()
	}()
	doc, _, _, err := a.gatherBackup(`[{"name":"Fav"}]`)
	if err != nil || len(doc.Speakers) != 1 {
		t.Fatalf("speakers %d, err %v", len(doc.Speakers), err)
	}
	// A later search is nothing to wait for, and ends without closing twice.
	a.beginSearch()()
	start := time.Now()
	a.currentBackupBoxes()
	if took := time.Since(start); took > time.Second {
		t.Errorf("waited %s with no first search running", took)
	}
}

func TestABackupDoesNotWaitForeverForTheFirstSearch(t *testing.T) {
	old := backupSearchWait
	backupSearchWait = 50 * time.Millisecond
	t.Cleanup(func() { backupSearchWait = old })
	box, _ := runningSpeaker(t)
	a, _ := appKnowing(t, discEntry{}, box, true)
	defer a.beginSearch()()
	if got := a.currentBackupBoxes(); len(got) != 1 {
		t.Fatalf("speakers %+v", got)
	}
}

// DiscoverBoxes is the search that is waited for.
func TestTheFirstSearchEndsWithDiscoverBoxes(t *testing.T) {
	isolateConfigDir(t)
	oldBrowse := browseFn
	t.Cleanup(func() { browseFn = oldBrowse })
	a := fastTestApp()
	running := false
	browseFn = func(context.Context, *slog.Logger) (<-chan discovery.Instance, error) {
		a.discMu.Lock()
		first := a.firstSearch
		a.discMu.Unlock()
		select {
		case <-first:
		default:
			running = first != nil
		}
		return nil, errors.New("no network")
	}
	_, _ = a.DiscoverBoxes(1)
	select {
	case <-a.firstSearch:
	default:
		t.Error("still counted as running after it ended")
	}
	if !running {
		t.Error("not counted as running while it ran")
	}
}
