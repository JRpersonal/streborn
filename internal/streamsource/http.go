package streamsource

// The phone page's HTTP API for a stream server in the home network
// (docs/STREAM-SOURCE.md). Both the stick agent (internal/webui) and the
// Raspberry Pi speaker (internal/pispeaker) serve the same phone page and
// register these handlers, so the page browses a server the same way on both.
//
//	GET /api/streamsource/stations?url=<server address>
//	    {"stations":[{"id":"station-1","name":"Example Station","stream_type":"audio"}]}
//	GET /api/streamsource/playback?url=<server address>&id=<station id>&type=<stream type>
//	    {"streamURL":"http://...","title":"..."}
//
// Both handlers make the speaker fetch the address the caller names, so they
// must only be reachable from the home network: the agent wraps them in its
// LAN-only gate and the Pi's whole handler sits behind webui.GuardHandler.
// The caller also passes the HTTP client, so each speaker uses its own dial
// guard: the agent refuses its own addresses (netutil.OutboundClient) and the
// Pi also allows a sidecar on the same machine (netutil.GuardedClient, since
// the Pi may host the sidecar itself). Neither follows redirects.

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

// requestTimeout bounds one handler call, with the client's own 6 second
// timeout (ClientTimeout) on each request inside it.
const requestTimeout = 7 * time.Second

// StationsHandler answers GET /api/streamsource/stations and reads the
// server's station list through client.
func StationsHandler(logger *slog.Logger, client *http.Client) http.HandlerFunc {
	if logger == nil {
		logger = slog.Default()
	}
	return func(w http.ResponseWriter, r *http.Request) {
		if !allowGet(w, r) {
			return
		}
		base, ok := queryBase(w, r)
		if !ok {
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), requestTimeout)
		defer cancel()
		stations, err := Stations(ctx, client, base)
		if err != nil {
			logger.Warn("stream source: could not read the station list", "url", base, "err", err)
			writeError(w, http.StatusBadGateway, "stream-source-failed", err.Error())
			return
		}
		if stations == nil {
			stations = []Station{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"stations": stations})
	}
}

// PlaybackHandler answers GET /api/streamsource/playback and resolves how the
// speaker starts one station, with JSON metadata read through client. A
// direct-audio station answers its stream endpoint without a request to the
// server; a "json" station's metadata endpoint is read here, because the
// phone's browser cannot read a server in the LAN from the speaker's origin.
func PlaybackHandler(logger *slog.Logger, client *http.Client) http.HandlerFunc {
	if logger == nil {
		logger = slog.Default()
	}
	return func(w http.ResponseWriter, r *http.Request) {
		if !allowGet(w, r) {
			return
		}
		base, ok := queryBase(w, r)
		if !ok {
			return
		}
		q := r.URL.Query()
		id := strings.TrimSpace(q.Get("id"))
		if id == "" {
			writeError(w, http.StatusBadRequest, "id-missing", "a station id is required")
			return
		}
		streamType := strings.ToLower(strings.TrimSpace(q.Get("type")))
		switch streamType {
		case "", "audio", "json":
		default:
			writeError(w, http.StatusBadRequest, "bad-stream-type", fmt.Sprintf("stream server declared unsupported stream_type %q", streamType))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), requestTimeout)
		defer cancel()
		playback, err := ResolvePlayback(ctx, client, base, id, streamType)
		if err != nil {
			logger.Warn("stream source: could not resolve the playback address", "url", base, "id", id, "type", streamType, "err", err)
			writeError(w, http.StatusBadGateway, "stream-source-failed", err.Error())
			return
		}
		writeJSON(w, http.StatusOK, playback)
	}
}

func allowGet(w http.ResponseWriter, r *http.Request) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return true
	}
	w.Header().Set("Allow", http.MethodGet)
	writeError(w, http.StatusMethodNotAllowed, "method-not-allowed", "method not allowed")
	return false
}

// queryBase reads and checks the url query parameter.
func queryBase(w http.ResponseWriter, r *http.Request) (string, bool) {
	raw := strings.TrimSpace(r.URL.Query().Get("url"))
	if raw == "" {
		writeError(w, http.StatusBadRequest, "url-missing", "a stream server address is required")
		return "", false
	}
	base, err := Base(raw)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad-url", err.Error())
		return "", false
	}
	return base, true
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, errCode, msg string) {
	writeJSON(w, code, map[string]string{"error": msg, "code": errCode})
}
