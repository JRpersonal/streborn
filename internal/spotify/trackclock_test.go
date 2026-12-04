package spotify

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func ms(n int64) time.Duration { return time.Duration(n) * time.Millisecond }

func TestHeardPositionIsTheDeliveredAudioLessTheAudioInFlight(t *testing.T) {
	for _, c := range []struct {
		name                     string
		pos, delivered, lag, dur time.Duration
		want                     time.Duration
		ok                       bool
	}{
		// Portable, 2026-12-04, before the first pause of a cold preset start:
		// the engine trailed the delivered audio by 11 s, and the engine
		// position less the lag read 30.5 s while the room was at 41.5.
		{"cold start, engine behind the delivered audio", ms(44644), ms(55610), ms(14080), ms(220493), ms(41530), true},
		// Same box, later song, steady state: the engine is a little ahead of
		// the delivered audio (what the paced drain has not read yet).
		{"steady state, engine ahead of the delivered audio", ms(92990), ms(91400), ms(10760), ms(235000), ms(80640), true},
		{"nothing in flight", 30 * time.Second, 30 * time.Second, 0, 200 * time.Second, 30 * time.Second, true},
		{"room still in the song before", 4 * time.Second, 4 * time.Second, 10 * time.Second, 200 * time.Second, 0, false},
		{"room exactly at the start", 10 * time.Second, 10 * time.Second, 10 * time.Second, 200 * time.Second, 0, true},
		{"capped at the length", 205 * time.Second, 205 * time.Second, 2 * time.Second, 200 * time.Second, 200 * time.Second, true},
		{"length unknown", 75 * time.Second, 75 * time.Second, 5 * time.Second, 0, 70 * time.Second, true},
		// /status names the next song while the pipe still carries the end of
		// the one before: the room hears the old song.
		{"engine already in the next song", 2 * time.Second, 215 * time.Second, 10 * time.Second, 180 * time.Second, 0, false},
		// A jump back in the Spotify app whose audio has not reached the drain
		// yet: the room still hears the place before the jump.
		{"jump back still in the pipe", 20 * time.Second, 100 * time.Second, 10 * time.Second, 200 * time.Second, 0, false},
		// Once its audio is handed on, the reading drops with it, and the
		// apps follow a reading far below their clock.
		{"jump back delivered", 22 * time.Second, 21 * time.Second, 10 * time.Second, 200 * time.Second, 11 * time.Second, true},
		// A jump forward not delivered yet: the room hears what it was given.
		{"jump forward still in the pipe", 120 * time.Second, 40 * time.Second, 10 * time.Second, 200 * time.Second, 30 * time.Second, true},
	} {
		got, ok := heardPosition(c.pos, c.delivered, c.lag, c.dur)
		if got != c.want || ok != c.ok {
			t.Errorf("%s: heardPosition(%v, %v, %v, %v) = %v, %v; want %v, %v",
				c.name, c.pos, c.delivered, c.lag, c.dur, got, ok, c.want, c.ok)
		}
	}
}

// statusEngine answers /status with the given body, with a speaker attached
// to its stream.
func statusEngine(t *testing.T, body any) *Manager {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/status" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(body)
	}))
	t.Cleanup(ts.Close)
	m := newTestManagerAt(t, ts.URL)
	m.client = ts.Client()
	// A speaker that has been on the stream for a minute and plays: the
	// attachment's first page went out 60 s ago and the speaker took it at
	// once. Tests that need another attachment call attachClock.
	attachClock(m, 60*time.Second, 0, 60*time.Second)
	return m
}

// attachClock sets up the attachment the speaker is on: the drain handed it
// its first page `ago` before now and `sinceBase` of audio since, and the
// speaker took the first write carrying audio `firstAudio` after that page
// (negative: not yet). The newest reading is the attach zero check, so no
// lag has been measured for it yet.
func attachClock(m *Manager, ago, firstAudio, sinceBase time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sink = io.Discard
	m.lagRebase = false
	m.lagBaseAt = time.Now().Add(-ago)
	m.lagBaseGran = 500 * vorbisRate
	m.deliveredGran = m.lagBaseGran + durationGran(sinceBase)
	m.lagBaseSeq = 3
	m.lastLag = boxLagMeasurement{At: m.lagBaseAt, Reason: boxLagReasonAttach}
	m.lagSeq, m.lastLagSeq = 4, 4
	m.sinkFirstAudioAt = time.Time{}
	if firstAudio >= 0 {
		m.sinkFirstAudioAt = m.lagBaseAt.Add(firstAudio)
	}
}

