package webui

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
	"github.com/JRpersonal/streborn/internal/zones"
)

// Switching the main speaker off while its group is being formed ends the form.
// From a user's log (v1.26.2): "standby requested by the app or phone", and 4 s
// later "wake phase: STANDBY, sending sys power" from the form.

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
	run.prevDoc = zones.Zone{Master: "MASTER", Slaves: []zones.Member{{DeviceID: "OLD", IP: "192.0.2.9"}}}
	run.hadPrevDoc = true
	if err := s.zones.Set(zones.Zone{Master: "MASTER", Slaves: []zones.Member{{DeviceID: "AAA", IP: "192.0.2.2"}}}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Millisecond)
	s.standbyStop.noteSwitchedOff(time.Now())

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

// The app's own /standby handler is what stamps it.
func TestAStandbyRequestEndsARunningForm(t *testing.T) {
	t.Parallel()
	s, woken := sleepingMaster(t)
	run := formRun(time.Now())
	time.Sleep(2 * time.Millisecond)
	s.boxStandby(httptest.NewRequest(http.MethodPost, "/api/box/power", nil), "power")
	if ans := s.zoneFormWakeMaster(run); ans == nil || *woken != 0 {
		t.Fatalf("answer = %+v, wakes = %d; want the form ended without a wake", ans, *woken)
	}
}

func TestAFormAfterASwitchOffStillWakes(t *testing.T) {
	t.Parallel()
	s, woken := sleepingMaster(t)
	s.standbyStop.noteSwitchedOff(time.Now())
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
	s.standbyStop.noteSwitchedOff(time.Now())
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
	since := time.Now()
	s.quietWakeWakeFn = func(context.Context, bool) error {
		*woken++
		time.Sleep(2 * time.Millisecond)
		s.standbyStop.noteSwitchedOff(time.Now())
		return nil
	}
	if err := s.quietWake(context.Background(), since); err != errSwitchedOff {
		t.Fatalf("quiet wake = %v, want errSwitchedOff", err)
	}
	if err := s.ensureBoxReadyErr(context.Background(), since); err != errSwitchedOff || *woken != 1 {
		t.Fatalf("plain wake = %v after %d wakes, want errSwitchedOff and only the first wake", err, *woken)
	}
}

func TestASwitchOffDuringAPairingIsNotUndone(t *testing.T) {
	t.Parallel()
	s, woken := sleepingMaster(t)
	run := &stereoPairRun{startedAt: time.Now(), ctx: context.Background(), c: boxapi.New("127.0.0.1:1")}
	time.Sleep(2 * time.Millisecond)
	s.standbyStop.noteSwitchedOff(time.Now())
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
			s.standbyStop.noteSwitchedOff(time.Now())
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
	}{{http.StatusConflict, 1, false}, {http.StatusOK, 1, true}, {http.StatusBadGateway, 2, true}} {
		asks := 0
		client := &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
			asks++
			return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(""))}, nil
		})}
		join := wakeMemberAgentAt(context.Background(), client, "192.0.2.2", slog.New(slog.DiscardHandler), memberWakePath)
		if join != tc.join || asks != tc.asks {
			t.Errorf("status %d: join = %v after %d request(s), want %v after %d", tc.status, join, asks, tc.join, tc.asks)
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
			s.standbyStop.noteSwitchedOff(time.Now())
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
	s.standbyStop.noteSwitchedOff(time.Now())
	s.resumeAfterZoneForm(zoneResume{push: lastPlayInfo{boxURL: "http://192.0.2.1:8888/stream/1"}, since: since})
	if rec.count() != 0 {
		t.Fatalf("pushed to a switched-off speaker: %v", rec.list())
	}
}

// The power key counts as well, and only when it was pressed after the start.
func TestThePowerKeyStampsASwitchOff(t *testing.T) {
	t.Parallel()
	s, _ := newPlayTestServer(t)
	s.queue = newPlayQueue()
	before := time.Now()
	time.Sleep(2 * time.Millisecond)
	key := time.Now()
	s.userActivityFn = func() time.Time { return key }
	time.Sleep(2 * time.Millisecond)
	after := time.Now()
	s.HandleEnterStandby()
	if !s.switchedOffSince(before) {
		t.Error("a power key press after the form began was not seen")
	}
	if s.switchedOffSince(after) {
		t.Error("a key press from before the form began would end it")
	}
}
