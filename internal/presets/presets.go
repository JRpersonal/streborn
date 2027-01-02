// Package presets reads and writes the preset configuration on the USB stick.
//
// The persistence format accepts two variants:
//
//  1. Array directly:         [{...}, {...}]
//  2. Object with "presets":  {"presets": [{...}, ...]}
//
// Field names are robust against the different wizard versions:
//
//	"slot" or "id"                 -> Slot
//	"name"                          -> Name
//	"stream_url" or "url"          -> StreamURL
//	"type"                          -> Type ("radio", "spotify", "queue", "native")
//	"art"                           -> Art (cover image URL, optional)
//	"native"                        -> Native (the box's own ContentItem, Type "native")
package presets

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/JRpersonal/streborn/internal/atomicfile"
)

// Preset describes a single preset slot.
type Preset struct {
	Slot      int    `json:"slot"`
	Name      string `json:"name"`
	StreamURL string `json:"stream_url"`
	Type      string `json:"type"`
	Art       string `json:"art,omitempty"`
	// Bitrate in kbit/s as reported by radio-browser at save time, 0 when
	// unknown. Persisted so the desktop app can show it on preset buttons
	// and in now-playing without a live lookup. Optional/additive: older
	// presets simply have 0.
	Bitrate int `json:"bitrate,omitempty"`
	// Codec is the station codec radio-browser reported at save time ("MP3",
	// "AAC", "AAC+", ...). Recalls use it to advertise the right DIDL MIME to
	// the box (audio/aac for the AAC family), because an AAC station labelled
	// with the audio/mpeg default plays silence (#252). Optional/additive:
	// presets saved before this have "" and keep the audio/mpeg default.
	Codec string `json:"codec,omitempty"`
	// Spotify presets (Type=="spotify") carry these instead of a playable
	// StreamURL: URI is the Spotify resource to play (e.g.
	// "spotify:playlist:..."), recalled via librespot, not UPnP. Account
	// is which Spotify account the preset belongs to, so several household
	// members can each save their own playlists and a tile can show whose
	// it is (a thing the Bose original never did). Both optional/additive.
	URI     string `json:"uri,omitempty"`
	Account string `json:"account,omitempty"`
	// Source labels where a preset came from when it is not a radio-browser
	// station, e.g. the DLNA/UPnP media server name for a preset saved from the
	// Library tab. Purely cosmetic: the desktop app shows it as a small "from"
	// badge on the preset. Optional/additive: radio and Spotify presets leave it
	// empty.
	Source string `json:"source,omitempty"`
	// DurationSec is the length of a single music-library track saved on a key
	// (a radio-shaped preset with Source set), as the media server reported it
	// at save time. A recall hands it to the speaker and to the end watch, so
	// the key stops showing "playing" when the song ends instead of ~20 s later
	// (#978). Optional/additive: 0 means unknown, which is what every preset
	// saved before this, and every station, carries.
	DurationSec int `json:"duration_sec,omitempty"`
	// Artist and Album are what the media server named for a single
	// music-library track saved on a key. The speaker reports neither for a
	// file it fetches itself, so a recall hands them to whoever shows the
	// running song (the phone page, the desktop app) the way a Library play
	// does (#1839). Short text, bounded where it is saved. Optional/additive:
	// empty on every other type and on keys saved before this, which show the
	// title alone.
	Artist string `json:"artist,omitempty"`
	Album  string `json:"album,omitempty"`
	// Homepage is the radio station website, kept so a preset recall can offer
	// the same "website" link as the radio search rows in Recently-played (#135).
	// Optional/additive: presets saved before this, or non-radio, leave it empty.
	Homepage string `json:"homepage,omitempty"`
	// Queue presets (Type=="queue") save a whole DLNA folder as a preset. They
	// carry no single StreamURL/URI; instead Items holds the ordered tracks and
	// Shuffle records whether the folder was saved with shuffle on, so a recall
	// (soft or hardware) restarts the same library play-queue. Both
	// optional/additive: every other preset type leaves them empty.
	Shuffle bool         `json:"shuffle,omitempty"`
	Items   []PresetItem `json:"items,omitempty"`
	// Repeat keeps a Spotify preset looping its playlist. Saved with the
	// preset and applied on every recall, because the engine remembers repeat
	// per session and a recall that does not say leaves whatever the last
	// session left: a listener who wants a playlist to run all evening had to
	// set it by hand in the Spotify app every single time (Patrick,
	// 2026-09-09). Optional/additive: every preset saved before this is false,
	// which is the behaviour those presets already had.
	Repeat bool `json:"repeat,omitempty"`
	// RepeatMode is the repeat a music-library folder key (Type "queue") was
	// saved with: "off", "all" or "one", the Library's mode at the moment of
	// "Save to key" (#2269). Set, it makes the key keep its mode: every press
	// starts the folder with Shuffle and RepeatMode as saved, whatever the
	// Library's mode is by then, so the key and its Recently-played card play
	// the same. Optional/additive: "" on every other type and on folder keys
	// saved before this, which keep following the speaker's sticky play mode.
	RepeatMode string `json:"repeat_mode,omitempty"`
	// Native is set on a preset of Type TypeNative: a station of a music
	// service the speaker's firmware plays by itself (Pandora, iHeartRadio),
	// kept as the ContentItem the speaker handed over. STR never proxies or
	// plays these; it stores the item, writes it back onto the key and asks
	// the speaker to select it. Source above carries the service's display
	// label for these, which is the cosmetic "from" badge that field already
	// is. Optional/additive: nil on every other type, and a store written
	// before it simply has none.
	Native *NativeItem `json:"native,omitempty"`
	// Folder names the media-server folder a queue preset was saved from:
	// the server's UDN and the folder's container id. The track URLs are
	// absolute and carry the server's file paths, which a server may change
	// under the key (a USB stick swapped on a router's media server: same
	// server, every path new). The folder's id lets a later heal browse the
	// folder again instead of only moving the host. Optional/additive: nil on
	// every other type and on folder keys saved before this.
	Folder *FolderRef `json:"folder,omitempty"`
	// Track names the media-server object a single library track on a key
	// was saved from: the server's UDN, the item's object id and the folder
	// it sat in. Some servers hand out file URLs that only live as long as
	// the server's session (Windows media sharing builds them around ids it
	// renumbers on every restart, #919), so the stored StreamURL dies while
	// the track has not moved. With the object id a recall whose URL no
	// longer serves can ask the server for the track's current URL instead.
	// Optional/additive: nil on every other type and on keys saved before
	// this, which keep playing their stored URL exactly as before.
	Track *TrackRef `json:"track,omitempty"`
}

