package main

// savedsongs.go: the desktop side of the household's saved songs (#2686).
//
// Every speaker keeps a copy of the list (the agent's /api/saved-songs); a
// save on one speaker is handed on to the others there. The app is the master
// copy: it reads every speaker's copy, merges them with its own (package
// savedsongs, the same rules the agent applies), keeps the result in a small
// file in the user-config dir, and pushes the merged list back to every
// speaker whose copy differs. A speaker that was off when a song was saved
// catches up that way, and the list survives every speaker being off.

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/JRpersonal/streborn/savedsongs"
	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

// SavedSongsBox is one speaker the list is read from and pushed to.
type SavedSongsBox struct {
	Host string `json:"host"`
	Port int    `json:"port"`
	Name string `json:"name"`
}

// SavedSongsList is the merged list for the view.
type SavedSongsList struct {
	Songs  []savedsongs.Song `json:"songs"`
	Max    int               `json:"max"`
	WarnAt int               `json:"warnAt"`
	// Supported counts the speakers whose agent keeps the list; 0 means every
	// speaker still needs the update for it.
	Supported int `json:"supported"`
	// Unanswered names the speakers that did not answer this time.
	Unanswered []string `json:"unanswered"`
}

// savedSongsReadTimeout bounds one speaker's answer: the list is for a view on
// screen, and one sleeping speaker must not hold it back.
const savedSongsReadTimeout = 4 * time.Second

var savedSongsCacheMu sync.Mutex

// savedSongsCachePath is the app's own copy. var so a test can move it.
var savedSongsCachePath = func() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "ST Reborn", "saved-songs.json"), nil
}

func readSavedSongsCache() savedsongs.State {
	st := savedsongs.State{}
	if p, err := savedSongsCachePath(); err == nil {
		if b, err := os.ReadFile(p); err == nil {
			_ = json.Unmarshal(b, &st)
		}
	}
	return st
}

func writeSavedSongsCache(st savedsongs.State) {
	p, err := savedSongsCachePath()
	if err != nil {
		return
	}
	b, err := json.Marshal(st)
	if err != nil {
		return
	}
	if old, err := os.ReadFile(p); err == nil && bytes.Equal(old, b) {
		return
	}
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	tmp := p + ".tmp"
	if os.WriteFile(tmp, b, 0o644) == nil {
		_ = os.Rename(tmp, p)
	}
}

// savedSongsSame reports whether two copies hold the same list.
func savedSongsSame(a, b savedsongs.State) bool {
	ja, _ := json.Marshal(savedsongs.Merge(a, savedsongs.State{}))
	jb, _ := json.Marshal(savedsongs.Merge(b, savedsongs.State{}))
	return bytes.Equal(ja, jb)
}

// readSavedSongs reads one speaker's copy. ok is false when the speaker did
// not answer; supported is false when its agent has no list yet.
func (a *App) readSavedSongs(b SavedSongsBox) (st savedsongs.State, ok, supported bool) {
	resp, err := a.boxDoTimeout(b.Host, b.Port, http.MethodGet, "/api/saved-songs", "", "", savedSongsReadTimeout)
	if err != nil {
		return st, false, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(resp.Header.Get("Content-Type"), "json") {
		return st, true, false
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&st); err != nil {
		return st, true, false
	}
	return st, true, true
}

// SavedSongs reads every speaker's copy, merges them with the app's own,
// pushes the merged list to every speaker whose copy differs, and answers it.
func (a *App) SavedSongs(boxes []SavedSongsBox) (SavedSongsList, error) {
	type got struct {
		box           SavedSongsBox
		st            savedsongs.State
		ok, supported bool
	}
	res := make([]got, len(boxes))
	var wg sync.WaitGroup
	for i, b := range boxes {
		if b.Host == "" {
			continue
		}
		wg.Add(1)
		go func(i int, b SavedSongsBox) {
			defer wg.Done()
			st, ok, sup := a.readSavedSongs(b)
			res[i] = got{box: b, st: st, ok: ok, supported: sup}
		}(i, b)
	}
	wg.Wait()
	savedSongsCacheMu.Lock()
	merged := readSavedSongsCache()
	for _, r := range res {
		if r.supported {
			merged = savedsongs.Merge(merged, r.st)
		}
	}
	merged = savedsongs.Merge(merged, savedsongs.State{})
	writeSavedSongsCache(merged)
	savedSongsCacheMu.Unlock()
	out := SavedSongsList{Songs: merged.Songs, Max: savedsongs.Max, WarnAt: savedsongs.WarnAt, Unanswered: []string{}}
	if out.Songs == nil {
		out.Songs = []savedsongs.Song{}
	}
	body, _ := json.Marshal(merged)
	for _, r := range res {
		if r.box.Host == "" {
			continue
		}
		if !r.ok {
			name := r.box.Name
			if name == "" {
				name = r.box.Host
			}
			out.Unanswered = append(out.Unanswered, name)
			continue
		}
		if !r.supported {
			continue
		}
		out.Supported++
		if savedSongsSame(r.st, merged) {
			continue
		}
		wg.Add(1)
		go func(b SavedSongsBox) {
			defer wg.Done()
			resp, err := a.boxDoTimeout(b.Host, b.Port, http.MethodPut, "/api/saved-songs", "application/json", string(body), 8*time.Second)
			if err != nil {
				a.logger.Info("saved songs: a speaker did not take the merged list", "host", b.Host, "err", err)
				return
			}
			resp.Body.Close()
		}(r.box)
	}
	wg.Wait()
	return out, nil
}

// savedSongsAnswer reads the agent's answer to a save or a deletion.
func savedSongsAnswer(resp *http.Response) (map[string]any, error) {
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out)
	if resp.StatusCode == http.StatusUnprocessableEntity {
		if e, _ := out["error"].(string); e != "" {
			return out, errors.New(e)
		}
	}
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed {
		return out, errors.New("saved-songs-unsupported")
	}
	if resp.StatusCode >= 400 {
		return out, errors.New(resp.Status)
	}
	return out, nil
}

