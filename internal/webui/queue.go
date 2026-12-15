package webui

import (
	"math/rand"
	"sync"
	"time"
)

// queueItem is one entry in the DLNA library play queue: the source URL the box
// should play plus the metadata needed to push it and to know when it ends.
// URL is the original (NAS/HTTP) URL exactly as handed to /api/play; the play
// path decides direct-vs-proxy from it, so the queue stores the same value a
// single play would.
type queueItem struct {
	URL      string
	Title    string
	Art      string
	Mime     string
	Duration time.Duration // 0 when the DLNA server did not report one
	Artist   string        // "" when the media server named none
	Album    string        // "" when the media server named none
	// Size is the file size the media server listed (DIDL res@size), 0 when
	// unknown. Only used when the server streams the file without a length
	// (filerelay.go, #2563).
	Size int64
	// Skip is a track the queue steps over instead of handing it to the
	// speaker: a file on this speaker's own USB stick whose sample rate the
	// speaker cannot play (usbhires.go). It stays in the list, so the folder
	// still matches the key that holds it, and the snapshot names it.
	Skip bool
}

// repeatMode controls what the queue does at the end of a track / the list.
type repeatMode int

const (
	repeatOff repeatMode = iota // stop after the last track
	repeatAll                   // wrap to the start after the last track
	repeatOne                   // replay the current track on natural end
)

func parseRepeat(s string) repeatMode {
	switch s {
	case "all":
		return repeatAll
	case "one":
		return repeatOne
	default:
		return repeatOff
	}
}

func (m repeatMode) String() string {
	switch m {
	case repeatAll:
		return "all"
	case repeatOne:
		return "one"
	default:
		return "off"
	}
}

// playQueue is the agent-side play queue for the DLNA library: an ordered list
// the agent advances through on track end, the way the original SoundTouch
// box-side queue did, so it keeps going with the desktop app closed. All the
// index / order / shuffle / repeat math lives here and is unit-tested; the
// Server wires the actual playback and end-of-track detection around it.
//
// order is a permutation of item indices that defines playback order (identity
// for sequential, a shuffled permutation for shuffle). pos indexes into order.
type playQueue struct {
	mu      sync.Mutex
	items   []queueItem
	order   []int
	pos     int
	repeat  repeatMode
	shuffle bool
	active  bool
	rnd     *rand.Rand
}

func newPlayQueue() *playQueue {
	return &playQueue{rnd: rand.New(rand.NewSource(time.Now().UnixNano()))}
}

// load replaces the queue with items and positions it at start. With shuffle
// on, start is played first and the rest follow in random order.
//
// A NEGATIVE start means "no track was chosen": the caller just wants the
// list played. With shuffle on, that now begins on a random track instead of
// always the first one - a playlist recalled from a preset opened with the
// same track every time even in shuffle mode (#490), because the preset path
// has no chosen track and passed 0, which buildOrder then pinned to the front.
// A real user choice (tapping a track in the library) still plays that track
// first and shuffles the rest, which is what people expect there.
func (q *playQueue) load(items []queueItem, start int, shuffle bool, rep repeatMode) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.items = append([]queueItem(nil), items...)
	q.repeat = rep
	q.shuffle = shuffle
	if len(q.items) == 0 {
		q.order, q.pos, q.active = nil, 0, false
		return
	}
	if start < 0 && shuffle {
		start = q.rnd.Intn(len(q.items))
	}
	if start < 0 || start >= len(q.items) {
		start = 0
	}
	q.buildOrder(start)
	// With shuffle, buildOrder moved start to order[0]; sequential order is the
	// identity, so the chosen start sits at order[start].
	if q.shuffle {
		q.pos = 0
	} else {
		q.pos = start
	}
	q.active = true
	q.onPlayableLocked()
}

// skipAt reports whether the track at play position p is one to step over.
func (q *playQueue) skipAt(p int) bool {
	return p >= 0 && p < len(q.order) && q.items[q.order[p]].Skip
}

// onPlayableLocked moves pos forward, wrapping once, to the first track that
// is not skipped. A queue with nothing playable is not active. Caller holds
// the lock.
func (q *playQueue) onPlayableLocked() {
	if !q.active || !q.skipAt(q.pos) {
		return
	}
	for i := 1; i < len(q.order); i++ {
		p := (q.pos + i) % len(q.order)
		if !q.skipAt(p) {
			q.pos = p
			return
		}
	}
	q.active = false
}

