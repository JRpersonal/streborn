package webui

// The sleep timer's fade-out: the music gets quieter over the last stretch
// instead of stopping mid-bar. An owner of a Wave asked for it in 2026-12;
// the stock firmware never did it, its alarm fades in but its sleep timer
// cuts off.
//
// The timer is armed sleepFadeFor(d) early, so the fade starts in time and
// the speaker still switches off at the deadline the countdown shows. Then:
//
//   - The level steps down from where it is to 0, on this speaker and, for a
//     group timer, on every member that is playing.
//   - A person who turns the volume UP during the fade is still listening:
//     the timer is cancelled and their level is left as they set it. Turning
//     it DOWN only speeds the fade up.
//   - Cancelling or re-arming the timer during the fade (the phone, the sleep
//     key) puts the level back at once.
//   - After the switch-off, the level is put back on every speaker that is in
//     standby, so the next power-on does not start at 0. A speaker that did
//     not go off is left where the fade took it rather than turned up again.
//
// The levels the fade steps through are STR's own: while it runs, the level
// state is held (newPlayLevelState.fading), so they never become the level a
// wake puts back, a station's volume offset, or a step a permanent group's
// members follow.
//
// The deep standby rule of sleeptimer.go holds here too: a speaker that is
// already in standby (or cannot be read) is not touched by the fade.

import (
	"context"
	"math"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
)

// sleepFadeMax is the length of the fade on any timer of four minutes or
// more. Long enough to drift off to, short enough that the music is still
// clearly there a minute before the end.
const sleepFadeMax = 2 * time.Minute

// sleepFadeRestoreTries bounds the wait for standby before the level is put
// back, at sleepFadePoll apart.
const sleepFadeRestoreTries = 8

// sleepFadeFor is how long before the deadline the fade starts: two minutes,
// or half of a shorter timer.
func sleepFadeFor(d time.Duration) time.Duration {
	f := d / 2
	if f > sleepFadeMax {
		f = sleepFadeMax
	}
	return f
}

// sleepFadeTarget is one speaker the fade turns down.
type sleepFadeTarget struct {
	host string
	name string
	self bool
	// start is the level the speaker played at, the one put back afterwards.
	start int
	// base is the level the curve runs down from: start, or lower once the
	// person turned it down during the fade.
	base float64
	// last is the level last written (start before the first write).
	last int
}

func (s *Server) sleepGetLevel(ctx context.Context, host string) (int, error) {
	if s.sleepVolumeFn != nil {
		return s.sleepVolumeFn(ctx, host)
	}
	var v boxapi.Volume
	var err error
	if host == s.boxHost {
		v, err = s.ownVolume(ctx)
	} else {
		v, err = boxapi.New(host).GetVolume(ctx)
	}
	if err != nil {
		return 0, err
	}
	if v.Muted {
		return 0, nil
	}
	if v.Target > 0 {
		return v.Target, nil
	}
	return v.Actual, nil
}

func (s *Server) sleepSetLevel(ctx context.Context, host string, level int) error {
	if s.sleepSetVolumeFn != nil {
		return s.sleepSetVolumeFn(ctx, host, level)
	}
	if host == s.boxHost {
		return s.setOwnLevel(ctx, level)
	}
	return boxapi.New(host).SetVolume(ctx, level)
}

func (s *Server) sleepGenIs(gen uint64) bool {
	s.sleep.mu.Lock()
	defer s.sleep.mu.Unlock()
	return s.sleep.gen == gen
}

// fadeThenSleep is the timer callback: fade, switch off, put the level back.
func (s *Server) fadeThenSleep(gen uint64, fade time.Duration) {
	s.sleep.mu.Lock()
	stale := gen != s.sleep.gen
	group := s.sleep.group
	s.sleep.mu.Unlock()
	if stale {
		return
	}
	// Held from the first step until the level is back: the frames of the
	// last steps arrive late, and a 1 recorded after the hold would be the
	// level the next wake puts back.
	s.newPlayLevel.mu.Lock()
	s.newPlayLevel.fading++
	s.newPlayLevel.mu.Unlock()
	defer func() {
		s.newPlayLevel.mu.Lock()
		s.newPlayLevel.fading--
		s.newPlayLevel.mu.Unlock()
	}()
	targets := s.fadeOutForSleep(gen, fade, group)
	fired := s.fireSleep(gen)
	s.restoreAfterSleepFade(targets, fired)
}

