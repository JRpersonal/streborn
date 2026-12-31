package webui

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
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

const lateDecided = "the group is not playing together right now"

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
	if !log.has("lateSteps=-4") || !log.has("memberFrom=30 memberTo=26 wanted=26 masterFrom=16 masterTo=16 origin=late") {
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
	followWait(t, "the decision", func() bool { return log.has("not passed on, only a recent turn-down is\" steps=38") })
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
	time.Sleep(250 * time.Millisecond) // all looks
	wantNoLateWrite(t, fl)
}

// A key pressed before the late steps are due brings them along at once, and
// they are not passed on a second time.
func TestStepAfterTheJoinTakesTheLateOnesAlong(t *testing.T) {
	t.Parallel()
	s, fl, _, form := lateServer(t, followGroup(true, false))
	lateKeys(t, s, 15)
	form()
	s.NoteBoxVolumeLevel(14)
	fl.wantLevels(t, 4, 24)
	followQuiet()
	fl.wantLevels(t, 4, 24)
}

// The same with the step still being looked up when the late ones are due.
func TestStepUnderWayIsNotCountedTwice(t *testing.T) {
	t.Parallel()
	s, fl, _, form := lateServer(t, followGroup(true, false))
	lateKeys(t, s, 15)
	form()
	release := blockReads(s)
	s.NoteBoxVolumeLevel(14)
	time.Sleep(100 * time.Millisecond) // past the first look
	release()
	fl.wantLevels(t, 4, 24)
	followQuiet()
	fl.wantLevels(t, 4, 24)
}

// Turned down while they were asleep and up again once they play: the way up
// leads back, and no further than the main speaker went.
func TestKeysUpAfterTheLateStepsLeadBack(t *testing.T) {
	t.Parallel()
	s, fl, _, form := lateServer(t, followGroup(true, false))
	lateKeys(t, s, 5)
	form()
	fl.wantLevels(t, 1, 15)
	s.NoteBoxVolumeLevel(6)
	fl.wantLevels(t, 1, 16) // 10-15+1 is still below 1, and a key up never silences
	for v := 7; v <= 20; v++ {
		s.NoteBoxVolumeLevel(v)
	}
	fl.wantLevels(t, 10, 30)
}

// Between two looks at a group with a silent member: nobody loses the steps.
func TestLateStepsWaitForASilentMember(t *testing.T) {
	t.Parallel()
	s, fl, log, form := lateServer(t, followGroup(true, false))
	fl.levels[followBath] = 0 // its wake still holds it
	lateKeys(t, s, 15)
	form()
	followWait(t, "the first look", func() bool { return log.has("a member is still silent") })
	fl.person(followBath, 30)
	fl.wantLevels(t, 5, 25)
	followQuiet()
	fl.wantLevels(t, 5, 25)
}

// A member that stays silent does not keep the others from their steps.
func TestLateStepsDoNotWaitForever(t *testing.T) {
	t.Parallel()
	for name, silence := range map[string]func(*followFleet){
		"muted":           func(fl *followFleet) { fl.muted[followKitchen] = true },
		"does not answer": func(fl *followFleet) { fl.dead[followKitchen] = true },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s, fl, _, form := lateServer(t, followGroup(true, false))
			silence(fl)
			lateKeys(t, s, 15)
			form()
			followWait(t, "bathroom at 25", func() bool { return fl.level(followBath) == 25 })
			if w := fl.wrote(followKitchen); len(w) != 0 {
				t.Fatalf("the silent member got %v", w)
			}
		})
	}
}

// lateRefusals makes the members decide as their agents do.
func lateRefusals(s *Server, fl *followFleet, refuse map[string]bool, fail error) (peers func() []string) {
	var seen []string
	s.writeFollowerFn = func(_ context.Context, addr netip.Addr, pct int, peer string) (int, error) {
		fl.mu.Lock()
		defer fl.mu.Unlock()
		seen = append(seen, peer)
		if peer == followPeerLate && refuse[addr.String()] {
			return 0, fail
		}
		fl.levels[addr.String()] = pct
		return pct, nil
	}
	return func() []string {
		fl.mu.Lock()
		defer fl.mu.Unlock()
		return append([]string(nil), seen...)
	}
}

