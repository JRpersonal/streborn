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
	// From its first page: the start that passed with nobody on the stream is
	// kept for this speaker (skipstart.go).
	want := bytes.Join(next[:h+10], nil)
	if !bytes.Equal(box.buf.Bytes(), want) {
		t.Fatalf("the speaker got %d bytes of the new song after it attached, want all %d", box.buf.Len(), len(want))
	}
}

// A cut whose boundary does not come must not throw a song away in seconds
// while nobody listens: with no speaker on the stream, past cutRaceMaxSec the
// pages it drops wait for the music's pace.
func TestASkipCutWithNoSpeakerDropsNoMoreThanItsBoundUnpaced(t *testing.T) {
	m, d, slept := noSinkFlushDrain(t)
	song := synthVorbisTrack(0xa1, 3000, false) // about 39 s of audio
	h := headerPageCount(song)
	feed(d, song[:h+10])

	m.NoteSkip()
	before := *slept
	rest := song[h+10:]
	feed(d, rest)
	waited := *slept - before
	dropped := audioSpan(rest)
	// The race covers cutRaceMaxSec, the rest goes at the music's pace (less
	// the clock's one second lead).
	want := dropped - cutRaceMaxSec*time.Second - 2*time.Second
	if waited < want {
		t.Fatalf("with no speaker the cut threw away %.0f s of audio and waited only %.1f s for it, want at least %.1f s",
			dropped.Seconds(), waited.Seconds(), want.Seconds())
	}
	if waited > dropped {
		t.Fatalf("the cut waited %.1f s for %.0f s of audio", waited.Seconds(), dropped.Seconds())
	}
}

// splitAtAudio splits pages at the first audio page that lies span or more
// past the first audio page among them.
func splitAtAudio(pages [][]byte, span time.Duration) (head, tail [][]byte) {
	var base int64
	for i, p := range pages {
		g := oggGranule(p)
		if g <= 0 {
			continue
		}
		if base == 0 {
			base = g
		}
		if time.Duration(float64(g-base)/vorbisRate*float64(time.Second)) >= span {
			return pages[:i], pages[i:]
		}
	}
	return pages, nil
}

// The field run c1 (Portable, 2026-12-04 06:25:07): Next with a speaker on the
// stream, the pipe and the box's lead already holding more than 20 s of the
// old song, the engine playing on while it loaded the next song for 15 s. The
// bound in audio seconds was spent 6 s after the press, the rest of the old
// song went at the music's pace, the boundary reached the box 28 s after the
// press while it starved, and with the skip's window run out it was taken for
// a skip in the Spotify app. With a speaker on the stream the cut never paces:
// the new song's start goes out at once when the engine writes it.
func TestASkipWithASpeakerReachesTheNewSongAtTheLoadWhateverIsBuffered(t *testing.T) {
	chain := newTestChain(t, 1<<40, nil)
	holdSeams(chain)
	m, d, box := newDrainHarness(t, chain, 1)
	rec := &recHandler{}
	m.logger = slog.New(rec)
	slept := fakeDrainClock(d)
	old := synthVorbisTrack(0xa2, 6000, false) // about 78 s of audio
	h := headerPageCount(old)
	feed(d, old[:h+10])
	sent := box.buf.Len()

	m.NoteSkip()
	press := *slept
	// At the press the engine had 30 s of the old song written ahead.
	buffered, rest := splitAtAudio(old[h+10:], 30*time.Second)
	feed(d, buffered)
	// While it loads the next song it plays on through the old one, writing
	// each page when it is due, for 15 s.
	const load = 15 * time.Second
	playedOn, _ := splitAtAudio(rest, load)
	for i, p := range playedOn {
		if due := press + audioSpan(playedOn[:i+1]); *slept < due {
			*slept = due
		}
		feed(d, [][]byte{p})
	}
	if box.buf.Len() != sent {
		t.Fatal("the cut handed the speaker audio of the song skipped away from")
	}

	// The engine has loaded the next song and writes its start.
	if *slept < press+load {
		*slept = press + load
	}
	next := synthVorbisTrack(0xa3, 200, false)
	nh := headerPageCount(next)
	feed(d, next[:nh+4])
	if reached := *slept - press; reached > load+time.Second {
		t.Fatalf("the new song's start went out %.1f s after the press, want within a second of the load at %.0f s",
			reached.Seconds(), load.Seconds())
	}
	if want := bytes.Join(next[:nh+4], nil); !bytes.Equal(box.buf.Bytes()[sent:], want) {
		t.Fatalf("the speaker got %d bytes after the press, want the new song from its first page: %d bytes",
			box.buf.Len()-sent, len(want))
	}
	if m.skipCutArmed() {
		t.Fatal("the skip's cut is still armed after the new song started")
	}
	if r := rec.withMsg("Spotify-app skip"); len(r) > 0 {
		t.Errorf("the skip's own boundary was taken for a skip in the Spotify app: %q", r[0].Message)
	}
	if r := rec.withMsg("threw away its most"); len(r) > 0 {
		t.Errorf("the cut was bounded with a speaker on the stream: %q", r[0].Message)
	}
}

// A speaker that takes the stream while the cut drops at the music's pace (its
// budget without a speaker spent) is not kept waiting: the drop races on and
// the new song's start reaches it as soon as the engine writes it.
func TestASpeakerAttachingDuringAPacedCutDropRacesToTheBoundary(t *testing.T) {
	m, d, slept := noSinkFlushDrain(t)
	old := synthVorbisTrack(0xa4, 5000, false) // about 65 s of audio
	h := headerPageCount(old)
	feed(d, old[:h+10])

	m.NoteSkip()
	paced, rest := splitAtAudio(old[h+10:], (cutRaceMaxSec+10)*time.Second)
	before := *slept
	feed(d, paced)
	if *slept-before < 5*time.Second {
		t.Fatalf("with no speaker the cut dropped %.0f s of audio in %.1f s, want the part past its bound paced",
			audioSpan(paced).Seconds(), (*slept - before).Seconds())
	}

	box := &fakeSink{}
	attach(m, box)
	before = *slept
	feed(d, rest)
	if waited := *slept - before; waited > noSinkPaceStep {
		t.Fatalf("the cut kept the attached speaker waiting %.1f s on audio of the song skipped away from", waited.Seconds())
	}
	if box.buf.Len() != 0 {
		t.Fatal("the cut handed the speaker audio of the song skipped away from")
	}
	next := synthVorbisTrack(0xa5, 100, false)
	nh := headerPageCount(next)
	feed(d, next[:nh+3])
	if want := bytes.Join(next[:nh+3], nil); !bytes.Equal(box.buf.Bytes(), want) {
		t.Fatalf("the speaker got %d bytes, want the new song from its first page: %d bytes", box.buf.Len(), len(want))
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
	// The resume's line names the new song, not a place in the one paused
	// (the field log said "resumed where the room stopped hearing the song
	// targetSec=46.89" for a song that started from 0).
	if r := rec.withMsg("resumed where the room stopped"); len(r) > 0 {
		t.Errorf("the resume of a skip during the pause was logged as one of the paused song: %q", r[0].Message)
	}
	if r := rec.withMsg("the resume starts the song the engine moved to"); len(r) != 1 {
		t.Errorf("the resume of a skip during the pause logged %d lines naming the new song, want 1", len(r))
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
