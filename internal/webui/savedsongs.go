package webui

// savedsongs.go: the household's list of saved songs (#2686).
//
// A listener hears a song on the radio and wants to keep it: they press the
// thumbs up key on the remote (savedsongkey.go), or a thumbs up button in the
// app or on the phone page, and the artist and title land in this list. It is
// one list for the whole household, so it lives on every speaker the way the
// favourites do: each speaker keeps a copy on its flash, a save on one speaker
// is handed on to the others, and the desktop app reads every copy, merges
// them and pushes the merged list back (PUT), so a speaker that was off
// catches up.
//
// The merge is a plain union and needs no master to be right:
//
//   - A song's id is derived from its artist, its title and the day it was
//     saved (savedSongID). The same song saved twice on one day, on any
//     speaker, is the same entry; the newer save moves it to the top. Saved
//     again on another day it is a new entry: it was heard again.
//   - A deletion is a note {id, at}. An entry survives only when it was saved
//     after the note, so a deletion sticks on a speaker that still has the old
//     copy, and a deliberate save after it brings the song back.
//   - "Delete all" is one time stamp (clearedAt): everything saved before it
//     is gone everywhere, without a note per song.
//
// Bounded on purpose. This is NAND on hardware that is meant to last: at most
// maxSavedSongs entries (the oldest drop out), and the file is written only
// when a save, a deletion or a merge actually changed it, never on a timer.

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// savedSongsPath is the NAND file. var so a test can point it at a temp tree.
var savedSongsPath = "/mnt/nv/streborn/saved-songs.json"

const (
	// maxSavedSongs caps the list; the oldest entries drop out beyond it.
	maxSavedSongs = 1000
	// savedSongsWarnAt is where the app and the phone page start saying the
	// list is nearly full.
	savedSongsWarnAt = 900
	// maxSavedSongRemovals bounds the deletion notes; the oldest go first.
	maxSavedSongRemovals = 1000
	// maxSavedSongsJSON bounds a pushed list (1000 entries of a few hundred
	// bytes each, with room to spare).
	maxSavedSongsJSON = 1 << 20
	// maxSavedSongField bounds every text field of an entry.
	maxSavedSongField = 300
	// maxSavedSongURL bounds a library entry's address.
	maxSavedSongURL = 2048
)

// SavedSong is one saved song.
type SavedSong struct {
	ID     string `json:"id"`
	Artist string `json:"artist,omitempty"`
	Title  string `json:"title"`
	// Raw is the text the song came in as (the station's StreamTitle), kept
	// so a wrong split can be read back.
	Raw string `json:"raw,omitempty"`
	// Station is the radio station or, for a library song, the folder or the
	// card it played from.
	Station string `json:"station,omitempty"`
	CardKey string `json:"cardKey,omitempty"`
	Album   string `json:"album,omitempty"`
	// Source is "radio" or "library".
	Source string `json:"source"`
	// URL, Mime and DurationSec let a library song be played again, the way a
	// library favourite does (favorites.go). Empty on a radio song.
	URL         string `json:"url,omitempty"`
	Mime        string `json:"mime,omitempty"`
	DurationSec int    `json:"durationSec,omitempty"`
	Art         string `json:"art,omitempty"`
	// Speaker is the name of the speaker it was saved on.
	Speaker string `json:"speaker,omitempty"`
	// TS is when it was saved (Unix ms).
	TS int64 `json:"ts"`
}

// savedSongRemoval is one deleted song: its id and when (Unix ms).
type savedSongRemoval struct {
	ID string `json:"id"`
	At int64  `json:"at"`
}

// savedSongsState is the whole list as stored, served and merged.
type savedSongsState struct {
	Songs     []SavedSong        `json:"songs"`
	Removed   []savedSongRemoval `json:"removed"`
	ClearedAt int64              `json:"clearedAt,omitempty"`
}

// savedSongsMu serialises every read-modify-write of the file.
var savedSongsMu sync.Mutex

// savedSongDay is the day a song counts for, in the speaker's local time.
func savedSongDay(ts int64) string {
	return time.UnixMilli(ts).Local().Format("2006-01-02")
}

// normSongText folds case and runs of space so "ABBA" and "abba " are the
// same artist. The app and the phone page fold the same way to tell whether a
// row of Recently played is already saved.
func normSongText(s string) string {
	return strings.Join(strings.Fields(strings.ToLower(s)), " ")
}

