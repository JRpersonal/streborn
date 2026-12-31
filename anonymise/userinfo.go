package anonymise

import (
	"regexp"
	"slices"
	"strings"
)

// The account details a music service answers a login with.
//
// The speaker firmware writes them to its syslog, the Deezer client as the
// whole UserInfo document (name, e-mail, birthday, country, user id, picture
// addresses), and that log is part of a diagnostic. The attribute passes in
// anonymise.go cannot see them: a JSON field has a quote between its name and
// the colon, and "Kim" under "firstname" looks like nothing on its own (#2829).
//
// The pass works on text, not on a decoded document, because the document
// arrives as a piece of a log line: with its quotes escaped once or several
// times, written as XML entities, cut off in the middle, or continued on the
// next line. It never adds a quote, a bracket or a backslash that was not
// there, so the document around it stays valid.

// personalMark replaces a value nobody needs to compare, a first name or a
// birthday. No angle brackets, so it is safe inside XML too.
const personalMark = "***"

// quoteToken is a double quote as log text writes one: plain, escaped any
// number of times, or as an XML entity (whose ampersand Go's JSON encoder
// writes as a unicode escape).
const quoteToken = `(?:\\*"|(?:&|\\+u0026)(?:amp;)*(?:quot|#34|#x22);|\\+u0022)`

// personalKeyNames are fields that hold a person's data wherever they appear.
// The keys are compared lower case and without '_' and '-'.
const personalKeyNames = `first_?name|last_?name|given_?name|family_?name|sur_?name|full_?name|birth_?day|birth_?date|date_?of_?birth|e[_-]?mail|e?mail_?address|user_?e?mail|phone|phone_?number|postal_?code|zip_?code|inscription_?date`

var personalKeyRegex = regexp.MustCompile(`(?i)^(?:` + personalKeyNames + `|gender)$`)

// accountContextKeys are fields that are only personal NEXT TO one of the
// above: "name" is a station on a preset and a person in a user document.
var accountContextKeys = map[string]bool{
	"id": true, "userid": true, "uid": true, "uuid": true, "uri": true, "url": true, "href": true,
	"name": true, "username": true, "login": true, "displayname": true, "nickname": true, "screenname": true,
	"link": true, "tracklist": true, "country": true, "countrycode": true, "lang": true, "language": true, "city": true,
	"avatar": true, "image": true, "picture": true, "picturesmall": true, "picturemedium": true,
	"picturebig": true, "picturexl": true,
}

// userAddressKeyRegex are fields whose address leads to the person on its own,
// a profile photo or the user's stream. A continued line can start with one, so
// they are masked without a personal field beside them. They do not make their
// neighbours personal: an artist has the same picture fields.
var userAddressKeyRegex = regexp.MustCompile(`(?i)^(?:picture_?(?:small|medium|big|xl)|tracklist)$`)

// hashedPersonalKeys identify the account rather than describe the person.
// They become the same ACCT# token the account has everywhere else.
var hashedPersonalKeys = map[string]bool{
	"id": true, "userid": true, "uid": true, "name": true, "username": true, "login": true,
	"displayname": true, "nickname": true, "screenname": true,
	"email": true, "mail": true, "emailaddress": true, "mailaddress": true, "useremail": true, "usermail": true,
}

// supportKeys stay readable inside a user document: they say what the service
// answered and what the account may do, not whose it is.
var supportKeys = map[string]bool{
	"status": true, "type": true, "code": true, "error": true, "errorcode": true, "message": true,
	"reason": true, "state": true, "plan": true, "product": true, "offer": true, "offerid": true,
	"offername": true, "subscription": true,
}

// shortPasswordKeyRegex are also a test counter and a working directory: a bare
// JSON number of up to three digits and a path under one of them stay. Digits
// in quotes do not, Wi-Fi keys and PINs are often digits only.
var (
	shortPasswordKeyRegex = regexp.MustCompile(`(?i)^(?:pass|pwd)$`)
	passwordAttrRegex     = byLine(`(?i)(\b(password|passwd|pass|pwd)=)(?:(\\*")([^"\\\n]*)|([^\s"'\\&,;)}\]<]+))`, 0, "pass|pwd")
)

