package webui

// The alarm's fade-in (Ideas discussion #1994, also asked for in a mail from a
// SoundTouch 20 owner): the music starts quiet and rises slowly to the alarm's
// volume instead of starting at full level. It is the reverse of the sleep
// timer's fade-out (sleepfade.go) and follows the same rules:
//
//   - An alarm fades in only when it has the option AND a volume
//     (alarm.Alarm.FadesIn). An alarm without a volume leaves the speaker at
//     its own level, as before, and an alarm saved before the option existed
//     rings at its volume at once, exactly as it always did.
//   - The speaker wakes at a low level (alarmFadeInStart: a fifth of the
//     volume, 1 to 5, never 0, so it does not look muted) and the level rises
//     in even steps to the alarm's volume over alarmFadeInFor.
//   - A person who changes the level during the fade (a key, the app, the
//     phone) has the last word: the fade stops at once and leaves their level
//     alone, up or down alike.
//   - A snooze, a stop in the app or on the phone, standby (the power key, the
//     alarm's own switch-off), another play, or a newer alarm ends the fade:
//     each of them ends or moves on the ring (alarmsnooze.go), and the fade
//     checks the ring before every step. The re-fire after a snooze fades in
//     again from the low level, the same as the first ring.
//   - Groups: an alarm wakes only its own speaker (alarmsnooze.go), so the
//     fade turns only this speaker up. The steps are STR's own: while the fade
//     runs, the level state is held (newPlayLevelState.fading, the hold the
//     sleep fade uses), so they never become a step the members of a permanent
//     group follow, a station's volume offset, or the level a later wake puts
//     back. Once the fade is over, the level it ended at is the speaker's
//     level, as the alarm's volume always was.
//
// Spare the hardware: no standing timer and no polling loop. The fade is one
// short-lived goroutine per ring that ends with the fade, and it makes one
// step every alarmFadeInTick: a now_playing read, a volume read and at most
// one volume write, twenty times in a minute.

import (
	"context"
	"math"
	"sync"
	"time"

	"github.com/JRpersonal/streborn/internal/alarm"
)

const (
	// alarmFadeInFor is how long the alarm takes to reach its volume. A
	// minute is what Bose's own Wave alarm takes, long enough to wake up
	// gently and short enough that a heavy sleeper is not left with a quiet
	// alarm: the volume is reached well within the first snooze-length of
	// the ring.
	alarmFadeInFor = 60 * time.Second
	// alarmFadeInTick is how far apart the steps are: at most one volume
	// write every three seconds.
	alarmFadeInTick = 3 * time.Second
	// alarmFadeInMaxStart is the highest level the fade starts at.
	alarmFadeInMaxStart = 5
	// alarmFadeInMinRise: an alarm volume less than this above the start
	// level is not worth a fade, it rings at its volume at once.
	alarmFadeInMinRise = 3
	// alarmFadeEchoWindow and alarmFadeEchoFixes: some speakers put their own
	// remembered level back once the new station really starts, after STR set
	// a level (#2181, a SoundTouch 20 on sm2). For a short while after the
	// fade started, the level jumping to exactly that remembered level is the
	// speaker, not a person, and the fade carries on over it, at most twice.
	alarmFadeEchoWindow = 15 * time.Second
	alarmFadeEchoFixes  = 2
)

// alarmFadeInStart is the level an alarm with volume target starts at.
func alarmFadeInStart(target int) int {
	start := target / 5
	if start < 1 {
		start = 1
	}
	if start > alarmFadeInMaxStart {
		start = alarmFadeInMaxStart
	}
	return start
}

// alarmFadePlan is how one (re)fire of an alarm reaches its volume. The zero
// value is "no fade": the alarm wakes at its volume.
type alarmFadePlan struct {
	from, to int
	// echo is the level the speaker remembered before the wake, the one it
	// may put back on its own once the station starts (alarmFadeEchoWindow).
	echo int
	// release ends the hold on the level state; safe to call more than once.
	release func()
}

func (p *alarmFadePlan) on() bool { return p != nil && p.to > 0 }

// wakeLevel is the level the speaker wakes at: the fade's low start, or the
// alarm's volume when it does not fade.
func (p *alarmFadePlan) wakeLevel(vol int) int {
	if p.on() {
		return p.from
	}
	return vol
}

func (p *alarmFadePlan) done() {
	if p != nil && p.release != nil {
		p.release()
	}
}

// alarmFadePlanFor plans the fade of one (re)fire of a. A plan that fades
// holds the level state from here, before the wake, so the low start level
// the wake writes is not taken for the speaker's own level; the fade releases
// it when it ends (startAlarmFadeIn), and a fire that never starts the fade
// releases it with done.
func (s *Server) alarmFadePlanFor(a alarm.Alarm) *alarmFadePlan {
	if !a.FadesIn() {
		return &alarmFadePlan{}
	}
	// An alarm volume above the volume ceiling rises to the ceiling.
	to := s.capVolume(a.Volume)
	from := alarmFadeInStart(to)
	if to-from < alarmFadeInMinRise {
		return &alarmFadePlan{}
	}
	p := &alarmFadePlan{from: from, to: to, echo: s.rememberedAwakeLevel()}
	s.newPlayLevel.mu.Lock()
	s.newPlayLevel.fading++
	s.newPlayLevel.mu.Unlock()
	var once sync.Once
	p.release = func() {
		once.Do(func() {
			s.newPlayLevel.mu.Lock()
			s.newPlayLevel.fading--
			s.newPlayLevel.mu.Unlock()
		})
	}
	return p
}

