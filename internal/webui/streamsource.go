package webui

// The phone page's stream source browsing (docs/STREAM-SOURCE.md): the
// stations of a SiriusXM server in the home network, and how the speaker
// starts one. The handlers live in internal/streamsource and are shared with
// the Raspberry Pi speaker (internal/pispeaker); this wrapper adds the agent's
// LAN-only gate, because a call makes the speaker fetch an address the caller
// names.

import (
	"net/http"

	"github.com/JRpersonal/streborn/internal/netutil"
	"github.com/JRpersonal/streborn/internal/streamsource"
)

// streamSourceClient fetches the stream server's answers on the SoundTouch
// agent: netutil.OutboundClient refuses the speaker's own addresses and
// follows no redirects, so nobody in the network can make the speaker call
// its own internal services.
var streamSourceClient = netutil.OutboundClient(streamsource.ClientTimeout)

// streamSourceClient returns the client for the stream source calls: the
// guarded production client, or the test client set on the Server.
func (s *Server) streamSourceClient() *http.Client {
	if s.streamSourceHTTPClient != nil {
		return s.streamSourceHTTPClient
	}
	return streamSourceClient
}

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
	streamsource.StationsHandler(s.logger, s.streamSourceClient()).ServeHTTP(w, r)
}

func (s *Server) handleStreamSourcePlayback(w http.ResponseWriter, r *http.Request) {
	if !s.streamSourceGate(w, r) {
		return
	}
	streamsource.PlaybackHandler(s.logger, s.streamSourceClient()).ServeHTTP(w, r)
}
