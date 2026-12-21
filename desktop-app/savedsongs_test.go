package main

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/savedsongs"
)

// fakeSavedSpeaker serves a saved-songs list and records what is PUT to it.
type fakeSavedSpeaker struct {
	mu   sync.Mutex
	st   savedsongs.State
	puts int
}

func (f *fakeSavedSpeaker) handler(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch r.Method {
	case http.MethodGet:
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(f.st)
	case http.MethodPut:
		b, _ := io.ReadAll(r.Body)
		var in savedsongs.State
		_ = json.Unmarshal(b, &in)
		f.st = savedsongs.Merge(f.st, in)
		f.puts++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}
}

func withSavedSongsCache(t *testing.T) {
	t.Helper()
	old := savedSongsCachePath
	p := filepath.Join(t.TempDir(), "saved-songs.json")
	savedSongsCachePath = func() (string, error) { return p, nil }
	t.Cleanup(func() { savedSongsCachePath = old })
}

// Two speakers with different songs: the app merges them, keeps the result,
// and pushes it to both; an unchanged speaker is not pushed again.
func TestSavedSongsMergesAndPushes(t *testing.T) {
	withSavedSongsCache(t)
	now := time.Now().UnixMilli()
	a := &fakeSavedSpeaker{st: savedsongs.State{Songs: []savedsongs.Song{{Artist: "ABBA", Title: "Waterloo", TS: now - 10}}}}
	b := &fakeSavedSpeaker{st: savedsongs.State{Songs: []savedsongs.Song{{Artist: "Queen", Title: "Bohemian Rhapsody", TS: now - 5}}}}
	sa := httptest.NewServer(http.HandlerFunc(a.handler))
	defer sa.Close()
	// A second loopback address: the app remembers a speaker's working port
	// per host, so two fakes on one host would be taken for one speaker.
	sb := httptest.NewUnstartedServer(http.HandlerFunc(b.handler))
	ln, err := net.Listen("tcp", "127.0.0.2:0")
	if err != nil {
		t.Skip("no second loopback address here:", err)
	}
	sb.Listener.Close()
	sb.Listener = ln
	sb.Start()
	defer sb.Close()
	app := newTestApp()
	boxes := []SavedSongsBox{{Host: "127.0.0.1", Port: listenPort(t, sa), Name: "A"}, {Host: "127.0.0.2", Port: listenPort(t, sb), Name: "B"}}
	got, err := app.SavedSongs(boxes)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Songs) != 2 || got.Songs[0].Title != "Bohemian Rhapsody" || got.Supported != 2 || got.Max != savedsongs.Max {
		t.Fatalf("list = %+v", got)
	}
	if a.puts != 1 || b.puts != 1 {
		t.Fatalf("puts = %d, %d; want 1, 1", a.puts, b.puts)
	}
	if _, err := app.SavedSongs(boxes); err != nil {
		t.Fatal(err)
	}
	if a.puts != 1 || b.puts != 1 {
		t.Fatalf("an unchanged speaker was pushed again: %d, %d", a.puts, b.puts)
	}
	// Every speaker off: the app's own copy still answers.
	sa.Close()
	sb.Close()
	got, _ = app.SavedSongs(boxes)
	if len(got.Songs) != 2 || len(got.Unanswered) != 2 {
		t.Fatalf("offline list = %+v", got)
	}
}

// A speaker whose agent has no list yet is not pushed and does not count.
func TestSavedSongsSkipsAnOldAgent(t *testing.T) {
	withSavedSongsCache(t)
	old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<html>phone page</html>"))
	}))
	defer old.Close()
	got, err := newTestApp().SavedSongs([]SavedSongsBox{{Host: "127.0.0.1", Port: listenPort(t, old)}})
	if err != nil || got.Supported != 0 || len(got.Songs) != 0 {
		t.Fatalf("got %+v %v", got, err)
	}
}

// A save answers the stored song and keeps it in the app's copy; no song info
// comes back as that word.
func TestSaveCurrentSongAnswers(t *testing.T) {
	withSavedSongsCache(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("current") == "1" {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = w.Write([]byte(`{"error":"no-song-info"}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"new":true,"song":{"id":"abc","title":"Waterloo","artist":"ABBA","source":"radio","ts":1}}`))
	}))
	defer srv.Close()
	app := newTestApp()
	port := listenPort(t, srv)
	if _, err := app.SaveCurrentSong("127.0.0.1", port); err == nil || err.Error() != "no-song-info" {
		t.Fatalf("err = %v", err)
	}
	song, err := app.SaveSong("127.0.0.1", port, `{"artist":"ABBA","title":"Waterloo"}`)
	if err != nil || song.ID != "abc" {
		t.Fatalf("song = %+v %v", song, err)
	}
}