// passwordKeyRegex are always masked, tokenKeyRegex only from eight characters
// on, so that "token":"missing" stays readable.
var (
	passwordKeyRegex = regexp.MustCompile(`(?i)^(?:password|passwd|pass|pwd)$`)
	tokenKeyRegex    = regexp.MustCompile(`(?i)^(?:secret|token|arl|credential|client_?secret|(?:access|refresh|auth|oauth|id|license|user|api)_?token)$`)
)

func normKey(k string) string {
	return strings.ToLower(strings.NewReplacer("_", "", "-", "").Replace(k))
}

var (
	// userInfoHint is the cheap first look; most text has none of it.
	userInfoHint = byLine(`(?i)(?:first|last|given|family|sur|full)_?name|birth|mail|phone|(?:postal|zip)_?code|inscription|gender|userinfo|userlogininfo|token|secret|arl|pass|pwd|credential|picture_?(?:small|medium|big|xl)|tracklist|<username|lt;username|003cusername`, 0, "name|birth|mail|phone|code|inscription|gender|userinfo|userlogininfo|token|secret|arl|pass|pwd|credential|picture|tracklist")

	jsonKeyRegex = byLine(`(`+quoteToken+`)([A-Za-z_][A-Za-z0-9_-]*)`+quoteToken+`[ \t]*:[ \t]*`, 0, `":|;:|0022:| :|`+"\t:")
	quoteAtStart = regexp.MustCompile(`^` + quoteToken)
	quoteAny     = regexp.MustCompile(quoteToken)
	bareNumber   = regexp.MustCompile(`^-?[0-9][0-9.eE+-]*`)

	// userInfoCallbackRegex is a traced firmware call about a user document,
	// up to the bracket that opens its values: CDeezerClient logs
	// UserLoginInfoCB(<signature>)(<document>).
	userInfoCallbackRegex = byLine(`(?i)User(?:Login)?Info[A-Za-z]*\([^()\n]*\)[ \t]*\(`, 0, "userinfo|userlogininfo")
	callbackCodeRegex     = regexp.MustCompile(`^'?[0-9]{1,4}'?$`)

	personalAttrRegex = byLine(`(?i)(?:\b|\\[nrt])(`+personalKeyNames+`)[ \t]*[:=][ \t]*`, 0, "first|last|given|family|sur|full|birth|mail|phone|postal|zip|inscription")

	personalElementRegex = byLine(`(?i)`+tagOpen+`(?:[A-Za-z0-9]+:)?(`+personalKeyNames+`|gender|username|credential|password|passwd|pass|pwd|token|secret)(?:\s[^<>\n]*?)?`+tagClose, 1, "first|last|given|family|sur|full|birth|mail|phone|postal|zip|inscription|gender|username|credential|pass|pwd|token|secret")
	tagCloseLast         = regexp.MustCompile(`(?i)` + tagClose + `\s*$`)
	tagOpenRegex         = regexp.MustCompile(`(?i)` + tagOpen)

	firmwareLinePrefix = byLine(`:(?:VERBOSE|DEBUG|INFO|NOTICE|WARN|WARNING|ERROR|CRITICAL|FATAL)[\] ][ ]?`, 0, ":V|:D|:I|:N|:W|:E|:C|:F")
	// fragmentKeyRegex is the rest of a field name a line can start with, up to
	// the field's value: `stname":` or, when only the colon is left, `:`.
	fragmentKeyRegex   = regexp.MustCompile(`^(?:[A-Za-z0-9_]*` + quoteToken + `)?[ \t]*:[ \t]*`)
	escapedBreak       = regexp.MustCompile(`(\\+)n`)
	fragmentDigits     = regexp.MustCompile(`^[0-9]+`)
	fieldFollowsRegex  = regexp.MustCompile(`^[ \t]*(?:,[ \t]*` + quoteToken + `[A-Za-z0-9_-]*(?:` + quoteToken + `[ \t]*:|$)|\})`)
	quotedFieldAtStart = regexp.MustCompile(`^` + quoteToken + `[A-Za-z_][A-Za-z0-9_-]*` + quoteToken + `[ \t]*:`)
)

const (
	tagOpen  = `(?:<|&(?:amp;)*lt;|\\+u003c|\\+u0026(?:amp;)*lt;)`
	tagClose = `(?:>|&(?:amp;)*gt;|\\+u003e|\\+u0026(?:amp;)*gt;)`
)

// maxDocument bounds how far a document is followed around one of its fields.
const maxDocument = 8 << 10

