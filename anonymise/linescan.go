package anonymise

import (
	"regexp"
	"strings"
)

// lineRegexp is a regular expression that only runs on the lines that can
// match it.
//
// Go's engine reads every byte of a text through every pattern, and a
// diagnostic file is 300 KB of log that some fifty patterns go over. The
// speaker has one slow core: on a SoundTouch 20 that was playing, the masking
// alone took more than two minutes, at full load (#2962). Almost no line holds
// anything to mask, and which ones cannot is cheap to tell: every match of a
// pattern contains one of a few fixed words.
//
// The result is the same as the pattern's own over the whole text. That holds
// because a run starts at the beginning of a line and covers every line a match
// starting there can reach:
//
//   - words: every match contains one of them, and no part of the pattern in
//     front of it matches a line break. See anyHex for the shapes in them.
//   - breaks: how many parts of the pattern can match a line break. Each of
//     them is either a single character or a run of white space, so a match
//     gets past at most that many lines that are not blank.
//   - no `^` without (?m), which would match at the start of a run.
//
// linescan_test.go proves all of it from the parsed pattern, and compares both
// ways over generated text.
type lineRegexp struct {
	re     *regexp.Regexp
	words  []string
	fold   bool
	breaks int
	first  [256]bool // bytes a word can start with
}

// In a word these stand for any hex digit, a colon or dash, and any digit, for
// what has a shape rather than a fixed text.
const (
	anyHex   = "\x01"
	anySep   = "\x02"
	anyDigit = "\x03"
)

// scanAll makes every lineRegexp read the whole text; the tests compare with it.
var scanAll bool

// byLine compiles expr for the lines holding one of words, which are separated
// by "|" and lower case when the pattern ignores case. They are one string
// because a slice for each pattern takes 4 KB of code on the speaker.
func byLine(expr string, breaks int, words string) *lineRegexp {
	r := &lineRegexp{re: regexp.MustCompile(expr), words: strings.Split(words, "|"), breaks: breaks}
	r.fold = strings.HasPrefix(expr, "(?i")
	for _, w := range r.words {
		for c := range r.first {
			r.first[c] = r.first[c] || r.same(byte(c), w[0])
		}
	}
	return r
}

// same reports whether the byte c of a text fits the byte w of a word.
func (r *lineRegexp) same(c, w byte) bool {
	switch w {
	case anySep[0]:
		return c == ':' || c == '-'
	case anyDigit[0], anyHex[0]:
		return c >= '0' && c <= '9' || w == anyHex[0] && c|0x20 >= 'a' && c|0x20 <= 'f'
	}
	return c == w || r.fold && w >= 'a' && c|0x20 == w
}

// hit reports whether a word starts at s[i].
func (r *lineRegexp) hit(s string, i int) bool {
	if !r.first[s[i]] {
		return false
	}
	for _, w := range r.words {
		// Most words are out at one of the first two letters. The bit is the case.
		if w[0] > anyDigit[0] && ((s[i]^w[0])&^0x20 != 0 || len(w) > 1 && i+1 < len(s) && (s[i+1]^w[1])&^0x20 != 0) {
			continue
		}
		n := 0
		for n < len(w) && i+n < len(s) && r.same(s[i+n], w[n]) {
			n++
		}
		if n == len(w) {
			return true
		}
	}
	return false
}

// next returns the first run of lines at or after from that can hold a match,
// or -1. from is the start of a line.
func (r *lineRegexp) next(s string, from int) (start, end int) {
	i := from
	for i < len(s) && (!r.first[s[i]] || !r.hit(s, i)) {
		i++
	}
	if i == len(s) {
		return -1, -1
	}
	start = from + strings.LastIndexByte(s[from:i], '\n') + 1
	left, blank := r.breaks, true
	for ; i < len(s); i++ {
		switch {
		case s[i] == '\n':
			if !blank {
				left--
			}
			if left < 0 {
				return start, i + 1
			}
			blank = true
		case r.hit(s, i):
			left, blank = r.breaks, false // a match can start here as well
		case strings.IndexByte(" \t\r\f", s[i]) < 0:
			blank = false
		}
	}
	return start, i
}

// runs calls f with every run of lines that can hold a match, until f says to
// stop. Two letters outside ASCII equal an s and a k when case is ignored,
// which hit does not look for, so a text with one is read as one piece.
func (r *lineRegexp) runs(s string, f func(start, end int) bool) {
	if scanAll || r.fold && (strings.Contains(s, "\u017f") || strings.Contains(s, "\u212a")) {
		f(0, len(s))
		return
	}
	for start, end := r.next(s, 0); start >= 0 && f(start, end); {
		start, end = r.next(s, end)
	}
}

// The methods below are kept out of their callers: inlined, their closures
// would be on the speaker once per caller.

// ReplaceAllStringFunc is regexp's.
//
//go:noinline
func (r *lineRegexp) ReplaceAllStringFunc(s string, f func(string) string) string {
	return r.rewrite(s, func(t string) string { return r.re.ReplaceAllStringFunc(t, f) })
}

// ReplaceAllString is regexp's.
//
//go:noinline
func (r *lineRegexp) ReplaceAllString(s, tmpl string) string {
	return r.rewrite(s, func(t string) string { return r.re.ReplaceAllString(t, tmpl) })
}

func (r *lineRegexp) rewrite(s string, f func(string) string) string {
	var b strings.Builder
	prev := 0
	r.runs(s, func(start, end int) bool {
		b.WriteString(s[prev:start])
		b.WriteString(f(s[start:end]))
		prev = end
		return true
	})
	if prev == 0 {
		return s
	}
	b.WriteString(s[prev:])
	return b.String()
}

// MatchString is regexp's.
//
//go:noinline
func (r *lineRegexp) MatchString(s string) (found bool) {
	r.runs(s, func(start, end int) bool {
		found = r.re.MatchString(s[start:end])
		return !found
	})
	return found
}

// findAll is regexp's FindAllStringSubmatchIndex without a limit.
//
//go:noinline
func (r *lineRegexp) findAll(s string) (out [][]int) {
	r.runs(s, func(start, end int) bool {
		for _, m := range r.re.FindAllStringSubmatchIndex(s[start:end], -1) {
			for i := range m {
				if m[i] >= 0 {
					m[i] += start
				}
			}
			out = append(out, m)
		}
		return true
	})
	return out
}

// FindStringSubmatch is regexp's, for the text of one match.
func (r *lineRegexp) FindStringSubmatch(s string) []string { return r.re.FindStringSubmatch(s) }
