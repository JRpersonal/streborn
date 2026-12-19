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

// After an agent restart the tracker starts empty, and the first takeover of
// a CineMate on its TV input read from="" (#2591, v1.20.1 diagnostic): Stop
// then had nothing to hand back. The reconnect probe's /now_playing read
// seeds the source, and a frame that came first always wins.
func TestSeedSourceFillsAnEmptyTrackerOnly(t *testing.T) {
	h := &sourceLeftHandler{}
	c := newTestClient(h)
	frame := []byte(`<updates deviceID="x"><nowPlayingUpdated><nowPlaying source="LOCAL_INTERNET_RADIO">` +
		`<ContentItem source="LOCAL_INTERNET_RADIO"/><playStatus>PLAY_STATE</playStatus></nowPlaying></nowPlayingUpdated></updates>`)
	if c.SeedSource("") {
		t.Fatal("an empty read seeded the tracker")
	}
	if !c.SeedSource("LOCAL") {
		t.Fatal("the seed was refused by an empty tracker")
	}
	if c.SeedSource("STANDBY") {
		t.Fatal("a second seed replaced the first")
	}
	c.handleMessage(context.Background(), frame)
	h.mu.Lock()
	got := append([]string(nil), h.left...)
	h.mu.Unlock()
	if len(got) != 1 || got[0] != "LOCAL/>LOCAL_INTERNET_RADIO" {
		t.Fatalf("source changes %q, want the takeover from LOCAL", got)
	}
	if c.SeedSource("LOCAL") {
		t.Fatal("a seed replaced the source a frame named")
	}
}
