package webui

import (
	"encoding/json"
	"io"
	"net/http"
)

// /api/debug/spotify-busy-check reads and switches the busy-account check of
// this speaker (internal/spotify/busyaccount.go): a Spotify key whose account
// is playing on another device plays with another household account, and the
// speaker goes on with another account when the key's account starts playing
// elsewhere. On by default; this is the switch to turn it off on one speaker
// should it misbehave in a household.
//
//	GET                       {"enabled": true}
//	POST {"enabled": false}   {"enabled": false}
//
// LAN only, like every debug endpoint. 404 on a speaker without Spotify.
func (s *Server) handleSpotifyBusyCheck(w http.ResponseWriter, r *http.Request) {
	if !isLocalRequest(r) {
		refuseLANOnly(w, r, "debug only from LAN")
		return
	}
	if s.spotifyBusyCheckEnabled == nil || s.spotifySetBusyCheck == nil {
		http.NotFound(w, r)
		return
	}
	switch r.Method {
	case http.MethodGet:
	case http.MethodPost:
		var body struct {
			Enabled *bool `json:"enabled"`
		}
		raw, err := io.ReadAll(io.LimitReader(r.Body, 4096))
		if err != nil || json.Unmarshal(raw, &body) != nil || body.Enabled == nil {
			http.Error(w, `want {"enabled": true|false}`, http.StatusBadRequest)
			return
		}
		if err := s.spotifySetBusyCheck(*body.Enabled); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	default:
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"enabled": s.spotifyBusyCheckEnabled()})
}
