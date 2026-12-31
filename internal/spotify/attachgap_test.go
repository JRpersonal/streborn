package spotify

// attachgap_test.go: a new attachment's books are open before any audio can
// reach it (attachSinkLocked). Field case, Portable 2026-12-04 07:25: STR's
// resume gate handed the speaker 45 pages (193 KB, about 4.5 s) in the gap
// between ServeOgg registering the sink and arming the buffer-lag baseline.
// That audio was played but counted before the baseline: the lag of the
// attachment read 6.85 s instead of 12 to 13 s, the playing time ran 5 s
// ahead of the room, and the next pause kept a place 5 s too far on.

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// lockedResponse is an http.ResponseWriter the drain and the test can share:
// the drain writes to it from inside ServeOgg's log call, the test reads it
// while ServeOgg still serves.
type lockedResponse struct {
	mu  sync.Mutex
	buf bytes.Buffer
	hdr http.Header
}

func (w *lockedResponse) Header() http.Header {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.hdr == nil {
		w.hdr = http.Header{}
	}
	return w.hdr
}

func (w *lockedResponse) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.Write(p)
}

func (w *lockedResponse) WriteHeader(int) {}
func (w *lockedResponse) Flush()          {}

// onFirstAttachedRecord is a log handler that runs fn once, on the first
// record logged while a box connection (ServeOgg's sink) is registered: the
// earliest moment the drain can see the new speaker after ServeOgg drops its
// lock. Whatever ServeOgg has not done by then, the drain overtakes.
type onFirstAttachedRecord struct {
	m     *Manager
	fired atomic.Bool
	fn    func()
}

func (h *onFirstAttachedRecord) Enabled(context.Context, slog.Level) bool { return true }
func (h *onFirstAttachedRecord) Handle(context.Context, slog.Record) error {
	// TryLock: a record logged under m.mu must not deadlock the test; it is
	// not the moment after ServeOgg dropped its lock anyway.
	if h.fired.Load() || !h.m.mu.TryLock() {
		return nil
	}
	_, served := h.m.sink.(*closeNotifyWriter)
	h.m.mu.Unlock()
	if served && h.fired.CompareAndSwap(false, true) {
		h.fn()
	}
	return nil
}
func (h *onFirstAttachedRecord) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *onFirstAttachedRecord) WithGroup(string) slog.Handler      { return h }

