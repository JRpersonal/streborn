package main

// This file was split out of app.go (wave-1 move-only refactor):
// preset CRUD against the stick agent and cross-box preset copy.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Preset Format passt zu internal/presets.Preset JSON.
type Preset struct {
	Slot      int    `json:"slot"`
	Name      string `json:"name"`
	StreamURL string `json:"stream_url"`
	Type      string `json:"type"`
	Art       string `json:"art,omitempty"`
	Bitrate   int    `json:"bitrate,omitempty"`
	Codec     string `json:"codec,omitempty"`   // radio presets: station codec ("MP3", "AAC+"); recalls label AAC streams audio/aac (#252)
	URI       string `json:"uri,omitempty"`     // Spotify presets: playlist/album URI
	Account   string `json:"account,omitempty"` // Spotify presets: owning account
	Source    string `json:"source,omitempty"`  // DLNA presets: media server name (cosmetic badge)
	// DurationSec: a single library song's length, so a press ends it on time
	// (#978). Mirrored so a rename or a box-to-box copy keeps it.
	DurationSec int    `json:"duration_sec,omitempty"`
	Homepage    string `json:"homepage,omitempty"` // radio presets: station website (recent "website" link)
	// Artist, Album: a single library song's artist and album, shown with the
	// running song when the key is played (#1839). Mirrored so a rename, a
	// box-to-box copy and a backup keep them.
	Artist string `json:"artist,omitempty"`
	Album  string `json:"album,omitempty"`
	// Queue presets (Type=="queue", a saved DLNA folder) carry the shuffle
	// flag and the ordered track list. Items stays raw JSON on purpose: the
	// agent owns that schema (internal/presets PresetItem), and the copy-
	// presets flow must round-trip it VERBATIM. A typed mirror was missing
	// here once already, so GetPresets silently dropped the tracks and the
	// target then rejected the copied preset as an empty folder, aborting the
	// whole transfer.
	Shuffle bool            `json:"shuffle,omitempty"`
	Items   json.RawMessage `json:"items,omitempty"`
	// Repeat: a Spotify preset saved while the playlist was looping. Mirrored
	// here for the same reason Shuffle is, so a box-to-box copy carries it
	// instead of quietly handing the target a preset that stops at the end.
	Repeat bool `json:"repeat,omitempty"`
	// Native is the speaker's own ContentItem of a Pandora or iHeartRadio key
	// (Type=="native"). Raw JSON for the reason Items is: the agent owns the
	// schema and a box-to-box copy must carry it verbatim.
	Native json.RawMessage `json:"native,omitempty"`
	// Folder is a folder key's media server and container id (agent
	// presets.FolderRef). Raw JSON for the reason Items is: a box-to-box copy
	// carries it verbatim.
	Folder json.RawMessage `json:"folder,omitempty"`
	// Track is a single library track's media server and object id (agent
	// presets.TrackRef, #919). Raw JSON for the reason Items is.
	Track json.RawMessage `json:"track,omitempty"`
}

// presetAPIPath is the agent's preset REST route; the slot is appended for
// per-slot writes and deletes.
const presetAPIPath = "/api/presets"

// presetMoveAPIPath sits outside presetAPIPath on purpose: an agent that
// predates it then answers a plain 404 rather than the per-slot handler's
// "invalid slot" 400, which the real endpoint also produces for a bad slot.
// See the registration comment in internal/webui/server.go.
const presetMoveAPIPath = "/api/box/preset-move"

func (a *App) GetPresets(host string, port int) ([]Preset, error) {
	resp, err := a.boxDo(host, port, http.MethodGet, presetAPIPath, "", "")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, readHTTPError(resp)
	}
	var out []Preset
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}

// SetPreset does PUT /api/presets/<slot>. art is the station logo URL,
// sent to the box as upnp:albumArtURI on play. codec is radio-browser's
// station codec ("MP3", "AAC+"); the agent labels AAC streams audio/aac on
// recall so they do not decode to silence (#252). Routed through
// boxPut so a preset save gets the same :8888<->:17008 port fallback as the
// other box commands.
func (a *App) SetPreset(host string, port int, slot int, name, streamURL, art string, bitrate int, homepage, codec string) error {
	return a.boxPut(host, port, fmt.Sprintf("%s/%d", presetAPIPath, slot),
		Preset{Slot: slot, Name: name, StreamURL: streamURL, Type: "radio", Art: art, Bitrate: bitrate, Homepage: homepage, Codec: codec})
}

