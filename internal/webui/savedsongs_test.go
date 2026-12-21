package webui

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
	"github.com/JRpersonal/streborn/internal/oled"
)

type savedFwd struct {
	mu    sync.Mutex
	calls []string
}

func (f *savedFwd) fn(method, path string, _ []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, method+" "+path)
}

func (f *savedFwd) list() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string{}, f.calls...)
}

func savedServer(t *testing.T) (*Server, *savedFwd) {
	t.Helper()
	old := savedSongsPath
	savedSongsPath = filepath.Join(t.TempDir(), "saved-songs.json")
	t.Cleanup(func() { savedSongsPath = old })
	f := &savedFwd{}
	return &Server{logger: slog.New(slog.NewTextHandler(io.Discard, nil)), savedSongsForwardFn: f.fn}, f
}

func savedReq(t *testing.T, s *Server, method, target, body string) (int, map[string]any) {
	t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	r := httptest.NewRequest(method, target, rd)
	r.RemoteAddr = "192.168.1.20:5555"
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	s.handleSavedSongs(w, r)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func savedSongsOf(t *testing.T, s *Server) []SavedSong {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, "/api/saved-songs", nil)
	w := httptest.NewRecorder()
	s.handleSavedSongs(w, r)
	var out struct {
		Songs []SavedSong `json:"songs"`
		Max   int         `json:"max"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || out.Songs == nil || out.Max != maxSavedSongs {
		t.Fatalf("GET answered %s", w.Body.String())
	}
	return out.Songs
}

// An empty speaker answers an empty list, never null, and writes nothing.
func TestSavedSongsEmptyIsAList(t *testing.T) {
	s, _ := savedServer(t)
	if got := savedSongsOf(t, s); len(got) != 0 {
		t.Fatalf("songs = %v", got)
	}
}

// A save from a button is stored, newest first, and handed on with local=1;
// a hand-on from a peer is stored and NOT handed on again.
func TestSavedSongsPostStoresAndForwardsOnce(t *testing.T) {
	s, f := savedServer(t)
	code, out := savedReq(t, s, http.MethodPost, "/api/saved-songs", `{"artist":"Dire Straits","title":"Sultans of Swing","station":"NDR 1","source":"radio"}`)
	if code != http.StatusOK || out["new"] != true {
		t.Fatalf("POST = %d %v", code, out)
	}
	if calls := f.list(); len(calls) != 1 || !strings.HasPrefix(calls[0], "POST /api/saved-songs?local=1") {
		t.Fatalf("forwards = %v", calls)
	}
	song := SavedSong{Artist: "ABBA", Title: "Waterloo", Source: "radio", TS: time.Now().UnixMilli() + 5}
	b, _ := json.Marshal(song)
	code, _ = savedReq(t, s, http.MethodPost, "/api/saved-songs?local=1", string(b))
	if code != http.StatusOK {
		t.Fatalf("peer POST = %d", code)
	}
	if calls := f.list(); len(calls) != 1 {
		t.Fatalf("a peer's hand-on was handed on again: %v", calls)
	}
	got := savedSongsOf(t, s)
	if len(got) != 2 || got[0].Title != "Waterloo" || got[1].Artist != "Dire Straits" {
		t.Fatalf("songs = %+v", got)
	}
}

// The same song saved twice on one day is one entry that moves to the top;
// case and spacing do not make it a different song.
func TestSavedSongsOneEntryPerSongAndDay(t *testing.T) {
	s, _ := savedServer(t)
	for _, body := range []string{
		`{"artist":"ABBA","title":"Waterloo"}`,
		`{"artist":"Queen","title":"Bohemian Rhapsody"}`,
		`{"artist":"abba ","title":"waterloo"}`,
	} {
		if code, out := savedReq(t, s, http.MethodPost, "/api/saved-songs", body); code != http.StatusOK {
			t.Fatalf("POST %s = %d %v", body, code, out)
		}
		time.Sleep(2 * time.Millisecond)
	}
	got := savedSongsOf(t, s)
	if len(got) != 2 || normSongText(got[0].Title) != "waterloo" {
		t.Fatalf("songs = %+v", got)
	}
	// On another day it is a new entry: it was heard again.
	yesterday := time.Now().Add(-24 * time.Hour).UnixMilli()
	b, _ := json.Marshal(SavedSong{Artist: "ABBA", Title: "Waterloo", TS: yesterday})
	savedReq(t, s, http.MethodPost, "/api/saved-songs?local=1", string(b))
	if got := savedSongsOf(t, s); len(got) != 3 {
		t.Fatalf("a save on another day did not make its own entry: %+v", got)
	}
}

// No title, no entry.
func TestSavedSongsRefusesWithoutATitle(t *testing.T) {
	s, f := savedServer(t)
	code, out := savedReq(t, s, http.MethodPost, "/api/saved-songs", `{"artist":"Someone","title":"  "}`)
	if code != http.StatusUnprocessableEntity || out["error"] != "no-song-info" {
		t.Fatalf("POST = %d %v", code, out)
	}
	if len(f.list()) != 0 || len(savedSongsOf(t, s)) != 0 {
		t.Fatal("an empty song was stored or handed on")
	}
}

// The list keeps the newest maxSavedSongs.
func TestSavedSongsCap(t *testing.T) {
	in := savedSongsState{}
	base := time.Now().UnixMilli()
	for i := 0; i < maxSavedSongs+25; i++ {
		in.Songs = append(in.Songs, SavedSong{Artist: "A", Title: "Song " + strings.Repeat("x", i%7) + string(rune('a'+i%26)) + itoaTest(i), TS: base - int64(i)})
	}
	out := mergeSavedSongs(in, savedSongsState{})
	if len(out.Songs) != maxSavedSongs {
		t.Fatalf("kept %d, want %d", len(out.Songs), maxSavedSongs)
	}
	if out.Songs[0].TS != base {
		t.Fatal("the newest song did not stay on top")
	}
}

func itoaTest(i int) string {
	b, _ := json.Marshal(i)
	return string(b)
}

// A deletion sticks against an older copy merged back in, and a save after
// it brings the song back.
func TestSavedSongsDeletionSticksAgainstOldCopies(t *testing.T) {
	s, f := savedServer(t)
	_, out := savedReq(t, s, http.MethodPost, "/api/saved-songs", `{"artist":"ABBA","title":"Waterloo"}`)
	song := out["song"].(map[string]any)
	id := song["id"].(string)
	old := savedSongsState{Songs: []SavedSong{{Artist: "ABBA", Title: "Waterloo", TS: int64(song["ts"].(float64))}}}
	time.Sleep(2 * time.Millisecond)
	if code, _ := savedReq(t, s, http.MethodDelete, "/api/saved-songs?id="+id, ""); code != http.StatusOK {
		t.Fatalf("DELETE = %d", code)
	}
	if calls := f.list(); len(calls) != 2 || !strings.HasPrefix(calls[1], "DELETE /api/saved-songs?local=1&id="+id) {
		t.Fatalf("forwards = %v", calls)
	}
	b, _ := json.Marshal(old)
	savedReq(t, s, http.MethodPut, "/api/saved-songs", string(b))
	if got := savedSongsOf(t, s); len(got) != 0 {
		t.Fatalf("an old copy brought a deleted song back: %+v", got)
	}
	if calls := f.list(); len(calls) != 2 {
		t.Fatalf("a PUT was handed on: %v", calls)
	}
	time.Sleep(2 * time.Millisecond)
	savedReq(t, s, http.MethodPost, "/api/saved-songs", `{"artist":"ABBA","title":"Waterloo"}`)
	if got := savedSongsOf(t, s); len(got) != 1 {
		t.Fatalf("a save after the deletion did not bring the song back: %+v", got)
	}
}

// Delete all clears everything saved before it, also in a merged older copy.
func TestSavedSongsDeleteAll(t *testing.T) {
	s, f := savedServer(t)
	savedReq(t, s, http.MethodPost, "/api/saved-songs", `{"artist":"ABBA","title":"Waterloo"}`)
	savedReq(t, s, http.MethodPost, "/api/saved-songs", `{"artist":"Queen","title":"Bohemian Rhapsody"}`)
	before := savedSongsOf(t, s)
	time.Sleep(2 * time.Millisecond)
	if code, out := savedReq(t, s, http.MethodDelete, "/api/saved-songs?all=1", ""); code != http.StatusOK || out["removed"].(float64) != 2 {
		t.Fatalf("DELETE all = %d %v", code, out)
	}
	calls := f.list()
	if !strings.HasPrefix(calls[len(calls)-1], "DELETE /api/saved-songs?local=1&all=1&at=") {
		t.Fatalf("forwards = %v", calls)
	}
	b, _ := json.Marshal(savedSongsState{Songs: before})
	savedReq(t, s, http.MethodPut, "/api/saved-songs", string(b))
	if got := savedSongsOf(t, s); len(got) != 0 {
		t.Fatalf("songs after delete all = %+v", got)
	}
}

// A PUT that changes nothing does not touch the flash.
func TestSavedSongsPutWritesOnlyOnChange(t *testing.T) {
	s, _ := savedServer(t)
	savedReq(t, s, http.MethodPost, "/api/saved-songs", `{"artist":"ABBA","title":"Waterloo"}`)
	_, out := savedReq(t, s, http.MethodGet, "/api/saved-songs", "")
	b, _ := json.Marshal(out)
	_, put := savedReq(t, s, http.MethodPut, "/api/saved-songs", string(b))
	if put["written"] != false {
		t.Fatalf("an unchanged list was written again: %v", put)
	}
}

// Changes are LAN-only.
func TestSavedSongsChangesAreLANOnly(t *testing.T) {
	s, _ := savedServer(t)
	r := httptest.NewRequest(http.MethodPost, "/api/saved-songs", strings.NewReader(`{"title":"x"}`))
	r.RemoteAddr = "8.8.8.8:5555"
	w := httptest.NewRecorder()
	s.handleSavedSongs(w, r)
	if w.Code == http.StatusOK {
		t.Fatal("a save from outside the LAN was accepted")
	}
}

// --- the thumbs keys ---

type savedKeyFake struct {
	notices []oled.Notice
	likes   int
	log     bytes.Buffer
}

func savedKeyServer(t *testing.T, source, location, track, artist string) (*Server, *savedKeyFake, *savedFwd) {
	t.Helper()
	s, fw := savedServer(t)
	f := &savedKeyFake{}
	s.logger = slog.New(slog.NewTextHandler(&f.log, &slog.HandlerOptions{Level: slog.LevelDebug}))
	s.spotifyStreaming = func() bool { return false }
	s.spotifyLikeCurrent = func(context.Context) (SpotifyLikedTrack, error) { f.likes++; return SpotifyLikedTrack{}, nil }
	s.spotifyUnlikeCurrent = func(context.Context) (SpotifyLikedTrack, error) { return SpotifyLikedTrack{}, nil }
	s.playModeShowFn = func(n oled.Notice) { f.notices = append(f.notices, n) }
	body := nowPlayingXML(source, "PLAY_STATE", location, "")
	if track != "" {
		body = strings.Replace(body, "</nowPlaying>", "<track>"+track+"</track><artist>"+artist+"</artist><album>Live</album></nowPlaying>", 1)
	}
	s.boxNowReadFn = func(context.Context) (*boxapi.NowPlaying, error) { return boxapi.ParseNowPlaying([]byte(body)), nil }
	return s, f, fw
}

// Thumbs up on radio saves the ICY song, split into artist and title, shows
// it on the panel and hands it on; thumbs down within the window takes it back.
func TestThumbsUpOnRadioSavesAndThumbsDownUndoes(t *testing.T) {
	s, f, fw := savedKeyServer(t, "UPNP", "http://127.0.0.1:8888/stream/1", "", "")
	s.recentRadioCard = recentCardCtx{key: "radio:ndr1", name: "NDR 1"}
	s.play.setICYTitle("Dire Straits - Sultans of Swing")
	s.ThumbsKeyPress(true, false, "trace")
	got := savedSongsOf(t, s)
	if len(got) != 1 || got[0].Artist != "Dire Straits" || got[0].Title != "Sultans of Swing" || got[0].Station != "NDR 1" || got[0].Source != "radio" {
		t.Fatalf("songs = %+v", got)
	}
	if f.likes != 0 {
		t.Fatal("radio reached the Spotify like")
	}
	if len(f.notices) != 1 || f.notices[0].Line1 != "SAVED" {
		t.Fatalf("notices = %+v", f.notices)
	}
	if len(fw.list()) != 1 {
		t.Fatalf("forwards = %v", fw.list())
	}
	time.Sleep(likeKeyMinGap / 10)
	s.likeKey.lastDown = time.Time{}
	s.ThumbsKeyPress(false, false, "trace")
	if got := savedSongsOf(t, s); len(got) != 0 {
		t.Fatalf("thumbs down did not take the save back: %+v", got)
	}
	if n := f.notices[len(f.notices)-1]; n.Line1 != "REMOVED" {
		t.Fatalf("last notice = %+v", n)
	}
}

// Thumbs down after the window, or with nothing saved, does nothing.
func TestThumbsDownOutsideTheWindowDoesNothing(t *testing.T) {
	s, _, _ := savedKeyServer(t, "UPNP", "http://127.0.0.1:8888/stream/1", "", "")
	s.recentRadioCard = recentCardCtx{key: "radio:x", name: "X"}
	s.play.setICYTitle("ABBA - Waterloo")
	s.ThumbsKeyPress(true, false, "stats")
	s.savedKey.undoAt = time.Now().Add(-savedSongUndoWindow - time.Second)
	s.ThumbsKeyPress(false, false, "stats")
	if got := savedSongsOf(t, s); len(got) != 1 {
		t.Fatalf("a late thumbs down removed the song: %+v", got)
	}
}

// A station that sends no song saves nothing and says so.
func TestThumbsUpWithoutSongInfo(t *testing.T) {
	s, f, fw := savedKeyServer(t, "LOCAL_INTERNET_RADIO", "", "", "")
	s.recentRadioCard = recentCardCtx{key: "radio:x", name: "X"}
	s.ThumbsKeyPress(true, false, "trace")
	if got := savedSongsOf(t, s); len(got) != 0 {
		t.Fatalf("songs = %+v", got)
	}
	if len(f.notices) != 1 || f.notices[0].Line1 != "NO SONG INFO" {
		t.Fatalf("notices = %+v", f.notices)
	}
	if len(fw.list()) != 0 {
		t.Fatal("nothing was saved, yet something was handed on")
	}
}

// A library song is saved with what lets it play again.
func TestThumbsUpOnALibrarySong(t *testing.T) {
	s, _, _ := savedKeyServer(t, "UPNP", "http://192.168.1.5:9000/music/track.flac", "Waterloo", "ABBA")
	s.ThumbsKeyPress(true, false, "trace")
	got := savedSongsOf(t, s)
	if len(got) != 1 || got[0].Source != "library" || got[0].Title != "Waterloo" || got[0].Artist != "ABBA" ||
		got[0].URL != "http://192.168.1.5:9000/music/track.flac" || got[0].Album != "Live" {
		t.Fatalf("songs = %+v", got)
	}
}

// A key bound to something else still saves (the binding runs as well, in
// cmd/agent), but on Spotify a bound key does not like. An unbound key on
// STR's Spotify likes AND saves, and the display keeps the like's notice.
func TestBoundThumbsKeySavesButDoesNotLike(t *testing.T) {
	s, f, _ := savedKeyServer(t, "UPNP", "http://127.0.0.1:8888/stream/1", "", "")
	s.recentRadioCard = recentCardCtx{key: "radio:x", name: "X"}
	s.play.setICYTitle("ABBA - Waterloo")
	s.ThumbsKeyPress(true, true, "trace")
	if got := savedSongsOf(t, s); len(got) != 1 {
		t.Fatalf("a bound key did not save: %+v", got)
	}
	s2, f2, _ := savedKeyServer(t, "UPNP", "http://127.0.0.1:8888/spotify/stream-4.ogg", "", "")
	s2.spotifyStreaming = func() bool { return true }
	s2.spotifySongNow = SpotifyNowPlaying{Track: "Waterloo", Artist: "ABBA"}
	s2.recentSpotifyCard = recentCardCtx{key: "spotify:playlist:x", name: "Oldies"}
	s2.ThumbsKeyPress(true, true, "trace")
	if f2.likes != 0 {
		t.Fatal("a bound key liked on Spotify")
	}
	if got := savedSongsOf(t, s2); len(got) != 1 || got[0].Source != "spotify" || got[0].Station != "Oldies" {
		t.Fatalf("a bound key on Spotify did not save: %+v", got)
	}
	// Unbound on Spotify: the like, and the save on top.
	s2.likeKey.lastUp = time.Time{}
	f2.notices = nil
	s2.spotifySongNow = SpotifyNowPlaying{Track: "Dancing Queen", Artist: "ABBA"}
	s2.ThumbsKeyPress(true, false, "trace")
	if f2.likes != 1 {
		t.Fatalf("an unbound key on Spotify liked %d times", f2.likes)
	}
	if got := savedSongsOf(t, s2); len(got) != 2 {
		t.Fatalf("an unbound key on Spotify did not save as well: %+v", got)
	}
	for _, n := range f2.notices {
		if n.Line1 == "SAVED" {
			t.Fatalf("the save replaced the like's notice: %+v", f2.notices)
		}
	}
	_ = f
}

// Thumbs up saves from every source that names its song (Jens, 2026-12-21),
// and still nothing from AUX or a station that names none.
func TestCurrentSavableSongEverySource(t *testing.T) {
	doc := func(source, location, extra string) string {
		body := nowPlayingXML(source, "PLAY_STATE", location, "")
		return strings.Replace(body, "</nowPlaying>", extra+"</nowPlaying>", 1)
	}
	cases := []struct {
		name, body                   string
		engine                       bool
		wantWhy, wantSource, wantSta string
		wantArtist, wantTitle        string
	}{
		{name: "STR Spotify engine", engine: true,
			body:       doc("UPNP", "http://127.0.0.1:8888/spotify/stream-4.ogg", ""),
			wantSource: "spotify", wantSta: "Oldies", wantArtist: "ABBA", wantTitle: "Waterloo"},
		{name: "Bose's own Spotify",
			body:       doc("SPOTIFY", "spotify:track:x", "<track>Waterloo</track><artist>ABBA</artist><album>Waterloo</album>"),
			wantSource: "spotify", wantSta: "Spotify", wantArtist: "ABBA", wantTitle: "Waterloo"},
		{name: "Pandora",
			body:       doc("PANDORA", "111", "<track>Clair de Lune</track><artist>Lang Lang</artist><stationName>Lang Lang Radio</stationName>"),
			wantSource: "pandora", wantSta: "Lang Lang Radio", wantArtist: "Lang Lang", wantTitle: "Clair de Lune"},
		{name: "Pandora before its first song",
			body:    doc("PANDORA", "111", "<track>Lang Lang Radio</track><stationName>Lang Lang Radio</stationName>"),
			wantWhy: "no-song-info", wantSource: "pandora"},
		{name: "iHeartRadio",
			body:       doc("IHEART", "555", "<track>Bad Habits</track><artist>Ed Sheeran</artist><stationName>Z100</stationName>"),
			wantSource: "iheart", wantSta: "Z100", wantArtist: "Ed Sheeran", wantTitle: "Bad Habits"},
		{name: "AUX",
			body:    doc("AUX", "", ""),
			wantWhy: "unsupported-source", wantSource: "AUX"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, _, _ := savedKeyServer(t, "AUX", "", "", "")
			body := c.body
			s.boxNowReadFn = func(context.Context) (*boxapi.NowPlaying, error) { return boxapi.ParseNowPlaying([]byte(body)), nil }
			if c.engine {
				s.spotifySongNow = SpotifyNowPlaying{Track: "Waterloo", Artist: "ABBA", Cover: "https://i.scdn.co/image/x"}
				s.recentSpotifyCard = recentCardCtx{key: "spotify:playlist:x", name: "Oldies"}
			}
			got, why := s.currentSavableSong(context.Background())
			if why != c.wantWhy || got.Source != c.wantSource {
				t.Fatalf("why=%q source=%q, want %q %q (%+v)", why, got.Source, c.wantWhy, c.wantSource, got)
			}
			if c.wantWhy != "" {
				return
			}
			if got.Station != c.wantSta || got.Artist != c.wantArtist || got.Title != c.wantTitle {
				t.Fatalf("song = %+v", got)
			}
			if c.engine && got.Art != "https://i.scdn.co/image/x" {
				t.Fatalf("engine song art = %q", got.Art)
			}
		})
	}
}

// The diagnostic names every press with its origin and outcome.
func TestSavedSongsDebugListsPresses(t *testing.T) {
	s, _, _ := savedKeyServer(t, "AUX", "", "", "")
	s.ThumbsKeyPress(true, false, "stats")
	s.NoteThumbFrame()
	d := s.SavedSongsDebug().(map[string]any)
	presses := d["presses"].([]savedSongPress)
	if len(presses) != 1 || presses[0].Origin != "stats" || presses[0].Outcome != "unsupported-source" || presses[0].Source != "AUX" {
		t.Fatalf("presses = %+v", presses)
	}
	if d["bareThumbFrames"] != 1 {
		t.Fatalf("frames = %v", d["bareThumbFrames"])
	}
}
