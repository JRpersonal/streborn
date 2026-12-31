package webui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
	"github.com/JRpersonal/streborn/internal/zones"
)

// lateLog collects the log lines; the agent writes them from goroutines.
type lateLog struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lateLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lateLog) has(part string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Contains(l.b.String(), part)
}

// lateNet carries the main speaker's requests to the members' agents. A member
// without one does not answer.
type lateNet struct {
	mu     sync.Mutex
	agents map[string]http.HandlerFunc
	told   []int // every count of steps that arrived
}

func (n *lateNet) RoundTrip(r *http.Request) (*http.Response, error) {
	body, _ := io.ReadAll(r.Body)
	n.mu.Lock()
	h := n.agents[r.URL.Hostname()]
	var st lateSteps
	if h != nil && json.Unmarshal(body, &st) == nil && r.URL.Path == lateStepsPath {
		n.told = append(n.told, st.Down)
	}
	n.mu.Unlock()
	if h == nil {
		return nil, errors.New("no answer")
	}
	w := httptest.NewRecorder()
	h(w, httptest.NewRequest(r.Method, r.URL.Path, bytes.NewReader(body)))
	return w.Result(), nil
}

func (n *lateNet) steps() []int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]int{}, n.told...)
}

func (n *lateNet) agent(ip string, h http.HandlerFunc) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.agents[ip] = h
}

