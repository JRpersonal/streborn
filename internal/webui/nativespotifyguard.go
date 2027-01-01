package webui

import (
	"context"
	"sync"
	"time"

	"github.com/JRpersonal/streborn/internal/boxwrites"
)

// The speaker's own Bose Spotify client (source SPOTIFY, the "<name>" entry
// next to STR's "<name> (STR)" in the Spotify app) stays signed in to whatever
// account last picked it. When STR takes the speaker away from it, for a key
// or a play from the app, that session is never paused: the Spotify app that
// owns it still shows it playing, and the Bose client takes the speaker back
// within seconds, again and again.
//
// Live on a SoundTouch 30, 2026-12-05 13:15-13:20: a phone with one account
// played on the Bose entry, key 3 (another account, STR's engine) was pressed,
// and the Bose client grabbed the speaker back four times in three minutes
// (13:16:04, 13:17:05, 13:17:59, 13:18:52), each time cutting STR's stream.
// STR's engine never heard of it, because the grab happened in another
// account's Spotify session.
//
// The speaker's PAUSE key reaches the Bose client only while it is the source,
// so there are two halves:
//
//  1. A play STR starts on an awake speaker that plays the Bose client pauses
//     it first (pauseNativeSpotifyFirst, from ensureBoxReadyForNewPlay). The
//     owner's Spotify app then shows it paused, and it stays paused.
//  2. A preset key switches the speaker before STR can do anything. When the
//     Bose client grabs the speaker back within nativeRegrabWindow of a key
//     press, STR pauses it (now that it is the source) and plays the key's
//     preset again, once per press (NoteBoxSourceChanged).

// nativeRegrabWindow is how long after a key press the Bose client taking the
// speaker counts as it grabbing back what the key started. Past it, the Bose
// entry picked in the Spotify app is somebody's choice and is left alone.
const nativeRegrabWindow = 30 * time.Second

// nativePauseSettle bounds the wait for the Bose client to report the pause.
const nativePauseSettle = 2 * time.Second

// nativeSpotifySource is the speaker's source while its own Bose Spotify
// client plays. STR's own Spotify engine reaches the speaker as UPNP.
const nativeSpotifySource = "SPOTIFY"

type nativeSpotifyGuard struct {
	mu    sync.Mutex
	keyAt time.Time
	slot  int
	// echo: the frame answered STR's own selection, nobody pressed a key.
	echo bool
	// fixed: this press's grab was already undone; a second grab is left.
	fixed bool
}

// NoteKeyPress records a preset key press and the slot it plays (row 2 of a
// double press included), for the grab-back watch. Called by the agent's
// gabbo handler on the read loop.
func (s *Server) NoteKeyPress(slot int) { s.NoteKeyPressAt(slot, time.Now()) }

// NoteKeyPressAt is NoteKeyPress for a frame that arrived at arrived and is
// handled now. Only the question whether it is the echo of STR's own command
// goes by the arrival. The press itself counts from now: the play it starts,
// and with it a grab-back, comes after this moment, and it is compared with
// user plays that are stamped when they are handled too.
func (s *Server) NoteKeyPressAt(slot int, arrived time.Time) {
	own := s.ownSelectionFn
	if own == nil {
		own = func(slot int) bool { return boxwrites.OwnSelectionAt(slot, arrived, ownSelectionEchoWindow) }
	}
	echo := own(slot)
	g := &s.nativeGuard
	g.mu.Lock()
	g.keyAt, g.slot, g.fixed, g.echo = time.Now(), slot, false, echo
	g.mu.Unlock()
	// A new press of the slot: its last background outcome is no longer
	// news (keyoutcome.go).
	s.clearKeyOutcome(slot)
}

// ownSelectionEchoWindow is how long after STR's own /select or key press a
// preset frame counts as that command's echo, the same 2 s boxws and the
// double-press detector use.
const ownSelectionEchoWindow = 2 * time.Second

