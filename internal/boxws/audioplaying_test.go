// The audio edge follows playback on every source, AirPlay and Bluetooth
// included, because the Wi-Fi signal history must know when the speaker's own
// signal reading is not one (webui/wifiquality.go, discussion #1587).

package boxws

import (
	"context"
	"sync"
	"testing"
)

type audioPlayingHandler struct {
	recHandler
	mu    sync.Mutex
	edges []bool
}

func (h *audioPlayingHandler) OnAudioPlaying(_ context.Context, playing bool) {
	h.mu.Lock()
	h.edges = append(h.edges, playing)
	h.mu.Unlock()
}

func (h *audioPlayingHandler) got() []bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]bool(nil), h.edges...)
}

func TestHandleMessage_AudioPlayingEdges(t *testing.T) {
	h := &audioPlayingHandler{}
	c := newTestClient(h)
	frame := func(src, status string) []byte {
		el := ""
		if status != "" {
			el = `<playStatus>` + status + `</playStatus>`
		}
		return []byte(`<updates deviceID="x"><nowPlayingUpdated><nowPlaying source="` + src + `">` +
			`<ContentItem source="` + src + `"/>` + el + `</nowPlaying></nowPlayingUpdated></updates>`)
	}
	ctx := context.Background()
	c.handleMessage(ctx, frame("STANDBY", "STOP_STATE"))
	c.handleMessage(ctx, frame("AIRPLAY", "PLAY_STATE"))
	c.handleMessage(ctx, frame("AIRPLAY", "PLAY_STATE"))
	c.handleMessage(ctx, frame("AIRPLAY", "PAUSE_STATE"))
	c.handleMessage(ctx, frame("UPNP", "BUFFERING_STATE"))
	c.handleMessage(ctx, frame("UPNP", "")) // says nothing about playback
	c.handleMessage(ctx, frame("INVALID_SOURCE", ""))
	want := []bool{true, false, true, false}
	got := h.got()
	if len(got) != len(want) {
		t.Fatalf("edges = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("edges = %v, want %v", got, want)
		}
	}
}
