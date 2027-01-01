package boxws

import (
	"context"
	"testing"
	"time"
)

// Every userActivityUpdate is kept with its time, the newest ones when there
// are many, so a reader can tell the one a wake sends from a person's.
func TestUserActivitySince(t *testing.T) {
	c := newTestClient(&recHandler{})
	frame := []byte(`<userActivityUpdate deviceID="device-id-here" />`)
	c.handleMessage(context.Background(), frame)
	c.handleMessage(context.Background(), frame)
	if got := c.UserActivitySince(time.Now().Add(-time.Minute)); len(got) != 2 {
		t.Fatalf("%d frames, want both", len(got))
	}
	if got := c.UserActivitySince(time.Now().Add(time.Minute)); len(got) != 0 {
		t.Fatalf("older frames counted: %v", got)
	}
	for range 2 * recentActivityMax {
		c.handleMessage(context.Background(), frame)
	}
	got := c.UserActivitySince(time.Time{})
	if len(got) != recentActivityMax || !got[len(got)-1].Equal(c.LastUserActivity()) {
		t.Fatalf("%d frames, want the newest %d", len(got), recentActivityMax)
	}
}
