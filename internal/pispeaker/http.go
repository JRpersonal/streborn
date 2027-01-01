package pispeaker

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"

	"github.com/JRpersonal/streborn/internal/netutil"
	"github.com/JRpersonal/streborn/internal/presets"
	"github.com/JRpersonal/streborn/internal/streamsource"
	"github.com/JRpersonal/streborn/internal/webui"
)

// Handler returns the agent-style HTTP API the ST Reborn desktop app and the
// phone remote talk to on port 8888. It covers the subset of the real agent's
// endpoints that a Raspberry Pi speaker can honour and answers every other
// /api/ path with a JSON 501 (or 409 for the agent-update endpoints) instead
// of a 404: the app treats any 404 under /api/ as "this is not an STR agent"
// and stops talking to the speaker.
//
// The root path serves the ordinary ST Reborn phone remote (webui.PhoneSite),
// the same page a SoundTouch speaker serves. The page reads piSpeaker "true"
// from /api/agent/version and hides the keys, which a Pi has no hardware for.
func (s *Speaker) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/agent/version", s.handleAgentVersion)
	mux.HandleFunc("GET /api/status", s.handleStatus)
	mux.HandleFunc("GET /api/nowplaying", s.handleNowPlayingJSON)
	mux.HandleFunc("GET /api/position", s.handlePosition)
	mux.HandleFunc("POST /api/play", s.handlePlay)
	mux.HandleFunc("POST /api/play/{slot}", s.handlePlaySlot)
	mux.HandleFunc("POST /api/pause", s.handlePause)
	mux.HandleFunc("POST /api/resume", s.handleResume)
	mux.HandleFunc("POST /api/stop", s.handleStop)

	mux.HandleFunc("GET /api/presets", s.handlePresetsList)
	mux.HandleFunc("PUT /api/presets", s.handlePresetsBulkPut)
	mux.HandleFunc("GET /api/presets/{slot}", s.handlePresetGet)
	mux.HandleFunc("PUT /api/presets/{slot}", s.handlePresetPut)
	mux.HandleFunc("PATCH /api/presets/{slot}", s.handlePresetRename)
	mux.HandleFunc("DELETE /api/presets/{slot}", s.handlePresetDelete)
	mux.HandleFunc("POST /api/box/preset-move", s.handlePresetMove)

	mux.HandleFunc("GET /api/box/settings", s.handleBoxSettings)
	mux.HandleFunc("GET /api/box/volume", s.handleBoxVolumeGet)
	mux.HandleFunc("PUT /api/box/volume", s.handleBoxVolumePut)
	mux.HandleFunc("POST /api/box/mute", s.handleBoxMute)
	mux.HandleFunc("PUT /api/box/name", s.handleBoxName)
	mux.HandleFunc("PUT /api/box/source", s.handleBoxSource)
	mux.HandleFunc("PUT /api/box/bass", s.handleBoxBass)
	mux.HandleFunc("GET /api/box/levels", s.handleBoxLevels)
	mux.HandleFunc("GET /api/box/balance", s.handleBoxBalance)
	mux.HandleFunc("GET /api/box/zone", s.handleBoxZone)
	mux.HandleFunc("POST /api/box/power", s.handleBoxPower)
	mux.HandleFunc("POST /api/box/wake", s.handleBoxWake)

	mux.HandleFunc("GET /api/region", s.handleRegionGet)
	mux.HandleFunc("PUT /api/region", s.handleRegionPut)
	mux.HandleFunc("GET /api/recent", s.handleRecentGet)
	mux.HandleFunc("DELETE /api/recent", s.handleRecentDelete)
	mux.HandleFunc("GET /api/stream/title", s.handleStreamTitle)
	mux.HandleFunc("GET /api/stream/title-swap", s.handleStreamTitleSwapGet)
	mux.HandleFunc("POST /api/stream/title-swap", s.handleStreamTitleSwapPost)
	mux.HandleFunc("GET /api/stream/bitrate", s.handleStreamBitrate)
	mux.HandleFunc("GET /api/stream-status", s.handleStreamStatus)
	mux.HandleFunc("GET /api/queue", s.handleQueueGet)
	mux.HandleFunc("GET /api/queue/mode", s.handleQueueMode)
	mux.HandleFunc("GET /api/stick/status", s.handleStickStatus)
	mux.HandleFunc("GET /api/debug/state", s.handleDebugState)

	// The phone page's stream source browsing (docs/STREAM-SOURCE.md): a
	// SiriusXM server in the home network, the same handlers and contract the
	// stick agent serves (internal/streamsource). The LAN-only gate is the
	// GuardHandler around this mux in cmd/pi. The client allows a sidecar on
	// this same machine (its LAN address is one of ours) and follows no
	// redirects.
	streamSource := s.streamSourceClient()
	mux.HandleFunc("GET /api/streamsource/stations", streamsource.StationsHandler(s.logger, streamSource))
	mux.HandleFunc("GET /api/streamsource/playback", streamsource.PlaybackHandler(s.logger, streamSource))

	// The phone remote: the page at "/", plus its PWA manifest, icons and
	// share registry, stamped with this speaker's name.
	webui.NewPhoneSite(s.Name).Register(mux)
	mux.HandleFunc("/api/", s.handleUnsupported)
	return mux
}