// RenamePreset changes only what a key is CALLED, on the speaker's store and on
// the speaker itself. Station names come out of the radio directory shouted in
// capitals, wrong, or long enough to fill a whole tile, and the key is the
// user's own (discussion #812).
//
// It goes out as PATCH /api/presets/<slot>, the agent's rename-only verb, which
// leaves the station, the artwork and the Spotify identity alone. An agent from
// before that verb answers 405 on it, and only 405: the route itself has existed
// for as long as presets have, and a new agent's own 404 means the key is empty.
// So a 405 is the one answer worth falling back for, and the fallback re-saves
// the preset the speaker already holds with the new name, which the duplicate
// guard permits because it skips the slot being written.
func (a *App) RenamePreset(host string, port int, slot int, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("a preset needs a name")
	}
	b, err := json.Marshal(map[string]string{"name": name})
	if err != nil {
		return err
	}
	resp, err := a.boxDo(host, port, http.MethodPatch,
		fmt.Sprintf("%s/%d", presetAPIPath, slot), "application/json", string(b))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusMethodNotAllowed {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		a.logger.Info("rename preset: this speaker's agent has no rename endpoint, re-saving the key with the new name",
			"host", host, "slot", slot)
		return a.renamePresetByResave(host, port, slot, name)
	}
	if resp.StatusCode >= 400 {
		return readHTTPError(resp)
	}
	return nil
}

// renamePresetByResave is the older-agent path: read what the key holds, put the
// new name on it, write it back whole. Everything else in the preset is sent
// back exactly as it came, so the re-save cannot lose a field the app does not
// model.
func (a *App) renamePresetByResave(host string, port int, slot int, name string) error {
	all, err := a.GetPresets(host, port)
	if err != nil {
		return err
	}
	for _, p := range all {
		if p.Slot != slot {
			continue
		}
		p.Name = name
		return a.boxPut(host, port, fmt.Sprintf("%s/%d", presetAPIPath, slot), p)
	}
	return fmt.Errorf("key %s holds nothing to rename", presetKeyName(slot))
}

// SaveLibraryPreset stores a preset saved from a DLNA media server (the Library
// tab). It plays like a radio preset (a stream URL the box pulls) but carries
// the media server name as Source, so the desktop app can show a small "from"
// badge on the preset. Source is cosmetic and round-trips through the agent.
// durationSec is the track length the media server reported (0 = unknown); the
// agent hands it to the speaker on every press so the key stops showing
// "playing" when the song ends (#978).
func (a *App) SaveLibraryPreset(host string, port int, slot int, name, streamURL, art string, bitrate int, source string, durationSec int) error {
	if durationSec < 0 {
		durationSec = 0
	}
	return a.boxPut(host, port, fmt.Sprintf("%s/%d", presetAPIPath, slot),
		Preset{Slot: slot, Name: name, StreamURL: streamURL, Type: "radio", Art: art, Bitrate: bitrate, Source: source, DurationSec: durationSec})
}

// SaveFolderPreset stores a queue preset (a whole DLNA folder, type=queue) on a
// slot. payloadJSON is the already-built preset object from the Library tab
// ({name, type:"queue", shuffle, items:[{url,title,art,mime,duration_sec}...]});
// it is PUT verbatim to /api/presets/<slot> so the frontend owns the shape and
// the agent reloads it into the play-queue on recall. Routed through boxDo for
// the same :8888<->:17008 port fallback as the other preset saves.
//
// save=live marks it as a real save gesture: the agent then refuses a folder
// that already sits on another key with its 409 already-on-slot (#1695), which
// the Library turns into the move offer. A restore of keys the user already had
// goes out without it. An older agent ignores the query.
func (a *App) SaveFolderPreset(host string, port int, slot int, payloadJSON string) error {
	resp, err := a.boxDo(host, port, http.MethodPut,
		fmt.Sprintf("%s/%d?save=live", presetAPIPath, slot), "application/json", payloadJSON)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return readHTTPError(resp)
	}
	return nil
}

// SaveQueuePreset stores the music-library folder the speaker plays as a queue
// right now on a key (#1030). The app sends only the slot: the speaker agent
// builds the folder preset from its own live queue, the same preset the
// Library star button stores. Returns the saved folder's name. The agent
// answers 409 "no-queue" when no folder plays, and an older agent 404s; the
// caller falls back to its other save paths on either.
func (a *App) SaveQueuePreset(host string, port int, slot int) (string, error) {
	body, _ := json.Marshal(map[string]int{"slot": slot})
	resp, err := a.boxDo(host, port, http.MethodPost, "/api/queue/save-slot", "application/json", string(body))
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		err := readHTTPError(resp)
		if a.logger != nil {
			a.logger.Info("folder preset save from the live queue: refused", "host", host, "slot", slot, "err", err)
		}
		return "", err
	}
	var p Preset
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&p); err != nil {
		return "", fmt.Errorf("decode saved preset: %w", err)
	}
	if a.logger != nil {
		a.logger.Info("folder preset save from the live queue: stored", "host", host, "slot", slot,
			"name", p.Name, "source", p.Source)
	}
	return p.Name, nil
}

