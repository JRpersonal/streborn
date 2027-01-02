package webui

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/JRpersonal/streborn/internal/boxcli"
	"github.com/JRpersonal/streborn/internal/presets"
)

// Holding a hardware preset key while STR's own stream plays (#1217).
//
// Everything STR plays itself reaches the speaker as a UPnP push: the Spotify
// stream, a single music-library file, a library folder's queue. The firmware
// refuses its own hold-to-store for a UPnP push (a white double blink) and
// never asks marge to keep anything, so the speaker-side keeper in
// cmd/agent/holdstore.go is never reached. The agent therefore spots the hold
// itself (cmd/agent/holdsave.go) and asks here to store what plays, through
// the very same save paths the app's "save what plays" uses: the queue
// preset the folder save builds, and the per-slot PUT with all of its rules
// (Spotify account stamping on a live save, shuffle and repeat carried over,
// a library song's learned length, the one-station-one-key refusal of #836,
// and the box registration that makes the key fire).

// HoldSaved is what a hold on a preset key stored.
type HoldSaved struct {
	Slot int
	// Kind is spotify, queue or library, and for a station the speaker plays
	// by itself stream or native.
	Kind string
	Name string
	// Unchanged is true when the key already held exactly this, so nothing
	// was written.
	Unchanged bool
	// SwappedWith is the key the item already sat on when the hold swapped
	// the two keys instead of refusing; 0 for a plain save. SwappedName is
	// what that key holds now, "" when it became empty.
	SwappedWith int
	SwappedName string
}

// HoldSaveError is a save the preset rules refused, with the code the app's
// save paths answer with (already-on-slot, spotify-uri-unplayable, ...).
type HoldSaveError struct {
	Status int
	Code   string
	// OtherSlot and OtherName name the key the item already sits on, for
	// already-on-slot.
	OtherSlot int
	OtherName string
	Message   string
}

func (e *HoldSaveError) Error() string {
	if e.Code == "already-on-slot" {
		return fmt.Sprintf("%q is already on key %d", e.OtherName, e.OtherSlot)
	}
	if e.Message != "" {
		return fmt.Sprintf("%s (%s)", e.Code, e.Message)
	}
	return fmt.Sprintf("%s (status %d)", e.Code, e.Status)
}

var (
	// ErrHoldNotUPnP: the speaker plays something of its own (a native
	// station, Bluetooth, AUX, standby). Its own hold-to-store handles that.
	ErrHoldNotUPnP = errors.New("the speaker is not playing a UPnP push")
	// ErrHoldUnknownStream: a UPnP push STR cannot name (another app's
	// stream, or a play STR no longer remembers).
	ErrHoldUnknownStream = errors.New("the speaker plays a stream STR did not start or no longer knows")
)

// holdSaveUA marks the internal PUT in the "preset write accepted" line, so a
// bundle shows which writes came from a held key.
const holdSaveUA = "STR speaker key hold"

