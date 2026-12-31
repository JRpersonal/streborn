package webui

import (
	"context"
	"time"

	"github.com/JRpersonal/streborn/internal/recallintent"
)

// spotifyStart is one start of a Spotify context on this speaker's engine:
// a key's (slot 1..12, playSlot) or an app's without a key (slot 0,
// POST /api/spotify/play, spotifyplay_http.go). Both go the same way, so a
// playlist started by an app behaves exactly like the same playlist on a key.
type spotifyStart struct {
	// slot is the key, 0 for a start that holds none. A key's outcome is
	// kept for the app under its slot (keyoutcome.go); slot 0 has none.
	slot int
	// streamURL is the Ogg stream the speaker is pointed at: the key's own
	// alias, or the plain /spotify/stream.ogg for slot 0.
	streamURL string
	// uri is the context as it was asked for; the station unwrap
	// (normalizeSpotifyURI) is applied for the engine.
	uri, name, art, account string
	shuffle, repeat         bool
	// outcome, when set, hears how the engine's start ended: nil for a
	// playlist the engine took, the play's error otherwise. superseded is
	// true when a newer action owned the speaker by then. Called once, from
	// the background part of the start.
	outcome func(playErr error, superseded bool)
	// release, when set, ends the hold of SpotifyEngine.HoldKeyRefusal once
	// the engine's start has decided, or stands down. A push that failed
	// leaves it to the caller.
	release func()
}