// errSavePlayingUnknown is the answer of an agent without the save-playing
// call. It reads as a 404 on purpose: the frontend falls back to the app's own
// save on that status (savePlayingFallsThrough).
var errSavePlayingUnknown = errors.New("status 404: save-playing not available on this agent")

// SavedPlaying is what a save of what plays stored: the key's name and the
// kind of save the agent made ("stream", "library", "queue", or "copy" of the
// key that is playing), so the app announces a copy as a copy.
type SavedPlaying struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

// SavePlayingPreset stores the station the speaker plays right now on a key,
// decided by the speaker agent (POST /api/box/save-playing, the phone page's
// hold). The agent holds its own record of the play, with the whole logo chain,
// the homepage and the codec, while the speaker's now-playing only carries one
// logo guess: a long-press that rebuilt the station from the now-playing saved
// a directory's site icon instead of the station's logo (#1467). Returns the
// saved key's name and the kind of save. A refusal comes back as "status <code>: <body>", so a 409
// already-on-slot reaches the move offer. An agent older than the call does not
// 404 it: its catch-all serves the phone page with 200 text/html for any path
// and method. So anything but a JSON answer is errSavePlayingUnknown, and the
// caller falls back to its own save.
func (a *App) SavePlayingPreset(host string, port int, slot int) (SavedPlaying, error) {
	body, _ := json.Marshal(map[string]int{"slot": slot})
	resp, err := a.boxDo(host, port, http.MethodPost, "/api/box/save-playing", "application/json", string(body))
	if err != nil {
		return SavedPlaying{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		err := readHTTPError(resp)
		if a.logger != nil {
			a.logger.Info("save what plays: refused", "host", host, "slot", slot, "err", err)
		}
		return SavedPlaying{}, err
	}
	var out struct {
		SavedPlaying
		Unchanged bool `json:"unchanged"`
	}
	ct := resp.Header.Get("Content-Type")
	if !strings.HasPrefix(strings.ToLower(ct), "application/json") {
		if a.logger != nil {
			a.logger.Info("save what plays: the agent has no such call, the app saves itself",
				"host", host, "slot", slot, "status", resp.StatusCode, "contentType", ct)
		}
		return SavedPlaying{}, errSavePlayingUnknown
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&out); err != nil {
		if a.logger != nil {
			a.logger.Info("save what plays: unreadable answer, the app saves itself",
				"host", host, "slot", slot, "err", err)
		}
		return SavedPlaying{}, errSavePlayingUnknown
	}
	if a.logger != nil {
		a.logger.Info("save what plays: stored", "host", host, "slot", slot, "kind", out.Kind,
			"name", out.Name, "unchanged", out.Unchanged)
	}
	return out.SavedPlaying, nil
}

// SaveSpotifyPreset stores a real Spotify preset (type=spotify with the
// playlist/album URI) on a slot. A long-press while a Spotify playlist plays
// uses this so the saved preset is recallable, shuffled and account-aware,
// instead of a radio link to the raw stream (which showed the album cover, not
// the Spotify logo, and did not recall the playlist). The agent fills the
// account and a stable playlist cover when they are empty. save=live marks it
// as a real save gesture, the only kind of write that may move the key to the
// account playing right now; a rename or move keeps the key's account.
func (a *App) SaveSpotifyPreset(host string, port int, slot int, name, uri, account string) error {
	err := a.boxPut(host, port, fmt.Sprintf("%s/%d?save=live", presetAPIPath, slot),
		Preset{Slot: slot, Name: name, Type: "spotify", URI: uri, Account: account})
	// A save left no trace at all in str.log, which is why "I saw two different
	// notices for the same long press" could not be answered from a diagnostic
	// bundle (#976, 2026-09-26): nothing recorded that a save had even happened,
	// let alone which warning the app decided to show.
	if a.logger != nil {
		if err != nil {
			a.logger.Info("spotify preset save: refused", "host", host, "slot", slot, "name", name, "err", err)
		} else {
			// Masked here as well as at export: the export pass catches the
			// key, but app.log sits on disk in clear until then (#2451).
			a.logger.Info("spotify preset save: stored", "host", host, "slot", slot, "name", name, "uri", uri, "account", maskAccount(account))
		}
	}
	return err
}

// SaveNativePreset stores the Pandora or iHeartRadio station the speaker is
// playing right now on a key (type=native). The app sends no item: the speaker
// agent reads it from the speaker's own now-playing, which is the only place
// the exact item exists, and refuses with 422 when no such station plays.
func (a *App) SaveNativePreset(host string, port int, slot int, name string) error {
	err := a.boxPut(host, port, fmt.Sprintf("%s/%d", presetAPIPath, slot),
		Preset{Slot: slot, Name: name, Type: "native"})
	if a.logger != nil {
		if err != nil {
			a.logger.Info("native preset save: refused", "host", host, "slot", slot, "name", name, "err", err)
		} else {
			a.logger.Info("native preset save: stored", "host", host, "slot", slot, "name", name)
		}
	}
	return err
}

// SavePandoraStationPreset stores a Pandora station from the speaker's station
// list on a key without starting it (#1595). The app sends the item the list
// carried; the speaker agent fills in the account the speaker holds, the same
// item a box-to-box copy hands over.
func (a *App) SavePandoraStationPreset(host string, port int, slot int, name, location, typ, art string) error {
	if strings.TrimSpace(location) == "" {
		return fmt.Errorf("no station selected")
	}
	if strings.TrimSpace(typ) == "" {
		typ = "stationurl"
	}
	item, err := json.Marshal(map[string]string{
		"source": "PANDORA", "location": location, "itemType": typ, "itemName": name, "containerArt": art,
	})
	if err != nil {
		return err
	}
	err = a.boxPut(host, port, fmt.Sprintf("%s/%d", presetAPIPath, slot),
		Preset{Slot: slot, Name: name, Type: "native", Native: item})
	if a.logger != nil {
		if err != nil {
			a.logger.Info("pandora station preset save: refused", "host", host, "slot", slot, "name", name, "location", location, "err", err)
		} else {
			a.logger.Info("pandora station preset save: stored", "host", host, "slot", slot, "name", name, "location", location)
		}
	}
	return err
}

// LogSpotifySaveGate records what the app knew about this speaker's Spotify state
// when it decided whether to warn after a save. The three fields are "yes", "no"
// or "unknown", because "the speaker could not be asked" must stay separate from
// "the speaker said no": only the latter is a reason to warn, and the difference
// is invisible in a log that records neither (#976).
func (a *App) LogSpotifySaveGate(host string, slot int, canRecall, premiumRequired, notice string) {
	if a.logger == nil {
		return
	}
	a.logger.Info("spotify preset save gate", "host", host, "slot", slot,
		"canRecall", canRecall, "premiumRequired", premiumRequired, "notice", notice)
}

// presetRowSize is how many keys one row holds: the six hardware keys.
const presetRowSize = 6

// presetKeyName is what a slot is called in a text the user reads (discussion
// #3042): "3" for key 3, "33" for key 3 pressed twice, so slots 7..12 are 11 to
// 66. The agent's twin is presets.KeyName, the frontend's keyNum.
func presetKeyName(slot int) string {
	if slot > presetRowSize && slot <= 2*presetRowSize {
		return strconv.Itoa((slot - presetRowSize) * 11)
	}
	return strconv.Itoa(slot)
}

// presetRowsFromVersion reads how many rows of keys an agent keeps from its
// /api/agent/version answer: 2 when it reports presetRows "2" (slots 7 to 12
// are the keys pressed twice, #1110), 1 for every agent that predates it.
func presetRowsFromVersion(ver map[string]string) int {
	if ver != nil && ver["presetRows"] == "2" {
		return 2
	}
	return 1
}

// boxPresetMaxSlot is the highest slot the speaker's agent accepts. A speaker
// that cannot be asked is treated as one row: a row-2 key written to an
// agent without it is refused, so nothing is gained by guessing high.
func (a *App) boxPresetMaxSlot(host string, port int) int {
	ver, err := a.BoxAgentVersion(host, port)
	if err != nil {
		return presetRowSize
	}
	return presetRowSize * presetRowsFromVersion(ver)
}

// presetsUpTo keeps the named presets on slots 1..maxSlot, in their order. It
// is the filter of every path that writes a whole set onto a speaker: the
// copy to another speaker, the backup restore and the keys kept across a
// reinstall.
func presetsUpTo(presets []Preset, maxSlot int) []Preset {
	var out []Preset
	for _, p := range presets {
		if p.Slot < 1 || p.Slot > maxSlot || p.Name == "" {
			continue
		}
		out = append(out, p)
	}
	return out
}

// CopyPresetsAcrossBoxes copies every preset from a source speaker to a target
// speaker, preserving radio vs Spotify type and all fields, then re-syncs the
// target's hardware keys so buttons 1-6 reflect the copy. Both rows of keys
// (slots 1-12, #1110) go across when the target's agent keeps the second
// row; a target without it gets row 1 only and the app says so. Used by the
// box-to-box preset copy so the user does not have to re-enter stations on
// every speaker. Returns the number of presets copied.
func (a *App) CopyPresetsAcrossBoxes(srcHost string, srcPort int, dstHost string, dstPort int) (int, error) {
	if srcHost == "" || dstHost == "" {
		return 0, fmt.Errorf("source and target host are required")
	}
	if srcHost == dstHost {
		return 0, fmt.Errorf("source and target are the same speaker")
	}
	presets, err := a.GetPresets(srcHost, srcPort)
	if err != nil {
		return 0, fmt.Errorf("read source presets: %w", err)
	}
	// Wait for the target before writing anything to it. The natural order of
	// work is "update this speaker, then put my stations on it", and an update
	// ends in a reboot: the speaker answers pings while its agent is not
	// listening yet. Every slot then failed in turn, each one logged and
	// skipped so the transfer could continue, and the user was left with a
	// speaker whose store was simply empty. Seen whole in a 2026-08-08 bundle
	// from a twelve-speaker household: a copy started 72 seconds after the
	// target booted lost all six slots, and a second one six minutes after
	// another box booted lost two of six.
	//
	// Waiting is the entire fix. Nothing here is expensive or invasive, and a
	// speaker that never comes back is worth one clear refusal rather than six
	// separate failures and an empty result.
	if err := a.waitCopyTargetReady(dstHost, dstPort); err != nil {
		return 0, err
	}
	// The set the transfer is about: the same filter the per-slot loop applies,
	// up to the last slot the target keeps.
	maxSlot := a.boxPresetMaxSlot(dstHost, dstPort)
	set := presetsUpTo(presets, maxSlot)
	if dropped := len(presetsUpTo(presets, 2*presetRowSize)) - len(set); dropped > 0 {
		a.logger.Info("copy presets: the target keeps one row of keys, the keys pressed twice stay on the source",
			"src", srcHost, "dst", dstHost, "notCopied", dropped)
	}
	copied := 0
	var slotErrs []string
	if len(set) > 0 {
		// Whole set in ONE request when the target's agent knows the bulk
		// endpoint. That is not a speed optimisation: writing the slots one at
		// a time made the target judge each write against a half-written store,
		// so transferring the same six stations in a different order collided
		// with itself and failed (#882). One request also means one NAND write
		// on the speaker instead of six.
		supported, err := a.putPresetsBulk(dstHost, dstPort, set)
		// A speaker can go away DURING the transfer. One re-wait and one retry
		// costs nothing on the happy path, same as the per-slot path below.
		if err != nil && isTransportNotReady(err) {
			if werr := a.waitCopyTargetReady(dstHost, dstPort); werr == nil {
				supported, err = a.putPresetsBulk(dstHost, dstPort, set)
			}
		}
		switch {
		case supported && err == nil:
			copied = len(set)
		case supported:
			// The bulk write is all-or-nothing, so a refusal left the target
			// exactly as it was. Report it and stop: there is no partial
			// result to sync or to count.
			a.logger.Warn("copy presets: the target refused the whole set, nothing was written",
				"src", srcHost, "dst", dstHost, "slots", len(set), "err", err)
			return 0, err
		default:
			a.logger.Info("copy presets: target agent has no bulk preset endpoint, copying slot by slot",
				"src", srcHost, "dst", dstHost)
			copied, slotErrs = a.copyPresetsPerSlot(dstHost, dstPort, set)
		}
	}
	// Re-push the target's hardware keys so 1-6 on the speaker match the copy
	// (the keys pressed twice live in the agent's store only).
	if _, err := a.SyncBoxPresets(dstHost, dstPort); err != nil {
		a.logger.Warn("copy presets: target hardware sync failed", "src", srcHost, "dst", dstHost, "err", err)
	}
	// One line per run, success included. A successful copy used to leave no
	// trace, so the #882 bundle could not say which speaker a copy had gone
	// to; the box side had to answer that instead.
	a.logger.Info("copy presets: done", "src", srcHost, "dst", dstHost, "copied", copied, "slotErrs", len(slotErrs))
	// A copied Spotify preset is dead on a speaker that lacks the Spotify
	// login: the credential lives per box, so recalls there fail with
	// "speaker not logged into Spotify" until the user taps the target in the
	// Spotify app. Users rightly expect the copy to carry the login along
	// (Jens, 2026-07-10), so transfer the source's credential too, best-effort
	// - a transfer failure must not fail the preset copy (the presets DID
	// land; the recall error still tells the user the manual way).
	if hasSpotifyPreset(presets) {
		a.transferSpotifyLogins(srcHost, srcPort, dstHost, dstPort, spotifyAccountsOf(presets))
	}
	if len(slotErrs) > 0 {
		return copied, fmt.Errorf("%s", strings.Join(slotErrs, "; "))
	}
	return copied, nil
}

// presetConflictPrefix marks the one preset-transfer failure that has a
// friendly explanation instead of a raw status line: the target already holds
// the station on a key the transfer does not rewrite. The frontend parses this
// shape (copyreport.js) into a translated sentence, so it must stay stable.
const presetConflictPrefix = "already-on-slot: "

// presetConflictError is the agent's already-on-slot refusal: Name is already
// on the target's key Slot. PayloadSlot is the key of the written set that
// collided, when the agent says so (agents from the single-key copy on, #1551);
// zero otherwise. Error() is the stable shape copyreport.js parses.
type presetConflictError struct {
	Name        string
	Slot        int
	PayloadSlot int
}

func (e *presetConflictError) Error() string {
	return fmt.Sprintf("%s%q is already on key %d", presetConflictPrefix, e.Name, e.Slot)
}

// parsePresetConflict reads a 409 body; nil unless it is already-on-slot.
func parsePresetConflict(body []byte) *presetConflictError {
	var c struct {
		Code        string `json:"code"`
		Name        string `json:"name"`
		Slot        int    `json:"slot"`
		PayloadSlot int    `json:"payloadSlot"`
	}
	if json.Unmarshal(body, &c) != nil || c.Code != "already-on-slot" {
		return nil
	}
	return &presetConflictError{Name: c.Name, Slot: c.Slot, PayloadSlot: c.PayloadSlot}
}

// presetKeyWriteTimeout bounds a request in which the speaker registers its
// hardware keys before it answers (the bulk preset write and the key sync).
// The speaker writes them one at a time with a pause in between, which takes
// up to about 8 s for six keys; the shared 6 s client timeout cut that short
// and the copy was reported as done with keys missing on the speaker.
const presetKeyWriteTimeout = 30 * time.Second

// putPresetsBulk PUTs the whole preset set to the target's collection endpoint.
// supported is false when the target answers 404 or 405, i.e. it runs an agent
// older than the bulk endpoint and the caller must fall back to the per-slot
// loop. A 409 is turned into the stable already-on-slot message the frontend
// translates; every other failure keeps the usual status+body error.
func (a *App) putPresetsBulk(host string, port int, ps []Preset) (bool, error) {
	b, err := json.Marshal(ps)
	if err != nil {
		return true, err
	}
	resp, err := a.boxDoTimeout(host, port, http.MethodPut, presetAPIPath, "application/json", string(b), presetKeyWriteTimeout)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return false, nil
	}
	if resp.StatusCode == http.StatusConflict {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		if c := parsePresetConflict(body); c != nil {
			return true, c
		}
		return true, fmt.Errorf("status %d: %s", resp.StatusCode, string(body))
	}
	if resp.StatusCode >= 400 {
		return true, readHTTPError(resp)
	}
	return true, nil
}

