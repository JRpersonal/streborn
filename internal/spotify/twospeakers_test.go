package spotify

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"sync"
	"testing"
	"time"
)

// sharedAccount is one Spotify account with two STR speakers on it: a play on
// one takes the session from the other, whose engine drops its load and signs
// in again, the way go-librespot does.
type sharedAccount struct {
	mu     sync.Mutex
	active *sharedSpeaker
	all    []*sharedSpeaker
}

type sharedSpeaker struct {
	acc     *sharedAccount
	m       *Manager
	log     *syncBuf
	name    string
	load    time.Duration
	plays   int
	gen     int // the running load; a newer play or a transfer ends it
	track   bool
	loading bool
	paused  bool
	away    bool
}

func (a *sharedAccount) add(t *testing.T, name string, load time.Duration) *sharedSpeaker {
	t.Helper()
	s := &sharedSpeaker{acc: a, name: name, load: load, log: &syncBuf{}}
	s.m = newTestManagerAt(t, newLocalServer(t, s))
	s.m.logger = slog.New(slog.NewTextHandler(s.log, nil))
	s.m.noteEngineAccount("u")
	noTransferHook(t, s.m)
	s.m.noteEngineReady()
	a.all = append(a.all, s)
	return s
}

func (s *sharedSpeaker) line(l string) { s.m.noteLibrespotLine(`level=info msg="` + l + `"`) }

// lose is the other speaker taking the session. Caller holds acc.mu.
func (s *sharedSpeaker) lose(to string) {
	s.gen++
	s.track, s.loading, s.away = false, false, true
	go func() {
		s.line("playback was transferred to " + to)
		time.Sleep(time.Second)
		s.acc.mu.Lock()
		s.away = false
		s.acc.mu.Unlock()
		s.m.noteEngineReady()
	}()
}

func (s *sharedSpeaker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a := s.acc
	a.mu.Lock()
	defer a.mu.Unlock()
	if s.away {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	switch r.URL.Path {
	case "/":
		_, _ = w.Write([]byte(`{"playback_ready":true,"features":["` + engineFeaturePlayShuffleContext + `"]}`))
	case "/status":
		st := map[string]any{"username": "u", "paused": s.paused, "buffering": s.loading, "track": nil}
		if s.track {
			st["track"] = map[string]string{"uri": lostLoadResume, "name": "Song"}
		}
		_ = json.NewEncoder(w).Encode(st)
	case "/connect/devices":
		c := map[string]any{"active_device_id": ""}
		devs := []map[string]any{}
		for _, d := range a.all {
			if !d.away {
				devs = append(devs, map[string]any{"id": d.name, "type": "speaker", "is_self": d == s})
			}
		}
		c["devices"] = devs
		if a.active != nil {
			c["active_device_id"] = a.active.name
			c["now_playing"] = map[string]any{"track_uri": lostLoadResume, "playing": a.active.track && !a.active.paused}
		}
		_ = json.NewEncoder(w).Encode(c)
	case "/player/play":
		s.plays++
		s.gen++
		gen := s.gen
		s.track, s.loading, s.paused = false, true, true
		if old := a.active; old != nil && old != s {
			old.lose(s.name)
		}
		a.active = s
		time.AfterFunc(s.load, func() {
			a.mu.Lock()
			ok := s.gen == gen
			if ok {
				s.track, s.loading = true, false
			}
			a.mu.Unlock()
			if ok {
				s.line(`loaded track \"Song\" (paused: true, position: 0ms, duration: 200000ms, prefetched: false)`)
			}
		})
	case "/player/pause":
		s.paused = true
	case "/player/resume":
		s.paused = false
	}
}

// Two keys on two speakers with the same account, a second or two apart: the
// newer press plays. While the second speaker loads, the account's active
// device does not play, which is no session gone astray.
func TestTheNewerOfTwoKeyPressesKeepsTheSession(t *testing.T) {
	for _, tc := range []struct {
		name         string
		later        time.Duration
		loadA, loadB time.Duration
		opts         PlayOptions
	}{
		{"1 s later", time.Second, 2 * time.Second, 4 * time.Second, PlayOptions{}},
		{"2 s later, both load 4 s", 2 * time.Second, 4 * time.Second, 4 * time.Second, PlayOptions{}},
		{"2 s later, both load 7 s", 2 * time.Second, 7 * time.Second, 7 * time.Second, PlayOptions{}},
		{"shuffle keys", time.Second, 2 * time.Second, 4 * time.Second, PlayOptions{Shuffle: true}},
		{"keys with a resume point", time.Second, 2 * time.Second, 4 * time.Second, PlayOptions{startTrack: lostLoadResume}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			acc := &sharedAccount{}
			a, b := acc.add(t, "a", tc.loadA), acc.add(t, "b", tc.loadB)
			var wg sync.WaitGroup
			wg.Add(2)
			go func() {
				defer wg.Done()
				_ = a.m.Play(context.Background(), publicList, tc.opts)
			}()
			time.Sleep(tc.later)
			go func() {
				defer wg.Done()
				_ = b.m.Play(context.Background(), publicList, tc.opts)
			}()
			wg.Wait()
			// A take-back at any point of the wait shows as a second play.
			time.Sleep(500 * time.Millisecond)
			acc.mu.Lock()
			defer acc.mu.Unlock()
			if a.plays != 1 || b.plays != 1 || acc.active != b || !b.track || b.paused {
				t.Fatalf("plays a=%d b=%d, b active %v track %v paused %v, want the newer press to play\na:\n%s\nb:\n%s",
					a.plays, b.plays, acc.active == b, b.track, b.paused, a.log, b.log)
			}
		})
	}
}