// measureLag stores a settled box reading for the current attachment: the
// audio delivered since its first page against the speaker's own clock.
func measureLag(m *Manager, deliveredSec, boxRelSec float64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.lagSeq++
	m.lastLag = boxLagMeasurement{At: time.Now(), Reason: boxLagReasonSettled,
		DeliveredSec: deliveredSec, BoxRelSec: boxRelSec, DiffSec: round2(deliveredSec - boxRelSec)}
	m.lastLagSeq = m.lagSeq
}

// speakerClock wires the speaker's RelTime as the reader answers it, and
// counts the reads.
func speakerClock(m *Manager, rel time.Duration, readable bool) *atomic.Int32 {
	var reads atomic.Int32
	m.mu.Lock()
	m.boxPositionFn = func(context.Context) (time.Duration, bool) {
		reads.Add(1)
		return rel, readable
	}
	m.mu.Unlock()
	return &reads
}

// near fails unless got is want within tol.
func near(t *testing.T, what string, got, want, tol time.Duration) {
	t.Helper()
	if d := got - want; d < -tol || d > tol {
		t.Fatalf("%s = %v, want %v within %v", what, got, want, tol)
	}
}

// deliverTo sets the newest audio the drain has handed to the speaker: song
// position d in the drain's track seq, with the drain's own counter at cur.
func deliverTo(m *Manager, d time.Duration, seq, cur uint64) {
	m.mu.Lock()
	m.deliveredTrackGran = durationGran(d)
	m.deliveredTrackSeq = seq
	m.trackSeq = cur
	m.mu.Unlock()
}

// A group member's now_playing names the master's Spotify stream, so its
// agent asks its own engine, which feeds no speaker. Whatever that engine has
// loaded (a song paused earlier) is not what the member plays: no reading.
func TestTrackClockReportsNothingWithoutASpeakerOnTheStream(t *testing.T) {
	m := statusEngine(t, map[string]any{
		"track": map[string]any{"uri": "spotify:track:x", "position": 95000, "duration": 236400},
	})
	deliverTo(m, 95*time.Second, 1, 1)
	m.mu.Lock()
	m.leadCap = 10 * time.Second
	m.sink = nil
	m.mu.Unlock()
	if heard, _, ok := m.TrackClock(context.Background()); ok {
		t.Fatalf("an engine with no speaker on its stream reported %v", heard)
	}
}

// The clock the apps show is the song position of the audio handed to the
// speaker, less the audio the speaker holds (its measured lag), with the
// song's own length (#2253). Before #2253 they showed the speaker's RelTime:
// the time since it attached the stream.
func TestTrackClockIsTheDeliveredAudioLessTheMeasuredLag(t *testing.T) {
	m := statusEngine(t, map[string]any{
		"track": map[string]any{"uri": "spotify:track:x", "position": 95500, "duration": 236400},
	})
	deliverTo(m, 95*time.Second, 3, 3)
	measureLag(m, 60, 50)
	heard, dur, ok := m.TrackClock(context.Background())
	if !ok || heard.Round(10*time.Millisecond) != 85*time.Second || dur != 236400*time.Millisecond {
		t.Fatalf("TrackClock = %v, %v, %v; want 85 s of a 236.4 s song", heard, dur, ok)
	}
}

// The field case end to end: a cold preset start, before the first pause.
// The engine's /status trails the delivered audio by 11 s, and the speaker's
// measured lag is 14.08 s. The room is at 41.5 s, not at 30.
func TestTrackClockAfterAColdStartFollowsTheDeliveredAudio(t *testing.T) {
	m := statusEngine(t, map[string]any{
		"track": map[string]any{"uri": "spotify:track:x", "position": 44644, "duration": 220493},
	})
	deliverTo(m, ms(55610), 1, 1)
	measureLag(m, 40, 25.92) // 14.08 s in flight, as the box measured
	heard, _, ok := m.TrackClock(context.Background())
	if !ok {
		t.Fatal("no reading 55.6 s into the delivered song")
	}
	if d := heard - ms(41530); d < -time.Second || d > time.Second {
		t.Fatalf("TrackClock = %v; want 41.5 s within a second (the engine position less the lag reads 30.6)", heard)
	}
}

