package webui

import (
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/JRpersonal/streborn/internal/atomicfile"
	"github.com/JRpersonal/streborn/internal/presets"
)

// A folder key continues where it stopped (idea #1745).
//
// A key holding a music folder started it from the first track on every
// press, or from a random one with shuffle. Listening to the same album or
// audiobook a few tracks each morning meant skipping forward by hand every
// day ("das mit dem Murmeltier", in the idea's thread). The power-on resume
// of #1765 already continued a folder after the speaker was switched off and
// on, but only that: a press of the key itself still began at the top.
//
// So every folder key keeps a place: the track its folder was on when it
// stopped playing, for whatever reason (stop, standby, another key, a station,
// Spotify, the media server going away), and the play order it ran in. A press
// of the key continues there:
//
//   - at the start of that track. A position inside the track is not kept:
//     the only seek measured on the speaker is the one ~2 s after a file
//     restarted (resumefile.go), a jump right after a folder's first push is
//     not, and the folder's end watch times a track from its push;
//   - in the same shuffled order when the key plays shuffled and the folder
//     still holds the same tracks, so the tracks already heard do not come
//     again before the lap ends (GitKassi in #1745). A folder whose tracks
//     changed continues at the same track with the rest shuffled afresh; a key
//     that plays in order continues in order;
//   - only while the key still holds that folder (slotFolderTag), and only
//     when the track is still in it. A media server that moved or renamed its
//     paths is matched by the file's path, then by a title only one track
//     has. A track that is gone starts the folder as before.
//
// Playing a folder to its last track (no repeat) clears its place: the next
// press starts it from the top, as the idea's thread asked. A press while
// the key's folder plays keeps its old meaning (the speaker's key skips a
// track, folderkeypress.go; a press in the app starts it again from the top).
//
// The places live in a small NAND file next to last-play.json, rewritten only
// when a folder stops, so a place survives an agent restart.

// folderPlacesFile is the NAND file of the folder keys' places.
const folderPlacesFile = "folder-places.json"

// folderPlace is where a folder key's folder stopped.
type folderPlace struct {
	// Tag is the folder the key held (slotFolderTag); a key given another
	// folder since has no place.
	Tag string `json:"tag"`
	// URL, Title and Index name the track it stopped on, Index in the key's
	// track list.
	URL   string `json:"url"`
	Title string `json:"title,omitempty"`
	Index int    `json:"index"`
	// Tracks and Sum describe the track list the order belongs to.
	Tracks int    `json:"tracks"`
	Sum    string `json:"sum"`
	// Order is the shuffled play order as track indices, Pos the track's
	// place in it. Both left out for a folder that played in order.
	Order []int `json:"order,omitempty"`
	Pos   int   `json:"pos,omitempty"`
	// At is when the folder stopped.
	At time.Time `json:"at"`
}

// folderPlacesPath is the NAND file of the places, "" when the play record is
// not persisted either (tests, a box without a NAND path).
func (s *Server) folderPlacesPath() string {
	if s.lastPlayPath == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(s.lastPlayPath), folderPlacesFile)
}

// loadFolderPlaces reads the places back at agent start.
func (s *Server) loadFolderPlaces() {
	path := s.folderPlacesPath()
	if path == "" {
		return
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var m map[int]folderPlace
	if json.Unmarshal(b, &m) != nil {
		s.logger.Warn("folder place: the kept places could not be read, starting without them")
		return
	}
	s.placeMu.Lock()
	s.folderPlaces = m
	s.placeMu.Unlock()
}

// persistFolderPlacesLocked writes the places to NAND. The caller holds
// placeMu.
func (s *Server) persistFolderPlacesLocked() {
	path := s.folderPlacesPath()
	if path == "" {
		return
	}
	if len(s.folderPlaces) == 0 {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			s.logger.Warn("folder place: could not remove the kept places", "err", err)
		}
		return
	}
	b, err := json.Marshal(s.folderPlaces)
	if err != nil {
		return
	}
	if err := atomicfile.WriteFile(path, b, 0o644); err != nil {
		s.logger.Warn("folder place: could not keep the places on NAND", "err", err)
	}
}

// folderPlaceOf returns the place kept for key slot.
func (s *Server) folderPlaceOf(slot int) (folderPlace, bool) {
	s.placeMu.Lock()
	defer s.placeMu.Unlock()
	pl, ok := s.folderPlaces[slot]
	return pl, ok
}

