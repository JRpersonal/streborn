package webui

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/netip"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
)

// The levels of followServer: the kitchen starts at 10, the bathroom at 30.

func (fl *followFleet) level(ip string) int {
	fl.mu.Lock()
	defer fl.mu.Unlock()
	return fl.levels[ip]
}

// person sets a member's level the way its own slider or keys do.
func (fl *followFleet) person(ip string, level int) {
	fl.mu.Lock()
	defer fl.mu.Unlock()
	fl.levels[ip] = level
}

func (fl *followFleet) wantLevels(t *testing.T, kitchen, bath int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && (fl.level(followKitchen) != kitchen || fl.level(followBath) != bath) {
		time.Sleep(5 * time.Millisecond)
	}
	followQuiet() // and they have to stay there
	if k, b := fl.level(followKitchen), fl.level(followBath); k != kitchen || b != bath {
		t.Fatalf("members at %d and %d, want %d and %d", k, b, kitchen, bath)
	}
}

// endGesture lets the pause after a drag pass.
func endGesture(s *Server) {
	f := &s.groupFollow
	f.mu.Lock()
	defer f.mu.Unlock()
	f.gesture.lastAt = time.Now().Add(-2 * groupFollowGestureTTL)
}

// The report (#2929): every member went to the level of the main speaker. It
// has to move by the main speaker's steps, in every kind of group.
func TestSpotifyVolumeKeepsTheBalance(t *testing.T) {
	for _, permanent := range []bool{true, false} {
		s, fl := followServer(t, followGroup(permanent, false))
		s.SpotifyVolumeStep(20, 26)
		fl.wantLevels(t, 16, 36)
		s.SpotifyVolumeStep(26, 15)
		fl.wantLevels(t, 5, 25)
	}
}

// Steps that arrive while the group is still being looked up, or while a
// member is slow, are dropped as values but not as distance.
func TestSpotifyDragLosesNoSteps(t *testing.T) {
	s, fl := followServer(t, followGroup(false, false))
	hold := make(chan struct{})
	fl.hold = hold
	for v := 20; v < 40; v++ {
		s.SpotifyVolumeStep(v, v+1)
		time.Sleep(time.Millisecond)
	}
	fl.mu.Lock()
	fl.hold = nil
	fl.mu.Unlock()
	close(hold)
	fl.wantLevels(t, 30, 50)
	if n := len(fl.wrote(followKitchen)); n > 6 {
		t.Fatalf("20 steps must be coalesced, the kitchen got %d writes", n)
	}
}

// A member that runs into 0 or 100 gets its distance back within the drag.
func TestSpotifyDragKeepsTheDistanceAtTheEnds(t *testing.T) {
	s, fl := followServer(t, followGroup(false, false))
	s.SpotifyVolumeStep(20, 5)
	fl.wantLevels(t, 0, 15)
	s.SpotifyVolumeStep(5, 95)
	fl.wantLevels(t, 85, 100)
	s.SpotifyVolumeStep(95, 20)
	fl.wantLevels(t, 10, 30)
}

// 0 silences the group, and the distances are there again when it is turned up,
// also after a pause.
func TestSpotifyZeroSilencesTheGroupAndTheBalanceReturns(t *testing.T) {
	s, fl := followServer(t, followGroup(false, false))
	s.SpotifyVolumeStep(20, 0)
	fl.wantLevels(t, 0, 0)
	endGesture(s)
	s.SpotifyVolumeStep(0, 12)
	fl.wantLevels(t, 2, 22)
}

// Somebody moves one member while the Spotify slider is being moved: the
// member goes on from the level they chose. The step in which that is noticed
// is not made upwards, because it may be older than their hand.
func TestSpotifyDragRespectsAMemberMovedMeanwhile(t *testing.T) {
	s, fl := followServer(t, followGroup(false, false))
	s.SpotifyVolumeStep(20, 24)
	fl.wantLevels(t, 14, 34)
	fl.person(followKitchen, 3)
	s.SpotifyVolumeStep(24, 26)
	fl.wantLevels(t, 3, 36)
	s.SpotifyVolumeStep(26, 28)
	fl.wantLevels(t, 5, 38)
	fl.person(followBath, 60)
	s.SpotifyVolumeStep(28, 25)
	fl.wantLevels(t, 2, 57)
	// And after the pause the drag starts from what the members are at.
	fl.person(followBath, 20)
	endGesture(s)
	s.SpotifyVolumeStep(25, 26)
	fl.wantLevels(t, 3, 21)
}

