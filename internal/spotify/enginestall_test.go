package spotify

import (
	"bytes"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"
)

type stallRig struct {
	m   *Manager
	d   *oggDrain
	log *bytes.Buffer
	now time.Time
}

// newStallRig is a drain with a speaker attached to an engine in play, on a
// clock the test moves.
func newStallRig() *stallRig {
	r := &stallRig{log: &bytes.Buffer{}, now: time.Date(2026, 12, 18, 12, 44, 30, 0, time.UTC)}
	r.m = &Manager{logger: slog.New(slog.NewTextHandler(r.log, nil))}
	r.m.sink = io.Discard
	r.m.engineActive = true
	r.m.lastEngineActiveAt = r.now.Add(-time.Minute)
	r.d = &oggDrain{m: r.m, leadCapSec: 12, now: func() time.Time { return r.now }}
	return r
}

var audioPage = []byte{'O', 'g', 'g', 'S', 0, 0}

func (r *stallRig) warned() bool {
	return strings.Contains(r.log.String(), "the engine sent no audio for a while")
}

// The #2550 bundle: forty seconds into the song the speaker showed "Loading"
// for seventeen seconds and STR logged nothing. A gap that long between two
// pages, with the speaker attached and the engine in play, is now a line.
func TestEngineGapMidPlaybackIsLogged(t *testing.T) {
	r := newStallRig()
	r.d.stampEngineGap()
	r.now = r.now.Add(17 * time.Second)
	r.d.noteEngineGap(audioPage)
	if !r.warned() {
		t.Fatalf("a 17 s gap mid-playback left no line: %q", r.log.String())
	}
	if !strings.Contains(r.log.String(), "gapSec=17") {
		t.Fatalf("the line does not say how long: %q", r.log.String())
	}
}

// A shorter gap gets the quiet line, not the warning.
func TestAShortEngineGapIsNoted(t *testing.T) {
	r := newStallRig()
	r.d.stampEngineGap()
	r.now = r.now.Add(3 * time.Second)
	r.d.noteEngineGap(audioPage)
	if r.warned() || !strings.Contains(r.log.String(), "a gap in the engine's audio") {
		t.Fatalf("a 3 s gap: %q", r.log.String())
	}
}

func TestEngineGapStaysQuietOnOrdinaryPages(t *testing.T) {
	r := newStallRig()
	r.d.stampEngineGap()
	r.now = r.now.Add(800 * time.Millisecond)
	r.d.noteEngineGap(audioPage)
	if r.warned() {
		t.Fatal("an ordinary page interval was logged as a stall")
	}
	if r.log.Len() != 0 {
		t.Fatalf("an ordinary page interval left a line: %q", r.log.String())
	}
}

// A pause in the Spotify app stops the engine on purpose; the resume's
// "playing" comes after the last page.
func TestEngineGapAcrossAPauseIsNoStall(t *testing.T) {
	r := newStallRig()
	r.d.stampEngineGap()
	r.now = r.now.Add(time.Minute)
	r.m.lastEngineActiveAt = r.now.Add(-time.Second) // resumed
	r.d.noteEngineGap(audioPage)
	if r.warned() {
		t.Fatal("a resume after a pause was logged as a stall")
	}
	r2 := newStallRig()
	r2.d.stampEngineGap()
	r2.m.engineActive = false // still paused
	r2.now = r2.now.Add(time.Minute)
	r2.d.noteEngineGap(audioPage)
	if r2.warned() {
		t.Fatal("a paused engine was logged as a stall")
	}
}

// A speaker that left or re-attached in between is not waiting on the engine.
func TestEngineGapAcrossAnotherAttachmentIsNoStall(t *testing.T) {
	r := newStallRig()
	r.d.stampEngineGap()
	r.m.sink = &bytes.Buffer{} // a new attachment
	r.now = r.now.Add(time.Minute)
	r.d.noteEngineGap(audioPage)
	if r.warned() {
		t.Fatal("a re-attached speaker was logged as a stall")
	}

	r2 := newStallRig()
	r2.m.sink = nil // nobody listening when the drain was done
	r2.d.stampEngineGap()
	r2.m.sink = io.Discard
	r2.now = r2.now.Add(time.Minute)
	r2.d.noteEngineGap(audioPage)
	if r2.warned() {
		t.Fatal("a gap that began with no speaker attached was logged as a stall")
	}
}
