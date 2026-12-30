package webui

import (
	"context"
	"time"
)

// cliphold.go: while an announcement or the built-in game has the speaker,
// STR's own recoveries stand down. Taking the speaker ends the stream that
// played, which is no dropout, and whoever took it puts the stream back.

// clipHoldSlack is added to the bound of the engine's side of a hold: the
// release ends it, the bound is only for a release that never comes.
const clipHoldSlack = 10 * time.Second

// holdSpeakerForClip starts a hold and returns its release. Call the release
// deferred, so an error, a cancelled context or a panic ends the hold too.
func (s *Server) holdSpeakerForClip(ctx context.Context) (release func()) {
	bound := 3 * time.Minute
	if at, ok := ctx.Deadline(); ok {
		bound = time.Until(at) + clipHoldSlack
	}
	s.clipHolds.Add(1)
	engine := func() {}
	if s.spotifyHoldSpeaker != nil {
		engine = s.spotifyHoldSpeaker(bound)
	}
	return func() {
		engine()
		now := time.Now()
		s.clipEndedAt.Store(&now) // before the count, so ClipHeldSince has no gap
		s.clipHolds.Add(-1)
	}
}

// clipHoldsSpeaker reports whether an announcement or a game round has the
// speaker right now.
func (s *Server) clipHoldsSpeaker() bool { return s.clipHolds.Load() > 0 }

// ClipHeldSince reports whether an announcement or a game round had the speaker
// at any moment after t. For the first press rescue in cmd/agent.
func (s *Server) ClipHeldSince(t time.Time) bool {
	if s.clipHoldsSpeaker() {
		return true
	}
	at := s.clipEndedAt.Load()
	return at != nil && at.After(t)
}

// clipHoldWaitMax bounds how long a recovery that was already under way when
// the clip came waits for it. Longer than any announcement.
const clipHoldWaitMax = 3 * time.Minute

// waitClipHold waits for a clip to end before a recovery looks at the speaker.
// false: it still has the speaker (a game round), leave it.
func (s *Server) waitClipHold() bool {
	for deadline := time.Now().Add(clipHoldWaitMax); s.clipHoldsSpeaker(); {
		if !time.Now().Before(deadline) {
			return false
		}
		time.Sleep(250 * time.Millisecond)
	}
	return true
}