// Turned down by hand to a level the drag had passed a moment before: that is
// no late report, and the next step does not undo it.
func TestSpotifyDragDoesNotUndoATurnDownToAPassedLevel(t *testing.T) {
	s, fl := followServer(t, followGroup(false, false))
	s.SpotifyVolumeStep(20, 24)
	fl.wantLevels(t, 14, 34)
	s.SpotifyVolumeStep(24, 28)
	fl.wantLevels(t, 18, 38)
	fl.person(followKitchen, 14)
	s.SpotifyVolumeStep(28, 29)
	fl.wantLevels(t, 14, 39)
	s.SpotifyVolumeStep(29, 30)
	fl.wantLevels(t, 15, 40)
}

// A member's report can trail the last write. It catches up, and the member
// loses no step.
func TestSpotifyDragIsNotMisledByALateReport(t *testing.T) {
	s, fl := followServer(t, followGroup(false, false))
	s.SpotifyVolumeStep(20, 24)
	fl.wantLevels(t, 14, 34)
	read := s.readMemberVolumeFn
	late := 2
	s.readMemberVolumeFn = func(ctx context.Context, host string) (boxapi.Volume, error) {
		v, err := read(ctx, host)
		fl.mu.Lock()
		defer fl.mu.Unlock()
		if host == followKitchen && late > 0 {
			late--
			v.Target, v.Actual = 10, 10 // still the level before the write
		}
		return v, err
	}
	s.SpotifyVolumeStep(24, 26)
	fl.wantLevels(t, 16, 36)
}

// One member has one writer: a key's write that is still on its way when the
// Spotify app turns the group down does not land last.
func TestKeyAndSpotifyDoNotWriteAMemberAgainstEachOther(t *testing.T) {
	s, fl := followServer(t, followGroup(true, false))
	hold := make(chan struct{})
	fl.hold = hold
	s.NoteBoxVolumeLevel(20)
	s.NoteBoxVolumeLevel(24) // key
	time.Sleep(60 * time.Millisecond)
	fl.mu.Lock()
	fl.hold = nil
	fl.mu.Unlock()
	s.NoteOwnVolumeWrite(15)
	s.NoteBoxVolumeLevel(15)
	s.SpotifyVolumeStep(24, 15)
	time.Sleep(60 * time.Millisecond)
	close(hold)
	fl.wantLevels(t, 5, 25)
}

// A frame that reports an earlier level of a Spotify drag late is no level a
// key press counts from.
func TestKeyAfterALateFrameOfASpotifyDrag(t *testing.T) {
	s, fl := followServer(t, followGroup(true, false))
	s.NoteBoxVolumeLevel(20)
	s.NoteOwnVolumeWrite(24)
	s.SpotifyVolumeStep(20, 24)
	s.NoteOwnVolumeWrite(30)
	s.SpotifyVolumeStep(24, 30)
	s.NoteBoxVolumeLevel(24)
	s.NoteBoxVolumeLevel(30)
	s.NoteBoxVolumeLevel(31) // key
	fl.wantLevels(t, 21, 41)
}

