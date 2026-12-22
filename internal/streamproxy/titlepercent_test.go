package streamproxy

import (
	"io"
	"log/slog"
	"testing"
)

// Radio Vest (stream.lokalradio.nrw) sends its "Du hörst: " prefix
// URL-encoded in front of an unencoded song, and the speaker printed the
// escapes. Exactly what the station sent, taken from the stream.
func TestSetTitleDecodesPercentEncodedRadioVestTitles(t *testing.T) {
	s := &Server{logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	cases := map[string]string{
		"Du%20h%C3%B6rst%3A%20MICHAEL SCHULTE - COVER YOU":             "Du hörst: MICHAEL SCHULTE - COVER YOU",
		"Du%20h%C3%B6rst%3A%20Wir Spielen Die Hits. - Radio Vest":      "Du hörst: Wir Spielen Die Hits. - Radio Vest",
		"Du%20h%C3%B6rst%3A%20S-CONNECTION - IT MAY BE WINTER OUTSIDE": "Du hörst: S-CONNECTION - IT MAY BE WINTER OUTSIDE",
	}
	for in, want := range cases {
		s.setTitle("http://192.0.2.1/radiovest", in)
		if got := s.CurrentTitle(); got != want {
			t.Errorf("setTitle(%q): got %q, want %q", in, got, want)
		}
	}
}

// A title is decoded only when every '%' in it opens a %XX escape and the
// result is valid UTF-8 with no control character. Anything else is a real
// percent sign or something that is not percent-encoding, and stays as sent.
func TestUnescapePercentTitle(t *testing.T) {
	cases := []struct {
		name, in, want string
	}{
		{"radio vest song", "Du%20h%C3%B6rst%3A%20MICHAEL SCHULTE - COVER YOU", "Du hörst: MICHAEL SCHULTE - COVER YOU"},
		{"radio vest jingle", "Du%20h%C3%B6rst%3A%20Wir Spielen Die Hits. - Radio Vest", "Du hörst: Wir Spielen Die Hits. - Radio Vest"},
		{"lower-case hex", "Caf%c3%a9 del Mar - Energy", "Café del Mar - Energy"},
		{"no percent at all", "Queen - Under Pressure", "Queen - Under Pressure"},
		{"literal 100% Hits", "100% Hits - Radio", "100% Hits - Radio"},
		{"trailing percent", "Turn it up 50%", "Turn it up 50%"},
		{"percent then one hex digit", "Mix 5%A", "Mix 5%A"},
		{"percent not followed by hex", "Save 20%OFF - Ad", "Save 20%OFF - Ad"},
		{"real percent beside an escape", "100% Hits%20Radio", "100% Hits%20Radio"},
		{"invalid UTF-8 after decoding", "F%FCrstenfeld - Song", "F%FCrstenfeld - Song"},
		{"lone continuation byte", "Track %AB", "Track %AB"},
		{"control character after decoding", "Line%0ABreak", "Line%0ABreak"},
		{"NUL after decoding", "Song%00", "Song%00"},
		{"plus is not a space", "Rock%20+%20Pop", "Rock + Pop"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := unescapePercentTitle(c.in); got != c.want {
				t.Errorf("unescapePercentTitle(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

// The literal-percent and invalid-UTF-8 cases also hold through the full
// setTitle path, where the charset and entity decoding run as well.
func TestSetTitleLeavesNonPercentEncodedTitlesAlone(t *testing.T) {
	s := &Server{logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	for _, in := range []string{
		"100% Hits - Radio",
		"Turn it up 50%",
		"Save 20%OFF - Ad",
		"F%FCrstenfeld - Song",
	} {
		s.setTitle("http://192.0.2.1/stream", in)
		if got := s.CurrentTitle(); got != in {
			t.Errorf("setTitle(%q): got %q, want it unchanged", in, got)
		}
	}
}