// copyPresetsPerSlot is the original slot-by-slot transfer, kept for target
// speakers running an agent without the bulk endpoint. Returns how many slots
// landed and one message per rejected slot.
func (a *App) copyPresetsPerSlot(dstHost string, dstPort int, set []Preset) (int, []string) {
	copied := 0
	var slotErrs []string
	for _, p := range set {
		// PUT the source preset verbatim (via boxPut, so the target's port
		// fallback applies too) so radio, Spotify and queue presets keep all
		// their fields (type, uri, account, art, bitrate, shuffle, items)
		// with no field mapping. A rejected slot is reported but must not
		// abort the transfer: the remaining slots still copy.
		err := a.boxPut(dstHost, dstPort, fmt.Sprintf("%s/%d", presetAPIPath, p.Slot), p)
		// A speaker can also go away DURING the copy: the same bundle shows a
		// target that took six slots and dropped two of them mid-run. One
		// re-wait and one retry costs nothing on the happy path and turns that
		// into a complete transfer.
		if err != nil && isTransportNotReady(err) {
			if werr := a.waitCopyTargetReady(dstHost, dstPort); werr == nil {
				err = a.boxPut(dstHost, dstPort, fmt.Sprintf("%s/%d", presetAPIPath, p.Slot), p)
			}
		}
		if err != nil {
			a.logger.Warn("copy presets: slot rejected by the target",
				"dst", dstHost, "slot", p.Slot, "type", p.Type, "err", err)
			slotErrs = append(slotErrs, fmt.Sprintf("key %s (%s): %v", presetKeyName(p.Slot), p.Name, err))
			continue
		}
		copied++
	}
	return copied, slotErrs
}

