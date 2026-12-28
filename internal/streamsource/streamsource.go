// Package streamsource reads a station list and playable addresses from a
// stream server in the home network (docs/STREAM-SOURCE.md). The only server
// that speaks this contract today is the SiriusXM LAN Sidecar, so STR names it
// SiriusXM.
//
// The server owns login and provider code. STR reads its station list and
// hands the speaker a station's stream address. The desktop app carries its
// own copy of this logic in desktop-app/streamsource.go (a separate Go
// module); the phone page's API in http.go uses this package on both the stick
// agent and the Raspberry Pi speaker.

package streamsource

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ClientTimeout bounds one call to the stream server. The caller supplies the
// HTTP client (StationsHandler and PlaybackHandler take it), so the agent and
// the Pi each use their dial guard and follow no redirects.
const ClientTimeout = 6 * time.Second

// Station is the public, provider-neutral station-list item. ID is opaque and
// is only sent back to the stream source.
type Station struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	StreamType string `json:"stream_type,omitempty"`
}

// Playback is what STR needs to start a station: a LAN-reachable URL for the
// speaker plus optional display text.
type Playback struct {
	StreamURL string `json:"streamURL"`
	Title     string `json:"title"`
}

// Base validates and normalises an operator-supplied HTTP API root. The same
// rule as the desktop app's streamSourceBase and the phone page's
// streamSourceAddressOK: http or https, a host, and no credentials, query or
// fragment.
func Base(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	u, err := url.ParseRequestURI(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", fmt.Errorf("enter a complete http:// or https:// server address")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("the stream server address must use http or https")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("the stream server address must not contain credentials, a query, or a fragment")
	}
	return strings.TrimRight(u.String(), "/"), nil
}

func stationStreamURL(root, stationID string) string {
	return root + "/api/stations/" + url.PathEscape(stationID) + "/stream"
}

// Stations reads the server's station list from GET {base}/api/stations. The
// answer is a JSON array or an object with a stations array. The client must
// refuse unsafe targets and redirects (netutil.OutboundClient on the agent,
// netutil.GuardedClient with CheckRedirect on the Pi).
func Stations(ctx context.Context, client *http.Client, baseURL string) ([]Station, error) {
	root, err := Base(baseURL)
	if err != nil {
		return nil, err
	}
	body, err := get(ctx, client, root+"/api/stations")
	if err != nil {
		return nil, fmt.Errorf("read stream stations: %w", err)
	}
	var stations []Station
	if err := json.Unmarshal(body, &stations); err != nil {
		var envelope struct {
			Stations []Station `json:"stations"`
		}
		if envErr := json.Unmarshal(body, &envelope); envErr != nil {
			return nil, fmt.Errorf("stream server returned invalid station data")
		}
		stations = envelope.Stations
	}
	clean := make([]Station, 0, len(stations))
	for _, s := range stations {
		s.ID, s.Name = strings.TrimSpace(s.ID), strings.TrimSpace(s.Name)
		if s.ID == "" || s.Name == "" {
			continue
		}
		s.StreamType = strings.ToLower(strings.TrimSpace(s.StreamType))
		if s.StreamType == "" {
			s.StreamType = "audio"
		}
		clean = append(clean, s)
		if len(clean) == 1000 {
			break
		}
	}
	return clean, nil
}

// ResolvePlayback returns playback data without opening a live audio session. Direct
// audio stations (stream_type "audio" or empty) resolve to the station's
// stream endpoint without requesting it; only "json" metadata endpoints are
// read here.
func ResolvePlayback(ctx context.Context, client *http.Client, baseURL, stationID, streamType string) (Playback, error) {
	stationID = strings.TrimSpace(stationID)
	if stationID == "" {
		return Playback{}, fmt.Errorf("a station id is required")
	}
	root, err := Base(baseURL)
	if err != nil {
		return Playback{}, err
	}
	endpoint := stationStreamURL(root, stationID)

	switch strings.ToLower(strings.TrimSpace(streamType)) {
	case "", "audio":
		return Playback{StreamURL: endpoint}, nil
	case "json":
		// Continue below to retrieve the small metadata response.
	default:
		return Playback{}, fmt.Errorf("stream server declared unsupported stream_type %q", streamType)
	}

	body, err := get(ctx, client, endpoint)
	if err != nil {
		return Playback{}, fmt.Errorf("read playback metadata: %w", err)
	}
	var wire struct {
		URL        string `json:"url"`
		StreamURL  string `json:"stream_url"`
		Title      string `json:"title"`
		NowPlaying string `json:"now_playing"`
	}
	if err := json.Unmarshal(body, &wire); err != nil {
		return Playback{}, fmt.Errorf("stream server returned invalid playback data")
	}
	streamURL := strings.TrimSpace(wire.URL)
	if streamURL == "" {
		streamURL = strings.TrimSpace(wire.StreamURL)
	}
	u, err := url.ParseRequestURI(streamURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return Playback{}, fmt.Errorf("stream server did not provide a valid playable URL")
	}
	title := strings.TrimSpace(wire.Title)
	if title == "" {
		title = strings.TrimSpace(wire.NowPlaying)
	}
	return Playback{StreamURL: streamURL, Title: title}, nil
}

// get reads a small JSON reply through the caller's client. The client is
// responsible for the dial guard, the timeout and for not following redirects,
// so a stream server cannot send the speaker somewhere else.
func get(ctx context.Context, client *http.Client, requestURL string) ([]byte, error) {
	if client == nil {
		return nil, fmt.Errorf("no HTTP client")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, requestURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("stream server answered HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	return body, nil
}