// The field order through the real ServeOgg: the resume gate holds the
// engine's first audio after STR's resume, and the drain hands it over the
// moment it sees the speaker, here at ServeOgg's first log line after the
// sink is registered (in the field, the "box attached" line). That audio is
// this attachment's: the delivered count, the first-audio stamp, the buffer
// lag and the playing time's lag all include it.
func TestTheResumeGatesAudioHandedInTheAttachGapCountsForTheNewSpeaker(t *testing.T) {
	m, resumes := newAttachTestManager(t)
	chain := newTestChain(t, 1<<40, nil)
	holdSeams(chain)
	d := m.newOggDrain(1, 0, chain) // every page goes out at once
	fakeDrainClock(d)

	track := synthVorbisTrack(7, 1200, false)
	hdr, audio := track[:3], shiftGranules(track[3:], 20*vorbisRate)
	prev, gated, live := audio[:30], audio[30:75], audio[75:110]

	// The attachment before: the song plays, then the speaker lets go (STR's
	// pause).
	m.mu.Lock()
	m.attachSinkLocked(&fakeSink{}, time.Now())
	m.mu.Unlock()
	feed(d, hdr)
	feed(d, prev)
	detach(m)

	// STR's resume: the engine's audio collects in the gate until a speaker
	// attaches.
	m.mu.Lock()
	m.resumeGate = &resumeGate{until: time.Now().Add(time.Minute), heardFrom: -1}
	m.mu.Unlock()
	feed(d, gated)
	if d.gateBytes == 0 {
		t.Fatal("the gate collected nothing, the test proves nothing")
	}

	// The speaker fetches the stream. The drain sees it at ServeOgg's first
	// log line and hands it the gate's audio plus the next live page.
	handed := make(chan time.Time, 1)
	m.logger = slog.New(&onFirstAttachedRecord{m: m, fn: func() {
		feed(d, live[:1])
		handed <- time.Now()
	}})
	ctx, cancel := context.WithCancel(context.Background())
	w := &lockedResponse{}
	served := make(chan struct{})
	go func() {
		defer close(served)
		m.ServeOgg(w, httptest.NewRequest(http.MethodGet, "/spotify/stream", nil).WithContext(ctx))
	}()
	t.Cleanup(func() { cancel(); <-served })
	var handedAt time.Time
	select {
	case handedAt = <-handed:
	case <-time.After(5 * time.Second):
		t.Fatal("the drain never saw the speaker ServeOgg registered")
	}
	// ServeOgg's attach-resume is the last thing it does before it serves.
	deadline := time.Now().Add(5 * time.Second)
	for atomic.LoadInt32(resumes) == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if atomic.LoadInt32(resumes) == 0 {
		t.Fatal("ServeOgg did not get through its attach")
	}
	feed(d, live[1:])

	w.mu.Lock()
	body := append([]byte(nil), w.buf.Bytes()...)
	w.mu.Unlock()
	if first := firstAudioSec(t, body); first < 0 || first > granDuration(pageGranule(gated[0])).Seconds()+0.01 {
		t.Fatalf("the speaker's first audio is at %.2f s, want the gate's first page", first)
	}

	// Everything the speaker received of this attachment counts from its
	// baseline: the gate's audio and the live pages after it.
	want := pageGranule(live[len(live)-1]) - pageGranule(prev[len(prev)-1])
	m.mu.Lock()
	rebase := m.lagRebase
	sinceBase := m.deliveredGran - m.lagBaseGran
	firstAudioAt := m.sinkFirstAudioAt
	m.mu.Unlock()
	if rebase {
		t.Fatal("the attachment has no baseline after it was handed audio")
	}
	if sinceBase != want {
		t.Fatalf("delivered since the baseline %.2f s, the speaker was handed %.2f s (%.2f s of it counted before the baseline)",
			granDuration(sinceBase).Seconds(), granDuration(want).Seconds(), granDuration(want-sinceBase).Seconds())
	}
	if firstAudioAt.IsZero() || firstAudioAt.After(handedAt) {
		t.Fatalf("the first-audio stamp is %v, want the gate's handover (by %v): the wall-clock lag counts from it",
			firstAudioAt, handedAt)
	}

	// The speaker has played all but 3 s of it. The settled reading and the
	// playing time's lag both say 3 s; counting the gate's audio before the
	// baseline made it 3 s less that audio (the field's 6.85 s for 12 s).
	const inFlight = 3 * time.Second
	if granDuration(want) < inFlight+time.Second {
		t.Fatalf("the speaker was handed only %v, too little to hold %v in flight", granDuration(want), inFlight)
	}
	m.SetBoxPositionFn(func(context.Context) (time.Duration, bool) {
		return granDuration(want) - inFlight, true
	})
	m.measureBoxLag(boxLagReasonSettled)
	if got := m.LastBoxLag(); got.Reason != boxLagReasonSettled || got.DiffSec < 2.98 || got.DiffSec > 3.02 {
		t.Fatalf("settled buffer lag %+v, want 3 s", got)
	}
	delivered, lag, ok := m.clockLag(context.Background(), time.Now())
	if !ok {
		t.Fatal("no playing time for a speaker playing this attachment")
	}
	if lag < inFlight-20*time.Millisecond || lag > inFlight+20*time.Millisecond {
		t.Fatalf("the playing time's lag is %v, want %v", lag, inFlight)
	}
	if songAt := granDuration(pageGranule(live[len(live)-1])); delivered != songAt {
		t.Fatalf("delivered song position %v, want %v", delivered, songAt)
	}
}

