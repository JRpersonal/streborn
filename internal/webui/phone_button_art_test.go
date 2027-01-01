package webui

import (
	"html"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"unicode/utf16"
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

// jsEscape is one character written as a JavaScript escape; a surrogate pair is
// two of them.
var jsEscape = regexp.MustCompile(`\\u\{[0-9A-Fa-f]+\}|\\u[dD][89abAB][0-9A-Fa-f]{2}\\u[dD][c-fC-F][0-9A-Fa-f]{2}|\\u[0-9A-Fa-f]{4}|\\x[0-9A-Fa-f]{2}`)

// shownText is source text with its JavaScript escapes and HTML entities
// decoded, so a symbol is found however it is written.
func shownText(s string) string {
	s = jsEscape.ReplaceAllStringFunc(s, func(m string) string {
		var units []rune
		for _, h := range regexp.MustCompile(`[0-9A-Fa-f]{2,}`).FindAllString(m, -1) {
			n, err := strconv.ParseUint(h, 16, 32)
			if err != nil {
				return m
			}
			units = append(units, rune(n))
		}
		if len(units) == 2 {
			return string(utf16.DecodeRune(units[0], units[1]))
		}
		return string(units)
	})
	return html.UnescapeString(s)
}

// buttonEmoji finds an emoji or symbol that stands for an action of a button.
var buttonEmoji = regexp.MustCompile(`[\x{1F44D}\x{1F44E}\x{1F50D}\x{1F50E}\x{2764}\x{2665}\x{1F90D}\x{1F5D1}\x{2B50}\x{1F500}\x{1F501}\x{1F502}\x{1F507}-\x{1F50A}\x{23E9}-\x{23FA}\x{2795}\x{2796}\x{2716}\x{2715}]`)

func TestShownTextFindsEveryWayToWriteASymbol(t *testing.T) {
	for _, s := range []string{"👍", `\uD83D\uDC4D`, `\ud83d\udc4d`, `\u{1F44D}`, "&#128077;", "&#x1F44D;", `\u2665`, "&hearts;", "&#9829;", "\u2665\uFE0F"} {
		if !buttonEmoji.MatchString(shownText(s)) {
			t.Errorf("%s is not seen as a symbol", s)
		}
	}
}

// An emoji for one of these actions may stand only in the texts ssArtText
// draws and in ssArtText itself. Anywhere else it would show as the phone's own
// coloured picture. The heart in "Made with" and on the GitHub Sponsors link is
// no button of STR's.
func TestPhoneHasNoEmojiForAButton(t *testing.T) {
	page := regexp.MustCompile(`(?s)/\*.*?\*/|<!--.*?-->`).ReplaceAllString(indexHTML, "")
	for _, fn := range []string{"function ssArtText(", "function ssSwitchText("} {
		body := phoneFn(t, fn)
		if !strings.Contains(page, body) {
			t.Fatalf("%s holds a comment block, so it is not left out below", fn)
		}
		page = strings.Replace(page, body, "", 1)
	}
	for _, ok := range []string{`id="lblMadeWith">Made with &#9829;`, `rel="noopener">&#9829; GitHub</a>`} {
		if strings.Count(page, ok) != 1 {
			t.Errorf("want %q once in the page", ok)
		}
		page = strings.Replace(page, ok, "", 1)
	}
	allowed := regexp.MustCompile(`\b(?:ssNowShow|ssHowto|ssHowtoOld|madeWith):(?:"(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*')`)
	for _, line := range strings.Split(page, "\n") {
		code := strings.TrimSpace(line)
		if strings.HasPrefix(code, "//") {
			continue
		}
		code = allowed.ReplaceAllString(code, "")
		if i := strings.Index(code, " // "); i >= 0 {
			code = code[:i]
		}
		code = shownText(code)
		if m := buttonEmoji.FindStringIndex(code); m != nil {
			t.Errorf("an emoji stands for a button again, use the button's drawing: ...%s", code[max(0, m[0]-60):m[1]])
		}
	}
}

// One action, one symbol: a cross on a button closes, dismisses or takes a
// speaker out of a group. Whatever removes a saved entry shows TRASH_ICON.
func TestPhoneCrossOnlyClosesOrLeavesAGroup(t *testing.T) {
	cross := regexp.MustCompile(`>\x{00D7}</|["']\x{00D7}["']`)
	want := map[string]int{`class="ab-close"`: 2, `class="rh-x"`: 1, "leavebtn": 2, "x.textContent": 1}
	got := map[string]int{}
	for _, line := range strings.Split(indexHTML, "\n") {
		// "2×" on the switch of the second row of keys is a number, not a cross.
		if !cross.MatchString(shownText(line)) || strings.Contains(line, "textContent = row + ") {
			continue
		}
		known := false
		for k := range want {
			if strings.Contains(line, k) {
				got[k]++
				known = true
			}
		}
		if !known {
			t.Errorf("a new cross on the phone page; if it removes a saved entry it needs TRASH_ICON: %.160s", strings.TrimSpace(line))
		}
	}
	for k, n := range want {
		if got[k] != n {
			t.Errorf("%s: %d crosses, want %d", k, got[k], n)
		}
	}
	if !strings.Contains(phoneFn(t, "function paintKeyNotes("), "key-note-dismiss") {
		t.Error("the cross that dismisses a key's note is gone; move this test with it")
	}
}
