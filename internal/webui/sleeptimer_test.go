package webui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/zones"

	"github.com/JRpersonal/streborn/internal/boxapi"
)

// fakeZoneStore gives the server a persisted group with the given member IPs.
// The sleep timer reads membership from the PERSISTED zone, like the group
// volume does, because the firmware's own zone endpoint answers on some chassis
// and not on others.
func fakeZoneStore(t *testing.T, memberIPs ...string) *zones.Store {
	t.Helper()
	st, err := zones.Load(filepath.Join(t.TempDir(), "zones.json"))
	if err != nil {
		t.Fatalf("could not open the test zone store: %v", err)
	}
	z := zones.Zone{Master: "DEV-SELF", MasterIP: "192.0.2.10"}
	for _, ip := range memberIPs {
		z.Slaves = append(z.Slaves, zones.Member{DeviceID: "DEV-" + ip, IP: ip, Role: "member"})
	}
	if err := st.Set(z); err != nil {
		t.Fatalf("could not build the test zone: %v", err)
	}
	return st
}

func newSleepServer() *Server {
	return &Server{
		logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		boxHost: "192.0.2.10",
	}
}

// fakeBox installs the test seams on a server and records what the timer did.
// Without these the box calls go to a fixed firmware port that no test server
// can occupy, so every case would take the "cannot read it, stand down" path
// and prove nothing. The seams live on the server, so nothing is shared
// between tests and nothing needs restoring.
type fakeBox struct {
	mu       sync.Mutex
	source   string
	standbys []string
	fail     map[string]bool
	// pushes records what the group countdown sent to whom.
	pushes []sentPush
	// off marks the speakers switched off, which report STANDBY from then on.
	off map[string]bool
	// levels is each speaker's level (absent = 0, which the fade leaves
	// alone); events records level writes ("set <host> <n>") and switch-offs
	// ("off <host>") in order, for the fade tests (sleepfade_test.go).
	levels map[string]int
	events []string
	// onSet runs after each level write, under the lock: a test's stand-in
	// for a person touching the volume during the fade.
	onSet func(f *fakeBox, host string, level int)
}

type sentPush struct {
	ip  string
	msg sleepPeerMsg
}

func (f *fakeBox) install(s *Server) {
	s.sleepReadSourceFn = func(_ context.Context, host string) string {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.off[host] {
			return "STANDBY"
		}
		return f.source
	}
	s.sleepStandbyFn = func(_ context.Context, host string) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.fail[host] {
			return errors.New("unreachable")
		}
		f.standbys = append(f.standbys, host)
		if f.off == nil {
			f.off = map[string]bool{}
		}
		f.off[host] = true
		f.events = append(f.events, "off "+host)
		return nil
	}
	s.sleepVolumeFn = func(_ context.Context, host string) (int, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.levels[host], nil
	}
	s.sleepSetVolumeFn = func(_ context.Context, host string, level int) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.levels == nil {
			f.levels = map[string]int{}
		}
		f.levels[host] = level
		f.events = append(f.events, fmt.Sprintf("set %s %d", host, level))
		if f.onSet != nil {
			f.onSet(f, host, level)
		}
		return nil
	}
	s.sleepFadePoll = time.Millisecond
	// The countdown push to the group members runs in line and is recorded:
	// otherwise it would dial the test addresses from a goroutine that
	// outlives the test.
	s.sleepPushPeerFn = func(_ context.Context, ip string, msg sleepPeerMsg) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.pushes = append(f.pushes, sentPush{ip, msg})
		return nil
	}
	s.goSleepPushFn = func(fn func()) { fn() }
}

func (f *fakeBox) offList() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.standbys...)
}

func sleepGet(t *testing.T, s *Server) map[string]any {
	t.Helper()
	w := httptest.NewRecorder()
	s.handleSleep(w, httptest.NewRequest(http.MethodGet, "/api/box/sleep", nil))
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("status is not JSON: %v (%s)", err, w.Body.String())
	}
	return out
}

func sleepPost(t *testing.T, s *Server, body string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	s.handleSleep(w, httptest.NewRequest(http.MethodPost, "/api/box/sleep", strings.NewReader(body)))
	return w
}

