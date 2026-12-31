package webui

import (
	"context"
	"errors"
	"strings"
	"time"
)

// A Spotify key pressed while the speaker holds no Spotify login it can use.
//
// The gate before the wake (recallgate.go) refuses this case with the "pick
// this speaker in Spotify once" answer whenever the agent already knows it. It
// cannot know it on the first press after Spotify stopped accepting the saved
// login: the credential is still on disk and untested, the gate lets the recall
// through, and only the engine's re-login in the background finds out. Until
// now the recall then carried on as if the play had merely been slow. The
// verify re-pointed the speaker at a stream that would never carry audio three
// times, the speaker buffered into nothing and settled on "no source" with its
// amber light, and the app showed "stream starting" and then "ready" with no
// word of why (field, ST10 stereo pair, 2026-10-04: several presses in a row).
//
// The background play now ends the recall instead. The speaker is stopped so it
// does not sit buffering, and no retry is fired at an engine that has nothing to
// log in with. The next press meets the gate, which by then knows the login was
// refused (credreject.go sets it aside) and answers with the instruction.
//
// A speaker that HAS a usable login but got no session in time is a different
// case (#2300): the network or Spotify was not reachable yet, typically right
// after a boot, and the engine logged in a few seconds later. The recall gets
// one more go for that (playback.go), and if that fails as well it ends the
// same way, but says so: "press the key again in a moment", not "pick this
// speaker in the Spotify app", which would send the user after a login that
// is fine.

// errNoSpotifySessionText is the message of spotify.ErrNoSpotifySession. webui
// does not import the spotify package, so the error is recognised by its text,
// the same way "audio key denied" is; spotifynosession_test.go pins it.
const errNoSpotifySessionText = "no live device session"

// errSpotifyNotReachableText is the message of spotify.ErrSpotifyNotReachable,
// recognised the same way and pinned by the same test.
const errSpotifyNotReachableText = "not reachable yet"

// isNoSpotifySession reports whether a Spotify play failed because the speaker
// has no usable Spotify login.
func isNoSpotifySession(err error) bool {
	return err != nil && strings.Contains(err.Error(), errNoSpotifySessionText)
}

// keyAccountNoLoginName is the display name the spotify package's
// KeyAccountNoLoginError carries ("" when unknown), and whether err is one: a
// key holding its account's own list whose account has no login on the
// speaker. Recognised by its method, like the audio key denial.
func keyAccountNoLoginName(err error) (string, bool) {
	var e interface{ KeyAccountNoLogin() string }
	if errors.As(err, &e) {
		return e.KeyAccountNoLogin(), true
	}
	return "", false
}

// isKeyAccountNoLogin reports whether a Spotify play was refused because the
// key holds its account's own list and the speaker has no login of that
// account.
func isKeyAccountNoLogin(err error) bool {
	_, ok := keyAccountNoLoginName(err)
	return ok
}

// keyLoginMissingName is the display name the spotify package's
// KeyLoginMissingError carries ("" when unknown), and whether err is one: a
// key whose account has no usable login on the speaker, whose list the
// account that played instead could not open (spotify keyloginmissing.go).
func keyLoginMissingName(err error) (string, bool) {
	var e interface{ KeyLoginMissing() string }
	if errors.As(err, &e) {
		return e.KeyLoginMissing(), true
	}
	return "", false
}

// isKeyLoginMissing reports whether a Spotify play ended for that reason.
func isKeyLoginMissing(err error) bool {
	_, ok := keyLoginMissingName(err)
	return ok
}

// keyAccountFreeName is the display name the spotify package's
// KeyAccountFreeError carries ("" when unknown), and whether err is one: a
// refused play of a key whose own account is on Spotify Free, while the Premium
// account signed in is the one Spotify refuses (spotify keyaccountfree.go).
func keyAccountFreeName(err error) (string, bool) {
	var e interface{ KeyAccountFree() string }
	if errors.As(err, &e) {
		return e.KeyAccountFree(), true
	}
	return "", false
}