// hasSpotifyPreset reports whether any preset in the set is a Spotify one.
func hasSpotifyPreset(presets []Preset) bool {
	for _, p := range presets {
		if p.Type == "spotify" {
			return true
		}
	}
	return false
}

// transferSpotifyCredential is the transfer for an older agent on either side
// (transferSpotifyLogins is the current one): it copies the source speaker's active Spotify login
// to the target (the agent's credential endpoints: GET exports the blob, POST
// imports it and restarts the engine so the login is live immediately).
// Best-effort by contract: every failure is logged and swallowed. A target
// that already has the SAME account keeps it (the import is idempotent); a
// target on a different account gets the source's login, which matches the
// user intent of copying that source's presets.
func (a *App) transferSpotifyCredential(srcHost string, srcPort int, dstHost string, dstPort int) {
	// The agent serves this on /spotify/credential (same endpoint
	// SyncSpotifyLogin uses). This function called /api/spotify/credential for
	// weeks, which the agent's catch-all index answered with 200 + HTML: the
	// copy then logged success while transferring nothing, and every copied
	// Spotify preset stayed dead until the user picked the target in the
	// Spotify app once. Newer agents alias both spellings, but use the
	// canonical path so older agents in the field work too.
	resp, err := a.boxDo(srcHost, srcPort, http.MethodGet, "/spotify/credential", "", "")
	if err != nil {
		a.logger.Warn("copy presets: source Spotify credential not readable", "src", srcHost, "err", err)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		// 404 = no login stored on the source; nothing to transfer.
		a.logger.Info("copy presets: source has no stored Spotify login, skipping credential transfer", "src", srcHost, "status", resp.StatusCode)
		return
	}
	// Guard against ever falling through to a catch-all HTML page again: the
	// credential endpoint answers application/octet-stream, an index answers
	// text/html. Posting HTML onward would corrupt the target's login.
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/octet-stream") {
		a.logger.Warn("copy presets: source answered the credential read with the wrong content type, not transferring", "src", srcHost, "contentType", ct)
		return
	}
	blob, err := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if err != nil || len(blob) == 0 {
		a.logger.Warn("copy presets: reading the Spotify credential failed", "src", srcHost, "err", err)
		return
	}
	postResp, err := a.boxDo(dstHost, dstPort, http.MethodPost, "/spotify/credential", "application/octet-stream", string(blob))
	if err != nil {
		a.logger.Warn("copy presets: Spotify credential transfer to the target failed", "dst", dstHost, "err", err)
		return
	}
	defer postResp.Body.Close()
	if postResp.StatusCode >= 400 {
		a.logger.Warn("copy presets: target rejected the Spotify credential", "dst", dstHost, "status", postResp.StatusCode)
		return
	}
	a.logger.Info("copy presets: Spotify login transferred with the presets", "src", srcHost, "dst", dstHost)
}