// lateServer is the main speaker at 20, switched on 15 s ago, with no member in
// its live zone yet. form is the /setZone that brings both in. Only the
// bathroom's agent answers, and it takes everything.
func lateServer(t *testing.T, z zones.Zone) (s *Server, fl *followFleet, log *lateLog, n *lateNet, form func()) {
	t.Helper()
	s, fl = followServer(t, z)
	log = &lateLog{}
	s.logger = slog.New(slog.NewTextHandler(log, nil))
	n = &lateNet{agents: map[string]http.HandlerFunc{followBath: func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"taken":true}`))
	}}}
	s.peerVolumeHTTP = &http.Client{Transport: n}
	joined := fl.live
	fl.live = boxapi.Zone{}
	s.rejoinSetZoneFn = func(context.Context, string, boxapi.ZoneMember, []boxapi.ZoneMember) error {
		fl.mu.Lock()
		defer fl.mu.Unlock()
		fl.live = joined
		return nil
	}
	s.NoteBoxVolumeLevel(20)
	s.NoteBoxSourceChanged("UPNP", "STANDBY")
	s.NoteBoxSourceChanged("STANDBY", "UPNP")
	lateAgo(s, 15*time.Second)
	return s, fl, log, n, func() {
		t.Helper()
		if err := s.rejoinSetZone(context.Background(), followMasterIP, boxapi.ZoneMember{},
			[]boxapi.ZoneMember{{IP: followKitchen}, {IP: followBath}}); err != nil {
			t.Fatal(err)
		}
	}
}

func lateAgo(s *Server, ago time.Duration) {
	s.groupFollow.mu.Lock()
	defer s.groupFollow.mu.Unlock()
	s.groupFollow.leftStandbyAt = time.Now().Add(-ago)
}

// lateKeys presses the volume key to each level and waits until the agent has
// found that nobody follows yet.
func lateKeys(t *testing.T, s *Server, levels ...int) {
	t.Helper()
	for _, to := range levels {
		s.groupFollow.mu.Lock()
		v := s.groupFollow.last
		s.groupFollow.mu.Unlock()
		for v != to {
			v += max(-1, min(1, to-v))
			s.NoteBoxVolumeLevel(v)
		}
	}
	followWait(t, "the step to have found nobody", func() bool {
		s.groupFollow.mu.Lock()
		defer s.groupFollow.mu.Unlock()
		return s.groupFollow.gesture == nil
	})
}

func wantSteps(t *testing.T, n *lateNet, want ...int) {
	t.Helper()
	if got := n.steps(); !reflect.DeepEqual(got, append([]int{}, want...)) {
		t.Fatalf("the member was told %v, want %v", got, want)
	}
}

// lateMember is a member at 30 whose agent runs the real code, woken for the
// group and held silent. Its firmware's own level is 60. set changes it before
// the wake.
func lateMember(t *testing.T, start string, set ...func(*Server)) (*wakeLevelBox, *Server) {
	t.Helper()
	b := &wakeLevelBox{level: 30, fwLevel: 60}
	m := newLevelServer(t, b)
	m.newPlayRestoreT = &newPlayRestoreTiming{wait: 100 * time.Millisecond, poll: 10 * time.Millisecond, echo: time.Minute, settle: 30 * time.Second}
	if start != "" {
		writeStartVolume(t, m, start)
	}
	for _, f := range set {
		f(m)
	}
	m.NoteBoxVolumeLevel(30)
	b.sleep()
	memberWokenForGroup(t, m)
	time.Sleep(50 * time.Millisecond) // the mute on the wake's frame has its own goroutine
	return b, m
}

// lateTell is what the main speaker sends, and the answer.
func lateTell(m *Server, body string) string {
	w := httptest.NewRecorder()
	m.handleLateSteps(w, httptest.NewRequest(http.MethodPost, lateStepsPath, strings.NewReader(body)))
	return strings.TrimSpace(w.Body.String())
}

const lateTaken, lateNotTaken = `{"taken":true}`, `{"taken":false}`

func TestTurnDownBeforeTheMembersJoinReachesThem(t *testing.T) {
	t.Parallel()
	b, m := lateMember(t, "")
	s, fl, log, n, form := lateServer(t, followGroup(true, false))
	n.agent(followBath, m.handleLateSteps)
	lateKeys(t, s, 21, 19)
	lateKeys(t, s, 18, 16) // the sum counts: 4 down
	form()
	if got := b.current(); got != 0 {
		t.Fatalf("level %d before the join, want the mute", got)
	}
	m.NoteBoxZoneState(groupWakeMaster)
	waitLevel(t, b, 26, "the join")
	if w := b.levelWrites(); w[len(w)-1] != 26 || w[len(w)-2] != 0 {
		t.Fatalf("one write brings the level back, got %v", w)
	}
	if !log.has("steps=-4 taken=true err=<nil>") || !log.has("taken=false err=\"") {
		t.Fatalf("the log must say what went to whom:\n%s", log.b.String())
	}
	if fl.totalWrites() != 0 {
		t.Fatal("no level is written by the main speaker")
	}
	if got := m.rememberedAwakeLevel(); got != 26 {
		t.Fatalf("remembered %d, want 26", got)
	}
}

// What the main speaker counts, and when it says so.
func TestWhichStepsAreToldToAJoiningMember(t *testing.T) {
	t.Parallel()
	traced := func(s *Server) {
		s.volumeKeyTraceHealthyFn = func() bool { return true }
		s.groupFollow.mu.Lock()
		s.groupFollow.keysTraced = true
		s.groupFollow.mu.Unlock()
	}
	key := func(s *Server, name string) { s.NoteBoxVolumeKey(name, false, false, time.Now()) }
	frames := func(s *Server, from, to int) {
		for v := from; v != to; {
			v += max(-1, min(1, to-v))
			s.NoteBoxVolumeLevel(v)
		}
	}
	for name, c := range map[string]struct {
		do   func(*testing.T, *Server, *followFleet)
		want []int
	}{
		"down": {func(t *testing.T, s *Server, _ *followFleet) { lateKeys(t, s, 15) }, []int{5}},
		"up":   {func(t *testing.T, s *Server, _ *followFleet) { lateKeys(t, s, 25) }, nil},
		"up and less far down": {func(t *testing.T, s *Server, _ *followFleet) {
			lateKeys(t, s, 25)
			lateKeys(t, s, 22)
		}, nil},
		"up and further down": {func(t *testing.T, s *Server, _ *followFleet) {
			lateKeys(t, s, 25)
			lateKeys(t, s, 17)
		}, []int{3}},
		// The key trace names the key after the frames: the frames that wait
		// add up to more than one key press moves.
		"8 down, the key named last": {func(t *testing.T, s *Server, _ *followFleet) {
			traced(s)
			frames(s, 20, 12)
			key(s, "VOLUME_DOWN")
			lateKeys(t, s)
		}, []int{8}},
		"8 up with the key named last, 8 down": {func(t *testing.T, s *Server, _ *followFleet) {
			traced(s)
			frames(s, 20, 28)
			key(s, "VOLUME_UP")
			lateKeys(t, s)
			for v := 27; v >= 20; v-- {
				key(s, "VOLUME_DOWN")
				s.NoteBoxVolumeLevel(v)
			}
			lateKeys(t, s)
		}, nil},
		"the firmware's level right after a key": {func(t *testing.T, s *Server, _ *followFleet) {
			traced(s)
			key(s, "VOLUME_UP")
			s.NoteBoxVolumeLevel(21)
			s.NoteBoxVolumeLevel(5)
			lateKeys(t, s)
		}, nil},
		"the firmware's level while a frame waits for its key": {func(t *testing.T, s *Server, _ *followFleet) {
			traced(s)
			s.NoteBoxVolumeLevel(19)
			s.NoteBoxVolumeLevel(5)
			key(s, "VOLUME_DOWN")
			lateKeys(t, s)
		}, nil},
		"nobody pressed a key": {func(_ *testing.T, s *Server, _ *followFleet) {
			traced(s)
			frames(s, 20, 15)
			time.Sleep(2 * s.groupFollowTimes().keyWait)
		}, nil},
		"into the ceiling and back": {func(t *testing.T, s *Server, _ *followFleet) {
			if err := os.WriteFile(s.maxVolumePath, []byte("30"), 0o600); err != nil {
				t.Fatal(err)
			}
			s.ownLevelSetFn = func(_ context.Context, v int) error { go s.NoteBoxVolumeLevel(v); return nil }
			frames(s, 20, 32)
			time.Sleep(100 * time.Millisecond)
			lateKeys(t, s, 20)
		}, nil},
		"while this speaker followed another one": {func(t *testing.T, s *Server, fl *followFleet) {
			lateKeys(t, s, 18)
			fl.mu.Lock()
			fl.live = boxapi.Zone{Master: "KITCHEN"}
			fl.mu.Unlock()
			lateKeys(t, s, 15)
			fl.mu.Lock()
			fl.live = boxapi.Zone{}
			fl.mu.Unlock()
		}, nil},
		"switched off": {func(t *testing.T, s *Server, _ *followFleet) {
			lateKeys(t, s, 15)
			s.NoteBoxSourceChanged("UPNP", "STANDBY")
		}, nil},
		"switched on, the way off was not seen": {func(t *testing.T, s *Server, _ *followFleet) {
			lateKeys(t, s, 15)
			s.NoteBoxSourceChanged("STANDBY", "UPNP")
		}, nil},
		"STR set the main speaker's level since": {func(t *testing.T, s *Server, _ *followFleet) {
			lateKeys(t, s, 15)
			s.noteOwnVolumeWrite(30) // its start volume, or its slider in the app
			s.NoteBoxVolumeLevel(30)
		}, nil},
		"STR set it while the step was looked up": {func(t *testing.T, s *Server, _ *followFleet) {
			frames(s, 20, 15)
			s.noteOwnVolumeWrite(30)
			s.NoteBoxVolumeLevel(30)
			lateKeys(t, s)
		}, nil},
		"too long ago": {func(t *testing.T, s *Server, _ *followFleet) {
			lateKeys(t, s, 15)
			lateAgo(s, 2*lateStepsFor)
		}, nil},
		"no longer a permanent group": {func(t *testing.T, s *Server, _ *followFleet) {
			lateKeys(t, s, 15)
			_ = s.zones.Set(followGroup(true, true))
		}, nil},
		"STR's own writes and the Spotify app": {func(t *testing.T, s *Server, _ *followFleet) {
			s.noteOwnVolumeWrite(12)
			s.NoteBoxVolumeLevel(12)
			s.NoteOwnVolumeWrite(10)
			s.SpotifyVolumeStep(12, 10)
			s.NoteBoxVolumeLevel(10)
			lateKeys(t, s)
		}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s, fl, _, n, form := lateServer(t, followGroup(true, false))
			c.do(t, s, fl)
			form()
			wantSteps(t, n, c.want...)
		})
	}
	t.Run("a group whose volume is not coupled", func(t *testing.T) {
		t.Parallel()
		s, _, _, n, form := lateServer(t, followGroup(false, false))
		s.NoteBoxVolumeLevel(15)
		form()
		wantSteps(t, n)
	})
}

// Once a member follows, the steps are the normal way's, and the ones from
// before are not told to anybody who joins after that.
func TestStepsThatReachedAMemberAreNotLate(t *testing.T) {
	t.Parallel()
	s, fl, _, n, form := lateServer(t, followGroup(true, false))
	lateKeys(t, s, 15)
	form()
	wantSteps(t, n, 5)
	s.NoteBoxVolumeLevel(14)
	fl.wantLevels(t, 9, 29)
	form()
	wantSteps(t, n, 5)
}

// Turned up before the join and down after it: every step down counts.
func TestStepsUpBeforeTheJoinDoNotSwallowTheOnesAfterIt(t *testing.T) {
	t.Parallel()
	s, fl, _, n, form := lateServer(t, followGroup(true, false))
	lateKeys(t, s, 25)
	form()
	wantSteps(t, n)
	for v := 24; v >= 17; v-- {
		s.NoteBoxVolumeLevel(v)
	}
	fl.wantLevels(t, 2, 22)
}

// The main speaker at 0 after the join silences a member the late steps left
// at 1.
func TestTurnedToZeroAfterTheJoinSilencesTheMembers(t *testing.T) {
	t.Parallel()
	b, m := lateMember(t, "3")
	s, fl, _, n, form := lateServer(t, followGroup(true, false))
	n.agent(followBath, m.handleLateSteps)
	lateKeys(t, s, 15)
	form()
	m.NoteBoxZoneState(groupWakeMaster)
	waitLevel(t, b, 1, "the join")
	fl.person(followBath, 1)
	for v := 14; v >= 0; v-- {
		s.NoteBoxVolumeLevel(v)
	}
	fl.wantLevels(t, 0, 0)
}

// An agent without the path answers with the phone page and status 200, one
// behind another server with 404. Its volume path is never asked instead.
func TestAMemberOnAnOlderVersionKeepsItsLevel(t *testing.T) {
	t.Parallel()
	for name, h := range map[string]http.HandlerFunc{
		"phone page": func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("<!doctype html><p>STR")) },
		"404":        http.NotFound,
		"other JSON": func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"value":4}`)) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s, fl, log, n, form := lateServer(t, followGroup(true, false))
			var paths []string
			n.agent(followBath, func(w http.ResponseWriter, r *http.Request) {
				paths = append(paths, r.URL.Path)
				h(w, r)
			})
			lateKeys(t, s, 15)
			form()
			if !log.has("no STR version that takes them") {
				t.Fatalf("not named in the log:\n%s", log.b.String())
			}
			for _, p := range paths {
				if p != lateStepsPath {
					t.Fatalf("asked %s", p)
				}
			}
			followQuiet()
			if fl.totalWrites() != 0 {
				t.Fatal("the member was written")
			}
		})
	}
	// The real answer of an agent to a path it does not know.
	w := httptest.NewRecorder()
	s, _ := followServer(t, followGroup(true, false))
	s.handleIndex(w, httptest.NewRequest(http.MethodPost, "/api/box/not-there", nil))
	if json.Valid(w.Body.Bytes()) {
		t.Fatal("an unknown path must not answer JSON")
	}
}