// A speaker that joins while the members are being looked up has the main
// speaker's level of that moment, and the steps before it are not its own. The
// same goes for a member somebody turned up by hand meanwhile.
func TestJoinerDuringTheLookUpIsNotRaisedTwice(t *testing.T) {
	s, fl := followServer(t, followGroup(false, false))
	zone := s.rejoinLiveZoneFn
	s.rejoinLiveZoneFn = func(ctx context.Context, host string) (boxapi.Zone, error) {
		time.Sleep(80 * time.Millisecond)
		return zone(ctx, host)
	}
	s.SpotifyVolumeStep(20, 40)
	time.Sleep(40 * time.Millisecond)
	fl.person(followKitchen, 40)
	fl.wantLevels(t, 40, 50)

	// Read too late to know what is in the level already.
	s, fl = followServer(t, followGroup(false, false))
	s.groupFollowT.slowRead = 20 * time.Millisecond
	release := blockReads(s)
	s.SpotifyVolumeStep(20, 40)
	time.Sleep(60 * time.Millisecond)
	fl.person(followKitchen, 40)
	release()
	fl.wantLevels(t, 40, 30)
	s.SpotifyVolumeStep(40, 41)
	fl.wantLevels(t, 41, 31)

	// A follower the stored group does not know is only found with the zone.
	z := followGroup(false, false)
	z.Slaves = z.Slaves[:1]
	s, fl = followServer(t, z)
	s.SpotifyVolumeStep(20, 40)
	fl.wantLevels(t, 30, 30)
	s.SpotifyVolumeStep(40, 41)
	fl.wantLevels(t, 31, 31)
}

// STR writes the level the speaker already has, and only one frame comes for
// several writes. A key press later counts from the level the speaker is at.
func TestKeyAfterFramesOfADragWentMissing(t *testing.T) {
	for _, drag := range [][]int{{30, 30, 30}, {30, 31, 30}} {
		s, fl := followServer(t, followGroup(true, false))
		fl.person(followBath, 40)
		s.NoteBoxVolumeLevel(20)
		for _, v := range drag {
			s.NoteOwnVolumeWrite(v)
		}
		s.NoteBoxVolumeLevel(30)
		s.groupFollow.mu.Lock()
		for i := range s.groupFollow.writes {
			s.groupFollow.writes[i].at = time.Now().Add(-4 * time.Second)
		}
		s.groupFollow.mu.Unlock()
		s.NoteBoxVolumeLevel(29)
		fl.wantLevels(t, 9, 39)
	}
}

// A key press from before Spotify's 0, reported after it, does not end the
// silence. One after it does.
func TestLateKeyFrameDoesNotEndTheSilence(t *testing.T) {
	s, fl := followServer(t, followGroup(true, false))
	s.NoteBoxVolumeLevel(20)
	s.NoteOwnVolumeWrite(0)
	s.SpotifyVolumeStep(20, 0)
	s.NoteBoxVolumeLevel(21)
	s.NoteBoxVolumeLevel(0)
	fl.wantLevels(t, 0, 0)
	s.groupFollow.mu.Lock()
	s.groupFollow.zeroAt = time.Now().Add(-4 * time.Second)
	s.groupFollow.mu.Unlock()
	s.NoteBoxVolumeLevel(1)
	fl.wantLevels(t, 0, 11)
}

// Volume up right after Spotify's 0 can be an older press for 3 s. Then the
// members come back with their distance and do not wait for another press. A
// frame that really was from before the 0 leaves them silent.
func TestKeysRightAfterZeroCountOnceItIsSure(t *testing.T) {
	for _, tc := range []struct{ main, kitchen, bath int }{{15, 5, 25}, {0, 0, 0}} {
		synctest.Test(t, func(t *testing.T) {
			s, fl := followServer(t, followGroup(true, false))
			s.groupFollowT = nil // the real waits
			s.NoteBoxVolumeLevel(20)
			s.NoteOwnVolumeWrite(0)
			s.SpotifyVolumeStep(20, 0)
			s.NoteBoxVolumeLevel(0)
			time.Sleep(500 * time.Millisecond)
			for v := 1; v <= 15; v++ {
				s.NoteBoxVolumeLevel(v)
				time.Sleep(50 * time.Millisecond)
			}
			fl.person(followMasterIP, tc.main)
			if k, b := fl.level(followKitchen), fl.level(followBath); k != 0 || b != 0 {
				t.Fatalf("members at %d and %d right after the 0, want silence", k, b)
			}
			time.Sleep(3 * time.Second)
			if k, b := fl.level(followKitchen), fl.level(followBath); k != tc.kitchen || b != tc.bath {
				t.Fatalf("main speaker at %d: members at %d and %d, want %d and %d", tc.main, k, b, tc.kitchen, tc.bath)
			}
			time.Sleep(time.Minute)
		})
	}
}