// savedSongID is the entry's identity: artist, title and the day.
func savedSongID(artist, title string, ts int64) string {
	h := sha1.Sum([]byte(normSongText(artist) + "\x00" + normSongText(title) + "\x00" + savedSongDay(ts)))
	return hex.EncodeToString(h[:8])
}

// clipSongField trims a text field and cuts it to a bounded length on a rune
// boundary.
func clipSongField(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) <= max {
		return s
	}
	s = s[:max]
	for !utf8.ValidString(s) && len(s) > 0 {
		s = s[:len(s)-1]
	}
	return s
}

// sanitiseSavedSong cleans one entry and reports whether it is worth keeping:
// it needs a title, and a time.
func sanitiseSavedSong(e SavedSong) (SavedSong, bool) {
	e.Artist = clipSongField(e.Artist, maxSavedSongField)
	e.Title = clipSongField(e.Title, maxSavedSongField)
	e.Raw = clipSongField(e.Raw, maxSavedSongField)
	e.Station = clipSongField(e.Station, maxSavedSongField)
	e.CardKey = clipSongField(e.CardKey, maxSavedSongURL)
	e.Album = clipSongField(e.Album, maxSavedSongField)
	e.Speaker = clipSongField(e.Speaker, maxSavedSongField)
	e.Mime = clipSongField(e.Mime, 100)
	e.Art = clipSongField(e.Art, maxSavedSongURL)
	if e.Source != "library" {
		e.Source = "radio"
		e.URL, e.Mime, e.DurationSec = "", "", 0
	}
	e.URL = clipSongField(e.URL, maxSavedSongURL)
	if e.URL != "" {
		if u, err := url.Parse(e.URL); err != nil || (u.Scheme != "http" && u.Scheme != "https") {
			e.URL = ""
		}
	}
	if e.DurationSec < 0 {
		e.DurationSec = 0
	}
	if e.Title == "" || e.TS <= 0 {
		return e, false
	}
	e.ID = savedSongID(e.Artist, e.Title, e.TS)
	return e, true
}

// mergeSavedSongs joins two copies of the list. Entries are matched by id and
// the later save wins; deletion notes and "delete all" are joined the same
// way; then every entry saved before its deletion goes, the newest
// maxSavedSongs are kept, newest first.
func mergeSavedSongs(a, b savedSongsState) savedSongsState {
	out := savedSongsState{ClearedAt: a.ClearedAt}
	if b.ClearedAt > out.ClearedAt {
		out.ClearedAt = b.ClearedAt
	}
	removedAt := map[string]int64{}
	for _, list := range [][]savedSongRemoval{a.Removed, b.Removed} {
		for _, r := range list {
			if r.ID == "" || r.At <= out.ClearedAt {
				continue
			}
			if r.At > removedAt[r.ID] {
				removedAt[r.ID] = r.At
			}
		}
	}
	byID := map[string]SavedSong{}
	for _, list := range [][]SavedSong{a.Songs, b.Songs} {
		for _, e := range list {
			e, ok := sanitiseSavedSong(e)
			if !ok || e.TS <= out.ClearedAt {
				continue
			}
			if at, gone := removedAt[e.ID]; gone && e.TS <= at {
				continue
			}
			if old, seen := byID[e.ID]; seen && old.TS >= e.TS {
				continue
			}
			byID[e.ID] = e
		}
	}
	out.Songs = make([]SavedSong, 0, len(byID))
	for _, e := range byID {
		out.Songs = append(out.Songs, e)
	}
	sort.SliceStable(out.Songs, func(i, j int) bool {
		if out.Songs[i].TS != out.Songs[j].TS {
			return out.Songs[i].TS > out.Songs[j].TS
		}
		return out.Songs[i].ID < out.Songs[j].ID
	})
	if len(out.Songs) > maxSavedSongs {
		out.Songs = out.Songs[:maxSavedSongs]
	}
	out.Removed = make([]savedSongRemoval, 0, len(removedAt))
	for id, at := range removedAt {
		out.Removed = append(out.Removed, savedSongRemoval{ID: id, At: at})
	}
	sort.Slice(out.Removed, func(i, j int) bool {
		if out.Removed[i].At != out.Removed[j].At {
			return out.Removed[i].At > out.Removed[j].At
		}
		return out.Removed[i].ID < out.Removed[j].ID
	})
	if len(out.Removed) > maxSavedSongRemovals {
		out.Removed = out.Removed[:maxSavedSongRemovals]
	}
	return out
}