// fadeTargets reads who the fade turns down: this speaker and, for a group
// timer, the members, each only while it plays above level 1.
func (s *Server) fadeTargets(group bool) []*sleepFadeTarget {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	var out []*sleepFadeTarget
	add := func(host, name string, self bool) {
		if src := s.sleepReadSource(ctx, host); src == "STANDBY" || src == "" {
			return
		}
		lvl, err := s.sleepGetLevel(ctx, host)
		if err != nil || lvl <= 1 {
			return
		}
		out = append(out, &sleepFadeTarget{host: host, name: name, self: self, start: lvl, base: float64(lvl), last: lvl})
	}
	add(s.boxHost, "this speaker", true)
	if len(out) == 0 {
		// This speaker is off, unreadable or nearly silent: fireSleep decides
		// what happens to it, and a group fade without it would be a fade of
		// speakers nobody is listening to here.
		return nil
	}
	if !group {
		return out
	}
	gctx, gcancel := context.WithTimeout(context.Background(), 3*time.Second)
	members, grouped, _ := s.groupView(gctx)
	gcancel()
	if !grouped {
		return out
	}
	for _, m := range members {
		if m.IsSelf || m.IP == "" {
			continue
		}
		add(m.IP, m.Name, false)
	}
	return out
}

// fadeOutForSleep turns the targets down to 0 over fade. It returns the
// targets it wrote to, for the restore; nil when it did nothing.
func (s *Server) fadeOutForSleep(gen uint64, fade time.Duration, group bool) []*sleepFadeTarget {
	if fade <= 0 {
		return nil
	}
	targets := s.fadeTargets(group)
	if len(targets) == 0 {
		return nil
	}
	s.logger.Info("sleep timer: fading out", "seconds", int(fade.Seconds()),
		"level", targets[0].start, "speakers", len(targets))

	tick := fade / 60
	if tick < time.Millisecond {
		tick = time.Millisecond
	}
	began := time.Now()
	for {
		if !s.sleepGenIs(gen) {
			s.logger.Info("sleep timer: the fade-out stopped, the timer was cancelled or changed")
			return targets
		}
		frac := 1 - float64(time.Since(began))/float64(fade)
		if frac < 0 {
			frac = 0
		}
		for _, t := range targets {
			want := int(math.Round(t.base * frac))
			if want >= t.last {
				continue
			}
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			if t.self {
				if src := s.sleepReadSource(ctx, t.host); src == "STANDBY" {
					cancel()
					s.logger.Info("sleep timer: the speaker was switched off during the fade-out")
					return targets
				}
				if cur, err := s.sleepGetLevel(ctx, t.host); err == nil {
					switch {
					case cur > t.last:
						cancel()
						s.logger.Info("sleep timer: the volume was turned up during the fade-out, staying on",
							"level", cur)
						s.cancelSleep("the volume was turned up during the fade-out")
						return targets
					case cur < t.last:
						// Turned down: carry on from there.
						if frac > 0 {
							t.base = float64(cur) / frac
						}
						t.last = cur
						if want >= cur {
							cancel()
							continue
						}
					}
				}
			}
			if err := s.sleepSetLevel(ctx, t.host, want); err != nil {
				s.logger.Warn("sleep timer: a fade-out step failed", "speaker", t.name, "err", err)
			} else {
				t.last = want
			}
			cancel()
		}
		if frac == 0 {
			return targets
		}
		time.Sleep(tick)
	}
}

// restoreAfterSleepFade puts the level back on every speaker the fade turned
// down. fired=false means the timer was cancelled during the fade and the
// speakers still play: the level comes back at once. Otherwise each speaker
// gets it back once it reports standby. A level somebody changed since the
// fade's last step is theirs and stays.
func (s *Server) restoreAfterSleepFade(targets []*sleepFadeTarget, fired bool) {
	pending := make([]*sleepFadeTarget, 0, len(targets))
	for _, t := range targets {
		if t.last != t.start {
			pending = append(pending, t)
		}
	}
	poll := s.sleepFadePoll
	if poll <= 0 {
		poll = time.Second
	}
	for try := 0; len(pending) > 0 && try < sleepFadeRestoreTries; try++ {
		if fired {
			time.Sleep(poll)
		}
		left := pending[:0]
		for _, t := range pending {
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			if fired && s.sleepReadSource(ctx, t.host) != "STANDBY" {
				cancel()
				left = append(left, t)
				continue
			}
			cur, err := s.sleepGetLevel(ctx, t.host)
			switch {
			case err != nil:
				s.logger.Warn("sleep timer: could not read the level to put it back", "speaker", t.name, "err", err)
			case cur != t.last:
				s.logger.Info("sleep timer: the level was changed since the fade-out, leaving it",
					"speaker", t.name, "level", cur)
			default:
				if err := s.sleepSetLevel(ctx, t.host, t.start); err != nil {
					s.logger.Warn("sleep timer: could not put the level back", "speaker", t.name, "err", err)
				} else {
					// Put back into a sleeping speaker, which sends no frame
					// for it (and the fade's hold would keep one out): it is
					// the level the next wake of STR's own brings back.
					if t.self {
						s.noteLevelWritten(t.start)
					}
					s.logger.Info("sleep timer: level put back after the fade-out", "speaker", t.name, "level", t.start)
				}
			}
			cancel()
		}
		pending = left
		if !fired {
			break
		}
	}
	for _, t := range pending {
		s.logger.Info("sleep timer: the speaker did not go to standby, leaving the faded level",
			"speaker", t.name, "level", t.last)
	}
}