// waitFor gives the timer callback a moment without pinning a fixed sleep.
func waitFor(cond func() bool) bool {
	for i := 0; i < 100; i++ {
		if cond() {
			return true
		}
		time.Sleep(5 * time.Millisecond)
	}
	return cond()
}

func TestSleepArmsAndReports(t *testing.T) {
	t.Parallel()
	s := newSleepServer()
	if got := sleepGet(t, s)["active"]; got != false {
		t.Errorf("a fresh server reports active=%v, want false", got)
	}
	sleepPost(t, s, `{"minutes":30}`)
	st := sleepGet(t, s)
	if st["active"] != true {
		t.Fatalf("after arming: active=%v", st["active"])
	}
	rem, _ := st["remainingSec"].(float64)
	if rem < 1700 || rem > 1800 {
		t.Errorf("remainingSec = %v, want about 1800", rem)
	}
	if st["group"] != false {
		t.Errorf("group = %v, want false", st["group"])
	}
}

// DELETE and "0 minutes" are the same intent: the phone sends one, a script may
// send the other.
func TestSleepCancels(t *testing.T) {
	t.Parallel()
	s := newSleepServer()
	sleepPost(t, s, `{"minutes":30}`)
	w := httptest.NewRecorder()
	s.handleSleep(w, httptest.NewRequest(http.MethodDelete, "/api/box/sleep", nil))
	if sleepGet(t, s)["active"] != false {
		t.Error("DELETE did not cancel the timer")
	}

	sleepPost(t, s, `{"minutes":30}`)
	sleepPost(t, s, `{"minutes":0}`)
	if sleepGet(t, s)["active"] != false {
		t.Error("minutes:0 did not cancel the timer")
	}
}

func TestSleepRejectsAnAbsurdDuration(t *testing.T) {
	t.Parallel()
	s := newSleepServer()
	if w := sleepPost(t, s, `{"minutes":100000}`); w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", w.Code)
	}
	if sleepGet(t, s)["active"] != false {
		t.Error("a rejected value armed the timer anyway")
	}
}

// The rule the whole design turns on: a speaker that fell asleep by itself is
// left alone. On some chassis the request itself is what wakes it, so acting
// here would make the sleep timer the reason a speaker is awake.
func TestSleepStandsDownWhenTheSpeakerIsAlreadyInStandby(t *testing.T) {
	t.Parallel()
	f := &fakeBox{source: "STANDBY"}
	s := newSleepServer()
	f.install(s)

	s.armSleep(10*time.Millisecond, false)
	time.Sleep(150 * time.Millisecond)
	if got := f.offList(); len(got) != 0 {
		t.Errorf("a sleeping speaker was sent a power-off (%v); it must be left alone", got)
	}
	if sleepGet(t, s)["active"] != false {
		t.Error("the timer stayed armed after standing down")
	}
}

// Unreadable is the same case: if we cannot tell what the speaker is doing, we
// do not act.
func TestSleepStandsDownWhenTheSpeakerCannotBeRead(t *testing.T) {
	t.Parallel()
	f := &fakeBox{source: ""}
	s := newSleepServer()
	f.install(s)

	s.armSleep(10*time.Millisecond, false)
	time.Sleep(150 * time.Millisecond)
	if got := f.offList(); len(got) != 0 {
		t.Errorf("an unreadable speaker was switched off anyway: %v", got)
	}
}

func TestSleepSwitchesAPlayingSpeakerOff(t *testing.T) {
	t.Parallel()
	f := &fakeBox{source: "UPNP"}
	s := newSleepServer()
	f.install(s)

	s.armSleep(10*time.Millisecond, false)
	if !waitFor(func() bool { return len(f.offList()) == 1 }) {
		t.Fatalf("standby calls = %v, want exactly the speaker itself", f.offList())
	}
	if got := f.offList()[0]; got != "192.0.2.10" {
		t.Errorf("switched off %q, want the speaker this page belongs to", got)
	}
	if sleepGet(t, s)["active"] != false {
		t.Error("the timer stayed armed after firing")
	}
}

// Re-arming replaces the old timer. If the old one still fired, the speaker
// would switch off at a time the user had already changed.
func TestSleepReArmingCancelsTheOldTimer(t *testing.T) {
	t.Parallel()
	f := &fakeBox{source: "UPNP"}
	s := newSleepServer()
	f.install(s)

	s.armSleep(15*time.Millisecond, false)
	s.armSleep(10*time.Second, false)
	time.Sleep(150 * time.Millisecond)
	if got := f.offList(); len(got) != 0 {
		t.Errorf("the replaced timer still switched the speaker off: %v", got)
	}
}