// TrackRef identifies a single media-server track independently of its file
// URL (Preset.Track).
type TrackRef struct {
	// ServerUDN is the media server's UPnP UDN ("uuid:...").
	ServerUDN string `json:"server_udn,omitempty"`
	// ObjectID is the item's ContentDirectory object id on that server.
	ObjectID string `json:"object_id,omitempty"`
	// ParentID is the container the item was listed in. A server that
	// renumbered the item itself is searched there by Title.
	ParentID string `json:"parent_id,omitempty"`
	// Title is the item's title as the server gave it at save time. The
	// preset's Name may have been renamed since, so the lookup by title
	// uses this one.
	Title string `json:"title,omitempty"`
}

// FolderRef identifies a media-server folder independently of its file
// paths (Preset.Folder).
type FolderRef struct {
	// ServerUDN is the media server's UPnP UDN ("uuid:...").
	ServerUDN string `json:"server_udn,omitempty"`
	// ContainerID is the folder's ContentDirectory object id on that server.
	ContainerID string `json:"container_id,omitempty"`
}

// TypeNative is the preset type for a music-service station the speaker plays
// natively (see Preset.Native).
const TypeNative = "native"

// NativeItem is the speaker's own ContentItem for a native-service preset,
// stored verbatim (unescaped) so it can be written back onto the key and
// selected exactly as the firmware described it.
type NativeItem struct {
	// Source is the ContentItem source enum ("PANDORA", "IHEART", "DEEZER").
	Source string `json:"source"`
	// SourceAccount is the account the item belongs to on the speaker.
	SourceAccount string `json:"sourceAccount,omitempty"`
	// Location is the service's own station reference.
	Location string `json:"location"`
	// ItemType is the ContentItem type attribute ("stationurl", ...).
	ItemType string `json:"itemType,omitempty"`
	// ItemName is the name the speaker gave the item when it was stored.
	ItemName string `json:"itemName,omitempty"`
	// ContainerArt is the artwork URL the speaker reported, if any.
	ContainerArt string `json:"containerArt,omitempty"`
}

