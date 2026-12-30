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
// the number of steps the main speaker moved. The gesture, the members' levels
// and the writers are those of the main speaker's volume keys
// (groupvolumefollow.go). What differs:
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

// spotifyZoneReads is how often this speaker's zone is asked for before a step
// is given up. The steps that arrive meanwhile are not lost: the gesture
// carries the newest level.
const spotifyZoneReads = 3

// SpotifyVolumeStep moves the members of the group this speaker leads after
// the Spotify app moved this speaker from one level to another. It never
// blocks. It returns the number of members it moves, -1 while they are still
// being looked up.
func (s *Server) SpotifyVolumeStep(from, to int) int {
	if !s.hasStoredGroup() {
		return 0
	}
	// STR holds this speaker at 0 or at a level of its own while it wakes. The
	// distance from there is not one the person made.
	held := s.newPlayLevel.held() || s.groupWake.holding()
	now := time.Now()
	f := &s.groupFollow
	f.mu.Lock()
	defer f.mu.Unlock()
	g := f.spotify
	if g == nil || g.expired(now) {
		g = &groupFollowGesture{anchor: from, from: from, level: from, spotify: true,
			how: "the Spotify app's volume", resume: f.resumeFromSilence(from)}
		f.spotify = g
	}
	if held {
		from = to
	}
	// The main speaker was moved by other means since the last step (its keys,
	// a slider in STR). Those are not the Spotify app's to pass on.
	g.anchor += from - g.level
	g.level, g.lastAt = to, now
	switch {
	case g.ready:
		s.applyGestureLocked(g)
		return len(g.members)
	case !g.loading:
		g.loading = true
		go s.spotifyFollowLoad(g)
	}
	return -1
}

// resumeFromSilence returns the distance each member had to the main speaker
// when the Spotify app turned the group to 0, for a gesture that starts there.
// Caller holds f.mu.
func (f *groupFollowState) resumeFromSilence(from int) map[netip.Addr]int {
	g := f.spotify
	if from != 0 || g == nil || g.level != 0 || g.equal {
		return nil
	}
	out := make(map[netip.Addr]int, len(g.members))
	for _, m := range g.members {
		out[m.addr] = m.base - g.anchor
	}
	return out
}

// spotifyFollowLoad begins a gesture of the Spotify app's slider: it finds the
// members that follow this speaker right now and reads their levels.
func (s *Server) spotifyFollowLoad(g *groupFollowGesture) {
	t := s.groupFollowTimes()
	time.Sleep(t.debounce)
	f := &s.groupFollow
	var (
		live   []followLiveMember
		stereo bool
		err    error
	)
	for i := 0; i < spotifyZoneReads; i++ {
		if i > 0 {
			time.Sleep(t.zoneRetry)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		live, stereo, err = s.liveFollowers(ctx)
		cancel()
		if err == nil {
			break
		}
	}
	if err != nil {
		f.mu.Lock()
		if f.spotify == g {
			f.spotify = nil
		}
		from, to := g.from, g.level
		f.mu.Unlock()
		s.logger.Warn("group volume: the speaker did not say who follows it, the members keep their level",
			"origin", followPeerSpotify, "from", from, "to", to, "err", err)
		return
	}
	var members []*groupFollowMember
	if len(live) > 0 {
		ctx, cancel := context.WithTimeout(context.Background(), t.memberBudget)
		members = s.readFollowBases(ctx, g, live)
		cancel()
	}
	f.mu.Lock()
	g.members, g.equal = members, stereo
	g.loading, g.ready = false, true
	from, to := g.from, g.level
	s.applyGestureLocked(g)
	f.mu.Unlock()
	if len(live) == 0 {
		return // no speaker follows right now
	}
	s.logger.Info("group volume: the Spotify app moves the group",
		"from", from, "to", to, "members", len(members), "following", len(live), "stereoPair", stereo)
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
