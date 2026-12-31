package webui

import (
	"net/http"
)

// SpotifyElsewhere is whether the Spotify account this speaker is logged in as
// plays on another device right now (internal/spotify elsewhere.go).
type SpotifyElsewhere struct {
	Known                       bool
	Why                         string
	Playing                     bool
	DeviceType                  string
	STRSpeaker, STRSpeakerKnown bool
}

// handleSpotifyElsewhere is GET /api/spotify/elsewhere: a start of Spotify on
// this speaker would meet somebody listening. It reads only, and names no
// account, no device and no song.
//
//	{"ok":true,"known":true,"playing":true,"deviceType":"smartphone","strSpeaker":false}
//	{"ok":true,"known":false,"why":"engine-has-no-cluster"}
//
// strSpeaker is left out when a speaker that did not answer could be the one.
// LAN only; 409 "no-engine" on a speaker without the engine.
func (s *Server) handleSpotifyElsewhere(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodGet) {
		return
	}
	if !isLocalRequest(r) {
		refuseLANOnly(w, r, "only from the speaker's own network")
		return
	}
	if s.spotifyElsewhere == nil {
		code, msg := playModeRefusalAnswer(playModeNoEngine)
		writeJSON(w, code, map[string]string{"error": msg, "reason": playModeNoEngine})
		return
	}
	e := s.spotifyElsewhere(r.Context())
	out := map[string]any{"ok": true, "known": e.Known}
	if !e.Known {
		out["why"] = e.Why
		writeJSON(w, http.StatusOK, out)
		return
	}
	out["playing"] = e.Playing
	if e.Playing {
		out["deviceType"] = e.DeviceType
		if e.STRSpeakerKnown {
			out["strSpeaker"] = e.STRSpeaker
		}
	}
	writeJSON(w, http.StatusOK, out)
}
