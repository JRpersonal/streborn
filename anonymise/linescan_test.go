package anonymise

import (
	"go/ast"
	"go/parser"
	"go/token"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"regexp/syntax"
	"strconv"
	"strings"
	"testing"
)

// lineRegexps are all patterns that only run on some lines, by variable name.
// TestLineRegexpsAreAllListed fails for one that is missing.
var lineRegexps = map[string]*lineRegexp{
	"ipv4Regex":                    ipv4Regex,
	"macRegex":                     macRegex,
	"hexRunRegex":                  hexRunRegex,
	"ssidRedactRegex":              ssidRedactRegex,
	"friendlyNameJSONHint":         friendlyNameJSONHint,
	"userPathRegex":                userPathRegex,
	"userPathSpacedRegex":          userPathSpacedRegex,
	"spotifyUserRegex":             spotifyUserRegex,
	"accountLogKeyRegex":           accountLogKeyRegex,
	"userNameLogKeyRegex":          userNameLogKeyRegex,
	"firmwareReturnedAccountRegex": firmwareReturnedAccountRegex,
	"firmwareLoginPasswordRegex":   firmwareLoginPasswordRegex,
	"firmwareServiceSecretRegex":   firmwareServiceSecretRegex,
	"firmwareReturnHint":           firmwareReturnHint,
	"friendlyNameLogRegex":         friendlyNameLogRegex,
	"friendlyNameChangeLineRegex":  friendlyNameChangeLineRegex,
	"spotifyPeerDeviceRegex":       spotifyPeerDeviceRegex,
	"boseHostnameRegex":            boseHostnameRegex,
	"proxyPayloadRegex":            proxyPayloadRegex,
	"urlUserinfoRegex":             urlUserinfoRegex,
	"urlCredParamRegex":            urlCredParamRegex,
	"webhookLogRegex":              webhookLogRegex,
	"webhookIDRegex":               webhookIDRegex,
	"localHostRegex":               localHostRegex,
	"mediaServerNameRegex":         mediaServerNameRegex,
	"mediaServerLineRegex":         mediaServerLineRegex,
	"ifaceAttrRegex":               ifaceAttrRegex,
	"passwordAttrRegex":            passwordAttrRegex,
	"userInfoHint":                 userInfoHint,
	"jsonKeyRegex":                 jsonKeyRegex,
	"userInfoCallbackRegex":        userInfoCallbackRegex,
	"personalAttrRegex":            personalAttrRegex,
	"personalElementRegex":         personalElementRegex,
	"firmwareLinePrefix":           firmwareLinePrefix,
	"mailRegex":                    mailRegex,
	"cutMailRegex":                 cutMailRegex,
	"cutMailLastRegex":             cutMailLastRegex,
	"mailHint":                     mailHint,
}

// shapeRegexps have shapes for words, or a word the parsed pattern does not
// show in one piece. Only the comparison covers them.
var shapeRegexps = map[string]bool{"ipv4Regex": true, "macRegex": true, "hexRunRegex": true, "jsonKeyRegex": true}

func allLineRegexps() map[string]*lineRegexp {
	all := map[string]*lineRegexp{}
	for k, r := range lineRegexps {
		all[k] = r
	}
	for i, r := range firmwareAccountRegexes {
		all["firmwareAccountRegexes"+strconv.Itoa(i)] = r
	}
	return all
}

// breaks counts the parts of n that can match a line break along the longest
// way through it. ok is false when a repeated part can match a line break and
// anything but white space, which would let one match run over any number of
// lines.
func breaks(n *syntax.Regexp) (count int, ok bool) {
	class := func(n *syntax.Regexp) (nl, spaceOnly bool) {
		if n.Op == syntax.OpAnyChar {
			return true, false
		}
		if n.Op == syntax.OpLiteral {
			return strings.ContainsRune(string(n.Rune), '\n'), false
		}
		if n.Op != syntax.OpCharClass {
			return false, false
		}
		spaceOnly = true
		for i := 0; i < len(n.Rune); i += 2 {
			for r := n.Rune[i]; r <= n.Rune[i+1] && spaceOnly; r++ {
				spaceOnly = strings.ContainsRune(" \t\r\n\f", r)
			}
			nl = nl || n.Rune[i] <= '\n' && n.Rune[i+1] >= '\n'
		}
		return nl, spaceOnly
	}
	switch n.Op {
	case syntax.OpLiteral, syntax.OpAnyChar, syntax.OpCharClass:
		if nl, _ := class(n); nl {
			return 1, true
		}
		return 0, true
	case syntax.OpStar, syntax.OpPlus, syntax.OpRepeat:
		if nl, spaceOnly := class(n.Sub[0]); nl {
			return 1, spaceOnly
		}
		c, ok := breaks(n.Sub[0])
		return c, ok && c == 0
	}
	ok = true
	for _, sub := range n.Sub {
		c, subOK := breaks(sub)
		ok = ok && subOK
		if n.Op == syntax.OpAlternate {
			count = max(count, c)
		} else {
			count += c
		}
	}
	return count, ok
}

