// serve.go: the HTTP surface — ServeOgg (the box's audio fetch) and
// ServeInfo, plus the now-playing metadata helpers behind them.

package spotify

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	// spotifyOEmbedURL is Spotify's public oEmbed endpoint (no token).
	spotifyOEmbedURL = "https://open.spotify.com/oembed"
	// spotifyWebAPIBase is the Spotify Web API root the account-bound lookup
	// uses when oEmbed has no answer.
	spotifyWebAPIBase = "https://api.spotify.com/v1"
)

// PlaylistMeta returns a stable cover image URL and the human title for a
// Spotify context URI (playlist, album, ...). A saved preset uses the cover as
// its tile logo (#24) and the title as its name, so the box display and the
// tile show e.g. "Jens Chill" instead of a bare "Spotify". Returns "","" on
// any failure. Best-effort, called off the play path (on preset save, and
// once per playlist when a key without a cover or a name plays).
//
// Spotify's public oEmbed endpoint is asked first: it needs no token. It only
// knows what is public, though. A playlist its owner keeps private is answered
// with an error there, so a key holding one was stored as "Spotify" with no
// cover however often it was saved (discussion #1870: the same playlist saved
// on two speakers, both times nameless, while a public playlist was named by
// oEmbed minutes later on the same speaker). Whatever oEmbed leaves empty is
// therefore asked once more through the Web API, with the token of the account
// that is logged in on the speaker, which may read its own playlists.
func (m *Manager) PlaylistMeta(ctx context.Context, uri string) (cover, title string) {
	return m.playlistMetaAt(ctx, uri, spotifyOEmbedURL, spotifyWebAPIBase)
}

// PlaylistMetaRetry is PlaylistMeta plus whether a missing title is worth
// asking about again a little later. retry is true only when the account's own
// lookup did not get an answer at all: the engine had no access token in time
// (it was still logging in, typically right after another account connected
// from the Spotify app), Spotify was throttling, or the request failed on the
// way. A lookup Spotify answered, even with "not found", is final and reports
// false, so a playlist Spotify does not name is not asked about again.
func (m *Manager) PlaylistMetaRetry(ctx context.Context, uri string) (cover, title string, retry bool) {
	return m.playlistLookupAt(ctx, uri, spotifyOEmbedURL, spotifyWebAPIBase)
}

// playlistMetaAt is PlaylistMeta with both endpoints as parameters, so a test
// can answer as Spotify.
func (m *Manager) playlistMetaAt(ctx context.Context, uri, oembedURL, webAPIBase string) (cover, title string) {
	cover, title, _ = m.playlistLookupAt(ctx, uri, oembedURL, webAPIBase)
	return cover, title
}

// playlistLookupAt is PlaylistMetaRetry with both endpoints as parameters.
func (m *Manager) playlistLookupAt(ctx context.Context, uri, oembedURL, webAPIBase string) (cover, title string, retry bool) {
	page := metaPageURI(uri)
	askedEngine := false
	if page != uri {
		// The page asked below is the artist's, not the list's own. The name
		// the engine has for the list itself is the one the speaker's own
		// Spotify shows ("<artist> Popular"), so it goes first and the
		// artist's name is only the fallback.
		title = m.engineContextName(ctx, uri)
		askedEngine = true
	}
	oc, ot := m.oembedMeta(ctx, page, oembedURL)
	cover = oc
	if title == "" {
		title = ot
	}
	if cover != "" && title != "" {
		return cover, title, false
	}
	if title == "" && !askedEngine {
		title = m.engineContextName(ctx, uri)
	}
	if cover != "" && title != "" {
		return cover, title, false
	}
	wc, wt, unanswered := m.webAPIMeta(ctx, page, webAPIBase)
	if cover == "" {
		cover = wc
	}
	if title == "" {
		title = wt
	}
	if title == "" {
		retry = unanswered
		// Every lookup came back empty, so the key keeps the placeholder.
		// Without this line a bundle could not tell a context nobody was asked
		// about from one Spotify did not answer for (#1940). Bounded: each
		// caller asks once per playlist and run, plus the few later tries a
		// lookup that got no answer at all earns (retry). The URI is a public
		// identifier, not an account detail.
		m.logger.Info("spotify: found no name for a Spotify context, its key keeps the placeholder",
			"uri", uri, "page", page, "cover", cover != "", "retry", retry)
	}
	return cover, title, retry
}

// metaPageURI is the URI whose public page names a context. Most contexts are
// their own page. The Spotify app's artist page plays the artist's popular
// tracks as a list that wraps the artist,
// "spotify:list:popular-release-segments-main-roles:artist_<id>", and neither
// oEmbed nor the Web API has a page for that list: both were skipped and a key
// saved from an artist page stayed "Spotify" while the same save on a stock
// speaker was named (#1940). Such a list is looked up through the artist it
// wraps. Anything else is returned unchanged.
func metaPageURI(uri string) string {
	parts := strings.Split(uri, ":")
	if len(parts) < 3 || parts[0] != "spotify" || parts[1] != "list" {
		return uri
	}
	id, ok := strings.CutPrefix(parts[len(parts)-1], "artist_")
	if !ok || !isSpotifyID(id) {
		return uri
	}
	return "spotify:artist:" + id
}

// isSpotifyID reports whether s looks like a Spotify base-62 ID, so a wrapper
// list whose last part merely starts with "artist_" is not turned into a page
// URL that carries arbitrary text.
func isSpotifyID(s string) bool {
	if s == "" || len(s) > 32 {
		return false
	}
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') {
			return false
		}
	}
	return true
}

