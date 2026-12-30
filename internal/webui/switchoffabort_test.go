package webui

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
	"github.com/JRpersonal/streborn/internal/zones"
)

// Switching the main speaker off while its group is being formed ends the form.
// From a user's log (v1.26.2): "standby requested by the app or phone", and 4 s
// later "wake phase: STANDBY, sending sys power" from the form.

// switchOff is a standby request the speaker took.
func switchOff(s *Server) { s.standbyStop.noteSwitchedOff(time.Now()) }

// sleepingMaster is a master in standby whose wakes are counted.
func sleepingMaster(t *testing.T) (*Server, *int) {
	t.Helper()
	zs, err := zones.Load(filepath.Join(t.TempDir(), "zone.json"))
	if err != nil {
		t.Fatal(err)
	}
	woken := new(int)
	s := &Server{boxHost: "127.0.0.1:1", zones: zs, logger: slog.New(slog.DiscardHandler)}
	s.quietWakeNowPlayingFn = func(context.Context, string) nowPlayingSnapshot { return nowPlayingSnapshot{Source: "STANDBY"} }
	s.quietWakeWakeFn = func(context.Context, bool) error { *woken++; return nil }
	s.plainWakeFn = func(context.Context) error { *woken++; return nil }
	return s, woken
}

func formRun(startedAt time.Time) *zoneFormRun {
	return &zoneFormRun{
		startedAt: startedAt, ctx: context.Background(), c: boxapi.New("127.0.0.1:1"), mode: "native",
		master: boxapi.ZoneMember{DeviceID: "MASTER", IP: "192.0.2.1"},
		slaves: []boxapi.ZoneMember{{DeviceID: "AAA", IP: "192.0.2.2"}},
		resume: &lastPlayInfo{boxURL: "http://192.0.2.1/x"},
	}
}

func TestASwitchOffDuringTheFormIsNotUndoneByItsWake(t *testing.T) {
	t.Parallel()
	s, woken := sleepingMaster(t)
	run := formRun(time.Now())
	if err := s.zones.Set(zones.Zone{Master: "MASTER", Slaves: []zones.Member{{DeviceID: "OLD", IP: "192.0.2.9"}}}); err != nil {
		t.Fatal(err)
	}
	run.prevStored = s.zones.Snapshot()
	if err := s.zones.Set(zones.Zone{Master: "MASTER", Slaves: []zones.Member{{DeviceID: "AAA", IP: "192.0.2.2"}}}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Millisecond)
	switchOff(s)

	ans := s.zoneFormWakeMaster(run)
	if *woken != 0 {
		t.Fatalf("the form woke the speaker %d time(s) after the user switched it off", *woken)
	}
	if ans == nil || ans.Status != http.StatusOK || ans.JSON["ok"] != false || ans.JSON["switchedOff"] != true || ans.JSON["error"] != switchedOffText {
		t.Fatalf("answer = %+v, want ok:false with the reason", ans)
	}
	if z, _ := s.zones.Get(); len(z.Slaves) != 1 || z.Slaves[0].DeviceID != "OLD" {
		t.Errorf("stored group = %+v, want the one from before the form", z)
	}
}

// standbyAnswers makes the speaker answer /standby with status. It replaces the
// default transport, so its tests do not run in parallel.
func standbyAnswers(t *testing.T, status int) {
	t.Helper()
	old := http.DefaultTransport
	http.DefaultTransport = roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/standby" {
			return nil, errors.New("no speaker")
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(""))}, nil
	})
	t.Cleanup(func() { http.DefaultTransport = old })
}

// The app's own /standby handler is what records it, and only when the speaker
// took it: one that refused stays on, so its group is formed.
func TestAStandbyRequestEndsARunningForm(t *testing.T) {
	for _, tc := range []struct {
		status int
		ends   bool
	}{{http.StatusOK, true}, {http.StatusInternalServerError, false}} {
		standbyAnswers(t, tc.status)
		s, woken := sleepingMaster(t)
		s.boxHost = "192.0.2.1"
		run := formRun(time.Now())
		time.Sleep(2 * time.Millisecond)
		s.boxStandby(httptest.NewRequest(http.MethodPost, "/api/box/power", nil), "power")
		ans := s.zoneFormWakeMaster(run)
		if (ans != nil) != tc.ends || (*woken == 0) != tc.ends {
			t.Errorf("standby answered %d: answer = %+v, wakes = %d; want the form ended: %v", tc.status, ans, *woken, tc.ends)
		}
	}
}

