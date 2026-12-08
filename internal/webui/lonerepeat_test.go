package webui

import (
	"io"
	"log/slog"
	"path/filepath"
	"testing"
)

// A lone library track loops on the sticky Repeat-one (singletrackend.go), but
// the app offered no repeat control for it and GET /api/queue could not tell
// it either: with no queue running, the answer carried the idle queue's own
// repeat, which a folder key that dropped Repeat-one for its run (#2269) or an
// agent restart had left at off, while the track looped (#2376).

func TestTheIdleQueueAnswerNamesTheStickyPlayMode(t *testing.T) {
	s, _ := newPlayTestServer(t)
	s.playModePath = filepath.Join(t.TempDir(), "play-mode")
	s.savePlayMode(true, repeatOne)
	// What a folder key with many tracks leaves on the idle queue (#2269).
	s.queue.setRepeat(repeatOff)
	s.queue.setShuffle(false)

	got := queueAnswer(t, s)
	if got["repeat"] != "one" || got["shuffle"] != true {
		t.Fatalf("idle answer: repeat %v shuffle %v, want the sticky one/true", got["repeat"], got["shuffle"])
	}
	if got["mode_sticky"] != true {
		t.Fatalf("idle answer must mark the mode as the sticky one: %v", got)
	}
}

func TestTheIdleQueueAnswerWithoutAStoredModeSaysOff(t *testing.T) {
	s, _ := newPlayTestServer(t)
	s.playModePath = filepath.Join(t.TempDir(), "play-mode") // never written
	s.queue.setRepeat(repeatAll)

	got := queueAnswer(t, s)
	// Nothing stored: a lone track does not repeat (singleTrackRepeats), so
	// the answer must not claim the idle queue's leftover "all".
	if got["repeat"] != "off" || got["mode_sticky"] != true {
		t.Fatalf("idle answer without a stored mode: repeat %v mode_sticky %v", got["repeat"], got["mode_sticky"])
	}
}

func TestARunningQueueAnswerKeepsItsOwnMode(t *testing.T) {
	s, _ := newPlayTestServer(t)
	s.playModePath = filepath.Join(t.TempDir(), "play-mode")
	s.savePlayMode(false, repeatOne)
	s.queue.load([]queueItem{{URL: "http://192.0.2.10/a.flac"}, {URL: "http://192.0.2.10/b.flac"}}, 0, false, repeatOff)

	got := queueAnswer(t, s)
	if got["active"] != true || got["repeat"] != "off" {
		t.Fatalf("a running folder reports its own repeat: active %v repeat %v", got["active"], got["repeat"])
	}
	if _, ok := got["mode_sticky"]; ok {
		t.Fatalf("a running queue's mode is its own, not the sticky one: %v", got)
	}
}

func TestALoneFileIsWatchedOnlyWhileItsEndWatchRuns(t *testing.T) {
	s := &Server{logger: slog.New(slog.NewTextHandler(io.Discard, nil)), queue: newPlayQueue()}
	tr := singleTrack{boxURL: loneFileURL, title: "Amanda", mime: "audio/flac"}
	gen := s.RecallGeneration()
	s.noteActiveFile(tr, gen)
	if f := s.loneFileInfo(); f == nil || !f.Watched {
		t.Fatalf("a file under its end watch must say so: %+v", f)
	}
	// A watch of an older play ending changes nothing.
	s.noteFileWatchEnded(gen + 1)
	if f := s.loneFileInfo(); f == nil || !f.Watched {
		t.Fatalf("another play's watch ending must not touch this one: %+v", f)
	}
	s.noteFileWatchEnded(gen)
	if s.loneFileWatched() {
		t.Fatal("a file whose end watch returned is not watched: nothing plays it again")
	}
	// A newer play makes the record stale either way.
	s.noteActiveFile(tr, gen)
	s.bumpRecallGen()
	if s.loneFileWatched() {
		t.Fatal("a newer play supersedes the file's watch")
	}
}
