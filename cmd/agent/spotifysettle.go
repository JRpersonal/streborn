package main

import "time"

// A Spotify key makes the speaker refuse its own copy of the key (1036) before
// it opens STR's stream. With a switch of the Spotify account the audio starts
// some ten seconds after that refusal, and the verify then read the speaker
// once: caught between buffering and playing, a stream that was running was
// started again and the music broke off for two seconds (live Portable,
// 2026-12-29).
var (
	// rejectSettleAudio is how long after the first audio a speaker that is
	// not playing yet may still be filling its buffer.
	rejectSettleAudio = 7 * time.Second
	// rejectSettleMax bounds the wait when no audio has gone out yet.
	rejectSettleMax  = 5 * time.Second
	rejectSettlePoll = time.Second
)

// startsAfterReject waits for a speaker that opened the stream AFTER it refused
// one at rej, and reports whether it plays. A refusal the speaker did not get
// past (no stream, or the one from before it) is not waited for: false at once.
func (h *presetWsHandler) startsAfterReject(rej time.Time, slot int, standDown func() bool) bool {
	begin := time.Now()
	for {
		opened, audio, attached := h.sinkFirstAudio()
		if !attached || !opened.After(rej) {
			return false
		}
		if h.boxReallyOnSpotify() {
			h.logger.Info("spotify recall: the speaker plays, its refusal came before it opened the stream", "slot", slot,
				"refusedBeforeOpenMs", opened.Sub(rej).Milliseconds(), "waitedMs", time.Since(begin).Milliseconds())
			return true
		}
		waited := time.Since(begin) >= rejectSettleMax
		if !audio.IsZero() {
			waited = time.Since(audio) >= rejectSettleAudio
		}
		if waited || time.Since(begin) >= rejectSettleAudio || standDown() {
			return false
		}
		time.Sleep(rejectSettlePoll)
	}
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

func (h *presetWsHandler) boxReallyOnSpotify() bool {
	if h.boxReallyOnSpotifyFn != nil {
		return h.boxReallyOnSpotifyFn()
	}
	return boxReallyPlayingSpotify(h.boxHost)
}
