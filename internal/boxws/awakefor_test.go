// The bus can say whether it has had the speaker on, which the agent weighs
// against a wake the syslog ring reads (#2591).

package boxws

import (
	"context"
	"testing"
	"time"
)

func TestAwakeFor(t *testing.T) {
	c := newTestClient(&recHandler{})
	frame := func(src string) []byte {
		return []byte(`<updates deviceID="x"><nowPlayingUpdated><nowPlaying source="` + src + `">` +
			`<ContentItem source="` + src + `"/></nowPlaying></nowPlayingUpdated></updates>`)
	}
	ctx := context.Background()
	if _, on := c.AwakeFor(0); on {
		t.Fatal("a socket that is down knows nothing")
	}
	c.setConnected(true)
	if _, on := c.AwakeFor(0); on {
		t.Fatal("no source named yet: not known to be on")
	}
	c.handleMessage(ctx, frame("STANDBY"))
	c.handleMessage(ctx, frame("LOCAL"))
	if _, on := c.AwakeFor(time.Minute); on {
		t.Fatal("just out of standby: not on for a minute yet")
	}
	if src, on := c.AwakeFor(0); !on || src != "LOCAL" {
		t.Fatalf("on LOCAL: got %q %v", src, on)
	}
	c.handleMessage(ctx, frame("LOCAL_INTERNET_RADIO"))
	if src, on := c.AwakeFor(0); !on || src != "LOCAL_INTERNET_RADIO" {
		t.Fatalf("a source change that is no standby flap keeps it on: got %q %v", src, on)
	}
	c.handleMessage(ctx, frame("STANDBY"))
	if _, on := c.AwakeFor(0); on {
		t.Fatal("in standby: not on")
	}
	c.setConnected(false)
	c.handleMessage(ctx, frame("LOCAL"))
	if _, on := c.AwakeFor(0); on {
		t.Fatal("socket down: the bus cannot vouch for anything")
	}
}