// The sleep timer: the same, through its own standby call.
func TestASleepTimerThatCouldNotSwitchOffIsNoSwitchOff(t *testing.T) {
	t.Parallel()
	for _, failure := range []error{nil, errors.New("no answer")} {
		s, _ := newPlayTestServer(t)
		s.sleepReadSourceFn = func(context.Context, string) string { return "UPNP" }
		s.sleepStandbyFn = func(context.Context, string) error { return failure }
		since := time.Now()
		time.Sleep(2 * time.Millisecond)
		s.fireSleep(s.sleep.gen)
		if got := s.switchedOffSince(since); got != (failure == nil) {
			t.Errorf("standby error %v: switched off = %v", failure, got)
		}
	}
}

// A refused request takes back only itself, not a newer one the speaker took.
func TestARefusedStandbyKeepsAnotherOne(t *testing.T) {
	t.Parallel()
	s := &Server{}
	since := time.Now().Add(-time.Second)
	undo := s.standbyStop.noteSwitchedOff(time.Now())
	s.standbyStop.noteSwitchedOff(time.Now().Add(time.Millisecond))
	undo()
	if !s.switchedOffSince(since) {
		t.Error("the switch-off the speaker took was lost")
	}
}

// From the review: a quiet wake sends its own STOP key, the firmware echoes it
// as user activity, rejects the source as not logged in and drops to STANDBY.
// Nobody switched anything off, whatever the key adjacency says.
func TestOwnKeyEchoWithALoginErrorDoesNotEndAForm(t *testing.T) {
	t.Parallel()
	for _, loginError := range []bool{true, false} {
		s, _ := newPlayTestServer(t)
		s.queue = newPlayQueue()
		since := time.Now()
		time.Sleep(2 * time.Millisecond)
		key := time.Now()
		s.userActivityFn = func() time.Time { return key }
		if loginError {
			s.loginErr.mu.Lock()
			s.loginErr.last = time.Now()
			s.loginErr.mu.Unlock()
		}
		s.HandleEnterStandby()
		if s.switchedOffSince(since) {
			t.Errorf("login error %v: a key echo next to a standby flip counts as a switch-off", loginError)
		}
	}
}

// The toggle was already out when the user switched off: the speaker gets the
// usual clean-up of a quiet wake, the form ends, and STR sends no standby of its
// own, since the user may have switched it on again by a key it cannot read.
func TestASpeakerThatCameUpAnywayIsCleanedUpAndNotSwitchedOff(t *testing.T) {
	t.Parallel()
	s, _ := sleepingMaster(t)
	// Read by the goroutine that sets the volume at the first sign of life, too.
	var up atomic.Bool
	s.quietWakeNowPlayingFn = func(context.Context, string) nowPlayingSnapshot {
		source := "STANDBY"
		if up.Load() {
			source = "TUNEIN"
		}
		return nowPlayingSnapshot{Source: source, PlayStatus: "PLAY_STATE"}
	}
	s.quietWakeWakeFn = func(context.Context, bool) error {
		time.Sleep(2 * time.Millisecond)
		switchOff(s)
		up.Store(true)
		return nil
	}
	stops := 0
	s.quietWakeStopFn = func(context.Context, string) error { stops++; return nil }
	s.pairStandbySendFn = func(context.Context, string) error { t.Error("STR switched the speaker off"); return nil }
	run := formRun(time.Now())
	if err := s.quietWakeFor(context.Background(), true, run.startedAt); err != nil {
		t.Fatalf("quiet wake = %v, want its usual clean-up", err)
	}
	if stops == 0 {
		t.Error("the station the firmware resumed was not stopped")
	}
	if s.zoneFormSwitchedOff(run, "test") == nil {
		t.Error("the form went on")
	}
}

// Choosing an input after the switch-off is newer intent, like a play.
func TestChoosingAnInputForgetsTheSwitchOff(t *testing.T) {
	t.Parallel()
	for _, status := range []int{http.StatusOK, http.StatusInternalServerError} {
		s, _ := newPlayTestServer(t)
		s.queue = newPlayQueue()
		s.sourceSelectFn = func(context.Context, string) (int, []byte, error) { return status, nil, nil }
		since := time.Now()
		time.Sleep(2 * time.Millisecond)
		switchOff(s)
		w := httptest.NewRecorder()
		s.handleBoxSource(w, httptest.NewRequest(http.MethodPut, "/api/box/source", strings.NewReader(`{"source":"AUX","sourceAccount":"AUX"}`)))
		if got := s.switchedOffSince(since); got != (status != http.StatusOK) {
			t.Errorf("select answered %d (handler %d): still switched off = %v", status, w.Code, got)
		}
	}
}