// loadSavedSongs reads the list; missing or damaged reads as empty, because
// the list is a convenience and must never stop anything else.
func loadSavedSongs() savedSongsState {
	st := savedSongsState{}
	if b, err := os.ReadFile(savedSongsPath); err == nil {
		_ = json.Unmarshal(b, &st)
	}
	return mergeSavedSongs(st, savedSongsState{})
}

// storeSavedSongs writes st when it differs from what is on the flash, and
// reports whether it wrote. The caller holds savedSongsMu.
func storeSavedSongs(st savedSongsState) (bool, error) {
	if st.Songs == nil {
		st.Songs = []SavedSong{}
	}
	if st.Removed == nil {
		st.Removed = []savedSongRemoval{}
	}
	b, err := json.Marshal(st)
	if err != nil {
		return false, err
	}
	old, rerr := os.ReadFile(savedSongsPath)
	if rerr == nil && string(old) == string(b) {
		return false, nil
	}
	if rerr != nil && len(st.Songs) == 0 && len(st.Removed) == 0 && st.ClearedAt == 0 {
		return false, nil // nothing to keep and no file: leave the flash alone
	}
	if err := writeNANDFile(savedSongsPath, b); err != nil {
		return false, err
	}
	return true, nil
}

// changeSavedSongs applies fn to the stored list under the lock and stores
// the result when it changed.
func changeSavedSongs(fn func(savedSongsState) savedSongsState) (savedSongsState, bool, error) {
	savedSongsMu.Lock()
	defer savedSongsMu.Unlock()
	st := mergeSavedSongs(fn(loadSavedSongs()), savedSongsState{})
	written, err := storeSavedSongs(st)
	return st, written, err
}

// savedSongsAnswer is what GET and every change answer: the list, newest
// first, and the limits the clients show.
func savedSongsAnswer(st savedSongsState) map[string]any {
	songs := st.Songs
	if songs == nil {
		songs = []SavedSong{}
	}
	removed := st.Removed
	if removed == nil {
		removed = []savedSongRemoval{}
	}
	return map[string]any{
		"songs":     songs,
		"removed":   removed,
		"clearedAt": st.ClearedAt,
		"max":       maxSavedSongs,
		"warnAt":    savedSongsWarnAt,
	}
}

// errNoSongInfo is the answer when there is no artist or title to keep.
var errNoSongInfo = errors.New("no-song-info")

// saveSong stores one entry (a key press, a save button, a peer's hand-on).
// It answers the stored entry and whether it is new: false when the same song
// was already saved that day (it moves to the top).
func (s *Server) saveSong(e SavedSong) (SavedSong, bool, error) {
	if e.TS <= 0 {
		e.TS = time.Now().UnixMilli()
	}
	if e.Speaker == "" {
		e.Speaker = s.ownSpeakerName()
	}
	e, ok := sanitiseSavedSong(e)
	if !ok {
		return e, false, errNoSongInfo
	}
	isNew := true
	_, _, err := changeSavedSongs(func(st savedSongsState) savedSongsState {
		for _, old := range st.Songs {
			if old.ID == e.ID {
				isNew = false
			}
		}
		// A save after an earlier deletion of the same song brings it back:
		// the newer decision wins (mergeSavedSongs keeps it, as TS > at).
		st.Songs = append(st.Songs, e)
		return st
	})
	return e, isNew, err
}

// deleteSavedSong notes the deletion of one song at time at.
func deleteSavedSong(id string, at int64) (int, error) {
	removed := 0
	_, _, err := changeSavedSongs(func(st savedSongsState) savedSongsState {
		for _, e := range st.Songs {
			if e.ID == id && e.TS <= at {
				removed++
			}
		}
		st.Removed = append(st.Removed, savedSongRemoval{ID: id, At: at})
		return st
	})
	return removed, err
}

// clearSavedSongs deletes everything saved up to at.
func clearSavedSongs(at int64) (int, error) {
	removed := 0
	_, _, err := changeSavedSongs(func(st savedSongsState) savedSongsState {
		for _, e := range st.Songs {
			if e.TS <= at {
				removed++
			}
		}
		if at > st.ClearedAt {
			st.ClearedAt = at
		}
		return st
	})
	return removed, err
}