// The members are told that these steps are from before they joined. One that
// keeps its level follows the keys from there on, and only those.
func TestAMemberThatRefusesTheLateSteps(t *testing.T) {
	t.Parallel()
	for name, fail := range map[string]error{"keeps its level": nil, "its agent does not answer": errors.New("no agent")} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s, fl, log, form := lateServer(t, followGroup(true, false))
			peers := lateRefusals(s, fl, map[string]bool{followBath: true}, fail)
			lateKeys(t, s, 15)
			form()
			followWait(t, "the refusal", func() bool { return log.has("a member did not take the steps") })
			fl.wantLevels(t, 5, 30)
			for _, p := range peers() {
				if p != followPeerLate {
					t.Fatalf("the member was told %q", p)
				}
			}
			s.NoteBoxVolumeLevel(14)
			fl.wantLevels(t, 4, 29)
		})
	}
	t.Run("a key in the same write", func(t *testing.T) {
		t.Parallel()
		s, fl, _, form := lateServer(t, followGroup(true, false))
		lateRefusals(s, fl, map[string]bool{followBath: true}, nil)
		lateKeys(t, s, 15)
		form()
		s.NoteBoxVolumeLevel(14)
		fl.wantLevels(t, 4, 29)
	})
	t.Run("the level read was not its own", func(t *testing.T) {
		t.Parallel()
		s, fl, _, form := lateServer(t, followGroup(true, false))
		first := true
		s.writeFollowerFn = func(_ context.Context, addr netip.Addr, pct int, peer string) (int, error) {
			fl.mu.Lock()
			defer fl.mu.Unlock()
			ip := addr.String()
			if ip == followBath && first {
				first = false
				fl.levels[ip] = 12 // the firmware's 30 is undone
				return 0, nil
			}
			fl.levels[ip] = pct
			return pct, nil
		}
		lateKeys(t, s, 15)
		form()
		s.NoteBoxVolumeLevel(14) // a key that comes in the same write counts
		fl.wantLevels(t, 4, 11)
		followQuiet()
		fl.wantLevels(t, 4, 11)
	})
}

// The firmware sets its own level within two seconds of a key: no step.
func TestAFirmwareLevelAfterAKeyIsNoLateStep(t *testing.T) {
	t.Parallel()
	s, fl, _, form := lateServer(t, followGroup(true, false))
	s.volumeKeyTraceHealthyFn = func() bool { return true }
	s.NoteBoxVolumeKey("VOLUME_UP", false, false, time.Now())
	s.NoteBoxVolumeLevel(21)
	s.NoteBoxVolumeLevel(5)
	lateKeys(t, s) // nobody follows yet
	form()
	wantNoLateWrite(t, fl)
}

// Up into the main speaker's ceiling and back to where it was.
func TestTheCeilingDoesNotTurnTheMembersDown(t *testing.T) {
	t.Parallel()
	s, fl, _, form := lateServer(t, followGroup(true, false))
	if err := os.WriteFile(s.maxVolumePath, []byte("30"), 0o600); err != nil {
		t.Fatal(err)
	}
	s.ownLevelSetFn = func(_ context.Context, v int) error { go s.NoteBoxVolumeLevel(v); return nil }
	for v := 21; v <= 32; v++ {
		s.NoteBoxVolumeLevel(v)
	}
	time.Sleep(100 * time.Millisecond)
	lateKeys(t, s, 20)
	form()
	wantNoLateWrite(t, fl)
}

func TestAFailedFormPassesNothingOn(t *testing.T) {
	t.Parallel()
	s, fl, _, _ := lateServer(t, followGroup(true, false))
	set := s.rejoinSetZoneFn
	s.rejoinSetZoneFn = func(ctx context.Context, h string, m boxapi.ZoneMember, l []boxapi.ZoneMember) error {
		_ = set(ctx, h, m, l)
		return errors.New("refused")
	}
	lateKeys(t, s, 15)
	if s.rejoinSetZone(context.Background(), followMasterIP, boxapi.ZoneMember{}, nil) == nil {
		t.Fatal("the error is lost")
	}
	wantNoLateWrite(t, fl)
}