// With a temporary group in front of a permanent one, an ended form that stored
// a new permanent group leaves both records as they were.
func TestAnEndedFormRestoresBothStoredGroups(t *testing.T) {
	t.Parallel()
	s, _ := sleepingMaster(t)
	group := func(id string, permanent bool) zones.Zone {
		return zones.Zone{Master: "MASTER", Permanent: permanent, Slaves: []zones.Member{{DeviceID: id, IP: "192.0.2.9"}}}
	}
	for _, z := range []zones.Zone{group("PERM", true), group("TEMP", false)} {
		if err := s.zones.Set(z); err != nil {
			t.Fatal(err)
		}
	}
	run := formRun(time.Now())
	run.prevStored = s.zones.Snapshot()
	if err := s.zones.Set(group("CANCELLED", true)); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Millisecond)
	switchOff(s)
	if s.zoneFormSwitchedOff(run, "test") == nil {
		t.Fatal("the form was not ended")
	}
	now, _ := s.zones.Get()
	standing, ok := s.zones.Standing()
	if now.Slaves[0].DeviceID != "TEMP" || !ok || standing.Slaves[0].DeviceID != "PERM" {
		t.Errorf("stored = %+v, set aside = %+v; want TEMP in front of PERM", now, standing)
	}
}

// The rounds nobody asked for leave a member off that was switched off during
// its wake; a wake it took, or the end of the window, forgets that.
func TestTheTickLeavesASwitchedOffMemberOff(t *testing.T) {
	t.Parallel()
	z := zones.Zone{Master: "MASTER01", MasterIP: "10.0.0.1", Permanent: true,
		Slaves: []zones.Member{{DeviceID: "KITCHEN", IP: "10.0.0.2"}}}
	for name, round := range map[string]func(*Server) bool{
		"rejoin": func(s *Server) bool { return s.rejoinMissingMembers(context.Background(), z) },
		"reform": func(s *Server) bool { return s.reformAfterMemberReboot(context.Background(), z) },
	} {
		s := newRejoinServer()
		s.rejoinReadNowPlayingFn = func(_ context.Context, ip string) nowPlayingSnapshot {
			if ip == "10.0.0.1" {
				return nowPlayingSnapshot{Source: "UPNP", PlayStatus: "PLAY_STATE"}
			}
			return nowPlayingSnapshot{Source: "STANDBY"}
		}
		s.rejoinReadZoneMasterFn = func(context.Context, string) string { return "" }
		s.rejoinReadAgentUptimeFn = func(context.Context, string) int { return 60 }
		s.rejoinSelfDeviceIDFn = func(context.Context) string { return "MASTER01" }
		s.rejoinLiveZoneFn = func(context.Context, string) (boxapi.Zone, error) {
			if name == "rejoin" {
				return boxapi.Zone{Master: "MASTER01"}, nil
			}
			return boxapi.Zone{}, nil
		}
		s.noteZoneDissolved()
		s.rejoinSetZoneFn = func(context.Context, string, boxapi.ZoneMember, []boxapi.ZoneMember) error { return nil }
		wakes := 0
		s.rejoinWakeMemberFn = func(context.Context, string, *slog.Logger) { wakes++ }

		s.noteMemberSwitchedOff("10.0.0.2", true)
		round(s)
		if wakes != 0 {
			t.Errorf("%s: the member was woken again right after it was switched off", name)
		}
		s.memberSwitchedOffAt["10.0.0.2"] = time.Now().Add(-rejoinFreshBootWindow - time.Second)
		round(s)
		if wakes == 0 {
			t.Errorf("%s: the member is never woken again", name)
		}
		if _, kept := s.memberSwitchedOffAt["10.0.0.2"]; kept {
			t.Errorf("%s: a wake the member took did not forget the switch-off", name)
		}
	}
}

