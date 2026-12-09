package webui

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/JRpersonal/streborn/internal/presets"
)

// Saving the folder that plays right now as a key (#1030).
//
// A media-server folder plays as an agent-side queue: every track is a UPnP
// push, so "what is playing" is a single file and a key saved from it was a
// plain radio link to that one track, without the "from <server>" line. The
// queue itself knows the whole folder, so both save gestures (the app's hold
// on a key tile and the speaker's own hold on a hardware key) build the folder
// preset from it here, the same preset the Library tab's star button stores.

// queueFolderFallbackName names a saved folder whose queue carried neither a
// folder name nor a media-server name (an app too old to send either).
const queueFolderFallbackName = "Music folder"

// queuePresetFromLive builds the folder preset for slot from a live queue's
// tracks, shuffle flag and folder identity. It mirrors the desktop app's
// librarySaveFolderAsPreset field for field: name, type queue, shuffle,
// source, and the tracks in folder order with url/title/art/mime/duration/
// artist/album. Preset-level art only when no track carries a cover: then the
// folder's own cover from the queue card, exactly like the star button
// (#1301). The track list is capped at presets.MaxQueueItems, the cap the
// store applies anyway.
func queuePresetFromLive(slot int, items []queueItem, shuffle bool, folder recentCardCtx) (presets.Preset, bool) {
	out := make([]presets.PresetItem, 0, len(items))
	trackArt := false
	for _, it := range items {
		if it.URL == "" {
			continue
		}
		if strings.TrimSpace(it.Art) != "" {
			trackArt = true
		}
		out = append(out, presets.PresetItem{
			URL:         it.URL,
			Title:       it.Title,
			Art:         it.Art,
			Mime:        it.Mime,
			DurationSec: int(it.Duration / time.Second),
			Artist:      it.Artist,
			// Shown with the artist next to the running song; the app's own
			// folder save has always stored it, this one left it out (#1839).
			Album: it.Album,
		})
		if len(out) == presets.MaxQueueItems {
			break
		}
	}
	if len(out) == 0 {
		return presets.Preset{}, false
	}
	source := strings.TrimSpace(folder.source)
	name := strings.TrimSpace(folder.name)
	if name == "" {
		name = source
	}
	if name == "" {
		name = queueFolderFallbackName
	}
	art := ""
	if !trackArt {
		art = strings.TrimSpace(folder.art)
	}
	return presets.Preset{
		Slot:    slot,
		Name:    name,
		Type:    "queue",
		Shuffle: shuffle,
		Source:  source,
		Art:     art,
		Items:   out,
	}, true
}

// LiveQueuePreset is the folder preset for slot built from the queue that
// plays now; ok is false when no queue is active.
//
// A queue that was itself recalled from a folder key ("queue:slot:N") is that
// key's preset, so it is copied whole onto slot: a re-save of a recalled
// folder then recalls exactly like the original, whatever the original was
// saved with. Only while that key still holds the tracks that play, though: a
// key given another folder meanwhile handed that folder on instead (#1525).
func (s *Server) LiveQueuePreset(slot int) (presets.Preset, bool) {
	if s.queue == nil {
		return presets.Preset{}, false
	}
	items, shuffle, active := s.queue.contents()
	if !active {
		return presets.Preset{}, false
	}
	s.queueMu.Lock()
	folder := s.queueFolder
	s.queueMu.Unlock()
	if rest, ok := strings.CutPrefix(folder.key, "queue:slot:"); ok && s.presets != nil {
		if n, err := strconv.Atoi(rest); err == nil {
			if src, have := s.presets.Get(n); have && presetHoldsQueueTracks(src, items) {
				src.Slot = slot
				src.Shuffle, src.RepeatMode = s.liveKeyMode()
				return src, true
			}
		}
	}
	if folder.source == "" {
		folder.source = s.queueFolderServerName(folder.key)
	}
	p, ok := queuePresetFromLive(slot, items, shuffle, folder)
	if ok {
		p.Shuffle, p.RepeatMode = s.liveKeyMode()
		p.Folder = s.queueFolderRef(folder.key)
		// Each track's object id where this agent listed it (#919).
		s.fillLibraryRefs(&p)
	}
	return p, ok
}

// liveKeyMode is the mode a key saved from the folder that plays keeps: the
// shuffle and repeat it plays with (#2269, folderkeymode.go).
func (s *Server) liveKeyMode() (shuffle bool, repeat string) {
	shuffle, rep := s.queue.mode()
	return shuffle, rep.String()
}

// queueFolderRef is the server and container a folder card key
// ("queue:<udn>:<container>") names, stored with a folder key so a later heal
// can browse the folder again by id (presets.FolderRef). nil for any other
// card, a key's own "queue:slot:N" included.
func (s *Server) queueFolderRef(key string) *presets.FolderRef {
	if !strings.HasPrefix(key, queueCardKeyPrefix) || queueSlotCardRe.MatchString(key) {
		return nil
	}
	udn, container, ok := s.splitQueueCardKey(key)
	if !ok || udn == "" || container == "" {
		return nil
	}
	return &presets.FolderRef{ServerUDN: udn, ContainerID: container}
}