// needsWord reports whether every match of n contains one of words, with
// nothing that can match a line break in front of it.
func needsWord(n *syntax.Regexp, words []string, fold bool) bool {
	switch n.Op {
	case syntax.OpLiteral:
		s := string(n.Rune)
		if fold {
			s = strings.ToLower(s)
		}
		for _, w := range words {
			if strings.Contains(s, w) {
				return true
			}
		}
		return false
	case syntax.OpCapture, syntax.OpPlus:
		return needsWord(n.Sub[0], words, fold)
	case syntax.OpRepeat:
		return n.Min > 0 && needsWord(n.Sub[0], words, fold)
	case syntax.OpAlternate:
		for _, sub := range n.Sub {
			if !needsWord(sub, words, fold) {
				return false
			}
		}
		return true
	case syntax.OpConcat:
		for _, sub := range n.Sub {
			if needsWord(sub, words, fold) {
				return true
			}
			if c, ok := breaks(sub); c > 0 || !ok {
				return false
			}
		}
	}
	return false
}

func hasBeginText(n *syntax.Regexp) bool {
	if n.Op == syntax.OpBeginText {
		return true
	}
	for _, sub := range n.Sub {
		if hasBeginText(sub) {
			return true
		}
	}
	return false
}

// spellOut writes every alternative in full: the parser pulls the common start
// of alternatives out ("pass(?:word|wd)"), and a word must not be cut by that.
func spellOut(n *syntax.Regexp) []*syntax.Regexp {
	lit := func(a, b *syntax.Regexp) *syntax.Regexp {
		return &syntax.Regexp{Op: syntax.OpLiteral, Flags: a.Flags, Rune: append(append([]rune{}, a.Rune...), b.Rune...)}
	}
	switch n.Op {
	case syntax.OpCapture:
		return spellOut(n.Sub[0])
	case syntax.OpQuest:
		return append(spellOut(n.Sub[0]), &syntax.Regexp{Op: syntax.OpEmptyMatch})
	case syntax.OpAlternate:
		var out []*syntax.Regexp
		for _, sub := range n.Sub {
			out = append(out, spellOut(sub)...)
		}
		return out
	case syntax.OpConcat:
		out := []*syntax.Regexp{{Op: syntax.OpConcat}}
		for _, sub := range n.Sub {
			ways := spellOut(sub)
			if len(ways)*len(out) > 4000 {
				ways = []*syntax.Regexp{sub}
			}
			var next []*syntax.Regexp
			for _, o := range out {
				for _, w := range ways {
					parts := append([]*syntax.Regexp{}, o.Sub...)
					add := []*syntax.Regexp{w}
					switch w.Op {
					case syntax.OpConcat:
						add = w.Sub
					case syntax.OpEmptyMatch:
						add = nil
					}
					for _, a := range add {
						if l := len(parts); l > 0 && a.Op == syntax.OpLiteral && parts[l-1].Op == syntax.OpLiteral {
							parts[l-1] = lit(parts[l-1], a)
						} else {
							parts = append(parts, a)
						}
					}
					next = append(next, &syntax.Regexp{Op: syntax.OpConcat, Sub: parts})
				}
			}
			out = next
		}
		return out
	}
	return []*syntax.Regexp{n}
}