// streamSourceClient returns the HTTP client for the phone page's stream
// source calls: the test client set on the Speaker, or netutil.GuardedClient
// with no redirect followed. The guard refuses loopback and link-local
// targets, while the Pi's own LAN address stays allowed because the sidecar
// may run on this same machine.
func (s *Speaker) streamSourceClient() *http.Client {
	if s.streamSourceHTTPClient != nil {
		return s.streamSourceHTTPClient
	}
	c := netutil.GuardedClient(streamsource.ClientTimeout)
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return c
}

// ---- JSON helpers ----

func writeJSON(w http.ResponseWriter, code int, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		b = []byte(`{"error":"response could not be encoded"}`)
		code = http.StatusInternalServerError
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_, _ = w.Write(b)
}

func writeRefusal(w http.ResponseWriter, ref *Refusal) {
	writeJSON(w, ref.Status, map[string]any{"error": ref.Message, "code": ref.Code})
}

// writeError turns any error into the app-facing answer: a *Refusal keeps its
// status, code and message; anything else becomes a 500 with the text.
func writeError(w http.ResponseWriter, err error) {
	var ref *Refusal
	if errors.As(err, &ref) {
		writeRefusal(w, ref)
		return
	}
	writeRefusal(w, refuse(http.StatusInternalServerError, "internal", err.Error()))
}

