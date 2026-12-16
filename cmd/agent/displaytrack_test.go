package main

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestTrackSourceFollowsSTRsSources(t *testing.T) {
	type call struct {
		name string
		ours bool
	}
	got := make(chan call, 8)
	old := setTrackSource
	setTrackSource = func(name string, ours bool) { got <- call{name, ours} }
	t.Cleanup(func() { setTrackSource = old })

	want := map[string]bool{
		"UPNP": true, "LOCAL_INTERNET_RADIO": true,
		"STANDBY": false, "AUX": false, "BLUETOOTH": false, "TUNEIN": false,
	}
	for name := range want {
		trackOnSourceChanged("UPNP", name, nil)
	}
	for range want {
		select {
		case c := <-got:
			if want[c.name] != c.ours {
				t.Errorf("source %s: ours=%v, want %v", c.name, c.ours, want[c.name])
			}
		case <-time.After(2 * time.Second):
			t.Fatal("source never reported")
		}
	}
}

// Coming back to STR's source redraws the screen at once; staying on it or
// moving between STR's own sources does not.
func TestTrackReturnsWithSTRsSource(t *testing.T) {
	oldSet, oldRefresh := setTrackSource, refreshTrackPanel
	t.Cleanup(func() { setTrackSource, refreshTrackPanel = oldSet, oldRefresh })
	setTrackSource = func(string, bool) {}
	refreshed := make(chan struct{}, 4)
	refreshTrackPanel = func() { refreshed <- struct{}{} }
	trackOnSourceChanged("STANDBY", "UPNP", nil)
	select {
	case <-refreshed:
	case <-time.After(2 * time.Second):
		t.Fatal("return from standby did not redraw")
	}
	trackOnSourceChanged("UPNP", "LOCAL_INTERNET_RADIO", nil)
	trackOnSourceChanged("UPNP", "AUX", nil)
	select {
	case <-refreshed:
		t.Fatal("redraw without a return to STR's source")
	case <-time.After(100 * time.Millisecond):
	}
}

// STR's own preset re-sync on an idle speaker makes the firmware announce
// INVALID_SOURCE -> LOCAL_INTERNET_RADIO while nothing plays. That frame must
// not redraw the panel: it put the last library song and the clock back on a
// speaker that had finished its album (ST20, v1.19.0). The source itself is
// still taken for STR's, so a station that really starts now shows.
func TestOwnPresetWriteFrameDoesNotRedraw(t *testing.T) {
	oldSet, oldRefresh, oldOwn := setTrackSource, refreshTrackPanel, ownPresetWriteRecent
	t.Cleanup(func() { setTrackSource, refreshTrackPanel, ownPresetWriteRecent = oldSet, oldRefresh, oldOwn })
	var ours []bool
	setTrackSource = func(_ string, o bool) { ours = append(ours, o) }
	refreshed := make(chan string, 4)
	refreshTrackPanel = func() { refreshed <- "redraw" }
	ownPresetWriteRecent = func() bool { return true }

	trackOnSourceChanged("INVALID_SOURCE", "LOCAL_INTERNET_RADIO", nil)
	trackOnSourceChanged("LOCAL_INTERNET_RADIO", "INVALID_SOURCE", nil)
	trackOnSourceChanged("INVALID_SOURCE", "UPNP", nil)
	select {
	case <-refreshed:
		t.Fatal("STR's own preset write redrew the panel of an idle speaker")
	case <-time.After(100 * time.Millisecond):
	}
	if len(ours) != 3 || !ours[0] || ours[1] || !ours[2] {
		t.Fatalf("the track screen's source: ours=%v, want [true false true]", ours)
	}
}

// Without a write of STR's, the same switch is STR's source coming back and
// redraws as before; and a write does not hold back a return from standby,
// which is not the idle frame a write produces.
func TestIdleReturnRedrawsWithoutOwnWrite(t *testing.T) {
	oldSet, oldRefresh, oldOwn := setTrackSource, refreshTrackPanel, ownPresetWriteRecent
	t.Cleanup(func() { setTrackSource, refreshTrackPanel, ownPresetWriteRecent = oldSet, oldRefresh, oldOwn })
	setTrackSource = func(string, bool) {}
	refreshed := make(chan struct{}, 4)
	refreshTrackPanel = func() { refreshed <- struct{}{} }
	wait := func(what string) {
		t.Helper()
		select {
		case <-refreshed:
		case <-time.After(2 * time.Second):
			t.Fatalf("%s did not redraw", what)
		}
	}

	ownPresetWriteRecent = func() bool { return false }
	trackOnSourceChanged("INVALID_SOURCE", "LOCAL_INTERNET_RADIO", nil)
	wait("a radio station after an idle speaker")

	ownPresetWriteRecent = func() bool { return true }
	trackOnSourceChanged("STANDBY", "UPNP", nil)
	wait("a return from standby right after a preset write")
}

// Every switch reaches the panel model, after the track screen heard of it,
// so the clock can stand in on Bluetooth and AUX and never outlives them.
func TestEverySourceSwitchReachesThePanelModel(t *testing.T) {
	oldSet, oldNote, oldRefresh := setTrackSource, notePanelSource, refreshTrackPanel
	t.Cleanup(func() { setTrackSource, notePanelSource, refreshTrackPanel = oldSet, oldNote, oldRefresh })
	var order []string
	setTrackSource = func(name string, _ bool) { order = append(order, "track:"+name) }
	notePanelSource = func(name string) { order = append(order, "model:"+name) }
	refreshTrackPanel = nil
	trackOnSourceChanged("UPNP", "BLUETOOTH", nil)
	trackOnSourceChanged("BLUETOOTH", "STANDBY", nil)
	want := []string{"track:BLUETOOTH", "model:BLUETOOTH", "track:STANDBY", "model:STANDBY"}
	if strings.Join(order, ",") != strings.Join(want, ",") {
		t.Fatalf("order %v, want %v", order, want)
	}
}

func TestVolumeChangeHandsThePanelBackBriefly(t *testing.T) {
	got := make(chan time.Duration, 1)
	old := pauseTrack
	pauseTrack = func(d time.Duration, _ string) { got <- d }
	t.Cleanup(func() { pauseTrack = old })
	(&presetWsHandler{}).OnVolumeChanged(context.Background())
	select {
	case d := <-got:
		if d <= 0 {
			t.Fatalf("pause %v", d)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no pause")
	}
}

// #1784: every switch to standby asks for a look at the panel, before the
// track lets go of it (so a running overlay's own release takes over), and
// the syslog's standby does too; no other source does.
func TestStandbyAsksForAPanelLook(t *testing.T) {
	oldSet, oldWatch := setTrackSource, watchStandbyPanel
	t.Cleanup(func() { setTrackSource, watchStandbyPanel = oldSet, oldWatch })
	var order []string
	setTrackSource = func(name string, _ bool) { order = append(order, "source "+name) }
	watchStandbyPanel = func(reason string) { order = append(order, "watch "+reason) }

	trackOnSourceChanged("UPNP", "AUX", nil)
	trackOnSourceChanged("UPNP", "STANDBY", nil)
	trackOnBoxStandby()
	want := []string{"source AUX", "watch standby", "source STANDBY", "watch standby (syslog)", "source STANDBY"}
	if strings.Join(order, "|") != strings.Join(want, "|") {
		t.Fatalf("calls %q, want %q", order, want)
	}
}
