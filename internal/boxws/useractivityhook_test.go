package boxws

import (
	"context"
	"slices"
	"testing"
	"time"
)

type activityHandler struct {
	recHandler
	at []time.Time
}

func (h *activityHandler) OnUserActivity(at time.Time) { h.at = append(h.at, at) }

// The handler hears of a key with the time its frame arrived, in both forms the
// frame comes in, and not of the keys STR presses itself.
func TestUserActivityIsHandedOnWithItsArrival(t *testing.T) {
	h := &activityHandler{}
	c := newTestClient(h)
	t0 := time.Now().Add(-3 * time.Second)
	t1 := t0.Add(time.Second)
	c.handleMessage(WithFrameTime(context.Background(), t0), []byte(`<updates><userActivityUpdate/></updates>`))
	c.handleMessage(WithFrameTime(context.Background(), t1), []byte(`<userActivityUpdate deviceID="device-id-here" />`))
	c.NoteOwnKeyPress()
	c.handleMessage(WithFrameTime(context.Background(), time.Now()), []byte(`<userActivityUpdate deviceID="device-id-here" />`))
	if want := []time.Time{t0, t1}; !slices.EqualFunc(h.at, want, time.Time.Equal) {
		t.Errorf("handed on %v, want %v", h.at, want)
	}
}
