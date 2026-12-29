package main

import (
	"io"
	"log/slog"
	"testing"
	"time"
)

func TestStartsAfterReject(t *testing.T) {
	oldA, oldM, oldP := rejectSettleAudio, rejectSettleMax, rejectSettlePoll
	rejectSettleAudio, rejectSettleMax, rejectSettlePoll = 120*time.Millisecond, 80*time.Millisecond, 5*time.Millisecond
	t.Cleanup(func() { rejectSettleAudio, rejectSettleMax, rejectSettlePoll = oldA, oldM, oldP })

	const never = 1 << 30
	cases := []struct {
		name          string
		openedAfter   time.Duration // from the refusal
		attached      bool
		audio         bool
		playsAtRead   int
		standDown     bool
		want          bool
		wantReadsMost int
	}{
		{"still buffering at the first look, plays at the next", time.Second, true, true, 2, false, true, 2},
		{"plays already", time.Second, true, true, 1, false, true, 1},
		{"audio still to come", time.Second, true, false, 3, false, true, 3},
		{"gets audio and never plays", time.Second, true, true, never, false, false, 1000},
		{"never gets audio", time.Second, true, false, never, false, false, 1000},
		{"the stream is from before the refusal", -time.Second, true, true, 1, false, false, 0},
		{"no stream", time.Second, false, false, 1, false, false, 0},
		{"switched off meanwhile", time.Second, true, true, never, true, false, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rej := time.Now().Add(-10 * time.Second)
			begin := time.Now()
			reads := 0
			h := &presetWsHandler{
				logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
				sinkFirstAudioFn: func() (time.Time, time.Time, bool) {
					var audio time.Time
					if c.audio {
						audio = begin
					}
					return rej.Add(c.openedAfter), audio, c.attached
				},
				boxReallyOnSpotifyFn: func() bool { reads++; return reads >= c.playsAtRead },
			}
			if got := h.startsAfterReject(rej, 6, func() bool { return c.standDown }); got != c.want {
				t.Errorf("startsAfterReject = %v, want %v", got, c.want)
			}
			if reads > c.wantReadsMost {
				t.Errorf("%d reads of the speaker, want at most %d", reads, c.wantReadsMost)
			}
			if d := time.Since(begin); d > 2*time.Second {
				t.Errorf("waited %v", d)
			}
		})
	}
}