// A box that re-fetches the stream takes over the drain's batch: pages
// counted under the attachment before go out to the new one with the next
// write. They are the new speaker's audio, so its baseline lies before them.
func TestAReattachCountsTheBatchItTakesOver(t *testing.T) {
	m, d, old := skipCutHarness(t, 1<<20) // one big batch, nothing written yet
	m.sinkFirstAudioAt = time.Now()       // a speaker that plays already
	track := synthVorbisTrack(3, 400, false)
	feed(d, track[:40])
	if len(d.pending) == 0 || old.buf.Len() > 0 {
		t.Fatal("nothing waits in the batch, the test proves nothing")
	}

	box := &fakeSink{}
	m.mu.Lock()
	m.attachSinkLocked(box, time.Now())
	m.mu.Unlock()
	d.flushBytes = 1 // the next page writes the batch out
	feed(d, track[40:60])

	if old.buf.Len() > 0 {
		t.Fatal("the box that let go was written to after the re-attach")
	}
	m.mu.Lock()
	sinceBase := m.deliveredGran - m.lagBaseGran
	m.mu.Unlock()
	if got := sinkGranules(t, box.buf.Bytes()); sinceBase != got {
		t.Fatalf("delivered since the baseline %.2f s, the new box was handed %.2f s",
			granDuration(sinceBase).Seconds(), granDuration(got).Seconds())
	}
}

// A box that attached after the drain picked the sink for a page does not
// take its baseline on that page: the page goes to the box before.
func TestTheBaselineBelongsToTheSinkThePageGoesTo(t *testing.T) {
	m, d, old := skipCutHarness(t, 1)
	track := synthVorbisTrack(4, 100, false)
	feed(d, track[:10])

	box := &fakeSink{}
	m.mu.Lock()
	m.attachSinkLocked(box, time.Now())
	m.mu.Unlock()
	if d.noteDelivered(vorbisRate, 5*vorbisRate, old) {
		t.Fatal("a page going to the box before took the new box's baseline")
	}
	if !d.noteDelivered(vorbisRate, 6*vorbisRate, box) {
		t.Fatal("the new box's first page did not take its baseline")
	}
}

// The first write of an attachment, or of a song, opens with the header
// pages. The audio in the same write is still the speaker's first audio.
func TestTheFirstAudioStampTakesAWriteThatOpensWithHeaders(t *testing.T) {
	track := synthVorbisTrack(5, 40, false)
	if oggCarriesAudio(bytes.Join(track[:3], nil)) {
		t.Fatal("header pages read as audio")
	}
	if !oggCarriesAudio(bytes.Join(track[:5], nil)) {
		t.Fatal("headers followed by audio read as no audio")
	}
	if oggCarriesAudio(track[3][:20]) {
		t.Fatal("a truncated page read as audio")
	}

	m := &Manager{logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	box := &fakeSink{}
	m.mu.Lock()
	m.attachSinkLocked(box, time.Now())
	m.mu.Unlock()
	m.forward(box, bytes.Join(track[:6], nil))
	m.mu.Lock()
	stamped := !m.sinkFirstAudioAt.IsZero()
	m.mu.Unlock()
	if !stamped {
		t.Fatal("a write of headers and audio left the first-audio stamp unset")
	}
}

// The batch a re-fetching box takes over can also reach it before any audio
// page does: a song's natural end flushes the old song's tail ahead of the
// next song's first page. That tail is the new box's audio as well.
func TestAReattachCountsTheTailFlushedAtASongBoundary(t *testing.T) {
	m, d, old := skipCutHarness(t, 1<<20) // one big batch, nothing written yet
	m.sinkFirstAudioAt = time.Now()       // a speaker that plays already
	feed(d, synthVorbisTrack(3, 40, false))
	if len(d.pending) == 0 || old.buf.Len() > 0 {
		t.Fatal("nothing waits in the batch, the test proves nothing")
	}

	box := &fakeSink{}
	m.mu.Lock()
	m.attachSinkLocked(box, time.Now())
	m.mu.Unlock()
	d.flushBytes = 1
	feed(d, synthVorbisTrack(4, 20, false)) // the next song: its BOS flushes the tail first

	if old.buf.Len() > 0 {
		t.Fatal("the box that let go was written to after the re-attach")
	}
	m.mu.Lock()
	sinceBase := m.deliveredGran - m.lagBaseGran
	m.mu.Unlock()
	if got := sinkGranules(t, box.buf.Bytes()); sinceBase != got {
		t.Fatalf("delivered since the baseline %.2f s, the new box was handed %.2f s",
			granDuration(sinceBase).Seconds(), granDuration(got).Seconds())
	}
}
