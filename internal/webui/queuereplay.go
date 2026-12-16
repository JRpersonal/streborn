// Replaying a Recently-played folder card as a whole folder again.
//
// A folder played as an auto-advancing queue is recorded as ONE Recently-played
// card, and that card stores the FIRST track's URL as its replay target
// (queueplay.go). For the cover and the "what was this" line that is right. For
// the replay button it was quietly wrong: both clients sent that single URL
// through the single-track play path, which clears the queue by design, so the
// folder played its first song, nothing advanced, and the speaker stopped with
// the indicator sitting amber.
//
// Reported on 2026-09-26 against v0.9.87 in discussion #978 by the same person
// who had already had the MIME half of this replay fixed (#817). It is a
// different defect from that one: the track that plays is correct, it is the
// eleven after it that never arrive.
//
// The card key is the folder's identity: "queue:<server UDN>:<container id>",
// written by the desktop app when it starts the queue. So the cure is to browse
// that container again and start a real queue from it. Doing that here rather
// than in the desktop app is what also gives the PHONE remote a folder replay,
// which it never had: the phone cannot browse a NAS itself, which is why its
// replay button went through the same single-URL path.

package webui

import (
	"context"
	"fmt"
	"hash/fnv"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/JRpersonal/streborn/dlna"
	"github.com/JRpersonal/streborn/internal/presets"
)

const (
	// queueCardKeyPrefix marks a Recently-played card that stands for a folder
	// rather than a single track. Written by the desktop app (views/library.js).
	queueCardKeyPrefix = "queue:"
	// queueReplayMaxItems caps one replayed folder. Same ceiling the desktop
	// Library pages to (LIB_MAX) and the search walk uses per container, for the
	// same reason: the box holds the queue in memory.
	queueReplayMaxItems = 2500
	// queueReplayBudget bounds the whole handler, browsing included. A folder of
	// a few hundred tracks is a handful of Browse calls against a NAS that may
	// be asleep, and the desktop app waits on this call.
	queueReplayBudget = 60 * time.Second
)

// splitQueueCardKey splits a folder card key, "queue:<udn>:<container>", into
// its two halves.
//
// Neither half is colon-free, which is what makes this more than a Cut. A UDN is
// "uuid:<guid>", and a ContentDirectory object id is whatever the server likes:
// a FRITZ!Box names its pop folder "4:cont2:578:AVM GmbH0:3:Pop". Splitting on
// the last colon put the whole id but its final word into the UDN and asked the
// speaker for a server called "...:3", which answered as "not a registered music
// source". Found on a live FRITZ!Box on 2026-09-26, after the unit tests passed
// on a key shaped the way I assumed ids are shaped.
//
// So the split is made against the servers this speaker actually knows, which is
// exact, and only falls back to a guess when none of them matches. That fallback
// still has to be right for the useful case (an unregistered server answers 404
// either way, but the log line should name the real UDN).
func (s *Server) splitQueueCardKey(key string) (udn, container string, ok bool) {
	rest, found := strings.CutPrefix(strings.TrimSpace(key), queueCardKeyPrefix)
	if !found || rest == "" {
		return "", "", false
	}
	if s.mediaServers != nil {
		for _, reg := range s.mediaServers.List() {
			for _, cand := range []string{reg.ID, "uuid:" + udnKey(reg.ID)} {
				if cand == "" || cand == "uuid:" {
					continue
				}
				if tail, hit := strings.CutPrefix(rest, cand+":"); hit {
					return cand, containerOrRoot(tail), true
				}
			}
		}
	}
	// Nothing registered matched. A UDN is "uuid:<guid>" in every key the app
	// writes, so cut after the guid; anything else is a bare id and cuts at its
	// first colon.
	if tail, hit := strings.CutPrefix(rest, "uuid:"); hit {
		guid, cont, split := strings.Cut(tail, ":")
		if guid == "" {
			return "", "", false
		}
		if !split {
			return "uuid:" + guid, "0", true
		}
		return "uuid:" + guid, containerOrRoot(cont), true
	}
	name, cont, split := strings.Cut(rest, ":")
	if name == "" {
		return "", "", false
	}
	if !split {
		return name, "0", true
	}
	return name, containerOrRoot(cont), true
}

// legacyFolderCardPrefix is how the phone page keyed a folder card before it
// used the desktop's scheme: "folder:<registry id>/<container>" (#1204). Such
// cards stay in the Recently-played ring, so a replay still understands them.
const legacyFolderCardPrefix = "folder:"

