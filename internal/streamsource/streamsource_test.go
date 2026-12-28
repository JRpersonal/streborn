package streamsource

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/JRpersonal/streborn/internal/netutil"
)

// testClient reaches the httptest servers on loopback, which the production
// clients refuse (netutil.OutboundClient / DialGuardSSRF), and follows no
// redirects like they do.
func testClient() *http.Client {
	return &http.Client{
		Timeout: ClientTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func TestStationsAndDirectPlayback(t *testing.T) {
	directRequests := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/stations":
			fmt.Fprint(w, `[{"id":"octane","name":"Octane","stream_type":"AUDIO"},{"id":"","name":"ignored"},{"id":"sirius","name":"Sirius XM"}]`)
		case "/api/stations/octane/stream":
			directRequests <- r.Method
			w.Header().Set("Content-Type", "audio/mpeg")
			fmt.Fprint(w, "audio")
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	stations, err := Stations(context.Background(), testClient(), server.URL+"/")
	if err != nil {
		t.Fatal(err)
	}
	if len(stations) != 2 {
		t.Fatalf("unexpected stations: %#v", stations)
	}
	if stations[0].ID != "octane" || stations[0].Name != "Octane" || stations[0].StreamType != "audio" {
		t.Fatalf("unexpected first station: %#v", stations[0])
	}
	if stations[1].StreamType != "audio" {
		t.Fatalf("empty stream_type was not defaulted to audio: %#v", stations[1])
	}

	playback, err := ResolvePlayback(context.Background(), testClient(), server.URL, "octane", stations[0].StreamType)
	if err != nil {
		t.Fatal(err)
	}
	if playback.StreamURL != server.URL+"/api/stations/octane/stream" || playback.Title != "" {
		t.Fatalf("unexpected direct playback: %#v", playback)
	}
	select {
	case method := <-directRequests:
		t.Fatalf("direct playback opened a server session with %s", method)
	default:
	}
}

func TestStationsEnvelope(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/stations" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, `{"stations":[{"id":"one","name":"One"}]}`)
	}))
	defer server.Close()

	stations, err := Stations(context.Background(), testClient(), server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if len(stations) != 1 || stations[0].ID != "one" || stations[0].Name != "One" {
		t.Fatalf("unexpected stations: %#v", stations)
	}
}

func TestPlaybackFromJSONStreamEndpoint(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/stations/show/stream" {
			fmt.Fprint(w, `{"url":"https://radio.example/live","now_playing":"Live show"}`)
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()

	playback, err := ResolvePlayback(context.Background(), testClient(), server.URL, "show", "json")
	if err != nil {
		t.Fatal(err)
	}
	if playback.StreamURL != "https://radio.example/live" || playback.Title != "Live show" {
		t.Fatalf("unexpected playback metadata: %#v", playback)
	}
}

func TestRejectsUnsafeBaseAndPlaybackURLs(t *testing.T) {
	for _, raw := range []string{
		"", "example.com", "file:///tmp/stream", "http://user:pass@example.com", "http://example.com/?token=x",
	} {
		if _, err := Base(raw); err == nil {
			t.Errorf("Base(%q) unexpectedly succeeded", raw)
		}
	}
	for _, streamURL := range []string{"javascript:alert(1)", "ftp://radio.example/live"} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintf(w, `{"url":%q}`, streamURL)
		}))
		_, err := ResolvePlayback(context.Background(), testClient(), server.URL, "show", "json")
		server.Close()
		if err == nil {
			t.Errorf("unsafe playback URL %q unexpectedly succeeded", streamURL)
		}
	}
}

func TestRejectsUnknownStreamType(t *testing.T) {
	_, err := ResolvePlayback(context.Background(), testClient(), "http://127.0.0.1", "station", "video")
	if err == nil || !strings.Contains(err.Error(), "unsupported stream_type") {
		t.Fatalf("unexpected stream type result: %v", err)
	}
}

