package webui

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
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

const lateDecided = "steps made before the members joined"

// lateServer is the main speaker at 20, switched on 15 s ago, with no member in
// its live zone yet. form is the /setZone that brings both in.
func lateServer(t *testing.T, z zones.Zone) (s *Server, fl *followFleet, log *lateLog, form func()) {
	t.Helper()
	s, fl = followServer(t, z)
	log = &lateLog{}
	s.logger = slog.New(slog.NewTextHandler(log, nil))
	zt := productionZoneTiming
	zt.joinVolumeConfirmAfter = 60 * time.Millisecond
	s.zoneTiming = &zt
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
	return s, fl, log, func() {
		t.Helper()
		if err := s.rejoinSetZone(context.Background(), followMasterIP, boxapi.ZoneMember{}, nil); err != nil {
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
	for _, v := range levels {
		s.NoteBoxVolumeLevel(v)
	}
	followWait(t, "the step to have found nobody", func() bool {
		s.groupFollow.mu.Lock()
		defer s.groupFollow.mu.Unlock()
		return s.groupFollow.gesture == nil
	})
}

func wantNoLateWrite(t *testing.T, fl *followFleet) {
	t.Helper()
	followQuiet()
	if n := fl.totalWrites(); n != 0 {
		t.Fatalf("no member may be written, kitchen %v bathroom %v", fl.wrote(followKitchen), fl.wrote(followBath))
	}
}

func TestTurnDownBeforeTheMembersJoinReachesThemOnce(t *testing.T) {
	t.Parallel()
	s, fl, log, form := lateServer(t, followGroup(true, false))
	lateKeys(t, s, 21, 19)
	lateKeys(t, s, 18, 16) // the sum counts: 4 down
	form()
	fl.wantLevels(t, 6, 26)
	if !log.has("steps=-4 members=2") || !log.has("memberFrom=30 memberTo=26") {
		t.Fatalf("the log must say what went to whom:\n%s", log.b.String())
	}
	// Another round of the same group changes nothing.
	form()
	followQuiet()
	if k, b := fl.wrote(followKitchen), fl.wrote(followBath); len(k) != 1 || len(b) != 1 {
		t.Fatalf("each member is turned down once, got kitchen %v bathroom %v", k, b)
	}
	// And the next key counts from there.
	s.NoteBoxVolumeLevel(15)
	fl.wantLevels(t, 5, 25)
}

func TestTurnUpBeforeTheMembersJoinIsNotPassedOn(t *testing.T) {
	t.Parallel()
	s, fl, log, form := lateServer(t, followGroup(true, false))
	lateKeys(t, s, 23, 60, 58)
	form()
	followWait(t, "the decision", func() bool { return log.has("steps=38 members=0") })
	wantNoLateWrite(t, fl)
}

func TestLateTurnDownNeverSilencesAMember(t *testing.T) {
	t.Parallel()
	s, fl, _, form := lateServer(t, followGroup(true, false))
	fl.levels[followBath] = 1
	lateKeys(t, s, 5)
	form()
	followWait(t, "kitchen at 1", func() bool { return fl.level(followKitchen) == 1 })
	followQuiet()
	if w := fl.wrote(followBath); len(w) != 0 {
		t.Fatalf("a member at 1 stays there, got %v", w)
	}
}

func TestLateTurnDownLeavesASilentMember(t *testing.T) {
	t.Parallel()
	s, fl, _, form := lateServer(t, followGroup(true, false))
	fl.levels[followKitchen], fl.muted[followBath] = 0, true
	lateKeys(t, s, 15)
	form()
	wantNoLateWrite(t, fl)
}

// A step that reached the group ends the wait: from there on the person hears
// the group and sets it by ear.
func TestStepAfterTheJoinReplacesTheLateOnes(t *testing.T) {
	t.Parallel()
	s, fl, _, form := lateServer(t, followGroup(true, false))
	lateKeys(t, s, 15)
	form()
	s.NoteBoxVolumeLevel(14)
	fl.wantLevels(t, 9, 29)
	followQuiet()
	fl.wantLevels(t, 9, 29)
}

// The same with the step still being looked up when the late ones are due.
func TestStepUnderWayIsNotCountedTwice(t *testing.T) {
	t.Parallel()
	s, fl, log, form := lateServer(t, followGroup(true, false))
	lateKeys(t, s, 15)
	form()
	release := blockReads(s)
	s.NoteBoxVolumeLevel(14)
	followWait(t, "the decision", func() bool { return log.has(lateDecided) })
	release()
	fl.wantLevels(t, 9, 29)
	followQuiet()
	fl.wantLevels(t, 9, 29)
}

func TestLateStepsAreForgotten(t *testing.T) {
	t.Parallel()
	for name, then := range map[string]func(*Server){
		"switched off and on": func(s *Server) {
			s.NoteBoxSourceChanged("UPNP", "STANDBY")
			s.NoteBoxSourceChanged("STANDBY", "UPNP")
		},
		"STR set the main speaker's level since": func(s *Server) {
			s.noteOwnVolumeWrite(30) // its start volume, or its slider in the app
			s.NoteBoxVolumeLevel(30)
		},
		"too long ago": func(s *Server) { lateAgo(s, 2*lateStepsFor) },
		"no longer a permanent group": func(s *Server) {
			_ = s.zones.Set(followGroup(true, true))
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s, fl, _, form := lateServer(t, followGroup(true, false))
			lateKeys(t, s, 15)
			then(s)
			form()
			wantNoLateWrite(t, fl)
		})
	}
	t.Run("switched off right after the join", func(t *testing.T) {
		t.Parallel()
		s, fl, _, form := lateServer(t, followGroup(true, false))
		lateKeys(t, s, 15)
		form()
		s.NoteBoxSourceChanged("UPNP", "STANDBY")
		wantNoLateWrite(t, fl)
	})
}

func TestOnlyKeyStepsOfAFollowingGroupAreLate(t *testing.T) {
	t.Parallel()
	t.Run("STR's own writes and the Spotify app", func(t *testing.T) {
		t.Parallel()
		s, fl, _, form := lateServer(t, followGroup(true, false))
		s.noteOwnVolumeWrite(12)
		s.NoteBoxVolumeLevel(12)
		s.SpotifyVolumeStep(12, 5)
		s.NoteOwnVolumeWrite(5)
		s.NoteBoxVolumeLevel(5)
		followWait(t, "the look-up to end", func() bool {
			s.groupFollow.mu.Lock()
			defer s.groupFollow.mu.Unlock()
			return s.groupFollow.gesture == nil
		})
		form()
		wantNoLateWrite(t, fl)
	})
	t.Run("a group whose volume is not coupled", func(t *testing.T) {
		t.Parallel()
		s, fl, _, form := lateServer(t, followGroup(false, false))
		s.NoteBoxVolumeLevel(15)
		form()
		wantNoLateWrite(t, fl)
	})
}

// A group that failed to stand at the first look gets the steps when it is
// formed once more (holdDefaultGroupOnce).
func TestLateStepsWaitForAGroupThatFellApart(t *testing.T) {
	t.Parallel()
	s, fl, log, form := lateServer(t, followGroup(true, false))
	lateKeys(t, s, 15)
	form()
	fl.mu.Lock()
	joined := fl.live
	fl.live = boxapi.Zone{}
	fl.mu.Unlock()
	followWait(t, "the first look", func() bool { return log.has(lateDecided) })
	if n := fl.totalWrites(); n != 0 {
		t.Fatalf("a speaker outside the group is not written, got %d writes", n)
	}
	fl.mu.Lock()
	fl.live = joined
	fl.mu.Unlock()
	form()
	fl.wantLevels(t, 5, 25)
}

// Keys, joins and power-offs at the same moment, for the race detector. A
// member never ends above the level it came up with.
func TestLateStepsUnderConcurrentKeysAndJoins(t *testing.T) {
	t.Parallel()
	s, fl, _, form := lateServer(t, followGroup(true, false))
	var wg sync.WaitGroup
	for _, f := range []func(int){
		func(i int) { s.NoteBoxVolumeLevel(19 - i) },
		func(int) { form() },
		func(i int) {
			if i == 5 {
				s.NoteBoxSourceChanged("UPNP", "STANDBY")
				s.NoteBoxSourceChanged("STANDBY", "UPNP")
				lateAgo(s, 15*time.Second)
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
	if k, b := fl.level(followKitchen), fl.level(followBath); k > 10 || b > 30 || b < 20 {
		t.Fatalf("10 steps down in all, kitchen from 10 is at %d and bathroom from 30 at %d", k, b)
	}
}

// The member's side: a level a person gave it stays, and the answer says so.
func TestMemberKeepsALevelSetByHand(t *testing.T) {
	t.Parallel()
	put := func(s *Server, peer string, level string) string {
		r := httptest.NewRequest(http.MethodPut, "/api/box/volume", strings.NewReader(`{"value":`+level+`}`))
		if peer != "" {
			r.Header.Set(stationVolumePeerHeader, peer)
		}
		w := httptest.NewRecorder()
		s.handleBoxVolume(w, r)
		return strings.TrimSpace(w.Body.String())
	}
	for name, c := range map[string]struct {
		byHand func(*Server)
		want   string
	}{
		"nobody touched it": {func(*Server) {}, `{"value":9}`},
		"its slider":        {func(s *Server) { put(s, "", "12") }, `{"value":0}`},
		"a key the trace named": {func(s *Server) {
			s.NoteBoxVolumeKey("VOLUME_UP", false, false, time.Now())
		}, `{"value":0}`},
		"a key only its level shows": {func(s *Server) { s.NoteBoxVolumeLevel(15) }, `{"value":0}`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s, _ := followServer(t, followGroup(true, false))
			_ = s.zones.Forget()
			var wrote []int
			s.ownLevelSetFn = func(_ context.Context, v int) error { wrote = append(wrote, v); return nil }
			// Yesterday's hand on the volume, then STR's wake: mute and restore.
			s.NoteBoxVolumeLevel(20)
			s.NoteBoxVolumeLevel(21)
			s.newPlayLevel.noteUserVolumeAction()
			time.Sleep(2 * time.Millisecond)
			s.groupWake.begin()
			for _, v := range []int{0, 14} {
				_ = s.setOwnLevel(context.Background(), v)
				s.NoteBoxVolumeLevel(v)
			}
			s.groupWake.end()
			c.byHand(s)
			wrote = nil
			if got := put(s, followPeerLate, "9"); got != c.want {
				t.Fatalf("answer %s, want %s", got, c.want)
			}
			if kept := len(wrote) == 0; kept != (c.want == `{"value":0}`) {
				t.Fatalf("writes %v", wrote)
			}
		})
	}
}

// Without an answer from the member's agent nobody knows whether a person set
// its level, so its Bose port is not written either.
func TestLateStepsNeedTheMembersAgent(t *testing.T) {
	t.Parallel()
	s, _ := followServer(t, followGroup(true, false))
	refused := errors.New("no agent")
	s.peerVolumeHTTP = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) { return nil, refused })}
	if _, err := s.setPeerVolume(context.Background(), netip.MustParseAddr(followKitchen), 9, followPeerLate); !errors.Is(err, refused) {
		t.Fatalf("got %v", err)
	}
}
