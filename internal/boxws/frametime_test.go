package boxws

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// pushServer stands in for the speaker's bus: each connection runs the next
// script, and the connection closes when its script returns.
func pushServer(t *testing.T, scripts ...func(send func(frame string))) string {
	t.Helper()
	up := websocket.Upgrader{Subprotocols: []string{"gabbo"}, CheckOrigin: func(*http.Request) bool { return true }}
	var mu sync.Mutex
	next := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		mu.Lock()
		i := next
		next++
		mu.Unlock()
		if i >= len(scripts) {
			_, _, _ = conn.ReadMessage() // idle until the client goes
			return
		}
		scripts[i](func(frame string) { _ = conn.WriteMessage(websocket.TextMessage, []byte(frame)) })
	}))
	t.Cleanup(srv.Close)
	return "ws" + strings.TrimPrefix(srv.URL, "http")
}

func selectionFrame(slot int, title string) string {
	return fmt.Sprintf(`<updates deviceID="AA"><nowSelectionUpdated><preset id="%d"><ContentItem source="UPNP" location="http://127.0.0.1:8888/stream/%d"><itemName>%s</itemName></ContentItem></preset></nowSelectionUpdated></updates>`, slot, slot, title)
}

type seenFrame struct {
	title       string
	at, handled time.Time
}

// slowHandler records every selection with its arrival time and holds the
// loop up for as long as hold says.
type slowHandler struct {
	recHandler
	hold func(title string) time.Duration
	got  chan seenFrame
}

func (h *slowHandler) OnPresetSelected(ctx context.Context, _ int, _, title string) {
	h.got <- seenFrame{title: title, at: FrameTime(ctx, time.Time{}), handled: time.Now()}
	if h.hold != nil {
		time.Sleep(h.hold(title))
	}
}

func (h *slowHandler) next(t *testing.T) seenFrame {
	t.Helper()
	select {
	case f := <-h.got:
		return f
	case <-time.After(10 * time.Second):
		t.Fatal("no frame was handled")
		return seenFrame{}
	}
}

func startClient(t *testing.T, url string, h Handler) (c *Client, cancel context.CancelFunc, done chan struct{}) {
	t.Helper()
	c = New(quietTestLogger(), url, h)
	ctx, cancel := context.WithCancel(context.Background())
	done = make(chan struct{})
	go func() { c.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	return c, cancel, done
}

func holdFirst(d time.Duration) func(string) time.Duration {
	return func(title string) time.Duration {
		if title == "1" {
			return d
		}
		return 0
	}
}

// A frame behind a slow one keeps the time it came in (#3016).
func TestAQueuedFrameKeepsItsArrivalTime(t *testing.T) {
	const gap, slow = 200 * time.Millisecond, 1200 * time.Millisecond
	url := pushServer(t, func(send func(string)) {
		send(selectionFrame(4, "1"))
		time.Sleep(gap)
		send(selectionFrame(4, "2"))
		time.Sleep(3 * time.Second)
	})
	h := &slowHandler{hold: holdFirst(slow), got: make(chan seenFrame, 8)}
	startClient(t, url, h)
	a, b := h.next(t), h.next(t)
	if d := b.handled.Sub(a.handled); d < slow {
		t.Fatalf("the second frame was handled %v after the first, the test needs it held up for %v", d, slow)
	}
	if d := b.at.Sub(a.at); d < gap/2 || d > slow/2 {
		t.Fatalf("arrival times are %v apart, want about %v", d, gap)
	}
}

// More frames than the queue holds, behind a slow one: none lost, in order.
func TestAFullQueueLosesAndReordersNothing(t *testing.T) {
	const n = 3*frameQueueLen + 7
	url := pushServer(t, func(send func(string)) {
		for i := 1; i <= n; i++ {
			send(selectionFrame(4, fmt.Sprint(i)))
		}
		time.Sleep(3 * time.Second)
	})
	h := &slowHandler{hold: holdFirst(500 * time.Millisecond), got: make(chan seenFrame, n)}
	startClient(t, url, h)
	var last time.Time
	for i := 1; i <= n; i++ {
		f := h.next(t)
		if f.title != fmt.Sprint(i) {
			t.Fatalf("frame %d is %q", i, f.title)
		}
		if f.at.Before(last) {
			t.Fatalf("frame %d arrived before the one ahead of it", i)
		}
		last = f.at
	}
}

// The connection drops with frames waiting: they are handled with their own
// times, and only then does the next connection bring new ones.
func TestFramesQueuedAtAReconnectStayOld(t *testing.T) {
	const slow = 800 * time.Millisecond
	url := pushServer(t,
		func(send func(string)) {
			send(selectionFrame(4, "1"))
			send(selectionFrame(4, "2"))
			send(selectionFrame(4, "3"))
			time.Sleep(100 * time.Millisecond)
		},
		func(send func(string)) {
			send(selectionFrame(4, "4"))
			time.Sleep(3 * time.Second)
		})
	h := &slowHandler{hold: holdFirst(slow), got: make(chan seenFrame, 8)}
	startClient(t, url, h)
	var got []seenFrame
	for i := 1; i <= 4; i++ {
		f := h.next(t)
		if f.title != fmt.Sprint(i) {
			t.Fatalf("frame %d is %q", i, f.title)
		}
		got = append(got, f)
	}
	for _, f := range got[1:3] {
		if d := f.at.Sub(got[0].at); d > slow/2 {
			t.Errorf("frame %s of the closed connection reads as %v newer than the first", f.title, d)
		}
	}
	if !got[3].at.After(got[2].handled) {
		t.Error("the new connection's frame arrived before the old ones were done")
	}
}

// Stopping with a full queue and a reader waiting for room ends Run at once,
// reader included, and handles nothing more.
func TestStoppingWithFramesQueued(t *testing.T) {
	url := pushServer(t, func(send func(string)) {
		for i := 1; i <= 3*frameQueueLen; i++ {
			send(selectionFrame(4, fmt.Sprint(i)))
		}
		time.Sleep(3 * time.Second)
	})
	h := &slowHandler{hold: holdFirst(700 * time.Millisecond), got: make(chan seenFrame, 3*frameQueueLen)}
	c, cancel, done := startClient(t, url, h)
	h.next(t)
	time.Sleep(200 * time.Millisecond) // the queue fills
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not end")
	}
	if n := len(h.got); n != 0 {
		t.Errorf("%d queued frames were handled after the stop", n)
	}
	if c.FramesWaiting(time.Now()) {
		t.Error("frames still count as waiting")
	}
}

