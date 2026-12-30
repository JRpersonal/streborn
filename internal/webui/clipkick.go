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
	// wokenEndedAt is when the last clip that woke the speaker let go of it.
	wokenEndedAt time.Time
	// clipAt is when the running clip, or the last one, was first seen playing.
	clipAt time.Time
	// taken: somebody started something during that clip.
	taken bool
	// volumeAt is when STR last wrote the volume for a clip.
	volumeAt time.Time
}

func (k *clipKick) noteVolumeWrite() {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.volumeAt = time.Now()
}

func (k *clipKick) lastVolumeWrite() time.Time {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.volumeAt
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
	k.clipAt, k.taken = time.Time{}, false
	k.mu.Unlock()
	return func() {
		k.mu.Lock()
		k.active--
		k.woken -= woken
		if woken > 0 {
			k.wokenEndedAt = time.Now()
		}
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
	s.clipKick.taken = true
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

// WokenForClipSince reports whether, at any moment after t, a clip had the
// speaker that took it out of standby, and the start at t was not a person's
// key (the evidence of keyTookWokenClip). For the first press rescue in
// cmd/agent.
func (s *Server) WokenForClipSince(t time.Time) bool {
	k := &s.clipKick
	k.mu.Lock()
	held, clipAt, taken := k.woken > 0 || k.wokenEndedAt.After(t), k.clipAt, k.taken
	k.mu.Unlock()
	pressed := !clipAt.IsZero() && !t.Before(clipAt) && (taken || s.keyWithActivitySince(clipAt))
	return held && !pressed
}

// noteClipPlaying records when the clip was first seen playing.
func (s *Server) noteClipPlaying(at time.Time) {
	s.clipKick.mu.Lock()
	defer s.clipKick.mu.Unlock()
	s.clipKick.clipAt = at
}

// defaultGroupOvertaken is the last look before a /setZone nobody asked for by
// name: waking the members takes up to 20 s, and a /setZone on a main speaker
// that went to standby meanwhile switches it on again. needPlaying is a round
// that a play started: a play that ended is no reason for a group any more.
//
// Standby ends the round at once. Silence does not: a slow key (Spotify) or an
// announcement over music leaves the speaker silent for seconds between two
// plays, so it gets overtakenWait to play again. A speaker that cannot be read
// for all of that time is no evidence.
func (s *Server) defaultGroupOvertaken(ctx context.Context, needPlaying bool, started time.Time) bool {
	why := ""
	var np nowPlayingSnapshot
	for deadline := time.Now().Add(s.zoneTimes().overtakenWait); ; time.Sleep(s.zoneTimes().overtakenPoll) {
		if (needPlaying && s.playKickWaitsForClip()) || s.clipOnIdleSpeaker() {
			why = "an announcement or the game has the speaker"
			break
		}
		np = s.rejoinReadNowPlaying(ctx, s.boxHost)
		if np.Source == "STANDBY" {
			why = "the main speaker is in standby"
			break
		}
		if np.Source != "" {
			if !needPlaying || announceWasPlaying(np.PlayStatus) {
				return false
			}
			why = "the main speaker stopped playing"
		}
		if ctx.Err() != nil || !time.Now().Before(deadline) {
			break
		}
	}
	if why == "" {
		return false
	}
	s.logger.Info("default group: overtaken while its members woke, not forming it",
		"reason", why, "source", np.Source, "playStatus", np.PlayStatus, "formingForMs", time.Since(started).Milliseconds())
	return true
}

// putWokenMembersBack sends the members a dropped round woke back to standby,
// with one look at each once its quiet wake has let go of it: until then the
// member is muted, and one switched off now would keep the 0. In doubt a
// member stays on. A newer round needs its members awake and ends this.
func (s *Server) putWokenMembersBack(ips []string) {
	round := s.defaultFormRound.Load()
	for _, ip := range ips {
		time.AfterFunc(s.zoneTimes().wokenMemberLookAfter, func() { s.putWokenMemberBack(ip, round) })
	}
}

func (s *Server) putWokenMemberBack(ip string, round uint64) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if s.defaultFormRound.Load() != round {
		return
	}
	np := s.rejoinReadNowPlaying(ctx, ip)
	ok, why := pairStandbyDecision(np, false)
	if ok && s.rejoinReadZoneMaster(ctx, ip) != "" {
		ok, why = false, "in a group"
	}
	if ok {
		if v, err := s.readMemberVolume(ctx, ip); err != nil || v.Target == 0 {
			ok, why = false, "its level is still 0 or could not be read"
		}
	}
	if !ok {
		s.logger.Info("default group: leaving a member that was woken for the group as it is",
			"ip", ip, "reason", why, "source", np.Source, "playStatus", np.PlayStatus)
		return
	}
	if err := s.sleepStandby(ctx, ip); err != nil {
		s.logger.Warn("default group: a member woken for the group could not be put back to standby", "ip", ip, "err", err)
		return
	}
	s.logger.Info("default group: member was only woken for the group, back to standby", "ip", ip)
}
