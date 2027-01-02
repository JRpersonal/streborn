package webui

// /api/spotify/play: start a Spotify playlist, album or artist on the
// speaker's own Spotify engine without a key holding it (#2016).
//
// A remote app keeps its own list of Spotify favourites and starts one with
// its URI. The start is a Spotify key's start in every respect but the key
// (spotifystart.go): the same refusals before the speaker is woken, the
// same wake, the same push of the Ogg stream, the same background load,
// verify and re-attach. The speaker plays with the login it already has; the
// app sends a URI and nothing else that could act as a credential, and the
// account the engine is logged in with is the one that plays.
//
// Only stable context URIs are taken: spotify:playlist:<id>,
// spotify:album:<id>, spotify:artist:<id> and the older
// spotify:user:<name>:playlist:<id>. A track, a web link (open.spotify.com)
// or anything else is refused with 400 unsupported-spotify-context before
// anything is touched.
//
// The answer comes once the speaker took the stream; the engine then loads
// the playlist in the background, the way a key does, because a cold engine
// can take more than ten seconds. How that ended is answered by GET
// /api/spotify/play, so an app that wants to know can ask once a few seconds
// later. The same answer says what was done when the account was playing on
// another device ("note", noteElsewhere).
//
// An agent that has this reports "spotifyContextPlay":"true" in
// /api/agent/version.

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/JRpersonal/streborn/internal/boxurl"
	"github.com/JRpersonal/streborn/internal/presets"
	"github.com/JRpersonal/streborn/internal/streamproxy"
)

// spotifyContextRe is a context URI this endpoint starts. Spotify ids are 22
// base62 characters; a user name in the older playlist form is kept to the
// characters Spotify user names use.
var spotifyContextRe = regexp.MustCompile(
	`^spotify:(?:(playlist|album|artist)|user:[A-Za-z0-9._-]{1,64}:(playlist)):([0-9A-Za-z]{22})$`)

// spotifyContextKind returns the kind of a context URI this endpoint starts
// ("playlist", "album", "artist") and the URI itself, with an ephemeral
// station wrapper taken off (normalizeSpotifyURI). ok is false for anything
// else.
func spotifyContextKind(raw string) (uri, kind string, ok bool) {
	uri = normalizeSpotifyURI(raw)
	m := spotifyContextRe.FindStringSubmatch(uri)
	if m == nil {
		return "", "", false
	}
	kind = m[1]
	if kind == "" {
		kind = m[2]
	}
	return uri, kind, true
}

// spotifyAPINameMax bounds the display name an app sends along, in bytes.
const spotifyAPINameMax = 120

// spotifyAPIMetaBudget bounds the look-up of a playlist's own name and cover
// when the app sent none.
const spotifyAPIMetaBudget = 3 * time.Second

// spotifyAPIPlayState is the last start through this endpoint and how it
// ended, for GET /api/spotify/play. Only the newest start is kept.
type spotifyAPIPlayState struct {
	mu     sync.Mutex
	seq    uint64
	uri    string
	name   string
	state  string // "starting", "started", "failed", "superseded"
	code   string
	detail string
	at     time.Time
	// note is what the start did about an account that was playing on another
	// device: a key note's code or spotifyStartTookOver, "" for nothing.
	note, noteWhy, account, playsAs string
}

// spotifyStartTookOver is the note of a start that played with the account
// although it was playing on another device.
const spotifyStartTookOver = "account-busy-taken-over"

// noteElsewhere files what start seq, begun at since, did about an account that
// was playing on another device: it played with another household account
// (the code and the two display names of the key note), or it took the account
// because nothing else could play the list.
func (s *Server) noteElsewhere(seq uint64, since time.Time) {
	var note, why, account, playsAs string
	if s.spotifyKeyAccountBusySince != nil {
		if busy, plays, ok := s.spotifyKeyAccountBusySince(since); ok {
			note, account, playsAs = KeyOutcomeAccountBusyPlayedOther, cleanKeyOutcomeName(busy), cleanKeyOutcomeName(plays)
		}
	}
	if note == "" && s.spotifyAccountTakenOverSince != nil {
		if w, ok := s.spotifyAccountTakenOverSince(since); ok {
			note, why = spotifyStartTookOver, w
		}
	}
	if note == "" {
		return
	}
	st := &s.spotifyAPIPlay
	st.mu.Lock()
	if seq == st.seq {
		st.note, st.noteWhy, st.account, st.playsAs = note, why, account, playsAs
	}
	st.mu.Unlock()
	s.logger.Info("control API: the Spotify account was playing on another device", "note", note, "why", why)
}

