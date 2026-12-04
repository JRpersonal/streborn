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

func TestHeardPositionSubtractsTheAudioInFlight(t *testing.T) {
	for _, c := range []struct {
		name          string
		pos, lag, dur time.Duration
		want          time.Duration
		ok            bool
	}{
		{"ten seconds in flight", 95 * time.Second, 10 * time.Second, 200 * time.Second, 85 * time.Second, true},
		{"nothing in flight", 30 * time.Second, 0, 200 * time.Second, 30 * time.Second, true},
		{"room still in the song before", 4 * time.Second, 10 * time.Second, 200 * time.Second, 0, false},
		{"room exactly at the start", 10 * time.Second, 10 * time.Second, 200 * time.Second, 0, true},
		{"capped at the length", 205 * time.Second, 2 * time.Second, 200 * time.Second, 200 * time.Second, true},
		{"length unknown", 75 * time.Second, 5 * time.Second, 0, 70 * time.Second, true},
	} {
		got, ok := heardPosition(c.pos, c.lag, c.dur)
		if got != c.want || ok != c.ok {
			t.Errorf("%s: heardPosition(%v, %v, %v) = %v, %v; want %v, %v", c.name, c.pos, c.lag, c.dur, got, ok, c.want, c.ok)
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

// A group member's now_playing names the master's Spotify stream, so its
// agent asks its own engine, which feeds no speaker. Whatever that engine has
// loaded (a song paused earlier) is not what the member plays: no reading.
func TestTrackClockReportsNothingWithoutASpeakerOnTheStream(t *testing.T) {
	m := statusEngine(t, map[string]any{
		"track": map[string]any{"uri": "spotify:track:x", "position": 95000, "duration": 236400},
	})
	m.mu.Lock()
	m.leadCap = 10 * time.Second
	m.sink = nil
	m.mu.Unlock()
	if heard, _, ok := m.TrackClock(context.Background()); ok {
		t.Fatalf("an engine with no speaker on its stream reported %v", heard)
	}
}

// The clock the apps show is the engine's position in the song, less the
// lead STR keeps in flight, with the song's own length (#2253). Before this
// they showed the speaker's RelTime: the time since it attached the stream.
func TestTrackClockIsTheEnginePositionLessTheLead(t *testing.T) {
	m := statusEngine(t, map[string]any{
		"track": map[string]any{"uri": "spotify:track:x", "position": 95000, "duration": 236400},
	})
	m.mu.Lock()
	m.leadCap = 10 * time.Second
	m.mu.Unlock()
	heard, dur, ok := m.TrackClock(context.Background())
	if !ok || heard != 85*time.Second || dur != 236400*time.Millisecond {
		t.Fatalf("TrackClock = %v, %v, %v; want 85 s of a 236.4 s song", heard, dur, ok)
	}
}

func TestTrackClockReportsNothingWithoutASong(t *testing.T) {
	for name, body := range map[string]any{
		"no track":    map[string]any{"stopped": true},
		"no position": map[string]any{"track": map[string]any{"uri": "spotify:track:x", "duration": 1000}},
	} {
		m := statusEngine(t, body)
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
	if _, _, ok := m.TrackClock(context.Background()); ok {
		t.Fatal("3 s into the song with the default lead in flight reported a position")
	}
}