// nativeServices are the sources STR keeps as native presets, with the label
// the apps show. Only services whose client lives in the speaker firmware and
// whose account bookkeeping STR's cloud stand-in serves belong here
// (docs/streaming/us-services.md). DEEZER is one too: the speaker's own Deezer
// client plays a playlist, album or track by its Deezer id, with the login
// the speaker holds (docs/streaming/deezer.md), so a Deezer key is kept and
// written back as the speaker's own item exactly like a Pandora one.
var nativeServices = map[string]string{
	"PANDORA": "Pandora",
	"IHEART":  "iHeartRadio",
	"DEEZER":  "Deezer",
}

// NativeServiceLabel returns the display label of a native-service source and
// whether STR keeps presets of that source at all. Case-insensitive; the
// IHEARTRADIO alias is folded onto IHEART.
func NativeServiceLabel(source string) (string, bool) {
	label, ok := nativeServices[NormalizeNativeSource(source)]
	return label, ok
}

// NormalizeNativeSource upper-cases a source enum and folds known aliases.
func NormalizeNativeSource(source string) string {
	src := strings.ToUpper(strings.TrimSpace(source))
	if src == "IHEARTRADIO" {
		src = "IHEART"
	}
	return src
}

// IsNative reports whether p is a usable native-service preset: the type says
// so and the stored item names a source and a location.
func (p Preset) IsNative() bool {
	return p.Type == TypeNative && p.Native != nil &&
		p.Native.Source != "" && p.Native.Location != ""
}

// SameNativeItem reports whether two native items name the same station of
// the same service and account. Names and artwork are deliberately ignored: a
// key the user renamed must still count as the station the speaker re-states.
// An item without an account matches on service and station alone: the
// speaker's own hold-to-store record carries no account (#1101), and it must
// neither replace a key the app saved with one nor slip past the one-station-
// one-key rule.
func SameNativeItem(a, b *NativeItem) bool {
	if a == nil || b == nil {
		return false
	}
	if NormalizeNativeSource(a.Source) != NormalizeNativeSource(b.Source) || a.Location != b.Location {
		return false
	}
	if a.SourceAccount == "" || b.SourceAccount == "" {
		return true
	}
	return strings.EqualFold(a.SourceAccount, b.SourceAccount)
}

// NewNativePreset builds the preset for a native-service item on slot. name
// wins over the item's own name when set (a rename, or the name the app
// shows); Source gets the service label so every client that already shows
// the "from" badge names the service without knowing the new type. ok is
// false for a source STR does not keep or an item without a location.
func NewNativePreset(slot int, item NativeItem, name string) (Preset, bool) {
	label, ok := NativeServiceLabel(item.Source)
	if !ok || strings.TrimSpace(item.Location) == "" {
		return Preset{}, false
	}
	item.Source = NormalizeNativeSource(item.Source)
	if strings.TrimSpace(name) == "" {
		name = item.ItemName
	}
	if strings.TrimSpace(name) == "" {
		name = label
	}
	return Preset{
		Slot:   slot,
		Name:   strings.TrimSpace(name),
		Type:   TypeNative,
		Source: label,
		Art:    item.ContainerArt,
		Native: &item,
	}, true
}

// PresetItem is one track in a queue preset (Type=="queue"). It mirrors the
// agent-side queueItem fields the play path needs, so a saved folder can be
// reloaded straight into the play queue. DurationSec is the track length in
// seconds (0 when the DLNA server reported none).
type PresetItem struct {
	URL         string `json:"url"`
	Title       string `json:"title,omitempty"`
	Art         string `json:"art,omitempty"`
	Mime        string `json:"mime,omitempty"`
	DurationSec int    `json:"duration_sec,omitempty"`
	// Artist is the track's artist from the media server, so a folder recalled
	// from this preset files its songs in Recently played as "Artist - Title",
	// the same way Spotify songs are filed (#1077). Optional/additive: presets
	// saved before this carry no artist and their songs show the title alone.
	Artist string `json:"artist,omitempty"`
	// Album is the track's album from the media server, shown with the artist
	// next to the running song (#1033). Optional/additive like Artist.
	Album string `json:"album,omitempty"`
	// ObjectID is the track's ContentDirectory object id on the folder's
	// server (Preset.Folder), so a folder whose file URLs died can be matched
	// up track by track when it is browsed again (#919). Optional/additive:
	// without it the tracks are matched by title.
	ObjectID string `json:"object_id,omitempty"`
}

