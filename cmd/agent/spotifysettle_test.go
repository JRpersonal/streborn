package main

import (
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
)

func TestSettleAfterReject(t *testing.T) {
	oldA, oldP := rejectSettleAudio, rejectSettlePoll
	rejectSettleAudio, rejectSettlePoll = 150*time.Millisecond, 5*time.Millisecond
	t.Cleanup(func() { rejectSettleAudio, rejectSettlePoll = oldA, oldP })

	on := func(source, status string) *boxapi.NowPlaying {
		np := &boxapi.NowPlaying{Source: source, PlayStatus: status}
		if source == "UPNP" {
			np.ContentItem.Location = "http://127.0.0.1:8888/spotify/stream-6.ogg"
		}
		return np
	}
	unnamed := &boxapi.NowPlaying{Source: "UPNP", PlayStatus: "PLAY_STATE"}
	unnamed.ContentItem.Location = "unplayable location"
	play, buf := on("UPNP", "PLAY_STATE"), on("UPNP", "BUFFERING_STATE")
	cases := []struct {
		name        string
		reads       []*boxapi.NowPlaying // nil = unreadable; the last one repeats
		openedAfter time.Duration        // from the refusal
		audioAgo    time.Duration
		detached    bool
		noAudio     bool
		standDown   bool
		rejectAgain bool // a second refusal after the first look
		want        settleResult
		most        int
	}{
		{name: "plays at the next look", reads: []*boxapi.NowPlaying{buf, play}, openedAfter: time.Second, want: settlePlays, most: 2},
		{name: "one look fails", reads: []*boxapi.NowPlaying{nil, play}, openedAfter: time.Second, want: settlePlays, most: 2},
		{name: "no answer until after the wait, but it plays", reads: []*boxapi.NowPlaying{nil, nil, play}, openedAfter: time.Second, audioAgo: time.Second, want: settlePlays, most: 3},
		{name: "plays but names no stream", reads: []*boxapi.NowPlaying{unnamed}, openedAfter: time.Second, want: settlePlays, most: 1},
		{name: "names no stream and got no audio", reads: []*boxapi.NowPlaying{unnamed}, openedAfter: time.Second, noAudio: true, want: settleStuck, most: 1},
		{name: "never answers", reads: []*boxapi.NowPlaying{nil}, openedAfter: time.Second, audioAgo: time.Second, want: settleStuck, most: 3},
		{name: "says it does not play, wait is over", reads: []*boxapi.NowPlaying{buf}, openedAfter: time.Second, audioAgo: time.Second, want: settleStuck, most: 1},
		{name: "never plays", reads: []*boxapi.NowPlaying{buf}, openedAfter: time.Second, want: settleStuck, most: 1000},
		{name: "no audio went out", reads: []*boxapi.NowPlaying{buf}, openedAfter: time.Second, noAudio: true, want: settleStuck, most: 1},
		{name: "stream from before the refusal", reads: []*boxapi.NowPlaying{buf}, openedAfter: -time.Second, want: settleStuck, most: 1},
		{name: "refused again while waiting", reads: []*boxapi.NowPlaying{buf}, openedAfter: time.Second, rejectAgain: true, want: settleStuck, most: 2},
		{name: "no stream", reads: []*boxapi.NowPlaying{buf}, openedAfter: time.Second, detached: true, want: settleStuck, most: 1},
		{name: "newer press or stop", reads: []*boxapi.NowPlaying{buf}, openedAfter: time.Second, standDown: true, want: settleStuck, most: 1},
		{name: "paused meanwhile", reads: []*boxapi.NowPlaying{buf, on("UPNP", "PAUSE_STATE")}, openedAfter: time.Second, want: settleElsewhere, most: 2},
		{name: "back on Bluetooth by itself, no stream yet", reads: []*boxapi.NowPlaying{on("BLUETOOTH", "PLAY_STATE")}, openedAfter: -time.Second, detached: true, want: settleStuck, most: 1},
		{name: "old stream paused, no new one yet", reads: []*boxapi.NowPlaying{on("UPNP", "PAUSE_STATE")}, openedAfter: -time.Second, detached: true, want: settleStuck, most: 1},
		{name: "AUX picked meanwhile", reads: []*boxapi.NowPlaying{buf, on("AUX", "PLAY_STATE")}, openedAfter: time.Second, want: settleElsewhere, most: 2},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			begin := time.Now()
			rej := begin.Add(-10 * time.Second)
			n := 0
			h := &presetWsHandler{logger: slog.New(slog.NewTextHandler(io.Discard, nil)), lastSourceReject: rej}
			h.sinkFirstAudioFn = func() (time.Time, time.Time, bool) {
				audio := begin.Add(-c.audioAgo)
				if c.noAudio {
					audio = time.Time{}
				}
				return rej.Add(c.openedAfter), audio, !c.detached
			}
			h.settleReadFn = func() (*boxapi.NowPlaying, bool) {
				np := c.reads[min(n, len(c.reads)-1)]
				n++
				if c.rejectAgain && n == 2 {
					h.lastSourceReject = time.Now()
				}
				return np, np != nil
			}
			if got := h.settleAfterReject(6, func() bool { return c.standDown }); got != c.want {
				t.Errorf("settleAfterReject = %v, want %v", got, c.want)
			}
			if n > c.most {
				t.Errorf("%d looks at the speaker, want at most %d", n, c.most)
			}
		})
	}
}

// The speaker reports a pause or stop from the app as STR's own command; the
// recall must still see it as the user's.
func TestAppStopStandsTheRecallDown(t *testing.T) {
	press := time.Now()
	h := &presetWsHandler{appStoppedSince: func(at time.Time) bool { return at.Equal(press) }}
	if !h.userStoppedSince(press) {
		t.Error("a stop in the app after the press was not seen")
	}
}