// queueFolderServerName resolves the media-server name for a folder card key
// ("queue:<udn>:<container>") from the registered servers, for queues started
// by an app that did not send the name along.
func (s *Server) queueFolderServerName(key string) string {
	if s.mediaServers == nil || !strings.HasPrefix(key, queueCardKeyPrefix) {
		return ""
	}
	udn, _, ok := s.splitQueueCardKey(key)
	if !ok {
		return ""
	}
	for _, reg := range s.mediaServers.List() {
		if udnKey(reg.ID) == udnKey(udn) {
			return reg.Name
		}
	}
	return ""
}

// storeQueuePreset writes a folder preset to the store and registers its key
// on the box. The physical press is intercepted by RecallSlot (which starts
// the queue), but the box still needs an entry for the key to fire at all, so
// it points at this slot's stream proxy URL like every other preset. A failed
// box write is logged, not returned: the store holds the key and the
// reconcile writes the box later.
func (s *Server) storeQueuePreset(ctx context.Context, p presets.Preset) error {
	if err := s.presets.SetSlot(p); err != nil {
		return err
	}
	if s.boxHost != "" {
		boxCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		if err := s.writeBoxPreset(boxCtx, p.Slot, p.Name, boxPresetURL(p.Slot, false), p.Art, false); err != nil {
			s.logger.Warn("box preset sync failed", "slot", p.Slot, "err", err)
		}
		cancel()
	}
	return nil
}

// folderOnOtherSlot returns the key other than slot that already holds the
// folder p (presets.SameFolder), lowest key first. A key that holds the folder
// itself is no collision: re-saving a folder onto its own key is always fine,
// also when an older agent left the same folder on a second key as well.
func (s *Server) folderOnOtherSlot(p presets.Preset, slot int) (presets.Preset, bool) {
	if s.presets == nil || p.Type != presets.TypeQueue {
		return presets.Preset{}, false
	}
	if cur, have := s.presets.Get(slot); have && presets.SameFolder(cur, p) {
		return presets.Preset{}, false
	}
	var hit presets.Preset
	found := false
	for _, other := range s.presets.All() {
		if other.Slot == slot || !presets.SameFolder(other, p) {
			continue
		}
		if !found || other.Slot < hit.Slot {
			hit, found = other, true
		}
	}
	return hit, found
}

// folderConflict is the one-folder-one-key refusal (#1695), the folder
// counterpart of the station rule of #836: a music-library folder that already
// sits on another key is not stored a second time. A hold on a key tile is a
// long click, and one that landed on a key by accident put the album playing
// from key 3 onto key 6 as well. The answer is the station guard's own 409
// body, so the apps show the same "already on key N" note with the offer to
// move it. nil when the folder is on no other key.
func (s *Server) folderConflict(p presets.Preset, slot int, ua, remote string) *presetRefusal {
	other, dup := s.folderOnOtherSlot(p, slot)
	if !dup {
		return nil
	}
	s.logger.Info("preset save refused: this music-library folder is already on another slot",
		"slot", slot, "existingSlot", other.Slot, "name", other.Name, "source", other.Source,
		"from", remote, "ua", ua)
	s.noticeAppRefused(ua, other.Slot)
	return jsonPresetRefusal(http.StatusConflict, map[string]any{
		"code": "already-on-slot",
		"slot": other.Slot,
		"name": other.Name,
	})
}

// handleQueueSaveSlot answers POST /api/queue/save-slot {"slot": N}: store the
// folder that plays now as a queue preset on key N (the app's hold-to-save
// while a library folder plays, #1030). 409 with code "no-queue" when no
// folder plays, so the app can fall back to its other save paths, and 409
// already-on-slot when the folder already sits on another key (#1695).
func (s *Server) handleQueueSaveSlot(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodPost) {
		return
	}
	if s.presets == nil {
		http.Error(w, "presets store not initialized", http.StatusServiceUnavailable)
		return
	}
	var req struct {
		Slot int `json:"slot"`
	}
	if !decodeJSONRequest(w, r, 1<<12, &req) {
		return
	}
	if !presets.ValidSlot(req.Slot) {
		http.Error(w, invalidSlotMsg, http.StatusBadRequest)
		return
	}
	p, ok := s.LiveQueuePreset(req.Slot)
	if !ok {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": "No music-library folder is playing right now.",
			"code":  "no-queue",
		})
		return
	}
	if ref := s.folderConflict(p, req.Slot, r.Header.Get("User-Agent"), r.RemoteAddr); ref != nil {
		writePresetRefusal(w, ref)
		return
	}
	prev, had := s.presets.Get(req.Slot)
	if err := s.storeQueuePreset(r.Context(), p); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	// The folder that plays now is this key's: light it (#1217).
	s.NoteQueueSavedSlot(p.Slot)
	s.noticeAppSave(r.Header.Get("User-Agent"), prev, had, p)
	s.clearHeldRefusal(p.Slot)
	s.logger.Info("queue preset save: stored the playing folder on a key",
		"slot", p.Slot, "name", p.Name, "source", p.Source, "tracks", len(p.Items), "shuffle", p.Shuffle)
	writeJSON(w, http.StatusOK, p)
}