// setFolderPlace keeps pl for key slot.
func (s *Server) setFolderPlace(slot int, pl folderPlace) {
	s.placeMu.Lock()
	defer s.placeMu.Unlock()
	if old, ok := s.folderPlaces[slot]; ok && sameFolderPlace(old, pl) {
		return
	}
	if s.folderPlaces == nil {
		s.folderPlaces = make(map[int]folderPlace)
	}
	s.folderPlaces[slot] = pl
	s.persistFolderPlacesLocked()
}

// clearFolderPlace forgets the place of key slot.
func (s *Server) clearFolderPlace(slot int) bool {
	s.placeMu.Lock()
	defer s.placeMu.Unlock()
	if _, ok := s.folderPlaces[slot]; !ok {
		return false
	}
	delete(s.folderPlaces, slot)
	s.persistFolderPlacesLocked()
	return true
}

// sameFolderPlace reports whether two places name the same track in the same
// order, so a stop that changed nothing does not write the NAND again.
func sameFolderPlace(a, b folderPlace) bool {
	if a.Tag != b.Tag || a.URL != b.URL || a.Index != b.Index || a.Tracks != b.Tracks ||
		a.Sum != b.Sum || a.Pos != b.Pos || len(a.Order) != len(b.Order) {
		return false
	}
	for i := range a.Order {
		if a.Order[i] != b.Order[i] {
			return false
		}
	}
	return true
}

// trackPathKey is a track's address without its host: a media server that
// answers at another address (#977) still names the same file.
func trackPathKey(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return raw
	}
	k := u.EscapedPath()
	if u.RawQuery != "" {
		k += "?" + u.RawQuery
	}
	return k
}

// folderTracksSum names a track list by its files, in order.
func folderTracksSum(items []queueItem) string {
	h := fnv.New64a()
	for _, it := range items {
		_, _ = h.Write([]byte(trackPathKey(it.URL)))
		_, _ = h.Write([]byte{0})
	}
	return fmt.Sprintf("%016x", h.Sum64())
}

// folderPlaceKey is the key the running folder belongs to, with what it
// holds, 0 when none: the key it was started from, else the key it was saved
// on while it played, else the lowest key that holds exactly its tracks (a
// folder started in the Library that a key holds is that key's folder too).
// items are the queue's tracks; the queue need not be active any more.
func (s *Server) folderPlaceKey(items []queueItem) (int, presets.Preset) {
	if s.presets == nil || len(items) == 0 {
		return 0, presets.Preset{}
	}
	s.queueMu.Lock()
	card, saved := s.queueFolder.key, s.queueSavedSlot
	s.queueMu.Unlock()
	holds := func(n int) (presets.Preset, bool) {
		if n <= 0 {
			return presets.Preset{}, false
		}
		p, ok := s.presets.Get(n)
		return p, ok && presetHoldsQueueTracks(p, items)
	}
	if n, ok := queueSlotCardNum(card); ok {
		if p, ok := holds(n); ok {
			return n, p
		}
	}
	if p, ok := holds(saved); ok {
		return saved, p
	}
	best, bestP := 0, presets.Preset{}
	for _, p := range s.presets.All() {
		if p.Slot <= 0 || (best != 0 && p.Slot >= best) {
			continue
		}
		if presetHoldsQueueTracks(p, items) {
			best, bestP = p.Slot, p
		}
	}
	return best, bestP
}

