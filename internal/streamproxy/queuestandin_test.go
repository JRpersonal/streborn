package streamproxy

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/presets"
)

// countingFileServer is finiteFileServer that counts its fetches.
func countingFileServer(t *testing.T, hits *atomic.Int32) *httptest.Server {
	t.Helper()
	file := finiteFileServer(t)
	t.Cleanup(file.Close)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		resp, err := http.Get(file.URL)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		for k, v := range resp.Header {
			w.Header()[k] = v
		}
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// fetchStandIn fetches /stream/<slot> through a real server, so the test can
// read the silence while the handler still writes it.
func fetchStandIn(t *testing.T, s *Server, slot string) *http.Response {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(s.handle))
	t.Cleanup(srv.Close)
	resp, err := http.Get(srv.URL + "/stream/" + slot)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

// Live on a Portable (2026-12-10): a folder key pressed on the sleeping
// speaker made the firmware fetch the key's own station, and the proxy served
// it the folder's first song at the level the speaker woke at, a second before
// STR's hand-over. While the folder start is in flight the station gets
// silence, the song's server is never asked, and the silence ends at the
// hand-over.
func TestQueueStandInIsSilentWhileTheFolderStarts(t *testing.T) {
	var hits atomic.Int32
	up := countingFileServer(t, &hits)
	s := New(presets.New(), silentLogger())
	s.client = &http.Client{}
	queuePreset(s.store, 5)
	s.SetQueueLiveURLFn(func(slot int) (string, bool) { return up.URL, true })
	done := make(chan struct{})
	var asked atomic.Int32
	s.SetQueueStandInFn(func(slot int) <-chan struct{} {
		asked.Add(1)
		if slot != 5 {
			return nil
		}
		return done
	})

	resp := fetchStandIn(t, s, "5")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d, want 200 with silence", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "audio/mpeg" {
		t.Fatalf("content type %q, want audio/mpeg", ct)
	}
	head := make([]byte, len(silenceFrame))
	if _, err := io.ReadFull(resp.Body, head); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(head, silenceFrame) {
		t.Fatalf("the stand-in got % x..., want silent MP3 frames", head[:8])
	}
	close(done)
	ended := make(chan struct{})
	go func() {
		_, _ = io.Copy(io.Discard, resp.Body)
		close(ended)
	}()
	select {
	case <-ended:
	case <-time.After(3 * time.Second):
		t.Fatal("the silence did not end at the hand-over")
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("the folder's first song was fetched %d times for the stand-in", n)
	}
	if asked.Load() == 0 {
		t.Fatal("the folder start was never asked about")
	}
}

// A start that is in flight but has not loaded the folder yet still gets
// silence at once, instead of the hold and a 404.
func TestQueueStandInIsSilentBeforeTheFolderIsLoaded(t *testing.T) {
	s := New(presets.New(), silentLogger())
	queuePreset(s.store, 5)
	var polls atomic.Int32
	s.SetQueueLiveURLFn(func(slot int) (string, bool) { polls.Add(1); return "", true })
	done := make(chan struct{})
	s.SetQueueStandInFn(func(slot int) <-chan struct{} { return done })

	start := time.Now()
	resp := fetchStandIn(t, s, "5")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d, want 200 with silence", resp.StatusCode)
	}
	if time.Since(start) >= queueRecallGrace {
		t.Fatalf("the silence waited %s for the folder", time.Since(start))
	}
	if n := polls.Load(); n != 0 {
		t.Fatalf("the hold polled %d times though the start was known", n)
	}
	close(done)
}

// Outside a folder start the key's station serves the folder's current song,
// as it always did: a speaker that refused the hand-over plays the folder
// this way.
func TestQueueStandInOutsideAStartServesTheSong(t *testing.T) {
	var hits atomic.Int32
	up := countingFileServer(t, &hits)
	s := New(presets.New(), silentLogger())
	s.client = &http.Client{}
	queuePreset(s.store, 5)
	s.SetQueueLiveURLFn(func(slot int) (string, bool) { return up.URL, false })
	s.SetQueueStandInFn(func(int) <-chan struct{} { return nil })

	rw := httptest.NewRecorder()
	s.handle(rw, httptest.NewRequest(http.MethodGet, "/stream/5", nil))
	if rw.Code != http.StatusOK || rw.Body.Len() == 0 {
		t.Fatalf("status %d, %d bytes: the song was not served", rw.Code, rw.Body.Len())
	}
	if bytes.HasPrefix(rw.Body.Bytes(), silenceFrame[:4]) {
		t.Fatal("silence served outside a folder start")
	}
	if hits.Load() == 0 {
		t.Fatal("the song's server was never asked")
	}
}

// A radio key is never a stand-in: its station plays, and the folder start
// check is not even asked.
func TestQueueStandInLeavesARadioKeyAlone(t *testing.T) {
	var hits atomic.Int32
	up := countingFileServer(t, &hits)
	s := New(presets.New(), silentLogger())
	s.client = &http.Client{}
	_ = s.store.SetSlot(presets.Preset{Slot: 5, Name: "Radio", Type: "radio", StreamURL: up.URL})
	var asked atomic.Bool
	done := make(chan struct{})
	defer close(done)
	s.SetQueueStandInFn(func(int) <-chan struct{} { asked.Store(true); return done })

	rw := httptest.NewRecorder()
	s.handle(rw, httptest.NewRequest(http.MethodGet, "/stream/5", nil))
	if rw.Code != http.StatusOK || hits.Load() == 0 {
		t.Fatalf("status %d, upstream hits %d: the radio key did not play", rw.Code, hits.Load())
	}
	if asked.Load() {
		t.Fatal("the folder start check was asked for a radio key")
	}
}

// The key's station is fetched the instant the firmware selects it, often
// before STR's folder start began. A start that begins while the fetch is
// held ends the hold with silence, never with the 404 of an idle slot.
func TestQueueStandInArmedDuringTheHoldIsSilent(t *testing.T) {
	s := New(presets.New(), silentLogger())
	queuePreset(s.store, 5)
	s.SetQueueLiveURLFn(func(slot int) (string, bool) { return "", false })
	done := make(chan struct{})
	var armed atomic.Bool
	go func() {
		time.Sleep(200 * time.Millisecond)
		armed.Store(true)
	}()
	s.SetQueueStandInFn(func(slot int) <-chan struct{} {
		if armed.Load() {
			return done
		}
		return nil
	})

	resp := fetchStandIn(t, s, "5")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d, want 200 with silence", resp.StatusCode)
	}
	head := make([]byte, 4)
	if _, err := io.ReadFull(resp.Body, head); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(head, silenceFrame[:4]) {
		t.Fatalf("got % x, want a silent MP3 frame", head)
	}
	close(done)
}
