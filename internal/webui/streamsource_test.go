package webui

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/JRpersonal/streborn/internal/streamsource"
)

// The phone page's stream source calls (streamsource.go): the station list and
// the playback address come from a SiriusXM server in the home network. The
// handlers are LAN-only, like the other calls that make the speaker reach out.

func newStreamSourceServer(t *testing.T) *Server {
	t.Helper()
	// The stream servers here are httptest servers on loopback, which the
	// production client refuses (netutil.OutboundClient).
	return &Server{
		logger:                 slog.New(slog.NewTextHandler(io.Discard, nil)),
		streamSourceHTTPClient: &http.Client{Timeout: streamsource.ClientTimeout},
	}
}

func fakeStreamServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/stations":
			fmt.Fprint(w, `[{"id":"octane","name":"Octane","stream_type":"audio"},{"id":"show","name":"Live Show","stream_type":"json"}]`)
		case "/api/stations/show/stream":
			fmt.Fprint(w, `{"url":"https://radio.example/live","title":"Live Show"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func streamSourceReq(t *testing.T, s *Server, path, remote string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, path, nil)
	r.RemoteAddr = remote
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	rr := httptest.NewRecorder()
	switch {
	case len(path) >= len("/api/streamsource/playback") && path[:len("/api/streamsource/playback")] == "/api/streamsource/playback":
		s.handleStreamSourcePlayback(rr, r)
	default:
		s.handleStreamSourceStations(rr, r)
	}
	return rr
}

func TestStreamSourceStationsOnAgent(t *testing.T) {
	s := newStreamSourceServer(t)
	up := fakeStreamServer(t)

	rr := streamSourceReq(t, s, "/api/streamsource/stations?url="+up.URL, "192.168.1.20:5000", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("stations = %d, body %s", rr.Code, rr.Body.String())
	}
	var got struct {
		Stations []struct {
			ID         string `json:"id"`
			Name       string `json:"name"`
			StreamType string `json:"stream_type"`
		} `json:"stations"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode stations: %v", err)
	}
	if len(got.Stations) != 2 || got.Stations[0].ID != "octane" || got.Stations[1].StreamType != "json" {
		t.Fatalf("unexpected stations: %+v", got.Stations)
	}

	// A json station is resolved to its audio URL; the phone hands that to /api/play.
	rr = streamSourceReq(t, s, "/api/streamsource/playback?url="+up.URL+"&id=show&type=json", "192.168.1.20:5000", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("playback = %d, body %s", rr.Code, rr.Body.String())
	}
	var pb struct {
		StreamURL string `json:"streamURL"`
		Title     string `json:"title"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &pb); err != nil {
		t.Fatalf("decode playback: %v", err)
	}
	if pb.StreamURL != "https://radio.example/live" || pb.Title != "Live Show" {
		t.Fatalf("unexpected playback: %+v", pb)
	}
}

func TestStreamSourceIsLANOnlyAndValidatesInput(t *testing.T) {
	s := newStreamSourceServer(t)
	up := fakeStreamServer(t)

	for _, tc := range []struct {
		name    string
		path    string
		remote  string
		headers map[string]string
		code    int
	}{
		{"not LAN", "/api/streamsource/stations?url=" + up.URL, "8.8.8.8:5000", nil, http.StatusForbidden},
		{"through a proxy", "/api/streamsource/stations?url=" + up.URL, "192.168.1.20:5000", map[string]string{"X-Forwarded-For": "8.8.8.8"}, http.StatusForbidden},
		{"no url", "/api/streamsource/stations", "192.168.1.20:5000", nil, http.StatusBadRequest},
		{"bad url", "/api/streamsource/stations?url=example.com", "192.168.1.20:5000", nil, http.StatusBadRequest},
		{"no id", "/api/streamsource/playback?url=" + up.URL, "192.168.1.20:5000", nil, http.StatusBadRequest},
		{"bad type", "/api/streamsource/playback?url=" + up.URL + "&id=octane&type=video", "192.168.1.20:5000", nil, http.StatusBadRequest},
		{"upstream missing", "/api/streamsource/stations?url=" + up.URL + "/gone", "192.168.1.20:5000", nil, http.StatusBadGateway},
	} {
		rr := streamSourceReq(t, s, tc.path, tc.remote, tc.headers)
		if rr.Code != tc.code {
			t.Errorf("%s: got %d, want %d (body %s)", tc.name, rr.Code, tc.code, rr.Body.String())
		}
	}
}

// The agent's production client is netutil.OutboundClient: it refuses the
// speaker's own addresses (here a loopback httptest server), so a caller in
// the network cannot make the speaker call its own services.
func TestStreamSourceRefusesTheSpeakersOwnAddress(t *testing.T) {
	s := newStreamSourceServer(t)
	s.streamSourceHTTPClient = nil
	up := fakeStreamServer(t)
	rr := streamSourceReq(t, s, "/api/streamsource/stations?url="+up.URL, "192.168.1.20:5000", nil)
	if rr.Code != http.StatusBadGateway {
		t.Fatalf("loopback upstream with the guarded client = %d, want 502 (body %s)", rr.Code, rr.Body.String())
	}
	rr = streamSourceReq(t, s, "/api/streamsource/playback?url="+up.URL+"&id=show&type=json", "192.168.1.20:5000", nil)
	if rr.Code != http.StatusBadGateway {
		t.Fatalf("loopback playback with the guarded client = %d, want 502 (body %s)", rr.Code, rr.Body.String())
	}
	if streamSourceClient.CheckRedirect == nil {
		t.Fatal("the agent's stream source client must follow no redirects")
	}
	req := httptest.NewRequest(http.MethodGet, "http://192.0.2.10:8765/", nil)
	if err := streamSourceClient.CheckRedirect(req, nil); err != http.ErrUseLastResponse {
		t.Fatalf("CheckRedirect = %v, want http.ErrUseLastResponse", err)
	}
}