// canonicalFolderCardKey turns a legacy phone folder card key into the
// "queue:uuid:<guid>:<container>" key the desktop app writes, and returns any
// other key unchanged. ok is false only for a legacy key that names no server
// (the phone fell back to "folder:<first track URL>" then): there is no folder
// to browse again. The registry id is a bare UDN, so it carries no colon and no
// slash; anything else after the prefix is not a server id.
func canonicalFolderCardKey(key string) (string, bool) {
	key = strings.TrimSpace(key)
	rest, legacy := strings.CutPrefix(key, legacyFolderCardPrefix)
	if !legacy {
		return key, true
	}
	udn, container, split := strings.Cut(rest, "/")
	udn = strings.TrimPrefix(udn, "uuid:")
	if !split || udn == "" || strings.Contains(udn, ":") {
		return "", false
	}
	return queueCardKeyPrefix + "uuid:" + udn + ":" + container, true
}

// containerOrRoot: an empty container half means the folder played WAS the
// server root, which is what the desktop app writes for it.
func containerOrRoot(c string) string {
	c = strings.TrimSpace(c)
	if c == "" {
		return "0"
	}
	return c
}

type queueReplayRequest struct {
	Key  string `json:"key"`
	Name string `json:"name"`
	Art  string `json:"art"`
}

// handleQueueReplayCard answers POST /api/queue/replay-card: browse the folder a
// Recently-played card stands for and start the whole thing as a queue again.
func (s *Server) handleQueueReplayCard(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodPost) {
		return
	}
	if s.renderer == nil {
		http.Error(w, "renderer not configured", http.StatusServiceUnavailable)
		return
	}
	var req queueReplayRequest
	if !decodeJSONRequest(w, r, 1<<16, &req) {
		return
	}
	// A folder started from a preset key is recorded as "queue:slot:N"
	// (playSlot), not under its server and container, so the split below has
	// nothing to work with. Replay it the way the key itself plays it.
	if slot, tag, isSlotCard := slotFolderCardSlot(req.Key); isSlotCard {
		s.replaySlotFolderCard(w, r, slot, req.Name, tag)
		return
	}
	// An old phone folder card is replayed under the canonical key, so the queue
	// it starts carries the same card the app marks as playing.
	key, ok := canonicalFolderCardKey(req.Key)
	var udn, container string
	if ok {
		udn, container, ok = s.splitQueueCardKey(key)
	}
	if !ok {
		http.Error(w, "not a folder card", http.StatusBadRequest)
		return
	}
	// Asked before the folder is browsed: a speaker that cannot start the
	// queue anyway should not read a whole folder off the media server first.
	if ref := s.pairPlayRefusal(); ref != nil {
		writePlayRefusal(w, ref)
		return
	}
	if s.mediaServers == nil || !s.mediaServerRegistered(udn) {
		// Same rule as browse and search: only servers the user registered as
		// music sources, so this endpoint cannot be used to make the speaker
		// poke at arbitrary UPnP devices on the LAN.
		http.Error(w, "not a registered music source", http.StatusNotFound)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), queueReplayBudget)
	defer cancel()
	srv, live, found := s.resolveMediaServer(ctx, udn)
	if !found {
		writeJSON(w, http.StatusOK, s.libraryOfflineReply(udnKey(udn), live))
		return
	}
	items, err := s.browseQueueItems(ctx, srv, container)
	if err != nil {
		s.logger.Info("folder card replay: the folder could not be read",
			"server", srv.FriendlyName, "container", container, "err", err)
		writeJSON(w, http.StatusOK, s.libraryOfflineReply(udnKey(udn), live))
		return
	}
	if len(items) == 0 {
		// The folder is still there but holds nothing playable any more (renamed,
		// re-tagged, moved). Say that rather than starting an empty queue.
		writeJSON(w, http.StatusOK, map[string]any{"error": "the folder has no playable tracks any more", "code": "folder-empty"})
		return
	}

	name := strings.TrimSpace(req.Name)
	art := strings.TrimSpace(req.Art)
	if art == "" {
		art = items[0].Art
	}
	card := recentCardCtx{key: key, name: name, art: art, source: srv.FriendlyName}
	// Inherit the sticky shuffle/repeat the user last chose (playmode.go). A
	// replay is not the place to reset it, and it is not an explicit choice
	// either, so nothing is saved back.
	shuffle, rep, _ := s.loadPlayMode()
	// Detached like the other queue start (#252): the standby wake inside
	// startQueue can outlast the caller's HTTP timeout, and the first track must
	// still reach the speaker after the app gave up waiting.
	playCtx, playCancel := context.WithTimeout(context.WithoutCancel(r.Context()), playDetachTimeout)
	defer playCancel()
	s.logger.Info("folder card replay: starting the folder as a queue",
		"server", srv.FriendlyName, "container", container, "tracks", len(items), "shuffle", shuffle)
	if err := s.startQueue(playCtx, items, -1, shuffle, rep, card); err != nil {
		if isGroupedRejection(err) {
			s.writeGroupedPlayError(w, err)
			return
		}
		if ref := usbFolderRefusal(err); ref != nil {
			writePlayRefusal(w, ref)
			return
		}
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	out := map[string]any{"status": "ok", "tracks": len(items)}
	if n := s.queue.skippedCount(); n > 0 {
		out["skippedHiRes"] = n
	}
	writeJSON(w, http.StatusOK, out)
}

