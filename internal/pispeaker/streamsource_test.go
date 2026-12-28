package pispeaker

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

// The phone page's stream source browsing on a Pi speaker: the same endpoints
// and the same contract as the stick agent (internal/streamsource), so the one
// phone page works on both.

func TestStreamSourceBrowsingOnPi(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/stations":
			fmt.Fprint(w, `[{"id":"octane","name":"Octane","stream_type":"audio"},{"id":"show","name":"Live Show","stream_type":"json"}]`)
		case "/api/stations/show/stream":
			fmt.Fprint(w, `{"stream_url":"https://radio.example/live","now_playing":"Live Show"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer up.Close()

	sp, fp := newTestSpeaker(t)
	h := sp.Handler()

	rr := doReq(h, http.MethodGet, "/api/streamsource/stations?url="+up.URL, "")
	if rr.Code != http.StatusOK {
		t.Fatalf("stations = %d, body %s", rr.Code, rr.Body.String())
	}
	got := decodeMap(t, rr)
	stations, _ := got["stations"].([]any)
	if len(stations) != 2 {
		t.Fatalf("unexpected station list: %v", got)
	}

	// A direct-audio station resolves without a request to its stream endpoint.
	rr = doReq(h, http.MethodGet, "/api/streamsource/playback?url="+up.URL+"&id=octane&type=audio", "")
	if rr.Code != http.StatusOK {
		t.Fatalf("direct playback = %d, body %s", rr.Code, rr.Body.String())
	}
	if pb := decodeMap(t, rr); pb["streamURL"] != up.URL+"/api/stations/octane/stream" {
		t.Fatalf("unexpected direct playback answer: %v", pb)
	}

	// A json station resolves to its audio URL, which /api/play then starts on
	// the Pi's audio output like any radio station.
	rr = doReq(h, http.MethodGet, "/api/streamsource/playback?url="+up.URL+"&id=show&type=json", "")
	if rr.Code != http.StatusOK {
		t.Fatalf("json playback = %d, body %s", rr.Code, rr.Body.String())
	}
	pb := decodeMap(t, rr)
	streamURL, _ := pb["streamURL"].(string)
	if streamURL != "https://radio.example/live" {
		t.Fatalf("unexpected json playback answer: %v", pb)
	}
	rr = doReq(h, http.MethodPost, "/api/play", fmt.Sprintf(`{"url":%q,"title":%q}`, streamURL, pb["title"]))
	if rr.Code != http.StatusOK {
		t.Fatalf("play = %d, body %s", rr.Code, rr.Body.String())
	}
	if fp.lastPlay() != streamURL {
		t.Fatalf("player got %q, want %q", fp.lastPlay(), streamURL)
	}

	// Bad input fails before any server is contacted.
	if rr := doReq(h, http.MethodGet, "/api/streamsource/stations", ""); rr.Code != http.StatusBadRequest {
		t.Errorf("missing url = %d, want 400", rr.Code)
	}
	if rr := doReq(h, http.MethodGet, "/api/streamsource/stations?url=example.com", ""); rr.Code != http.StatusBadRequest {
		t.Errorf("bad url = %d, want 400", rr.Code)
	}
	if rr := doReq(h, http.MethodGet, "/api/streamsource/playback?url="+up.URL+"&id=show&type=video", ""); rr.Code != http.StatusBadRequest {
		t.Errorf("bad type = %d, want 400", rr.Code)
	}
	// The routes are GET-only; any other method falls through to the Pi's
	// catch-all and is answered as an unsupported API call (501).
	if rr := doReq(h, http.MethodPost, "/api/streamsource/stations?url="+up.URL, "{}"); rr.Code != http.StatusNotImplemented {
		t.Errorf("POST stations = %d, want 501", rr.Code)
	}
}
