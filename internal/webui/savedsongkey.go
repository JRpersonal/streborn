package webui

// savedsongkey.go: the remote's thumbs keys keep the playing song (#2686).
//
// While radio or a song from the music library plays, a press of Thumbs up
// saves the song (artist and title) to the household's saved songs
// (savedsongs.go), and a press of Thumbs down within savedSongUndoWindow takes
// the save back, for a press that hit the wrong key. On Spotify the keys keep
// doing what they did (likekey.go: Liked Songs).
//
// The save runs IN ADDITION to whatever else the key carries: a saved group, a
// key action or a webhook still runs, the way a preset key both plays and
// fires its webhook (Jens, 2026-12-21). Only the Spotify like keeps its old
// rule and needs a key that carries nothing else, so a key bound to a group
// does not start liking songs on its own.
//
// A speaker with a display shows "SAVED" and the song, "NO SONG INFO" when the
// station sends nothing to keep, or "REMOVED" after an undo; one without a
// display stays silent and the app shows the list.
//
// The press log (savedSongsDebug) is the record of which presses reached the
// agent, and how: on the ST10 the key trace has never been measured on radio,
// and a diagnostic file then says whether thumbs presses arrive there at all.

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/JRpersonal/streborn/internal/oled"
)

// savedSongUndoWindow is how long a Thumbs down takes back the last save.
const savedSongUndoWindow = 30 * time.Second

// maxSavedSongPresses bounds the press log.
const maxSavedSongPresses = 20

// savedSongKeyState is what the keys keep between presses: the last save a
// Thumbs down may take back, and the press log for the diagnostic.
type savedSongKeyState struct {
	mu       sync.Mutex
	undoID   string
	undoAt   time.Time
	presses  []savedSongPress
	frames   int
	lastSeen time.Time
}

// savedSongPress is one thumbs press as the diagnostic shows it.
type savedSongPress struct {
	At      string `json:"at"`
	Key     string `json:"key"`
	Origin  string `json:"origin,omitempty"`
	Bound   bool   `json:"bound,omitempty"`
	Source  string `json:"source,omitempty"`
	Outcome string `json:"outcome"`
}

// ThumbsKeyPress is the press handler of a remote thumbs key, wired into the
// key handler in cmd/agent off the key reader's goroutine. up is Thumbs up;
// bound says the key also carries a group, a key action or a webhook (which
// runs as well); origin is how the press was named ("trace", "stats").
func (s *Server) ThumbsKeyPress(up, bound bool, origin string) {
	key, last := "thumbs down", &s.likeKey.lastDown
	if up {
		key, last = "thumbs up", &s.likeKey.lastUp
	}
	k := &s.likeKey
	k.mu.Lock()
	defer k.mu.Unlock()
	now := time.Now()
	if !last.IsZero() && now.Sub(*last) < likeKeyMinGap {
		s.logger.Debug(key + ": press ignored, same press reported twice")
		return
	}
	*last = now
	ctx, cancel := context.WithTimeout(context.Background(), likeKeyTimeout)
	defer cancel()
	if !bound {
		_, ref := s.setLikedLocked(ctx, up, key, key+" pressed")
		if ref == nil {
			s.noteSavedSongPress(key, origin, bound, "SPOTIFY", "spotify-like")
			return
		}
		if ref.reason != "not-playing" && ref.reason != "no-engine" {
			// Spotify plays and the like failed: that is the answer, not a
			// radio save.
			s.noteSavedSongPress(key, origin, bound, "SPOTIFY", "spotify-like-failed")
			return
		}
	}
	s.savedSongKeyLocked(ctx, up, key, origin, bound)
}

// savedSongKeyLocked saves the playing song (up) or takes the last save back
// (down). The caller holds likeKey.mu, so presses run in the order they came.
func (s *Server) savedSongKeyLocked(ctx context.Context, up bool, key, origin string, bound bool) {
	song, why := s.currentSavableSong(ctx)
	source := song.Source
	if why == "spotify" {
		// A bound key on Spotify: the binding runs, nothing is saved here.
		s.noteSavedSongPress(key, origin, bound, "SPOTIFY", "spotify")
		return
	}
	if !up {
		s.savedSongUndo(key, origin, bound, source)
		return
	}
	if why != "" {
		s.logger.Info(key+" pressed, nothing to save", "why", why)
		s.noteSavedSongPress(key, origin, bound, source, why)
		if why == "no-song-info" {
			s.showPlayModeNotice(oled.NoSongInfo())
		}
		return
	}
	e, isNew, err := s.saveSong(song)
	if err != nil {
		s.logger.Warn(key+" pressed, but the song was not saved", "err", err)
		s.noteSavedSongPress(key, origin, bound, source, "failed")
		return
	}
	s.logger.Info(key+": saved the playing song", "source", e.Source, "new", isNew)
	s.forwardSavedSong(e)
	s.savedKey.mu.Lock()
	s.savedKey.undoID, s.savedKey.undoAt = e.ID, time.Now()
	s.savedKey.mu.Unlock()
	s.noteSavedSongPress(key, origin, bound, source, "saved")
	s.showPlayModeNotice(oled.SongSaved(savedSongLabel(e)))
}

