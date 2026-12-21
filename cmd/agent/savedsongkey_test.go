package main

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/boxlog"
	"github.com/JRpersonal/streborn/internal/webhooks"
)

type thumbCall struct {
	up, bound bool
	origin    string
}

// A thumbs key with nothing else on it reaches the saved-songs handler once,
// unbound, with the origin the trace named (#2686).
func TestThumbsKeyReachesTheSavedSongsHandler(t *testing.T) {
	var mu sync.Mutex
	var calls []thumbCall
	h := &presetWsHandler{logger: slog.Default(), onThumbKey: func(up, bound bool, origin string) {
		mu.Lock()
		calls = append(calls, thumbCall{up, bound, origin})
		mu.Unlock()
	}}
	ev := likeKeyEvent("THUMBS_DOWN", boxlog.ProducerIRRemote, boxlog.StatePressed)
	ev.Origin = boxlog.OriginStats
	h.OnKeyEvent(ev)
	h.OnKeyEvent(likeKeyEvent("THUMBS_UP", boxlog.ProducerIRRemote, boxlog.StatePressed))
	h.OnKeyEvent(likeKeyEvent("NEXT_TRACK", boxlog.ProducerIRRemote, boxlog.StatePressed))
	settleLikes()
	mu.Lock()
	defer mu.Unlock()
	if len(calls) != 2 {
		t.Fatalf("calls = %+v", calls)
	}
	seen := map[thumbCall]bool{}
	for _, c := range calls {
		seen[c] = true
	}
	if !seen[thumbCall{false, false, "stats"}] || !seen[thumbCall{true, false, "trace"}] {
		t.Fatalf("calls = %+v", calls)
	}
}

// A webhook on thumbs up still fires, AND the press reaches the saved-songs
// handler as bound: the save runs in addition to what the key carries.
func TestThumbsKeyWithAWebhookDoesBoth(t *testing.T) {
	var hits atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()
	wh, err := webhooks.Load(filepath.Join(t.TempDir(), "webhooks.json"), nil)
	if err != nil {
		t.Fatal(err)
	}
	wh.SetHTTPClient(http.DefaultClient)
	if err := wh.Set(webhooks.Config{Buttons: map[string]webhooks.Trigger{
		webhooks.KeyThumbsUp: {Action: webhooks.Action{Enabled: true, URL: target.URL + "/up"}},
	}}); err != nil {
		t.Fatal(err)
	}
	var bound atomic.Int32
	var likes atomic.Int32
	h := &presetWsHandler{logger: slog.Default(), webhooks: wh,
		onThumbKey: func(_, b bool, _ string) {
			if b {
				bound.Add(1)
			}
		},
		onLikeKey: func() { likes.Add(1) }}
	h.OnKeyEvent(likeKeyEvent("THUMBS_UP", boxlog.ProducerIRRemote, boxlog.StatePressed))
	deadline := time.Now().Add(2 * time.Second)
	for (hits.Load() == 0 || bound.Load() == 0) && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if hits.Load() != 1 || bound.Load() != 1 || likes.Load() != 0 {
		t.Fatalf("webhook %d, bound saves %d, old likes %d; want 1, 1, 0", hits.Load(), bound.Load(), likes.Load())
	}
}