// readJSONBody reads a bounded JSON body into dst. An empty body is accepted
// (dst keeps its zero value) because several agent endpoints take an optional
// body. It writes the error answer itself and returns false on failure.
func readJSONBody(w http.ResponseWriter, r *http.Request, limit int64, dst any) bool {
	if r.Body == nil {
		return true
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil {
		writeRefusal(w, refuse(http.StatusRequestEntityTooLarge, "body-too-large", "request body too large"))
		return false
	}
	if len(bytes.TrimSpace(body)) == 0 {
		return true
	}
	if err := json.Unmarshal(body, dst); err != nil {
		writeRefusal(w, refuse(http.StatusBadRequest, "invalid-json", "invalid JSON: "+err.Error()))
		return false
	}
	return true
}

// ---- Agent endpoints ----

func (s *Speaker) handleAgentVersion(w http.ResponseWriter, _ *http.Request) {
	snap := s.Snapshot()
	writeJSON(w, http.StatusOK, map[string]string{
		"version":        s.version,
		"build":          s.build,
		"friendlyName":   snap.Name,
		"model":          snap.Model,
		"presetRows":     strconv.Itoa(presets.Rows),
		"nowPlayingJSON": "true",
		"piSpeaker":      "true",
	})
}

func (s *Speaker) handleStatus(w http.ResponseWriter, _ *http.Request) {
	snap := s.Snapshot()
	if snap.Muted {
		w.Header().Set("X-STR-Muted", "1")
	} else {
		w.Header().Set("X-STR-Muted", "0")
	}
	w.Header().Set("X-STR-Volume", strconv.Itoa(snap.Volume))
	w.Header().Set("Content-Type", "text/xml; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, s.NowPlayingXML())
}

func (s *Speaker) handleNowPlayingJSON(w http.ResponseWriter, _ *http.Request) {
	snap := s.Snapshot()
	out := nowPlayingDoc{Source: snap.Source, PlayStatus: snap.PlayStatus}
	if snap.Track != nil && !snap.Standby && snap.Source != SourceInvalid && snap.Source != SourceStandby {
		t := snap.Track
		out.Title = t.Title
		out.Artist = t.Artist
		out.Album = t.Album
		out.Station = t.Title
		out.ItemName = t.Title
		out.Art = t.Art
		out.Location = t.URL
	}
	muted := snap.Muted
	out.Muted = &muted
	if pos, dur, ok := s.Position(); ok {
		out.PositionSec = &pos
		if dur > 0 {
			out.DurationSec = &dur
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// handlePosition answers GET /api/position in the TrackPosition shape the
// desktop app decodes: ok=false with clock "none" (both numbers -1 there)
// means this speaker has no clock for what plays.
func (s *Speaker) handlePosition(w http.ResponseWriter, _ *http.Request) {
	pos, dur, ok := s.Position()
	if !ok {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": false, "positionSec": 0, "durationSec": 0, "seekable": false, "clock": "none",
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "positionSec": pos, "durationSec": dur, "seekable": false, "clock": "speaker",
	})
}

func (s *Speaker) handlePlay(w http.ResponseWriter, r *http.Request) {
	var req struct {
		URL         string `json:"url"`
		Title       string `json:"title"`
		Icon        string `json:"icon"`
		Mime        string `json:"mime"`
		DurationSec int    `json:"duration_sec"`
		Artist      string `json:"artist"`
		Album       string `json:"album"`
		Homepage    string `json:"homepage"`
	}
	if !readJSONBody(w, r, 1<<16, &req) {
		return
	}
	if strings.TrimSpace(req.URL) == "" {
		writeRefusal(w, refuse(http.StatusBadRequest, "url-missing", "url required"))
		return
	}
	t := Track{
		URL:         req.URL,
		Title:       req.Title,
		Artist:      req.Artist,
		Album:       req.Album,
		Art:         req.Icon,
		Mime:        req.Mime,
		DurationSec: req.DurationSec,
		Homepage:    req.Homepage,
		// The same rule the agent uses: a request with a MIME is a library
		// file, one without is a radio stream.
		IsRadio: req.Mime == "",
	}
	if err := s.Play(r.Context(), t); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "playing", "url": strings.TrimSpace(req.URL)})
}

func (s *Speaker) handlePlaySlot(w http.ResponseWriter, r *http.Request) {
	slot, err := strconv.Atoi(r.PathValue("slot"))
	if err != nil || !presets.ValidSlot(slot) {
		writeRefusal(w, refuse(http.StatusBadRequest, "invalid-slot", "invalid slot, must be 1-12"))
		return
	}
	p, err := s.PlaySlot(r.Context(), slot)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "playing", "slot": p.Slot, "name": p.Name})
}