// MaxQueueItems bounds how many tracks a queue preset (Type=="queue") stores on
// the speaker. Saving a whole media-server library as a single preset (a 2600-
// track queue was ~777 KB in presets.json plus its .bak, ~1.5 MB together) left
// the box so tight on flash that the next agent OTA could not fit its atomic
// write and the speaker came up without the agent (2026-08-31). 1000 tracks keep
// the store well under ~300 KB while still giving a large shuffle pool; recall
// plays whatever subset is stored (presetItemsToQueue accepts any length).
const MaxQueueItems = 1000

// capQueueItems trims a preset's Items to MaxQueueItems and reports whether it
// changed anything. Only queue presets carry Items; every other type is a no-op.
func capQueueItems(p *Preset) bool {
	if len(p.Items) > MaxQueueItems {
		p.Items = p.Items[:MaxQueueItems]
		return true
	}
	return false
}

// rawPreset is the disk format helper. Accepts multiple alias fields.
type rawPreset struct {
	Slot      int          `json:"slot"`
	ID        int          `json:"id"`
	Name      string       `json:"name"`
	StreamURL string       `json:"stream_url"`
	URL       string       `json:"url"`
	Type      string       `json:"type"`
	Art       string       `json:"art"`
	Bitrate   int          `json:"bitrate"`
	Codec     string       `json:"codec"`
	URI       string       `json:"uri"`
	Account   string       `json:"account"`
	Source    string       `json:"source"`
	Duration  int          `json:"duration_sec"`
	Artist    string       `json:"artist"`
	Album     string       `json:"album"`
	Homepage  string       `json:"homepage"`
	Shuffle   bool         `json:"shuffle"`
	Repeat    bool         `json:"repeat"`
	RepeatMd  string       `json:"repeat_mode"`
	Items     []PresetItem `json:"items"`
	Native    *NativeItem  `json:"native"`
	Folder    *FolderRef   `json:"folder"`
	Track     *TrackRef    `json:"track"`
}

// rawWrapper supports the object format {"presets": [...]}.
type rawWrapper struct {
	Presets []rawPreset `json:"presets"`
}

// Store holds all presets in memory and synchronizes them with the file.
type Store struct {
	path string
	mu   sync.RWMutex
	data []Preset
	// rev counts the writes since the store was loaded. Clients poll it to
	// re-read the presets as soon as one changed, instead of on a slow timer
	// (#1217). Not persisted: a restart starts over at 0, which a client
	// takes as one more change.
	rev atomic.Uint64
	// moved is what left each key in a move since the agent started (MovedFrom).
	moved map[int]Preset
}

// Revision returns the store's write counter, bumped by every Save.
func (s *Store) Revision() uint64 { return s.rev.Load() }

// New creates an empty Store without a persistence path.
func New() *Store { return &Store{} }

// Load reads presets.json from path. A primary that is MISSING, ZERO BYTES, or
// unparseable is recovered from the durable backup (presets.json.bak, written on
// every non-empty save), and the primary is rewritten from it: this brings back a
// preset store that a power-cut truncated to 0 bytes (the overnight-standby data
// loss) instead of coming up empty. A genuinely empty preset set (an explicit
// clear, stored as {"presets":null}) is honored, NOT treated as loss. With no
// usable primary and no backup, an empty Store is returned (first boot). A parse
// error with no backup returns an empty Store plus the error so the caller
// decides whether to crash or continue.
func Load(path string) (*Store, error) {
	s := &Store{path: path}
	b, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return s, fmt.Errorf("read presets: %w", err)
	}
	// A non-empty, parseable primary is authoritative (an explicit empty set
	// parses fine and is kept as-is).
	if len(b) > 0 {
		if data, perr := parse(b); perr == nil {
			s.data = data
			s.healOverCap()
			return s, nil
		}
		// Primary present but corrupt: fall through to the backup.
	}
	// Primary missing / 0 bytes / corrupt: recover from the durable backup.
	if bb, berr := os.ReadFile(path + ".bak"); berr == nil && len(bb) > 0 {
		if data, perr := parse(bb); perr == nil && len(data) > 0 {
			s.data = data
			// Restore the primary durably so the box is whole again and
			// GET /api/presets stops returning empty. healOverCap's re-save
			// (below) does the write when it trims; otherwise restore here.
			if !s.healOverCap() {
				_ = atomicfile.WriteFile(path, bb, 0o644)
			}
			return s, nil
		}
	}
	if len(b) > 0 {
		return s, fmt.Errorf("parse presets: unknown format in %s", path)
	}
	return s, nil
}

