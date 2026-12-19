package main

import (
	"io"
	"log/slog"
	"testing"
)

// Field diagnostic, ST20, v1.20.1: a held forced re-sync was released while
// STR's library queue was repairing a folder track the speaker had dropped in
// a Wi-Fi outage. The speaker read INVALID_SOURCE, which is a free box, and
// all six keys were written in the middle of the repair. While the queue has
// the speaker, both write paths now read it as playing.
func TestTheLibraryQueueHoldsPresetWrites(t *testing.T) {
	r := &reconciler{logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	r.sourcePlayState = func(string) (string, bool, bool, bool) { return "INVALID_SOURCE", false, false, true }

	src, playing, paused, known := r.sourcePlayStateNow("")
	if forcedWriteBusy(src, playing || paused, known) {
		t.Fatal("an idle INVALID_SOURCE box with no queue bound reads as busy")
	}

	busy := true
	r.setLibraryQueueBusy(func() bool { return busy })
	src, playing, paused, known = r.sourcePlayStateNow("")
	if !forcedWriteBusy(src, playing || paused, known) {
		t.Fatal("a box whose library queue is repairing a dropped track reads as free")
	}
	if src != "INVALID_SOURCE" {
		t.Fatalf("source = %q, want the speaker's own", src)
	}

	busy = false
	src, playing, paused, known = r.sourcePlayStateNow("")
	if forcedWriteBusy(src, playing || paused, known) {
		t.Fatal("the hold outlived the library queue")
	}
}