// The answer got lost: the other port, and the next join, send the same again.
func TestTheSameStepsCountOnce(t *testing.T) {
	t.Parallel()
	b, m := lateMember(t, "")
	for range 3 {
		if got := lateTell(m, `{"down":4,"id":7}`); got != lateTaken {
			t.Fatalf("answer %s", got)
		}
	}
	m.NoteBoxZoneState(groupWakeMaster)
	waitLevel(t, b, 26, "the join")
	if got := lateTell(m, `{"down":4,"id":7}`); got != lateNotTaken {
		t.Fatalf("after the join: %s", got)
	}
	// The group falls apart, the member sleeps and is woken for it again.
	m.NoteBoxSourceChanged("UPNP", "STANDBY")
	b.sleep()
	memberWokenForGroup(t, m)
	if got := lateTell(m, `{"down":4,"id":7}`); got != lateNotTaken {
		t.Fatalf("in the next wake: %s", got)
	}
	m.NoteBoxZoneState(groupWakeMaster)
	waitLevel(t, b, 26, "the second join")
}

func TestAMemberTakesOnlyWhatItsWakeCanUse(t *testing.T) {
	t.Parallel()
	const tell = `{"down":4,"id":7}`
	t.Run("already playing", func(t *testing.T) {
		t.Parallel()
		b, m := lateMember(t, "")
		m.NoteBoxZoneState(groupWakeMaster)
		waitLevel(t, b, 30, "the join")
		before := len(b.levelWrites())
		if got := lateTell(m, tell); got != lateNotTaken || len(b.levelWrites()) != before {
			t.Fatalf("answer %s, writes %v", got, b.levelWrites())
		}
	})
	t.Run("the group does not come together", func(t *testing.T) {
		t.Parallel()
		b, m := lateMember(t, "")
		lateTell(m, tell)
		m.restoreQuietWakeVolume("pair back to standby")
		waitLevel(t, b, 30, "the release")
		// And the next wake knows nothing of it.
		m.NoteBoxSourceChanged("UPNP", "STANDBY")
		b.sleep()
		memberWokenForGroup(t, m)
		m.NoteBoxZoneState(groupWakeMaster)
		waitLevel(t, b, 30, "the next join")
	})
	t.Run("never below 1", func(t *testing.T) {
		t.Parallel()
		b, m := lateMember(t, "3")
		lateTell(m, `{"down":100,"id":7}`)
		m.NoteBoxZoneState(groupWakeMaster)
		waitLevel(t, b, 1, "the join")
	})
	t.Run("off the ceiling, not off the level above it", func(t *testing.T) {
		t.Parallel()
		b, m := lateMember(t, "")
		if err := os.WriteFile(m.maxVolumePath, []byte("20"), 0o600); err != nil {
			t.Fatal(err)
		}
		lateTell(m, tell)
		m.NoteBoxZoneState(groupWakeMaster)
		waitLevel(t, b, 16, "the join")
	})
	for name, bad := range map[string]string{"up": `{"down":-4,"id":7}`, "none": `{"id":7}`, "too many": `{"down":101,"id":7}`} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b, m := lateMember(t, "")
			lateTell(m, bad)
			m.NoteBoxZoneState(groupWakeMaster)
			waitLevel(t, b, 30, "the join")
		})
	}
}

