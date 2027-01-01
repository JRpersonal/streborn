// Stop and Pause on a station that is still loading.
//
// A native station is stopped with the remote's own key (transportsource.go).
// While the station is still buffering, the firmware accepts that key and does
// nothing with it: measured on a SoundTouch 10 and a Portable (2027-01-01), a
// Stop 0.8 s after a preset key was answered "stopped", and the station came up
// a second later and played on. A quiet wake saw the same before (#1495,
// quietWakeRestopGap). A stop that comes even earlier finds the speaker still
// on what it was on before, asleep included, and there is no station to stop.
//
// So after a stop the speaker is watched for a few seconds, and the key goes
// out again once the station really plays. Anything newer ends the watch: a
// play from the app or a key, another stop, another source, a power-off, or a
// group this speaker follows. Only STOP and PAUSE are ever sent, never the
// PLAY_PAUSE toggle, and only while a station is seen playing or loading.
//
// What a loading speaker reports, measured on both (eight key presses, a look
// every 0.12 s): the old station playing for up to 0.7 s, then the new one
// buffering, then playing after 2.4 to 5.2 s, and never a stopped state in
// between. So a stopped or paused station means the key took, and the same
// station playing after that was started again by somebody.

package webui

import (
	"context"
	"strings"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
)

// stopFollowTiming is the watch's clock; the tests run a faster one.
type stopFollowTiming struct {
	// step is the gap between two looks, window the whole watch.
	step, window time.Duration
	// playGap is the least time between two repeated keys on a station that
	// plays, bufferGap the time a station that only buffers is left alone
	// after any key: it ignored the last one in that state.
	playGap, bufferGap time.Duration
	// recent is how long before the stop a play may have been asked for and
	// the speaker still be on its way to it, and how long after the stop a
	// speaker that has not reached a station yet is waited for.
	recent time.Duration
}

var productionStopFollowTiming = stopFollowTiming{
	step:      700 * time.Millisecond,
	window:    20 * time.Second,
	playGap:   1500 * time.Millisecond,
	bufferGap: 4 * time.Second,
	recent:    5 * time.Second,
}

const (
	// stopFollowQuietLooks is how many silent looks in a row end the watch.
	stopFollowQuietLooks = 3
	// stopFollowMaxKeys bounds the keys the watch sends, stopFollowBufferKeys
	// those of them spent on a station that only buffers.
	stopFollowMaxKeys    = 4
	stopFollowBufferKeys = 2
	// stopFollowLastLooks is how often the speaker is looked at after the
	// last key.
	stopFollowLastLooks = 2
)

func (s *Server) stopFollowTimes() stopFollowTiming {
	if s.stopFollowTiming != nil {
		return *s.stopFollowTiming
	}
	return productionStopFollowTiming
}

// stopFollow is one watch.
type stopFollow struct {
	key   string
	asked time.Time
	times stopFollowTiming
	// switching: a play was asked for right before the stop, so one change of
	// station still belongs to it. Used up by that change.
	switching bool
	// onTheWay: no station was seen yet. awake: the speaker was.
	onTheWay, awake bool
	station         string // the location it plays, "" while unknown
	stopped         bool   // station was seen stopped or paused
	quiet           int    // silent looks in a row
}

// followStop watches, in the background, that the stop or pause asked for at
// asked silences the station. now is what the speaker reported before key (STOP
// or PAUSE) or the UPnP action went out. Other sources of the speaker's own are
// left alone: a phone on Bluetooth may start again at any time.
func (s *Server) followStop(key string, now nowPlayingSnapshot, asked time.Time) {
	if w := s.newStopFollow(key, now, asked); w != nil {
		go s.runStopFollow(w)
	}
}

// newStopFollow is the watch for a stop, nil when there is nothing to watch.
func (s *Server) newStopFollow(key string, now nowPlayingSnapshot, asked time.Time) *stopFollow {
	if s.boxHost == "" {
		return nil
	}
	w := &stopFollow{key: key, asked: asked, times: s.stopFollowTimes()}
	if played := s.LastUserPlayStart(); !played.IsZero() {
		w.switching = asked.Sub(played) < w.times.recent
	}
	switch now.Source {
	case "LOCAL_INTERNET_RADIO":
		w.awake, w.station = true, now.Location
	case "STANDBY", "INVALID_SOURCE", "UPNP":
		if !w.switching {
			return nil
		}
		w.onTheWay, w.awake = true, now.Source != "STANDBY"
	case "":
		// Unreadable just now. Watched in any case: this stop may have ended
		// the watch of an earlier one.
		w.onTheWay = true
	default:
		return nil
	}
	return w
}

// stopFollowVerdict is what one look means.
type stopFollowVerdict int

const (
	stopFollowWait  stopFollowVerdict = iota // look again
	stopFollowDone                           // silent, or not ours any more
	stopFollowPlays                          // the stopped station plays or loads
)