// HoldSaveLive stores what STR plays right now on slot. It reads the
// speaker's now-playing first: only a UPnP push qualifies, and the location
// decides between Spotify, a folder queue and a single library file.
func (s *Server) HoldSaveLive(ctx context.Context, slot int) (HoldSaved, error) {
	if s.presets == nil {
		return HoldSaved{}, errors.New("presets store not initialized")
	}
	// A held key is a hardware key: row 2 (#1110) is reached by a double
	// press, never by a hold.
	if !presets.IsBoxSlot(slot) {
		return HoldSaved{}, fmt.Errorf("invalid slot %d", slot)
	}
	src, loc, ok := s.boxNowPlaying(ctx)
	if !ok {
		return HoldSaved{}, errors.New("the speaker's now-playing could not be read")
	}
	if !strings.EqualFold(strings.TrimSpace(src), "UPNP") {
		return HoldSaved{}, fmt.Errorf("%w (source %s)", ErrHoldNotUPnP, src)
	}
	// Spotify first: its location is unambiguous, and a queue that was
	// still marked active underneath must not win over what is audible.
	if looksLikeSpotifyStreamURL(loc) {
		uri := ""
		if s.spotifyContext != nil {
			uri = normalizeSpotifyURI(s.spotifyContext())
		}
		if uri == "" {
			uri = legacySpotifyURI(loc)
		}
		if uri == "" {
			return HoldSaved{}, &HoldSaveError{Code: "spotify-context-unknown",
				Message: "Spotify plays, but the engine names no playlist, album or track"}
		}
		// "Spotify" is the placeholder the per-slot save replaces with the
		// playlist's own title, exactly as for the app's save.
		p := presets.Preset{Slot: slot, Name: "Spotify", Type: "spotify", URI: uri}
		// The live repeat and shuffle ride along, so a key that already holds
		// this playlist without the mode it now plays in takes the mode on a
		// hold (#2532: a key saved before keys kept their repeat could never
		// get it). Upgrade-only, like the save itself: a mode that is off or
		// cannot be read never clears one the key has.
		p.Repeat, p.Shuffle = s.liveSpotifyModes(ctx)
		return s.holdSaveOrSwap(ctx, p, "spotify", true)
	}
	if q, ok := s.LiveQueuePreset(slot); ok {
		if cur, have := s.presets.Get(slot); have && cur.Type == "queue" &&
			samePresetItems(cur, q) && cur.Name == q.Name && cur.Source == q.Source {
			s.NoteQueueSavedSlot(slot)
			return HoldSaved{Slot: slot, Kind: "queue", Name: cur.Name, Unchanged: true}, nil
		}
		// One folder, one key (#1695). A held hardware key is an explicit
		// "put it HERE", so, as for a station (holdSaveOrSwap), the folder
		// comes over from the key it sat on and that key gets what this one
		// had, instead of a second copy.
		if other, dup := s.folderOnOtherSlot(q, slot); dup {
			saved, err := s.holdSwapKeys(ctx, slot, other.Slot, "queue")
			if err == nil {
				s.NoteQueueSavedSlot(slot)
			}
			return saved, err
		}
		if err := s.storeQueuePreset(ctx, q); err != nil {
			return HoldSaved{}, err
		}
		// The folder keeps its own card (Library and Recently-played match on
		// it); the key it now sits on is recorded beside it, so the key lights
		// up as playing (#1217).
		s.NoteQueueSavedSlot(slot)
		s.logger.Info("queue preset save: stored the playing folder on a key",
			"slot", q.Slot, "name", q.Name, "source", q.Source, "tracks", len(q.Items),
			"shuffle", q.Shuffle, "from", "speaker key hold")
		return HoldSaved{Slot: slot, Kind: "queue", Name: q.Name}, nil
	}
	if p, ok := s.liveLibraryFilePreset(slot, loc); ok {
		return s.holdSaveOrSwap(ctx, p, "library", false)
	}
	return HoldSaved{}, ErrHoldUnknownStream
}

// holdSaveOrSwap saves p through the per-slot PUT, and when the preset rules
// refuse it because the item already sits on another key, swaps the two keys
// instead: the held key gets the item, the other key gets what the held key
// had (or ends up empty). A held key is an explicit "put it HERE", and users
// expect the item to come over rather than a refusal. The app keeps its
// refusal, which offers the move itself. Nothing is ever deleted, so the
// loss-free promise of #836 holds.
func (s *Server) holdSaveOrSwap(ctx context.Context, p presets.Preset, kind string, live bool) (HoldSaved, error) {
	saved, err := s.holdSaveThroughPut(ctx, p, kind, live)
	var refusal *HoldSaveError
	if !errors.As(err, &refusal) || refusal.Code != "already-on-slot" ||
		!presets.ValidSlot(refusal.OtherSlot) || refusal.OtherSlot == p.Slot {
		return saved, err
	}
	return s.holdSwapKeys(ctx, p.Slot, refusal.OtherSlot, kind)
}