// After 0 the main speaker alone is turned up past the level it had before.
// The members come back as if the 0 had not been: from 10 and 30 by the one
// step the Spotify app makes, not to their distance from the new level.
func TestRiseOfTheMainSpeakerAloneAfterZeroIsNotTheMembers(t *testing.T) {
	for _, how := range []string{"slider", "keys"} {
		s, fl := followServer(t, followGroup(false, false))
		s.NoteBoxVolumeLevel(20)
		s.NoteOwnVolumeWrite(0)
		s.SpotifyVolumeStep(20, 0)
		s.NoteBoxVolumeLevel(0)
		fl.wantLevels(t, 0, 0)
		if how == "slider" {
			s.noteOwnVolumeWrite(50)
		}
		s.NoteBoxVolumeLevel(50)
		s.SpotifyVolumeStep(50, 49)
		fl.wantLevels(t, 0, 0)
		endGesture(s)
		s.SpotifyVolumeStep(49, 51)
		fl.wantLevels(t, 11, 31)
	}
}

// After 0 the main speaker is turned up in STR, which moves it alone. The next
// step of the Spotify app brings the members back to their distance; a step
// down does not.
func TestDistancesReturnAfterZeroAndASliderInSTR(t *testing.T) {
	s, fl := followServer(t, followGroup(false, false))
	s.NoteBoxVolumeLevel(20)
	s.SpotifyVolumeStep(20, 0)
	fl.wantLevels(t, 0, 0)
	s.noteOwnVolumeWrite(20)
	s.NoteBoxVolumeLevel(20)
	fl.wantLevels(t, 0, 0)
	s.SpotifyVolumeStep(20, 19)
	fl.wantLevels(t, 0, 0)
	s.SpotifyVolumeStep(19, 22)
	fl.wantLevels(t, 12, 32)
}

// The same when the 0 arrives while STR holds the speaker for a wake.
func TestDistancesReturnAfterZeroDuringAMutedWake(t *testing.T) {
	s, fl := followServer(t, followGroup(false, false))
	s.NoteBoxVolumeLevel(20)
	s.groupWake.begin()
	s.noteOwnVolumeWrite(0)
	s.NoteBoxVolumeLevel(0)
	s.SpotifyVolumeStep(-1, 0)
	fl.wantLevels(t, 0, 0)
	s.groupWake.end()
	s.noteOwnVolumeWrite(20)
	s.NoteBoxVolumeLevel(20)
	s.SpotifyVolumeStep(20, 22)
	fl.wantLevels(t, 12, 32)
}

// A zone read that hangs costs its own time and not the whole gesture, and the
// members are then asked whom they follow.
func TestZeroReachesTheMembersWhenTheZoneReadHangs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, fl := followServer(t, followGroup(false, false))
		s.groupFollowT = nil // the real waits
		s.rejoinLiveZoneFn = func(ctx context.Context, _ string) (boxapi.Zone, error) {
			<-ctx.Done()
			return boxapi.Zone{}, ctx.Err()
		}
		s.SpotifyVolumeStep(20, 0)
		time.Sleep(15 * time.Second)
		if k, b := fl.level(followKitchen), fl.level(followBath); k != 0 || b != 0 {
			t.Fatalf("members at %d and %d, want silence", k, b)
		}
	})
}

// 0 without a known level of the main speaker silences everybody. On the way
// up there is no distance to return to, so all count from 0.
func TestSpotifyZeroWithAnUnknownLevel(t *testing.T) {
	s, fl := followServer(t, followGroup(false, false))
	s.SpotifyVolumeStep(-1, 0)
	fl.wantLevels(t, 0, 0)
	s.SpotifyVolumeStep(0, 6)
	fl.wantLevels(t, 6, 6)
	s.SpotifyVolumeStep(-1, 80) // and nothing else is passed on
	fl.wantLevels(t, 6, 6)
}