// engineContextName is the name the engine itself reports for the context it
// is playing, when that context is uri. The engine reads it with its own login
// while it loads the context, so it names a private playlist too and costs no
// Web API call; the Web API lookup it spares is the one Spotify answers with
// 429 often enough that a saved key kept the placeholder "Spotify" (#1940).
// "" when the engine plays something else, says nothing or cannot be asked.
func (m *Manager) engineContextName(ctx context.Context, uri string) string {
	if !m.Ready() {
		return ""
	}
	data, err := m.apiGet(ctx, "/status")
	if err != nil {
		return ""
	}
	var st struct {
		ContextURI  string `json:"context_uri"`
		ContextName string `json:"context_name"`
	}
	if json.Unmarshal(data, &st) != nil || st.ContextName == "" ||
		normalizeContextURI(st.ContextURI) != normalizeContextURI(uri) {
		return ""
	}
	return strings.TrimSpace(st.ContextName)
}

// webAPIMeta asks the Spotify Web API for a context's name and cover with the
// engine's own access token. "","" on any failure, without an engine (nobody
// to ask for a token) and while Spotify has asked the speaker to leave its Web
// API alone (the quiet window the plan read keeps, accounts.go): this lookup
// is cosmetic and must not prolong a throttle the plan read is waiting out.
//
// unanswered is true when the question never got an answer from Spotify: no
// access token from the engine in time, the quiet window, a 429, a 5xx or a
// request that failed on the way. That is what a later try can fix. A 4xx
// other than 429, a context the Web API has no page for, no engine at all and
// an answer that was read are final (false).
//
// The token is the case that matters in the field: an ST30 on 2026-12-12 had a
// second account connect from the Spotify app, the engine logged in as it and
// started a private playlist, and the lookup four seconds later found the
// engine's /token busy past the deadline. The card and the key stayed
// "Spotify" with no cover for good, since nothing asked again.
func (m *Manager) webAPIMeta(ctx context.Context, uri, base string) (cover, title string, unanswered bool) {
	parts := strings.Split(uri, ":")
	if len(parts) != 3 || parts[0] != "spotify" || parts[2] == "" {
		return "", "", false
	}
	var path string
	switch parts[1] {
	case "playlist":
		// fields keeps the answer to a few hundred bytes; without it a
		// playlist comes back with its first hundred tracks.
		path = "/playlists/" + url.PathEscape(parts[2]) + "?fields=name,images"
	case "album":
		path = "/albums/" + url.PathEscape(parts[2])
	case "track":
		path = "/tracks/" + url.PathEscape(parts[2])
	case "artist":
		path = "/artists/" + url.PathEscape(parts[2])
	default:
		return "", "", false
	}
	if !m.Ready() {
		return "", "", false
	}
	m.mu.Lock()
	quiet := m.productQuietUntil
	m.mu.Unlock()
	if time.Now().Before(quiet) {
		return "", "", true
	}
	data, err := m.spotifyWebGet(ctx, base+path)
	if err != nil {
		var limited rateLimitError
		if errors.As(err, &limited) {
			// Honour the wait Spotify asked for, for the plan read as well. The
			// plan read's own escalation (productQuietFor) is left alone.
			until := time.Now().Add(min(max(limited.after, productRateLimitMin), productRateLimitMax))
			m.mu.Lock()
			if until.After(m.productQuietUntil) {
				m.productQuietUntil = until
			}
			m.mu.Unlock()
		}
		// The URI is a public identifier, not an account detail.
		m.logger.Info("spotify: could not read a playlist's name and cover from Spotify", "uri", uri, "err", err)
		var status webStatusError
		final := errors.As(err, &status) && status.code >= 400 && status.code < 500
		return "", "", !final
	}
	type image struct {
		URL   string `json:"url"`
		Width int    `json:"width"`
	}
	var doc struct {
		Name   string  `json:"name"`
		Images []image `json:"images"`
		// A track carries its pictures on its album.
		Album struct {
			Images []image `json:"images"`
		} `json:"album"`
	}
	if json.Unmarshal(data, &doc) != nil {
		return "", "", false
	}
	images := doc.Images
	if len(images) == 0 {
		images = doc.Album.Images
	}
	// The 300 px rendition is what oEmbed hands out and plenty for a key
	// tile; a playlist with its own uploaded picture lists just one image,
	// with no width at all.
	for _, im := range images {
		if cover == "" && im.URL != "" {
			cover = im.URL
		}
		if im.Width == 300 && im.URL != "" {
			cover = im.URL
			break
		}
	}
	if !strings.HasPrefix(cover, "https://") {
		cover = ""
	}
	if doc.Name != "" || cover != "" {
		m.logger.Info("spotify: read a playlist's name and cover with the account's own access, the public lookup had no answer",
			"uri", uri, "named", doc.Name != "", "cover", cover != "")
	}
	return cover, strings.TrimSpace(doc.Name), false
}