// parse decodes presets in either supported layout. A bare array [ ... ] and the
// wrapper object {"presets":[ ... ]} are both accepted; {"presets":null} and []
// decode to an empty (but valid) set. Malformed JSON returns an error.
func parse(b []byte) ([]Preset, error) {
	trimmed := bytes.TrimSpace(b)
	if len(trimmed) == 0 {
		return nil, nil
	}
	switch trimmed[0] {
	case '[':
		var arr []rawPreset
		if err := json.Unmarshal(b, &arr); err != nil {
			return nil, err
		}
		return normalize(arr), nil
	case '{':
		var wrap rawWrapper
		if err := json.Unmarshal(b, &wrap); err != nil {
			return nil, err
		}
		return normalize(wrap.Presets), nil
	}
	return nil, fmt.Errorf("unknown format")
}

// normalize converts rawPreset into Preset, with alias resolution.
func normalize(in []rawPreset) []Preset {
	out := make([]Preset, 0, len(in))
	for _, p := range in {
		slot := p.Slot
		if slot == 0 {
			slot = p.ID
		}
		stream := p.StreamURL
		if stream == "" {
			stream = p.URL
		}
		typ := p.Type
		if typ == "" {
			typ = "radio"
		}
		out = append(out, Preset{
			Slot:        slot,
			Name:        p.Name,
			StreamURL:   stream,
			Type:        typ,
			Art:         p.Art,
			Bitrate:     p.Bitrate,
			Codec:       p.Codec,
			URI:         p.URI,
			Account:     p.Account,
			Source:      p.Source,
			DurationSec: p.Duration,
			Artist:      p.Artist,
			Album:       p.Album,
			Homepage:    p.Homepage,
			Shuffle:     p.Shuffle,
			Repeat:      p.Repeat,
			RepeatMode:  p.RepeatMd,
			Items:       p.Items,
			Native:      p.Native,
			Folder:      p.Folder,
			Track:       p.Track,
		})
	}
	return out
}

// healOverCap trims any queue preset that exceeds MaxQueueItems (a store written
// before the cap existed, e.g. a whole-library queue preset) and, when it trimmed
// anything, rewrites presets.json + .bak so the speaker reclaims the flash on the
// next agent start. Returns whether it actually wrote. Called from Load before the
// Store is shared, so it needs no lock; pathless-safe (a Store with no path keeps
// the trimmed data in memory and reports false).
func (s *Store) healOverCap() bool {
	changed := false
	for i := range s.data {
		if capQueueItems(&s.data[i]) {
			changed = true
		}
	}
	if changed && s.path != "" {
		_ = s.Save()
		return true
	}
	return false
}

// All returns a copy of all presets.
func (s *Store) All() []Preset {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Preset, len(s.data))
	copy(out, s.data)
	return out
}

// Get returns the preset for the given slot.
func (s *Store) Get(slot int) (Preset, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, p := range s.data {
		if p.Slot == slot {
			return p, true
		}
	}
	return Preset{}, false
}

// SetSlot adds a preset or replaces the existing one for the same slot.
// Persists immediately. A queue preset is trimmed to MaxQueueItems here so the
// cap is enforced on every write path (the HTTP save, the copy-presets flow, any
// future client), not only in the frontend.
func (s *Store) SetSlot(p Preset) error {
	capQueueItems(&p)
	s.mu.Lock()
	replaced := false
	for i, existing := range s.data {
		if existing.Slot == p.Slot {
			s.data[i] = p
			replaced = true
			break
		}
	}
	if !replaced {
		s.data = append(s.data, p)
	}
	s.mu.Unlock()
	return s.Save()
}

// SetSlots adds or replaces SEVERAL slots and persists them in a SINGLE write.
// Slots not named in ps are left exactly as they are.
//
// It exists because a whole-set write (the box-to-box preset transfer) used to
// be a loop of SetSlot calls, i.e. one presets.json + presets.json.bak rewrite
// per slot: six rewrites of the same file on the speaker's NAND for one user
// action. It is also the only way the transfer can be all-or-nothing, because a
// per-slot loop leaves a half-written store behind when a later slot is
// refused.
func (s *Store) SetSlots(ps []Preset) error {
	for i := range ps {
		capQueueItems(&ps[i])
	}
	s.mu.Lock()
	for _, p := range ps {
		replaced := false
		for i, existing := range s.data {
			if existing.Slot == p.Slot {
				s.data[i] = p
				replaced = true
				break
			}
		}
		if !replaced {
			s.data = append(s.data, p)
		}
	}
	s.mu.Unlock()
	return s.Save()
}