// A person at the member while its wake holds it: their level stays.
func TestAPersonsLevelOnTheMemberStays(t *testing.T) {
	t.Parallel()
	for name, hand := range map[string]func(*Server, *wakeLevelBox){
		"its slider": func(m *Server, _ *wakeLevelBox) {
			m.handleBoxVolume(httptest.NewRecorder(), httptest.NewRequest(http.MethodPut, "/api/box/volume", strings.NewReader(`{"value":20}`)))
		},
		"a key the trace named": func(m *Server, b *wakeLevelBox) {
			m.NoteBoxVolumeKey("VOLUME_UP", false, false, time.Now())
			b.userSet(20)
		},
		"a key only its level shows": func(_ *Server, b *wakeLevelBox) {
			for v := 1; v <= 20; v++ {
				b.userSet(v)
			}
		},
	} {
		for _, first := range []bool{true, false} {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				b, m := lateMember(t, "")
				if first {
					lateTell(m, `{"down":4,"id":7}`)
				}
				hand(m, b)
				if !first {
					lateTell(m, `{"down":4,"id":7}`)
				}
				m.NoteBoxZoneState(groupWakeMaster)
				time.Sleep(50 * time.Millisecond)
				if got := b.current(); got != 20 {
					t.Fatalf("level %d, the person set 20", got)
				}
			})
		}
	}
}

