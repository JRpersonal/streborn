package spotify

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"
)

// lockedPipeEngine is go-librespot's passthrough output: it writes a page while
// holding the lock its pause needs, so a pause lands only while somebody reads.
type lockedPipeEngine struct {
	mu     sync.Mutex
	paused bool
	pipe   chan []byte
}

func (e *lockedPipeEngine) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	e.mu.Lock()
	defer e.mu.Unlock()
	switch r.URL.Path {
	case "/player/pause":
		e.paused = true
	case "/status":
		_, _ = w.Write([]byte(`{"track":{"uri":"spotify:track:a","position":2000}}`))
	}
}

func (e *lockedPipeEngine) write(ctx context.Context, pages [][]byte) {
	for _, p := range pages {
		e.mu.Lock()
		if !e.paused {
			select {
			case e.pipe <- p:
			case <-ctx.Done():
			}
		}
		done := e.paused || ctx.Err() != nil
		e.mu.Unlock()
		if done {
			return
		}
	}
}

// A song at 320 kbps fills the kept copy at once, and the drain stops reading
// until its window ends. A radio key or STR's pause in that time ends the copy,
// or the engine's pause waited for the rest of the window. Without the drain's
// own pacing, which costs up to a page's length per request, kept copy or not.
func TestAKeyOrPauseInTheWindowDoesNotWaitForTheKeptStart(t *testing.T) {
	song := synthVorbisTrack(0xA, 1200, false)
	for name, press := range map[string]func(*Manager){
		"radio key": func(m *Manager) { m.SwitchedAway(context.Background()) },
		"pause":     func(m *Manager) { m.PauseForUser(context.Background()) },
	} {
		for _, after := range []time.Duration{500 * time.Millisecond, 1500 * time.Millisecond} {
			t.Run(name+" after "+after.String(), func(t *testing.T) {
				t.Parallel()
				m, d, _ := newWaitingSpeaker(t, 0)
				e := &lockedPipeEngine{pipe: make(chan []byte)}
				srv := newTestManagerAt(t, newLocalServer(t, e))
				m.mu.Lock()
				m.apiAddr, m.client = srv.apiAddr, srv.client
				m.recallUntil = time.Now().Add(time.Hour)
				m.mu.Unlock()
				ctx, cancel := context.WithCancel(context.Background())
				var wg sync.WaitGroup
				wg.Add(2)
				t.Cleanup(func() { cancel(); wg.Wait() })
				go func() { defer wg.Done(); e.write(ctx, song) }()
				go func() {
					defer wg.Done()
					for {
						select {
						case p := <-e.pipe:
							feed(d, [][]byte{append([]byte(nil), p...)})
						case <-ctx.Done():
							return
						}
					}
				}()
				time.Sleep(after)
				if e.mu.TryLock() {
					e.mu.Unlock()
					t.Fatal("the drain still reads, the test proves nothing")
				}
				start := time.Now()
				press(m)
				if took := time.Since(start); took > 200*time.Millisecond {
					t.Fatalf("waited %v for the engine's pause", took)
				}
				e.mu.Lock()
				defer e.mu.Unlock()
				if !e.paused {
					t.Fatal("the engine was not paused")
				}
			})
		}
	}
}