// MovePreset takes the station on key `from` over to key `to`, replacing
// whatever `to` held. It is what the app offers when a save is refused because
// the station is already on another key: the refusal itself stays (silently
// deleting the other key is what wiped users' presets, #836), and this is the
// user saying "then move it" (discussions #709 and #925).
//
// The speaker does it in one store write. An agent too old to know the move
// endpoint gets the two-step fallback below, which is the only place the app
// itself has to be careful about not losing the preset.
func (a *App) MovePreset(host string, port int, from, to int) error {
	body, err := json.Marshal(map[string]int{"from": from, "to": to})
	if err != nil {
		return err
	}
	resp, err := a.boxDo(host, port, http.MethodPost, presetMoveAPIPath, "application/json", string(body))
	if err != nil {
		return err
	}
	// An agent without the endpoint answers 404; nothing else does, because the
	// path is off the prefix its catch-all owns.
	older := resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed
	if !older && resp.StatusCode >= 400 {
		defer resp.Body.Close()
		return readHTTPError(resp)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	resp.Body.Close()
	if !older {
		a.logger.Info("preset move: done on the speaker", "box", host, "from", from, "to", to)
		return nil
	}
	// The desktop app updates independently of the on-box agent, so a user can
	// have this button in front of a speaker that has never heard of the move
	// endpoint. Do it from here in that case, in the order that cannot lose the
	// preset: read it first, hold it, clear the old key, write the new one, and
	// put it back on the old key if the write is refused.
	a.logger.Info("preset move: this speaker's agent has no move endpoint, moving it from here",
		"box", host, "from", from, "to", to)
	ps, err := a.GetPresets(host, port)
	if err != nil {
		return err
	}
	var moving *Preset
	for i := range ps {
		if ps[i].Slot == from {
			moving = &ps[i]
			break
		}
	}
	if moving == nil {
		return fmt.Errorf("key %s holds no preset to move", presetKeyName(from))
	}
	if err := a.DeletePreset(host, port, from); err != nil {
		return err
	}
	moved := *moving
	moved.Slot = to
	if err := a.boxPut(host, port, fmt.Sprintf("%s/%d", presetAPIPath, to), moved); err != nil {
		restore := *moving
		restore.Slot = from
		if rerr := a.boxPut(host, port, fmt.Sprintf("%s/%d", presetAPIPath, from), restore); rerr != nil {
			a.logger.Error("preset move: the new key was refused AND the station could not be put back",
				"box", host, "from", from, "to", to, "err", err, "restoreErr", rerr)
			return fmt.Errorf("the station could not be moved to key %s and could not be put back on key %s: %w", presetKeyName(to), presetKeyName(from), errors.Join(err, rerr))
		}
		a.logger.Warn("preset move: the new key was refused, the station is back on its old key",
			"box", host, "from", from, "to", to, "err", err)
		return err
	}
	// The hardware keys are written by the agent on each save, but the old key
	// was deleted through the app, so re-push the set to be sure buttons 1-6
	// match the store.
	if _, err := a.SyncBoxPresets(host, port); err != nil {
		a.logger.Warn("preset move: hardware key sync failed", "box", host, "err", err)
	}
	return nil
}

// SwapPresets lets two keys of one speaker that both hold something trade
// places, in one write on the speaker. There is no fallback for an agent
// without the endpoint (404, the dialog asks for an update): done from here, a break halfway could lose a key.
func (a *App) SwapPresets(host string, port int, from, to int) error {
	body, err := json.Marshal(map[string]int{"from": from, "to": to})
	if err != nil {
		return err
	}
	resp, err := a.boxDo(host, port, http.MethodPost, "/api/box/preset-swap", "application/json", string(body))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return readHTTPError(resp)
	}
	a.logger.Info("preset swap: done on the speaker", "box", host, "from", from, "to", to)
	return nil
}

