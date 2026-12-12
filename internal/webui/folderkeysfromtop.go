package webui

import (
	"encoding/json"
	"io"
	"net/http"
	"os/exec"
)

// Library keys always start at track 1 (discussion #2488).
//
// Since v1.15.0 a key holding a music folder or playlist ("type":"queue")
// continues at the track its folder stopped on (folderplace.go, #1745). That
// is what an audiobook or a long album wants, and it stays the default. A
// household that uses its folder keys as playlists heard the same first
// songs as a "start" and wanted them back: a press of the key began at track
// 1, or at a random track with shuffle on, as before v1.15.0, without having
// to press it twice.
//
// This per-speaker switch brings that back. When it is on, every press of a
// folder key starts the folder from the top, whoever presses it: the
// speaker's own key, the app, the phone page, the second row's double press
// and a Recently-played card of the key all go through startFolderKeyLocked.
// The Library's "Play folder" starts at the top (or at the track it was
// asked for) either way: it never read a folder place.
//
// The places are still kept while the switch is on: they are a few bytes on
// NAND written when a folder stops, and switching the setting off again then
// continues where the key's folder last stopped rather than at a place from
// before the switch went on.

// defaultFolderKeysFromTopPath is the NAND flag file of the switch.
const defaultFolderKeysFromTopPath = "/mnt/nv/streborn/folder-keys-from-top"

// folderKeysFromTop reports whether a press of a folder key starts the folder
// from the top. Off by default: a missing, empty or damaged flag file keeps
// the v1.15.0 behaviour, the folder continuing where it stopped.
func (s *Server) folderKeysFromTop() bool {
	path := s.folderKeysFromTopPath
	if path == "" {
		path = defaultFolderKeysFromTopPath
	}
	return readBoolFlag(path, false)
}

// handleFolderKeysFromTop reads or sets the switch. GET answers
// {supported, enabled}; POST or PUT {"enabled":bool} persists it. The
// supported field is how the app tells this agent from an older one, which
// answers 404 and keeps the setting out of sight.
func (s *Server) handleFolderKeysFromTop(w http.ResponseWriter, r *http.Request) {
	if !isLocalRequest(r) {
		refuseLANOnly(w, r, "only allowed from LAN")
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{"supported": true, "enabled": s.folderKeysFromTop()})
	case http.MethodPost, http.MethodPut:
		var body struct {
			Enabled *bool `json:"enabled"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body); err != nil || body.Enabled == nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		path := s.folderKeysFromTopPath
		if path == "" {
			path = defaultFolderKeysFromTopPath
		}
		if err := persistFlagFile(path, boolFlag(*body.Enabled)); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		_ = exec.Command("sync").Run()
		s.logger.Info("library keys from track 1 set", "enabled", *body.Enabled)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "enabled": *body.Enabled})
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}
