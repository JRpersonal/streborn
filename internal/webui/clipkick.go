package webui

import (
	"context"
	"sync"
	"time"
)

// clipkick.go: a clip on a speaker that was not playing starts nothing for its
// permanent group.
//
// An announcement (or the built-in game) that finds the speaker asleep wakes
// it, and the firmware then starts its last station by itself. That start
// reaches STR as a play edge and as a preset frame, like a key press, and both
// re-form the permanent group. Field bundle (#2389, v1.26.2): the member took
// 14.7 s to wake, the clip was over and the main speaker back in standby 1.9 s
// before that, and the /setZone switched it on again, on its last station. The
// clip's own start on an awake, silent speaker is a play edge too.
//
// So while such a clip has the speaker, the play kicks wait. If somebody
// starts something meanwhile, the clip leaves the speaker to it and the kick
// goes out then; otherwise it is dropped with the clip.
type clipKick struct {
	mu sync.Mutex
	// active counts the clips on a speaker that was not playing, woken those
	// of them that took it out of standby.
	active, woken int
	// waiting: a kick came meanwhile. person: somebody started something.
	waiting, person bool
}

// holdGroupKickForClip starts the wait for a clip that found the speaker in
// prev, and returns its release. A speaker that was playing, or that could not
// be read, keeps the kicks.
func (s *Server) holdGroupKickForClip(prev nowPlayingSnapshot) (release func()) {
	if prev.Source == "" || announceWasPlaying(prev.PlayStatus) {
		return func() {}
	}
	woken := 0
	if prev.Source == "STANDBY" {
		woken = 1
	}
	k := &s.clipKick
	k.mu.Lock()
	k.active++
	k.woken += woken
	k.mu.Unlock()
	return func() {
		k.mu.Lock()
		k.active--
		k.woken -= woken
		kick := false
		if k.active == 0 {
			kick = k.waiting && k.person
			k.waiting, k.person = false, false
		}
		k.mu.Unlock()
		if kick {
			s.KickDefaultGroup()
		}
	}
}

// notePersonTookClip records that somebody started something while the clip had
// the speaker, so a waiting kick goes out at the release.
func (s *Server) notePersonTookClip() {
	s.clipKick.mu.Lock()
	defer s.clipKick.mu.Unlock()
	s.clipKick.person = s.clipKick.active > 0
}

// playKickWaitsForClip reports whether a play kick has to wait, and keeps it.
func (s *Server) playKickWaitsForClip() bool {
	k := &s.clipKick
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.active == 0 {
		return false
	}
	if !k.waiting {
		k.waiting = true
		s.logger.Info("group re-form: an announcement or the game has a speaker that was not playing, the group only forms if somebody starts something")
	}
	return true
}

// clipOnIdleSpeaker reports whether such a clip has the speaker right now.
func (s *Server) clipOnIdleSpeaker() bool {
	s.clipKick.mu.Lock()
	defer s.clipKick.mu.Unlock()
	return s.clipKick.active > 0
}

// wokenForClip reports whether STR took the speaker out of standby for the clip
// that has it now. Its power-on is then nobody asking for the last station.
func (s *Server) wokenForClip() bool {
	s.clipKick.mu.Lock()
	defer s.clipKick.mu.Unlock()
	return s.clipKick.woken > 0
}

// defaultGroupOvertaken is the last look before a /setZone nobody asked for by
// name: waking the members takes up to 20 s, and a /setZone on a main speaker
// that went to standby meanwhile switches it on again. needPlaying is a round
// that a play started: a play that ended is no reason for a group any more.
//
// The play counts as the current one as long as the speaker plays: somebody
// stepping to another station still wants the group. What does not play is
// read twice, so the gap between two stations ends no round, and a failed read
// is no evidence.
func (s *Server) defaultGroupOvertaken(ctx context.Context, needPlaying bool, started time.Time) bool {
	why := ""
	var np nowPlayingSnapshot
	switch {
	case needPlaying && s.playKickWaitsForClip(), s.clipOnIdleSpeaker():
		why = "an announcement or the game has the speaker"
	default:
		for try := 1; try <= 2; try++ {
			if try > 1 {
				time.Sleep(s.zoneTimes().overtakenRecheckAfter)
			}
			np = s.rejoinReadNowPlaying(ctx, s.boxHost)
			switch {
			case np.Source == "STANDBY":
				why = "the main speaker is in standby"
			case np.Source != "" && needPlaying && !announceWasPlaying(np.PlayStatus):
				why = "the main speaker stopped playing"
			default:
				return false
			}
		}
	}
	s.logger.Info("default group: overtaken while its members woke, not forming it",
		"reason", why, "source", np.Source, "playStatus", np.PlayStatus, "formingForMs", time.Since(started).Milliseconds())
	return true
}

// putWokenMembersBack sends the members a dropped round woke back to standby.
// Only a member that plays nothing and is in no group goes; a member that
// plays is looked at once more after its quiet wake stopped what its firmware
// resumed (stopSelfResumeBeforeRestore), and what plays then is somebody's.
// A newer round needs its members awake and ends this.
func (s *Server) putWokenMembersBack(ips []string) {
	round := s.defaultFormRound.Load()
	for _, ip := range ips {
		go func() {
			if s.putWokenMemberBack(ip, round) {
				return
			}
			time.Sleep(s.zoneTimes().wokenMemberSecondLook)
			if !s.putWokenMemberBack(ip, round) {
				s.logger.Info("default group: a member woken for the group plays or does not answer, leaving it on", "ip", ip)
			}
		}()
	}
}

// putWokenMemberBack is one look of putWokenMembersBack; false asks for another.
func (s *Server) putWokenMemberBack(ip string, round uint64) (done bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	np := s.rejoinReadNowPlaying(ctx, ip)
	switch {
	case np.Source == "STANDBY":
		return true
	case np.Source == "" || announceWasPlaying(np.PlayStatus):
		return false
	case s.rejoinReadZoneMaster(ctx, ip) != "" || s.defaultFormRound.Load() != round:
		return true
	}
	if err := s.sleepStandby(ctx, ip); err != nil {
		s.logger.Warn("default group: a member woken for the group could not be put back to standby", "ip", ip, "err", err)
		return true
	}
	s.logger.Info("default group: member was only woken for the group, back to standby", "ip", ip)
	return true
}