// slotFolderCardSlot reads the card key a folder gets when it was started from
// a preset key ("queue:slot:N", playSlot). Until this existed the replay split
// it as server "slot", container "N", answered 404, and the app fell back to
// playing the folder's first file alone: one song, then silence, under a new
// card without a song row and so without a time (#1592, 2026-11-03).
//
// The Recently-played form carries the folder's tag as well,
// "queue:slot:N:<tag>" (slotFolderRecentKey); tag is "" for the bare form.
func slotFolderCardSlot(key string) (slot int, tag string, ok bool) {
	rest, found := strings.CutPrefix(strings.TrimSpace(key), queueCardKeyPrefix+"slot:")
	if !found {
		return 0, "", false
	}
	num, tag, _ := strings.Cut(rest, ":")
	slot, err := strconv.Atoi(num)
	if err != nil || slot < 1 {
		return 0, "", false
	}
	return slot, tag, true
}

// slotFolderRecentKey is the Recently-played card of a folder started from key
// slot: "queue:slot:N:<tag>", where the tag names the folder the key holds.
//
// The bare "queue:slot:N" named only the key, so every folder that was ever on
// that key fell into one card: play one playlist from key 6, save another on
// key 6, press it, and the second playlist's songs were filed under the first
// one's card, whose cover then turned into the second one's (#1744,
// 2026-11-04). The queue itself keeps the bare form, which lights the key.
func slotFolderRecentKey(slot int, p presets.Preset) string {
	return fmt.Sprintf("%sslot:%d:%s", queueCardKeyPrefix, slot, slotFolderTag(p))
}

// slotFolderTag is a short stable name for the folder a key holds: the media
// server's folder when the key knows it (a renamed key stays the same card),
// otherwise the key's name, otherwise its first track.
func slotFolderTag(p presets.Preset) string {
	id := ""
	switch {
	case p.Folder != nil && p.Folder.ContainerID != "":
		id = "f\n" + udnKey(p.Folder.ServerUDN) + "\n" + p.Folder.ContainerID
	case strings.TrimSpace(p.Name) != "":
		id = "n\n" + strings.ToLower(strings.TrimSpace(p.Name))
	case len(p.Items) > 0:
		id = "u\n" + p.Items[0].URL
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(id))
	return fmt.Sprintf("%08x", h.Sum32())
}

// folderTag is slotFolderTag for a media-server folder: the tag a key that
// holds this folder files its Recently-played rows under.
func folderTag(udn, container string) string {
	return slotFolderTag(presets.Preset{Folder: &presets.FolderRef{ServerUDN: udn, ContainerID: container}})
}

// recentFolderTag names the media-server folder a Recently-played folder card
// stands for, as a folder tag: the tag of a key-started card
// ("queue:slot:N:<tag>"), or the tag of the folder a Library card
// ("queue:<server>:<folder>", or the phone's older "folder:" form) names.
// "" for anything else, also for the bare "queue:slot:N".
func (s *Server) recentFolderTag(key string) string {
	if _, tag, ok := slotFolderCardSlot(key); ok {
		return tag
	}
	key, ok := canonicalFolderCardKey(key)
	if !ok || !strings.HasPrefix(key, queueCardKeyPrefix) {
		return ""
	}
	udn, container, ok := s.splitQueueCardKey(key)
	if !ok {
		return ""
	}
	return folderTag(udn, container)
}

