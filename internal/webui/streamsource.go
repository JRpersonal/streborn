package webui

// The phone page's stream source browsing (docs/STREAM-SOURCE.md): the
// stations of a SiriusXM server in the home network, and how the speaker
// starts one. The handlers live in internal/streamsource and are shared with
// the Raspberry Pi speaker (internal/pispeaker); this wrapper adds the agent's
// LAN-only gate, because a call makes the speaker fetch an address the caller
// names.

import (
	"net/http"

	"github.com/JRpersonal/streborn/internal/streamsource"
)

// streamSourceGate answers every stream source call refused alike and reports
// whether the handler may go on.
func (s *Server) streamSourceGate(w http.ResponseWriter, r *http.Request) bool {
	if !isLocalRequest(r) {
		refuseLANOnly(w, r, "stream source calls only allowed from LAN")
		return false
	}
	return true
}

func (s *Server) handleStreamSourceStations(w http.ResponseWriter, r *http.Request) {
	if !s.streamSourceGate(w, r) {
		return
	}
	streamsource.StationsHandler(s.logger).ServeHTTP(w, r)
}

func (s *Server) handleStreamSourcePlayback(w http.ResponseWriter, r *http.Request) {
	if !s.streamSourceGate(w, r) {
		return
	}
	streamsource.PlaybackHandler(s.logger).ServeHTTP(w, r)
}