// noteSavedSongLocally keeps a change in the app's own copy at once, so the
// view shows it even before the next read of every speaker.
func noteSavedSongLocally(fn func(savedsongs.State) savedsongs.State) {
	savedSongsCacheMu.Lock()
	defer savedSongsCacheMu.Unlock()
	writeSavedSongsCache(savedsongs.Merge(fn(readSavedSongsCache()), savedsongs.State{}))
}

// SaveSong saves one song from a row of Recently played on a speaker, which
// hands it on to the others. songJSON carries artist, title, station, source
// (and for a library song url, mime, durationSec, album).
func (a *App) SaveSong(host string, port int, songJSON string) (savedsongs.Song, error) {
	resp, err := a.boxDo(host, port, http.MethodPost, "/api/saved-songs", "application/json", songJSON)
	if err != nil {
		return savedsongs.Song{}, err
	}
	out, err := savedSongsAnswer(resp)
	if err != nil {
		return savedsongs.Song{}, err
	}
	return a.keepAnsweredSong(out)
}

// SaveCurrentSong saves the song the speaker plays now (the player's thumbs
// up button). The error is "no-song-info" when there is nothing to keep,
// "spotify" on Spotify, "unsupported-source" on AUX and the like.
func (a *App) SaveCurrentSong(host string, port int) (savedsongs.Song, error) {
	resp, err := a.boxDo(host, port, http.MethodPost, "/api/saved-songs?current=1", "", "")
	if err != nil {
		return savedsongs.Song{}, err
	}
	out, err := savedSongsAnswer(resp)
	if err != nil {
		return savedsongs.Song{}, err
	}
	return a.keepAnsweredSong(out)
}

func (a *App) keepAnsweredSong(out map[string]any) (savedsongs.Song, error) {
	var song savedsongs.Song
	b, _ := json.Marshal(out["song"])
	if err := json.Unmarshal(b, &song); err != nil || song.ID == "" {
		return song, errors.New("no song in the answer")
	}
	noteSavedSongLocally(func(st savedsongs.State) savedsongs.State {
		st.Songs = append(st.Songs, song)
		return st
	})
	return song, nil
}

// DeleteSavedSong deletes one song on a speaker, which hands it on.
func (a *App) DeleteSavedSong(host string, port int, id string) error {
	at := time.Now().UnixMilli()
	noteSavedSongLocally(func(st savedsongs.State) savedsongs.State {
		st.Removed = append(st.Removed, savedsongs.Removal{ID: id, At: at})
		return st
	})
	path := "/api/saved-songs?id=" + url.QueryEscape(id) + "&at=" + strconv.FormatInt(at, 10)
	resp, err := a.boxDo(host, port, http.MethodDelete, path, "", "")
	if err != nil {
		return err
	}
	_, err = savedSongsAnswer(resp)
	return err
}

// ClearSavedSongs deletes every saved song, on a speaker that hands it on.
func (a *App) ClearSavedSongs(host string, port int) error {
	at := time.Now().UnixMilli()
	noteSavedSongLocally(func(st savedsongs.State) savedsongs.State {
		if at > st.ClearedAt {
			st.ClearedAt = at
		}
		return st
	})
	resp, err := a.boxDo(host, port, http.MethodDelete, "/api/saved-songs?all=1&at="+strconv.FormatInt(at, 10), "", "")
	if err != nil {
		return err
	}
	_, err = savedSongsAnswer(resp)
	return err
}

// ExportSavedSongsFile asks where to save the exported list (CSV or plain
// text, built by the frontend) and writes it there. "" means cancelled.
func (a *App) ExportSavedSongsFile(defaultName, content string) (string, error) {
	pattern, label := "*.txt", "Text (*.txt)"
	if strings.HasSuffix(strings.ToLower(defaultName), ".csv") {
		pattern, label = "*.csv", "CSV (*.csv)"
	}
	path, err := wailsruntime.SaveFileDialog(a.appCtx(), wailsruntime.SaveDialogOptions{
		DefaultFilename: defaultName,
		Title:           "Save the saved songs",
		Filters:         []wailsruntime.FileFilter{{DisplayName: label, Pattern: pattern}},
	})
	if err != nil || path == "" {
		return "", err
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return "", err
	}
	return path, nil
}
