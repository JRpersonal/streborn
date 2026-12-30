package main

import (
	"context"
	"testing"
	"time"
)

const silentHost = "192.0.2.71"

func silentStock(host, id string) BoxInfo {
	return BoxInfo{Host: host, Port: 8090, Kind: "stock", DeviceID: id, Name: "SoundTouch", Model: "SoundTouch Portable"}
}

// cycle replays what DiscoverBoxes does with the sightings of one search.
func cycle(a *App, now time.Time, seen map[string]BoxInfo, answered map[string]bool) map[string]BoxInfo {
	silent := takeSilentAnnouncements(seen, answered)
	a.noteSilentAnnouncements(now, seen, silent)
	a.discMu.Lock()
	a.mergeDiscoveryCacheLocked(now, seen, nil)
	a.discMu.Unlock()
	return seen
}

func TestAnnouncedSpeakerThatAnswersNowhereIsNotReachable(t *testing.T) {
	ownJournal(t)
	announcedAnswers(t, nil)
	a := testApp()
	now := time.Now()
	for i := 0; i < 3; i++ {
		got := cycle(a, now.Add(time.Duration(i)*time.Minute), map[string]BoxInfo{silentHost: silentStock(silentHost, "DEV71")}, nil)
		b, ok := got[silentHost]
		if !ok || !b.Offline || b.OfflineSinceSec != 0 || b.Kind != "stock" {
			t.Fatalf("search %d: listed, not reachable, without a last-seen age: %+v", i, b)
		}
	}
	if a.discCache[silentHost].box.Offline {
		t.Fatal("the cached record stays clean")
	}
	if !a.announcedSilently(silentHost) {
		t.Fatal("the announcement is remembered as a sign of the speaker")
	}
	if len(a.strKnown) != 0 {
		t.Fatal("an announcement confirms no STR")
	}
}

// The way back needs no new search and no new timer: the refresh of the known
// speakers asks the port.
func TestAnnouncedSpeakerBecomesReadyOnceItsPortAnswers(t *testing.T) {
	ownJournal(t)
	announcedAnswers(t, nil)
	a := testApp()
	cycle(a, time.Now(), map[string]BoxInfo{silentHost: silentStock(silentHost, "DEV71")}, nil)
	a.probeSTRFn = func(context.Context, string) (BoxInfo, bool) { return BoxInfo{}, false }
	open := map[int]bool{}
	a.portOpenFn = func(_ string, port, _ int) bool { return open[port] }
	refresh := func() BoxInfo {
		t.Helper()
		list, err := a.RefreshKnownBoxes()
		if err != nil || len(list) != 1 {
			t.Fatalf("list %+v err %v", list, err)
		}
		return list[0]
	}
	if b := refresh(); !b.Offline {
		t.Fatalf("still starting up: %+v", b)
	}
	open[8090] = true
	if b := refresh(); b.Offline || b.Unreachable || b.Kind != "stock" {
		t.Fatalf("its Bose API answers, so it is ready: %+v", b)
	}
	if a.announcedSilently(silentHost) {
		t.Fatal("an answer ends the silent announcement")
	}
	// From here on it is an ordinary entry with its reboot grace.
	open[8090] = false
	if b := refresh(); b.Offline || !b.Unreachable {
		t.Fatalf("one missed refresh is no reason to grey it out: %+v", b)
	}
}

func TestHealthyStockSpeakerStaysReady(t *testing.T) {
	ownJournal(t)
	for name, c := range map[string]struct{ answered, open map[string]bool }{
		"a probe reached it":                       {answered: map[string]bool{silentHost: true}},
		"the sweep missed it, its port opens late": {open: map[string]bool{silentHost: true}},
	} {
		announcedAnswers(t, c.open)
		a := testApp()
		b := cycle(a, time.Now(), map[string]BoxInfo{silentHost: silentStock(silentHost, "DEV71")}, c.answered)[silentHost]
		if b.Offline || b.Unreachable || b.Kind != "stock" {
			t.Errorf("%s: %+v", name, b)
		}
	}
}

// A speaker that answered a moment ago is slow or restarting, not gone.
func TestSilentAnnouncementKeepsTheGraceOfAKnownSpeaker(t *testing.T) {
	ownJournal(t)
	announcedAnswers(t, nil)
	a := testApp()
	now := time.Now()
	box := func() map[string]BoxInfo { return map[string]BoxInfo{silentHost: silentStock(silentHost, "DEV71")} }
	cycle(a, now, box(), map[string]bool{silentHost: true})
	if b := cycle(a, now.Add(time.Minute), box(), nil)[silentHost]; b.Offline || !b.Unreachable {
		t.Fatalf("inside the grace: %+v", b)
	}
	// Announcements do not restart the grace.
	if b := cycle(a, now.Add(time.Minute+discoveryStickyTTL+time.Second), box(), nil)[silentHost]; !b.Offline || b.OfflineSinceSec == 0 {
		t.Fatalf("past the grace: %+v", b)
	}
}

func TestSilentAnnouncementOfASpeakerKnownElsewhere(t *testing.T) {
	ownJournal(t)
	announcedAnswers(t, nil)
	const live = "192.0.2.72"
	a := testApp()
	now := time.Now()
	// A stale announcement at the old address of a speaker that answers.
	got := cycle(a, now, map[string]BoxInfo{silentHost: silentStock(silentHost, "DEV71"), live: silentStock(live, "DEV71")}, map[string]bool{live: true})
	if len(got) != 1 || got[live].Offline {
		t.Fatalf("one speaker, at the address that answers: %+v", got)
	}
	// The same announcement in a search that missed the live address.
	got = cycle(a, now.Add(time.Minute), map[string]BoxInfo{silentHost: silentStock(silentHost, "DEV71")}, nil)
	if _, dup := got[silentHost]; dup || len(got) != 1 {
		t.Fatalf("the speaker must not appear twice: %+v", got)
	}
}

// An STR speaker remembered by its id that announces itself at a new address
// without answering is an STR speaker that is not reachable, not a Bose
// original to set up, and the announcement does not confirm it as STR.
func TestSilentAnnouncementOfARememberedSTRSpeaker(t *testing.T) {
	ownJournal(t)
	announcedAnswers(t, nil)
	a := testApp()
	now := time.Now()
	memo := now.Add(-time.Hour)
	a.strKnown = map[string]discEntry{"DEV71": {box: BoxInfo{Host: "192.0.2.72", Port: 8888, Kind: "str", DeviceID: "DEV71", Version: "v1.5.5"}, seen: memo}}
	for i := 0; i < 2; i++ {
		b := cycle(a, now, map[string]BoxInfo{silentHost: silentStock(silentHost, "DEV71")}, nil)[silentHost]
		if b.Kind != "str" || !b.Offline {
			t.Fatalf("search %d: %+v", i, b)
		}
	}
	if !a.strKnown["DEV71"].seen.Equal(memo) || a.discCache[silentHost].box.Offline {
		t.Fatal("the memory keeps its time and the cached record stays clean")
	}
}