// startSpotifyContextLocked points the speaker at the Spotify stream and
// starts the context on the engine in the background, the way a Spotify key
// does. The caller holds boxCmdMu, has answered every refusal that needs no
// speaker (spotifyStartRefusal) and has woken the speaker. It returns the
// push's error when the speaker did not take the stream; everything after
// that (waiting out a cold engine, the load, the verify) runs on its own.
//
// Mark the recall and point the box at the stream FIRST (the box shows the
// name and buffers), then answer the request right away. The slow part
// (waiting out a cold go-librespot + loading the playlist audio + verify)
// runs in the background, so the box buffers until audio flows instead of
// starving and detaching, AND the desktop POST does not block on a 12s
// cold-start wait (which playPost would mis-report as the box not being
// ready, i.e. "speaker is still starting").
func (s *Server) startSpotifyContextLocked(ctx, playCtx context.Context, st spotifyStart, recallStart time.Time) error {
	slot := st.slot
	if s.spotifySetRecalling != nil {
		s.spotifySetRecalling()
	}
	// Arm the engine's boundary cut BEFORE the box re-fetches the stream
	// (the PlayURLMime below): the fresh attachment arrives ~1s after the
	// press and would otherwise be fed the OLD track's audio for the whole
	// context-load preamble, which the box then audibly replays before the
	// new track (the 20+s same-preset re-press, live Portable 2026-08-21).
	if s.spotifyArmRecallCut != nil {
		s.spotifyArmRecallCut()
	}
	armedAt := time.Now()
	slotURL := st.streamURL
	// A station the speaker plays natively swallows this push while the
	// SOAP calls answer success (#1065), so the shared helper stops it
	// first and checks the speaker really switched over.
	if err := s.pushOverNativeStation(playCtx, st.name, func() error {
		return s.renderer.PlayURLMime(playCtx, slotURL, st.name, st.art, "audio/ogg")
	}); err != nil {
		return err
	}
	gen := s.setLastPlay(slotURL, st.name, st.art, "audio/ogg")
	s.recentNoteCard("spotify", st.uri, st.name, st.art, st.uri, st.account, "", "") // #135
	// normalizeSpotifyURI on recall heals presets that stored an ephemeral
	// station context before the save-side unwrap existed.
	uri, name, art, account, shuffle, repeat := normalizeSpotifyURI(st.uri), st.name, st.art, st.account, st.shuffle, st.repeat
	tell := func(playErr error, superseded bool) {
		if st.outcome != nil {
			st.outcome(playErr, superseded)
		}
	}
	release := st.release
	if release == nil {
		release = func() {}
	}
	go func() {
		// The caller's values travel with the recall (a recovery that
		// must keep the track, recallintent), its deadline does not: the
		// recall outlives the request that started it.
		bg := context.WithoutCancel(ctx)
		t0 := time.Now()
		warm := s.spotifyReady == nil || s.spotifyReady()
		if s.spotifyReady != nil && !s.spotifyReady() {
			s.logger.Info("spotify soft recall: waiting for go-librespot ready (cold start)", "slot", slot)
			for i := 0; i < 24 && !s.spotifyReady(); i++ {
				time.Sleep(500 * time.Millisecond)
			}
		}
		// A cold engine took seconds: whatever was started since owns the
		// speaker, and loading this one now would take it over again.
		if s.play.gen() != gen {
			s.logger.Info("spotify soft recall: a newer play took over before the context load, standing down", "slot", slot)
			release()
			tell(nil, true)
			return
		}
		keyDenied := false
		playErr := s.spotifyPlay(bg, uri, account, shuffle, repeat)
		release()
		// The speaker has a login but Spotify was not reachable yet (a
		// network that is still settling, an engine slow to log in). One
		// more go usually finds it up (#2300: the engine logged in six
		// seconds after the press gave up), unless a newer action owns
		// the speaker by now.
		if isSpotifyNotReachable(playErr) && s.sessionlessStandDownReason(gen, recallStart) == "" {
			s.logger.Warn("spotify recall: Spotify is not reachable yet although the speaker has a login, trying once more", "slot", slot)
			playErr = s.spotifyPlay(bg, uri, account, shuffle, repeat)
		}
		if isSpotifyStartSuperseded(playErr) {
			s.logger.Info("spotify soft recall: something newer was asked for before the context load, standing down", "slot", slot)
			tell(nil, true)
			return
		}
		if playErr != nil {
			// An audio-key denial means Spotify refuses this account/session
			// the decryption keys: every additional Play just triggers
			// another engine skip-storm (one key request per track) and feeds
			// the account throttle that keeps the denial alive (429, field
			// 2026-07-26: 51-track storms per press). Remember it so the
			// verify below never fires the recovery re-Play into that state.
			// Asked of the error itself, not of its wording: the engine has
			// two messages for a refused key and only one of them says
			// "audio key denied" (spotifykeydenied.go, #1947).
			keyDenied = isSpotifyKeyDenied(playErr)
			if isKeyLoginMissing(playErr) {
				// The account that played instead cannot open the key's
				// list: the verify would only re-point the speaker at a
				// stream that never carries audio (discussion #1077).
				s.logger.Warn("spotify recall: the key's account has no login on this speaker and the logged-in account cannot open the key's list; a tap on the speaker in the Spotify app from the key's account brings it back", "slot", slot)
			}
			if isKeyAccountNoLogin(playErr) || isKeyLoginMissing(playErr) || isNoSpotifySession(playErr) || isSpotifyNotReachable(playErr) {
				// The app's answer to this press went out long ago: the
				// outcome is what tells it why the key fell silent (#2318).
				ours := s.abandonSessionlessRecall(gen, recallStart, slot, isSpotifyNotReachable(playErr))
				if ours && slot > 0 {
					s.NoteSpotifyKeyOutcome(slot, playErr, recallStart)
				}
				tell(playErr, !ours)
				return
			}
			s.logger.Warn("spotify play (initial) failed, will verify+retry", "slot", slot, "err", playErr, "keyDenied", keyDenied)
		}
		// A refused audio key, or a key that played with the speaker's
		// current account because Spotify refused its own: said to the
		// app, unless a newer action owns the speaker by now.
		superseded := s.sessionlessStandDownReason(gen, recallStart) != ""
		if !superseded && slot > 0 {
			s.NoteSpotifyKeyOutcome(slot, playErr, recallStart)
		}
		tell(playErr, superseded)
		s.logger.Info("spotify soft recall: context load issued", "slot", slot, "warm", warm, "loadAfterMs", time.Since(t0).Milliseconds())
		// The context loaded: once its track boundary lands in the
		// forwarded stream, re-push the box IF stale audio reached its
		// buffer anyway (with the cut working, the common case needs no
		// push at all). Skipped on a failed play: no boundary is coming,
		// the verify below owns recovery.
		if playErr == nil {
			go s.reattachAfterRecall(gen, recallStart, slot, armedAt)
		}
		s.verifyRecall(gen, recallStart, slotURL, func(ctx context.Context, lastAttempt bool) {
			// Re-point the box at the stream WITHOUT re-Play on the early
			// tries: ServeOgg resumes go-librespot on attach, so this
			// re-attaches without reshuffling/restarting the track (a re-Play
			// every retry was the "same song restarts a few seconds in" bug,
			// fixed for hardware in v0.7.4 but previously still present here).
			// Only the last attempt does a full re-Play, to recover a genuine
			// cold-boot auth race where the playlist never loaded at all - and
			// never on an audio-key denial, where it would only amplify the
			// skip storm.
			// A playlist the engine already holds keeps its song: a re-Play
			// would pick a new random song of a shuffle preset, shown in the
			// Spotify app as a skip nobody heard (ST30, 2026-11-02).
			if lastAttempt && !keyDenied {
				if s.spotifyHoldsContext != nil && s.spotifyHoldsContext(ctx, uri) {
					s.logger.Warn("spotify recall (app) not playing, the engine holds the playlist; re-pointing the box and keeping the loaded song (no re-Play)", "slot", slot)
				} else if err := s.spotifyPlay(recallintent.WithLastResort(ctx), uri, account, shuffle, repeat); isSpotifyStartSuperseded(err) {
					// Another device plays the account: nothing to push, and
					// nothing the speaker did wrong.
					s.recallYielded.Store(gen)
					return
				}
			}
			_ = s.renderer.PlayURLMime(ctx, slotURL, name, art, "audio/ogg")
		}, s.spotifyStreaming)
	}()
	return nil
}
