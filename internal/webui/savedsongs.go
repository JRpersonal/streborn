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
// The merge (package savedsongs) is a plain union with deletion notes and
// needs no master to be right.
//
// Bounded on purpose. This is NAND on hardware that is meant to last: at most
// maxSavedSongs entries (the oldest drop out), and the file is written only
// when a save, a deletion or a merge actually changed it, never on a timer.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/JRpersonal/streborn/savedsongs"
)

// savedSongsPath is the NAND file. var so a test can point it at a temp tree.
var savedSongsPath = "/mnt/nv/streborn/saved-songs.json"

const (
	// maxSavedSongs caps the list; the oldest entries drop out beyond it.
	maxSavedSongs = savedsongs.Max
	// savedSongsWarnAt is where the app and the phone page start saying the
	// list is nearly full.
	savedSongsWarnAt = savedsongs.WarnAt
	// maxSavedSongsJSON bounds a pushed list (1000 entries of a few hundred
	// bytes each, with room to spare).
	maxSavedSongsJSON = 1 << 20
)

// SavedSong is one saved song (savedsongs.Song).
type SavedSong = savedsongs.Song

// savedSongRemoval is one deleted song (savedsongs.Removal).
type savedSongRemoval = savedsongs.Removal

// savedSongsState is the whole list (savedsongs.State).
type savedSongsState = savedsongs.State

// savedSongsMu serialises every read-modify-write of the file.
var savedSongsMu sync.Mutex

// The identity, the clean-up and the merge are shared with the desktop app
// (package savedsongs).
var (
	normSongText      = savedsongs.Norm
	savedSongID       = savedsongs.ID
	sanitiseSavedSong = savedsongs.Sanitise
	mergeSavedSongs   = savedsongs.Merge
)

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
