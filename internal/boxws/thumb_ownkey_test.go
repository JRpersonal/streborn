package boxws

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"
)

// Field bundle (ST20, v1.17.3): playing a library album while the speaker
// played a native station made STR press the speaker's STOP key before the
// UPnP push (NoteOwnKeyPress). The firmware answered with a lone
// userActivityUpdate, the thumb heuristic read it as a thumbs key, fired the
// thumb webhook and asked for a "thumb" key re-sync. That asker expects dead
// keys, so the forced pass ran at its five-minute ceiling into the album and
// switched the speaker to its own radio source for about 18 seconds.

// syncBuffer is a bytes.Buffer safe for the settle timer's goroutine.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

var ownKeyEchoFrames = []string{
	`<userActivityUpdate deviceID="AA" />`,
	`<updates deviceID="AA"><userActivityUpdate /></updates>`,
}

func TestOwnKeyEchoIsNoThumb(t *testing.T) {
	stamps := map[string]func(*Client){
		"NoteOwnKeyPress": (*Client).NoteOwnKeyPress,
		"NoteOwnKeyEcho":  (*Client).NoteOwnKeyEcho,
	}
	for name, stamp := range stamps {
		for _, frame := range ownKeyEchoFrames {
			h := &recHandler{}
			var buf syncBuffer
			c := &Client{logger: slog.New(slog.NewTextHandler(&buf, nil)), handler: h}

			stamp(c)
			c.handleMessage(context.Background(), []byte(frame))
			// Long enough for the thumb settle timer to have fired if it was armed.
			time.Sleep(thumbSettle + 250*time.Millisecond)

			if n := h.thumbCount(); n != 0 {
				t.Errorf("%s, %s: the echo of STR's own key fired %d thumb(s), want 0", name, frame, n)
			}
			if !strings.Contains(buf.String(), "echo of STR's own key press, ignored for the thumb trigger") {
				t.Errorf("%s, %s: the ignored echo must be logged at INFO, got:\n%s", name, frame, buf.String())
			}
		}
	}
}

// A person's lone key press keeps firing, also when STR pressed a key of its
// own a while before.
func TestRealUserActivityStillFiresThumbAfterAnOldOwnKey(t *testing.T) {
	for _, frame := range ownKeyEchoFrames {
		h := &recHandler{}
		c := &Client{logger: slog.New(slog.NewTextHandler(io.Discard, nil)), handler: h}
		c.mu.Lock()
		c.ownKeysAt = []time.Time{time.Now().Add(-ownKeyEchoWindow - time.Second)}
		c.mu.Unlock()

		c.handleMessage(context.Background(), []byte(frame))
		time.Sleep(thumbSettle + 250*time.Millisecond)

		if n := h.thumbCount(); n != 1 {
			t.Errorf("%s: a person's lone key press fired %d thumb(s), want 1", frame, n)
		}
	}
}

// The echo-only stamp marks the ping as STR's, but it is no own transport
// command: a stop the listener asked for in STR's UI, sent as the speaker's
// STOP key, still latches a user stop.
func TestOwnKeyEchoStampDoesNotExcuseTheStop(t *testing.T) {
	h := &recHandler{}
	c := newTestClient(h)
	c.thumbMu.Lock()
	c.lastUserActivityAt = time.Now().Add(-time.Minute)
	c.thumbMu.Unlock()

	c.NoteOwnKeyEcho()
	c.handleMessage(context.Background(), []byte(`<userActivityUpdate deviceID="x"/>`))
	c.handleMessage(context.Background(), []byte(ownKeyStopFrame))
	if h.userStops != 1 {
		t.Fatalf("a UI stop sent as the speaker's key must stay a user stop, got %d", h.userStops)
	}
	c.mu.Lock()
	ownCmd := c.lastOwnCmdAt
	c.mu.Unlock()
	if !ownCmd.IsZero() {
		t.Fatal("NoteOwnKeyEcho must not stamp an own transport command")
	}
}