func (s *Speaker) handlePause(w http.ResponseWriter, _ *http.Request) {
	if err := s.Pause(); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Speaker) handleResume(w http.ResponseWriter, r *http.Request) {
	if err := s.Resume(r.Context()); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Speaker) handleStop(w http.ResponseWriter, _ *http.Request) {
	if err := s.Stop(); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// ---- Presets ----

// prepareRadioPreset normalises a preset the Pi can store and returns the
// refusal for anything that needs an engine a Pi speaker does not have.
// Radio presets (and direct-URL track presets, which are stored with type
// "radio" plus a length) are kept; Spotify, folder queues and native service
// stations are refused with a code the desktop app shows as a clear message.
func prepareRadioPreset(p *presets.Preset) *Refusal {
	if p.Type == "" {
		p.Type = "radio"
	}
	switch p.Type {
	case "radio":
		p.StreamURL = strings.TrimSpace(p.StreamURL)
		p.Name = strings.TrimSpace(p.Name)
		if p.StreamURL == "" {
			return refuse(http.StatusUnprocessableEntity, "stream-url-missing", "This preset has no playable stream.")
		}
		if !isHTTPURL(p.StreamURL) {
			return refuse(http.StatusUnprocessableEntity, "stream-url-invalid", "This preset has no playable stream.")
		}
		if p.Name == "" {
			p.Name = hostOf(p.StreamURL)
		}
		// Keep the radio metadata fields the apps use; drop unrelated types'
		// payloads so a preset copied from a SoundTouch box is stored clean.
		p.Items = nil
		p.Native = nil
		p.Folder = nil
		p.Track = nil
		p.URI = ""
		p.Account = ""
		p.Shuffle = false
		p.Repeat = false
		p.RepeatMode = ""
		if p.DurationSec < 0 {
			p.DurationSec = 0
		}
	case "spotify":
		return refuse(http.StatusUnprocessableEntity, "unsupported-on-pi",
			"Spotify presets are not supported on the Raspberry Pi speaker. It plays internet radio and direct stream URLs.")
	case "queue":
		return refuse(http.StatusUnprocessableEntity, "unsupported-on-pi",
			"Folder presets are not supported on the Raspberry Pi speaker. Play a single track from the Library instead.")
	case presets.TypeNative:
		return refuse(http.StatusUnprocessableEntity, "unsupported-on-pi",
			"This music service is not available on the Raspberry Pi speaker.")
	default:
		return refuse(http.StatusUnprocessableEntity, "unsupported-on-pi",
			"This preset type is not supported on the Raspberry Pi speaker.")
	}
	return nil
}

// sameStation reports whether two radio presets point at the same stream.
func sameStation(a, b presets.Preset) bool {
	return a.StreamURL != "" && a.StreamURL == b.StreamURL
}

// handlePresetsList answers GET /api/presets with the stored presets in slot
// order (the store keeps them in insertion order; the app sorts by slot).
func (s *Speaker) handlePresetsList(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.presets.All())
}

