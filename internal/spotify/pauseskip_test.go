package spotify

// pauseskip_test.go replays the 2026-12-04 Portable case of pauseskip.go: a
// Spotify preset paused from STR, Next six seconds later, and the room heard
// the next song about 70 s in.

import (
	"bytes"
	"context"
	"log/slog"
	"testing"
	"time"
)

// noSinkFlushDrain is the real drain with no speaker attached, the engine kept
// hot, every page forwarded at once once a speaker is there, and a fake clock
// so the pacing without a speaker costs no real time.
func noSinkFlushDrain(t *testing.T) (*Manager, *oggDrain, *time.Duration) {
	t.Helper()
	chain := newTestChain(t, 1<<40, nil)
	holdSeams(chain)
	m, d, _ := newDrainHarness(t, chain, 1)
	m.sink = nil
	return m, d, fakeDrainClock(d)
}

// The field: the skip's cut was consumed only at a boundary that reached a
// speaker. The new song's BOS passed with the speaker paused, the cut stayed
// armed, and once the speaker attached every page of the new song was thrown
// away (attachedMs=7651 forwardedKB=0). The boundary ends the cut either way.
func TestASkipCutEndsAtItsBoundaryWithNoSpeakerOnTheStream(t *testing.T) {
	m, d, _ := noSinkFlushDrain(t)
	old := synthVorbisTrack(0x91, 40, false)
	feed(d, old)

	m.NoteSkip()
	next := synthVorbisTrack(0x92, 200, false)
	h := headerPageCount(next)
	feed(d, next[:h+3]) // the new song starts, nobody on the stream
	if m.skipCutArmed() {
		t.Fatal("the skip's cut outlived the new song's boundary because no speaker was on the stream")
	}

	box := &fakeSink{}
	attach(m, box)
	feed(d, next[h+3:h+10])
	want := bytes.Join(next[h+3:h+10], nil)
	if !bytes.Equal(box.buf.Bytes(), want) {
		t.Fatalf("the speaker got %d bytes of the new song after it attached, want all %d", box.buf.Len(), len(want))
	}
}

// A cut whose boundary does not come must not throw a song away in seconds:
// past cutRaceMaxSec the pages it drops wait for the music's pace.
func TestASkipCutDropsNoMoreThanItsBoundUnpaced(t *testing.T) {
	chain := newTestChain(t, 1<<40, nil)
	holdSeams(chain)
	m, d, box := newDrainHarness(t, chain, 1)
	slept := fakeDrainClock(d)
	song := synthVorbisTrack(0xa1, 3000, false) // about 39 s of audio
	h := headerPageCount(song)
	feed(d, song[:h+10])
	sent := box.buf.Len()

	m.NoteSkip()
	rest := song[h+10:]
	feed(d, rest)
	if box.buf.Len() != sent {
		t.Fatal("the cut handed the speaker audio of the song skipped away from")
	}
	dropped := audioSpan(rest)
	// The race covers cutRaceMaxSec, the rest goes at the music's pace (less
	// the clock's one second lead).
	want := dropped - cutRaceMaxSec*time.Second - 2*time.Second
	if *slept < want {
		t.Fatalf("the cut threw away %.0f s of audio and waited only %.1f s for it, want at least %.1f s",
			dropped.Seconds(), slept.Seconds(), want.Seconds())
	}
	if *slept > dropped {
		t.Fatalf("the cut waited %.1f s for %.0f s of audio", slept.Seconds(), dropped.Seconds())
	}
}

// The whole field sequence: pause from STR, Next during the pause, resume.
// The skip's "playing" must not switch the speaker over or drop the pause,
// the engine is paused on the new song, and the resume starts the new song at
// its first page without sending the engine anywhere.
func TestNextWhilePausedKeepsThePauseAndResumesTheNewSongFromItsStart(t *testing.T) {
	m, d, eng, _ := pauseKeepHarness(t)
	rec := &recHandler{}
	m.logger = slog.New(rec)
	playThrough(t, m, d, 38, 13)
	eng.posMs.Store(52_000)
	m.PauseForUser(context.Background())
	m.SpeakerPaused(time.Now())
	detach(m)
	pausesBefore := eng.pauses.Load()

	// The skip worker: the cut first, then the engine moves on, playing.
	m.NoteSkip()
	eng.song.Store("spotify:track:theonenext")
	eng.posMs.Store(1_000)
	if m.engineStartAllowed("playing") {
		// volume.go would now call maybeActivate, which points the paused
		// speaker at the stream (the harness's activate hook fails the test).
		m.maybeActivate()
		t.Fatal("the engine's playing after a skip during STR's pause was taken for somebody starting playback")
	}
	m.requestDrainRepause()

	next := synthVorbisTrack(0x93, 400, false)
	h := headerPageCount(next)
	feed(d, next[:h+6]) // the new song's start, nobody on the stream
	if got := waitCount(&eng.pauses, pausesBefore+1); got <= pausesBefore {
		t.Fatal("the engine was not paused on the song the skip moved to")
	}
	if !m.PauseStands() {
		t.Fatal("the skip dropped the pause STR had on record")
	}
	if m.skipCutArmed() {
		t.Fatal("the skip's cut is still armed after the new song started")
	}

	resumed := make(chan bool, 1)
	go func() { resumed <- m.ResumeForUser(context.Background()) }()
	deadline := time.Now().Add(3 * time.Second)
	for eng.resumes.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if eng.resumes.Load() == 0 {
		t.Fatal("the resume never started the engine")
	}
	// The engine goes on where it was paused.
	feed(d, next[h+6:h+10])
	if !<-resumed {
		t.Fatal("the resume did not find the pause from STR")
	}
	if s := eng.seekList(); len(s) != 0 {
		t.Fatalf("the resume sent the engine to %d ms of a song it never paused", s[0])
	}

	box := &fakeSink{}
	attach(m, box)
	feed(d, next[h+10:h+12])
	got := box.buf.Bytes()
	want := bytes.Join(next[:h+12], nil)
	if !bytes.Equal(got, want) {
		t.Fatalf("the speaker got %d bytes (first audio at %.2f s), want the new song from its first page: %d bytes",
			len(got), firstAudioSec(t, got), len(want))
	}
	if r := rec.withMsg("Spotify-app skip"); len(r) > 0 {
		t.Errorf("the skip's own boundary was taken for a skip in the Spotify app: %q", r[0].Message)
	}
}