func (st *spotifyAPIPlayState) begin(uri, name string) uint64 {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.seq++
	st.uri, st.name, st.state, st.code, st.detail, st.at = uri, name, "starting", "", "", time.Now()
	st.note, st.noteWhy, st.account, st.playsAs = "", "", "", ""
	return st.seq
}

// finish records how start seq ended, unless a newer start replaced it.
func (st *spotifyAPIPlayState) finish(seq uint64, state, code, detail string) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if seq != st.seq {
		return
	}
	st.state, st.code, st.detail, st.at = state, code, detail, time.Now()
}

func (st *spotifyAPIPlayState) answer() map[string]any {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.seq == 0 {
		return map[string]any{"ok": true, "state": "none"}
	}
	out := map[string]any{"ok": true, "uri": st.uri, "state": st.state, "at": st.at.UTC().Format(time.RFC3339)}
	if st.name != "" {
		out["name"] = st.name
	}
	if st.code != "" {
		out["code"] = st.code
	}
	if st.detail != "" {
		out["detail"] = st.detail
	}
	for k, v := range map[string]string{"note": st.note, "noteWhy": st.noteWhy, "account": st.account, "playsAs": st.playsAs} {
		if v != "" {
			out[k] = v
		}
	}
	return out
}

// spotifyPlayOutcome maps the engine's answer to the start onto the state
// and code GET /api/spotify/play reports.
func spotifyPlayOutcome(playErr error, superseded bool) (state, code, detail string) {
	switch {
	case superseded:
		return "superseded", "", ""
	case playErr == nil:
		return "started", "", ""
	case isNoSpotifySession(playErr):
		return "failed", "spotify-not-logged-in", "the speaker has no Spotify login it can use"
	case isKeyAccountNoLogin(playErr):
		return "failed", "spotify-not-logged-in", "the speaker has no login it can use of the account this list belongs to"
	case isSpotifyNotReachable(playErr):
		return "failed", "spotify-not-reachable", "the speaker has a login but did not reach Spotify in time"
	case isSpotifyKeyDenied(playErr):
		return "failed", "spotify-account-refused", "Spotify refused this account the audio"
	}
	return "failed", "spotify-play-failed", playErr.Error()
}

// handleSpotifyPlay is POST (start) and GET (how the last start ended).
func (s *Server) handleSpotifyPlay(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodGet, http.MethodPost) {
		return
	}
	if r.Method == http.MethodGet {
		writeJSON(w, http.StatusOK, s.spotifyAPIPlay.answer())
		return
	}
	var req struct {
		URI     string `json:"uri"`
		Shuffle bool   `json:"shuffle"`
		Repeat  bool   `json:"repeat"`
		Name    string `json:"name"`
		Art     string `json:"art"`
	}
	if !decodeJSONRequest(w, r, 4<<10, &req) {
		return
	}
	uri, kind, ok := spotifyContextKind(req.URI)
	if !ok {
		s.logger.Info("control API: Spotify start refused, not a playlist, album or artist URI", "uri", truncateLoc(req.URI))
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": "uri must be a Spotify playlist, album or artist URI, like spotify:playlist:<id>",
			"code":  "unsupported-spotify-context",
		})
		return
	}
	name := cleanSpotifyAPIName(req.Name)
	art := strings.TrimSpace(req.Art)
	if !isHTTPURL(art) {
		art = ""
	}
	if (name == "" || art == "") && s.spotifyMeta != nil && s.spotifyPlay != nil {
		mctx, cancel := context.WithTimeout(r.Context(), spotifyAPIMetaBudget)
		cover, title := s.spotifyMeta(mctx, uri)
		cancel()
		if name == "" {
			name = cleanSpotifyAPIName(title)
		}
		if art == "" && isHTTPURL(cover) {
			art = cover
		}
	}
	if name == "" {
		name = "Spotify"
	}
	s.logger.Info("control API: Spotify start", "uri", uri, "kind", kind, "shuffle", req.Shuffle,
		"repeat", req.Repeat, "from", r.RemoteAddr, "ua", r.UserAgent())
	ref := s.startSpotifyForAPI(r.Context(), uri, name, art, req.Shuffle, req.Repeat)
	if ref != nil {
		writePlayRefusal(w, ref)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "queued": true, "uri": uri, "kind": kind, "name": name,
		"shuffle": req.Shuffle, "repeat": req.Repeat,
	})
}

