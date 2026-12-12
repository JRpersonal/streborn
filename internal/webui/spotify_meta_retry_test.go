package webui

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/presets"
)

// The field case of 2026-12-12 (an ST30): a second account connected from the
// Spotify app and started a private playlist, and the name lookup four seconds
// later found the engine's /token busy past its deadline. The Recently played
// card and the key stayed "Spotify" with no cover, because nothing asked again.

const (
	retryURI       = "spotify:playlist:fresh"
	retryName      = "Worship Hits"
	retryCover     = "https://mosaic.scdn.co/300/fresh"
	retrySongCover = "https://i.scdn.co/image/song-one"
)

// fakeTokenMeta is the engine's lookup with a token endpoint that hangs until
// the caller's deadline while the engine is still logging in (ready false),
// which the engine reports as "ask again". Once ready it answers from table;
// a context it does not know is Spotify's final "not found".
type fakeTokenMeta struct {
	mu    sync.Mutex
	ready bool
	calls map[string]int
	table map[string][2]string // uri -> {cover, title}
}

func (f *fakeTokenMeta) metaRetry(ctx context.Context, uri string) (cover, title string, retry bool) {
	f.mu.Lock()
	if f.calls == nil {
		f.calls = map[string]int{}
	}
	f.calls[uri]++
	ready := f.ready
	m := f.table[uri]
	f.mu.Unlock()
	if !ready {
		<-ctx.Done()
		return "", "", true
	}
	return m[0], m[1], false
}

func (f *fakeTokenMeta) setReady() {
	f.mu.Lock()
	f.ready = true
	f.mu.Unlock()
}

func (f *fakeTokenMeta) count(uri string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[uri]
}

func newMetaRetryServer(t *testing.T, f *fakeTokenMeta) *Server {
	t.Helper()
	s, _ := newKeyLabelServer(t, nil)
	s.spotifyMetaRetry = f.metaRetry
	s.recentSpotifyMetaTimeout = 50 * time.Millisecond
	s.spotifyMetaRetryDelays = []time.Duration{20 * time.Millisecond, 20 * time.Millisecond, 20 * time.Millisecond}
	return s
}