func TestTrackClockReportsNothingWithoutASong(t *testing.T) {
	for name, body := range map[string]any{
		"no track":    map[string]any{"stopped": true},
		"no position": map[string]any{"track": map[string]any{"uri": "spotify:track:x", "duration": 1000}},
	} {
		m := statusEngine(t, body)
		deliverTo(m, 30*time.Second, 1, 1)
		if _, _, ok := m.TrackClock(context.Background()); ok {
			t.Errorf("%s: TrackClock reported a position", name)
		}
	}
	// An engine that does not answer at all.
	m := newTestManagerAt(t, "http://127.0.0.1:1")
	m.mu.Lock()
	m.sink = io.Discard
	m.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, _, ok := m.TrackClock(ctx); ok {
		t.Error("an unreachable engine reported a position")
	}
}

// Right after a track boundary the engine is in the next song while the room
// still hears the one before: no reading, so the apps keep counting the old
// song instead of starting the new one early.
func TestTrackClockWaitsForTheRoomToReachTheSong(t *testing.T) {
	m := statusEngine(t, map[string]any{
		"track": map[string]any{"uri": "spotify:track:x", "position": 3000, "duration": 200000},
	})
	// The new song's first seconds have reached the speaker, less than the
	// 10 s it holds.
	measureLag(m, 60, 50)
	deliverTo(m, 4*time.Second, 2, 2)
	if _, _, ok := m.TrackClock(context.Background()); ok {
		t.Fatal("4 s of the song delivered with 10 s in flight reported a position")
	}
	// The drain has read the new song's first page but handed none of its
	// audio on: the newest delivered audio is the old song's end.
	deliverTo(m, 198*time.Second, 1, 2)
	if heard, _, ok := m.TrackClock(context.Background()); ok {
		t.Fatalf("the old song's tail was reported as %v into the new song", heard)
	}
	// /status names the new song before its first page reached the drain.
	deliverTo(m, 198*time.Second, 1, 1)
	if heard, _, ok := m.TrackClock(context.Background()); ok {
		t.Fatalf("the old song's tail was reported as %v into the new song", heard)
	}
	// A song skipped early: 18 s of it delivered, close enough to the new
	// song's 3 s that the distance rule lets it pass. Only the drain's track
	// counter tells that the newest delivered audio is the old song's.
	deliverTo(m, 18*time.Second, 1, 2)
	if heard, _, ok := m.TrackClock(context.Background()); ok {
		t.Fatalf("the early-skipped song's audio was reported as %v into the new song", heard)
	}
}

// The field run the rework is for (Portable, 2026-12-04, live after #2264's
// first version): a cold preset recall from standby. The drain handed the
// attachment its first page at 06:16:51.7, the speaker took the first write
// carrying audio 5.48 s later, and the settled reading 15 s in measured
// 25.06 s delivered against the speaker's 10 s: 15.06 s in flight.
const (
	fieldFirstAudio   = 5480 * time.Millisecond
	fieldSettledAfter = 15 * time.Second
	fieldSettledSec   = 25.06
	fieldSettledBox   = 10
)

