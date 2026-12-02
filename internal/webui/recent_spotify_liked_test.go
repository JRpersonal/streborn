package webui

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/JRpersonal/streborn/internal/presets"
)

// Discussion #2229 (ST10 on v1.11.0): two household members each play their
// own Liked Songs, and the engine announces the same playlist id for both
// (likedTestURI). Key 8 held the second member's copy, renamed "Liked Songs
// (GW)". When the first member played HIS Liked Songs from the Spotify app,
// Recently played named the card after key 8 (namedBy=preset), the speaker's
// status then reported that name as the playing title, and the app's save
// from what plays stored "Liked Songs (GW)" on his key 1.

// likedServer is a Server whose engine is logged in as whatever *user holds,
// with key 8 holding the second member's Liked Songs and key 4 a playlist
// saved by the same member. Spotify's name lookup answers nothing (it was
// answering 429 in the report).
func likedServer(t *testing.T, user *string, keys ...presets.Preset) *Server {
	t.Helper()
	store, err := presets.Load(filepath.Join(t.TempDir(), "presets.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) == 0 {
		keys = []presets.Preset{
			{Slot: 4, Type: "spotify", Name: "Family Mix", URI: "spotify:playlist:TestPlaylistMix0001", Account: "second-user", Art: "https://i.scdn.co/mix.jpg"},
			{Slot: 8, Type: "spotify", Name: "Liked Songs (GW)", URI: likedTestURI, Account: "second-user", Art: "https://i.scdn.co/gw.jpg"},
		}
	}
	for _, p := range keys {
		if err := store.SetSlot(p); err != nil {
			t.Fatal(err)
		}
	}
	s := newConnectRecentServer(&fakeSpotifyMeta{})
	s.presets = store
	// Read on the caller's goroutine: the song hook asks synchronously.
	s.spotifyUser = func(context.Context) string { return *user }
	return s
}

func lastRecent(t *testing.T, s *Server) (name, art, account string) {
	t.Helper()
	all := s.recent.All()
	if len(all) == 0 {
		t.Fatal("nothing filed in Recently played")
	}
	e := all[len(all)-1]
	return e.CardName, e.CardArt, e.Account
}

func TestRecentLikedSongsNotNamedByAnotherAccountsKey(t *testing.T) {
	t.Parallel()
	user := "first-user"
	s := likedServer(t, &user)
	s.NoteRecentSpotifyTrack(SpotifyNowPlaying{Track: "Heaven And Earth", Cover: "https://i.scdn.co/song.jpg",
		TrackURI: "spotify:track:t1", ContextURI: likedTestURI})

	name, art, acct := lastRecent(t, s)
	if name == "Liked Songs (GW)" || art == "https://i.scdn.co/gw.jpg" {
		t.Fatalf("the card took the other account's key: name=%q art=%q", name, art)
	}
	if name != recentSpotifySessionName || acct != "first-user" {
		t.Fatalf("card = %q for %q, want the placeholder for first-user", name, acct)
	}
	// What the apps read as the playing title, and so what a save from what
	// plays stores on a key.
	if got := string(s.withStationName([]byte(connectSpotifyNowPlaying))); strings.Contains(got, "GW") {
		t.Fatalf("the status names the other account's key: %s", got)
	}
}

func TestRecentLikedSongsNamedByTheOwnAccountsKey(t *testing.T) {
	t.Parallel()
	user := "second-user"
	s := likedServer(t, &user)
	s.NoteRecentSpotifyTrack(SpotifyNowPlaying{Track: "Intro", TrackURI: "spotify:track:t1", ContextURI: likedTestURI})

	if name, art, _ := lastRecent(t, s); name != "Liked Songs (GW)" || art != "https://i.scdn.co/gw.jpg" {
		t.Fatalf("the saving account's own Liked Songs lost its key's name: name=%q art=%q", name, art)
	}
	if got := string(s.withStationName([]byte(connectSpotifyNowPlaying))); !strings.Contains(got, "<stationName>Liked Songs (GW)</stationName>") {
		t.Fatalf("the status does not name the key: %s", got)
	}
}

// An engine that cannot say who is logged in names no Liked Songs key: a
// wrong name is what stuck on the reporter's key, an unnamed card costs
// nothing.
func TestRecentLikedSongsUnknownAccountNamesNoKey(t *testing.T) {
	t.Parallel()
	user := ""
	s := likedServer(t, &user)
	s.NoteRecentSpotifyTrack(SpotifyNowPlaying{Track: "Intro", TrackURI: "spotify:track:t1", ContextURI: likedTestURI})
	if name, _, _ := lastRecent(t, s); name != recentSpotifySessionName {
		t.Fatalf("card = %q, want the placeholder", name)
	}

	// A key saved without an account cannot be told to be anyone's either.
	user = "first-user"
	s = likedServer(t, &user, presets.Preset{Slot: 8, Type: "spotify", Name: "Liked Songs (GW)", URI: likedTestURI})
	s.NoteRecentSpotifyTrack(SpotifyNowPlaying{Track: "Intro", TrackURI: "spotify:track:t1", ContextURI: likedTestURI})
	if name, _, _ := lastRecent(t, s); name != recentSpotifySessionName {
		t.Fatalf("card = %q from a key without an account, want the placeholder", name)
	}
}

// Every other playlist is the same list for everyone: the key still names it,
// whoever plays it.
func TestRecentSharedPlaylistStillNamedByAnyAccountsKey(t *testing.T) {
	t.Parallel()
	user := "first-user"
	s := likedServer(t, &user)
	s.NoteRecentSpotifyTrack(SpotifyNowPlaying{Track: "Intro", TrackURI: "spotify:track:t1", ContextURI: "spotify:playlist:TestPlaylistMix0001"})
	if name, _, _ := lastRecent(t, s); name != "Family Mix" {
		t.Fatalf("card = %q, want the key's name", name)
	}
}

// The second member's Liked Songs plays (from their key or their app), then
// the first member takes the speaker over with his own: same URI, so only the
// account tells, and his songs get a card of their own.
func TestRecentLikedSongsAccountTakeoverStartsNewCard(t *testing.T) {
	t.Parallel()
	user := "second-user"
	s := likedServer(t, &user)
	s.NoteRecentSpotifyTrack(SpotifyNowPlaying{Track: "Song A", TrackURI: "spotify:track:a", ContextURI: likedTestURI})
	if name, _, _ := lastRecent(t, s); name != "Liked Songs (GW)" {
		t.Fatalf("first card = %q", name)
	}

	user = "first-user"
	s.NoteRecentSpotifyTrack(SpotifyNowPlaying{Track: "Song B", TrackURI: "spotify:track:b", ContextURI: likedTestURI})
	name, _, acct := lastRecent(t, s)
	if name != recentSpotifySessionName || acct != "first-user" {
		t.Fatalf("after the takeover the song is filed as %q for %q, want the placeholder for first-user", name, acct)
	}
	if got := string(s.withStationName([]byte(connectSpotifyNowPlaying))); strings.Contains(got, "GW") {
		t.Fatalf("the status still names the other account's key: %s", got)
	}

	// The same account carrying on stays on its card.
	s.NoteRecentSpotifyTrack(SpotifyNowPlaying{Track: "Song C", TrackURI: "spotify:track:c", ContextURI: likedTestURI})
	if name, _, acct := lastRecent(t, s); name != recentSpotifySessionName || acct != "first-user" {
		t.Fatalf("the next song moved to %q for %q", name, acct)
	}
}

// A Liked Songs key without a cover is completed only from its own account's
// songs: another member's song cover is not its picture.
func TestLikedSongsKeyNotCompletedFromAnotherAccountsSong(t *testing.T) {
	t.Parallel()
	user := "first-user"
	s := likedServer(t, &user, presets.Preset{Slot: 8, Type: "spotify", Name: "Liked Songs (GW)", URI: likedTestURI, Account: "second-user"})
	s.NoteRecentSpotifyTrack(SpotifyNowPlaying{Track: "Song", Cover: "https://i.scdn.co/song.jpg", TrackURI: "spotify:track:a", ContextURI: likedTestURI})
	if p, _ := s.presets.Get(8); p.Art != "" {
		t.Fatalf("key 8 took another account's song cover: %q", p.Art)
	}

	user = "second-user"
	s.NoteRecentSpotifyTrack(SpotifyNowPlaying{Track: "Other song", Cover: "https://i.scdn.co/own.jpg", TrackURI: "spotify:track:b", ContextURI: likedTestURI})
	if p, _ := s.presets.Get(8); p.Art != "https://i.scdn.co/own.jpg" {
		t.Fatalf("key 8 was not completed from its own account's song: %q", p.Art)
	}
}
