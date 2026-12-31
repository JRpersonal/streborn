// Package jscomments empties the comment lines in the scripts of an HTML page.
//
// The agent embeds the phone remote gzip-compressed, and a seventh of those
// bytes were source comments, on speakers with 27 MB of NAND. Only the page
// generator (internal/webui/gen_phonepage.go) and tests import this package.
//
// It touches nothing but a line that holds a // comment and nothing else. The
// line stays, empty: automatic semicolon insertion sees the same line breaks,
// and an error report names the same line as in the source. To know such a line
// from one inside a template string, it reads the script token by token. The
// one thing that needs a full parser, whether a slash starts a regular
// expression or divides, is decided by the token before it; the frontend test
// phonepagecomments.test.js therefore checks the real page with a real parser.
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
	scriptOpen = regexp.MustCompile(`(?i)<script\b[^>]*>`)
	scriptEnd  = regexp.MustCompile(`(?i)</script`)
	// otherType matches the tag of a script that is not run as JavaScript.
	otherType  = regexp.MustCompile(`(?i)\btype\s*=`)
	javaScript = regexp.MustCompile(`(?i)\btype\s*=\s*["']?(module|text/javascript|application/javascript)\b`)
	// keep matches a comment that has to stay: a licence or attribution, or a
	// directive to a tool (//# sourceURL, //! by convention).
	keep = regexp.MustCompile(`(?i)licen[cs]e|copyright|©|\(c\) \d{4}|SPDX|@preserve|attribution|^\s*//[#@!]`)
)

// StripPage returns page with the comment lines of its scripts emptied. A run
// of comment lines with a licence, an attribution or a tool directive in it
// stays whole.
func StripPage(page []byte) ([]byte, error) {
	out := make([]byte, 0, len(page))
	for {
		tag := scriptOpen.FindIndex(page)
		if tag == nil {
			return append(out, page...), nil
		}
		out = append(out, page[:tag[1]]...)
		open := page[tag[0]:tag[1]]
		page = page[tag[1]:]
		end := scriptEnd.FindIndex(page)
		if end == nil {
			return nil, errors.New("a <script> without an end tag")
		}
		body := page[:end[0]]
		if !otherType.Match(open) || javaScript.Match(open) {
			var err error
			if body, err = stripScript(body); err != nil {
				return nil, err
			}
		}
		out = append(out, body...)
		page = page[end[0]:]
	}
}

// span is the text of one comment line, indentation included, line break not.
type span struct{ from, to int }

func stripScript(src []byte) ([]byte, error) {
	lines, err := commentLines(src)
	if err != nil {
		return nil, err
	}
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
	return append(out, src[pos:]...), nil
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
		case c == '\n':
			l.i++
			lineStart = true
		case c == ' ' || c == '\t' || c == '\r':
			l.i++
		case l.at("//"):
			l.skipLine()
		case l.at("/*"):
			err = l.skipTo("*/")
		case c == '"' || c == '\'':
			err = l.skipString(c)
		case c == '`':
			l.i++
			err = l.skipTemplate()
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
	return fmt.Errorf("unfinished %s in line %d of the script", what, 1+bytes.Count(l.src[:from], []byte("\n")))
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
			l.i = i + 1
			l.last, l.word = ')', "" // a value
			return
		}
	}
	l.i++
	l.last, l.word = '/', ""
}

func isWord(c byte) bool {
	return c == '_' || c == '$' || c >= 0x80 ||
		'0' <= c && c <= '9' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
}
