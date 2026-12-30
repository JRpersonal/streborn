package webui

import (
	"context"
	"errors"
	"net/netip"
	"testing"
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

// staleReads makes every member read look at the member again, instead of
// trusting the read a moment ago.
func staleReads(s *Server) {
	f := &s.groupFollow
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, m := range f.spotify.members {
		m.readAt = time.Time{}
	}
}

// endSpotifyGesture lets the pause after a drag pass.
func endSpotifyGesture(s *Server) {
	f := &s.groupFollow
	f.mu.Lock()
	defer f.mu.Unlock()
	f.spotify.lastAt = time.Now().Add(-2 * groupFollowGestureTTL)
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
	endSpotifyGesture(s)
	s.SpotifyVolumeStep(0, 12)
	fl.wantLevels(t, 2, 22)
}

// Somebody moves one member while the Spotify slider is being moved: the
// member goes on from the level they chose.
func TestSpotifyDragRespectsAMemberMovedMeanwhile(t *testing.T) {
	s, fl := followServer(t, followGroup(false, false))
	s.SpotifyVolumeStep(20, 24)
	fl.wantLevels(t, 14, 34)
	fl.person(followKitchen, 3)
	staleReads(s)
	s.SpotifyVolumeStep(24, 26)
	fl.wantLevels(t, 5, 36)
	// And after the pause the drag starts from what the members are at.
	fl.person(followBath, 20)
	endSpotifyGesture(s)
	s.SpotifyVolumeStep(26, 27)
	fl.wantLevels(t, 6, 21)
}

// A member's report can trail the last write. That is not a person's change.
func TestSpotifyDragIsNotMisledByALateReport(t *testing.T) {
	s, fl := followServer(t, followGroup(false, false))
	s.SpotifyVolumeStep(20, 24)
	fl.wantLevels(t, 14, 34)
	fl.person(followKitchen, 10) // still reports the level before the write
	staleReads(s)
	s.SpotifyVolumeStep(24, 26)
	fl.wantLevels(t, 16, 36)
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
	time.Sleep(groupFollowReadFresh)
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
	staleReads(s)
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
		staleReads(s)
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
	s.SpotifyVolumeStep(0, 40)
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