// playable counts the tracks the queue would hand to the speaker.
func playableCount(items []queueItem) int {
	n := 0
	for _, it := range items {
		if !it.Skip {
			n++
		}
	}
	return n
}

// skippedCount is how many tracks of the loaded queue are stepped over.
func (q *playQueue) skippedCount() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.items) - playableCount(q.items)
}

// buildOrder (re)builds order so the item at index keepFirst plays next at
// order[0]. Caller holds the lock.
func (q *playQueue) buildOrder(keepFirst int) {
	n := len(q.items)
	q.order = make([]int, n)
	for i := range q.order {
		q.order[i] = i
	}
	if q.shuffle {
		q.rnd.Shuffle(n, func(i, j int) { q.order[i], q.order[j] = q.order[j], q.order[i] })
		// Move keepFirst to the front so the chosen track plays first.
		for i, v := range q.order {
			if v == keepFirst {
				q.order[0], q.order[i] = q.order[i], q.order[0]
				break
			}
		}
	}
}

func (q *playQueue) currentLocked() (queueItem, bool) {
	if !q.active || q.pos < 0 || q.pos >= len(q.order) {
		return queueItem{}, false
	}
	return q.items[q.order[q.pos]], true
}

// current returns the track that should be playing now.
func (q *playQueue) current() (queueItem, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.currentLocked()
}

// contents returns a copy of the queue's tracks in their source order (not
// the shuffled play order), the shuffle flag, and whether the queue is active.
func (q *playQueue) contents() (items []queueItem, shuffle, active bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return append([]queueItem(nil), q.items...), q.shuffle, q.active
}

// mode returns the queue's shuffle flag and repeat mode.
func (q *playQueue) mode() (shuffle bool, rep repeatMode) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.shuffle, q.repeat
}

func (q *playQueue) isActive() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.active
}

// advanceNatural moves the queue on a track that finished on its own and
// returns the next track to play. repeatOne replays the same track. At the end
// of the list, repeatAll wraps (reshuffling first when shuffle is on) and any
// other mode deactivates the queue.
func (q *playQueue) advanceNatural() (queueItem, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if !q.active {
		return queueItem{}, false
	}
	if q.repeat == repeatOne {
		return q.currentLocked()
	}
	return q.stepForwardLocked(q.repeat == repeatAll)
}

// next is a manual skip forward; unlike a natural end it ignores repeatOne.
func (q *playQueue) next() (queueItem, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if !q.active {
		return queueItem{}, false
	}
	return q.stepForwardLocked(q.repeat == repeatAll)
}

// stepForwardLocked advances pos to the next track that is not skipped. wrap
// controls whether running past the last track wraps to the front (and
// reshuffles) or stops the queue. A queue with nothing playable stops.
func (q *playQueue) stepForwardLocked(wrap bool) (queueItem, bool) {
	for i := 0; i <= 2*len(q.order); i++ {
		it, ok := q.stepOnceLocked(wrap)
		if !ok || !it.Skip {
			return it, ok
		}
	}
	q.active = false
	return queueItem{}, false
}

// stepOnceLocked advances pos by exactly one, skipped tracks included.
func (q *playQueue) stepOnceLocked(wrap bool) (queueItem, bool) {
	q.pos++
	if q.pos >= len(q.order) {
		if wrap {
			if q.shuffle {
				q.buildOrder(q.order[0]) // reshuffle; first track is arbitrary
				// buildOrder kept the previous first at front; rotate off it so a
				// wrapped lap does not always restart on the same track.
				if len(q.order) > 1 {
					q.order = append(q.order[1:], q.order[0])
				}
			}
			q.pos = 0
		} else {
			q.active = false
			q.pos = len(q.order) - 1
			return queueItem{}, false
		}
	}
	return q.currentLocked()
}

// peekNatural returns the track a natural end of the current one would play
// next, without moving the queue. A wrap in shuffle mode reshuffles first, so
// that next track is not known yet and nothing is returned.
func (q *playQueue) peekNatural() (queueItem, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if !q.active || len(q.order) == 0 {
		return queueItem{}, false
	}
	if q.repeat == repeatOne {
		return q.currentLocked()
	}
	p := q.pos
	for i := 0; i < len(q.order); i++ {
		p++
		if p >= len(q.order) {
			if q.repeat != repeatAll || q.shuffle {
				return queueItem{}, false
			}
			p = 0
		}
		if !q.skipAt(p) {
			return q.items[q.order[p]], true
		}
	}
	return queueItem{}, false
}

