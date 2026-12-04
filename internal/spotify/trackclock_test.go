package spotify

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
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
	m.mu.Lock()
	m.sink = io.Discard
	m.mu.Unlock()
	return m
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
// speaker, less the lead STR keeps in flight, with the song's own length
// (#2253). Before #2253 they showed the speaker's RelTime: the time since it
// attached the stream.
func TestTrackClockIsTheDeliveredAudioLessTheLead(t *testing.T) {
	m := statusEngine(t, map[string]any{
		"track": map[string]any{"uri": "spotify:track:x", "position": 95500, "duration": 236400},
	})
	deliverTo(m, 95*time.Second, 3, 3)
	m.mu.Lock()
	m.leadCap = 10 * time.Second
	m.mu.Unlock()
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
	m.mu.Lock()
	// No attachment lag on record in this test; the lead cap stands in for
	// the 14.08 s the box measured.
	m.leadCap = ms(14080)
	m.mu.Unlock()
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
	// default lead.
	deliverTo(m, 4*time.Second, 2, 2)
	if _, _, ok := m.TrackClock(context.Background()); ok {
		t.Fatal("4 s of the song delivered with the default lead in flight reported a position")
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