// The safety net: whatever the arithmetic says, a member does not rise by more
// than the main speaker did, and not at all when that one fell.
func TestAMemberNeverRisesMoreThanTheMainSpeaker(t *testing.T) {
	s, fl := followServer(t, followGroup(false, false))
	var buf bytes.Buffer
	s.logger = slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn}))
	s.SpotifyVolumeStep(20, 22)
	fl.wantLevels(t, 12, 32)
	s.groupFollow.mu.Lock()
	for _, m := range s.groupFollow.gesture.members {
		m.base += 60 // a mistake somewhere
	}
	s.groupFollow.mu.Unlock()
	s.SpotifyVolumeStep(22, 25)
	fl.wantLevels(t, 15, 35)
	s.SpotifyVolumeStep(25, 10)
	fl.wantLevels(t, 15, 35)
	for _, want := range []string{"held a member back", "memberStart=10", "masterFrom=20", "masterNow=25", "spotifySteps=5", "limit=15"} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("the warning lacks %q:\n%s", want, buf.String())
		}
	}
}

// The main speaker's own keys move it alone in a group that is not permanent.
// The next Spotify step does not pass that move on.
func TestSpotifyStepLeavesOutTheMainSpeakersOwnMoves(t *testing.T) {
	s, fl := followServer(t, followGroup(false, false))
	s.SpotifyVolumeStep(20, 24)
	fl.wantLevels(t, 14, 34)
	s.SpotifyVolumeStep(10, 11) // somebody had turned it from 24 to 10
	fl.wantLevels(t, 15, 35)
}

// A key press on the main speaker of a permanent group right after a Spotify
// change counts from where Spotify left the members.
func TestKeyGestureAfterASpotifyChangeCountsFromTheNewLevels(t *testing.T) {
	s, fl := followServer(t, followGroup(true, false))
	s.noteGroupFollowLevel(20, false)
	s.noteGroupFollowLevel(21, false) // key
	fl.wantLevels(t, 11, 31)
	s.noteOwnVolumeWrite(30)
	s.SpotifyVolumeStep(21, 30)
	s.noteGroupFollowLevel(30, false) // the speaker reports it
	fl.wantLevels(t, 20, 40)
	s.noteGroupFollowLevel(31, false) // key
	fl.wantLevels(t, 21, 41)
}

// A member with a volume ceiling stops at it and keeps its distance.
func TestSpotifyDragAndAMembersOwnCeiling(t *testing.T) {
	s, fl := followServer(t, followGroup(false, false))
	var peers []string
	s.writeFollowerFn = func(_ context.Context, addr netip.Addr, pct int, peer string) (int, error) {
		if addr.String() == followKitchen {
			pct = min(pct, 20)
		}
		fl.mu.Lock()
		defer fl.mu.Unlock()
		peers = append(peers, peer)
		fl.levels[addr.String()] = pct
		return pct, nil
	}
	s.SpotifyVolumeStep(20, 40)
	fl.wantLevels(t, 20, 50)
	s.SpotifyVolumeStep(40, 25)
	fl.wantLevels(t, 15, 35)
	for _, p := range peers {
		if p != "spotify-group" {
			t.Fatalf("the member must be told the origin, got %q", p)
		}
	}
}

// Both halves of a stereo pair play at one level.
func TestSpotifyVolumeKeepsAStereoPairEqual(t *testing.T) {
	z := followGroup(false, true)
	z.Slaves = z.Slaves[:1]
	s, fl := followServer(t, z)
	fl.live.Members = fl.live.Members[:1]
	s.SpotifyVolumeStep(20, 26)
	fl.wantLevels(t, 26, 30)
}

// A pair inside a group: its firmware gives each half the other's level. That
// must not be counted as a person's change, or the halves climb on each other.
func TestSpotifyDragWithAPairAmongTheMembers(t *testing.T) {
	s, fl := followServer(t, followGroup(false, false))
	fl.person(followBath, 10)
	s.writeFollowerFn = func(_ context.Context, _ netip.Addr, pct int, _ string) (int, error) {
		fl.mu.Lock()
		defer fl.mu.Unlock()
		fl.levels[followKitchen], fl.levels[followBath] = pct, pct
		return pct, nil
	}
	s.SpotifyVolumeStep(20, 21)
	fl.wantLevels(t, 11, 11)
	for v := 21; v < 30; v++ {
		s.SpotifyVolumeStep(v, v+1)
		time.Sleep(3 * time.Millisecond)
	}
	fl.wantLevels(t, 20, 20)
}