// maxValue bounds the search for the end of an unquoted value. Without it every
// field on a long line reads the rest of that line.
const maxValue = 1 << 10

// escapeDepth is the number of backslashes in front of a quote token's quote,
// or -1 for an entity or unicode-escape quote.
func escapeDepth(q string) int {
	if strings.HasSuffix(q, `"`) {
		return len(q) - 1
	}
	return -1
}

// stringEnd returns where the string that opened with quote token q ends,
// reading from i. A string that is cut off ends where the text around it does:
// at a quote of an outer level, at a line break, or at the end of s.
func stringEnd(s string, i int, q string) int {
	n := escapeDepth(q)
	if n < 0 {
		end := len(s)
		for _, stop := range []string{`"`, "\n", "<"} {
			if j := strings.Index(s[i:end], stop); j >= 0 {
				end = i + j
			}
		}
		for from := i; ; {
			j := strings.Index(s[from:end], q)
			if j < 0 {
				return end
			}
			from += j
			if from == i || s[from-1] != '\\' {
				return from // one after a backslash belongs to the value
			}
			from += len(q)
		}
	}
	for i < len(s) {
		if s[i] == '\n' {
			return i
		}
		if s[i] != '\\' && s[i] != '"' {
			i++
			continue
		}
		run := i
		for i < len(s) && s[i] == '\\' {
			i++
		}
		if i == len(s) || s[i] == '\n' {
			return run // cut inside an escape
		}
		r := i - run
		switch {
		case s[i] == '"' && endsOuterString(r, n):
			return run
		case s[i] == '"' && (r-n)%(2*(n+1)) == 0:
			return i - n
		case s[i] == 'n' && r%(n+1) != 0:
			return run // a line break of the text around the document
		}
		i++
	}
	return len(s)
}

// lineStop returns where the log line holding a document ends, reading from i.
// A break followed by another field belongs to a document printed over several
// lines and does not end it.
func lineStop(s string, i int, q string) int {
	n := escapeDepth(q)
	continues := func(j int) bool {
		return quoteAtStart.MatchString(strings.TrimLeft(s[j:min(len(s), j+64)], " \t\r"))
	}
	for i < len(s) {
		switch s[i] {
		case '\n':
			if !continues(i + 1) {
				return i
			}
		case '\\', '"':
			run := i
			for i < len(s) && s[i] == '\\' {
				i++
			}
			if i == len(s) || s[i] == '\n' {
				continue
			}
			r := i - run
			if s[i] == '"' && endsOuterString(r, n) {
				return run
			}
			if s[i] == 'n' && (n < 0 || r%(n+1) != 0) && !continues(i+1) {
				return run
			}
		}
		i++
	}
	return len(s)
}

// endsOuterString reports whether a quote behind r backslashes closes a string
// AROUND the one whose quotes carry n: each encoding turns n into 2n+1, and an
// escaped backslash at the end of the outer string adds pairs to it.
func endsOuterString(r, n int) bool {
	if n < 0 {
		return r%2 == 0
	}
	for n > 0 {
		n = (n - 1) / 2
		if r >= n && (r-n)%(2*(n+1)) == 0 {
			return true
		}
	}
	return false
}

// zone is a stretch of text known to be a user document. Only fields written
// with the same quote token belong to it. In a whole zone every value goes
// except supportKeys.
type zone struct {
	from, to int
	quote    string
	whole    bool
}

// documentAround returns the object that holds the field at pos.
func documentAround(s string, pos int, q string) zone {
	from, depth := pos, 0
	for low := max(0, pos-maxDocument); from > low; from-- {
		switch s[from-1] {
		case '}':
			depth++
		case '{':
			depth--
		case '\n':
			if !quoteAtStart.MatchString(strings.TrimLeft(s[from:min(len(s), from+64)], " \t\r")) {
				depth = -1
			}
		}
		if depth < 0 {
			break
		}
	}
	limit := min(len(s), pos+maxDocument)
	to := pos
	for depth = 0; to < limit; to++ {
		if s[to] == '{' {
			depth++
		} else if s[to] == '}' {
			if depth--; depth < 0 {
				break
			}
		}
	}
	to = pos + lineStop(s[pos:to], len(q), q)
	return zone{from: from, to: to, quote: q}
}

