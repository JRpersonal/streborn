// When a frame arrived, and the queue between the socket and the handlers.
//
// Everything that reads a gesture out of the bus measures the time between
// frames: a double press of a preset key is two selection frames within
// 700 ms, a thumbs key is a key frame with nothing beside it. Those times used
// to be taken when a frame was HANDLED. On a speaker that is short of memory
// one frame can take seconds to handle, and the next one only got its time
// after that: two quick presses on a SoundTouch 20 were seen 1.1 s and 5.9 s
// apart and played the first row (#3016). It also worked the other way round:
// presses made seconds apart were drained together and looked like one double
// press.
//
// So the socket is read on a goroutine of its own that does nothing but stamp
// each frame and queue it, and the handlers get the stamp through the context.

package boxws

import (
	"context"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// frameQueueLen bounds the frames read from the socket and not handled yet. A
// full queue makes the reader wait, so nothing is ever dropped or reordered:
// the rest stays in the socket, as all of it did before there was a queue.
// Frames are one to three KB, and a speaker sends a handful per key press.
const frameQueueLen = 64

// arrivedFrame is one frame with the moment it was read from the socket.
type arrivedFrame struct {
	at   time.Time
	data []byte
}

// frameBacklog holds the arrival times of the frames read from the socket
// whose handlers have not finished, oldest first. Zero value ready.
type frameBacklog struct {
	mu sync.Mutex
	at []time.Time
}

func (b *frameBacklog) add(at time.Time) {
	b.mu.Lock()
	b.at = append(b.at, at)
	b.mu.Unlock()
}

// done takes the oldest frame off: frames are handled in order.
func (b *frameBacklog) done() {
	b.mu.Lock()
	if len(b.at) > 0 {
		b.at = b.at[1:]
	}
	b.mu.Unlock()
}

func (b *frameBacklog) clear() {
	b.mu.Lock()
	b.at = nil
	b.mu.Unlock()
}

func (b *frameBacklog) waiting(until time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.at) > 0 && !b.at[0].After(until)
}

// FramesWaiting reports whether a frame that arrived at or before until is
// still to be handled. Whoever is about to decide that the speaker said
// nothing about a key asks this first.
func (c *Client) FramesWaiting(until time.Time) bool { return c.backlog.waiting(until) }

type frameTimeKey struct{}

// WithFrameTime marks ctx with when the frame being handled arrived.
func WithFrameTime(ctx context.Context, at time.Time) context.Context {
	return context.WithValue(ctx, frameTimeKey{}, at)
}

// FrameTime returns when the frame behind a handler call arrived, or fallback
// when ctx carries no frame.
func FrameTime(ctx context.Context, fallback time.Time) time.Time {
	if at, ok := ctx.Value(frameTimeKey{}).(time.Time); ok {
		return at
	}
	return fallback
}

// readFrames reads conn until it fails or stop closes, and queues every data
// frame with its arrival time.
func (c *Client) readFrames(conn *websocket.Conn, out chan<- arrivedFrame, stop <-chan struct{}) error {
	for {
		// Read deadline sits above two keepalive intervals; the pong handler
		// refreshes it on every keepalive answer, so it only fires on a
		// genuinely dead peer (no pong, no data). Reconnect stays clean:
		// OnConnected resyncs box state on every reconnect.
		_ = conn.SetReadDeadline(time.Now().Add(wsReadDeadline))
		mt, data, err := conn.ReadMessage()
		at := time.Now()
		if err != nil {
			return err
		}
		if mt != websocket.TextMessage && mt != websocket.BinaryMessage {
			continue
		}
		c.backlog.add(at)
		select {
		case out <- arrivedFrame{at: at, data: data}:
		case <-stop:
			return nil
		}
	}
}

// handleArrived runs one queued frame through the handlers.
func (c *Client) handleArrived(ctx context.Context, f arrivedFrame, queued int) {
	began := time.Now()
	c.handleMessage(WithFrameTime(ctx, f.at), f.data)
	c.backlog.done()
	if took := time.Since(began); took >= slowFrame {
		// The frames behind this one waited that long: without the line, a
		// late reaction reads like a late speaker.
		c.logger.Info("box ws: handling one frame took long, the ones behind it waited",
			"tookMs", took.Milliseconds(), "waitedMs", began.Sub(f.at).Milliseconds(),
			"queued", queued, "frame", preview(f.data, 80))
	}
}