// judge takes one look.
func (w *stopFollow) judge(np *boxapi.NowPlaying) stopFollowVerdict {
	if np.Source != "LOCAL_INTERNET_RADIO" {
		return w.judgeElsewhere(np)
	}
	w.onTheWay, w.awake = false, true
	if loc := np.Location(); loc != "" && loc != w.station {
		if w.station != "" {
			if !w.switching {
				return stopFollowDone // another station since
			}
			w.switching = false
		}
		w.station, w.stopped = loc, false
	}
	switch {
	case np.IsPlaying():
		if w.stopped {
			return stopFollowDone // the key took, and somebody started it again
		}
		w.quiet = 0
		return stopFollowPlays
	case np.Status() != "":
		w.stopped = true
		return w.silent()
	}
	return stopFollowWait // between two states, says nothing yet
}

// judgeElsewhere is judge for a speaker that is not on a station.
func (w *stopFollow) judgeElsewhere(np *boxapi.NowPlaying) stopFollowVerdict {
	if np.IsStandby() && w.awake {
		return stopFollowDone // switched off
	}
	w.awake = w.awake || !np.IsStandby()
	if !w.onTheWay {
		if np.Source == "INVALID_SOURCE" {
			return w.silent()
		}
		return stopFollowDone
	}
	onTheWay := np.IsStandby() || np.Source == "INVALID_SOURCE" || np.Source == "UPNP"
	if onTheWay && time.Since(w.asked) < w.times.recent {
		return stopFollowWait
	}
	return stopFollowDone
}

func (w *stopFollow) silent() stopFollowVerdict {
	if w.quiet++; w.quiet >= stopFollowQuietLooks {
		return stopFollowDone
	}
	return stopFollowWait
}

func (s *Server) runStopFollow(w *stopFollow) {
	var (
		sent, lastLooks int
		status          string // of the last look, "" unless it played
		lastKey         = time.Now()
	)
	for deadline := time.Now().Add(w.times.window); time.Now().Before(deadline) && lastLooks < stopFollowLastLooks; {
		time.Sleep(w.times.step)
		if sent >= stopFollowMaxKeys {
			lastLooks++
		}
		np, verdict := s.stopFollowLook(w)
		if verdict == stopFollowDone {
			return
		}
		status = ""
		if verdict == stopFollowWait {
			continue
		}
		status = np.Status()
		if !w.keyDue(np.IsBuffering(), sent, time.Since(lastKey)) {
			continue
		}
		if follower, why := s.stopFollowFollower(); follower {
			s.logger.Info("transport: the station still plays after the key, left to the group", "key", w.key, "why", why)
			return
		}
		// The group check may have taken seconds: the key answers what the
		// speaker does now.
		if np, verdict = s.stopFollowLook(w); verdict == stopFollowDone {
			return
		}
		if verdict == stopFollowPlays && s.resendStopKey(w.key, w.asked, np) {
			sent++
			lastKey = time.Now()
		}
	}
	if status != "" {
		s.logger.Warn("transport: the station still plays, the speaker did not act on the key",
			"key", w.key, "sentAgain", sent, "playStatus", status)
	}
}

// stopFollowLook is one look at the speaker and what it means.
func (s *Server) stopFollowLook(w *stopFollow) (*boxapi.NowPlaying, stopFollowVerdict) {
	if s.newerThanStop(w.asked) {
		return nil, stopFollowDone
	}
	np, err := s.readBoxNowWithin(3 * time.Second)
	if err != nil || np == nil {
		return nil, stopFollowWait
	}
	return np, w.judge(np)
}

// keyDue reports whether a station that plays or buffers gets a key now, after
// sent repeats and since after the last key.
func (w *stopFollow) keyDue(buffering bool, sent int, since time.Duration) bool {
	switch {
	case sent >= stopFollowMaxKeys:
		return false
	case buffering:
		return sent < stopFollowBufferKeys && since >= w.times.bufferGap
	}
	return sent == 0 || since >= w.times.playGap
}

// newerPlayThanStop reports whether the user started something after the stop at
// asked. A preset key that came in before the stop and is handled after it does
// not count (cmd/agent pressOvertaken).
func (s *Server) newerPlayThanStop(asked time.Time) bool {
	if s.requestedPlaySince(asked) || s.LastUserPlayStart().After(asked) {
		return true
	}
	// PLAY on the remote or over the speaker's own API reaches STR only through
	// the key trace. Preset keys are left out: their trace lines trail a press
	// by seconds on a busy speaker, and their frames are counted above.
	if s.keySinceFn == nil {
		return false
	}
	key, _ := s.keySinceFn(asked)
	return strings.HasPrefix(key, "PLAY")
}

// newerThanStop reports whether the user did anything after the stop at asked
// that it must not touch.
func (s *Server) newerThanStop(asked time.Time) bool {
	return s.newerPlayThanStop(asked) || s.explicitStopAfter(asked) || s.switchedOffSince(asked)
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
		if s.newerPlayThanStop(asked) && !s.explicitStopAfter(asked) && !s.switchedOffSince(asked) {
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
