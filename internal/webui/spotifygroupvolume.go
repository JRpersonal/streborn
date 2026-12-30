package webui

// spotifygroupvolume.go: the Spotify app's volume in a group (#2929).
//
// The Spotify engine runs only on the main speaker of a group, so a volume
// change in the Spotify app reaches only that speaker. The members have to be
// moved by STR. That used to send every member the level the app asked for,
// which threw away the balance between the speakers: members at 8, 9 and 19
// all went to 16, and one whose own slider was being moved was pulled back in
// the middle of it.
//
// The rule is the group slider's (#401, followTarget): every member moves by
// the number of steps the main speaker moved. The gesture and its writers are
// those of the main speaker's volume keys (groupvolumefollow.go), one gesture
// for both, so a member has one writer. What differs:
//
//   - The steps are told (SpotifyVolumeStep) and not read from the speaker's
//     frames, because the engine knows the level each one started from.
//   - Every group this speaker leads follows, not only a permanent one.
//   - 0 means silence for the whole group. A member louder than the main
//     speaker would otherwise play on with the slider at its end, and the
//     Spotify app has no other way to silence it. The distances come back when
//     the slider goes up again.
//   - A stereo pair plays at one level, so its other half gets the main
//     speaker's level.

import (
	"context"
	"net/netip"
	"strings"
	"time"

	"github.com/JRpersonal/streborn/internal/zones"
)

// noFollowersFor is how long the answer "nobody follows this speaker" holds. A
// drag is many steps, and each would ask the speaker again.
const noFollowersFor = 5 * time.Second

// VolumeHeld reports whether STR holds this speaker at 0 or at a level of its
// own for a wake. A distance measured from there is not one a person made.
func (s *Server) VolumeHeld() bool {
	return s.newPlayLevel.held() || s.groupWake.holding()
}

// SpotifyVolumeStep moves the members of the group this speaker leads after
// the Spotify app moved this speaker from one level to another. from is
// negative when that level is not known: then only 0 is passed on, because the
// silence of a group needs no distance. It never blocks. It returns the number
// of members it moves, -1 while they are still being looked up.
func (s *Server) SpotifyVolumeStep(from, to int) int {
	if !s.hasStoredGroup() || (from < 0 && to != 0) {
		return 0
	}
	now := time.Now()
	f := &s.groupFollow
	f.mu.Lock()
	defer f.mu.Unlock()
	g := f.gesture
	if g == nil && now.Sub(f.noFollowersAt) < noFollowersFor &&
		!s.groupWake.lastZoneChange().After(f.noFollowersAt) {
		return 0
	}
	if g != nil && from >= 0 && from != g.level {
		// The main speaker was moved by other means since the last step. That
		// is not the Spotify app's to pass on.
		g.level, g.ended = from, true
	}
	step := to - from
	if from < 0 {
		step = 0
	}
	start := s.acceptStepLocked(step, to, true, "the Spotify app's volume", now)
	g = f.gesture
	if from < 0 {
		// Silence without a known distance: from here on everybody counts
		// from 0, like the main speaker.
		g.flat = true
		g.appSteps, g.keySteps = 0, 0
		for _, m := range g.members {
			m.base, m.start, m.mainAt, m.sentOff, m.triedOff = 0, 0, 0, 0, 0
		}
	}
	if start != nil {
		go s.groupFollowLoad(start)
	}
	if !g.ready {
		return -1
	}
	return len(g.members)
}

// resumeFromSilence returns the level each member of the gesture before would
// have with the main speaker at 0, not clamped, for a gesture that starts
// there after the Spotify app had turned the group to 0.
func resumeFromSilence(old *groupFollowGesture, from int) map[netip.Addr]int {
	if from != 0 || old == nil || !old.silent || old.equal {
		return nil
	}
	out := make(map[netip.Addr]int, len(old.members))
	for _, m := range old.members {
		out[m.addr] = m.base + old.off(m)
	}
	return out
}

// liveFollowers returns the speakers that follow this one RIGHT NOW. The
// stored group is only the cheap precondition: it outlives the firmware's zone
// on purpose (a member leaves to play on its own, a reboot drops the zone) and
// its addresses are stale DHCP hints, so writing to it raw moved speakers that
// had left the group long ago.
func (s *Server) liveFollowers(ctx context.Context) (out []followLiveMember, stereo bool, err error) {
	if s.zones == nil {
		return nil, false, nil
	}
	z, ok := s.zones.Get()
	if !ok || len(z.Slaves) == 0 {
		return nil, false, nil
	}
	live, err := s.rejoinLiveZone(ctx, s.boxHost)
	if err != nil {
		return nil, z.Stereo, err
	}
	if live.Master == "" || !strings.EqualFold(live.Master, z.Master) {
		return nil, z.Stereo, nil // no live group, or somebody else leads it
	}
	seen := map[netip.Addr]bool{}
	for _, m := range live.Members {
		// The list can include the main speaker itself.
		addr, ok := lanPeerAddr(m.IP)
		if !ok || seen[addr] || strings.EqualFold(m.DeviceID, live.Master) {
			continue
		}
		seen[addr] = true
		out = append(out, followLiveMember{name: s.peerName(zones.Member{IP: m.IP}), addr: addr})
	}
	return out, z.Stereo, nil
}
