package main

import (
	"net/http"
	"testing"
	"time"
)

// missAt runs one cycle that reaches nobody and returns what is served for host.
func missAt(a *App, now time.Time, host string) BoxInfo {
	seen := map[string]BoxInfo{}
	a.discMu.Lock()
	defer a.discMu.Unlock()
	a.mergeDiscoveryCacheLocked(now, seen, nil)
	return seen[host]
}

func offlineTestApp(host string) *App {
	a := testApp()
	a.discCache = map[string]discEntry{
		host: {box: BoxInfo{Host: host, Kind: "str", DeviceID: "DEV90", Port: 8888}, seen: time.Now()},
	}
	return a
}

// An unplugged speaker kept showing "Standby" for six minutes after the app had
// noticed that it was gone (discussion #1587). With the refresh once a minute it
// is offline on the third one that misses it, and not before.
func TestUnpluggedSpeakerIsOfflineOnTheThirdMissedMinute(t *testing.T) {
	const host = "192.0.2.90"
	a := offlineTestApp(host)
	start := time.Now()
	for i, want := range []bool{false, false, true, true} {
		b := missAt(a, start.Add(time.Duration(i)*time.Minute), host)
		if b.Host == "" || !b.Unreachable || b.Offline != want {
			t.Errorf("minute %d: offline = %v, want %v (%+v)", i, b.Offline, want, b)
		}
	}
}

// Two missed refreshes and an answer: a short dropout never greys the tile out,
// and the next streak starts from zero.
func TestShortDropoutNeverShowsOffline(t *testing.T) {
	const host = "192.0.2.90"
	a := offlineTestApp(host)
	now := time.Now()
	for round := 0; round < 3; round++ {
		for i := 0; i < 2; i++ {
			if b := missAt(a, now, host); b.Offline {
				t.Fatalf("round %d, miss %d: offline during a short dropout", round, i)
			}
			now = now.Add(time.Minute)
		}
		a.discMu.Lock()
		a.mergeDiscoveryCacheLocked(now, map[string]BoxInfo{host: {Host: host, Kind: "str", DeviceID: "DEV90"}}, nil)
		a.discMu.Unlock()
		now = now.Add(time.Minute)
	}
}

// A speaker this app restarts is expected to be silent: it keeps its tile for
// the whole restart grace, also after the note about the restart ran out.
func TestSpeakerThisAppRestartsKeepsTheLongGrace(t *testing.T) {
	const host = "192.0.2.90"
	cases := map[string]struct{ begin, end func(a *App) }{
		"restart asked for": {
			begin: func(a *App) { a.noteRestartRequested(host) },
			end:   func(a *App) { a.restartRequested.Delete(host) },
		},
		"install or firmware update writing": {
			begin: func(*App) {
				writesInFlight.mu.Lock()
				writesInFlight.busy[host] = "a firmware update"
				writesInFlight.mu.Unlock()
			},
			end: func(*App) {
				writesInFlight.mu.Lock()
				delete(writesInFlight.busy, host)
				writesInFlight.mu.Unlock()
			},
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			a := offlineTestApp(host)
			start := time.Now()
			c.begin(a)
			t.Cleanup(func() { c.end(a) })
			missAt(a, start, host)
			c.end(a)
			if b := missAt(a, start.Add(discoveryRestartGrace-time.Second), host); b.Offline || !b.Unreachable {
				t.Errorf("greyed out inside the restart: %+v", b)
			}
			if b := missAt(a, start.Add(discoveryRestartGrace+time.Second), host); !b.Offline {
				t.Error("a speaker that never came back has to turn offline")
			}
		})
	}
}

// After an update the pin covers the first minutes; a slow speaker still
// silent when it runs out gets the restart grace on top, as before.
func TestUpdatedSpeakerKeepsTheRestartGraceAfterItsPin(t *testing.T) {
	const host = "192.0.2.90"
	a := offlineTestApp(host)
	a.notePostOTA(host)
	start := time.Now()
	end := start.Add(otaRebootGrace + time.Minute)
	for now := start; now.Before(end.Add(discoveryRestartGrace - time.Minute)); now = now.Add(time.Minute) {
		if b := missAt(a, now, host); b.Offline {
			t.Fatalf("offline %s after the update started", now.Sub(start))
		}
	}
	if b := missAt(a, end.Add(discoveryRestartGrace+time.Minute), host); !b.Offline {
		t.Error("a speaker that never came back has to turn offline")
	}
}

// A slow upload can outlast the update's pin. The restart that follows the push
// is known all the same.
func TestPushedUpdateCountsAsARestart(t *testing.T) {
	useTempJournal(t)
	never := func(int32) bool { return false }
	a, host, port, _ := busySpeaker(t, false, never, http.StatusOK)
	p := &agentPush{a: a, host: host, port: port, bin: []byte("agent"), before: map[string]string{"version": "v1.0.1"}}
	if err := p.uploadOrSSH(); err != nil {
		t.Fatal(err)
	}
	if a.restartRequestedAt(host).IsZero() {
		t.Error("the restart after the push was not noted")
	}
	a, host, port, _ = busySpeaker(t, false, func(int32) bool { return true }, http.StatusOK)
	p = &agentPush{a: a, host: host, port: port, bin: []byte("agent"), before: map[string]string{"version": "v1.0.1"}}
	if err := p.uploadOrSSH(); err == nil || !a.restartRequestedAt(host).IsZero() {
		t.Errorf("err = %v; a refused push restarts nothing", err)
	}
}