// setLength gives every track at url that has no length the length d, and
// reports how many it changed. A track that already has one keeps it.
func (q *playQueue) setLength(url string, d time.Duration) int {
	if url == "" || d <= 0 {
		return 0
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	n := 0
	for i := range q.items {
		if q.items[i].URL == url && q.items[i].Duration == 0 {
			q.items[i].Duration = d
			n++
		}
	}
	return n
}

// prev is a manual skip backward. At the front it wraps to the end when
// repeatAll is set, otherwise stays on the first track.
func (q *playQueue) prev() (queueItem, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if !q.active {
		return queueItem{}, false
	}
	from := q.pos
	for i := 0; i < len(q.order); i++ {
		q.pos--
		if q.pos < 0 {
			if q.repeat != repeatAll {
				// At the front: the first track that is not skipped, which is
				// at the latest the one that played.
				q.pos = 0
				for q.skipAt(q.pos) && q.pos < from {
					q.pos++
				}
				return q.currentLocked()
			}
			q.pos = len(q.order) - 1
		}
		if !q.skipAt(q.pos) {
			return q.currentLocked()
		}
	}
	q.pos = from
	return q.currentLocked()
}

// setShuffle turns shuffle on or off, keeping the current track playing. The
// not-yet-played remainder is reshuffled (on) or restored to source order (off).
func (q *playQueue) setShuffle(on bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.shuffle == on || len(q.items) == 0 {
		q.shuffle = on
		return
	}
	cur := 0
	if q.active && q.pos >= 0 && q.pos < len(q.order) {
		cur = q.order[q.pos]
	}
	q.shuffle = on
	q.buildOrder(cur)
	if !on {
		q.pos = cur // sequential order is identity, so pos == item index
	} else {
		q.pos = 0
	}
}

func (q *playQueue) setRepeat(m repeatMode) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.repeat = m
}

func (q *playQueue) clear() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.items, q.order, q.pos, q.active = nil, nil, 0, false
}

// playQueueState is a copy of everything load sets, so a queue start can put
// its freshly loaded queue back exactly as it was (the same shuffled order and
// first track) when something cleared it before the first track was handed
// over. See startQueueLocked.
type playQueueState struct {
	items   []queueItem
	order   []int
	pos     int
	repeat  repeatMode
	shuffle bool
	active  bool
}

// save returns a copy of the queue's current state.
func (q *playQueue) save() playQueueState {
	q.mu.Lock()
	defer q.mu.Unlock()
	return playQueueState{
		items:   append([]queueItem(nil), q.items...),
		order:   append([]int(nil), q.order...),
		pos:     q.pos,
		repeat:  q.repeat,
		shuffle: q.shuffle,
		active:  q.active,
	}
}

// restore puts a state taken by save back.
func (q *playQueue) restore(st playQueueState) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.items = append([]queueItem(nil), st.items...)
	q.order = append([]int(nil), st.order...)
	q.pos, q.repeat, q.shuffle, q.active = st.pos, st.repeat, st.shuffle, st.active
	q.onPlayableLocked()
}