// Nothing is shown before the speaker plays what this attachment handed it.
// The first version counted from the attachment's first page and showed 9 s
// at the speaker's 3 after the cold recall, and 7 s at its 0 after a skip.
func TestTrackClockShowsNothingBeforeTheSpeakerPlays(t *testing.T) {
	m := statusEngine(t, map[string]any{
		"track": map[string]any{"uri": "spotify:track:x", "position": 16000, "duration": 249066},
	})
	reads := speakerClock(m, 0, true)

	// Attached, no audio handed on yet: nothing, and no reason to ask.
	attachClock(m, 0, -1, 0)
	m.mu.Lock()
	m.lagRebase = true
	m.mu.Unlock()
	deliverTo(m, 0, 1, 1)
	if heard, _, ok := m.TrackClock(context.Background()); ok {
		t.Fatalf("a speaker with no audio of this attachment yet: %v", heard)
	}
	if n := reads.Load(); n != 0 {
		t.Fatalf("the speaker's clock was read %d times before it had any audio", n)
	}

	// The prefill is out (13 s in 3 s), the speaker's clock still says 0: it
	// is buffering or starting up after the wake. The wall clock read 3 s.
	attachClock(m, 3*time.Second, -1, 13*time.Second)
	deliverTo(m, 13*time.Second, 1, 1)
	if heard, _, ok := m.TrackClock(context.Background()); ok {
		t.Fatalf("the speaker's clock at 0 reported %v", heard)
	}

	// After a skip that re-attached the speaker: the song was 1 s in at the
	// attachment's first page, 16 s are out after 6 s, the speaker still at
	// 0. The wall clock read 7 s, the field run's "7 at the speaker's 0".
	attachClock(m, 6*time.Second, 2*time.Second, 16*time.Second)
	deliverTo(m, 17*time.Second, 1, 1)
	if heard, _, ok := m.TrackClock(context.Background()); ok {
		t.Fatalf("the speaker's clock at 0 after a skip reported %v", heard)
	}
	// It starts: the song position is where it joined plus its clock.
	speakerClock(m, 2*time.Second, true)
	heard, _, ok := m.TrackClock(context.Background())
	if !ok {
		t.Fatal("no reading with the speaker 2 s in")
	}
	near(t, "after the skip, speaker at 2 s", heard, 3*time.Second, 50*time.Millisecond)

	// No speaker clock at all, and the speaker has not taken its first audio
	// write yet: nothing either.
	m.mu.Lock()
	m.boxPositionFn = nil
	m.mu.Unlock()
	attachClock(m, 3*time.Second, -1, 13*time.Second)
	deliverTo(m, 13*time.Second, 1, 1)
	if heard, _, ok := m.TrackClock(context.Background()); ok {
		t.Fatalf("no first audio write yet, no speaker clock: %v", heard)
	}
}

// Until the settled reading, the speaker's clock read on the spot gives the
// lag, the same way the settled reading measures it, so the reading does not
// step when that arrives. Field numbers of the cold recall: the apps showed 9
// and 14 while the speaker's own counter said 3 and 8, then stepped back to
// 10 at the settled reading.
func TestTrackClockReadsTheSpeakerClockUntilTheSettledReading(t *testing.T) {
	m := statusEngine(t, map[string]any{
		"track": map[string]any{"uri": "spotify:track:x", "position": 19000, "duration": 249066},
	})
	// The song starts with the attachment: delivered since its first page
	// and song position are the same, 10 s of lead plus the time since.
	for _, c := range []struct {
		after time.Duration
		box   time.Duration
	}{
		{9 * time.Second, 3 * time.Second},
		{14 * time.Second, 8 * time.Second},
	} {
		attachClock(m, c.after, fieldFirstAudio, 10*time.Second+c.after)
		deliverTo(m, 10*time.Second+c.after, 1, 1)
		speakerClock(m, c.box, true)
		heard, _, ok := m.TrackClock(context.Background())
		if !ok {
			t.Fatalf("%v in: no reading with the speaker at %v", c.after, c.box)
		}
		near(t, "heard with the speaker at "+c.box.String(), heard, c.box, 50*time.Millisecond)
	}

	// The settled reading's own instant: on the spot and settled agree.
	attachClock(m, fieldSettledAfter, fieldFirstAudio, ms(25060))
	deliverTo(m, ms(25060), 1, 1)
	reads := speakerClock(m, fieldSettledBox*time.Second, true)
	before, _, ok := m.TrackClock(context.Background())
	if !ok {
		t.Fatal("no reading just before the settled one")
	}
	measureLag(m, fieldSettledSec, fieldSettledBox)
	after, _, ok := m.TrackClock(context.Background())
	if !ok {
		t.Fatal("no reading with the settled lag")
	}
	near(t, "step when the settled reading arrives", after-before, 0, 50*time.Millisecond)
	near(t, "heard with the settled lag", after, 10*time.Second, 50*time.Millisecond)
	// Once a lag is measured the speaker is not asked again.
	if n := reads.Load(); n != 1 {
		t.Fatalf("speaker clock read %d times, want once (before the settled reading)", n)
	}

	// A clock that is still the previous stream's count (more than this
	// attachment ever delivered) is no clock: the wall clock answers.
	attachClock(m, 9*time.Second, fieldFirstAudio, 19*time.Second)
	deliverTo(m, 19*time.Second, 1, 1)
	speakerClock(m, 84*time.Second, true)
	heard, _, ok := m.TrackClock(context.Background())
	if !ok {
		t.Fatal("no reading with a stale speaker clock")
	}
	near(t, "heard by the wall clock", heard, 9*time.Second-fieldFirstAudio, 200*time.Millisecond)

	// Back-to-back skips: the attachment is 1 s old and its prefill (12 s)
	// is out, while the speaker still answers the 4 s the stream before it
	// ran. That is less than was delivered, so only the time this attachment
	// has run tells it from a count: the speaker cannot have played 4 s of a
	// stream it was handed 1 s ago. Taken as a count, it read 4 s at the
	// room's 1, a step back the apps ignore.
	attachClock(m, time.Second, 300*time.Millisecond, 12*time.Second)
	deliverTo(m, 12*time.Second, 1, 1)
	speakerClock(m, 4*time.Second, true)
	heard, _, ok = m.TrackClock(context.Background())
	if !ok {
		t.Fatal("no reading with the previous stream's count after a re-attach")
	}
	near(t, "heard by the wall clock after a re-attach", heard, 700*time.Millisecond, 200*time.Millisecond)
}