// After the join nothing is written for the late steps, so a person at the
// member's ceiling is not overruled, whatever turned the level down last.
func TestAPersonAtTheMembersCeilingStays(t *testing.T) {
	t.Parallel()
	b, m := lateMember(t, "14", func(m *Server) { m.newPlayRestoreT.settle = 0 })
	if err := os.WriteFile(m.maxVolumePath, []byte("20"), 0o600); err != nil {
		t.Fatal(err)
	}
	m.NoteBoxZoneState(groupWakeMaster)
	waitLevel(t, b, 14, "the join")
	time.Sleep(20 * time.Millisecond)
	for v := 15; v <= 21; v++ {
		b.userSet(v)
	}
	waitLevel(t, b, 20, "the ceiling")
	if got := lateTell(m, `{"down":4,"id":7}`); got != lateNotTaken || b.current() != 20 {
		t.Fatalf("answer %s, level %d", got, b.current())
	}
}

// The firmware's own level after the join is undone to the lowered level. A
// trailing frame changes nothing in that, because the restore is the only write.
func TestTheFirmwaresOwnLevelAfterALateTurnDown(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		start string
		want  int
	}{"level from before standby": {"", 26}, "start volume": {"10", 6}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b, m := lateMember(t, c.start)
			b.userSet(60) // the zone join's own level, still held
			lateTell(m, `{"down":4,"id":7}`)
			m.NoteBoxZoneState(groupWakeMaster)
			waitLevel(t, b, c.want, "the join")
			time.Sleep(20 * time.Millisecond)
			m.NoteBoxVolumeLevel(c.want) // a repeat
			b.userSet(60)
			waitLevel(t, b, c.want, "the firmware's level undone")
		})
	}
	// Downwards it wins.
	t.Run("downwards", func(t *testing.T) {
		t.Parallel()
		b, m := lateMember(t, "")
		lateTell(m, `{"down":4,"id":7}`)
		m.NoteBoxZoneState(groupWakeMaster)
		waitLevel(t, b, 26, "the join")
		time.Sleep(20 * time.Millisecond)
		b.userSet(5)
		time.Sleep(50 * time.Millisecond)
		if got := b.current(); got != 5 {
			t.Fatalf("level %d, the firmware set 5", got)
		}
	})
}