// handleSavedSongs serves and changes the saved songs (#2686).
//
//	GET                  -> {songs (newest first), removed, clearedAt, max, warnAt}
//	POST {song}          saves one song (a thumbs up button, or a peer's
//	                     hand-on with local=1). current=1 with no body saves
//	                     what plays now (the player's thumbs up button).
//	PUT {state}          merges a whole list in, from the desktop app (no hand-on)
//	DELETE ?id=X[&at=ms] deletes one song; DELETE ?all=1[&at=ms] deletes all
//
// Changes are LAN-only, like the favourites. Every change made here, except a
// PUT and a request with local=1, is handed on to the other STR speakers.
func (s *Server) handleSavedSongs(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		savedSongsMu.Lock()
		st := loadSavedSongs()
		savedSongsMu.Unlock()
		writeJSON(w, http.StatusOK, savedSongsAnswer(st))
		return
	case http.MethodPost, http.MethodPut, http.MethodDelete:
		if !isLocalRequest(r) {
			refuseLANOnly(w, r, "only allowed from LAN")
			return
		}
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	forward := r.URL.Query().Get("local") != "1"
	switch r.Method {
	case http.MethodPut:
		var in savedSongsState
		if !decodeJSONRequest(w, r, maxSavedSongsJSON, &in) {
			return
		}
		st, written, err := changeSavedSongs(func(st savedSongsState) savedSongsState {
			return mergeSavedSongs(st, in)
		})
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if written {
			s.logger.Info("saved songs: merged a pushed list", "count", len(st.Songs))
		}
		ans := savedSongsAnswer(st)
		ans["written"] = written
		writeJSON(w, http.StatusOK, ans)
	case http.MethodPost:
		if r.URL.Query().Get("current") == "1" {
			ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
			defer cancel()
			song, why := s.currentSavableSong(ctx)
			if why != "" {
				writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": why})
				return
			}
			s.saveSongAndAnswer(w, song, forward, "the player's thumbs up button")
			return
		}
		var in SavedSong
		if !decodeJSONRequest(w, r, 64<<10, &in) {
			return
		}
		if !forward && in.TS <= 0 {
			http.Error(w, "a handed-on song needs its time", http.StatusBadRequest)
			return
		}
		if forward {
			in.TS = 0 // a client's save is now, on this speaker's clock
			in.Speaker = ""
		}
		s.saveSongAndAnswer(w, in, forward, "a thumbs up button")
	case http.MethodDelete:
		at := time.Now().UnixMilli()
		if v, err := strconv.ParseInt(r.URL.Query().Get("at"), 10, 64); err == nil && v > 0 {
			at = v
		}
		if r.URL.Query().Get("all") == "1" {
			n, err := clearSavedSongs(at)
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			s.logger.Info("saved songs: deleted all", "removed", n, "forward", forward)
			if forward {
				s.forwardSavedSongs(http.MethodDelete, "/api/saved-songs?local=1&all=1&at="+strconv.FormatInt(at, 10), nil)
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "removed": n})
			return
		}
		id := strings.TrimSpace(r.URL.Query().Get("id"))
		if id == "" || len(id) > 64 {
			http.Error(w, "specify id or all=1", http.StatusBadRequest)
			return
		}
		n, err := deleteSavedSong(id, at)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		s.logger.Info("saved songs: deleted one", "removed", n, "forward", forward)
		if forward {
			s.forwardSavedSongs(http.MethodDelete, "/api/saved-songs?local=1&id="+url.QueryEscape(id)+"&at="+strconv.FormatInt(at, 10), nil)
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "removed": n})
	}
}

// saveSongAndAnswer stores a song, hands it on when asked, and writes the
// answer: the stored entry and whether it is new.
func (s *Server) saveSongAndAnswer(w http.ResponseWriter, in SavedSong, forward bool, who string) {
	e, isNew, err := s.saveSong(in)
	if errors.Is(err, errNoSongInfo) {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "no-song-info"})
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if forward {
		s.logger.Info("saved songs: "+who+" saved a song", "source", e.Source, "new", isNew)
		s.forwardSavedSong(e)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "song": e, "new": isNew})
}

// forwardSavedSong hands a saved song on to the other STR speakers.
func (s *Server) forwardSavedSong(e SavedSong) {
	b, err := json.Marshal(e)
	if err != nil {
		return
	}
	s.forwardSavedSongs(http.MethodPost, "/api/saved-songs?local=1", b)
}

// forwardSavedSongs hands a change on to every other STR speaker, best effort
// and off the caller's goroutine: a speaker that is off catches up when the
// desktop app next merges the lists. local=1 stops the peer from handing it on
// again.
func (s *Server) forwardSavedSongs(method, path string, body []byte) {
	if s.savedSongsForwardFn != nil {
		s.savedSongsForwardFn(method, path, body)
		return
	}
	if s.peersFn == nil {
		return
	}
	go s.forwardFavoriteChange(context.Background(), "saved song change", method, path, body)
}