// holdSwapKeys exchanges the presets on keys slot and other in one store
// write and brings the speaker's own keys along.
func (s *Server) holdSwapKeys(ctx context.Context, slot, other int, kind string) (HoldSaved, error) {
	item, ok := s.presets.Get(other)
	if !ok {
		return HoldSaved{}, fmt.Errorf("key %d no longer holds the item", other)
	}
	old, hadOld := s.presets.Get(slot)
	if err := s.presets.SwapSlots(slot, other); err != nil {
		return HoldSaved{}, err
	}
	item.Slot = slot
	old.Slot = other
	oldName := ""
	if hadOld {
		oldName = old.Name
	}
	swapFrom := "speaker-key"
	if kind == swapKindApp {
		swapFrom = "app"
	}
	// Same forensic rule as every other accepted write (#758).
	s.logger.Info("preset swap accepted",
		"slot", slot, "now", item.Name, "otherSlot", other, "otherNow", oldName,
		"type", item.Type, "from", swapFrom)
	s.noteKeyMoved(other, slot, hadOld)
	// A hold of either key that STR had refused is settled by this.
	s.clearHeldRefusal(slot)
	s.clearHeldRefusal(other)
	if !hadOld {
		// Same as the move: the tombstone keeps a trailing presetsUpdated
		// from resurfacing the emptied key as a foreign entry.
		s.forgetBoxPreset(other)
	}
	if s.boxHost != "" {
		boxCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		// The item goes onto its new key first, so it is never absent from
		// the speaker's own list.
		if err := s.writeStorePresetToBox(boxCtx, item); err != nil {
			s.logger.Warn("box preset sync failed", "slot", slot, "err", err)
		}
		if hadOld {
			if err := s.writeStorePresetToBox(boxCtx, old); err != nil {
				s.logger.Warn("box preset sync failed", "slot", other, "err", err)
			}
		} else if presets.IsBoxSlot(other) {
			// A row-2 key (7..12) was never on the speaker, nothing to remove.
			if err := boxcli.RemovePreset(boxCtx, s.boxHost, other); err != nil {
				s.logger.Warn("preset swap: box-side RemovePreset failed", "slot", other, "err", err)
			}
		}
		cancel()
	}
	return HoldSaved{Slot: slot, Kind: kind, Name: item.Name, SwappedWith: other, SwappedName: oldName}, nil
}

// liveLibraryFilePreset is the single library song STR handed the speaker
// directly, as the preset the app's library save stores (#1065): the file's
// own URL, title and art, and the media server's name when STR knows the
// server. The length is filled by the per-slot save from what the play
// learned (#978). ok is false unless the speaker plays exactly that file.
func (s *Server) liveLibraryFilePreset(slot int, loc string) (presets.Preset, bool) {
	lp := s.play.current()
	if lp == nil || lp.fromBox || lp.mime == "" || !isPlainHTTPURL(lp.boxURL) {
		return presets.Preset{}, false
	}
	// A radio station pushed through the stream proxy carries a MIME too when
	// its codec is AAC (#252), but it is no library file: the hold then stored
	// the agent's own raw proxy as a song from "Music library" (#1467).
	if isOwnProxyURL(lp.boxURL) {
		return presets.Preset{}, false
	}
	if strings.TrimSpace(loc) != lp.boxURL {
		return presets.Preset{}, false
	}
	// The key keeps the file's own address, also when the speaker fetched it
	// through the agent's relay (filerelay.go): a press asks its server again.
	fileURL := fileRelayOrigin(lp.boxURL)
	source := s.libraryServerNameFor(fileURL)
	if source == "" {
		source = holdLibraryFallbackSource
	}
	name := strings.TrimSpace(lp.title)
	if name == "" {
		name = libraryFileNameFromURL(fileURL)
	}
	return presets.Preset{
		Slot:      slot,
		Name:      name,
		StreamURL: fileURL,
		Type:      "radio",
		Art:       lp.art,
		Source:    source,
	}, true
}

