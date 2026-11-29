package webui

import (
	"strings"
	"testing"
)

// Discussion #2158: the desktop app shows what a Spotify stream really
// carries ("308 kbit/s") and the phone page did not. The engine measures it
// and reports it in the /spotify/info answer the page reads for the song
// anyway, so the page keeps the number from that answer and shows it at the
// end of the clock row, only while STR's engine is the one playing.
func TestPhoneRemoteShowsTheSpotifyStreamBitrate(t *testing.T) {
	page := strings.ReplaceAll(indexHTML, "\r\n", "\n")
	for _, want := range []string{
		// Its own place in the clock row, empty and hidden until there is one.
		`<span class="tt tq" id="trackKbps" hidden></span>`,
		// Kept from the answer the page already reads, no poll of its own.
		"spKbps = (info && info.bitrate > 0) ? Math.round(info.bitrate) : 0;",
		// Never under a radio station, the speaker's own Spotify or a pause.
		"tp.kbps = (playing && onStrSpotify) ? spKbps : 0;",
		"kb.hidden = !(tp.kbps > 0);",
		"kb.textContent = tp.kbps > 0 ? tp.kbps + ' kbit/s' : '';",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the phone page lost a part of the Spotify bitrate: %q", want)
		}
	}
	// The engine is asked for the song before the bitrate is taken over, so
	// the number belongs to this status tick and not to the one before.
	song := strings.Index(page, "song = await engineSong();")
	take := strings.Index(page, "tp.kbps = (playing && onStrSpotify) ? spKbps : 0;")
	if song < 0 || take < song {
		t.Errorf("the bitrate is taken over before the engine was asked (engineSong at %d, takeover at %d)", song, take)
	}
}