// Without traffic Run must still end when it is told to: the reader sits in a
// read that only the closing socket ends.
func TestStoppingAnIdleConnection(t *testing.T) {
	c, cancel, done := startClient(t, pushServer(t), &recHandler{})
	for deadline := time.Now().Add(5 * time.Second); !c.Connected(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("never connected")
		}
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not end")
	}
}

const activityFrame = `<userActivityUpdate deviceID="AA" />`

// A preset key's own key frame is no thumbs key only because its selection
// frame is still waiting behind a slow one.
func TestThumbWaitsForFramesThatHaveArrived(t *testing.T) {
	h := &recHandler{}
	c := newTestClient(h)
	t0 := time.Now()
	c.backlog.add(t0)
	c.backlog.add(t0.Add(150 * time.Millisecond))
	c.handleArrived(context.Background(), arrivedFrame{at: t0, data: []byte(activityFrame)}, 1)
	time.Sleep(thumbSettle + 300*time.Millisecond)
	if n := h.thumbCount(); n != 0 {
		t.Fatalf("fired %d thumb(s) with a frame still waiting", n)
	}
	c.handleArrived(context.Background(), arrivedFrame{at: t0.Add(150 * time.Millisecond), data: []byte(selectionFrame(4, "x"))}, 0)
	time.Sleep(2*thumbSettle + 200*time.Millisecond)
	if n := h.thumbCount(); n != 0 {
		t.Fatalf("a preset key fired %d thumb(s)", n)
	}
}

// A frame that came in long after a thumbs key does not explain it, even when
// both are handled together.
func TestALaterFrameDoesNotSwallowAThumb(t *testing.T) {
	h := &recHandler{}
	c := newTestClient(h)
	t0 := time.Now().Add(-5 * time.Second)
	c.handleMessage(WithFrameTime(context.Background(), t0), []byte(activityFrame))
	c.handleMessage(WithFrameTime(context.Background(), t0.Add(3*time.Second)), []byte(selectionFrame(4, "x")))
	time.Sleep(thumbSettle + 250*time.Millisecond)
	if n := h.thumbCount(); n != 1 {
		t.Fatalf("fired %d thumb(s), want 1", n)
	}
}

