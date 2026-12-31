package webui

import (
	"regexp"
	"strings"
	"testing"
)

// Discussion #2796: a symbol that stands for an action looks the same on its
// button and in a text that names it. The translations carry a plain symbol as
// the place for the drawing, and ssArtText puts the button's own drawing there.
func TestPhoneTextsShowTheButtonsOwnArt(t *testing.T) {
	art := phoneFn(t, "function ssArtText(")
	esc, rep := strings.Index(art, "escapeHtml(text || '')"), strings.Index(art, ".replace(")
	if esc < 0 || rep < esc {
		t.Error("ssArtText must escape the text before it puts a drawing into it")
	}
	for _, want := range []string{"SS_THUMB", "SS_HEART", "SS_FIND", `class="vh"`} {
		if !strings.Contains(art, want) {
			t.Errorf("ssArtText lost %q", want)
		}
	}
	if !strings.Contains(phoneFn(t, "function ssSwitchText("), "el.innerHTML = ssArtText(T.ssNowShow, {") {
		t.Error("the switch's text no longer shows the buttons' drawings")
	}
	howto := phoneFn(t, "function ssHowtoHTML(")
	for _, k := range []string{"T.ssHowto)", "T.ssHowtoOld)"} {
		if !strings.Contains(howto, "ssArtText("+k) {
			t.Errorf("ssArtText(%s is gone from the how-to", k)
		}
	}

	// One source per drawing: its path is in the page once.
	for name, path := range map[string]string{"thumb": "M7 10.5l4.1-7.3", "heart": "M12 20.5S3.5 15.6", "magnifier of the Spotify search": `x1="16.5" y1="16.5" x2="21"`} {
		if n := strings.Count(indexHTML, path); n != 1 {
			t.Errorf("the %s is drawn %d times in the page, want one shared drawing", name, n)
		}
	}
}

// An emoji for one of these actions may stand only in the texts ssArtText
// draws. Anywhere else it would show as the phone's own coloured picture.
func TestPhoneHasNoEmojiForAButton(t *testing.T) {
	drawn := map[string]bool{"ssNowShow": true, "ssHowto": true, "ssHowtoOld": true}
	str := regexp.MustCompile(`(\w+):"((?:[^"\\]|\\.)*)"`)
	action := regexp.MustCompile(`[\x{1F44D}\x{1F44E}\x{1F50D}\x{1F50E}\x{2764}\x{1F90D}\x{1F5D1}\x{2B50}\x{1F500}\x{1F501}\x{1F502}\x{1F507}-\x{1F50A}\x{23E9}-\x{23FA}\x{2795}\x{2796}\x{2716}\x{2715}]`)
	comment := regexp.MustCompile(`(?s)/\*.*?\*/|<!--.*?-->`)
	page := comment.ReplaceAllString(indexHTML, "")
	for _, line := range strings.Split(page, "\n") {
		code := strings.TrimSpace(line)
		if strings.HasPrefix(code, "//") {
			continue
		}
		code = str.ReplaceAllStringFunc(code, func(m string) string {
			if drawn[m[:strings.IndexByte(m, ':')]] {
				return ""
			}
			return m
		})
		if i := strings.Index(code, " // "); i >= 0 {
			code = code[:i]
		}
		if m := action.FindStringIndex(code); m != nil {
			t.Errorf("an emoji stands for a button again, use the button's drawing: ...%s", code[max(0, m[0]-60):m[1]])
		}
	}
}