func (s *Speaker) handlePresetGet(w http.ResponseWriter, r *http.Request) {
	slot, err := strconv.Atoi(r.PathValue("slot"))
	if err != nil || !presets.ValidSlot(slot) {
		writeRefusal(w, refuse(http.StatusBadRequest, "invalid-slot", "invalid slot, must be 1-12"))
		return
	}
	p, ok := s.presets.Get(slot)
	if !ok {
		// Not a 404: the app reads any 404 under /api/ as "not an STR agent"
		// and would drop the speaker's cached port.
		writeRefusal(w, refuse(http.StatusConflict, "preset-not-set", "preset not set"))
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Speaker) handlePresetPut(w http.ResponseWriter, r *http.Request) {
	slot, err := strconv.Atoi(r.PathValue("slot"))
	if err != nil || !presets.ValidSlot(slot) {
		writeRefusal(w, refuse(http.StatusBadRequest, "invalid-slot", "invalid slot, must be 1-12"))
		return
	}
	var p presets.Preset
	if !readJSONBody(w, r, 1<<20, &p) {
		return
	}
	p.Slot = slot
	if ref := prepareRadioPreset(&p); ref != nil {
		writeRefusal(w, ref)
		return
	}
	for _, other := range s.presets.All() {
		if other.Slot != slot && sameStation(p, other) {
			writeJSON(w, http.StatusConflict, map[string]any{
				"error":       "This station is already on key " + presets.KeyName(other.Slot) + ".",
				"code":        "already-on-slot",
				"slot":        other.Slot,
				"name":        other.Name,
				"payloadSlot": slot,
			})
			return
		}
	}
	if err := s.presets.SetSlot(p); err != nil {
		writeRefusal(w, refuse(http.StatusInternalServerError, "store-failed", err.Error()))
		return
	}
	s.logger.Info("preset saved", "slot", slot, "name", p.Name)
	writeJSON(w, http.StatusOK, p)
}

func (s *Speaker) handlePresetsBulkPut(w http.ResponseWriter, r *http.Request) {
	var in []presets.Preset
	if !readJSONBody(w, r, presets.MaxSlot<<20, &in) {
		return
	}
	if len(in) == 0 {
		writeRefusal(w, refuse(http.StatusBadRequest, "presets-empty", "empty preset set"))
		return
	}
	if len(in) > presets.MaxSlot {
		writeRefusal(w, refuse(http.StatusBadRequest, "presets-too-many", "too many presets, at most "+strconv.Itoa(presets.MaxSlot)))
		return
	}
	inPayload := make(map[int]bool, len(in))
	for i := range in {
		p := &in[i]
		if !presets.ValidSlot(p.Slot) {
			writeRefusal(w, refuse(http.StatusBadRequest, "invalid-slot", "invalid slot, must be 1-12"))
			return
		}
		if inPayload[p.Slot] {
			writeRefusal(w, refuse(http.StatusBadRequest, "slot-duplicate", "slot "+strconv.Itoa(p.Slot)+" appears twice"))
			return
		}
		inPayload[p.Slot] = true
		if ref := prepareRadioPreset(p); ref != nil {
			writeJSON(w, ref.Status, map[string]any{"error": ref.Message, "code": ref.Code, "slot": p.Slot})
			return
		}
	}
	for i := range in {
		for j := i + 1; j < len(in); j++ {
			if !sameStation(in[i], in[j]) {
				continue
			}
			writeJSON(w, http.StatusConflict, map[string]any{
				"error":       "This station is already on key " + presets.KeyName(in[i].Slot) + ".",
				"code":        "already-on-slot",
				"slot":        in[i].Slot,
				"name":        in[i].Name,
				"payloadSlot": in[j].Slot,
			})
			return
		}
	}
	for _, other := range s.presets.All() {
		if inPayload[other.Slot] {
			continue
		}
		for _, p := range in {
			if !sameStation(p, other) {
				continue
			}
			writeJSON(w, http.StatusConflict, map[string]any{
				"error":       "This station is already on key " + presets.KeyName(other.Slot) + ".",
				"code":        "already-on-slot",
				"slot":        other.Slot,
				"name":        other.Name,
				"payloadSlot": p.Slot,
			})
			return
		}
	}
	if err := s.presets.SetSlots(in); err != nil {
		writeRefusal(w, refuse(http.StatusInternalServerError, "store-failed", err.Error()))
		return
	}
	slots := make([]int, 0, len(in))
	for _, p := range in {
		slots = append(slots, p.Slot)
	}
	s.logger.Info("presets saved in bulk", "count", len(in), "slots", slots)
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "written": len(in), "slots": slots})
}