// holdLibraryFallbackSource names the server of a held library song when no
// registered media server matches its host. A library-song key needs a
// non-empty Source: that is what makes a press hand the file to the speaker
// directly (libraryFileMime) instead of through the radio proxy, which cannot
// play a finite file (#139).
const holdLibraryFallbackSource = "Music library"

// libraryFileNameFromURL is the last path element, for a file played without
// a title.
func libraryFileNameFromURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "(track)"
	}
	p := strings.TrimSuffix(u.Path, "/")
	if i := strings.LastIndex(p, "/"); i >= 0 {
		p = p[i+1:]
	}
	if un, err := url.PathUnescape(p); err == nil {
		p = un
	}
	if p == "" {
		return "(track)"
	}
	return p
}

// libraryServerNameFor names the registered media server a file URL lives
// on, matched by host, "" when none matches.
func (s *Server) libraryServerNameFor(fileURL string) string {
	if s.mediaServers == nil {
		return ""
	}
	fu, err := url.Parse(fileURL)
	if err != nil || fu.Hostname() == "" {
		return ""
	}
	for _, reg := range s.mediaServers.List() {
		lu, err := url.Parse(reg.Location)
		if err != nil {
			continue
		}
		if strings.EqualFold(lu.Hostname(), fu.Hostname()) {
			return reg.Name
		}
	}
	return ""
}

// samePresetItems reports whether two queue presets carry the same tracks in
// the same order, with the same mode (a key keeps its mode, #2269).
func samePresetItems(a, b presets.Preset) bool {
	if len(a.Items) != len(b.Items) || a.Shuffle != b.Shuffle ||
		normalizeKeyRepeatMode(a.RepeatMode) != normalizeKeyRepeatMode(b.RepeatMode) {
		return false
	}
	for i := range a.Items {
		if a.Items[i].URL != b.Items[i].URL {
			return false
		}
	}
	return true
}

// holdSaveThroughPut runs p through the per-slot PUT service in process, so a
// hold obeys every rule an app save does without a second copy of them.
func (s *Server) holdSaveThroughPut(ctx context.Context, p presets.Preset, kind string, live bool) (HoldSaved, error) {
	return s.saveThroughPut(ctx, p, kind, live, holdSaveUA, "speaker-key")
}

// saveThroughPut is holdSaveThroughPut for any caller: ua and remote are what
// the PUT logs and decides its display notice on. It calls the PUT's service
// (savePresetSlot) directly and maps its refusal onto HoldSaveError.
func (s *Server) saveThroughPut(ctx context.Context, p presets.Preset, kind string, live bool, ua, remote string) (HoldSaved, error) {
	if cur, have := s.presets.Get(p.Slot); have && holdSaveSameItem(cur, p) {
		return HoldSaved{Slot: p.Slot, Kind: kind, Name: cur.Name, Unchanged: true}, nil
	}
	saved, ref := s.savePresetSlot(ctx, presetSaveRequest{
		Slot: p.Slot, Preset: p, Live: live, UserAgent: ua, RemoteAddr: remote,
	})
	if ref != nil {
		return HoldSaved{}, holdSaveErrorFrom(ref)
	}
	if saved.Name == "" {
		saved.Name = p.Name
	}
	return HoldSaved{Slot: p.Slot, Kind: kind, Name: saved.Name}, nil
}

// holdSaveErrorFrom maps a preset refusal onto the error the hold and
// save-what-plays callers branch on. A JSON refusal carries its code and the
// other key; a plain-text one (the 500s) becomes save-failed with the text
// as the message, the way the old body parse read it.
func holdSaveErrorFrom(ref *presetRefusal) *HoldSaveError {
	if ref.Code == "" {
		return &HoldSaveError{Status: ref.Status, Code: "save-failed", Message: strings.TrimSpace(ref.Error)}
	}
	return &HoldSaveError{Status: ref.Status, Code: ref.Code,
		OtherSlot: ref.Slot, OtherName: ref.Name, Message: ref.Error}
}

