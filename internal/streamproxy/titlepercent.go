// titlepercent.go: StreamTitles a station sends URL-encoded.

package streamproxy

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// unescapePercentTitle decodes a StreamTitle the station sent percent-encoded.
// Radio Vest and the other NRW Lokalradio stations behind stream.lokalradio.nrw
// send "Du%20h%C3%B6rst%3A%20MICHAEL SCHULTE - COVER YOU": the "Du hörst: "
// prefix is URL-encoded, the song behind it is not, and the speaker printed
// the escapes as they came.
//
// The title is decoded only when it is clearly percent-encoded, so a real
// title with a percent sign in it stays as it is:
//   - every '%' in it opens a %XX escape with two hex digits ("100% Hits" and
//     "50%" have a '%' that opens none and are left alone),
//   - the decoded bytes are valid UTF-8 (a Latin-1 %F6 or a stray %AB is not),
//   - and the decoded text holds no control character (%00, %0A).
//
// '+' is not read as a space: the stations that do this encode spaces as %20,
// and a '+' in a title is far more often a real plus ("Rock + Pop").
func unescapePercentTitle(title string) string {
	if !strings.Contains(title, "%") {
		return title
	}
	var b strings.Builder
	b.Grow(len(title))
	for i := 0; i < len(title); i++ {
		c := title[i]
		if c != '%' {
			b.WriteByte(c)
			continue
		}
		if i+2 >= len(title) || !isHexDigit(title[i+1]) || !isHexDigit(title[i+2]) {
			return title
		}
		b.WriteByte(hexValue(title[i+1])<<4 | hexValue(title[i+2]))
		i += 2
	}
	out := b.String()
	if !utf8.ValidString(out) {
		return title
	}
	for _, r := range out {
		if unicode.IsControl(r) {
			return title
		}
	}
	return out
}

func isHexDigit(c byte) bool {
	return ('0' <= c && c <= '9') || ('a' <= c && c <= 'f') || ('A' <= c && c <= 'F')
}

func hexValue(c byte) byte {
	switch {
	case c >= 'a':
		return c - 'a' + 10
	case c >= 'A':
		return c - 'A' + 10
	default:
		return c - '0'
	}
}
