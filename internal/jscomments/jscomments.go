// Package jscomments empties the comment lines in the scripts and the style
// sheets of an HTML page.
//
// The agent embeds the phone remote gzip-compressed, and a seventh of those
// bytes were source comments, on speakers with 27 MB of NAND. Only the page
// generator (internal/webui/gen_phonepage.go) and tests import this package.
//
// It touches nothing but lines that hold a comment and nothing else: a //
// comment, or a /* */ comment that starts its first line and ends its last. The
// lines stay, empty: automatic semicolon insertion sees the same line breaks,
// and an error report names the same line as in the source. To know such a line
// from one inside a template string, it reads the script token by token. The
// one thing that needs a full parser, whether a slash starts a regular
// expression or divides, is decided by the token before it. After a closing
// parenthesis that token does not tell (if (a) /b/.test(c) against (a) / b), so
// a slash there with another one behind it on the line is refused, unless a
// space follows it, which nobody writes at the start of a regular expression.
// The HTML-like comments <!-- and --> are refused too. The frontend test phonepagecomments.test.js checks the
// real page with a real parser as well.
//
// A style sheet needs less: only strings and unquoted url() can hold a comment
// opener that opens none.
package jscomments

import (
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

var (
	// blockOpen matches the tag of a script or a style sheet, or a whole HTML
	// comment, so that a tag inside one is not taken for the real thing.
	blockOpen = regexp.MustCompile(`(?is)<!--.*?-->|<(script|style)\b[^>]*>`)
	scriptEnd = regexp.MustCompile(`(?i)</script`)
	styleEnd  = regexp.MustCompile(`(?i)</style`)
	// otherType matches the tag of a script that is not run as JavaScript, or of
	// a style sheet that may not be CSS.
	otherType  = regexp.MustCompile(`(?i)\btype\s*=`)
	javaScript = regexp.MustCompile(`(?i)\btype\s*=\s*["']?(module|text/javascript|application/javascript)\b`)
	// keep matches a comment that has to stay: a licence or attribution, or a
	// directive to a tool (//# sourceURL, //! and /*! by convention).
	keep = regexp.MustCompile(`(?i)licen[cs]e|copyright|©|\(c\) \d{4}|SPDX|@preserve|attribution|based on|(?-i:\bMIT\b|\bBSD\b|\bApache\b)|^\s*(//[#@!]|/\*!)`)
)

// StripPage returns page with the comment lines of its scripts and style sheets
// emptied. A run of comment lines with a licence, an attribution or a tool
// directive in it stays whole.
func StripPage(page []byte) ([]byte, error) {
	out := make([]byte, 0, len(page))
	for {
		tag := blockOpen.FindSubmatchIndex(page)
		if tag == nil {
			return append(out, page...), nil
		}
		out = append(out, page[:tag[1]]...)
		if tag[2] < 0 { // an HTML comment
			page = page[tag[1]:]
			continue
		}
		open := page[tag[0]:tag[1]]
		name := strings.ToLower(string(page[tag[2]:tag[3]]))
		endTag, find, strip := scriptEnd, commentLines, !otherType.Match(open) || javaScript.Match(open)
		if name == "style" {
			endTag, find, strip = styleEnd, cssCommentLines, !otherType.Match(open)
		}
		page = page[tag[1]:]
		end := endTag.FindIndex(page)
		if end == nil {
			return nil, fmt.Errorf("a <%s> without an end tag", name)
		}
		body := page[:end[0]]
		if strip {
			lines, err := find(body)
			if err != nil {
				return nil, fmt.Errorf("<%s>: %w", name, err)
			}
			body = empty(body, lines)
		}
		out = append(out, body...)
		page = page[end[0]:]
	}
}

// span is the text of one comment line, indentation included, line break not.
// A comment over several lines is as many spans.
type span struct{ from, to int }

// empty returns src without the text of the given comment lines, except for the
// runs that have to stay.
func empty(src []byte, lines []span) []byte {
	out := make([]byte, 0, len(src))
	pos := 0
	for i := 0; i < len(lines); {
		// A run is comment lines with only a line break between them.
		end := i + 1
		for end < len(lines) && len(bytes.TrimSpace(src[lines[end-1].to:lines[end].from])) == 0 &&
			bytes.Count(src[lines[end-1].to:lines[end].from], []byte("\n")) == 1 {
			end++
		}
		run := lines[i:end]
		if !slices.ContainsFunc(run, func(s span) bool { return keep.Match(src[s.from:s.to]) }) {
			for _, s := range run {
				out = append(out, src[pos:s.from]...)
				pos = s.to
			}
		}
		i = end
	}
	return append(out, src[pos:]...)
}

// ownLines returns the lines of the /* */ comment src[from:to], nil when it
// shares its first or its last line with anything but white space.
func ownLines(src []byte, from, to int) []span {
	lineFrom := bytes.LastIndexByte(src[:from], '\n') + 1
	lineTo := len(src)
	if n := bytes.IndexByte(src[to:], '\n'); n >= 0 {
		lineTo = to + n
	}
	if len(bytes.Trim(src[lineFrom:from], " \t")) != 0 || len(bytes.Trim(src[to:lineTo], " \t\r")) != 0 {
		return nil
	}
	var out []span
	for lineFrom <= lineTo {
		end := lineTo
		if n := bytes.IndexByte(src[lineFrom:lineTo], '\n'); n >= 0 {
			end = lineFrom + n
		}
		text := end
		if text > lineFrom && src[text-1] == '\r' {
			text--
		}
		out = append(out, span{lineFrom, text})
		lineFrom = end + 1
	}
	return out
}

// cssCommentLines finds the comment lines of a style sheet.
func cssCommentLines(src []byte) ([]span, error) {
	l := &lexer{src: src}
	var out []span
	for l.i < len(src) {
		var err error
		switch c := src[l.i]; {
		case l.at("/*"):
			from := l.i
			if err = l.skipTo("*/"); err == nil {
				out = append(out, ownLines(src, from, l.i)...)
			}
		case c == '"' || c == '\'':
			err = l.skipString(c)
		case c == '\\':
			l.i += 2
		case c == '(' && l.i >= 3 && bytes.EqualFold(src[l.i-3:l.i], []byte("url")):
			// An unquoted address runs to the parenthesis; a quoted one is
			// a string like any other.
			l.i++
			if arg := bytes.TrimLeft(src[l.i:], " \t\r\n"); len(arg) > 0 && arg[0] != '"' && arg[0] != '\'' {
				n := bytes.IndexByte(src[l.i:], ')')
				if n < 0 {
					err = l.unfinished("url()", l.i)
				} else {
					l.i += n
				}
			}
		default:
			l.i++
		}
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// lexer walks over a script. It knows just enough of the language to tell code
// from strings, templates, regular expressions and block comments.
type lexer struct {
	src []byte
	i   int
	// last is the last byte of code that was no space, word the identifier or
	// keyword it ends, "" when it ends none.
	last byte
	word string
	// templates holds, for each template string whose ${ } is being read, the
	// number of braces open inside it.
	templates []int
}

func commentLines(src []byte) ([]span, error) {
	l := &lexer{src: src}
	var out []span
	lineStart := true
	for l.i < len(src) {
		if lineStart {
			lineStart = false
			from := l.i
			for l.i < len(src) && (src[l.i] == ' ' || src[l.i] == '\t') {
				l.i++
			}
			if l.at("//") {
				l.skipLine()
				to := l.i
				if to > from && src[to-1] == '\r' {
					to--
				}
				// A lone CR and U+2028/2029 end a comment too, so what follows
				// one of them is code.
				if !bytes.ContainsAny(src[from:to], "\r\u2028\u2029") {
					out = append(out, span{from, to})
				}
				continue
			}
			if l.i >= len(src) {
				break
			}
		}
		c := src[l.i]
		var err error
		switch {
		case l.at("<!--"), l.at("-->") && l.firstOnLine():
			err = l.refused("an HTML-like comment", l.i)
		case c == '\n':
			l.i++
			lineStart = true
		case c == ' ' || c == '\t' || c == '\r':
			l.i++
		case l.at("//"):
			l.skipLine()
		case l.at("/*"):
			from := l.i
			if err = l.skipTo("*/"); err == nil {
				out = append(out, ownLines(src, from, l.i)...)
			}
		case c == '"' || c == '\'':
			err = l.skipString(c)
		case c == '`':
			l.i++
			err = l.skipTemplate()
		case c == '/' && l.last == ')' && !l.at("/ ") && l.regexEnd() > 0:
			err = l.refused("a slash after ) that may divide or start a regular expression (write a division with a space after the slash)", l.i)
		case c == '/' && l.regexCanStart():
			l.skipRegex()
		case isWord(c):
			from := l.i
			for l.i < len(src) && isWord(src[l.i]) {
				l.i++
			}
			afterDot := l.last == '.'
			l.last, l.word = src[l.i-1], string(src[from:l.i])
			if afterDot {
				l.word = "." + l.word // a property, never a keyword
			}
		case c == '}' && len(l.templates) > 0 && l.templates[len(l.templates)-1] == 0:
			l.templates = l.templates[:len(l.templates)-1]
			l.i++
			err = l.skipTemplate()
		default:
			if n := len(l.templates); n > 0 {
				switch c {
				case '{':
					l.templates[n-1]++
				case '}':
					l.templates[n-1]--
				}
			}
			l.last, l.word = c, ""
			l.i++
		}
		if err != nil {
			return nil, err
		}
	}
	if len(l.templates) > 0 {
		return nil, errors.New("the script ends inside a template string")
	}
	return out, nil
}

func (l *lexer) at(s string) bool { return bytes.HasPrefix(l.src[l.i:], []byte(s)) }

// skipLine moves to the next line break.
func (l *lexer) skipLine() {
	if n := bytes.IndexByte(l.src[l.i:], '\n'); n >= 0 {
		l.i += n
		return
	}
	l.i = len(l.src)
}

func (l *lexer) skipTo(end string) error {
	n := bytes.Index(l.src[l.i+2:], []byte(end))
	if n < 0 {
		return l.unfinished("block comment", l.i)
	}
	l.i += 2 + n + len(end)
	return nil
}

func (l *lexer) unfinished(what string, from int) error {
	return fmt.Errorf("unfinished %s in line %d", what, 1+bytes.Count(l.src[:from], []byte("\n")))
}

func (l *lexer) refused(what string, at int) error {
	return fmt.Errorf("%s in line %d", what, 1+bytes.Count(l.src[:at], []byte("\n")))
}

// firstOnLine reports whether only white space comes before this on its line.
func (l *lexer) firstOnLine() bool {
	from := bytes.LastIndexByte(l.src[:l.i], '\n') + 1
	return len(bytes.TrimSpace(l.src[from:l.i])) == 0
}

func (l *lexer) skipString(quote byte) error {
	from := l.i
	for l.i++; l.i < len(l.src); l.i++ {
		switch l.src[l.i] {
		case '\\':
			l.i++
			if l.i+1 < len(l.src) && l.src[l.i] == '\r' && l.src[l.i+1] == '\n' {
				l.i++
			}
		case '\n':
			return l.unfinished("string", from)
		case quote:
			l.i++
			l.last, l.word = quote, ""
			return nil
		}
	}
	return l.unfinished("string", from)
}

// skipTemplate reads template text up to the closing backtick or the next ${.
func (l *lexer) skipTemplate() error {
	from := l.i
	for ; l.i < len(l.src); l.i++ {
		switch {
		case l.src[l.i] == '\\':
			l.i++
		case l.src[l.i] == '`':
			l.i++
			l.last, l.word = '`', ""
			return nil
		case l.at("${"):
			l.i += 2
			l.templates = append(l.templates, 0)
			l.last, l.word = '{', ""
			return nil
		}
	}
	return l.unfinished("template string", from)
}

// regexCanStart reports whether a slash here starts a regular expression: not
// after a value, which it divides.
func (l *lexer) regexCanStart() bool {
	switch l.word {
	case "":
	case "return", "typeof", "case", "in", "of", "delete", "void", "throw", "new",
		"instanceof", "do", "else", "yield", "await":
		return true
	default:
		return false
	}
	return !strings.ContainsRune(")]\"'`", rune(l.last)) || l.last == 0
}

// skipRegex reads a regular expression. One that does not end on its line was
// a division after all.
func (l *lexer) skipRegex() {
	if end := l.regexEnd(); end > 0 {
		l.i = end
		l.last, l.word = ']', "" // a value
		return
	}
	l.i++
	l.last, l.word = '/', ""
}

// regexEnd returns where a regular expression starting here ends, 0 when it
// does not end on its line.
func (l *lexer) regexEnd() int {
	class := false
	for i := l.i + 1; i < len(l.src) && l.src[i] != '\n'; i++ {
		switch c := l.src[i]; {
		case c == '\\':
			i++
		case c == '[':
			class = true
		case c == ']':
			class = false
		case c == '/' && !class:
			return i + 1
		}
	}
	return 0
}

func isWord(c byte) bool {
	return c == '_' || c == '$' || c >= 0x80 ||
		'0' <= c && c <= '9' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
}