// cleanSpotifyAPIName keeps a display name to one line of bounded length.
func cleanSpotifyAPIName(v string) string {
	v = strings.Join(strings.Fields(v), " ")
	if len(v) <= spotifyAPINameMax {
		return v
	}
	cut := spotifyAPINameMax
	for cut > 0 && !utf8.RuneStart(v[cut]) {
		cut--
	}
	return strings.TrimSpace(v[:cut])
}

// startSpotifyForAPI is playSlot's Spotify path for a context no key holds:
// the refusals that need no speaker, the pair refusals, the wake, and the
// shared start (startSpotifyContextLocked) on the plain Spotify stream.
func (s *Server) startSpotifyForAPI(ctx context.Context, uri, name, art string, shuffle, repeat bool) *playRefusal {
	s.noteRequestedPlay() // before the lock, an announcement waiting for a phone gives way
	s.boxCmdMu.Lock()
	defer s.boxCmdMu.Unlock()
	if s.renderer == nil {
		return textRefusal(http.StatusServiceUnavailable, "renderer not configured")
	}
	p := presets.Preset{Type: "spotify", URI: uri, Name: name, Art: art}
	// Before the wake, for the reason recallRefusal gives: the firmware
	// resumes its last station on power-on, and a start that was going to be
	// refused anyway must not leave that station playing (#948).
	if ref := s.spotifyStartRefusal(0, p); ref != nil {
		return ref
	}
	if ref := s.incompletePairRefusal(); ref != nil {
		return ref
	}
	if ref := s.stereoFollowerRefusal(); ref != nil {
		return ref
	}
	s.NoteUserPlay()
	s.noteRequestedPlay()
	srcBefore := strings.TrimSpace(s.boxSourceNow())
	wokeFromStandby := strings.EqualFold(srcBefore, "STANDBY")
	delivered := false
	playSent := func(bool) {}
	defer func() {
		if wokeFromStandby && !delivered {
			s.undoWakeAutoResume(0)
		}
		playSent(delivered)
	}()
	// Muted through the wake, so the station the speaker resumes on its own
	// is not heard before the playlist (#1557, newplaywake.go). The Spotify
	// stream does not go through the radio proxy: an empty target.
	playSent = s.ensureBoxReadyForNewPlay(ctx, nowPlayingSnapshot{Source: srcBefore}, streamproxy.NewPlayTarget{})
	recallStart := time.Now()
	playCtx, playCancel := context.WithTimeout(context.WithoutCancel(ctx), playDetachTimeout)
	defer playCancel()
	// The same as a key: a library queue that played before is over.
	s.stopQueue("a Spotify playlist was started from the control API")
	seq := s.spotifyAPIPlay.begin(uri, name)
	err := s.startSpotifyContextLocked(ctx, playCtx, spotifyStart{
		streamURL: boxurl.SpotifyDefault(),
		uri:       uri, name: name, art: art,
		shuffle: shuffle, repeat: repeat,
		outcome: func(playErr error, superseded bool) {
			state, code, detail := spotifyPlayOutcome(playErr, superseded)
			if state == "started" {
				s.noteElsewhere(seq, recallStart)
			}
			s.spotifyAPIPlay.finish(seq, state, code, detail)
			s.logger.Info("control API: Spotify start ended", "uri", uri, "state", state, "code", code)
		},
	}, recallStart)
	if err != nil {
		s.logger.Warn("control API: the speaker did not take the Spotify stream", "uri", uri, "err", err)
		s.spotifyAPIPlay.finish(seq, "failed", "spotify-stream-refused", guessErrorReason(err))
		if isGroupedRejection(err) {
			return s.groupedPlayRefusal(err)
		}
		return jsonRefusal(http.StatusBadGateway, map[string]any{
			"error": "Spotify stream could not be played", "detail": guessErrorReason(err),
			"code": "spotify-stream-refused", "uri": uri,
		})
	}
	delivered = true
	return nil
}