func waitForCondition(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (s *Server) openSpotifyCardForTest() recentCardCtx {
	s.recentMu.Lock()
	defer s.recentMu.Unlock()
	return s.recentSpotifyCard
}

func TestAPlaylistStartedBeforeTheEngineHadATokenGetsItsNameLater(t *testing.T) {
	t.Parallel()
	f := &fakeTokenMeta{table: map[string][2]string{retryURI: {retryCover, retryName}}}
	s := newMetaRetryServer(t, f)

	s.NoteRecentSpotifyTrack(SpotifyNowPlaying{Track: "Song One", Artist: "A", Cover: retrySongCover, ContextURI: retryURI})
	s.NoteRecentSpotifyTrack(SpotifyNowPlaying{Track: "Song Two", Artist: "A", Cover: "https://i.scdn.co/image/song-two", ContextURI: retryURI})
	rows := entriesFor(s, retryURI)
	if len(rows) != 2 || rows[0].CardName != recentSpotifySessionName || rows[0].CardArt != retrySongCover {
		t.Fatalf("before the token: %+v, want two placeholder rows with the first song's cover", rows)
	}

	f.setReady()
	waitForCondition(t, "the card's real name", func() bool {
		rows := entriesFor(s, retryURI)
		return len(rows) == 2 && rows[0].CardName == retryName && rows[1].CardName == retryName
	})
	for _, r := range entriesFor(s, retryURI) {
		if r.CardArt != retryCover {
			t.Fatalf("row %q kept art %q, want the playlist's cover", r.Track, r.CardArt)
		}
	}
	if c := s.openSpotifyCardForTest(); c.name != retryName || c.art != retryCover {
		t.Fatalf("open card = %q / %q, want the real name and cover", c.name, c.art)
	}
	// The next song is filed under the real name, and asks nobody.
	before := f.count(retryURI)
	s.NoteRecentSpotifyTrack(SpotifyNowPlaying{Track: "Song Three", Cover: "https://i.scdn.co/image/song-three", ContextURI: retryURI})
	rows = entriesFor(s, retryURI)
	if last := rows[len(rows)-1]; last.CardName != retryName || last.CardArt != retryCover {
		t.Fatalf("next song row = %+v", last)
	}
	if f.count(retryURI) != before {
		t.Fatal("a song after the name was known asked the lookup again")
	}
}

func TestAPlaceholderKeyGetsItsNameWhenTheTokenComes(t *testing.T) {
	t.Parallel()
	f := &fakeTokenMeta{table: map[string][2]string{retryURI: {retryCover, retryName}}}
	s := newMetaRetryServer(t, f)
	mustSetSlot(t, s, presets.Preset{Slot: 4, Type: "spotify", URI: retryURI, Name: "Spotify", Account: "jens-main", Shuffle: true})

	s.NoteRecentSpotifyTrack(SpotifyNowPlaying{Track: "Song One", Cover: retrySongCover, ContextURI: retryURI})
	// The first try had no answer: the key took the song's cover, as before.
	p, _ := s.presets.Get(4)
	if p.Name != "Spotify" || p.Art != retrySongCover {
		t.Fatalf("after the first try: %+v", p)
	}
	rev := s.presets.Revision()

	f.setReady()
	waitForCondition(t, "the key's name", func() bool {
		p, _ := s.presets.Get(4)
		return p.Name == retryName
	})
	p, _ = s.presets.Get(4)
	// Only the placeholder name changed; the cover the key already had and
	// everything else stay.
	if p.Art != retrySongCover || p.URI != retryURI || p.Account != "jens-main" || !p.Shuffle {
		t.Fatalf("the later try changed more than the name: %+v", p)
	}
	if got := s.presets.Revision(); got != rev+1 {
		t.Fatalf("store written %d times for one name, want 1", got-rev)
	}
	waitForCondition(t, "the card's name", func() bool {
		rows := entriesFor(s, retryURI)
		return len(rows) == 1 && rows[0].CardName == retryName
	})
}

func TestAKeyTheUserNamedKeepsItsNameAfterALaterTry(t *testing.T) {
	t.Parallel()
	f := &fakeTokenMeta{table: map[string][2]string{retryURI: {retryCover, retryName}}}
	s := newMetaRetryServer(t, f)
	mustSetSlot(t, s, presets.Preset{Slot: 2, Type: "spotify", URI: retryURI, Name: "Sunday Morning"})

	s.NoteRecentSpotifyTrack(SpotifyNowPlaying{Track: "Song One", Cover: retrySongCover, ContextURI: retryURI})
	rev := s.presets.Revision()
	f.setReady()
	// The later try runs (the key still lacked a cover when it was scheduled)
	// and finds the name, but the key keeps the user's.
	waitForCondition(t, "the later try", func() bool { return f.count(retryURI) >= 2 })
	time.Sleep(100 * time.Millisecond)
	p, _ := s.presets.Get(2)
	if p.Name != "Sunday Morning" {
		t.Fatalf("the user's name was replaced: %q", p.Name)
	}
	if got := s.presets.Revision(); got != rev {
		t.Fatalf("store written %d times, want 0", got-rev)
	}
	for _, r := range entriesFor(s, retryURI) {
		if r.CardName != "Sunday Morning" {
			t.Fatalf("card renamed to %q", r.CardName)
		}
	}
}

// A token that never comes: one lookup and one round of later tries per
// playlist, however many songs play, and none at all for a playlist Spotify
// answered "not found" for.
func TestNoRetryStormForAPlaylistThatStaysNameless(t *testing.T) {
	t.Parallel()
	f := &fakeTokenMeta{}
	s := newMetaRetryServer(t, f)
	for i := 0; i < 5; i++ {
		s.NoteRecentSpotifyTrack(SpotifyNowPlaying{Track: "Song " + string(rune('A'+i)), ContextURI: retryURI})
	}
	want := 1 + len(s.spotifyMetaRetryDelays)
	waitForCondition(t, "the later tries", func() bool { return f.count(retryURI) >= want })
	time.Sleep(200 * time.Millisecond)
	if n := f.count(retryURI); n != want {
		t.Fatalf("lookups = %d, want %d (the first and one round of later tries)", n, want)
	}
	// Another card of the same playlist later on does not start a second round.
	s.NoteRecentSpotifyTrack(SpotifyNowPlaying{Track: "Other", ContextURI: "spotify:playlist:other"})
	s.NoteRecentSpotifyTrack(SpotifyNowPlaying{Track: "Song F", ContextURI: retryURI})
	time.Sleep(200 * time.Millisecond)
	if n := f.count(retryURI); n != want+1 {
		t.Fatalf("lookups = %d after the playlist came back, want %d (its new card asks once, no new round)", n, want+1)
	}

	// Spotify answered and does not know it: final, no later try.
	f.setReady()
	s.NoteRecentSpotifyTrack(SpotifyNowPlaying{Track: "Gone", ContextURI: "spotify:playlist:gone"})
	time.Sleep(200 * time.Millisecond)
	if n := f.count("spotify:playlist:gone"); n != 1 {
		t.Fatalf("lookups for a playlist Spotify does not know = %d, want 1", n)
	}
}