// oembedMeta is the public half of PlaylistMeta: Spotify's oEmbed endpoint,
// which needs no token. "","" on any failure.
func (m *Manager) oembedMeta(ctx context.Context, uri, endpoint string) (cover, title string) {
	page := spotifyURItoURL(uri)
	if page == "" {
		return "", ""
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		endpoint+"?url="+url.QueryEscape(page), nil)
	if err != nil {
		return "", ""
	}
	resp, err := m.client.Do(req)
	if err != nil {
		return "", ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", ""
	}
	var od struct {
		ThumbnailURL string `json:"thumbnail_url"`
		Title        string `json:"title"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&od); err != nil {
		return "", ""
	}
	return od.ThumbnailURL, od.Title
}

// spotifyURItoURL converts spotify:playlist:ID (or album/track/artist) to its
// open.spotify.com page URL, or "" for an unrecognised URI.
func spotifyURItoURL(uri string) string {
	parts := strings.Split(uri, ":")
	if len(parts) != 3 || parts[0] != "spotify" {
		return ""
	}
	switch parts[1] {
	case "playlist", "album", "track", "artist":
		return "https://open.spotify.com/" + parts[1] + "/" + parts[2]
	}
	return ""
}

// Bitrate returns the bitrate measured from the live stream (kbit/s), or the
// configured nominal when nothing has streamed yet.
func (m *Manager) Bitrate() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.actualKbps > 0 {
		return m.actualKbps
	}
	return m.bitr
}

// Streaming reports whether a box is currently attached to the Ogg stream
// (i.e. Spotify is actively playing to the speaker). The memory guard uses
// this to avoid rebooting the box mid-playback.
func (m *Manager) Streaming() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sink != nil
}

// LastSinkAttach reports when the speaker attached the Ogg stream it holds now
// and whether it still holds one (the zero time when it never attached). The
// early signal of a pair master waiting for its partner (webui
// spotify_pair_wait.go) measures from it.
func (m *Manager) LastSinkAttach() (at time.Time, attached bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sinkAttachedAt, m.sink != nil
}

// SinkFirstAudio reports when the stream the speaker holds now opened and when
// its first audio went out; audio is the zero time while none has. attached is
// false when the speaker holds no stream.
func (m *Manager) SinkFirstAudio() (opened, audio time.Time, attached bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sinkAttachedAt, m.sinkFirstAudioAt, m.sink != nil
}

// liveNowPlaying pulls the current track straight from go-librespot's /status,
// the authoritative source, and refreshes the cache with it. The cached values
// come from pushed "metadata" events, which lag (and can be missed entirely):
// a live capture showed /spotify/info still reporting an earlier track while
// go-librespot had advanced several (#136). Pulling /status on demand keeps the
// desktop now-playing line in step with what is actually playing. Best-effort:
// returns false and leaves the cache untouched if /status is unreachable or
// carries no track, so the caller falls back to the cached values.
func (m *Manager) liveNowPlaying(ctx context.Context) (track, artist, cover string, ok bool) {
	t, a, c, state := m.liveNowPlayingState(ctx)
	return t, a, c, state == liveStatusTrack
}

// liveTrackState is what go-librespot's /status says about a loaded track. The
// distinction matters because "I could not ask" and "there is nothing loaded"
// are opposite answers to the question a preset save asks, and both used to
// arrive here as a plain false.
type liveTrackState int

const (
	// liveStatusUnknown: the engine did not answer. Trust the cache.
	liveStatusUnknown liveTrackState = iota
	// liveStatusNoTrack: the engine answered and has nothing loaded.
	liveStatusNoTrack
	// liveStatusTrack: a track is loaded and its details are live.
	liveStatusTrack
)

func (m *Manager) liveNowPlayingState(ctx context.Context) (track, artist, cover string, state liveTrackState) {
	song, state, _ := m.liveNowPlayingStatus(ctx)
	return song.track, song.artist, song.cover, state
}

// liveSong is the loaded track as /status describes it. uri and albumURI are
// "" when the engine did not name them (an engine older than album_uri).
type liveSong struct {
	track, artist, cover, uri, albumURI string
}

// liveNowPlayingStatus is liveNowPlayingState plus the song's Spotify URIs and the playlist's shuffle and
// repeat from the same /status answer, so /spotify/info reports them without
// a second engine read (#2058). modes is nil when the engine did not answer or
// its answer could not be read.
func (m *Manager) liveNowPlayingStatus(ctx context.Context) (song liveSong, state liveTrackState, modes *playModes) {
	data, err := m.apiGet(ctx, "/status")
	if err != nil {
		return song, liveStatusUnknown, nil
	}
	var st struct {
		Track *struct {
			URI           string   `json:"uri"`
			Name          string   `json:"name"`
			ArtistNames   []string `json:"artist_names"`
			AlbumCoverURL string   `json:"album_cover_url"`
			AlbumURI      string   `json:"album_uri"`
		} `json:"track"`
		playModes
	}
	if json.Unmarshal(data, &st) != nil {
		return song, liveStatusUnknown, nil
	}
	modes = &st.playModes
	if st.Track == nil || st.Track.Name == "" {
		return song, liveStatusNoTrack, modes
	}
	song = liveSong{
		track:    st.Track.Name,
		artist:   strings.Join(st.Track.ArtistNames, ", "),
		cover:    st.Track.AlbumCoverURL,
		uri:      st.Track.URI,
		albumURI: st.Track.AlbumURI,
	}
	m.mu.Lock()
	m.curName, m.curArtist, m.curCover, m.curAlbumURI = song.track, song.artist, song.cover, song.albumURI
	if st.Track.URI != "" {
		m.curTrackURI = st.Track.URI
	}
	m.noteRecallTrackLocked(song.uri, song.track, false)
	m.mu.Unlock()
	m.notifyTrack()
	m.noteResume()
	return song, liveStatusTrack, modes
}

// TrackChange is what the onTrack hook receives for each new song: the song
// itself plus the two things Recently played needs to file it without STR
// having started the playback. A session the user starts in the Spotify app
// (Connect) never passes through a preset recall, so the hook used to carry
// only track and artist and the webui dropped every such song for want of a
// card (#135; the maintainer's ST30, 2026-10-24: the engine logged track 23,
// 24, 25 while the newest Recently played entry was six days old). ContextURI
// is the playlist/album the engine announced for the song, so the webui can
// open a card for it; Cover is the album art for the no-context fallback.
type TrackChange struct {
	Track, Artist, Cover string
	// TrackURI is the song's spotify:track: URI, "" when the engine did not
	// name it.
	TrackURI string
	// ContextURI is the engine's playlist/album context as announced (not
	// normalised; a station wrapper may be present). It can be stale: the
	// engine never clears it, so after a plain-track play it may still name
	// an older playlist. See the liveStatusNoTrack note in ServeInfo.
	ContextURI string
}

// SetOnTrack registers the recently-played hook (webui.NoteRecentSpotifyTrack).
func (m *Manager) SetOnTrack(fn func(TrackChange)) {
	m.mu.Lock()
	m.onTrack = fn
	m.mu.Unlock()
}

// SetOnSinkDetach registers the hook fired when the box drops a Spotify stream
// it had been playing. The twin of streamproxy's SetOnDisconnect, which has
// given internet radio an automatic recovery for a long time while the Spotify
// audio path had none.
func (m *Manager) SetOnSinkDetach(fn func(attachedMs int64)) {
	m.mu.Lock()
	m.onSinkDetach = fn
	m.mu.Unlock()
}

// sinkDetachWorthRecovering is the shortest attachment that counts as "this was
// playing and then it stopped".
//
// The Ogg sink also detaches on every normal preset switch and around a
// hardware skip, and those attachments are short: a field bundle shows three
// detaches inside sixteen seconds around one preset press, at 7986 ms and
// 6882 ms, against 2207055 ms and 7097882 ms for the two real overnight drops
// that motivated this. Twenty seconds sits far above the flaps and far below
// anything a listener would call playing.
const sinkDetachWorthRecovering = 20 * time.Second

// notifyTrack fires onTrack when the current Spotify track changed since the
// last notification, so each song is recorded once. Called after every
// metadata/status update; the dedup on the track name keeps a repeated /status
// poll from re-recording. The callback runs outside the lock. Cheap (#135).
func (m *Manager) notifyTrack() {
	m.mu.Lock()
	cb, track := m.onTrack, m.curName
	if cb == nil || track == "" || track == m.lastNotifiedTrack {
		m.mu.Unlock()
		return
	}
	m.lastNotifiedTrack = track
	// The context is read in the same critical section as the song: the
	// will_play event that names the context lands before the song's metadata
	// (volume.go), so at this point lastContext is the context this song plays
	// from, which is what Recently played files the song under.
	tc := TrackChange{Track: track, Artist: m.curArtist, Cover: m.curCover, TrackURI: m.curTrackURI, ContextURI: m.lastContext}
	m.mu.Unlock()
	cb(tc)
}

// applyTrackMetadata takes the engine's metadata event for the track that is
// now playing: the display fields, the recall bookkeeping, and the Recently
// played notification. The first event after a recall lifts the name dedup
// once (recallTrackArmed), so the recall's card gets its first song even when
// that song has the name of the last one recorded.
func (m *Manager) applyTrackMetadata(uri, name string, artists []string, cover, albumURI string) {
	m.mu.Lock()
	m.curName = name
	m.curArtist = strings.Join(artists, ", ")
	m.curCover = cover
	m.curAlbumURI = albumURI
	if uri != "" {
		m.curTrackURI = uri
	}
	m.noteRecallTrackLocked(uri, name, true)
	if m.recallTrackArmed && name != "" {
		m.recallTrackArmed = false
		m.lastNotifiedTrack = ""
	}
	m.mu.Unlock()
	m.notifyTrack()
}

// ServeInfo answers GET /spotify/info with the live state the UI needs: whether
// Spotify is available, the measured bitrate, and the advertised device name.
func (m *Manager) ServeInfo(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	m.mu.Lock()
	track, artist, cover, context := m.curName, m.curArtist, m.curCover, m.lastContext
	trackURI, albumURI := m.curTrackURI, m.curAlbumURI
	lowDisk, lowDiskFreeKB := m.lowDisk, m.lowDiskFreeKB
	m.mu.Unlock()
	// The account is read first because the plan depends on it: with no fresh
	// plan in this engine process, the plan remembered for THIS account is
	// reported (accountplans.go), never another account's. The plan itself is
	// whatever is cached or remembered, never a fetch: this handler is polled.
	account, accountOK := m.engineUsername(r.Context())
	if accountOK {
		m.noteEngineAccount(account)
	}
	product := m.productPlan()
	// The sticky refusal is about the account logged in NOW: another account
	// of the household that Spotify refused must not put the notice on this
	// one. An engine that did not answer is judged by the account it was last
	// seen logged in as.
	refusedUser := account
	if !accountOK {
		m.mu.Lock()
		refusedUser = m.productUser
		m.mu.Unlock()
	}
	refused, refusedName := m.accountRefusedFor(refusedUser)
	// Prefer the live track from /status over the laggy cached metadata events.
	song, state, modes := m.liveNowPlayingStatus(r.Context())
	switch state {
	case liveStatusTrack:
		track, artist, cover = song.track, song.artist, song.cover
		trackURI, albumURI = song.uri, song.albumURI
	case liveStatusNoTrack:
		// The engine answered and has NOTHING loaded, so the remembered context
		// is a memory of an older session. lastContext has no clearing site at
		// all, and this field is what a preset save writes onto a key: handing it
		// out here puts the wrong playlist on the key, or collides with the key
		// that already holds it and the save is refused as "already on key N".
		//
		// Measured on a two-speaker fleet on 2026-09-26: on the speaker where
		// every track was being refused by Spotify, the engine never had a track
		// loaded, so every save captured the playlist already sitting on key 2.
		// The display keeps the cached track, which is only cosmetic; what is
		// about to be WRITTEN must not be a guess.
		context = ""
	}
	// A recall that has not yet loaded a track of its context: the song fields
	// above still describe the PREVIOUS context (cache or /status), while the
	// context already names the new one. One reply must describe one thing, so
	// report no song until the new one is known (recalldisplay.go, #1077). The
	// read above runs first on purpose: a /status that shows the new track is
	// what ends the gate.
	now := time.Now()
	m.mu.Lock()
	recallPending := m.recallDisplayPendingLocked(now)
	m.mu.Unlock()
	if recallPending {
		track, artist, cover = "", "", ""
		trackURI, albumURI = "", ""
	}
	// The same rule for the refusal fields: while a recall is switching
	// accounts they still describe the account being left (accountswitchinfo.go).
	premiumRequired, keyRefused := m.PremiumRequired(), m.AudioKeyRefused()
	if m.refusalOfDepartingAccount(now, recallPending, premiumRequired) {
		premiumRequired, keyRefused, refused, refusedName = false, false, false, ""
	}
	resp := struct {
		Ready   bool   `json:"ready"`
		Bitrate int    `json:"bitrate"`
		Name    string `json:"name"`
		Track   string `json:"track"`
		Artist  string `json:"artist"`
		Cover   string `json:"cover"`
		Context string `json:"context"` // current playlist/album URI (for saving a Spotify preset)
		// TrackURI and AlbumURI name the song above and the record its cover
		// belongs to (the show for a podcast episode), so the apps can open
		// them in Spotify. Blanked together with the song. AlbumURI is absent
		// with an engine that does not report it.
		TrackURI string `json:"trackUri,omitempty"`
		AlbumURI string `json:"albumUri,omitempty"`
		Account  string `json:"account"` // current go-librespot login (for the preset)
		// Playing says that the speaker is being fed the engine's audio right
		// now, so Account is in use here. The other speakers ask it before they
		// play a key with that account (householdspeakers.go). An agent older
		// than this leaves it out, which reads as "not known".
		Playing bool `json:"playing"`
		// AccountNames maps every account id the speaker has learned a name for
		// to that name. The apps draw a preset's account from this and print
		// NOTHING when the id is not in it, so an opaque Spotify user id never
		// reaches the screen. Empty on a speaker that has never had an answer
		// from Spotify; see internal/spotify/accountnames.go.
		AccountNames map[string]string `json:"accountNames,omitempty"`
		// PremiumRequired is true when the logged-in Spotify account is free/open,
		// which cannot do the autonomous on-demand playback a preset recall needs
		// (#45). The UI shows a "recall needs Premium" note when set.
		PremiumRequired bool `json:"premiumRequired"`
		// LowDisk is true when the box NAND is too full to start go-librespot
		// (#ST30). The UI shows "box storage full" instead of Spotify silently
		// appearing unavailable; LowDiskFreeKB is the free space at the last check.
		LowDisk       bool  `json:"lowDisk"`
		LowDiskFreeKB int64 `json:"lowDiskFreeKB"`
		// AudioKeyRefused is true when Spotify has just refused the audio key
		// for a run of tracks, which the listener experiences as a playlist
		// racing past without a note playing. The apps show what happened
		// instead of leaving the silence unexplained. The speaker's own Spotify
		// entry keeps working on the same account, so the message has to say
		// that too or it reads as "Spotify is broken".
		AudioKeyRefused bool `json:"audioKeyRefused"`
		// AccountRefused is the sticky form of AudioKeyRefused: Spotify refused
		// a whole run of audio keys for the account the engine is logged in as,
		// and that account has not played through this engine since. It stays
		// true across reboots until the account actually streams audio, which is
		// what a free account or one in Spotify's newer-DRM cohort never does
		// here (accountrefused.go). AccountRefusedName is that account's display
		// name when the speaker knows it. audioKeyRefused stays as it was, for
		// older apps.
		AccountRefused     bool   `json:"accountRefused"`
		AccountRefusedName string `json:"accountRefusedName,omitempty"`
		// BlockedAccounts lists every account the speaker knows Spotify
		// blocks, not only the one logged in now: refused on this engine, or
		// a saved login Spotify rejected (blockedaccounts.go). By id, so the
		// apps can put the account's NAME from accountNames next to it; the
		// id itself never goes on screen. Absent when nothing is blocked, and
		// on an agent older than this, which the apps read as "no badge".
		BlockedAccounts []BlockedAccount `json:"blockedAccounts,omitempty"`
		// KeySaveGate says this agent judges a Spotify key before it stores
		// it: a live save of a key no account here could play is refused
		// with 422 (internal/webui/spotifysavegate.go, #2434). The apps then
		// trust a save that went through and drop their own after-save
		// guesses, which read the account logged in now and not the one the
		// key plays with (the fallback of keyaccount.go). Always true here;
		// absent on an older agent, which the apps read as "no gate".
		KeySaveGate bool `json:"keySaveGate"`
		// GroupedRefusal is true when this speaker has just refused to be driven
		// because it is a MEMBER of a multiroom group: the firmware answers
		// SetAVTransportURI with 501 "Can't control member of group", nothing
		// plays, and the Spotify app moves playback to another speaker a few
		// seconds later. Without this the listener sees a speaker that simply
		// refuses to be used and no reason anywhere (live, 2026-10-01).
		GroupedRefusal bool `json:"groupedRefusal"`
		// CanRecall is whether a Spotify preset key on this speaker could play
		// at all: a live device session OR a persisted credential. The apps need
		// it because PremiumRequired cannot answer the question on its own. It is
		// deliberately conservative and stays false on "unknown", and "unknown"
		// is exactly a speaker that was never picked in Spotify, where a preset
		// key is equally unusable. A notice telling such a user to press their
		// saved key is wrong for the same reason it is wrong on a free account
		// (#973). Absent on an agent older than this, which the apps read as
		// "cannot tell" and treat as before.
		CanRecall bool `json:"canRecall"`
		// SavedLoginBlocked says why a speaker nobody is signed in on cannot
		// play with the logins it keeps, "free" or "refused"
		// (savedloginblocked.go). CanRecall is true there all the same, since
		// a key of such an account still tries it. Absent when a login can be
		// used, and on an older agent: the apps read that as nothing known.
		SavedLoginBlocked string `json:"savedLoginBlocked,omitempty"`
		// Product is what the speaker believes the account plan is: "premium",
		// "free", "open", or absent when it could not find out. The third state
		// is the point: premiumRequired false means EITHER a Premium account or
		// a question that went unanswered, and until this field existed a
		// diagnostic could not tell those apart. Since the plan is read by the
		// speaker itself (a token from the engine, then one call to Spotify),
		// "absent" now also covers a speaker that cannot reach out at all.
		Product string `json:"product,omitempty"`
		// Stereo says whether this speaker is half of a stereo pair and what it is
		// therefore advertising to Spotify. Present so the pair behaviour can be
		// READ rather than inferred: on its first hardware run there was no way to
		// tell a working pair advert from a no-op.
		Stereo StereoStatus `json:"stereo"`
		// PlayModes is the playlist's shuffle and repeat as the engine has them
		// now, from the same /status read as the song. The desktop app's
		// shuffle and repeat buttons show it while a Spotify playlist plays
		// (#2058). Absent when the engine did not answer, and on an agent older
		// than this, which the app reads as "no buttons".
		PlayModes *InfoPlayModes `json:"playModes,omitempty"`
		// Liked says whether the song above is in the account's Liked Songs,
		// as far as this speaker knows from its last write or read of it
		// (liked.go). Absent means not known, never "no": the phone page then
		// asks GET /api/spotify/liked once for the song.
		Liked *bool `json:"liked,omitempty"`
	}{
		Ready:              m.Ready(),
		Bitrate:            m.Bitrate(),
		Name:               m.DeviceName(),
		Track:              track,
		Artist:             artist,
		Cover:              cover,
		Context:            context,
		TrackURI:           trackURI,
		AlbumURI:           albumURI,
		Account:            account,
		Playing:            m.feedingSpeaker(now),
		AccountNames:       m.AccountNames(),
		PremiumRequired:    premiumRequired,
		CanRecall:          m.CanRecall(r.Context()),
		SavedLoginBlocked:  m.savedLoginBlocked(refusedUser),
		Product:            product,
		LowDisk:            lowDisk,
		LowDiskFreeKB:      lowDiskFreeKB,
		AudioKeyRefused:    keyRefused,
		AccountRefused:     refused,
		AccountRefusedName: refusedName,
		BlockedAccounts:    m.blockedAccounts(refusedUser),
		KeySaveGate:        true,
		GroupedRefusal:     m.GroupedRefusal(),
		Stereo:             m.StereoStatusNow(),
	}
	if modes != nil {
		resp.PlayModes = &InfoPlayModes{Shuffle: modes.Shuffle, Repeat: modes.repeat()}
	}
	if state == liveStatusTrack && !recallPending {
		resp.Liked = m.knownLiked(account)
	}
	_ = json.NewEncoder(w).Encode(resp)
}

// ServeOgg streams go-librespot's live Ogg/Vorbis passthrough output to the
// HTTP client (the box's UPnP fetch) until it disconnects. It registers as
// the single consumer; a new request replaces any previous one. No header is
// prepended: the box decodes the raw Ogg directly.
// Re-attach storm damping (#136, #113). A re-attach closer together than the
// window counts toward a storm and grows the box-re-point backoff from the base
// up to the cap; anything more spaced out is treated as a normal switch and
// clears the backoff.
const (
	spotifyStormWindow         = 20 * time.Second
	spotifyActivateBackoffBase = 5 * time.Second
	spotifyActivateBackoffMax  = 60 * time.Second
)

// attachSinkLocked makes s the box's stream and opens the books of this
// attachment in the same step: the per-attachment counters start at zero and
// the buffer-lag baseline is armed (noteStreamAttachedLocked), so the drain
// takes it on the first audio it hands s. Caller holds m.mu.
//
// One step because the drain hands s audio the moment m.mu drops. STR's
// resume collects the engine's first audio until a speaker attaches
// (pausekeep.go) and hands all of it over as soon as it sees one. ServeOgg
// used to register the sink, unlock, write its "attached" line to NAND and
// only then arm the baseline and zero the counters: the collected audio went
// out in that gap (Portable, 2026-12-04 07:25: 45 pages, 193 KB, about 4.5 s,
// before the "attached" line), was counted as delivered under the attachment
// before, and fell ahead of the baseline. The speaker played it, so its own
// clock had those seconds and the delivered side did not: the box lag of that
// attachment read 6.85 s against the usual 12 to 13 s, the playing time ran
// 5 s ahead of the room, and the next pause from STR kept a place 5 s too far
// on. The first-audio stamp was zeroed after that audio as well, so the wall
// clock fallback counted from a later write.
func (m *Manager) attachSinkLocked(s io.Writer, now time.Time) {
	m.sink = s
	m.sinkAttachedAt, m.sinkBytes, m.sinkPages = now, 0, 0
	m.sinkFirstAudioAt, m.sinkLastPageAt = time.Time{}, time.Time{}
	m.sinkSeams = 0
	m.sinkHeaders, m.sinkIdent = nil, nil
	m.noteStreamAttachedLocked()
}

func (m *Manager) ServeOgg(w http.ResponseWriter, r *http.Request) {
	if !m.Ready() {
		http.Error(w, "spotify not configured", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "audio/ogg")
	w.Header().Set("Connection", "close")
	w.WriteHeader(http.StatusOK)

	// A box that joins mid-track needs the identification/comment/setup
	// headers in front of the live pages. They are NOT sent here: which song
	// comes next is only known at its first page, and the set on record is the
	// song BEFORE when a new one is about to start. The drain sends the right
	// set with the first page it has (ensureStreamHeaders), and headerFallback
	// below the recorded one when no page comes (streamheaders.go).
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}

	done := make(chan struct{})
	cw := &closeNotifyWriter{w: w, done: done}
	// Hand the ResponseWriter back before returning, and wait for any write
	// the engine goroutine has in flight. Without this the handler can return
	// while a write is still running, which is a segfault rather than an
	// error. See the type's comment.
	defer cw.retire()
	m.mu.Lock()
	oldSink, _ := m.sink.(*closeNotifyWriter) // previous consumer, if any
	reattach := m.sink != nil                 // a consumer was already attached = box re-fetched
	// Registers the sink AND starts its per-attachment books (counters, the
	// buffer-lag baseline) in one step: the drain may hand this sink audio
	// the moment the lock drops. See attachSinkLocked.
	m.attachSinkLocked(cw, time.Now())
	hdr := m.headerPages
	// The speaker fetching the stream again is a new play intent (a resume
	// or play after the stop); see stopintent.go.
	m.noteSinkAttachedLocked(time.Now())
	sinceLast := time.Duration(0)
	if !m.lastAttachAt.IsZero() {
		sinceLast = time.Since(m.lastAttachAt)
	}
	m.lastAttachAt = time.Now()
	defer time.AfterFunc(headerFallbackAfter, func() { m.headerFallback(cw) }).Stop()
	// A re-attach STR's own re-push announced (ExpectReattach) is deliberate:
	// consume the one-shot mark and keep it out of the storm accounting.
	deliberate := time.Now().Before(m.expectReattachUntil)
	if deliberate {
		m.expectReattachUntil = time.Time{}
	}
	m.mu.Unlock()
	// Single-connection invariant: tear down the previous box connection now.
	// A box stuck in INVALID_SOURCE re-fetches the stream repeatedly; if the old
	// connections are left open they pile up and the box leaks decode/socket
	// buffers per connection until it OOMs (garbled audio then reboot, live
	// 2026-06-10). Closing the old sink makes its ServeOgg return and drop the
	// stale connection, so the box only ever holds one Ogg stream at a time.
	if oldSink != nil && oldSink != cw {
		oldSink.closeConn()
	}
	// Surface and damp a re-attach storm (the box re-fetching every few seconds,
	// the INVALID_SOURCE re-point loop heard as the song restarting). The
	// single-connection invariant above already prevents the per-connection
	// buffer pile-up that used to OOM the box; here we also back off STR's own
	// re-pointing so it stops shoving the box back into the same failing state.
	// A rapid re-attach grows the backoff (capped); a healthy, spaced-out attach
	// resets it so normal playlist switches stay responsive.
	if reattach && !deliberate && sinceLast > 0 && sinceLast < spotifyStormWindow {
		m.mu.Lock()
		if m.activateBackoff < spotifyActivateBackoffBase {
			m.activateBackoff = spotifyActivateBackoffBase
		} else {
			m.activateBackoff *= 2
			if m.activateBackoff > spotifyActivateBackoffMax {
				m.activateBackoff = spotifyActivateBackoffMax
			}
		}
		backoff := m.activateBackoff
		if t := time.Now().Add(backoff); t.After(m.suppressActivateUntil) {
			m.suppressActivateUntil = t
		}
		m.mu.Unlock()
		m.logger.Warn("spotify: rapid Ogg re-attach (INVALID_SOURCE re-point storm); backing off box re-point",
			"sinceLastMs", sinceLast.Milliseconds(), "backoff", backoff.String())
	} else if reattach && sinceLast >= spotifyStormWindow {
		// A spaced-out re-attach is normal (a deliberate playlist switch): the
		// storm has cleared, so drop the accumulated backoff.
		m.mu.Lock()
		m.activateBackoff = 0
		m.mu.Unlock()
	}
	// reattach=true means the box dropped and re-fetched the stream (the prime
	// suspect for a track appearing to restart): it then gets the cached
	// granule-0 headers again. Logged so the restart can be correlated. The
	// attachment's books were opened with the sink above; this line is only
	// the record of it (a NAND write, so never in front of them).
	m.logger.Info("spotify: box attached to Ogg stream", "remote", r.RemoteAddr, "headerBytes", len(hdr), "headerSerial", oggSerialHex(hdr), "reattach", reattach)

	// A fresh (non-reattach) attach is a clean recall start, not a storm: clear
	// any accumulated re-point backoff so the next genuine playlist switch is
	// handled promptly.
	if !reattach {
		m.mu.Lock()
		m.activateBackoff = 0
		m.mu.Unlock()
	}

	// On a FRESH attach (not a re-fetch), the box's own preset self-activation
	// can reach ServeOgg a beat BEFORE the gabbo press event flags the recall
	// (race, seen when switching from radio to a Spotify preset). Wait briefly
	// for the flag so we don't resume the old (mid) track before Play loads the
	// new shuffled one.
	if !reattach {
		for i := 0; i < 10 && !m.recalling(); i++ {
			time.Sleep(50 * time.Millisecond)
		}
	}
	// The drain pauses go-librespot while no box is attached; resume it so the
	// live stream flows to this box. Do NOT resume while a recall is driving
	// playback: Play() loads and resumes the NEW track itself, so a resume here
	// would only replay the OLD one. This covers both a fresh recall attach and a
	// same-account preset switch (reattach): the latter used to resume the previous
	// playlist's track for a few seconds until Play caught up, which the box played
	// out as audible overlap (ST30 5->4 switch, 2026-07-14). The one exception is a
	// cross-account recall: SwitchAccount restarted go-librespot and left it paused
	// in the restart gap, so on the box's re-fetch resume it or it hangs buffering
	// on a paused stream (observed: preset stuck after playing another account).
	// One more exception, in the other direction: a REAL pause pressed in the
	// SPOTIFY APP moments ago, with nothing having started playback since,
	// makes this fetch the starved box refilling after its buffer ran dry, not
	// anybody asking for music. Resuming here defeated the pause: the music
	// restarted on its own seconds after the user paused it, and the resume's
	// echo window then swallowed their next pause too (Klaus, 2026-08). Leave
	// the engine paused; a recall (a hardware preset press must still
	// attach-resume, the #45 class this resume exists for), a Connect play, or
	// the stamp's expiry lifts the gate, and with no recent pause the
	// behaviour below is exactly as before. INFO on purpose: this line is the
	// bundle marker proving the pause was respected.
	if m.connectPauseStands() && !m.recalling() {
		m.logger.Info("spotify: box re-fetched the stream right after a Spotify-app pause, leaving the engine paused", "reattach", reattach)
	} else if !m.recalling() || (reattach && m.recallRestartedRecently()) {
		rctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		// Resume WITHOUT stamping the own-command echo window: see apiPostQuiet
		// for why a stamped resume here cost the user their next pause.
		_ = m.apiPostQuiet(rctx, "/player/resume", "")
		cancel()
	}

	select {
	case <-r.Context().Done():
	case <-done:
	}
	m.mu.Lock()
	if m.sink == cw {
		m.sink = nil
	}
	m.mu.Unlock()
	m.mu.Lock()
	attachedMs := int64(0)
	if !m.sinkAttachedAt.IsZero() {
		attachedMs = time.Since(m.sinkAttachedAt).Milliseconds()
	}
	firstAudioMs := int64(-1)
	if !m.sinkFirstAudioAt.IsZero() && !m.sinkAttachedAt.IsZero() {
		firstAudioMs = m.sinkFirstAudioAt.Sub(m.sinkAttachedAt).Milliseconds()
	}
	bytes, pages, seams := m.sinkBytes, m.sinkPages, m.sinkSeams
	m.mu.Unlock()
	kbps := int64(0)
	if attachedMs > 0 {
		kbps = bytes * 8 / attachedMs
	}
	// firstAudioMs = -1 means the box was attached but never received a single
	// audio page: the silent-stream failure that used to look like success.
	// seams counts the chain seams (oggchain.go) this attachment carried.
	m.logger.Info("spotify: box detached from Ogg stream",
		"attachedMs", attachedMs, "forwardedKB", bytes/1024, "pages", pages,
		"firstAudioAfterMs", firstAudioMs, "kbps", kbps, "seams", seams)
	// Stamp the detach so the warm-recall gate can tell "streaming until a
	// moment ago" (our own URI re-push tears the sink down right before the
	// engine call) from "long idle" - lastAttachAt cannot: it ages while a
	// stable sink plays for minutes.
	m.mu.Lock()
	m.lastDetachAt = time.Now()
	pendingBitr := m.bitrPending
	onDetach := m.onSinkDetach
	m.mu.Unlock()
	// Tell the resume watchdog, but only about a drop that is neither ours nor
	// the user's. Internet radio has had this recovery for a long time; the
	// Spotify path had none, so a two-second Wi-Fi dropout at half past one in
	// the morning ended playback until somebody pressed a button (field report
	// 2026-09-09: the box let go at 01:39:08 and went to standby at 01:57).
	//
	// The gate lives here rather than in the callback because every one of
	// these exclusions is a way to turn a recovery into a recall storm:
	// recalling covers a preset switch and STR's own re-point, engineHot covers
	// the deliberate flap around a hardware press, connectPauseStands covers
	// somebody pausing in the Spotify app, and firstAudioMs < 0 means the box
	// never received a single audio page, which is a failed start rather than a
	// drop and has its own handling.
	if onDetach != nil &&
		attachedMs >= sinkDetachWorthRecovering.Milliseconds() &&
		firstAudioMs >= 0 &&
		!m.recalling() && !m.engineHot() && !m.connectPauseStands() {
		go onDetach(attachedMs)
	}
	// A bitrate change made during playback waits for exactly this moment
	// (#728). Event-driven on purpose: no standing ticker on every speaker
	// for a change that happens once in a blue moon.
	if pendingBitr {
		go m.applyPendingBitrateAfterDetach()
	}
}

// errSinkRetired is returned by a writer whose handler has gone. forward()
// treats any write error as "this box is gone", which is exactly right here.
var errSinkRetired = errors.New("spotify: the box's stream connection is gone")

// closeNotifyWriter signals done on the first failed write so ServeOgg
// returns when the box drops the connection.
//
// It also owns the lifetime of the underlying http.ResponseWriter. That
// matters more than it sounds: the pages are written by the ENGINE goroutine,
// not by the HTTP handler, and net/http hands the response's buffered writer
// back to a pool and nils its destination the moment the handler returns.
// A write arriving after that is not an error, it is a segfault, and it takes
// the whole agent down. On 2026-08-15 16:51:03 a box detached mid-track, the
// handler returned, the engine wrote one more batch, and the agent died,
// which stopped the music on all five speakers in the group at once.
type closeNotifyWriter struct {
	w    io.Writer
	done chan struct{}
	once sync.Once

	// wmu serialises writes against retirement, so a write is either
	// completely before the handler returns or refused outright. It is held
	// across the write itself on purpose: retire() has to WAIT for a write in
	// flight, not merely set a flag it might race with.
	wmu     sync.Mutex
	retired bool
}

func (c *closeNotifyWriter) Write(p []byte) (int, error) {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if c.retired {
		return 0, errSinkRetired
	}
	n, err := c.w.Write(p)
	if err != nil {
		c.once.Do(func() { close(c.done) })
	}
	return n, err
}

// retire gives the http.ResponseWriter back. It blocks until any write in
// flight has finished and refuses every write after it, so ServeOgg MUST call
// it before returning: past that point the writer belongs to net/http again
// and touching it is undefined.
func (c *closeNotifyWriter) retire() {
	c.wmu.Lock()
	c.retired = true
	c.wmu.Unlock()
	c.once.Do(func() { close(c.done) })
}

// closeConn tears the connection down from the manager side, used to enforce
// the single-connection invariant when a new box attaches. Idempotent.
func (c *closeNotifyWriter) closeConn() {
	c.once.Do(func() { close(c.done) })
}

func (c *closeNotifyWriter) Flush() {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if c.retired {
		return
	}
	if f, ok := c.w.(http.Flusher); ok {
		f.Flush()
	}
}