// noteFolderPlace keeps the place of the running folder for its key, called
// as the folder stops or another one replaces it. A folder that already ran
// to its end, or one on no key, keeps nothing.
func (s *Server) noteFolderPlace(why string) {
	if s.queue == nil || s.presets == nil {
		return
	}
	st := s.queue.save()
	if !st.active || st.pos < 0 || st.pos >= len(st.order) || len(st.order) != len(st.items) {
		return
	}
	slot, p := s.folderPlaceKey(st.items)
	if slot == 0 {
		return
	}
	pos := st.pos
	// The folder may have moved on to a track whose push was still under way
	// as it stopped: what played is the track on record (keepQueueForResume).
	if lp, ok := s.play.snapshot(); ok {
		cur := st.items[st.order[pos]]
		if !queueBoxURLIs(lp.boxURL, cur.URL, cur.Mime) {
			if found, ok := queuePosOfBoxURL(st, lp.boxURL); ok {
				pos = found
			}
		}
	}
	idx := st.order[pos]
	if idx < 0 || idx >= len(st.items) {
		return
	}
	it := st.items[idx]
	pl := folderPlace{Tag: slotFolderTag(p), URL: it.URL, Title: it.Title, Index: idx,
		Tracks: len(st.items), Sum: folderTracksSum(st.items), At: time.Now()}
	if st.shuffle && !identityOrder(st.order) {
		pl.Order, pl.Pos = append([]int(nil), st.order...), pos
	}
	s.setFolderPlace(slot, pl)
	s.logger.Info("folder place: kept where the key's folder stopped",
		"slot", slot, "why", why, "track", idx+1, "of", len(st.items), "shuffled", pl.Order != nil, "title", it.Title)
}

// clearFolderPlaceAtEnd forgets the place of the folder that just played to
// its end: the next press of its key starts it from the top.
func (s *Server) clearFolderPlaceAtEnd() {
	if s.queue == nil {
		return
	}
	items, _, _ := s.queue.contents()
	slot, _ := s.folderPlaceKey(items)
	if slot != 0 && s.clearFolderPlace(slot) {
		s.logger.Info("folder place: the key's folder played to its end, the next press starts it from the top", "slot", slot)
	}
}

// folderPlaceIndex finds the track a place names in the key's tracks: at its
// index, else by its address, else by its file path on a server that moved,
// else by a title only one track has.
func folderPlaceIndex(items []queueItem, pl folderPlace) (int, bool) {
	if pl.URL == "" {
		return 0, false
	}
	if pl.Index >= 0 && pl.Index < len(items) && items[pl.Index].URL == pl.URL {
		return pl.Index, true
	}
	for i, it := range items {
		if it.URL == pl.URL {
			return i, true
		}
	}
	want := trackPathKey(pl.URL)
	for i, it := range items {
		if trackPathKey(it.URL) == want {
			return i, true
		}
	}
	title := strings.TrimSpace(pl.Title)
	if title == "" {
		return 0, false
	}
	hit := -1
	for i, it := range items {
		if strings.EqualFold(strings.TrimSpace(it.Title), title) {
			if hit >= 0 {
				return 0, false
			}
			hit = i
		}
	}
	if hit < 0 {
		return 0, false
	}
	return hit, true
}

// validPlaceOrder reports whether order is a play order of n tracks.
func validPlaceOrder(order []int, n int) bool {
	if len(order) != n {
		return false
	}
	seen := make([]bool, n)
	for _, i := range order {
		if i < 0 || i >= n || seen[i] {
			return false
		}
		seen[i] = true
	}
	return true
}

// folderKeyStart is how a press of folder key slot starts its folder: start
// is the track to begin with (-1: from the top, or a random one with
// shuffle), and order, when set, is the shuffled order to continue in. why
// names the decision for the log, "" when the key has no place.
func (s *Server) folderKeyStart(slot int, p presets.Preset, items []queueItem, shuffle bool, rep repeatMode) (start int, order *playQueueState, why string) {
	pl, ok := s.folderPlaceOf(slot)
	if !ok {
		return -1, nil, ""
	}
	if pl.Tag != slotFolderTag(p) {
		s.clearFolderPlace(slot)
		return -1, nil, "the key holds another folder than the one it stopped in, starting from the top"
	}
	idx, found := folderPlaceIndex(items, pl)
	if !found {
		s.clearFolderPlace(slot)
		return -1, nil, "the track the folder stopped on is no longer in it, starting from the top"
	}
	if shuffle && pl.Order != nil && pl.Tracks == len(items) && pl.Sum == folderTracksSum(items) &&
		validPlaceOrder(pl.Order, len(items)) && pl.Pos >= 0 && pl.Pos < len(pl.Order) && pl.Order[pl.Pos] == idx {
		st := playQueueState{items: items, order: append([]int(nil), pl.Order...), pos: pl.Pos,
			repeat: rep, shuffle: true, active: true}
		return idx, &st, "continuing at the track it stopped on, in the same shuffled order"
	}
	if shuffle {
		return idx, nil, "continuing at the track it stopped on, the rest shuffled"
	}
	return idx, nil, "continuing at the track it stopped on"
}