// keyPlayedSince reports whether a preset key pressed on the speaker or its
// remote after t started a play. A key that only fires a webhook is noted here
// but never as a user play, so it does not count.
func (s *Server) keyPlayedSince(t time.Time) bool { return s.lastKeyPlay().After(t) }

// lastKeyPlay is when the last preset key frame came, zero when that one was
// STR's own echo or started no play.
func (s *Server) lastKeyPlay() time.Time {
	g := &s.nativeGuard
	g.mu.Lock()
	at, echo := g.keyAt, g.echo
	g.mu.Unlock()
	if echo || s.standbyStop.userPlayStart().Before(at) {
		return time.Time{}
	}
	return at
}

// nativeRegrabOf reports whether a source edge is the Bose client grabbing
// back the speaker a key just took, and the slot to play again. It claims the
// press, so one press is undone at most once.
func (g *nativeSpotifyGuard) nativeRegrabOf(from, to string, now time.Time) (int, bool) {
	if to != nativeSpotifySource || from == nativeSpotifySource || from == "STANDBY" {
		return 0, false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.keyAt.IsZero() || g.fixed || g.slot <= 0 || now.Sub(g.keyAt) > nativeRegrabWindow {
		return 0, false
	}
	g.fixed = true
	return g.slot, true
}

// pauseNativeSpotifyFirst pauses the speaker's Bose Spotify client before STR
// takes the speaker from it. before is the speaker's state read just before
// the play; anything but the Bose client is left alone.
func (s *Server) pauseNativeSpotifyFirst(ctx context.Context, before nowPlayingSnapshot) {
	if before.Source != nativeSpotifySource || s.boxHost == "" {
		return
	}
	if s.pauseNativeSpotify(ctx) {
		s.logger.Info("bose spotify: paused the speaker's own Spotify before STR's play, so its app does not take the speaker back")
	}
}

// undoNativeRegrab pauses the Bose client that grabbed the speaker back after
// a key press and plays the key's preset again.
func (s *Server) undoNativeRegrab(slot int) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	s.logger.Info("bose spotify: the speaker's own Spotify took the speaker back right after a key press, pausing it and playing the key again",
		"slot", slot)
	if !s.pauseNativeSpotify(ctx) {
		return
	}
	if err := s.replayKeySlot(ctx, slot); err != nil {
		s.logger.Warn("bose spotify: playing the key again after pausing the speaker's own Spotify failed", "slot", slot, "err", err)
	}
}

// pauseNativeSpotify sends the speaker's PAUSE key while the Bose client is
// the source and waits, bounded, for it to report the pause. False when the
// key could not be sent.
func (s *Server) pauseNativeSpotify(ctx context.Context) bool {
	kctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	if err := s.nativePauseKey(kctx); err != nil {
		s.logger.Warn("bose spotify: could not pause the speaker's own Spotify", "err", err)
		return false
	}
	deadline := time.Now().Add(nativePauseSettle)
	for time.Now().Before(deadline) {
		np := s.nativeGuardRead(kctx)
		if np.Source != nativeSpotifySource || np.PlayStatus == "PAUSE_STATE" || np.PlayStatus == "STOP_STATE" {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	return true
}

func (s *Server) nativePauseKey(ctx context.Context) error {
	if s.nativePauseKeyFn != nil {
		return s.nativePauseKeyFn(ctx)
	}
	return s.ownBoxKey(ctx, "PAUSE")
}

func (s *Server) nativeGuardRead(ctx context.Context) nowPlayingSnapshot {
	if s.quietWakeNowPlayingFn != nil {
		return s.quietWakeNowPlayingFn(ctx, s.boxHost)
	}
	return s.readBoxSnapshot(ctx)
}

func (s *Server) replayKeySlot(ctx context.Context, slot int) error {
	if s.nativeReplayFn != nil {
		return s.nativeReplayFn(ctx, slot)
	}
	_, err := s.PlaySlotForKey(ctx, slot)
	return err
}
