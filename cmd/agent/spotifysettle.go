package main

import (
	"time"

	"github.com/JRpersonal/streborn/internal/boxapi"
)

// A Spotify key makes the speaker refuse its own copy of the key (1036) before
// it opens STR's stream. With a switch of the Spotify account the audio starts
// some ten seconds after that refusal, and the verify then read the speaker
// once: caught between buffering and playing, a stream that was running was
// started again and the music broke off for two seconds (live Portable,
// 2026-12-29).
var (
	// rejectSettleAudio is how long after its first audio a stream may still
	// be filling the speaker's buffer.
	rejectSettleAudio = 7 * time.Second
	rejectSettlePoll  = time.Second
)

// rejectSettleUnread is how many looks in a row may go unanswered before the
// speaker counts as stuck. A busy speaker sometimes answers nothing for
// seconds while it plays (live Portable, 2026-12-30), and that used to restart
// its music.
const rejectSettleUnread = 3

type settleResult int

const (
	settleStuck     settleResult = iota // the verify repairs it, as ever
	settlePlays                         // it plays
	settleElsewhere                     // paused, or on a source somebody picked
)

// settleAfterReject gives a speaker that refused the key until
// rejectSettleAudio after the first audio of the stream it opened since. No
// audio, no stream, or a stream from before the newest refusal: not waited for.
func (h *presetWsHandler) settleAfterReject(slot int, standDown func() bool) settleResult {
	begin := time.Now()
	unread := 0
	for {
		noteRecallActivity() // the forced preset re-sync keeps waiting
		np, read := h.settleRead()
		if read {
			unread = 0
		} else {
			unread++
		}
		opened, audio, attached := h.sinkFirstAudio()
		// Without a stream since the refusal the press has not reached the
		// speaker yet, and its firmware may have gone back to the old source
		// by itself (firstpressrescue.go): that is for the verify to repair.
		since := opened.After(h.lastSourceRejectTime())
		switch {
		case read && (np.ReallySpotify() || attached && !audio.IsZero() && since && playsUnnamed(np)):
			h.logger.Info("spotify recall: the speaker plays, its refusal was older than the stream", "slot", slot,
				"waitedMs", time.Since(begin).Milliseconds())
			return settlePlays
		case since && read && (np.OnSpotifyStream() && np.IsPaused() || pickedSource(np.Source)):
			return settleElsewhere
		}
		late := time.Since(audio) >= rejectSettleAudio && (read || unread >= rejectSettleUnread)
		if !attached || audio.IsZero() || !since || late || standDown() {
			state := "no answer"
			if read {
				state = np.Source + " " + np.Status()
			}
			h.logger.Info("spotify recall: the speaker does not play after its refusal", "slot", slot, "speaker", state,
				"attached", attached, "audio", !audio.IsZero(), "newStream", since, "waitedMs", time.Since(begin).Milliseconds())
			return settleStuck
		}
		time.Sleep(rejectSettlePoll)
	}
}

// playsUnnamed reports a speaker that plays a stream it does not name: right
// after a refusal it can answer PLAY_STATE with the location "unplayable
// location" for seconds while STR's stream is what it plays (live Portable,
// 2026-12-30). The caller checks that it holds STR's stream.
func playsUnnamed(np *boxapi.NowPlaying) bool {
	return np.Source == "UPNP" && np.Location() == "unplayable location" && np.Status() == "PLAY_STATE"
}

// pickedSource reports a source the speaker is on because somebody picked it,
// once the press has opened a stream.
func pickedSource(source string) bool {
	switch source {
	case "AUX", "BLUETOOTH", "AIRPLAY", "PRODUCT", "LOCAL":
		return true
	}
	return false
}

func (h *presetWsHandler) sinkFirstAudio() (opened, audio time.Time, attached bool) {
	if h.sinkFirstAudioFn != nil {
		return h.sinkFirstAudioFn()
	}
	if h.spotify == nil {
		return time.Time{}, time.Time{}, false
	}
	return h.spotify.SinkFirstAudio()
}

func (h *presetWsHandler) settleRead() (*boxapi.NowPlaying, bool) {
	if h.settleReadFn != nil {
		return h.settleReadFn()
	}
	return fetchNowPlaying(h.boxHost)
}