// DeletePreset does DELETE /api/presets/<slot>.
func (a *App) DeletePreset(host string, port int, slot int) error {
	resp, err := a.boxDo(host, port, http.MethodDelete, fmt.Sprintf("/api/presets/%d", slot), "", "")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return readHTTPError(resp)
	}
	return nil
}

// copyTargetSettleWindow / copyTargetSettleStep bound the wait for a copy
// target's agent. Matched to the OTA preflight's window, and for the same
// reason: a speaker that has just rebooted has its agent answering well inside
// two minutes, and the copy is normally started right after an update.
const (
	copyTargetSettleWindow = 2 * time.Minute
	copyTargetSettleStep   = 3 * time.Second
)

// copyTargetProbe is a seam. The readiness check reaches the agent on its two
// fixed firmware ports, which httptest cannot hand out, so a test that did not
// replace this would silently take the "never ready" path and prove nothing.
var copyTargetProbe func(a *App, host string, port int) bool

// waitCopyTargetReady blocks until the target speaker's agent answers, or the
// settle window runs out. Returns nil as soon as it is ready.
//
// The error deliberately does not mention firewalls. The app has just been
// talking to this speaker (that is how the user picked it as a copy target),
// so the one explanation the old message pushed is the one explanation that
// cannot be true.
func (a *App) waitCopyTargetReady(host string, port int) error {
	ready := func() bool {
		if copyTargetProbe != nil {
			return copyTargetProbe(a, host, port)
		}
		return a.waitAgentReady(host, port)
	}
	if ready() {
		return nil
	}
	a.logger.Info("copy presets: target is not answering yet, waiting for it to finish starting up",
		"dst", host, "window", copyTargetSettleWindow)
	deadline := time.Now().Add(copyTargetSettleWindow)
	for time.Now().Before(deadline) {
		select {
		case <-a.appCtx().Done():
			return fmt.Errorf("copy cancelled while waiting for %s", host)
		case <-time.After(copyTargetSettleStep):
		}
		if ready() {
			a.logger.Info("copy presets: target settled, starting the transfer", "dst", host)
			return nil
		}
	}
	a.logger.Warn("copy presets: target never answered within the settle window; nothing was written",
		"dst", host, "window", copyTargetSettleWindow)
	return fmt.Errorf("the target speaker is not answering yet. It is probably still starting up after an update: wait until it plays again, then copy the presets once more")
}