// maskCallbacks finds the documents of traced user-info calls. Values that are
// not a document are replaced here, since nothing says what they are; an error
// code stays.
func maskCallbacks(s string) (string, []zone) {
	locs := userInfoCallbackRegex.findAll(s)
	if locs == nil {
		return s, nil
	}
	var zones []zone
	var b strings.Builder
	prev := 0
	for _, loc := range locs {
		if loc[1] < prev {
			continue
		}
		b.WriteString(s[prev:loc[1]])
		prev = loc[1]
		rest := s[prev:min(len(s), prev+maxDocument)]
		head := len(rest)
		if i := strings.IndexAny(rest, "{\"\\\n"); i >= 0 {
			head = i
		}
		if head < len(rest) && rest[head] != '{' {
			// No document follows on this line, so the values end at its bracket.
			if i := strings.LastIndexByte(rest[:head], ')'); i >= 0 {
				head = i
			}
		} else if head == len(rest) {
			if i := strings.LastIndexByte(rest, ')'); i >= 0 {
				head = i
			}
		}
		val := strings.TrimSpace(rest[:head])
		if val != "" && val != personalMark && !callbackCodeRegex.MatchString(val) {
			b.WriteString(personalMark)
		} else {
			b.WriteString(rest[:head])
		}
		prev += head
		if prev < len(s) && s[prev] == '{' {
			if q := quoteAny.FindString(s[prev:min(len(s), prev+256)]); q != "" {
				start := b.Len()
				zones = append(zones, zone{from: start, to: start + lineStop(rest[head:], 0, q), quote: q, whole: true})
			}
		}
	}
	b.WriteString(s[prev:])
	return b.String(), zones
}

// placeholderRegex is a word in angle brackets: one of our own marks, or one
// somebody wrote over a value by hand.
var placeholderRegex = regexp.MustCompile(`^(?:<|\\+u003c)[A-Za-z-]+(?:>|\\+u003e)$`)

func isMasked(v string) bool {
	return strings.Trim(v, "*") == "" || strings.HasPrefix(v, "ACCT#") || strings.HasPrefix(v, "NAME#") ||
		placeholderRegex.MatchString(v)
}

// maskSecretValue is what the value v of a password or token field becomes.
func maskSecretValue(key, v string) string {
	if strings.TrimSpace(v) == "" || strings.Trim(v, "*") == "" || placeholderRegex.MatchString(v) ||
		(len(v) < 8 && !passwordKeyRegex.MatchString(key)) ||
		(shortPasswordKeyRegex.MatchString(key) && strings.HasPrefix(v, "/")) {
		return v
	}
	return personalMark
}

// maskPersonalValue is what the value v of a personal field becomes.
func maskPersonalValue(key, v string) string {
	t := strings.TrimSpace(v)
	switch strings.ToLower(t) {
	case "", "null", "(null)", "none", "true", "false":
		return v
	}
	if isMasked(t) {
		return v
	}
	if hashedPersonalKeys[normKey(key)] {
		return maskAccountValue(t)
	}
	return personalMark
}

// maskUserDocuments masks the fields of user documents in s.
func maskUserDocuments(s string) string {
	s, zones := maskCallbacks(s)
	keys := jsonKeyRegex.findAll(s)
	if keys == nil {
		return s
	}
	for _, k := range keys {
		if !personalKeyRegex.MatchString(s[k[4]:k[5]]) {
			continue
		}
		// Neighbouring fields share one document.
		if n := len(zones); n > 0 && k[0] >= zones[n-1].from && k[0] < zones[n-1].to && zones[n-1].quote == s[k[2]:k[3]] {
			continue
		}
		zones = append(zones, documentAround(s, k[0], s[k[2]:k[3]]))
	}
	slices.SortStableFunc(zones, func(a, b zone) int { return a.from - b.from })
	var open []zone // the ones around the current field
	var b strings.Builder
	prev, nextZone := 0, 0
	for _, k := range keys {
		if k[0] < prev {
			continue
		}
		for ; nextZone < len(zones) && zones[nextZone].from <= k[0]; nextZone++ {
			open = append(open, zones[nextZone])
		}
		open = slices.DeleteFunc(open, func(z zone) bool { return z.to <= k[0] })
		q, key, at := s[k[2]:k[3]], s[k[4]:k[5]], k[1]
		norm := normKey(key)
		password := passwordKeyRegex.MatchString(key)
		secret := password || tokenKeyRegex.MatchString(key)
		mask := secret || personalKeyRegex.MatchString(key) || userAddressKeyRegex.MatchString(key)
		for i := 0; i < len(open) && !mask; i++ {
			if open[i].quote == q {
				mask = accountContextKeys[norm] || open[i].whole && !supportKeys[norm]
			}
		}
		if !mask {
			continue
		}
		opening := quoteAtStart.FindString(s[at:])
		if opening == "" {
			num := bareNumber.FindString(s[at:])
			if num == "" || secret && !password || len(num) <= 3 && shortPasswordKeyRegex.MatchString(key) {
				continue
			}
			b.WriteString(s[prev:at])
			b.WriteString(q + maskPersonalValue(key, num) + q)
			prev = at + len(num)
			continue
		}
		if opening != q {
			continue
		}
		at += len(opening)
		end := stringEnd(s, at, q)
		val := s[at:end]
		out := maskPersonalValue(key, val)
		if secret {
			out = maskSecretValue(key, val)
		}
		b.WriteString(s[prev:at])
		b.WriteString(out)
		prev = end
	}
	b.WriteString(s[prev:])
	return b.String()
}

