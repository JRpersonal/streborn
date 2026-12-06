// Tests for STR's own recall of a key whose last start the speaker never
// played (#2228): it takes the full recall from the song that start began
// with, never the warm fast path that resumed the paused engine a minute into
// the first song.

package spotify

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/recallintent"
)

// The #2228 sequence: the pair never played the first start, the engine
// streamed a minute of its first song and stands paused there, and STR's
// re-push recalls the same key. The recall reloads the playlist paused on the
// song the start began with, so the song plays from its beginning.
func TestPlayRestartUnheardTakesTheFullRecallFromTheStartSong(t *testing.T) {
	m, calls := pausedEngine(t)
	const ctxURI = "spotify:playlist:abc"
	makeWarm(m, ctxURI)
	m.mu.Lock()
	m.lastDetachAt = time.Now() // the speaker let go a moment ago
	m.mu.Unlock()
	m.noteRecallStart(ctxURI, "spotify:track:first")
	m.resume.note(ctxURI, "spotify:track:second") // the unheard minute ran past the first song
	m.ArmRecallCut()

	if err := m.Play(recallintent.WithRestartUnheard(context.Background()), ctxURI, PlayOptions{}); err != nil {
		t.Fatalf("Play: %v", err)
	}
	got := calls()
	if !sawPath(got, "/player/play") {
		t.Fatalf("an unheard start must be loaded again, calls %v", got)
	}
	if sawPath(got, "/player/next") {
		t.Errorf("an unheard start must not move on to the next song, calls %v", got)
	}
}

// The body of that reload names the song the unheard start began with.
func TestPlayRestartUnheardSkipsToTheStartSong(t *testing.T) {
	m, calls, cleanup := mockLibrespot(t)
	defer cleanup()
	const ctxURI = "spotify:playlist:abc"
	makeWarm(m, ctxURI)
	m.noteRecallStart(ctxURI, "spotify:track:first")
	m.resume.note(ctxURI, "spotify:track:second")

	if err := m.Play(recallintent.WithRestartUnheard(context.Background()), ctxURI, PlayOptions{}); err != nil {
		t.Fatalf("Play: %v", err)
	}
	body, ok := bodyForPath(calls(), "/player/play")
	if !ok {
		t.Fatalf("no reload, calls %v", pathsOf(calls()))
	}
	if !strings.Contains(body, `"skip_to_uri":"spotify:track:first"`) || !strings.Contains(body, `"paused":true`) {
		t.Errorf("reload body = %s, want a paused load on spotify:track:first", body)
	}
}

// Without a start on record (another key's recall came last) the reload
// starts on the resume point as every full recall does.
func TestPlayRestartUnheardWithoutStartUsesTheResumePoint(t *testing.T) {
	m, calls, cleanup := mockLibrespot(t)
	defer cleanup()
	const ctxURI = "spotify:playlist:abc"
	makeWarm(m, ctxURI)
	m.noteRecallStart("spotify:playlist:other", "spotify:track:elsewhere")
	m.resume.note(ctxURI, "spotify:track:resume-here")

	if err := m.Play(recallintent.WithRestartUnheard(context.Background()), ctxURI, PlayOptions{}); err != nil {
		t.Fatalf("Play: %v", err)
	}
	body, _ := bodyForPath(calls(), "/player/play")
	if !strings.Contains(body, `"skip_to_uri":"spotify:track:resume-here"`) {
		t.Errorf("reload body = %s, want the resume point", body)
	}
}

// A shuffle key's unheard start is loaded again with a fresh pick; the song
// it began with is no resume point for a shuffle key.
func TestPlayRestartUnheardShuffleReloads(t *testing.T) {
	m, calls, cleanup := mockLibrespot(t)
	defer cleanup()
	const ctxURI = "spotify:playlist:abc"
	makeWarm(m, ctxURI)
	m.noteRecallStart(ctxURI, "spotify:track:first")

	if err := m.Play(recallintent.WithRestartUnheard(context.Background()), ctxURI, PlayOptions{Shuffle: true}); err != nil {
		t.Fatalf("Play: %v", err)
	}
	body, ok := bodyForPath(calls(), "/player/play")
	if !ok {
		t.Fatalf("no reload, calls %v", pathsOf(calls()))
	}
	if strings.Contains(body, "skip_to_uri") {
		t.Errorf("a shuffle reload must not pin a song, body %s", body)
	}
}

// A plain re-press of the playing key still takes the fast path: only STR's
// recall of an unheard start changes.
func TestPlayWithoutRestartKeepsTheFastPath(t *testing.T) {
	m, calls := pausedEngine(t)
	const ctxURI = "spotify:playlist:abc"
	makeWarm(m, ctxURI)
	m.noteRecallStart(ctxURI, "spotify:track:first")
	m.ArmRecallCut()

	if err := m.Play(context.Background(), ctxURI, PlayOptions{}); err != nil {
		t.Fatalf("Play: %v", err)
	}
	if got := calls(); sawPath(got, "/player/play") {
		t.Errorf("a re-press of a played key must not reload, calls %v", got)
	}
}

// The resume check records the song a recall started on once the engine plays
// it, and only for that recall's context.
func TestConfirmRecallNotesTheStartSong(t *testing.T) {
	m, _, cleanup := mockLibrespot(t)
	defer cleanup()
	const ctxURI = "spotify:playlist:abc"
	if err := m.Play(context.Background(), ctxURI, PlayOptions{}); err != nil {
		t.Fatalf("Play: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for m.recallStartFor(ctxURI) == "" && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if got := m.recallStartFor(ctxURI); got != "spotify:track:cur" {
		t.Fatalf("recallStartFor = %q, want spotify:track:cur", got)
	}
	if got := m.recallStartFor("spotify:playlist:other"); got != "" {
		t.Errorf("another context must not inherit the start, got %q", got)
	}
}
