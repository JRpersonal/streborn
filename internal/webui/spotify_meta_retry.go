// spotify_meta_retry.go: a Spotify playlist whose name lookup got no answer
// is asked about again a little later.
//
// A playlist's name and cover are looked up once, when its first song arrives:
// for the Recently played card (recent_spotify.go) and for a key that holds it
// (spotify_key_label.go). That one lookup runs on the engine's event reader
// with a short deadline, and on a private playlist it needs an access token
// from the engine. Right after another account connects from the Spotify app
// the engine is still busy logging in, and its token does not come in time
// (an ST30, 2026-12-12: the playlist started four seconds after the new login,
// "no access token from the engine: context deadline exceeded"). The card and
// the key then kept the placeholder "Spotify" with no cover for good: the card
// stays open for the following songs and the key's lookup is made once per
// run, so nothing ever asked again.
//
// So a lookup that got no answer at all (the engine reports that apart from a
// "Spotify does not know it", SpotifyMetaRetry) is tried again in the
// background after 5, 15 and 45 seconds, once per playlist per agent run. The
// first answer with a name renames the open card, the card's rows in the
// history, and a key that still carries the placeholder for that playlist. A
// name the user gave a key is never touched, and nothing is written when
// nothing changed. No timer beyond that one short burst.

package webui

import (
	"context"
	"strings"
	"time"
)

// spotifyMetaRetryDefaultDelays are the waits before each later try.
var spotifyMetaRetryDefaultDelays = []time.Duration{5 * time.Second, 15 * time.Second, 45 * time.Second}

// spotifyMetaLookup is the name and cover lookup with the engine's word on
// whether an empty title is worth a later try. Without SpotifyMetaRetry the
// answer is final.
func (s *Server) spotifyMetaLookup(ctx context.Context, uri string) (cover, title string, retry bool) {
	if s.spotifyMetaRetry != nil {
		return s.spotifyMetaRetry(ctx, uri)
	}
	if s.spotifyMeta != nil {
		cover, title = s.spotifyMeta(ctx, uri)
	}
	return cover, title, false
}

// scheduleSpotifyMetaRetry starts the later tries for the normalised context
// ctxURI, unless they already ran or run for it in this agent run.
func (s *Server) scheduleSpotifyMetaRetry(ctxURI string) {
	if ctxURI == "" || s.spotifyMetaRetry == nil {
		return
	}
	s.recentMu.Lock()
	if _, done := s.spotifyMetaRetried[ctxURI]; done {
		s.recentMu.Unlock()
		return
	}
	if len(s.spotifyMetaRetried) >= spotifyKeyMetaTriedMax {
		s.spotifyMetaRetried = nil
	}
	if s.spotifyMetaRetried == nil {
		s.spotifyMetaRetried = make(map[string]struct{})
	}
	s.spotifyMetaRetried[ctxURI] = struct{}{}
	delays := s.spotifyMetaRetryDelays
	s.recentMu.Unlock()
	if delays == nil {
		delays = spotifyMetaRetryDefaultDelays
	}
	go s.retrySpotifyMeta(ctxURI, delays)
}

// retrySpotifyMeta asks again after each delay until a name comes back, the
// engine says a further try cannot help, or the delays are used up.
func (s *Server) retrySpotifyMeta(ctxURI string, delays []time.Duration) {
	timeout := s.recentSpotifyMetaTimeout
	if timeout <= 0 {
		timeout = recentSpotifyMetaDefaultTimeout
	}
	for i, d := range delays {
		time.Sleep(d)
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		cover, title, retry := s.spotifyMetaRetry(ctx, ctxURI)
		cancel()
		if title = strings.TrimSpace(title); title != "" && !spotifyKeyNeedsName(title) {
			if !isHTTPURL(cover) {
				cover = ""
			}
			s.applySpotifyMetaFound(ctxURI, cover, title, i+1)
			return
		}
		if !retry {
			if s.logger != nil {
				s.logger.Info("spotify: a later try found no name for a Spotify context either, it keeps the placeholder",
					"uri", ctxURI, "try", i+1)
			}
			return
		}
	}
	if s.logger != nil {
		s.logger.Info("spotify: gave up naming a Spotify context, no answer on any later try",
			"uri", ctxURI, "tries", len(delays))
	}
}

// applySpotifyMetaFound hands a name and cover found on a later try to
// everything that still shows the placeholder for ctxURI: the cache the next
// card reads, the open Recently played card, the card's rows in the history,
// and the key holding the playlist.
func (s *Server) applySpotifyMetaFound(ctxURI, cover, title string, try int) {
	s.rememberSpotifyMeta(ctxURI, title, cover)

	// The open card, when it is this playlist's.
	cardKeys := []string{ctxURI}
	fromArt := ""
	s.recentMu.Lock()
	c := s.recentSpotifyCard
	if c.key != "" && c.key != recentSpotifySessionKey && c.spotifyCtx == ctxURI {
		if spotifyKeyNeedsName(c.name) {
			c.name = title
		}
		if cover != "" && (c.art == "" || c.spotifyArtFromSong) {
			if c.spotifyArtFromSong {
				fromArt = c.art
			}
			c.art, c.spotifyArtFromSong = cover, false
		}
		s.recentSpotifyCard = c
		if c.key != ctxURI {
			cardKeys = append(cardKeys, c.key)
		}
	}
	s.recentMu.Unlock()

	// The key, when one holds the playlist and still lacks the name or cover.
	keySlot := 0
	if s.presets != nil {
		if p, ok := spotifyKeyForContext(s.presets.All(), ctxURI, s.engineAccountNow); ok {
			if p.URI != ctxURI && p.URI != cardKeys[len(cardKeys)-1] {
				cardKeys = append(cardKeys, p.URI)
			}
			if s.completeSpotifyKey(p, cover, title, "") {
				keySlot = p.Slot
			}
		}
	}

	// The rows already in the history were written with the placeholder.
	rows := 0
	if s.recent != nil {
		for _, k := range cardKeys {
			rows += s.recent.RelabelCard(k, recentSpotifySessionName, title, fromArt, cover)
		}
	}
	if s.logger != nil {
		s.logger.Info("spotify: named a Spotify context on a later try, its first lookup had no answer",
			"uri", ctxURI, "try", try, "cover", cover != "", "rows", rows, "keySlot", keySlot)
	}
}