// MoveSlot puts p on p.Slot and clears the key it came from, in a SINGLE
// persisted write. Used by the preset move (the user accepting the offer the
// already-on-another-key refusal makes), where the two halves must not be two
// writes: a remove that lands and a write that does not would leave the station
// on NEITHER key, which is exactly the preset loss the refusal exists to
// prevent (#836).
func (s *Store) MoveSlot(from int, p Preset) error {
	capQueueItems(&p)
	s.mu.Lock()
	out := make([]Preset, 0, len(s.data)+1)
	placed := false
	for _, existing := range s.data {
		switch existing.Slot {
		case from:
			continue // the key the station is leaving
		case p.Slot:
			out = append(out, p)
			placed = true
		default:
			out = append(out, existing)
		}
	}
	if !placed {
		out = append(out, p)
	}
	s.data = out
	if s.moved == nil {
		s.moved = map[int]Preset{}
	}
	s.moved[from] = p
	s.mu.Unlock()
	return s.Save()
}

// MovedFrom returns the preset that left key slot in a move, on the key it is
// on now. Playback started before the move keeps naming the old key in its
// address (/stream/<slot>), so whoever serves or lights that key asks here once
// the key is empty. ok is false while the key holds something, and once the
// preset is no longer on the key it moved to. Kept in memory only: no playback
// outlives the agent's restart with the speaker.
func (s *Store) MovedFrom(slot int) (Preset, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	was, ok := s.moved[slot]
	if !ok {
		return Preset{}, false
	}
	var now Preset
	for _, p := range s.data {
		if p.Slot == slot {
			return Preset{}, false
		}
		if p.Slot == was.Slot {
			now = p
		}
	}
	if now.Slot == 0 || now.Type != was.Type || now.StreamURL != was.StreamURL || now.URI != was.URI {
		return Preset{}, false
	}
	return now, true
}

// SwapSlots exchanges the presets on keys a and b in a SINGLE persisted write.
// When a key is empty the other one's preset moves over and leaves it empty.
// Used by a held hardware key whose item already sits on another key: the two
// halves must be one write for the same reason as MoveSlot, so an interrupted
// swap never leaves either preset on no key at all (#836).
func (s *Store) SwapSlots(a, b int) error {
	if a == b {
		return nil
	}
	s.mu.Lock()
	out := make([]Preset, 0, len(s.data))
	was := map[int]Preset{}
	for _, existing := range s.data {
		from := existing.Slot
		switch from {
		case a:
			existing.Slot = b
		case b:
			existing.Slot = a
		}
		if existing.Slot != from {
			was[from] = existing
		}
		out = append(out, existing)
	}
	s.data = out
	if len(was) == 1 {
		// One key was empty, so this is a move: see MovedFrom.
		if s.moved == nil {
			s.moved = map[int]Preset{}
		}
		for from, p := range was {
			s.moved[from] = p
		}
	}
	s.mu.Unlock()
	return s.Save()
}

// RemoveSlot removes the preset for the given slot.
func (s *Store) RemoveSlot(slot int) error {
	s.mu.Lock()
	out := make([]Preset, 0, len(s.data))
	for _, p := range s.data {
		if p.Slot != slot {
			out = append(out, p)
		}
	}
	s.data = out
	s.mu.Unlock()
	return s.Save()
}

// Save writes the presets back in the object format ({"presets":[...]}).
// That is also the format the wizard writes, so both are compatible.
func (s *Store) Save() error {
	// Every caller changed the in-memory set before it got here, so the
	// revision moves even when the write below fails: what clients read is
	// the memory, not the file.
	s.rev.Add(1)
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.path == "" {
		return fmt.Errorf("Store has no path")
	}
	wrapper := struct {
		Presets []Preset `json:"presets"`
	}{Presets: s.data}
	b, err := json.MarshalIndent(wrapper, "", "  ")
	if err != nil {
		return fmt.Errorf("serialize presets: %w", err)
	}
	// Durable write (fsync + rename): a plain write+rename left presets.json at 0
	// bytes after a speaker's overnight standby power-cut, wiping every preset.
	if err := atomicfile.WriteFile(s.path, b, 0o644); err != nil {
		return fmt.Errorf("write presets: %w", err)
	}
	// Keep a durable backup of the last NON-EMPTY preset set so a primary that is
	// ever lost can be recovered on the next load (see Load). Never back up an
	// empty set: a stray empty save must not erase the safety net.
	if len(s.data) > 0 {
		_ = atomicfile.WriteFile(s.path+".bak", b, 0o644)
	}
	return nil
}