func TestHandlers(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/stations":
			fmt.Fprint(w, `[{"id":"octane","name":"Octane"}]`)
		case "/api/stations/show/stream":
			fmt.Fprint(w, `{"stream_url":"https://radio.example/live","title":"Live show"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client := testClient()
	call := func(h http.HandlerFunc, target string) *httptest.ResponseRecorder {
		rr := httptest.NewRecorder()
		h(rr, httptest.NewRequest(http.MethodGet, target, nil))
		return rr
	}

	rr := call(StationsHandler(nil, client), "/api/streamsource/stations?url="+server.URL)
	if rr.Code != http.StatusOK {
		t.Fatalf("stations = %d, body %s", rr.Code, rr.Body.String())
	}
	var list struct {
		Stations []Station `json:"stations"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode stations: %v", err)
	}
	if len(list.Stations) != 1 || list.Stations[0].ID != "octane" || list.Stations[0].StreamType != "audio" {
		t.Fatalf("unexpected stations answer: %#v", list.Stations)
	}

	rr = call(PlaybackHandler(nil, client), "/api/streamsource/playback?url="+server.URL+"&id=show&type=json")
	if rr.Code != http.StatusOK {
		t.Fatalf("playback = %d, body %s", rr.Code, rr.Body.String())
	}
	var pb Playback
	if err := json.Unmarshal(rr.Body.Bytes(), &pb); err != nil {
		t.Fatalf("decode playback: %v", err)
	}
	if pb.StreamURL != "https://radio.example/live" || pb.Title != "Live show" {
		t.Fatalf("unexpected playback answer: %#v", pb)
	}

	// Bad input is refused before any server is contacted.
	for _, tc := range []struct {
		name string
		h    http.HandlerFunc
		url  string
		code int
	}{
		{"no url", StationsHandler(nil, client), "/api/streamsource/stations", http.StatusBadRequest},
		{"bad url", StationsHandler(nil, client), "/api/streamsource/stations?url=example.com", http.StatusBadRequest},
		{"no id", PlaybackHandler(nil, client), "/api/streamsource/playback?url=" + server.URL, http.StatusBadRequest},
		{"bad type", PlaybackHandler(nil, client), "/api/streamsource/playback?url=" + server.URL + "&id=octane&type=video", http.StatusBadRequest},
	} {
		if rr := call(tc.h, tc.url); rr.Code != tc.code {
			t.Errorf("%s: got %d, want %d (body %s)", tc.name, rr.Code, tc.code, rr.Body.String())
		}
	}

	// A server that answers 404 is a gateway failure, not a bad request.
	rr = call(StationsHandler(nil, client), "/api/streamsource/stations?url="+server.URL+"/missing")
	if rr.Code != http.StatusBadGateway {
		t.Errorf("missing upstream = %d, want 502", rr.Code)
	}

	// Only GET (and HEAD) is allowed.
	rr = httptest.NewRecorder()
	StationsHandler(nil, client)(rr, httptest.NewRequest(http.MethodPost, "/api/streamsource/stations?url="+server.URL, nil))
	if rr.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST = %d, want 405", rr.Code)
	}
}

func TestHandlersUseThePassedClientAndFollowNoRedirect(t *testing.T) {
	redirected := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/stations" {
			http.Redirect(w, r, "/elsewhere", http.StatusFound)
			return
		}
		redirected <- r.URL.Path
		fmt.Fprint(w, `[]`)
	}))
	defer server.Close()

	call := func(h http.HandlerFunc, target string) *httptest.ResponseRecorder {
		rr := httptest.NewRecorder()
		h(rr, httptest.NewRequest(http.MethodGet, target, nil))
		return rr
	}

	// The agent's client (netutil.OutboundClient) refuses loopback, so a
	// caller cannot make the speaker call its own services.
	guarded := netutil.OutboundClient(ClientTimeout)
	for _, tc := range []struct {
		name string
		h    http.HandlerFunc
		url  string
	}{
		{"stations", StationsHandler(nil, guarded), "/api/streamsource/stations?url=" + server.URL},
		{"playback", PlaybackHandler(nil, guarded), "/api/streamsource/playback?url=" + server.URL + "&id=show&type=json"},
	} {
		if rr := call(tc.h, tc.url); rr.Code != http.StatusBadGateway {
			t.Errorf("%s with outbound client to loopback = %d, want 502 (body %s)", tc.name, rr.Code, rr.Body.String())
		}
	}

	// With a client that can reach the server, a redirect is still not followed.
	if rr := call(StationsHandler(nil, testClient()), "/api/streamsource/stations?url="+server.URL); rr.Code != http.StatusBadGateway {
		t.Errorf("redirect answer = %d, want 502 (body %s)", rr.Code, rr.Body.String())
	}
	select {
	case path := <-redirected:
		t.Fatalf("the handler followed a redirect to %s", path)
	default:
	}

	// Without a client both handlers refuse instead of dialing unguarded.
	if rr := call(StationsHandler(nil, nil), "/api/streamsource/stations?url="+server.URL); rr.Code != http.StatusBadGateway {
		t.Errorf("stations without a client = %d, want 502", rr.Code)
	}
	if rr := call(PlaybackHandler(nil, nil), "/api/streamsource/playback?url="+server.URL+"&id=show&type=json"); rr.Code != http.StatusBadGateway {
		t.Errorf("playback without a client = %d, want 502", rr.Code)
	}
}