// holdSaveSameItem reports whether the key already holds the item a hold
// would store, so a repeated hold is no write: same Spotify context, or same
// library file.
func holdSaveSameItem(cur, p presets.Preset) bool {
	if cur.Type != p.Type {
		return false
	}
	if p.Type == "spotify" {
		// A mode the save asks for that the key lacks is a change (#2532);
		// one the key has and the save does not ask for stays, as in the
		// save itself (presetsave.go carries modes upgrade-only).
		return p.URI != "" && cur.URI == p.URI &&
			(!p.Repeat || cur.Repeat) && (!p.Shuffle || cur.Shuffle)
	}
	return p.StreamURL != "" && cur.StreamURL == p.StreamURL
}

// liveSpotifyModes reads whether the Spotify engine plays on repeat and on
// shuffle right now. A reader that is not wired or does not answer reads as
// off.
func (s *Server) liveSpotifyModes(ctx context.Context) (repeat, shuffle bool) {
	c, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if s.spotifyRepeat != nil {
		repeat = s.spotifyRepeat(c)
	}
	if s.spotifyShuffle != nil {
		shuffle = s.spotifyShuffle(c)
	}
	return repeat, shuffle
}

// boxNowPlaying reads the speaker's active source and the location it plays
// (entity-decoded). ok is false for an unreadable speaker and for a document
// with no source attribute at all.
func (s *Server) boxNowPlaying(ctx context.Context) (source, location string, ok bool) {
	c, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	np, err := s.readBoxNow(c)
	if err != nil || np.Source == "" {
		return "", "", false
	}
	return np.Source, np.Location(), true
}

// boxNowPlayingDoc fetches the speaker's :8090/now_playing document verbatim,
// for the readers that parse the ContentItem themselves (the save-playing
// and native-service paths).
func (s *Server) boxNowPlayingDoc(ctx context.Context) ([]byte, error) {
	c, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	np, err := s.readBoxNow(c)
	if err != nil {
		return nil, err
	}
	return np.Raw, nil
}

// SetHoldSaveTestFn wires the switch behind POST /api/debug/hold-save-test.
func (s *Server) SetHoldSaveTestFn(fn func(on bool, d time.Duration) time.Time) {
	s.holdSaveTestFn = fn
}

// handleHoldSaveTest answers POST /api/debug/hold-save-test
// {"acceptAppKeys":true,"minutes":10}. While it is on, a preset key sent over
// the speaker's own :8090/key counts for the hold-to-save as a physical one
// does, so the path can be verified without a hand on the speaker. Test only:
// it lives in RAM, switches itself off after the given minutes (at most 30)
// and is gone after a restart. Like every test harness it sits behind the
// developer switch (devtools.go) and only answers a request from the LAN.
func (s *Server) handleHoldSaveTest(w http.ResponseWriter, r *http.Request) {
	if !s.requireDevTools(w, r) {
		return
	}
	if !requireMethod(w, r, http.MethodPost) {
		return
	}
	if !isLocalRequest(r) {
		refuseLANOnly(w, r, "debug only from LAN")
		return
	}
	if s.holdSaveTestFn == nil {
		http.Error(w, "hold-to-save is not wired", http.StatusServiceUnavailable)
		return
	}
	var req struct {
		AcceptAppKeys bool `json:"acceptAppKeys"`
		Minutes       int  `json:"minutes"`
	}
	if !decodeJSONRequest(w, r, 1024, &req) {
		return
	}
	if req.Minutes <= 0 {
		req.Minutes = 10
	}
	if req.Minutes > 30 {
		req.Minutes = 30
	}
	until := s.holdSaveTestFn(req.AcceptAppKeys, time.Duration(req.Minutes)*time.Minute)
	s.logger.Info("hold-to-save: test switch for keys sent over the speaker's API",
		"acceptAppKeys", req.AcceptAppKeys, "until", until.Format(time.RFC3339), "from", r.RemoteAddr)
	out := map[string]any{"acceptAppKeys": req.AcceptAppKeys}
	if req.AcceptAppKeys {
		out["until"] = until.Format(time.RFC3339)
	}
	writeJSON(w, http.StatusOK, out)
}