func (s *Speaker) handlePresetRename(w http.ResponseWriter, r *http.Request) {
	slot, err := strconv.Atoi(r.PathValue("slot"))
	if err != nil || !presets.ValidSlot(slot) {
		writeRefusal(w, refuse(http.StatusBadRequest, "invalid-slot", "invalid slot, must be 1-12"))
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if !readJSONBody(w, r, 4096, &req) {
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		writeRefusal(w, refuse(http.StatusBadRequest, "name-empty", "name empty"))
		return
	}
	if r := []rune(name); len(r) > 200 {
		name = string(r[:200])
	}
	p, ok := s.presets.Get(slot)
	if !ok {
		writeRefusal(w, refuse(http.StatusConflict, "preset-not-set", "preset not set"))
		return
	}
	p.Name = name
	if err := s.presets.SetSlot(p); err != nil {
		writeRefusal(w, refuse(http.StatusInternalServerError, "store-failed", err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Speaker) handlePresetDelete(w http.ResponseWriter, r *http.Request) {
	slot, err := strconv.Atoi(r.PathValue("slot"))
	if err != nil || !presets.ValidSlot(slot) {
		writeRefusal(w, refuse(http.StatusBadRequest, "invalid-slot", "invalid slot, must be 1-12"))
		return
	}
	if err := s.presets.RemoveSlot(slot); err != nil {
		writeRefusal(w, refuse(http.StatusInternalServerError, "store-failed", err.Error()))
		return
	}
	s.logger.Info("preset deleted", "slot", slot)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Speaker) handlePresetMove(w http.ResponseWriter, r *http.Request) {
	var req struct {
		From int `json:"from"`
		To   int `json:"to"`
	}
	if !readJSONBody(w, r, 1024, &req) {
		return
	}
	if !presets.ValidSlot(req.From) || !presets.ValidSlot(req.To) {
		writeRefusal(w, refuse(http.StatusBadRequest, "invalid-slot", "invalid slot, must be 1-12"))
		return
	}
	if req.From == req.To {
		writeRefusal(w, refuse(http.StatusBadRequest, "same-slot", "the station is already on that key"))
		return
	}
	moved, ok := s.presets.Get(req.From)
	if !ok {
		writeRefusal(w, refuse(http.StatusConflict, "preset-not-set", "preset not set"))
		return
	}
	moved.Slot = req.To
	if err := s.presets.MoveSlot(req.From, moved); err != nil {
		writeRefusal(w, refuse(http.StatusInternalServerError, "store-failed", err.Error()))
		return
	}
	s.logger.Info("preset moved", "from", req.From, "to", req.To, "name", moved.Name)
	writeJSON(w, http.StatusOK, moved)
}

// ---- Box settings / transport (the agent's /api/box/* proxy, emulated) ----

func (s *Speaker) handleBoxSettings(w http.ResponseWriter, _ *http.Request) {
	snap := s.Snapshot()
	ip, mac, ifname := lanInterface()
	info := map[string]any{
		"deviceID":         snap.DeviceID,
		"name":             snap.Name,
		"type":             "SoundTouch",
		"version":          s.version,
		"variant":          "PI",
		"moduleType":       "",
		"margeAccountUUID": "",
		"ipAddress":        ip,
		"countryCode":      snap.Region,
	}
	vol := map[string]any{"target": snap.Volume, "actual": snap.Volume, "muted": snap.Muted}
	bass := map[string]any{"target": 0, "actual": 0, "min": 0, "max": 0, "default": 0, "step": 0, "available": false}
	ifaces := []map[string]any{}
	if ip != "" || ifname != "" {
		ifaces = append(ifaces, map[string]any{
			"type": "WIFI", "name": ifname, "macAddress": mac, "ipAddress": ip,
			"ssid": "", "frequencyKHz": 0, "state": "NETWORK_CONNECTED", "signal": "good", "mode": "NORMAL",
		})
	}
	network := map[string]any{"wifiProfileCount": 0, "interfaces": ifaces}
	sources := []map[string]any{{
		"source":           SourceUPNP,
		"sourceAccount":    "UpnPUserName",
		"status":           "READY",
		"isLocal":          false,
		"multiroomallowed": false,
		"displayName":      "STR Pi",
	}}
	writeJSON(w, http.StatusOK, map[string]any{
		"info": info, "volume": vol, "bass": bass, "network": network, "sources": sources,
	})
}

func (s *Speaker) handleBoxVolumeGet(w http.ResponseWriter, _ *http.Request) {
	snap := s.Snapshot()
	writeJSON(w, http.StatusOK, map[string]any{"value": snap.Volume, "target": snap.Volume, "muted": snap.Muted})
}

func (s *Speaker) handleBoxVolumePut(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Value int `json:"value"`
	}
	if !readJSONBody(w, r, 256, &req) {
		return
	}
	v := s.SetVolume(req.Value)
	writeJSON(w, http.StatusOK, map[string]int{"value": v})
}

// handleBoxMute answers the app's mute button: POST /api/box/mute with an
// optional {"muted":bool} body; absent means "toggle".
func (s *Speaker) handleBoxMute(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Muted *bool `json:"muted"`
	}
	if !readJSONBody(w, r, 256, &req) {
		return
	}
	cur := s.Snapshot().Muted
	want := !cur
	if req.Muted != nil {
		want = *req.Muted
	}
	changed := want != cur
	if changed {
		if err := s.SetMuted(want); err != nil {
			writeError(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"muted": want, "changed": changed})
}

func (s *Speaker) handleBoxName(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if !readJSONBody(w, r, 1024, &req) {
		return
	}
	if strings.TrimSpace(req.Name) == "" {
		writeRefusal(w, refuse(http.StatusBadRequest, "name-empty", "name empty"))
		return
	}
	name, err := s.Rename(req.Name)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "name": name})
}

// handleBoxSource answers PUT /api/box/source. UPNP is a no-op (that is what
// this speaker plays), STANDBY powers it off, and every other input the app
// might offer (AUX, BLUETOOTH, ...) is refused with an explanation: the Pi
// has no such source of its own; its audio output is wired to the speaker.
func (s *Speaker) handleBoxSource(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Source string `json:"source"`
	}
	if !readJSONBody(w, r, 256, &req) {
		return
	}
	src := strings.ToUpper(strings.TrimSpace(req.Source))
	if src == "" {
		writeRefusal(w, refuse(http.StatusBadRequest, "source-missing", "source missing"))
		return
	}
	switch src {
	case SourceUPNP:
		writeJSON(w, http.StatusOK, map[string]string{"source": SourceUPNP})
	case SourceStandby:
		if err := s.Power(r.Context(), false); err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"source": SourceStandby})
	default:
		writeRefusal(w, refuse(http.StatusBadRequest, "unsupported-source",
			"This is a Raspberry Pi speaker: it has no "+src+" input of its own. Connect the Pi's audio output to your speaker or amplifier and choose that input there."))
	}
}