// sameFolderCard reports which other Recently-played card keys name the same
// folder as key: a folder played from the Library and then from the key that
// holds it, or the other way round, is one card, not two in a row (#2315).
// Two key cards never match each other: a key saved before keys kept their
// folder is tagged by its name, and two keys of the same name need not hold
// the same folder. nil when key names no folder.
func (s *Server) sameFolderCard(key string) func(string) bool {
	tag := s.recentFolderTag(key)
	if tag == "" {
		return nil
	}
	_, _, keyIsSlot := slotFolderCardSlot(key)
	return func(other string) bool {
		if other == key {
			return false
		}
		if _, _, otherIsSlot := slotFolderCardSlot(other); keyIsSlot && otherIsSlot {
			return false
		}
		return s.recentFolderTag(other) == tag
	}
}

// slotStillHoldsFolder reports whether the key a card was played from still
// holds that folder: a folder preset under the card's name, and with the
// card's folder tag when the card carries one. A key given something else
// since is not the album the user tapped.
func slotStillHoldsFolder(p presets.Preset, found bool, cardName, tag string) bool {
	if !found || p.Type != "queue" || len(p.Items) == 0 {
		return false
	}
	if tag != "" {
		return slotFolderTag(p) == tag
	}
	want := strings.TrimSpace(cardName)
	return want == "" || strings.EqualFold(strings.TrimSpace(p.Name), want)
}

// replaySlotFolderCard replays a key-started folder card by recalling the key,
// the same path as pressing it (shuffle as the key was saved). When the key no
// longer holds that folder but another key does, that key is recalled: the
// folder was moved or saved again elsewhere (folderMovedToSlot). When no key
// holds it, it answers 404, which keeps the app's older fallback (the card's
// own first track) rather than playing a different folder.
func (s *Server) replaySlotFolderCard(w http.ResponseWriter, r *http.Request, slot int, cardName, tag string) {
	var p presets.Preset
	found := false
	if s.presets != nil {
		p, found = s.presets.Get(slot)
	}
	if !slotStillHoldsFolder(p, found, cardName, tag) {
		moved, mp, ok := s.folderMovedToSlot(slot, cardName, tag)
		if !ok {
			s.logger.Info("folder card replay: the key no longer holds this folder", "slot", slot, "card", cardName, "keyHolds", p.Name)
			http.Error(w, "the key no longer holds this folder", http.StatusNotFound)
			return
		}
		s.logger.Info("folder card replay: the folder is on another key now", "slot", slot, "card", cardName, "nowOn", moved)
		slot, p = moved, mp
	}
	s.logger.Info("folder card replay: recalling the key the folder was played from", "slot", slot, "name", p.Name)
	s.noteRequestedPlay()
	res, ref := s.playSlot(r.Context(), slot)
	if ref != nil {
		writePlayRefusal(w, ref)
		return
	}
	body := res.body()
	body["tracks"] = len(p.Items)
	writeJSON(w, http.StatusOK, body)
}

// folderMovedToSlot finds the key that holds the folder of a key-started card
// whose own key now holds something else: the lowest key other than slot that
// slotStillHoldsFolder accepts. A card that names no folder (no tag, no name)
// matches nothing, since every folder key would pass for it.
//
// Found in a field bundle (#2269, 2026-12-08): "Rush favorites" was played
// from key 2, key 2 was then given a station and the playlist saved on key 8.
// Its Recently-played card answered 404, and the app's fallback played the
// playlist's first song alone under the playlist's name, which the sticky
// Repeat-one then looped: it read as the card honouring Repeat-one while the
// key ignored it.
func (s *Server) folderMovedToSlot(slot int, cardName, tag string) (int, presets.Preset, bool) {
	if s.presets == nil || (tag == "" && strings.TrimSpace(cardName) == "") {
		return 0, presets.Preset{}, false
	}
	best, bestP := 0, presets.Preset{}
	for _, p := range s.presets.All() {
		if p.Slot == slot || p.Slot < 1 || !slotStillHoldsFolder(p, true, cardName, tag) {
			continue
		}
		if best == 0 || p.Slot < best {
			best, bestP = p.Slot, p
		}
	}
	return best, bestP, best != 0
}

// mediaServerRegistered reports whether this UDN is one of the servers the user
// picked as a music source.
func (s *Server) mediaServerRegistered(udn string) bool {
	// The stick in this speaker needs no registration: it is this agent's own.
	if s.isUSBUDN(udn) {
		return true
	}
	for _, reg := range s.mediaServers.List() {
		if udnKey(reg.ID) == udnKey(udn) {
			return true
		}
	}
	return false
}