// maskPersonalAttrs masks the unquoted field forms: firstName=Kim,
// birthday: "1980-01-01", {Email:kim@example.com ...}.
func maskPersonalAttrs(s string) string {
	var b strings.Builder
	prev := 0
	for _, k := range personalAttrRegex.findAll(s) {
		if k[0] < prev {
			continue
		}
		at := k[1]
		var end int
		if q := quoteAtStart.FindString(s[at:]); q != "" {
			at += len(q)
			end = stringEnd(s, at, q)
		} else if key := normKey(s[k[2]:k[3]]); (key == "phone" || key == "mail" || key == "email") && strings.HasSuffix(s[k[0]:at], ": ") {
			continue // the end of a sentence: "requested by the phone: restarting"
		} else {
			end = min(len(s), at+maxValue)
			if i := strings.IndexAny(s[at:end], ",;)}]>&\"'\\|\n"); i >= 0 {
				end = at + i
			}
			if m := attrBoundary.FindStringIndex(s[at:end]); m != nil {
				end = at + m[0]
			}
		}
		b.WriteString(s[prev:at])
		b.WriteString(maskPersonalValue(s[k[2]:k[3]], s[at:end]))
		prev = end
	}
	b.WriteString(s[prev:])
	return b.String()
}

// maskPasswordAttrs masks pass=4711 and password="...".
func maskPasswordAttrs(s string) string {
	return passwordAttrRegex.ReplaceAllStringFunc(s, func(m string) string {
		g := passwordAttrRegex.FindStringSubmatch(m)
		return g[1] + g[3] + maskSecretValue(g[2], g[4]+g[5])
	})
}