// While STR holds the speaker at 0 for a wake, the way up from there is no
// distance for the members.
func TestSpotifyVolumeDuringAMutedWakeDoesNotRaiseTheMembers(t *testing.T) {
	s, fl := followServer(t, followGroup(false, false))
	s.groupWake.begin()
	if !s.VolumeHeld() {
		t.Fatal("a muted wake holds the level")
	}
	s.SpotifyVolumeStep(-1, 40) // what the bridge makes of a held level
	followQuiet()
	s.groupWake.end()
	fl.wantLevels(t, 10, 30)
	s.SpotifyVolumeStep(40, 42)
	fl.wantLevels(t, 12, 32)
}

// A zone read that fails once is repeated and the steps are still applied. One
// that keeps failing leaves the members alone.
func TestSpotifyVolumeWhenTheZoneCannotBeRead(t *testing.T) {
	s, fl := followServer(t, followGroup(false, false))
	calls := 0
	live := fl.live
	s.rejoinLiveZoneFn = func(context.Context, string) (boxapi.Zone, error) {
		fl.mu.Lock()
		defer fl.mu.Unlock()
		if calls++; calls == 1 {
			return boxapi.Zone{}, errors.New("no answer")
		}
		return live, nil
	}
	s.SpotifyVolumeStep(20, 23)
	fl.wantLevels(t, 13, 33)

	s, fl = followServer(t, followGroup(false, false))
	fl.liveErr = errors.New("no answer")
	s.rejoinReadZoneMasterFn = func(context.Context, string) string { return "" }
	s.SpotifyVolumeStep(20, 90)
	fl.wantLevels(t, 10, 30)
}

// Only the speakers in the live zone are moved, a muted one is not, and
// nothing happens when another speaker leads.
func TestSpotifyVolumeReachesOnlyWhoPlaysAlong(t *testing.T) {
	s, fl := followServer(t, followGroup(true, false))
	fl.live.Members = fl.live.Members[:1]
	s.SpotifyVolumeStep(20, 25)
	fl.wantLevels(t, 15, 30)

	s, fl = followServer(t, followGroup(true, false))
	fl.muted[followBath] = true
	s.SpotifyVolumeStep(20, 25)
	fl.wantLevels(t, 15, 30)

	s, fl = followServer(t, followGroup(true, false))
	fl.live.Master = "SOMEBODY"
	s.SpotifyVolumeStep(20, 25)
	fl.wantLevels(t, 10, 30)
}

// An answer without a level (an older STR version on the member) counts as the
// level asked for.
func TestLevelTaken(t *testing.T) {
	for in, want := range map[string]int{`{"value":40}`: 40, `{"value":0}`: 0, `{}`: 60, ``: 60, `ok`: 60, `{"value":90}`: 60} {
		if got := levelTaken([]byte(in), 60); got != want {
			t.Errorf("%q: got %d, want %d", in, got, want)
		}
	}
}

// The phone's group slider steps from the levels its last step wrote. What the
// Spotify app or a volume key did to the group since has to be in there, for
// the main speaker and for the members: from 30, turned down to 5, one step up
// is 6 and not 31.
func TestGroupStepStartsFromWhatSpotifyAndTheKeysSet(t *testing.T) {
	s, fl := followServer(t, followGroup(true, false))
	want := func(master, kitchen, bath int) {
		t.Helper()
		fl.wantLevels(t, kitchen, bath)
		fresh, levels := s.groupStepLevels()
		if !fresh || levels[s.boxHost] != master || levels[followKitchen] != kitchen || levels[followBath] != bath {
			t.Fatalf("the next group step starts from %v (fresh %v), want %d, %d and %d", levels, fresh, master, kitchen, bath)
		}
	}
	fl.person(followKitchen, 30)
	fl.person(followBath, 40)
	s.NoteBoxVolumeLevel(50)
	s.noteGroupStep(map[string]int{s.boxHost: 50, followKitchen: 30, followBath: 40}, false)
	s.NoteOwnVolumeWrite(25)
	s.SpotifyVolumeStep(50, 25)
	s.NoteBoxVolumeLevel(25)
	want(25, 5, 15)
	s.NoteBoxVolumeLevel(24)
	want(24, 4, 14)
}