// Skipped twice during the pause: the resume plays the song the second skip
// moved to, from its start.
func TestTwoSkipsWhilePausedResumeTheLastSongFromItsStart(t *testing.T) {
	m, d, eng, _ := pauseKeepHarness(t)
	playThrough(t, m, d, 38, 13)
	m.PauseForUser(context.Background())
	m.SpeakerPaused(time.Now())
	detach(m)

	m.NoteSkip()
	first := synthVorbisTrack(0x94, 100, false)
	feed(d, first[:headerPageCount(first)+4])
	m.NoteSkip()
	eng.song.Store("spotify:track:thesecondnext")
	second := synthVorbisTrack(0x95, 100, false)
	h := headerPageCount(second)
	feed(d, second[:h+4])

	resumed := make(chan bool, 1)
	go func() { resumed <- m.ResumeForUser(context.Background()) }()
	deadline := time.Now().Add(3 * time.Second)
	for eng.resumes.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	feed(d, second[h+4:h+6])
	if !<-resumed {
		t.Fatal("the resume did not find the pause from STR")
	}
	box := &fakeSink{}
	attach(m, box)
	feed(d, second[h+6:h+7])
	if want := bytes.Join(second[:h+7], nil); !bytes.Equal(box.buf.Bytes(), want) {
		t.Fatalf("the speaker got %d bytes, want the second song from its first page: %d bytes", box.buf.Len(), len(want))
	}
}

// A speaker that takes the stream on its own during the paused skip (its own
// play key) gets the new song from its first page too.
func TestASpeakerAttachingAfterAPausedSkipGetsTheSongFromItsStart(t *testing.T) {
	m, d, _, _ := pauseKeepHarness(t)
	playThrough(t, m, d, 38, 13)
	m.PauseForUser(context.Background())
	m.SpeakerPaused(time.Now())
	detach(m)
	m.NoteSkip()
	next := synthVorbisTrack(0x96, 100, false)
	h := headerPageCount(next)
	feed(d, next[:h+4])

	box := &fakeSink{}
	attach(m, box)
	feed(d, next[h+4:h+6])
	if want := bytes.Join(next[:h+6], nil); !bytes.Equal(box.buf.Bytes(), want) {
		t.Fatalf("the speaker got %d bytes, want the new song from its first page: %d bytes", box.buf.Len(), len(want))
	}
}

// A skip with no pause from STR on record is the usual one: the engine's
// playing is somebody's play and the drain keeps nothing back.
func TestASkipWithoutAPauseFromSTRKeepsNothing(t *testing.T) {
	m, d, _ := noSinkFlushDrain(t)
	m.NoteSkip()
	m.mu.Lock()
	until := m.pausedSkipUntil
	m.mu.Unlock()
	if !until.IsZero() {
		t.Fatal("a skip with no pause from STR was taken for one during the pause")
	}
	next := synthVorbisTrack(0x97, 40, false)
	feed(d, next)
	if len(d.keepBuf) != 0 {
		t.Fatalf("the drain kept %d pages back with no pause from STR on record", len(d.keepBuf))
	}
}

// Something else starts a song before the kept start went on: here a preset
// recall, the speaker pointed at the stream before the new playlist's first
// page. The kept pages are the start of a song nobody asked for any more, and
// they went to the speaker ahead of the preset's song (and used up the
// recall's cut on the way).
func TestANewSongAfterAPausedSkipReplacesTheKeptStart(t *testing.T) {
	m, d, _, _ := pauseKeepHarness(t)
	playThrough(t, m, d, 38, 13)
	m.PauseForUser(context.Background())
	m.SpeakerPaused(time.Now())
	detach(m)
	m.NoteSkip()
	kept := synthVorbisTrack(0x98, 100, false)
	feed(d, kept[:headerPageCount(kept)+4])
	if len(d.keepBuf) == 0 {
		t.Fatal("the drain kept nothing of the song skipped to during the pause")
	}

	// The recall: a real new play intent (SetRecalling clears the latch and
	// the pause), its cut armed, the speaker pointed at the stream.
	m.mu.Lock()
	m.clearUserStopLocked()
	m.mu.Unlock()
	m.ArmRecallCut()
	box := &fakeSink{}
	attach(m, box)
	preset := synthVorbisTrack(0x99, 100, false)
	h := headerPageCount(preset)
	feed(d, preset[:h+4])
	if want := bytes.Join(preset[:h+4], nil); !bytes.Equal(box.buf.Bytes(), want) {
		t.Fatalf("the speaker got %d bytes, want only the preset's song from its first page: %d bytes", box.buf.Len(), len(want))
	}
	if len(d.keepBuf) != 0 {
		t.Fatalf("the drain still keeps %d pages of a song that was replaced", len(d.keepBuf))
	}
}