func (s *Speaker) handleBoxBass(w http.ResponseWriter, _ *http.Request) {
	writeRefusal(w, refuse(http.StatusBadRequest, "unsupported-on-pi", "Bass is not adjustable on the Raspberry Pi speaker."))
}

func (s *Speaker) handleBoxLevels(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"supported": false})
}

func (s *Speaker) handleBoxBalance(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"available": false, "min": 0, "max": 0, "default": 0, "target": 0, "actual": 0, "settable": false,
	})
}

func (s *Speaker) handleBoxZone(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"master": "", "senderIP": "", "members": []any{}, "permanent": false})
}

func (s *Speaker) handleBoxPower(w http.ResponseWriter, r *http.Request) {
	var req struct {
		On bool `json:"on"`
	}
	if !readJSONBody(w, r, 256, &req) {
		return
	}
	if err := s.Power(r.Context(), req.On); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"on": req.On})
}

func (s *Speaker) handleBoxWake(w http.ResponseWriter, r *http.Request) {
	woke := s.Snapshot().Standby
	if woke {
		if err := s.Power(r.Context(), true); err != nil {
			writeError(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]bool{"woke": woke, "on": true})
}

// ---- Region / recent / stream status / queue ----

func regionLanguage(cc string) string {
	if cc == "" {
		return ""
	}
	return strings.ToLower(cc)
}

func (s *Speaker) handleRegionGet(w http.ResponseWriter, _ *http.Request) {
	cc := s.Region()
	writeJSON(w, http.StatusOK, map[string]string{"country": cc, "language": regionLanguage(cc)})
}

func (s *Speaker) handleRegionPut(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Country string `json:"country"`
	}
	if !readJSONBody(w, r, 256, &req) {
		return
	}
	cc, err := s.SetRegion(req.Country)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"country": cc, "language": regionLanguage(cc)})
}

func (s *Speaker) handleRecentGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.recent.All())
}