func TestAFormAfterASwitchOffStillWakes(t *testing.T) {
	t.Parallel()
	s, woken := sleepingMaster(t)
	switchOff(s)
	time.Sleep(2 * time.Millisecond)
	if ans := s.zoneFormWakeMaster(formRun(time.Now())); ans != nil {
		t.Fatalf("a form started after the switch-off was refused: %+v", ans)
	}
	if *woken == 0 {
		t.Fatal("a form started after the switch-off did not wake the speaker")
	}
}

// Off and on again while the form runs: the newer play wins.
func TestAPlayAfterTheSwitchOffKeepsTheForm(t *testing.T) {
	t.Parallel()
	s, _ := sleepingMaster(t)
	run := formRun(time.Now())
	time.Sleep(2 * time.Millisecond)
	switchOff(s)
	s.NoteUserPlay()
	if ans := s.zoneFormWakeMaster(run); ans != nil {
		t.Fatalf("the form was ended although the user started something since: %+v", ans)
	}
}

// A pause, STR's own STOP and a source that dropped because a group was taken
// apart are no switch-off.
func TestOtherStopsDoNotEndAForm(t *testing.T) {
	t.Parallel()
	s, _ := sleepingMaster(t)
	run := formRun(time.Now())
	time.Sleep(2 * time.Millisecond)
	s.NoteUserStop()
	s.noteStandbyStop()
	if ans := s.zoneFormWakeMaster(run); ans != nil {
		t.Fatalf("the form was ended by a stop that is no switch-off: %+v", ans)
	}
}

// The switch-off lands while the quiet wake is running: no second, plain wake.
func TestASwitchOffDuringTheWakeSendsNoSecondWake(t *testing.T) {
	t.Parallel()
	s, woken := sleepingMaster(t)
	run := formRun(time.Now())
	s.quietWakeWakeFn = func(context.Context, bool) error {
		*woken++
		time.Sleep(2 * time.Millisecond)
		switchOff(s)
		return nil
	}
	if err := s.quietWake(context.Background(), run.startedAt); err != errSwitchedOff {
		t.Fatalf("quiet wake = %v, want errSwitchedOff", err)
	}
	if ans := s.zoneFormWakeMaster(run); ans == nil || *woken != 1 {
		t.Fatalf("answer = %+v after %d wakes, want the form ended after the first wake", ans, *woken)
	}
}

func TestASwitchOffDuringAPairingIsNotUndone(t *testing.T) {
	t.Parallel()
	s, woken := sleepingMaster(t)
	run := &stereoPairRun{startedAt: time.Now(), ctx: context.Background(), c: boxapi.New("127.0.0.1:1")}
	time.Sleep(2 * time.Millisecond)
	switchOff(s)
	ans := s.stereoPairWake(run)
	if *woken != 0 || ans == nil || ans.JSON["ok"] != false || ans.JSON["switchedOff"] != true {
		t.Fatalf("answer = %+v, wakes = %d; want the pairing ended without a wake", ans, *woken)
	}
}

// A member switched off while it is being woken answers 409 and stays off.
func TestAMemberSwitchedOffWhileWakingSaysSo(t *testing.T) {
	t.Parallel()
	for _, query := range []string{"?quietifasleep=1&zonejoin=1", "?quietifasleep=1"} {
		s, _ := sleepingMaster(t)
		s.quietWakeWakeFn = func(context.Context, bool) error {
			time.Sleep(2 * time.Millisecond)
			switchOff(s)
			return nil
		}
		w := httptest.NewRecorder()
		s.handleBoxWake(w, httptest.NewRequest(http.MethodPost, "/api/box/wake"+query, nil))
		if w.Code != http.StatusConflict {
			t.Errorf("%s: status = %d, want 409", query, w.Code)
		}
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// The main speaker takes that 409 as an answer: no second request on the other
// agent port, which would be a new wake.
func TestTheMainSpeakerLeavesASwitchedOffMemberOut(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		status, asks int
		join         bool
		err          error
		sent         bool
	}{
		{http.StatusConflict, 1, false, nil, true},
		{http.StatusOK, 1, true, nil, true},
		{http.StatusBadGateway, 2, true, nil, true},
		{0, 2, true, errors.New("connection refused"), false},
		{0, 1, true, context.DeadlineExceeded, true},  // it may still be waking
		{0, 2, true, context.DeadlineExceeded, false}, // the port is dropped, nobody was asked
	} {
		asks := 0
		client := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
			asks++
			if trace := httptrace.ContextClientTrace(r.Context()); tc.sent && trace != nil {
				trace.WroteRequest(httptrace.WroteRequestInfo{})
			}
			if tc.err != nil {
				return nil, tc.err
			}
			return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(""))}, nil
		})}
		join := (&Server{}).wakeMemberAgentAt(context.Background(), client, "192.0.2.2", slog.New(slog.DiscardHandler), memberWakePath)
		if join != tc.join || asks != tc.asks {
			t.Errorf("status %d, error %v: join = %v after %d request(s), want %v after %d", tc.status, tc.err, join, asks, tc.join, tc.asks)
		}
	}
}

