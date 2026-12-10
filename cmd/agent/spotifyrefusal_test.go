package main

import "testing"

// #2451: a Spotify key that ran out of retries counts toward the restart hint
// only when the speaker refused it (1036) and Spotify did not refuse the key.
func TestSpotifyRecallRefusedBySpeaker(t *testing.T) {
	cases := []struct {
		name                       string
		boxRejected, engineRefused bool
		want                       bool
	}{
		{"speaker answered 1036, engine fine", true, false, true},
		{"speaker answered 1036, Spotify refused the key", true, true, false},
		{"no 1036: cause unknown, no restart advice", false, false, false},
		{"no 1036 and Spotify refused", false, true, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := spotifyRecallRefusedBySpeaker(c.boxRejected, c.engineRefused); got != c.want {
				t.Fatalf("spotifyRecallRefusedBySpeaker = %v, want %v", got, c.want)
			}
		})
	}
}