// savedSongUndo takes back the last save when it is recent enough.
func (s *Server) savedSongUndo(key, origin string, bound bool, source string) {
	s.savedKey.mu.Lock()
	id, at := s.savedKey.undoID, s.savedKey.undoAt
	if id == "" || time.Since(at) > savedSongUndoWindow {
		s.savedKey.mu.Unlock()
		s.noteSavedSongPress(key, origin, bound, source, "nothing-to-undo")
		return
	}
	s.savedKey.undoID = ""
	s.savedKey.mu.Unlock()
	now := time.Now().UnixMilli()
	if _, err := deleteSavedSong(id, now); err != nil {
		s.logger.Warn(key+" pressed, but the last save was not taken back", "err", err)
		s.noteSavedSongPress(key, origin, bound, source, "failed")
		return
	}
	s.logger.Info(key + ": took the last saved song back")
	s.forwardSavedSongs(http.MethodDelete, "/api/saved-songs?local=1&id="+url.QueryEscape(id)+"&at="+strconv.FormatInt(now, 10), nil)
	s.noteSavedSongPress(key, origin, bound, source, "undone")
	s.showPlayModeNotice(oled.SongRemoved())
}

// savedSongLabel is the one line the display shows: "Artist, Title".
func savedSongLabel(e SavedSong) string {
	if e.Artist == "" {
		return e.Title
	}
	return e.Artist + ", " + e.Title
}

// currentSavableSong is the song playing now as an entry for the list, or why
// there is none: "spotify" (the keys like on Spotify), "no-song-info" (radio
// or a file that names no song), "nothing-playing", "unsupported-source" (AUX,
// Bluetooth, TV and the like) or "speaker-unreachable".
func (s *Server) currentSavableSong(ctx context.Context) (SavedSong, string) {
	np, err := s.readBoxNow(ctx)
	if err != nil || np == nil {
		return SavedSong{}, "speaker-unreachable"
	}
	src := np.Source
	if np.IsStandby() {
		return SavedSong{Source: src}, "nothing-playing"
	}
	if np.OnSpotifyStream() {
		return SavedSong{Source: src}, "spotify"
	}
	loc := np.Location()
	s.recentMu.Lock()
	radio, queue := s.recentRadioCard, s.recentQueueCard
	s.recentMu.Unlock()
	lp := s.play.current()
	library := src == "UPNP" && loc != "" && !isOwnProxyURL(loc) &&
		(mimeFromURL(loc) != "" || queue.key != "" || (lp != nil && lp.mime != ""))
	if library {
		title := strings.TrimSpace(np.Track)
		artist := strings.TrimSpace(np.Artist)
		album := strings.TrimSpace(np.Album)
		if title == "" && lp != nil && lp.boxURL == loc {
			title, artist, album = lp.title, lp.artist, lp.album
		}
		if title == "" {
			return SavedSong{Source: src}, "no-song-info"
		}
		mime := mimeFromURL(loc)
		if mime == "" && lp != nil && lp.boxURL == loc {
			mime = lp.mime
		}
		if mime == "" {
			mime = queue.mime
		}
		station := queue.name
		if station == "" {
			station = album
		}
		return SavedSong{
			Source: "library", Artist: artist, Title: title, Album: album,
			Station: station, CardKey: queue.rowKey(), URL: loc, Mime: mime,
			DurationSec: int(np.Total / time.Second), Art: np.Art, Raw: np.Track,
		}, ""
	}
	switch src {
	case "UPNP", "LOCAL_INTERNET_RADIO", "INTERNET_RADIO", "TUNEIN", "RADIO":
	default:
		return SavedSong{Source: src}, "unsupported-source"
	}
	icy := strings.TrimSpace(s.play.icyTitle())
	if icy == "" {
		return SavedSong{Source: src}, "no-song-info"
	}
	artist, title := splitStreamTitle(icy)
	station := radio.name
	if station == "" && lp != nil {
		station = lp.title
	}
	if station == "" {
		station = np.StationName
	}
	return SavedSong{
		Source: "radio", Artist: artist, Title: title, Raw: icy,
		Station: station, CardKey: radio.key, Art: radio.art,
	}, ""
}

// NoteThumbFrame records a bare gabbo frame the key trace did not explain: on
// a speaker whose trace stays silent it is the only sign that a thumbs (or
// Back/Forward) key was pressed. Up and down cannot be told apart there, so
// nothing is saved; the diagnostic only counts it.
func (s *Server) NoteThumbFrame() {
	s.savedKey.mu.Lock()
	defer s.savedKey.mu.Unlock()
	s.savedKey.frames++
	s.savedKey.lastSeen = time.Now()
}

// noteSavedSongPress adds one press to the press log.
func (s *Server) noteSavedSongPress(key, origin string, bound bool, source, outcome string) {
	s.savedKey.mu.Lock()
	defer s.savedKey.mu.Unlock()
	s.savedKey.presses = append(s.savedKey.presses, savedSongPress{
		At: time.Now().Format(time.RFC3339), Key: key, Origin: origin, Bound: bound,
		Source: source, Outcome: outcome,
	})
	if n := len(s.savedKey.presses); n > maxSavedSongPresses {
		s.savedKey.presses = s.savedKey.presses[n-maxSavedSongPresses:]
	}
}

// SavedSongsDebug is the saved_songs section of /api/debug/state: how many
// songs the list holds, and the recent thumbs presses with how they arrived
// and what became of them.
func (s *Server) SavedSongsDebug() any {
	savedSongsMu.Lock()
	st := loadSavedSongs()
	savedSongsMu.Unlock()
	s.savedKey.mu.Lock()
	presses := append([]savedSongPress{}, s.savedKey.presses...)
	frames, last := s.savedKey.frames, s.savedKey.lastSeen
	s.savedKey.mu.Unlock()
	out := map[string]any{
		"count":        len(st.Songs),
		"removedNotes": len(st.Removed),
		"presses":      presses,
		// bareThumbFrames counts the gabbo frames the key trace did not name
		// (a thumbs key on a speaker whose trace is silent, among others).
		"bareThumbFrames": frames,
	}
	if !last.IsZero() {
		out["lastBareThumbFrame"] = last.Format(time.RFC3339)
	}
	return out
}
