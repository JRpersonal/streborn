// Package savedsongs is the logic of the household's saved songs (#2686)
// that both the speaker agent (internal/webui) and the desktop app use: the
// entry, its identity, the clean-up and the merge of two copies of the list.
//
// The merge is a plain union and needs no master to be right:
//
//   - A song's id is derived from its artist, its title and the day it was
//     saved (ID). The same song saved twice on one day, on any speaker, is the
//     same entry; the newer save moves it to the top. Saved again on another
//     day it is a new entry: it was heard again.
//   - A deletion is a note {id, at}. An entry survives only when it was saved
//     after the note, so a deletion sticks on a speaker that still has the old
//     copy, and a deliberate save after it brings the song back.
//   - "Delete all" is one time stamp (ClearedAt): everything saved before it is
//     gone everywhere, without a note per song.
package savedsongs

import (
	"crypto/sha1"
	"encoding/hex"
	"net/url"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// Max caps the list; the oldest entries drop out beyond it.
	Max = 1000
	// WarnAt is where the apps start saying the list is nearly full.
	WarnAt = 900
	// MaxRemovals bounds the deletion notes; the oldest go first.
	MaxRemovals = 1000
	// maxField bounds every text field of an entry.
	maxField = 300
	// maxURL bounds a library entry's address and the card key.
	maxURL = 2048
)

// Song is one saved song.
type Song struct {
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
	// Source is "radio", "library" or the service the song played on:
	// "spotify", "pandora", "iheart", "deezer" and so on (SourceWord).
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

// Removal is one deleted song: its id and when (Unix ms).
type Removal struct {
	ID string `json:"id"`
	At int64  `json:"at"`
}

// State is the whole list as stored, served and merged.
type State struct {
	Songs     []Song    `json:"songs"`
	Removed   []Removal `json:"removed"`
	ClearedAt int64     `json:"clearedAt,omitempty"`
}

// day is the day a song counts for, in the speaker's local time.
func day(ts int64) string {
	return time.UnixMilli(ts).Local().Format("2006-01-02")
}

// Norm folds case and runs of space so "ABBA" and "abba " are the
// same artist. The app and the phone page fold the same way to tell whether a
// row of Recently played is already saved.
func Norm(s string) string {
	return strings.Join(strings.Fields(strings.ToLower(s)), " ")
}

// ID is the entry's identity: artist, title and the day.
func ID(artist, title string, ts int64) string {
	h := sha1.Sum([]byte(Norm(artist) + "\x00" + Norm(title) + "\x00" + day(ts)))
	return hex.EncodeToString(h[:8])
}

// clip trims a text field and cuts it to a bounded length on a rune
// boundary.
func clip(s string, limit int) string {
	s = strings.TrimSpace(s)
	if len(s) <= limit {
		return s
	}
	s = s[:limit]
	for !utf8.ValidString(s) && len(s) > 0 {
		s = s[:len(s)-1]
	}
	return s
}

// Sanitise cleans one entry and reports whether it is worth keeping:
// it needs a title, and a time.
func Sanitise(e Song) (Song, bool) {
	e.Artist = clip(e.Artist, maxField)
	e.Title = clip(e.Title, maxField)
	e.Raw = clip(e.Raw, maxField)
	e.Station = clip(e.Station, maxField)
	e.CardKey = clip(e.CardKey, maxURL)
	e.Album = clip(e.Album, maxField)
	e.Speaker = clip(e.Speaker, maxField)
	e.Mime = clip(e.Mime, 100)
	e.Art = clip(e.Art, maxURL)
	if e.Source != "library" {
		e.Source = SourceWord(e.Source)
		e.URL, e.Mime, e.DurationSec = "", "", 0
	}
	e.URL = clip(e.URL, maxURL)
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
	e.ID = ID(e.Artist, e.Title, e.TS)
	return e, true
}

// SourceWord is a saved song's source as stored: a short lowercase word
// ("radio", "spotify", "pandora", "iheart", ...), "radio" for anything that is
// not one. Only "library" carries an address to play again (Sanitise).
func SourceWord(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" || len(s) > 24 {
		return "radio"
	}
	for _, r := range s {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' && r != '_' {
			return "radio"
		}
	}
	return s
}

// Merge joins two copies of the list. Entries are matched by id and
// the later save wins; deletion notes and "delete all" are joined the same
// way; then every entry saved before its deletion goes, the newest
// Max are kept, newest first.
func Merge(a, b State) State {
	out := State{ClearedAt: a.ClearedAt}
	if b.ClearedAt > out.ClearedAt {
		out.ClearedAt = b.ClearedAt
	}
	removedAt := map[string]int64{}
	for _, list := range [][]Removal{a.Removed, b.Removed} {
		for _, r := range list {
			if r.ID == "" || r.At <= out.ClearedAt {
				continue
			}
			if r.At > removedAt[r.ID] {
				removedAt[r.ID] = r.At
			}
		}
	}
	byID := map[string]Song{}
	for _, list := range [][]Song{a.Songs, b.Songs} {
		for _, e := range list {
			e, ok := Sanitise(e)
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
	out.Songs = make([]Song, 0, len(byID))
	for _, e := range byID {
		out.Songs = append(out.Songs, e)
	}
	sort.SliceStable(out.Songs, func(i, j int) bool {
		if out.Songs[i].TS != out.Songs[j].TS {
			return out.Songs[i].TS > out.Songs[j].TS
		}
		return out.Songs[i].ID < out.Songs[j].ID
	})
	if len(out.Songs) > Max {
		out.Songs = out.Songs[:Max]
	}
	out.Removed = make([]Removal, 0, len(removedAt))
	for id, at := range removedAt {
		out.Removed = append(out.Removed, Removal{ID: id, At: at})
	}
	sort.Slice(out.Removed, func(i, j int) bool {
		if out.Removed[i].At != out.Removed[j].At {
			return out.Removed[i].At > out.Removed[j].At
		}
		return out.Removed[i].ID < out.Removed[j].ID
	})
	if len(out.Removed) > MaxRemovals {
		out.Removed = out.Removed[:MaxRemovals]
	}
	return out
}