// Cancelling while the timer is running out must hold even if the callback is
// already on its way.
func TestSleepCancelBeatsAFiringTimer(t *testing.T) {
	t.Parallel()
	f := &fakeBox{source: "UPNP"}
	s := newSleepServer()
	f.install(s)

	s.armSleep(30*time.Millisecond, false)
	s.cancelSleep("test")
	time.Sleep(150 * time.Millisecond)
	if got := f.offList(); len(got) != 0 {
		t.Errorf("a cancelled timer switched the speaker off: %v", got)
	}
}

// A group timer switches every member off, not only the speaker the timer was
// set on: that is the whole point of the group option.
func TestSleepGroupSwitchesEveryMemberOff(t *testing.T) {
	t.Parallel()
	f := &fakeBox{source: "UPNP"}
	s := newSleepServer()
	f.install(s)
	s.zones = fakeZoneStore(t, "192.0.2.20", "192.0.2.30")
	// The group resolver asks the firmware whether the stored group is still
	// live, so the speaker has to answer. Without this the test waits on a
	// real connection to an unroutable address.
	withSpeakers(s,
		map[string]boxapi.Zone{"192.0.2.10": {Master: "DEV-SELF", Members: []boxapi.ZoneMember{
			{DeviceID: "DEV-192.0.2.20", IP: "192.0.2.20"}, {DeviceID: "DEV-192.0.2.30", IP: "192.0.2.30"}}}},
		map[string]string{"192.0.2.10": "DEV-SELF"})

	s.armSleep(10*time.Millisecond, true)
	if !waitFor(func() bool { return len(f.offList()) == 3 }) {
		t.Fatalf("switched off %v, want the speaker plus both members", f.offList())
	}
	got := strings.Join(f.offList(), ",")
	for _, want := range []string{"192.0.2.10", "192.0.2.20", "192.0.2.30"} {
		if !strings.Contains(got, want) {
			t.Errorf("%s stayed on (got %s)", want, got)
		}
	}
}

// One unreachable member must not stop the others from being switched off. A
// half-executed sleep timer that gives up on the first error would leave a room
// playing all night.
func TestSleepGroupCarriesOnPastAnUnreachableMember(t *testing.T) {
	t.Parallel()
	f := &fakeBox{source: "UPNP", fail: map[string]bool{"192.0.2.20": true}}
	s := newSleepServer()
	f.install(s)
	s.zones = fakeZoneStore(t, "192.0.2.20", "192.0.2.30")
	// The group resolver asks the firmware whether the stored group is still
	// live, so the speaker has to answer. Without this the test waits on a
	// real connection to an unroutable address.
	withSpeakers(s,
		map[string]boxapi.Zone{"192.0.2.10": {Master: "DEV-SELF", Members: []boxapi.ZoneMember{
			{DeviceID: "DEV-192.0.2.20", IP: "192.0.2.20"}, {DeviceID: "DEV-192.0.2.30", IP: "192.0.2.30"}}}},
		map[string]string{"192.0.2.10": "DEV-SELF"})

	s.armSleep(10*time.Millisecond, true)
	if !waitFor(func() bool { return len(f.offList()) == 2 }) {
		t.Fatalf("switched off %v, want the speaker and the reachable member", f.offList())
	}
	if got := strings.Join(f.offList(), ","); !strings.Contains(got, "192.0.2.30") {
		t.Errorf("the reachable member stayed on (got %s)", got)
	}
}

// A speaker with no group ignores the group flag rather than failing.
func TestSleepGroupOnAStandaloneSpeaker(t *testing.T) {
	t.Parallel()
	f := &fakeBox{source: "UPNP"}
	s := newSleepServer()
	f.install(s)
	noGroup(s) // the speaker answers "not grouped" instead of timing out

	s.armSleep(10*time.Millisecond, true)
	if !waitFor(func() bool { return len(f.offList()) == 1 }) {
		t.Fatalf("switched off %v, want just the speaker", f.offList())
	}
}