// browseQueueItems pages one container and returns its playable tracks in server
// order, or in track order when the folder is an album the server lists
// alphabetically (#1487, dlna.OrderContainerItems). A folder that holds tracks
// plays exactly those, like the desktop app's "play folder"; a folder that
// holds none plays the tracks of its sub-folders (#1682, collectFolderTracks),
// so a replayed artist folder plays its albums again instead of nothing.
//
// The paging follows the same rule the #666 search walk had to learn, and for the
// same reason: a SHORT PAGE is not the end of the container. Plenty of
// ContentDirectory servers silently cap RequestedCount, so advancing by the page
// size that was ASKED for, and stopping as soon as fewer come back, would replay
// only the first hundred tracks of a long album list on exactly those servers.
// Advance by what actually arrived and let TotalMatches say when it is done.
func (s *Server) browseQueueItems(ctx context.Context, srv dlna.Server, container string) ([]queueItem, error) {
	tree, err := s.collectFolderTracks(ctx, srv, container, false)
	if err != nil {
		return nil, err
	}
	return queueItemsFromLibrary(tree.items), nil
}

// queueItemsFromLibrary turns media-server tracks into queue items.
func queueItemsFromLibrary(items []dlna.Item) []queueItem {
	out := make([]queueItem, 0, len(items))
	for _, it := range items {
		out = append(out, queueItem{
			URL:      it.StreamURL,
			Title:    it.Title,
			Art:      it.AlbumArtURL,
			Mime:     trackMime(it),
			Duration: time.Duration(it.DurationSec) * time.Second,
			Artist:   it.Artist,
			Album:    it.Album,
			Size:     it.SizeBytes,
		})
	}
	return out
}

// browseContainerItems pages one container and returns its tracks that carry a
// stream URL, deduplicated, in server order. whole is false when the walk had to
// stop early (a page failed, or the queue cap was reached).
func (s *Server) browseContainerItems(ctx context.Context, srv dlna.Server, container string) (out []dlna.Item, whole bool, err error) {
	_, out, whole, err = s.browseContainerChildren(ctx, srv, container)
	return out, whole, err
}

// browseContainerChildren is browseContainerItems that also hands back the
// container's sub-folders, deduplicated by id, in server order. A folder that
// holds no tracks of its own but one folder per album needs them to be played
// as a whole (#1682, libraryfoldertree.go).
func (s *Server) browseContainerChildren(ctx context.Context, srv dlna.Server, container string) (folders []dlna.Container, out []dlna.Item, whole bool, err error) {
	out = make([]dlna.Item, 0, 64)
	seen := make(map[string]bool)
	seenFolder := make(map[string]bool)
	for start := 0; start < queueReplayMaxItems; {
		res, err := dlna.Browse(ctx, srv, container, start, libraryBrowsePage)
		if err != nil {
			if len(out) > 0 || len(folders) > 0 {
				// Part of the folder is in hand. Playing that beats refusing the
				// replay because page four timed out.
				s.logger.Info("folder card replay: stopping the browse early",
					"container", container, "have", len(out), "folders", len(folders), "err", err)
				return folders, out, false, nil
			}
			return nil, nil, false, err
		}
		fresh := 0
		for _, c := range res.Containers {
			if c.ID == "" || seenFolder[c.ID] {
				continue
			}
			seenFolder[c.ID] = true
			fresh++
			folders = append(folders, c)
		}
		for _, it := range res.Items {
			if it.StreamURL == "" || seen[it.StreamURL] {
				continue
			}
			seen[it.StreamURL] = true
			fresh++
			out = append(out, it)
			if len(out) >= queueReplayMaxItems {
				return folders, out, false, nil
			}
		}
		returned := len(res.Containers) + len(res.Items)
		start += returned
		// A server that answers nothing, or one that ignores StartingIndex and
		// hands back the same children forever, both end here.
		if returned == 0 || fresh == 0 {
			return folders, out, true, nil
		}
		if res.TotalMatches > 0 {
			if start >= res.TotalMatches {
				return folders, out, true, nil
			}
		} else if returned < libraryBrowsePage {
			// No count from the server: the short page is all there is to go on.
			return folders, out, true, nil
		}
	}
	return folders, out, false, nil
}

// queueKeyCover is the cover a folder key shows: its own, or else the first
// song's in the folder's list order (presetOwnArt in the desktop app, the same
// rule the phone page follows). A key-started folder's Recently-played card
// takes it too. Leaving the card's art empty made it fall back to the first
// song PLAYED, which under shuffle is a random one, so the card showed another
// album than the key (#1730).
func queueKeyCover(p presets.Preset) string {
	if a := strings.TrimSpace(p.Art); a != "" {
		return a
	}
	for _, it := range p.Items {
		if a := strings.TrimSpace(it.Art); a != "" {
			return a
		}
	}
	return ""
}