// Two thumbs keys pressed while a slow frame holds everything up are two
// presses, and a preset frame explains only the key frame beside it.
func TestTwoThumbsBehindASlowFrameBothFire(t *testing.T) {
	for _, tc := range []struct {
		name      string
		second    time.Duration
		explained time.Duration // a selection this long after the first, 0 none
		want      int
	}{
		{"two presses three seconds apart", 3 * time.Second, 0, 2},
		{"the first one was a preset key", 3 * time.Second, 200 * time.Millisecond, 1},
		{"the same press twice", 300 * time.Millisecond, 0, 1},
		{"inside the debounce", 1500 * time.Millisecond, 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := &recHandler{}
			c := newTestClient(h)
			t0 := time.Now().Add(-10 * time.Second)
			c.backlog.add(t0) // the slow one
			c.handleMessage(WithFrameTime(context.Background(), t0), []byte(activityFrame))
			if tc.explained > 0 {
				c.handleMessage(WithFrameTime(context.Background(), t0.Add(tc.explained)), []byte(selectionFrame(4, "x")))
			}
			c.handleMessage(WithFrameTime(context.Background(), t0.Add(tc.second)), []byte(activityFrame))
			time.Sleep(thumbSettle + 200*time.Millisecond)
			if n := h.thumbCount(); n != 0 {
				t.Fatalf("fired %d thumb(s) with a frame still waiting", n)
			}
			c.backlog.done()
			time.Sleep(2*thumbSettle + 200*time.Millisecond)
			if n := h.thumbCount(); n != tc.want {
				t.Fatalf("fired %d thumb(s), want %d", n, tc.want)
			}
		})
	}
}

// The echo of an own key stays an echo when STR has pressed another key by the
// time it is looked at.
func TestTheEchoOfAnEarlierOwnKeyIsNoPerson(t *testing.T) {
	c := newTestClient(&recHandler{})
	first := time.Now().Add(-5 * time.Second)
	c.ownKeysAt = []time.Time{first}
	c.NoteOwnKeyPress()
	c.NoteOwnKeyEcho()
	if !c.ownKeyEcho(first.Add(300 * time.Millisecond)) {
		t.Error("the echo of the key before the newest one counts as a person")
	}
	if c.ownKeyEcho(first.Add(3 * time.Second)) {
		t.Error("a key three seconds after an own one counts as its echo")
	}
	for range 3 * ownKeysKept {
		c.NoteOwnKeyPress()
	}
	if n := len(c.ownKeysAt); n != ownKeysKept {
		t.Errorf("%d own keys kept, want %d", n, ownKeysKept)
	}
}

// A press that waited starts its recall late, and the recall ends the old
// station only then. That stop is STR's, not the listener's (#252).
func TestStopFromALateRecallIsNoUserStop(t *testing.T) {
	const stop = `<updates deviceID="AA"><nowPlayingUpdated><nowPlaying source="UPNP"><playStatus>STOP_STATE</playStatus></nowPlaying></nowPlayingUpdated></updates>`
	for _, waited := range []time.Duration{6 * time.Second, 10 * time.Second} {
		h := &recHandler{}
		c := newTestClient(h)
		c.handleMessage(WithFrameTime(context.Background(), time.Now().Add(-waited)), []byte(selectionFrame(4, "x")))
		c.handleMessage(WithFrameTime(context.Background(), time.Now().Add(300*time.Millisecond)), []byte(stop))
		if h.userStops != 0 {
			t.Errorf("press waited %v: the recall's own stop counts as the listener's", waited)
		}
		c.handleMessage(WithFrameTime(context.Background(), time.Now().Add(presetTeardownWindow+time.Second)), []byte(stop))
		if h.userStops != 1 {
			t.Errorf("press waited %v: user stops = %d after a later stop, want 1", waited, h.userStops)
		}
	}
}

// The stop that ends the old station right after a preset press stays a
// teardown however long the frames between them take, and one that came later
// stays the listener's.
func TestStopAfterAPresetPressIsJudgedByArrival(t *testing.T) {
	const stop = `<updates deviceID="AA"><nowPlayingUpdated><nowPlaying source="UPNP"><playStatus>STOP_STATE</playStatus></nowPlaying></nowPlayingUpdated></updates>`
	for _, tc := range []struct {
		name  string
		after time.Duration
		stops int
	}{
		{"half a second after the press", 500 * time.Millisecond, 0},
		{"ten seconds after the press", 10 * time.Second, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &recHandler{}
			c := newTestClient(h)
			t0 := time.Now().Add(-20 * time.Second)
			c.handleMessage(WithFrameTime(context.Background(), t0), []byte(selectionFrame(4, "x")))
			c.handleMessage(WithFrameTime(context.Background(), t0.Add(tc.after)), []byte(stop))
			if h.userStops != tc.stops {
				t.Fatalf("user stops = %d, want %d", h.userStops, tc.stops)
			}
		})
	}
}