// isSpotifyNotReachable reports whether a Spotify play failed because no
// session came up in time although the speaker has a login.
func isSpotifyNotReachable(err error) bool {
	return err != nil && strings.Contains(err.Error(), errSpotifyNotReachableText)
}

// isSpotifyStartSuperseded reports a start the engine side ended because
// something newer was asked for (spotify startwanted.go). Recognised by its
// method, like the audio key denial.
func isSpotifyStartSuperseded(err error) bool {
	var e interface{ StartSuperseded() bool }
	return errors.As(err, &e) && e.StartSuperseded()
}

// noteSlotPress stamps a preset recall arriving at playSlot.
func (s *Server) noteSlotPress() {
	now := time.Now() // keeps its monotonic reading: a clock step cannot reorder presses
	s.slotPressAt.Store(&now)
}

// SlotPressSince reports whether a preset recall arrived at playSlot after t.
// The hardware key path asks it before stopping a speaker over a failed
// Spotify recall, so an app or Home Assistant press that is still on its way
// is not stopped under it.
func (s *Server) SlotPressSince(t time.Time) bool {
	at := s.slotPressAt.Load()
	return at != nil && at.After(t)
}

// sessionlessStandDownReason is recallStandDownReason for a recall about to
// give up without a session, and why it must leave the speaker alone (empty:
// it may stop it). On top of the newer play, the power-off and the user stop,
// a press that has merely ARRIVED counts: the generation moves only once that
// press pushed its stream, and in #2300 the give-up landed 100 ms after the
// second press arrived and stopped the speaker under it. Both stamps are
// taken before the recall's own start (playSlot stamps its press and
// NoteUserPlay before recallStart; a hardware press calls NoteUserPlay as it
// is read), so a recall never counts as newer than itself.
//
// Kept apart from recallStandDownReason on purpose: the alarms and the queue
// share that one with anchors that are taken BEFORE their own playSlot runs,
// and would stand down for themselves.
func (s *Server) sessionlessStandDownReason(gen uint64, started time.Time) string {
	if reason := s.recallStandDownReason(gen, started); reason != "" {
		return reason
	}
	if s.SlotPressSince(started) {
		return "a newer key press arrived"
	}
	if s.standbyStop.userPlayedAfter(started) {
		return "a newer play was asked for"
	}
	return ""
}

// abandonSessionlessRecall ends a Spotify recall whose play found no session:
// it stops the speaker unless something newer has taken over since the press,
// and logs why so a bundle names the cause. notReachable tells the speaker
// that has a login but could not reach Spotify in time from the one that has
// no login to use. It reports whether the outcome is still this press's: false
// when a newer action took over, which then answers for itself.
func (s *Server) abandonSessionlessRecall(gen uint64, started time.Time, slot int, notReachable bool) bool {
	if reason := s.sessionlessStandDownReason(gen, started); reason != "" {
		s.logger.Info("spotify recall: no Spotify session, and a newer action already took over; leaving the speaker alone",
			"slot", slot, "reason", reason, "notReachable", notReachable)
		return false
	}
	if notReachable {
		s.logger.Warn("spotify recall: Spotify is not reachable yet although the speaker has a login, stopping instead of retrying further; press the key again in a moment", "slot", slot)
	} else {
		s.logger.Warn("spotify recall: the speaker has no Spotify login it can use, stopping instead of retrying; pick this speaker in the Spotify app once", "slot", slot)
	}
	if s.renderer == nil {
		return true
	}
	// Under the box command lock, and asked once more there: a press that
	// holds the lock right now is pushing its own stream, and a Stop sent in
	// between would land on it.
	s.boxCmdMu.Lock()
	defer s.boxCmdMu.Unlock()
	if reason := s.sessionlessStandDownReason(gen, started); reason != "" {
		s.logger.Info("spotify recall: a newer action took over while the failed recall waited, not stopping the speaker", "slot", slot, "reason", reason)
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.renderer.Stop(ctx); err != nil {
		s.logger.Warn("spotify recall: stopping the speaker after the failed recall did not work", "slot", slot, "err", err)
	}
	return true
}