func TestLateStepsAreForgotten(t *testing.T) {
	t.Parallel()
	for name, then := range map[string]func(*Server){
		"switched off": func(s *Server) {
			s.NoteBoxSourceChanged("UPNP", "STANDBY")
		},
		"switched on, the way off was not seen": func(s *Server) {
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
	t.Run("too long ago, and a key after the join", func(t *testing.T) {
		t.Parallel()
		s, fl, _, form := lateServer(t, followGroup(true, false))
		lateKeys(t, s, 15)
		lateAgo(s, 2*lateStepsFor)
		form()
		s.NoteBoxVolumeLevel(14)
		fl.wantLevels(t, 9, 29)
	})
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
		s.NoteOwnVolumeWrite(10)
		s.SpotifyVolumeStep(12, 10)
		s.NoteBoxVolumeLevel(10)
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
		"nobody touched it":       {func(*Server) {}, `{"value":9}`},
		"its wake still holds it": {func(s *Server) { s.groupWake.begin() }, `{"value":0}`},
		"a key while its wake held it": {func(s *Server) {
			s.groupWake.begin()
			s.groupWake.beginMuting()
			s.groupWake.endMuting()
			s.NoteBoxVolumeLevel(20)
			s.NoteBoxVolumeLevel(21)
			s.groupWake.end()
			_ = s.setOwnLevel(context.Background(), 14)
			s.NoteBoxVolumeLevel(14)
		}, `{"value":0}`},
		"it plays below that already": {func(s *Server) {
			_ = s.setOwnLevel(context.Background(), 9)
			s.NoteBoxVolumeLevel(9)
		}, `{"value":0}`},
		"STR muted it since": {func(s *Server) {
			_ = s.setOwnLevel(context.Background(), 0)
			s.NoteBoxVolumeLevel(0)
		}, `{"value":0}`},
		"it shows more than it plays at": {func(s *Server) { s.noteAwakeLevel(8) }, `{"value":0}`},
		"its slider":                     {func(s *Server) { put(s, "", "12") }, `{"value":0}`},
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
	if _, err := s.setPeerVolume(context.Background(), netip.MustParseAddr(followKitchen), 9, followPeerLate); !errors.Is(err, refused) || strings.Contains(err.Error(), "agent fallback") {
		t.Fatalf("got %v", err)
	}
}

// The main speaker reads the level the firmware set for a moment, and its write
// arrives after the member's own agent has undone it. And the other way round:
// the firmware's level comes after the turn-down.
func TestLateStepsAgainstTheFirmwaresOwnLevel(t *testing.T) {
	put := func(s *Server, level string) {
		r := httptest.NewRequest(http.MethodPut, "/api/box/volume", strings.NewReader(`{"value":`+level+`}`))
		r.Header.Set(stationVolumePeerHeader, followPeerLate)
		s.handleBoxVolume(httptest.NewRecorder(), r)
	}
	for name, start := range map[string]string{"start volume": "30", "level from before standby": ""} {
		t.Run(name, func(t *testing.T) {
			b := &wakeLevelBox{level: 30, fwLevel: 60}
			s := newLevelServer(t, b)
			s.newPlayRestoreT = &newPlayRestoreTiming{wait: 100 * time.Millisecond, poll: 10 * time.Millisecond, echo: time.Minute, settle: 30 * time.Second}
			if start != "" {
				writeStartVolume(t, s, start)
			}
			s.NoteBoxVolumeLevel(30)
			b.sleep()
			memberWokenForGroup(t, s)
			b.userSet(60)
			put(s, "56") // still held
			s.NoteBoxZoneState(groupWakeMaster)
			waitLevel(t, b, 30, "the join")
			time.Sleep(20 * time.Millisecond)
			b.userSet(60)
			waitLevel(t, b, 30, "the firmware's level undone")
			time.Sleep(20 * time.Millisecond)
			put(s, "56")
			time.Sleep(50 * time.Millisecond)
			if got := b.current(); got != 30 {
				t.Fatalf("level %d, louder than without the turn-down", got)
			}
			put(s, "26")
			waitLevel(t, b, 26, "the turn-down")
			time.Sleep(20 * time.Millisecond)
			b.userSet(60)
			waitLevel(t, b, 26, "the firmware's level over the turn-down")
		})
	}
}
