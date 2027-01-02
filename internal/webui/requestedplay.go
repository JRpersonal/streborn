package webui

import "time"

// A play the user asked for from outside the speaker, told apart from a
// preset frame the speaker sends.
//
// NoteUserPlay is stamped by every explicit play, a key on the speaker
// included. The speaker reports a key with a preset frame, and its
// firmware sends the very same frame when it resumes a preset station by
// itself on power-on. So "a user play after t" cannot tell a key pressed
// while the speaker wakes from the speaker waking up. The power-on resume
// needs exactly that distinction (#2550): it stands down for a play the
// user asked for in the meantime, and must not stand down for the
// firmware's own resume.
//
// noteRequestedPlay is stamped only at the entry points of plays that come
// from outside the speaker (the app, the phone page, Home Assistant, an
// alarm, the second row of a double press), before they wait for
// boxCmdMu. STR's own recoveries that recall a key through playSlot do not
// stamp it.

// noteRequestedPlay stamps a play asked for from outside the speaker.
func (s *Server) noteRequestedPlay() {
	now := time.Now() // keeps its monotonic reading
	s.requestedPlayAt.Store(&now)
}

// requestedPlaySince reports whether a play was asked for from outside the
// speaker strictly after t.
func (s *Server) requestedPlaySince(t time.Time) bool {
	at := s.requestedPlayAt.Load()
	return at != nil && at.After(t)
}

// notePlayWaiting stamps a play that is about to wait for boxCmdMu and is only
// checked behind it. It may still be refused, so nothing that brings music back
// may stand down for it: only the wait for a phone after an announcement reads
// it (phoneWatch), which holds that lock.
func (s *Server) notePlayWaiting() {
	now := time.Now()
	s.playWaitingAt.Store(&now)
}

// playWaitingSince reports whether such a play arrived strictly after t.
func (s *Server) playWaitingSince(t time.Time) bool {
	at := s.playWaitingAt.Load()
	return at != nil && at.After(t)
}
