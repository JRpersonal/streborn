// The source the speaker left travels with its sourceAccount, so the agent can
// hand a soundbar's PRODUCT socket back on Stop (#2591).

package boxws

import (
	"context"
	"sync"
	"testing"
)

type sourceLeftHandler struct {
	recHandler
	mu   sync.Mutex
	left []string
}

func (h *sourceLeftHandler) OnSourceLeft(_ context.Context, from, fromAccount, to string) {
	h.mu.Lock()
	h.left = append(h.left, from+"/"+fromAccount+">"+to)
	h.mu.Unlock()
}

func TestHandleMessage_SourceLeftCarriesTheAccountOfTheSourceLeft(t *testing.T) {
	h := &sourceLeftHandler{}
	c := newTestClient(h)
	frame := func(src, acct string) []byte {
		a := ""
		if acct != "" {
			a = ` sourceAccount="` + acct + `"`
		}
		return []byte(`<updates deviceID="x"><nowPlayingUpdated><nowPlaying source="` + src + `"` + a + `>` +
			`<ContentItem source="` + src + `"` + a + `/><playStatus>PLAY_STATE</playStatus></nowPlaying></nowPlayingUpdated></updates>`)
	}
	ctx := context.Background()
	c.handleMessage(ctx, frame("STANDBY", ""))
	c.handleMessage(ctx, frame("PRODUCT", "HDMI_1"))
	c.handleMessage(ctx, frame("UPNP", "UPnPUserName"))
	c.handleMessage(ctx, frame("LOCAL", ""))
	c.handleMessage(ctx, frame("LOCAL_INTERNET_RADIO", ""))
	h.mu.Lock()
	defer h.mu.Unlock()
	want := []string{"/>STANDBY", "STANDBY/>PRODUCT", "PRODUCT/HDMI_1>UPNP", "UPNP/UPnPUserName>LOCAL", "LOCAL/>LOCAL_INTERNET_RADIO"}
	if len(h.left) != len(want) {
		t.Fatalf("got %q, want %q", h.left, want)
	}
	for i := range want {
		if h.left[i] != want[i] {
			t.Fatalf("transition %d: got %q, want %q (all: %q)", i, h.left[i], want[i], h.left)
		}
	}
}