// Where the speaker gives no usable clock, the wall clock runs from its first
// audio write, not from the attachment's first page. Field numbers: 15 s in,
// the wall clock from the first page put 10.06 s in flight and read 15 s
// where the speaker was at 10; from the first audio write it is 15.54 s and
// 9.52 s, and the settled reading then moves the clock half a second forward
// instead of 5 s back (which the apps would have ignored and kept).
func TestTrackClockWallClockCountsFromTheSpeakersFirstAudio(t *testing.T) {
	m := statusEngine(t, map[string]any{
		"track": map[string]any{"uri": "spotify:track:x", "position": 25000, "duration": 249066},
	})
	speakerClock(m, 0, false) // not readable
	attachClock(m, fieldSettledAfter, fieldFirstAudio, ms(25060))
	deliverTo(m, ms(25060), 1, 1)
	before, _, ok := m.TrackClock(context.Background())
	if !ok {
		t.Fatal("no reading by the wall clock")
	}
	near(t, "heard by the wall clock", before, fieldSettledAfter-fieldFirstAudio, 200*time.Millisecond)
	measureLag(m, fieldSettledSec, fieldSettledBox)
	after, _, ok := m.TrackClock(context.Background())
	if !ok {
		t.Fatal("no reading with the settled lag")
	}
	if step := after - before; step < 0 || step >= 2*time.Second {
		t.Fatalf("settled reading moved the clock by %v, want forward and under 2 s", step)
	}

	// A speaker clock that stays at 0 long into the attachment is no clock
	// either: past the start-up window the wall clock answers.
	speakerClock(m, 0, true)
	attachClock(m, 40*time.Second, fieldFirstAudio, 50*time.Second)
	deliverTo(m, 50*time.Second, 1, 1)
	heard, _, ok := m.TrackClock(context.Background())
	if !ok {
		t.Fatal("a speaker clock stuck at 0 for 40 s left no reading")
	}
	near(t, "heard by the wall clock", heard, 40*time.Second-fieldFirstAudio, 200*time.Millisecond)
}

// The shared wall-clock lag (Back, STR's pause, the playing time) counts the
// speaker's start-up delay once its first audio write is known, and keeps
// the old base before it.
func TestAttachLagWallClockRunsFromTheSpeakersFirstAudio(t *testing.T) {
	m := newTestManagerAt(t, "http://127.0.0.1:1")
	attachClock(m, fieldSettledAfter, fieldFirstAudio, ms(25060))
	lag, src, ok := m.currentAttachLag(time.Now())
	if !ok || src != "wall-clock" {
		t.Fatalf("lag %v from %q ok=%v, want the wall clock", lag, src, ok)
	}
	near(t, "lag from the first audio write", lag, ms(15540), 200*time.Millisecond)

	attachClock(m, fieldSettledAfter, -1, ms(25060))
	lag, _, _ = m.currentAttachLag(time.Now())
	near(t, "lag before the first audio write", lag, ms(10060), 200*time.Millisecond)
}