// The permanent group: switched off while its members wake, so no /setZone
// follows, and the next play forms the group without waiting out the cooldown.
func TestASwitchOffWhileMembersWakeStopsTheDefaultGroup(t *testing.T) {
	t.Parallel()
	s := newRejoinServer()
	s.rejoinReadNowPlayingFn = func(_ context.Context, ip string) nowPlayingSnapshot {
		if ip == "10.0.0.1" {
			return nowPlayingSnapshot{Source: "UPNP", PlayStatus: "PLAY_STATE"}
		}
		return nowPlayingSnapshot{Source: "STANDBY"}
	}
	s.rejoinReadZoneMasterFn = func(context.Context, string) string { return "" }
	off := true
	s.rejoinWakeMemberFn = func(context.Context, string, *slog.Logger) {
		time.Sleep(2 * time.Millisecond)
		if off {
			switchOff(s)
		}
	}
	sets := 0
	member := []boxapi.ZoneMember{{DeviceID: "KITCHEN", IP: "10.0.0.2"}}
	s.rejoinLiveZoneFn = func(context.Context, string) (boxapi.Zone, error) {
		if sets == 0 {
			return boxapi.Zone{}, nil
		}
		return boxapi.Zone{Master: "MASTER01", Members: member}, nil
	}
	s.rejoinSetZoneFn = func(context.Context, string, boxapi.ZoneMember, []boxapi.ZoneMember) error { sets++; return nil }
	z := zones.Zone{Master: "MASTER01", MasterIP: "10.0.0.1", Permanent: true,
		Slaves: []zones.Member{{DeviceID: "KITCHEN", IP: "10.0.0.2"}}}

	s.formDefaultGroupOnPlay(z)
	if sets != 0 {
		t.Fatal("the group was formed on a speaker the user had switched off")
	}
	off = false
	s.formDefaultGroupOnPlay(z)
	if sets != 1 {
		t.Fatalf("the next play formed the group %d time(s), want 1", sets)
	}
}

// A form outlasts the 6 s stop window, so the restart of the music asks for a
// switch-off since the form began.
func TestTheMusicIsNotRestartedOnASwitchedOffSpeaker(t *testing.T) {
	t.Parallel()
	s, rec := newPlayTestServer(t)
	shrinkZoneFormResumeSettle(s)
	s.playStateFn = func() (bool, bool) { return true, false }
	since := time.Now()
	time.Sleep(2 * time.Millisecond)
	switchOff(s)
	s.resumeAfterZoneForm(zoneResume{push: lastPlayInfo{boxURL: "http://192.0.2.1:8888/stream/1"}, since: since})
	if rec.count() != 0 {
		t.Fatalf("pushed to a switched-off speaker: %v", rec.list())
	}
}

// 5510: the stale pair is not cleared for a pairing that will not follow.
func TestASwitchOffBeforeTheStalePairIsClearedLeavesItAlone(t *testing.T) {
	t.Parallel()
	s, _ := sleepingMaster(t)
	var paths []string
	c := boxapi.New("192.0.2.1")
	c.HTTP = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		paths = append(paths, r.URL.Path)
		time.Sleep(2 * time.Millisecond)
		switchOff(s)
		body := `<errors deviceID="AABBCCDDEEFF"><error value="5510" name="GROUP_ALREADY_EXISTS" severity="Unknown">x</error></errors>`
		return &http.Response{StatusCode: http.StatusInternalServerError, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	run := &stereoPairRun{startedAt: time.Now(), ctx: context.Background(), c: c}
	ans := s.stereoPairAddGroup(run)
	if ans == nil || ans.JSON["switchedOff"] != true || len(paths) != 1 {
		t.Fatalf("answer = %+v after %v, want the pairing ended after the one addGroup", ans, paths)
	}
}
