package spotify

import (
	"context"
	"io"
	"testing"
	"time"
)

// reasonRecorder wires a SetOnActivate callback that hands back the reason
// each switch was asked for.
func reasonRecorder(m *Manager) <-chan ActivateReason {
	got := make(chan ActivateReason, 4)
	m.SetOnActivate(func(ctx context.Context) { got <- ActivateReasonOf(ctx) })
	return got
}

func wantReason(t *testing.T, got <-chan ActivateReason, want ActivateReason) {
	t.Helper()
	select {
	case r := <-got:
		if r != want {
			t.Fatalf("the switch was asked for as %v, want %v", r, want)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("no switch was asked for, want one as %v", want)
	}
}

// #1077: a stream started in the Spotify app while the speaker was on
// another source is the app taking the speaker over. The callback has to
// know, or the play on record keeps the key STR recalled hours earlier, and
// the drop recovery recalls that key when the app's stream drops.
func TestAppPlaybackOnAnotherSourceIsATakeover(t *testing.T) {
	m := newAppSkipTestManager()
	got := reasonRecorder(m)
	m.maybeActivate()
	wantReason(t, got, ActivateTakeover)
}

// A switch while one of STR's own recalls is in flight is not the Spotify
// app's: the recall records its own play.
func TestAppPlaybackDuringARecallIsNoTakeover(t *testing.T) {
	m := newAppSkipTestManager()
	got := reasonRecorder(m)
	m.recallUntil = time.Now().Add(time.Minute)
	m.maybeActivate()
	wantReason(t, got, ActivateRepoint)
}

// Another playlist picked in the Spotify app replaces what the speaker
// played, a key's playlist included.
func TestPlaylistChangedInTheAppIsATakeover(t *testing.T) {
	m := newAppSkipTestManager()
	got := reasonRecorder(m)
	m.sink = io.Discard
	m.repointBox("spotify:playlist:key", "spotify:playlist:app")
	wantReason(t, got, ActivateContextChange)
}

func TestPlaylistChangeDuringARecallIsNoTakeover(t *testing.T) {
	m := newAppSkipTestManager()
	got := reasonRecorder(m)
	m.sink = io.Discard
	m.recallUntil = time.Now().Add(time.Minute)
	m.repointBox("spotify:playlist:old", "spotify:playlist:key")
	wantReason(t, got, ActivateRepoint)
}

// A skip or seek in the Spotify app goes on with the session the speaker
// plays: a key's playlist stays that key's.
func TestAppSkipIsNoTakeover(t *testing.T) {
	m := newAppSkipTestManager()
	got := reasonRecorder(m)
	m.sink = io.Discard
	m.repointForForeignSkip()
	wantReason(t, got, ActivateRepoint)
}

func TestActivateReasonOfAContextWithoutOne(t *testing.T) {
	if r := ActivateReasonOf(context.Background()); r != ActivateRepoint {
		t.Fatalf("a bare context reads as %v, want %v", r, ActivateRepoint)
	}
	if AppTookOver(context.Background()) {
		t.Fatal("a bare context must not read as the Spotify app taking over")
	}
	for _, r := range []ActivateReason{ActivateTakeover, ActivateContextChange} {
		if !AppTookOver(withActivateReason(context.Background(), r)) {
			t.Fatalf("%v must read as the Spotify app taking over", r)
		}
	}
}