// maskPersonalElements masks <firstName>Kim</firstName> and its entity forms.
// The value may be cut off. A word in brackets that is not an element, such as
// the <email> somebody wrote over an address by hand, is left alone.
func maskPersonalElements(s string) string {
	var b strings.Builder
	prev := 0
	for _, k := range personalElementRegex.findAll(s) {
		if k[0] < prev {
			continue
		}
		at, end := k[1], min(len(s), k[1]+maxValue)
		if i := strings.IndexAny(s[at:end], "\"\n"); i >= 0 {
			end = at + i
		}
		if t := tagOpenRegex.FindStringIndex(s[at:end]); t != nil {
			if !strings.HasPrefix(strings.TrimLeft(s[at+t[1]:], `\`), "/") {
				continue
			}
			end = at + t[0]
		} else if k[0] > 0 && !tagCloseLast.MatchString(s[max(0, k[0]-16):k[0]]) {
			continue // no closing tag and no tag before it: a placeholder
		}
		key, val := s[k[2]:k[3]], s[at:end]
		out := val
		switch {
		case strings.EqualFold(key, "username"):
			if AccountValueIsPersonal(key, val) {
				out = maskAccountValue(val)
			}
		case passwordKeyRegex.MatchString(key), tokenKeyRegex.MatchString(key):
			out = maskSecretValue(key, val)
		default:
			out = maskPersonalValue(key, val)
		}
		b.WriteString(s[prev:at])
		b.WriteString(out)
		prev = end
	}
	b.WriteString(s[prev:])
	return b.String()
}

// fragmentSpan finds the value a line starts in the middle of, because the line
// before it was full and a document runs on: `Doe","firstname":...`,
// `stname":"Doe"`, `"Doe","firstname":...`. msg is the text of one message; the
// span is empty when it starts like any other line. Quotes with fewer than
// minDepth backslashes belong to the text the message stands in.
func fragmentSpan(msg string, minDepth int) (from, to int) {
	q, depth := "", 0
	for _, t := range quoteAny.FindAllString(msg[:min(len(msg), 2048)], -1) {
		d := escapeDepth(t)
		if d >= 0 && d < minDepth {
			continue
		}
		if q == "" || d < depth {
			q, depth = t, d
		}
	}
	if q == "" {
		return 0, 0
	}
	closed := func(end int) bool {
		return strings.HasPrefix(msg[end:], q) && fieldFollowsRegex.MatchString(msg[end+len(q):])
	}
	if quotedFieldAtStart.MatchString(msg) {
		return 0, 0
	}
	if strings.HasPrefix(msg, q) {
		if end := stringEnd(msg, len(q), q); closed(end) {
			return len(q), end
		}
	}
	if key := fragmentKeyRegex.FindString(msg); key != "" {
		if strings.HasPrefix(msg[len(key):], q) {
			from, to = len(key)+len(q), stringEnd(msg, len(key)+len(q), q)
			if strings.ContainsAny(key, " \t") && !quoteAny.MatchString(key) && !closed(to) {
				return 0, 0 // `: "PLAY_STATE"`, a sentence rather than a field
			}
			return from, to
		}
		if n := len(fragmentDigits.FindString(msg[len(key):])); n > 4 {
			return len(key), len(key) + n
		}
		return 0, 0
	}
	if n := len(fragmentDigits.FindString(msg)); n > 0 && fieldFollowsRegex.MatchString(msg[n:]) {
		return 0, n
	}
	if end := stringEnd(msg, 0, q); closed(end) {
		return 0, end
	}
	return 0, 0
}

// maskFragment masks the value the message msg starts in the middle of.
func maskFragment(msg string, minDepth int) string {
	from, to := fragmentSpan(msg, minDepth)
	if from == to || isMasked(msg[from:to]) {
		return msg
	}
	return msg[:from] + personalMark + msg[to:]
}

// textDepth returns how many backslashes a quote needs to belong to a message
// rather than to the text around it, judged by what stands before the message:
// a line break written as \n, or a quote on the same line, means the log is
// itself inside a string, whose closing quote must not be taken for one of the
// document's.
func textDepth(before string) int {
	depth := 0
	if i := strings.LastIndexByte(before, '\n'); i >= 0 {
		before = before[i+1:]
	}
	if m := escapedBreak.FindAllStringSubmatchIndex(before, -1); m != nil {
		last := m[len(m)-1]
		depth = last[3] - last[2]
		before = before[last[1]:]
	}
	for _, t := range quoteAny.FindAllString(before, -1) {
		depth = max(depth, escapeDepth(t)+1)
	}
	return depth
}

// maskLogFragments does the same for every firmware line in a log.
func maskLogFragments(s string) string {
	var b strings.Builder
	prev := 0
	for _, loc := range firmwareLinePrefix.findAll(s) {
		at := loc[1]
		// A message cut at maxDocument can end inside the next prefix.
		if loc[0] < prev || at == len(s) {
			continue
		}
		msg := s[at:min(len(s), at+maxDocument)]
		if i := strings.IndexByte(msg, '\n'); i >= 0 {
			msg = msg[:i]
		}
		depth := textDepth(s[max(prev, loc[0]-256):loc[0]])
		for _, m := range escapedBreak.FindAllStringSubmatchIndex(msg, -1) {
			if m[3]-m[2] <= depth {
				msg = msg[:m[0]] // the next line of a log that is itself a string
				break
			}
		}
		b.WriteString(s[prev:at])
		b.WriteString(maskFragment(msg, depth))
		prev = at + len(msg)
	}
	b.WriteString(s[prev:])
	return b.String()
}

func scrubUserInfo(s string) string {
	// Before the hint: the rest of a value carries no field name to go by.
	s = maskLogFragments(s)
	if !userInfoHint.MatchString(s) {
		return s
	}
	return maskPersonalElements(maskPasswordAttrs(maskPersonalAttrs(maskUserDocuments(s))))
}

// musicServices are the sources whose account is a person's login. Local
// sources stay out: their "account" is a socket label or a media server.
const musicServices = `(?:DEEZER|SPOTIFY|PANDORA|AMAZON|SIRIUSXM[A-Z_]*|IHEART[A-Z_]*|TUNEIN|RHAPSODY|NAPSTER|SOUNDCLOUD|TIDAL|QOBUZ|QQMUSIC|QPLAY[0-9]*)`

// musicWords are the starts of musicServices.
const musicWords = "DEEZER|SPOTIFY|PANDORA|AMAZON|SIRIUSXM|IHEART|TUNEIN|RHAPSODY|NAPSTER|SOUNDCLOUD|TIDAL|QOBUZ|QQMUSIC|QPLAY"

// firmwareAccountRegexes are the places the firmware writes a music-service
// account without naming it as one. An account can be a plain number or a
// handle, so the mail pass alone does not cover them. Group 2 is the account.
var firmwareAccountRegexes = []*lineRegexp{
	byLine(`(\busr[ \t]*:[ \t]*)([^\s,)"\\]+)`, 0, "usr"),
	byLine(`(\bAcceptAccount\([^"\\\n]{0,200}?\bdisplayName[ \t]*:[ \t]*)([^)"\\\n]+)`, 0, "AcceptAccount("),
	byLine(`(\bsource:`+musicServices+` name:)([^"\\\n]{1,120}?)( secret|$)`, 0, "source:"),
	byLine(`(\bSTSIPC\(`+musicServices+`, '?)([^')"\\\n]+)`, 0, "STSIPC("),
	// The state machine of one account, DEEZER(<account>): Handle... or
	// DEEZER(<account>)Hsm::Init(). Brackets anywhere else, or with words in
	// them, hold a state; a long number is an account wherever it stands.
	byLine(`(\b`+musicServices+`\()([^()"\\\s]+)(\)(?::|[ ]?Hsm\b))`, 0, musicWords),
	byLine(`(\b`+musicServices+`\()([0-9]{5,})`, 0, musicWords),
	byLine(`(\bShelby Source Name )([^"\\\n]{1,120}?)( to Marge)`, 0, "Shelby Source Name "),
	byLine(`(\bBoseApp-Persistence/[0-9]+/)([0-9]{5,})`, 0, "BoseApp-Persistence/"),
	byLine(`(\bPDO found for name=)([0-9]{5,})`, 0, "PDO found for name="),
	// The user's part of a service's address: the photo under images/user/, and
	// .../user/<id>/flow or .../profile/<id> (three digits and up: user/5.0 is a
	// version). PHP writes the slashes escaped.
	byLine(`(?i)(\bimages\\*/user\\*/)([^/\\\s"'<>?&]+)`, 0, "images"),
	byLine(`(?i)((?:\brun\\*/)?\b(?:user|profile)\\*/)([0-9]{3,}[A-Za-z0-9_-]*)`, 0, "user|profile"),
}

// serviceNameRegex is a source's own name standing where an account could.
var serviceNameRegex = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)

func scrubFirmwareAccounts(s string) string {
	for _, re := range firmwareAccountRegexes {
		s = re.ReplaceAllStringFunc(s, func(m string) string {
			g := re.FindStringSubmatch(m)
			v := strings.TrimSpace(g[2])
			if len(g[1]) > 3 && strings.EqualFold(g[1][:3], "run") {
				return m // /run/user/1000 is a system directory
			}
			if isMasked(v) || serviceNameRegex.MatchString(v) || !AccountValueIsPersonal("account", v) {
				return m
			}
			tail := ""
			if len(g) > 3 {
				tail = g[3]
			}
			return g[1] + maskAccountValue(v) + tail
		})
	}
	return s
}

// === E-mail addresses ===

// mailLocal is the part before the at sign. '*' is in it because the agent used
// to shorten an address to "ki***@example.com", and the domain alone can name a
// family or an employer.
const mailLocal = `(?:[\p{L}\p{N}._%+*~-]|\\+u00[c-fC-F][0-9a-fA-F])+(?:'[\p{L}\p{N}._%+*~-]+)*`

const mailAt = `(?:@|%(?:25)*40|&(?:amp;)*#(?:64|x40);|\\+u0040)`

var (
	// What follows the domain must not go on with it: live@128.mp3 is a file.
	mailRegex = byLine(`(`+mailLocal+`)(`+mailAt+`)([\p{L}\p{N}.-]+\.\p{L}{2,})(?:[^\p{L}\p{N}]|$)`, 1, "@|%|&|u0040")
	// cutMailRegex is an address the end of a shortened line runs through.
	cutMailRegex     = byLine(`(`+mailLocal+`)(`+mailAt+`)([\p{L}\p{N}-]*(?:\.[\p{L}\p{N}-]+)*)(\.\.\.)`, 0, "@|%|&|u0040")
	cutMailLastRegex = byLine(`(`+mailLocal+`)(`+mailAt+`)([\p{L}\p{N}.-]*)()$`, 0, "@|%|&|u0040")
	mailHint         = byLine(`@|%40|%2540|%252540|#64;|#x40;|u0040`, 0, "@|%|#|u0040")
	// encodedDelimiter is what precedes an address in a percent-encoded query.
	encodedDelimiter = regexp.MustCompile(`(?i)%(?:25)*(?:3D|26|3F|2F|20|3A|2C|3B|22|3C|3E|0A|0D|09)`)
	leadingEscape    = regexp.MustCompile(`^(?:u[0-9a-fA-F]{4}|[nrtbf])`)
)

func scrubMails(s string) string {
	if !mailHint.MatchString(s) {
		return s
	}
	// A login inside a stream address first, or its password and host read as a
	// mail address and the user name before them stays.
	s = urlUserinfoRegex.ReplaceAllString(s, "${1}***@")
	return replaceMails(replaceMails(s, mailRegex), cutMailRegex)
}

func replaceMails(s string, re *lineRegexp) string {
	var b strings.Builder
	prev := 0
	for _, m := range re.findAll(s) {
		from := m[2]
		local := s[from:m[3]]
		// The n of a line break written as \n is not part of the address, and
		// taking it would leave a broken escape behind.
		if from > 0 && s[from-1] == '\\' {
			from += len(leadingEscape.FindString(local))
		}
		if d := encodedDelimiter.FindAllStringIndex(s[from:m[3]], -1); d != nil {
			from += d[len(d)-1][1]
		}
		local, domain := s[from:m[3]], s[m[6]:m[7]]
		switch {
		case local == "", isVendorBuildAddress("@" + domain), strings.EqualFold(domain, "local"):
			continue
		case re != mailRegex && inAddressPath(s[:from]):
			continue // a file name such as live@128.mp3, not a cut address
		case strings.Trim(local, "*") == "" && strings.HasSuffix(s[:from], "//"):
			continue // a stream address whose login is masked already
		}
		b.WriteString(s[prev:from])
		b.WriteString(maskAccountValue(local + "@" + domain))
		prev = m[7]
	}
	b.WriteString(s[prev:])
	return b.String()
}

// inAddressPath reports whether before ends inside the path of a web address.
func inAddressPath(before string) bool {
	before = before[max(0, len(before)-maxValue):]
	before = before[strings.LastIndexAny(before, " \t\n\"'<>(),")+1:]
	_, rest, ok := strings.Cut(before, "://")
	return ok && strings.Contains(rest, "/") && !strings.Contains(rest, "?")
}

// MaskAccountDetails masks the account data in ONE firmware log message: user
// documents, account names and mail addresses. The speaker's log reader runs it
// before a line is stored, so the data is gone before anything can ask for it.
// Unlike the passes over a finished text it knows where the message begins and
// ends, and so covers one that starts or stops in the middle of a value.
func MaskAccountDetails(msg string) string { return guarded(msg, maskAccountDetailsUnguarded) }

func maskAccountDetailsUnguarded(msg string) string {
	msg = maskFragment(msg, 0)
	msg = scrubFirmwareAccounts(scrubMails(scrubUserInfo(msg)))
	return replaceMails(msg, cutMailLastRegex)
}

// withheldMark stands in for a line that could not be masked.
const withheldMark = "***withheld, could not be masked***"

// guarded runs a masking pass and never lets a failure of it hand out the text:
// the text is then masked line by line, and a line that fails is withheld. On
// the speaker it also keeps one odd log line from stopping the agent.
func guarded(s string, mask func(string) string) (out string) {
	defer func() {
		if recover() == nil {
			return
		}
		lines := strings.Split(s, "\n")
		if len(lines) == 1 {
			out = withheldMark
			return
		}
		for i, l := range lines {
			lines[i] = guarded(l, mask)
		}
		out = strings.Join(lines, "\n")
	}()
	return mask(s)
}
