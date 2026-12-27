package spotify

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// infoURIs asks ServeInfo of a speaker whose engine answers /status with
// status ("" = the engine does not answer).
func infoURIs(t *testing.T, status string, prepare func(*Manager)) (trackURI, albumURI string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if status != "" && strings.HasPrefix(r.URL.Path, "/status") {
			_, _ = w.Write([]byte(status))
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	m := newTestManagerAt(t, srv.URL)
	m.mu.Lock()
	prepare(m)
	m.mu.Unlock()
	rr := httptest.NewRecorder()
	m.ServeInfo(rr, httptest.NewRequest("GET", "/spotify/info", nil))
	var got struct {
		TrackURI string `json:"trackUri"`
		AlbumURI string `json:"albumUri"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v (%s)", err, rr.Body.String())
	}
	return got.TrackURI, got.AlbumURI
}

// The player's links to Spotify open what /spotify/info names, so the two URIs
// have to belong to the song in the same reply.
func TestInfoNamesTheSongAndItsAlbum(t *testing.T) {
	old := func(m *Manager) {
		m.curName, m.curCover = "Old Song", "http://c/old.jpg"
		m.curTrackURI, m.curAlbumURI = "spotify:track:OLD", "spotify:album:OLD"
	}
	const loaded = `{"track":{"uri":"spotify:track:NEW","name":"New Song","album_uri":"spotify:album:NEW"}}`
	cases := []struct {
		name, status         string
		prepare              func(*Manager)
		wantTrack, wantAlbum string
	}{
		{"the engine's own answer wins", loaded, old, "spotify:track:NEW", "spotify:album:NEW"},
		{"an engine without album_uri leaves no older album behind",
			`{"track":{"uri":"spotify:track:NEW","name":"New Song"}}`, old, "spotify:track:NEW", ""},
		{"no answer keeps the last known song", "", old, "spotify:track:OLD", "spotify:album:OLD"},
		{"nothing while a recall has not loaded its first song", "", func(m *Manager) {
			old(m)
			m.armRecallDisplayLocked("spotify:playlist:NEXT", time.Now())
		}, "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			track, album := infoURIs(t, c.status, c.prepare)
			if track != c.wantTrack || album != c.wantAlbum {
				t.Errorf("got %q, %q; want %q, %q", track, album, c.wantTrack, c.wantAlbum)
			}
		})
	}
}

// The metadata event is the other source: album and cover change together, also
// to "nothing".
func TestTrackMetadataReplacesTheAlbum(t *testing.T) {
	m := newTestManagerAt(t, "http://127.0.0.1:1")
	m.applyTrackMetadata("spotify:track:a", "A", []string{"X"}, "http://c/a.jpg", "spotify:album:a")
	if m.curAlbumURI != "spotify:album:a" {
		t.Fatalf("album = %q", m.curAlbumURI)
	}
	m.applyTrackMetadata("spotify:track:b", "B", []string{"X"}, "http://c/b.jpg", "")
	if m.curAlbumURI != "" {
		t.Errorf("album of the song before stayed: %q", m.curAlbumURI)
	}
}