func (s *Speaker) handleRecentDelete(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if all := q.Get("all"); all == "1" || all == "true" {
		s.recent.Clear()
		_ = s.recent.Flush()
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
		return
	}
	key, ts := q.Get("cardKey"), q.Get("ts")
	if key == "" || ts == "" {
		writeRefusal(w, refuse(http.StatusBadRequest, "recent-delete-invalid", "cardKey and ts required (or all=1)"))
		return
	}
	removed := s.recent.DeleteCardAt(key, ts)
	_ = s.recent.Flush()
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "removed": removed})
}

// handleStreamTitle: the Pi plays the station directly with mpv, so there is
// no STR stream proxy parsing ICY titles; the app shows the station name.
func (s *Speaker) handleStreamTitle(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"title": "", "swapped": false})
}

func (s *Speaker) handleStreamTitleSwapGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"stations": []string{}, "swapped": false})
}

func (s *Speaker) handleStreamTitleSwapPost(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"title": ""})
}

func (s *Speaker) handleStreamBitrate(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"bitrate": 0})
}

func (s *Speaker) handleStreamStatus(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Speaker) handleQueueGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"active": false, "items": []any{}})
}

func (s *Speaker) handleQueueMode(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"shuffle": false, "repeat": "off"})
}

func (s *Speaker) handleStickStatus(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"present": false})
}

func (s *Speaker) handleDebugState(w http.ResponseWriter, _ *http.Request) {
	snap := s.Snapshot()
	out := map[string]any{
		"piSpeaker":  true,
		"version":    s.version,
		"build":      s.build,
		"name":       snap.Name,
		"model":      snap.Model,
		"deviceID":   snap.DeviceID,
		"region":     snap.Region,
		"volume":     snap.Volume,
		"muted":      snap.Muted,
		"source":     snap.Source,
		"playStatus": snap.PlayStatus,
		"standby":    snap.Standby,
		"playError":  s.PlayError(),
		"track":      snap.Track,
	}
	if pos, dur, ok := s.Position(); ok {
		out["positionSec"] = pos
		out["durationSec"] = dur
	}
	writeJSON(w, http.StatusOK, out)
}

// handleUnsupported answers every /api/ path this speaker does not implement.
// It is deliberately not a 404 (see Handler): the app would take the speaker
// for a non-STR web server. The agent self-update endpoints get a 409 with
// the one instruction that applies to a Pi instead.
func (s *Speaker) handleUnsupported(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/agent/") {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": "This speaker runs on a Raspberry Pi: STR is updated on the Pi itself (git pull && make build-pi) and restarted there, not pushed from the app.",
			"code":  "update-on-pi",
		})
		return
	}
	writeJSON(w, http.StatusNotImplemented, map[string]any{
		"error": "not supported by the Raspberry Pi speaker: " + r.Method + " " + r.URL.Path,
		"code":  "unsupported-on-pi",
	})
}

// handleIndex serves the small status page the emulated Bose box API (:8090)
// serves at its root (statuspage.go). The agent API port (:8888) serves the
// ordinary phone remote (webui.PhoneSite).
func (s *Speaker) handleIndex(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, statusPage)
}

// lanInterface finds the first up, non-loopback interface with a usable LAN
// IPv4 address, for the box settings and /info answers.
func lanInterface() (ip, mac, name string) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return "", "", ""
	}
	for _, in := range ifaces {
		if in.Flags&net.FlagLoopback != 0 || in.Flags&net.FlagUp == 0 {
			continue
		}
		if netutil.IsGadgetIface(in.Name) {
			continue
		}
		addrs, _ := in.Addrs()
		for _, a := range addrs {
			ipnet, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip4 := ipnet.IP.To4()
			if ip4 == nil || !netutil.UsableLANIPv4(ip4) {
				continue
			}
			return ip4.String(), strings.ToUpper(hex.EncodeToString(in.HardwareAddr)), in.Name
		}
	}
	return "", "", ""
}