// A pattern nobody lists here would run on lines nobody has checked.
func TestLineRegexpsAreAllListed(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	isByLine := func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return false
		}
		id, ok := call.Fun.(*ast.Ident)
		return ok && id.Name == "byLine"
	}
	calls, listed := 0, 0
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if isByLine(n) {
				calls++
			}
			spec, ok := n.(*ast.ValueSpec)
			if !ok {
				return true
			}
			for i, v := range spec.Values {
				if !isByLine(v) {
					continue
				}
				if name := spec.Names[i].Name; lineRegexps[name] == nil {
					t.Errorf("%s: %s is missing from lineRegexps", file, name)
				} else {
					listed++
				}
			}
			return true
		})
	}
	if listed != len(lineRegexps) {
		t.Errorf("lineRegexps has %d patterns, the package declares %d of them", len(lineRegexps), listed)
	}
	// Everything else is an element of firmwareAccountRegexes.
	if want := listed + len(firmwareAccountRegexes); calls != want {
		t.Errorf("%d calls of byLine, only %d are checked", calls, want)
	}
}

// Reading only some lines must not lose a match. The parsed pattern says
// whether it can.
func TestLineRegexpsNeedTheirWords(t *testing.T) {
	for name, r := range allLineRegexps() {
		n, err := syntax.Parse(r.re.String(), syntax.Perl)
		if err != nil {
			t.Fatal(err)
		}
		if c, ok := breaks(n); !ok || c > r.breaks {
			t.Errorf("%s: a match can pass %d line breaks (bounded: %v), declared are %d", name, c, ok, r.breaks)
		}
		if hasBeginText(n) {
			t.Errorf("%s: ^ without (?m) matches at the start of every run", name)
		}
		if shapeRegexps[name] {
			continue
		}
		for _, way := range spellOut(n) {
			if !needsWord(way, r.words, r.fold) {
				t.Errorf("%s: %s can match without one of %q", name, way, r.words)
			}
		}
		for _, w := range r.words {
			if r.fold && w != strings.ToLower(w) {
				t.Errorf("%s: %q must be lower case", name, w)
			}
		}
	}
}

// lineScanPieces are put together at random: the words the passes look for,
// what stands around them in a log, and what breaks lines.
var lineScanPieces = strings.Split(`ssid|SSID=|ssid="|password|passphrase = "|psk=|wpa-psk |seeding '|<SSID-REDACTED>|SSID#0123abcd|`+
	`friendlyName=|"friendlyName":"|pair:|repair:|FriendlyName updated|speaker name|device name changed| name=| old="| new=|suggested=|`+
	`playback was transferred to |accepted zeroconf from |/Users/|C:\Users\|/home/|Kim|Kim Doe|spotify:user:|`+
	`account=|"account":|sourceAccount |owner:|canonical|loggedIn=|username=\"|userName|user_id: |sessionUser=|login |playsAs=|keyAccount=|`+
	`SpGetCanonicalUsername | [returned value: |]|pw:|pwd = |secret:|secretType:token|token=|access_token |arl:|SoundTouch-|SoundTouch-Kitchen|`+
	`/stream/raw?u=aHR0cDovLzE5Mi4xNjguMS41L2E=|/playback/container/c3BvdGlmeTp1c2VyOmtpbQ==|http://|https://|kim:geheim@|https://kim:geheim@example.org/|?user=|&password=|&amp;sid=|`+
	`comp=webhooks target="|/api/webhook/|hooks.nabu.casa/|.local|.local.|_raop._tcp.local|MinimServer[|MinimServer[Kims-Mac]|Kims-Mac|msg="dlna: |msg="library search" |`+
	`server="|unanswered=|iface=|first_name|"firstName":"|birthday: |Email|e-mail=|phone: |postal_code=|gender|<firstName>|</firstName>|&lt;|&gt;|`+
	`<name>|</name>|"token":"|"id":|"name":"|UserInfoCB(int)(|{|}|{\"|\":\"|:INFO] |:DEBUG |level=INFO |kim@example.com|kim%40example.org|`+
	`kim@exa...|@|%40|usr: |AcceptAccount(|displayName:|source:DEEZER name:|source:DEEZER name:kim77 secret|STSIPC(SPOTIFY, '|DEEZER(|DEEZER(kim77): |DEEZER(12345678|Hsm|Shelby Source Name |Shelby Source Name kim77 to Marge| to Marge|`+
	`BoseApp-Persistence/1/|BoseApp-Persistence/1/12345678|PDO found for name=|images/user/|images/user/kim77/a.jpg|/user/12345678/flow|/user/|12345678|7|192.168.1.23|10.0.0.1|1.2.3|11:28:29.001|AA:BB:CC:DD:EE:FF|`+
	`aa-bb-cc-dd-ee-ff|0123456789AB|BO5EBO5E-F00D-F00D-FEED-0123456789AB|5435f503-c9e0-4ac0-ac67-58d3491f4b1a|\u0022|\u0026quot;|\n|\"|\\\"|`+
	"\u017f\u017fid=x|\u212aim|ä|\xff|'|\"|,|;|)|(|=|:|=\"| = |x|abc|.|-|_|/| | | |\t|\r|\n|\n|\n|\n\n|\n \n|\n\t", "|")