// stopAlarmFadeIn ends a fade-in that is still running, at its next step.
func (s *Server) stopAlarmFadeIn() { s.alarmFadeGen.Add(1) }

// startAlarmFadeIn runs the fade of the (re)fire ring in the background, once
// its recall returned. A plan without a fade does nothing.
func (s *Server) startAlarmFadeIn(a alarm.Alarm, ring uint64, p *alarmFadePlan) {
	if !p.on() {
		return
	}
	gen := s.alarmFadeGen.Add(1)
	s.alarmBackground.Add(1)
	go func() {
		defer s.alarmBackground.Done()
		defer p.done()
		s.fadeInAlarm(a, ring, gen, p)
	}()
}

// alarmFadeStopReason says why the fade of ring (fade generation gen) must
// stop, "" while the alarm still rings as the fade found it.
func (s *Server) alarmFadeStopReason(ring, gen uint64) string {
	if s.alarmFadeGen.Load() != gen {
		return "the alarm woke the speaker again"
	}
	if moved, how := s.ringMovedOn(ring); moved {
		return how
	}
	curGen, curURL, explicit, standby := s.stopStamps()
	s.ring.mu.Lock()
	f := ringFacts{
		since: s.ring.since, ringGen: s.ring.gen, curGen: curGen,
		ringURL: s.ring.url, curURL: curURL,
		explicitStop: explicit, standbyStop: standby, standbySince: s.ring.standbyAfter,
		now: time.Now(),
	}
	s.ring.mu.Unlock()
	return ringEndReason(f)
}

// fadeInAlarm raises this speaker from p.from to p.to, one step per tick.
func (s *Server) fadeInAlarm(a alarm.Alarm, ring, gen uint64, p *alarmFadePlan) {
	times := s.alarmTimes()
	dur, tick := times.fadeIn, times.fadeInTick
	if tick <= 0 {
		tick = alarmFadeInTick
	}
	steps := int(dur / tick)
	if steps < 1 {
		steps = 1
	}
	s.logger.Info("alarm: fading in", "id", a.ID, "from", p.from, "to", p.to,
		"seconds", int(dur.Seconds()), "steps", steps)
	began := time.Now()
	last, fixes := p.from, 0
	for i := 1; i <= steps; i++ {
		time.Sleep(tick)
		if why := s.alarmFadeStopReason(ring, gen); why != "" {
			s.logger.Info("alarm: the fade-in stopped", "id", a.ID, "why", why, "level", last)
			return
		}
		want := p.from + int(math.Round(float64(p.to-p.from)*float64(i)/float64(steps)))
		ctx, cancel := context.WithTimeout(context.Background(), alarmLiveTimeout)
		src, playing := s.alarmLiveState(ctx)
		if src == "STANDBY" {
			cancel()
			s.logger.Info("alarm: the speaker was switched off during the fade-in", "id", a.ID, "level", last)
			return
		}
		if !playing && i < steps {
			// Not playing (yet): a station still connecting, or paused on
			// the speaker. Raising a silent speaker makes nobody's morning
			// gentler, so this step waits; the next one that plays catches
			// up with the curve, and the last step writes the volume anyway,
			// so a slow start never leaves the alarm quiet.
			cancel()
			continue
		}
		if cur, err := s.sleepGetLevel(ctx, s.boxHost); err == nil && cur != last {
			if p.echo > 0 && cur == p.echo && cur > last && time.Since(began) < alarmFadeEchoWindow && fixes < alarmFadeEchoFixes {
				fixes++
				s.logger.Info("alarm: the speaker put its own level back over the fade-in, fading on",
					"id", a.ID, "speakerLevel", cur, "level", want)
				last = cur // forces the write below
			} else {
				cancel()
				s.logger.Info("alarm: the volume was changed during the fade-in, leaving it", "id", a.ID, "level", cur)
				s.noteAwakeLevel(cur)
				return
			}
		}
		if want != last {
			if err := s.sleepSetLevel(ctx, s.boxHost, want); err != nil {
				s.logger.Warn("alarm: a fade-in step failed", "id", a.ID, "level", want, "err", err)
			} else {
				last = want
			}
		}
		cancel()
	}
	// The level the fade ended at is the speaker's level from here on, as the
	// alarm's volume always was. Recorded by hand because the hold kept the
	// frames of the steps out.
	s.noteAwakeLevel(last)
	s.logger.Info("alarm: faded in", "id", a.ID, "level", last)
}
