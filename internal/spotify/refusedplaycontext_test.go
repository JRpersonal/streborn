package spotify

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

// Discussion #1077, issue 39 (ST10, v1.20.0): a key whose playlist the
// logged-in account could not open (the engine answered the play with 500,
// "failed resolving context ... 403") left that playlist as the speaker's
// context while the engine went on with the one before. /spotify/info named the
// key's playlist over the other playlist's songs, and the next press of the key
// took the warm fast path and skipped a song of the other playlist. A play the
// engine refuses now leaves the context that plays in place.
func TestRefusedPlayKeepsTheContextThatPlays(t *testing.T) {
	var mu sync.Mutex
	var paths []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/status" {
			_, _ = w.Write([]byte(`{"username":"u","track":{"uri":"spotify:track:liked1","name":"Liked"}}`))
			return
		}
		mu.Lock()
		paths = append(paths, r.URL.Path)
		mu.Unlock()
		if r.URL.Path == "/player/play" {
			http.Error(w, "", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()
	m := newTestManagerAt(t, ts.URL)

	const playing = "spotify:playlist:liked"
	const key = "spotify:playlist:private-of-another-account"
	makeWarm(m, playing)
	m.mu.Lock()
	m.curTrackURI = "spotify:track:liked1"
	m.mu.Unlock()

	if err := m.Play(context.Background(), key, PlayOptions{}); err == nil {
		t.Fatal("a play the engine refused reported success")
	}
	if got := m.PlayingContext(); got != playing {
		t.Fatalf("context after the refused play = %q, want the one still playing %q", got, playing)
	}
	m.mu.Lock()
	track := m.curTrackURI
	m.mu.Unlock()
	if track != "spotify:track:liked1" {
		t.Errorf("song after the refused play = %q, want the one still playing", track)
	}

	// The key pressed again: a full recall of its playlist, never the re-press
	// fast path that skips a song of the playlist that plays.
	_ = m.Play(context.Background(), key, PlayOptions{})
	mu.Lock()
	defer mu.Unlock()
	plays := 0
	for _, p := range paths {
		switch p {
		case "/player/play":
			plays++
		case "/player/next":
			t.Errorf("the second press skipped a song of the other playlist: %v", paths)
		}
	}
	if plays != 2 {
		t.Errorf("plays = %d, want a full recall on each press: %v", plays, paths)
	}
}

// A newer recall or an engine track change since the refused play says what
// plays: the restore leaves it alone.
func TestRefusedPlayRestoreYieldsToNewerState(t *testing.T) {
	m := usableCredManager(t)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.recallSeq = 5
	m.lastContext = "spotify:playlist:engine-moved-on"
	m.restoreContextAfterRefusedPlayLocked("spotify:playlist:key", 5, "spotify:playlist:before", "spotify:track:before")
	if m.lastContext != "spotify:playlist:engine-moved-on" {
		t.Fatalf("an engine track change was overwritten: %q", m.lastContext)
	}
	m.lastContext = "spotify:playlist:key"
	m.restoreContextAfterRefusedPlayLocked("spotify:playlist:key", 4, "spotify:playlist:before", "spotify:track:before")
	if m.lastContext != "spotify:playlist:key" {
		t.Fatalf("a newer recall's context was overwritten: %q", m.lastContext)
	}
}