// The steps arrive while the restore is on its way: they are in it or they are
// not, but the start volume is never written over by more.
func TestLateStepsDuringTheRestore(t *testing.T) {
	t.Parallel()
	for i := range 40 {
		b, m := lateMember(t, "10", func(m *Server) {
			set := m.ownLevelSetFn
			m.ownLevelSetFn = func(ctx context.Context, v int) error { time.Sleep(time.Millisecond); return set(ctx, v) }
		})
		done := make(chan struct{})
		go func() { m.NoteBoxZoneState(groupWakeMaster); close(done) }()
		time.Sleep(time.Duration(i) * 50 * time.Microsecond)
		ans := lateTell(m, `{"down":4,"id":7}`)
		<-done
		want := 10
		if ans == lateTaken {
			want = 6
		}
		waitLevel(t, b, want, ans)
	}
}

// Keys, joins and power-offs at the same moment, for the race detector.
func TestLateStepsUnderConcurrentKeysAndJoins(t *testing.T) {
	t.Parallel()
	b, m := lateMember(t, "")
	s, _, _, n, form := lateServer(t, followGroup(true, false))
	n.agent(followBath, m.handleLateSteps)
	var wg sync.WaitGroup
	for _, f := range []func(int){
		func(i int) { s.NoteBoxVolumeLevel(19 - i) },
		func(int) { form() },
		func(i int) {
			if i == 5 {
				s.NoteBoxSourceChanged("UPNP", "STANDBY")
				s.NoteBoxSourceChanged("STANDBY", "UPNP")
				lateAgo(s, 15*time.Second)
				m.NoteBoxZoneState(groupWakeMaster)
			}
		},
	} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 10 {
				f(i)
				time.Sleep(15 * time.Millisecond)
			}
		}()
	}
	wg.Wait()
	followQuiet()
	if got := b.current(); got > 30 || got < 20 {
		t.Fatalf("10 steps down in all, the member from 30 is at %d", got)
	}
}