// queueSnapshot is the JSON-friendly view of the queue for GET /api/queue and
// the desktop UI.
type queueSnapshot struct {
	Active  bool            `json:"active"`
	Pos     int             `json:"pos"` // index of the current item within Items
	Shuffle bool            `json:"shuffle"`
	Repeat  string          `json:"repeat"`
	Items   []queueSnapItem `json:"items"`
	// URL is the media server address of the track at Pos, the one this agent
	// handed the speaker last, while the queue is active. The desktop app marks
	// the Library row that plays by it: the speaker's own now-playing names the
	// previous track for seconds after a skip (#1874). Only the running track
	// carries it, so the reply every status tick reads stays small.
	URL string `json:"url,omitempty"`
	// Card is the Recently-played card key of the folder this queue plays
	// ("queue:<udn>:<container>" or "queue:slot:N"), set while the queue is
	// active. The app matches its folder card against it: the card itself only
	// carries the folder's first track, so a name or URL match lost the "now
	// playing" mark from the second track on (#1065).
	Card string `json:"card,omitempty"`
	// RecentCard is the Recently-played card the playing folder's rows are
	// filed under when it is not Card: a folder started from a key keeps
	// "queue:slot:N" as Card (it lights the key) and files its rows under
	// "queue:slot:N:<tag>", which names the folder too (#1744). The app's
	// "now playing" mark on a folder card matches on this one first.
	RecentCard string `json:"recent_card,omitempty"`
	// Slot is the key the playing folder was saved on while it played (a hold
	// on a key, or the app's hold-to-save), 0 when none. The card keeps naming
	// the folder the queue was started from, because Library and
	// Recently-played match on it, so a folder started with "Play folder" and
	// then saved never lit its new key (#1217).
	Slot int `json:"slot,omitempty"`
	// CardSlot is the key a "queue:slot:N" card names, set only while that key
	// still holds the tracks that play. The card keeps naming the key after it
	// was given another folder, and a key lit on the card alone stayed lit for
	// the old one (#1525).
	CardSlot int `json:"card_slot,omitempty"`
	// SlotChecked tells the app that Slot and CardSlot are the whole answer to
	// which key plays, so it must not light a key on the card string alone. An
	// older agent omits it, and the app then matches the card as before.
	SlotChecked bool `json:"slot_checked,omitempty"`
	// PresetRev is the preset store's write counter (presets.Store.Revision).
	// The app reads this every status tick anyway, so a change makes it
	// re-read the presets at once instead of on its slow timer (#1217).
	PresetRev uint64 `json:"preset_rev"`
	// File is the lone library file that plays while no queue does, with the
	// artist and album its start named (resumefile.go, loneFileInfo). Only on
	// GET /api/queue, never while Active, and omitted when there is none, so
	// a reader that knows nothing of it sees the answer it always saw (#1839).
	File *loneFileInfo `json:"file,omitempty"`
	// ModeSticky says Shuffle and Repeat are the sticky play mode
	// (playmode.go): the one the next queue start takes and a lone file obeys.
	// Set on GET /api/queue while no queue runs; while one runs they are its
	// own. An older agent omits it and reported the idle queue's leftovers,
	// which a client must not show as the mode in use (#2376).
	ModeSticky bool `json:"mode_sticky,omitempty"`
	// LastEnd says why the last queue ended, while nothing has played since
	// and only for an end the listener should be told about: today the
	// media server that stopped answering (#1890). Omitted otherwise.
	LastEnd *queueLastEnd `json:"lastEnd,omitempty"`
	// SkippedHiRes counts the tracks of the running folder the queue steps
	// over because they are files on this speaker's USB stick with a sample
	// rate it cannot play (usbhires.go). Omitted when there are none.
	SkippedHiRes int `json:"skippedHiRes,omitempty"`
	// USBRefused is the file on this speaker's USB stick the speaker refused
	// to decode (AUDIO_ERROR_DECODER), while it is still the play on record
	// and nothing plays. Omitted otherwise.
	USBRefused *usbDecodeRefusal `json:"usbRefused,omitempty"`
}

// queueSnapItem is one track of the snapshot. Artist and Album are what the
// media server named for the track, so a client can label the running song the
// way the Library row it came from was labelled (#1033). Both are omitted when
// unknown (a queue started by an older app, or a server that names none).
type queueSnapItem struct {
	Title  string `json:"title"`
	Art    string `json:"art,omitempty"`
	Artist string `json:"artist,omitempty"`
	Album  string `json:"album,omitempty"`
	// Skipped is a track the queue steps over (queueItem.Skip).
	Skipped bool `json:"skipped,omitempty"`
}

func (q *playQueue) snapshot() queueSnapshot {
	q.mu.Lock()
	defer q.mu.Unlock()
	snap := queueSnapshot{
		Active:  q.active,
		Shuffle: q.shuffle,
		Repeat:  q.repeat.String(),
		Pos:     -1,
	}
	snap.Items = make([]queueSnapItem, len(q.items))
	for i, it := range q.items {
		snap.Items[i] = queueSnapItem{Title: it.Title, Art: it.Art, Artist: it.Artist, Album: it.Album, Skipped: it.Skip}
		if it.Skip {
			snap.SkippedHiRes++
		}
	}
	if q.active && q.pos >= 0 && q.pos < len(q.order) {
		snap.Pos = q.order[q.pos]
		if snap.Pos >= 0 && snap.Pos < len(q.items) {
			snap.URL = q.items[snap.Pos].URL
		}
	}
	return snap
}
