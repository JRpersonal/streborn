// Stop and Pause on a station that is still loading.
//
// A native station is stopped with the remote's own key (transportsource.go).
// While the station is still buffering, the firmware accepts that key and does
// nothing with it: measured on a SoundTouch 10 and a Portable (2027-01-01), a
// Stop 0.8 s after a preset key was answered "stopped", and the station came up
// a second later and played on. A quiet wake saw the same before (#1495,
// quietWakeRestopGap).
//
// So after the key the speaker is watched for a few seconds, and the key goes
// out again once the station really plays. Anything newer ends the watch: a
// play from the app or a key, another stop, another source, a power-off, or a
// group this speaker follows. Only STOP and PAUSE are ever sent, never the
// PLAY_PAUSE toggle, so a key too many cannot start anything.

package webui

import (
	"context"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
)

// stopFollowTiming is the watch's clock; the tests run a faster one.
type stopFollowTiming struct {
	// step is the gap between two looks, window the whole watch.
	step, window time.Duration
	// bufferGap is how long a station that only buffers is left alone before
	// the key is tried on it again: it ignored the last one in that state.
	bufferGap time.Duration
}

var productionStopFollowTiming = stopFollowTiming{
	step:      700 * time.Millisecond,
	window:    20 * time.Second,
	bufferGap: 4 * time.Second,
}

const (
	// stopFollowQuietLooks is how many silent looks in a row end the watch.
	stopFollowQuietLooks = 3
	// stopFollowMaxKeys bounds the keys sent on top of the first one.
	stopFollowMaxKeys = 4
	// stopFollowLateSwitch is how recent a play before the stop must be for
	// the speaker to still be on its way to that station. One change of
	// station is then the play that was stopped, not a newer one.
	stopFollowLateSwitch = 5 * time.Second
)

func (s *Server) stopFollowTimes() stopFollowTiming {
	if s.stopFollowTiming != nil {
		return *s.stopFollowTiming
	}
	return productionStopFollowTiming
}

// followStop watches, in the background, that key (STOP or PAUSE), just sent
// for a source of the speaker's own, took effect. asked is when the request
// came in. Only for a station: on Bluetooth, AirPlay or an input the other end
// may start again at any time, and that is the listener's doing.
func (s *Server) followStop(key, src string, asked time.Time) {
	if src != "LOCAL_INTERNET_RADIO" {
		return
	}
	go s.runStopFollow(key, asked)
}

func (s *Server) runStopFollow(key string, asked time.Time) {
	times := s.stopFollowTimes()
	lateSwitch := false
	if played := s.LastUserPlayStart(); !played.IsZero() {
		lateSwitch = asked.Sub(played) < stopFollowLateSwitch
	}
	var (
		station     string
		quiet, sent int
		last        *boxapi.NowPlaying
		lastKey     = time.Now()
	)
	for deadline := time.Now().Add(times.window); time.Now().Before(deadline); {
		time.Sleep(times.step)
		if s.newerThanStop(asked) {
			return
		}
		np, err := s.readBoxNowWithin(3 * time.Second)
		if err != nil || np == nil {
			continue
		}
		last = np
		switch {
		case np.Source == "LOCAL_INTERNET_RADIO" && np.IsPlaying():
			quiet = 0
		case np.Source == "INVALID_SOURCE",
			np.Source == "LOCAL_INTERNET_RADIO" && np.Status() != "":
			if quiet++; quiet >= stopFollowQuietLooks {
				return
			}
			continue
		case np.Source == "LOCAL_INTERNET_RADIO":
			continue // between two states, says nothing yet
		default:
			return // standby, or a source somebody chose
		}
		if loc := np.Location(); loc != "" && loc != station {
			if station != "" {
				if !lateSwitch {
					s.logger.Info("transport: another station plays since the key, leaving it alone", "key", key)
					return
				}
				lateSwitch = false
			}
			station = loc
		}
		if sent >= stopFollowMaxKeys || np.IsBuffering() && time.Since(lastKey) < times.bufferGap {
			continue
		}
		if follower, why := s.stopFollowFollower(); follower {
			s.logger.Info("transport: the station still plays after the key, left to the group", "key", key, "why", why)
			return
		}
		if s.resendStopKey(key, asked, np) {
			sent++
			lastKey = time.Now()
		}
	}
	if last != nil && last.Source == "LOCAL_INTERNET_RADIO" && last.IsPlaying() {
		s.logger.Warn("transport: the station still plays, the speaker did not act on the key",
			"key", key, "sentAgain", sent, "playStatus", last.Status())
	}
}

// newerThanStop reports whether the user did something after the stop at asked
// that it must not touch. A preset key that came in before the stop and is
// handled after it does not count as a play (cmd/agent pressOvertaken).
func (s *Server) newerThanStop(asked time.Time) bool {
	return s.requestedPlaySince(asked) || s.LastUserPlayStart().After(asked) ||
		s.explicitStopAfter(asked) || s.switchedOffSince(asked)
}

// resendStopKey presses key once more, unless something newer came in. It
// reports whether the key was tried.
//
// Under boxCmdMu: a play stamps itself before it waits for that lock, so a key
// sent here is either out before the play reaches the speaker or not sent at
// all. A play that holds the lock right now is waited for until the next look.
func (s *Server) resendStopKey(key string, asked time.Time, np *boxapi.NowPlaying) bool {
	if !s.boxCmdMu.TryLock() {
		return false
	}
	defer s.boxCmdMu.Unlock()
	// The stream ends only now, so the auto re-push has to see a fresh stop.
	// Stamped before the last check: a play that comes in between clears it
	// itself, and one the check finds gets it cleared here.
	s.NoteUserStop()
	if s.newerThanStop(asked) {
		if !s.explicitStopAfter(asked) {
			s.ClearUserStop()
		}
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	if err := s.ownBoxKey(ctx, key); err != nil {
		s.logger.Warn("transport: the station went on after the key, and sending it again failed", "key", key, "err", err)
		return true
	}
	s.logger.Info("transport: the station went on after the key, sent it again",
		"key", key, "playStatus", np.Status(), "sinceRequestMs", time.Since(asked).Milliseconds())
	return true
}

// stopFollowFollower reports whether this speaker plays for another one. What
// its group plays may be newer than the stop, and the key could end it in
// every room.
func (s *Server) stopFollowFollower() (bool, string) {
	if s.stopFollowFollowerFn != nil {
		return s.stopFollowFollowerFn()
	}
	return s.zonePushWouldFightGroup()
}