// lineScanWhole has a whole match for the patterns chance seldom completes.
var lineScanWhole = []string{
	`STSIPC(SPOTIFY, 'kim77')`, `/api/webhook/abc123`, `AcceptAccount(id:7, displayName:kim77)`, `spotify:user:kim77`,
	`msg="playback was transferred to Kims iPhone"`, `usr:kim77`, `PDO found for name=12345678`,
	`comp=webhooks target=https://example.org/x?y=1`, `SpGetCanonicalUsername [returned value: kim77]`, `pass=4711`,
	`/Users/Kim Doe/x`, `http://example.org/?user=kim77`, `/home/kim77/x`, `msg="speaker name repaired" old=Kitchen`,
	`iface=KimsLan`,
}

func randomLog(rng *rand.Rand) string {
	var b strings.Builder
	for range 5 + rng.Intn(60) {
		b.WriteString(lineScanPieces[rng.Intn(len(lineScanPieces))])
	}
	return b.String()
}

// scanRounds is how many texts the comparisons try. STR_SCAN_ROUNDS asks for
// more after a change to a pattern.
func scanRounds() int {
	if n, err := strconv.Atoi(os.Getenv("STR_SCAN_ROUNDS")); err == nil {
		return n
	}
	return 1000
}

func TestLineRegexpsFindTheSame(t *testing.T) {
	rounds := scanRounds()
	rng := rand.New(rand.NewSource(1))
	found := map[string]int{}
	for round := range rounds {
		s := randomLog(rng)
		if round == 0 {
			s = strings.Join(append(lineScanWhole, lineScanPieces...), "\n") // every whole example once
		}
		for name, r := range allLineRegexps() {
			got, want := r.findAll(s), r.re.FindAllStringSubmatchIndex(s, -1)
			if name == "hexRunRegex" {
				got, want = hex12Runs(s, got), hex12Runs(s, want)
			}
			if len(got) != len(want) || len(got) > 0 && !reflect.DeepEqual(got, want) {
				t.Fatalf("%s: found %v, the pattern itself %v in\n%q", name, got, want, s)
			}
			if name != "hexRunRegex" && r.MatchString(s) != (want != nil) {
				t.Fatalf("%s: MatchString differs in\n%q", name, s)
			}
			found[name] += len(want)
		}
	}
	for name := range allLineRegexps() {
		if found[name] == 0 {
			t.Errorf("%s never matched: the pieces do not cover it", name)
		}
	}
}

// hex12Runs keeps the runs scrubHexRuns changes.
func hex12Runs(s string, locs [][]int) (out [][]int) {
	for _, l := range locs {
		if regexp.MustCompile(`(?i)(?:^|-)[0-9a-f]{12}(?:-|$)`).MatchString(s[l[0]:l[1]]) {
			out = append(out, l)
		}
	}
	return out
}

func TestScrubReadsTheSameByLine(t *testing.T) {
	defer func() { scanAll = false }()
	rounds := scanRounds()
	rng := rand.New(rand.NewSource(2))
	for range rounds {
		s := randomLog(rng)
		scanAll = true
		want, wantMsg := ScrubPII(s), MaskAccountDetails(s)
		scanAll = false
		if got := ScrubPII(s); got != want {
			t.Fatalf("ScrubPII differs in\n%q\nby line %q\nwhole   %q", s, got, want)
		}
		if got := MaskAccountDetails(s); got != wantMsg {
			t.Fatalf("MaskAccountDetails differs in\n%q\nby line %q\nwhole   %q", s, got, wantMsg)
		}
	}
}

// BenchmarkScrubLog is a log of ordinary lines, the bulk of a diagnostic file.
func BenchmarkScrubLog(b *testing.B) {
	line := `time=2026-12-31T11:28:07.292+01:00 level=INFO msg="spotify: box attached to Ogg stream" comp=spotify remote=192.0.2.7:43104 headerBytes=4026 reattach=false` + "\n"
	s := strings.Repeat(line, 96*1024/len(line))
	b.SetBytes(int64(len(s)))
	for b.Loop() {
		ScrubPII(s)
	}
}
