package anonymise

import (
	"encoding/json"
	"math/rand/v2"
	"strings"
	"testing"
	"time"
)

const (
	userCall = `STSCertified DeezerClient:INFO void CDeezerClient::UserLoginInfoCB(const char*, const Callback<Deezer::UserInfo>&, Deezer::UserInfo&, const Http::HSMResponse&)(`
	userDoc  = `{"id":987650001,"name":"quillfeather","lastname":"Zebedee","firstname":"Marigold \"Mo\" Q","email":"mari.zeb@post.example.com","status":2,"birthday":"1971-02-03","inscription_date":"2009-08-07","gender":"F","link":"https:\/\/www.deezer.com\/profile\/987650001","picture":"https:\/\/api.deezer.com\/user\/987650001\/image","country":"XK","lang":"XK","is_kid":false,"error":{"code":300,"message":"Invalid OAuth"},"type":"user"}`
)

// pieces long enough to identify, so a cut value is caught as well
var userLeaks = []string{"98765", "quill", "feather", "Zebe", "bedee", "Marig", "gold", "Mo\\", "mari.", "zeb@", "post", "example", "1971", "02-03", "2009", "XK"}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func entities(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;").Replace(s)
}

func checkClean(t *testing.T, name, in, got string, leaks []string) {
	t.Helper()
	for _, l := range leaks {
		if strings.Contains(got, l) {
			t.Errorf("%s: %q survived\n in %s\nout %s", name, l, in, got)
			return
		}
	}
	if again := ScrubPII(got); again != got {
		t.Errorf("%s: a second pass changes the text\n1st %s\n2nd %s", name, got, again)
	}
}

// #2829: the account details the firmware logs after a Deezer login.
func TestAUserDocumentLosesItsValuesInEveryEncoding(t *testing.T) {
	line := userCall + userDoc + `)`
	attr := `level=INFO msg="box syslog" n=1 msg=` + jsonString(line) + ` next=kept`
	for name, in := range map[string]string{
		"plain":            line,
		"without the call": `Http response body: ` + userDoc,
		"in a log line":    attr,
		"escaped once":     `{"tail":` + jsonString(line) + `,"after":"kept"}`,
		"escaped twice":    `{"tail":` + jsonString(attr) + `,"after":"kept"}`,
		"escaped thrice":   `{"tail":` + jsonString(`{"x":`+jsonString(attr)+`}`) + `,"after":"kept"}`,
		"entities":         `<log>` + entities(line) + `</log>`,
		"entities in JSON": `{"xml":` + jsonString(`<log>`+entities(line)+`</log>`) + `,"after":"kept"}`,
		"pretty printed":   userCall + "\n" + strings.NewReplacer(`,"`, ",\n  \"", `{"`, "{\n  \"").Replace(userDoc),
	} {
		got := ScrubPII(in)
		checkClean(t, name, in, got, userLeaks)
		for _, keep := range []string{"300", "Invalid OAuth", "status", "firstname", "is_kid"} {
			if !strings.Contains(got, keep) {
				t.Errorf("%s: %q is gone: %s", name, keep, got)
			}
		}
		if strings.Contains(in, "kept") && !strings.Contains(got, "kept") {
			t.Errorf("%s: the text after the document is gone: %s", name, got)
		}
		if strings.HasPrefix(in, "{") && !json.Valid([]byte(got)) {
			t.Errorf("%s: no longer valid JSON: %s", name, got)
		}
	}
	if got := ScrubPII(line); !json.Valid([]byte(strings.TrimSuffix(got[strings.Index(got, "{"):], ")"))) {
		t.Errorf("the document itself is no longer valid: %s", got)
	}
}

// The ring cuts a line anywhere, and a bundle quotes the cut line again.
func TestACutUserDocumentLosesItsValues(t *testing.T) {
	t.Parallel()
	line := userCall + userDoc
	for cut := len(userCall); cut <= len(line); cut += 5 {
		for _, end := range []string{"", "..."} {
			part := line[:cut] + end
			for _, in := range []string{
				part,
				part + "\nDec 30 10:00:01 BoseApp next line kept",
				`["` + "a" + `",` + jsonString(part) + `,"kept"]`,
				`{"log":` + jsonString(part+"\nDec 30 10:00:01 BoseApp next line kept") + `}`,
				`{"log":` + jsonString("msg="+jsonString(part)+"\nnext line kept") + `}`,
			} {
				got := ScrubPII(in)
				checkClean(t, "cut", in, got, userLeaks)
				if strings.Contains(in, "kept") && !strings.Contains(got, "kept") {
					t.Fatalf("the text after the document is gone\n in %s\nout %s", in, got)
				}
				if (in[0] == '[' || in[0] == '{') && !json.Valid([]byte(got)) {
					t.Fatalf("no longer valid JSON\n in %s\nout %s", in, got)
				}
			}
		}
	}
}

// A document continued on the next line, each line with its own prefix.
func TestAUserDocumentSplitOverTwoLines(t *testing.T) {
	const next = "\nDec 30 10:00:00 STSCertified DeezerClient:INFO "
	leaks := []string{"98765", "quill", "Zebe", "Marig", "mari.", "example.com", "1971"}
	from, to := 1, strings.Index(userDoc, `","inscription`)
	for cut := from; cut < to; cut += 3 {
		in := userCall + userDoc[:cut] + next + userDoc[cut:]
		checkClean(t, "split", in, ScrubPII(in), leaks)
		in = `{"log":` + jsonString(in) + `,"after":"kept"}`
		got := ScrubPII(in)
		checkClean(t, "split, escaped", in, got, leaks)
		if !json.Valid([]byte(got)) || !strings.HasSuffix(got, `"after":"kept"}`) {
			t.Fatalf("the document around the log is damaged: %s", got)
		}
	}
}

func TestOtherServicesAccountDetails(t *testing.T) {
	leaks := []string{"Marigold", "Zebedee", "quill", "mari.zeb", "example.com", "1971", "98765432", "0123456789abcdef"}
	for _, in := range []string{
		`GET /v1/me: {"country":"XK","display_name":"quillfeather","email":"mari.zeb@example.com","id":"quillid","product":"premium"}`,
		`SiriusXM login {"user":{"firstName":"Marigold","lastName":"Zebedee"},"access_token":"0123456789abcdef"}`,
		`{"log":"amazon {\"name\":\"Marigold Z\",\"email\":\"mari.zeb@example.com\",\"postal_code\":\"98765432\"}"}`,
		`<account><emailAddress>mari.zeb@example.com</emailAddress><firstName>Marigold</firstName><lastName>Zebedee</lastName><username>quillfeather</username></account>`,
		`&lt;firstName&gt;Marigold&lt;/firstName&gt;&lt;lastName&gt;Zebedee`,
		`{"xml":"\u003cfirstName\u003eMarigold\u003c/firstName\u003e"}`,
		`proto{ firstName: "Marigold", lastName: "Zebedee", birthday: "1971-02-03" }`,
		`{FirstName:Marigold LastName:Zebedee Email:mari.zeb@example.com}`,
		`STSServer::OnMargeSourceList() source:DEEZER name:98765432 secret:<secret-redacted>`,
		`STSServiceProxy::RecreateAccount(usr:quillfeather) - This account with this src:PANDORA already exsists`,
		`STSServiceProxy::AcceptAccount(usr:98765432, displayName:quill feather) src:DEEZER`,
		`HSM:INFO DEEZER(98765432): HandleRecreateProxy() >> LoggedOut`,
		`STSIPC(PANDORA, quillfeather)::SendStatus(proto{ status: READY, }, )`,
		`Pairing Shelby Source Name quillfeather to Marge Source ID 12`,
		`No file /mnt/nv/BoseApp-Persistence/1/98765432.history.xml`,
		`GET https://api.deezer.com/user/98765432/flow then https:\/\/www.deezer.com\/profile\/98765432`,
	} {
		checkClean(t, "service", in, ScrubPII(in), leaks)
	}
}

func TestAMailAddressIsMaskedWhole(t *testing.T) {
	tok := MaskAccount("kim.doe@example.com")
	for in, want := range map[string]string{
		"mail kim.doe@example.com here":       tok,
		"q=kim.doe%40example.com&x=1":         "q=" + tok + "&x=1",
		"q=kim.doe%2540example.com":           tok,
		"u%3Dkim.doe%40example.com%26x":       "u%3D" + tok + "%26x",
		"kim.doe&#64;example.com":             tok,
		`"a\nkim.doe@example.com\nb"`:         `"a\n` + tok + `\nb"`,
		`"\u003ckim.doe@example.com\u003e"`:   `"\u003c` + tok + `\u003e"`,
		"https://***@radio.example.org/a":     "https://***@radio.example.org/a",
		"https://jdoe:pw@radio.example.org/a": "https://***@radio.example.org/a",
		"(epdbuild@hepdswbld04.bose.com)":     "(epdbuild@hepdswbld04.bose.com)",
		"/streaming/account/stick@local/full": "/streaming/account/stick@local/full",
		"login ki***@family-doe.example ok":   "login ACCT#",
		"login ***@family-doe.example ok":     "login ACCT#",
		"usr kim.doe@family-do...":            "usr ACCT#",
		"o'neil@family-doe.example":           "ACCT#",
	} {
		got := ScrubPII(in)
		if !strings.Contains(got, want) {
			t.Errorf("%q became %q, want %q in it", in, got, want)
		}
		if strings.HasPrefix(in, "login") || strings.HasPrefix(in, "usr") || strings.HasPrefix(in, "o'") {
			if strings.Contains(got, "family") || strings.Contains(got, "o'") {
				t.Errorf("%q became %q", in, got)
			}
		}
	}
}

// What a bundle is read for stays as it was.
func TestAccountDetailsPassLeavesDiagnosticsAlone(t *testing.T) {
	for _, in := range []string{
		`UserInfoRecreateFailureCB '3351', retry relogin timer`,
		`HandleUserInfoRecreateSuccessCB() >> LoggedOut [ChangeState(LoggedOut >> LoggedIn)]`,
		`{"presets":[{"id":1,"name":"Radio Example","url":"http://s.example.com/a","country":"DE"}],"token":"missing"}`,
		`{"refusedAccounts":["ACCT#01234567"],"refusedSince":["ACCT#01234567=2026-12-29T10:00:00Z"],"playable":"PLAY#89abcdef"}`,
		`HSM:INFO BMX(): HandleAudioStatus() >> LiveRadioStreaming`,
		`Pairing Shelby Source Name DEEZER to Marge Source ID 12`,
		`STSIPC(DEEZER, )::SendStatus(proto{ status: UNAVAILABLE, }, )`,
		`source:AUX name:AUX secret`,
		`usr:<email> secret:<secret-redacted>`,
		`UserLoginInfoCB(const char*)(404)`,
		`mount /run/user/1000 ok`,
		`msg="speaker restart requested by the app or phone: restarting the agent only"`,
		`kernel="Linux version 3.14.43 (<email>) (gcc version 4.8.3)" arch=arm`,
		// An ordinary last line of a log is not the rest of a document.
		`{"tail":["Dec 30 BoseApp A:INFO first email","Dec 30 BoseApp A:INFO last line"],"after":1}`,
		`{"log":"mail\nDec 30 BoseApp A:INFO last line","after":1}`,
		`Dec 30 BoseApp A:INFO userinfo state: "PLAYING", other: "x"`,
	} {
		if got := ScrubPII(in); got != in {
			t.Errorf("%q\nbecame %q", in, got)
		}
	}
}

func TestDebugStateMasksPersonalFields(t *testing.T) {
	got := DebugState(map[string]any{
		"email": "kim.doe@example.com", "firstName": "Marigold", "birthday": float64(19710203),
		"box_syslog_deezer": map[string]any{"lines": []any{userCall + userDoc}},
		"name":              "Radio Example",
	})
	b, _ := json.Marshal(got)
	for _, l := range append([]string{"19710203", "kim.doe"}, userLeaks...) {
		if strings.Contains(string(b), l) {
			t.Errorf("%q survived: %s", l, b)
		}
	}
	if got["email"] != MaskAccount("kim.doe@example.com") || got["name"] != "Radio Example" {
		t.Errorf("debug state = %s", b)
	}
}

// deezerDoc has every field Deezer's user document has, with invented values.
const deezerDoc = `{"id":987650001,"name":"quillfeather","lastname":"Zebedee","firstname":"Marigold","email":"mari.zeb@post.example.com","status":2,"birthday":"1971-02-03","inscription_date":"2009-08-07","gender":"F","link":"https:\/\/www.deezer.com\/profile\/987650001","picture":"https:\/\/api.deezer.com\/user\/987650001\/image","picture_small":"https:\/\/cdn-images.example.net\/images\/user\/98765fedcba0123\/56x56-000000-80-0-0.jpg","picture_medium":"https:\/\/cdn-images.example.net\/images\/user\/98765fedcba0123\/250x250-000000-80-0-0.jpg","picture_big":"https:\/\/cdn-images.example.net\/images\/user\/98765fedcba0123\/500x500-000000-80-0-0.jpg","picture_xl":"https:\/\/cdn-images.example.net\/images\/user\/98765fedcba0123\/1000x1000-000000-80-0-0.jpg","country":"XK","lang":"XK","is_kid":false,"explicit_content_level":"explicit_display","explicit_content_levels_available":["explicit_display","explicit_hide"],"tracklist":"https:\/\/api.deezer.com\/user\/987650001\/flow","type":"user"}`

func TestAFullUserDocumentSplitAtEveryPoint(t *testing.T) {
	t.Parallel()
	const next = "\nDec 30 10:00:00 STSCertified DeezerClient:INFO "
	leaks := []string{"98765", "50001", "fedcba", "cba012", "quill", "feather", "Zebe", "Marig", "gold", "mari.", "example.com", "1971", "02-03", "2009"}
	for cut := 1; cut < len(deezerDoc); cut++ {
		first, second := userCall+deezerDoc[:cut], strings.TrimPrefix(next, "\n")+deezerDoc[cut:]
		for name, got := range map[string]string{
			"one text":     ScrubPII(first + "\n" + second),
			"line by line": ScrubPII(first) + "\n" + ScrubPII(second),
			"speaker":      MaskAccountDetails(first) + "\n" + MaskAccountDetails(deezerDoc[cut:]),
		} {
			for _, l := range leaks {
				if strings.Contains(got, l) {
					t.Fatalf("%s, split at %d: %q survived: %s", name, cut, l, got)
				}
			}
		}
	}
}

func TestAPictureOfAnArtistTakesNothingElseAlong(t *testing.T) {
	got := ScrubPII(`{"id":4711,"name":"Example Band","picture_small":"https://cdn.example.net/images/artist/abc/56x56.jpg"}`)
	if !strings.Contains(got, `"id":4711,"name":"Example Band"`) {
		t.Errorf("the artist is gone: %s", got)
	}
}

func TestPasswordsAreMaskedWhateverTheirLength(t *testing.T) {
	for _, in := range []string{
		`{"password":"hunter2"}`, `{"passwd":"hunter2"}`, `{"pass":"hunter2"}`, `{"pwd":"hunter2"}`,
		`{"password":"<hunter2"}`, `{"log":"{\"pass\":\"hunter2\"}"}`, `<a><pwd>hunter2</pwd></a>`,
	} {
		checkClean(t, "password", in, ScrubPII(in), []string{"hunter2"})
	}
	if got := ScrubPII(`{"password":4711}`); got != `{"password":"***"}` {
		t.Errorf("numeric password: %s", got)
	}
}

func TestUserIDsInAddresses(t *testing.T) {
	for _, in := range []string{
		"GET https://api.example.net/user/4321/flow", "HTTPS://API.EXAMPLE.NET/USER/4321/IMAGE",
		`https:\/\/www.example.net\/profile\/4321`, "http://cdn.example.net/images/user/4321ab/56x56.jpg",
	} {
		checkClean(t, "address", in, ScrubPII(in), []string{"4321"})
	}
}

func TestFirmwareMessagesCutAtTheEnd(t *testing.T) {
	for in, want := range map[string]string{
		"login failed for kim.doe@exam":                   "login failed for " + MaskAccount("kim.doe@exam"),
		"login failed for kim.doe@":                       "login failed for " + MaskAccount("kim.doe@"),
		"account stick@local":                             "account stick@local",
		"open http://s.example.org/live@128.mp3":          "open http://s.example.org/live@128.mp3",
		"Pdo: No PDO found for name=98765432":             "Pdo: No PDO found for name=" + MaskAccount("98765432"),
		"Pdo: No PDO found for name=SystemConfig":         "Pdo: No PDO found for name=SystemConfig",
		"X::UserInfoCB(const char*)(98765432, quill)":     "X::UserInfoCB(const char*)(***)",
		"X::UserInfoCB(const char*)('3351')":              "X::UserInfoCB(const char*)('3351')",
		"HSM TUNEIN(playing station): Handle() >> Active": "HSM TUNEIN(playing station): Handle() >> Active",
		"SPOTIFY(logged out)":                             "SPOTIFY(logged out)",
		"source SPOTIFY(idle) now":                        "source SPOTIFY(idle) now",
		"DEEZER(quillfeather)Hsm::Init() > LoggedOut":     "DEEZER(" + MaskAccount("quillfeather") + ")Hsm::Init() > LoggedOut",
	} {
		if got := MaskAccountDetails(in); got != want {
			t.Errorf("%q\nbecame %q\nwant   %q", in, got, want)
		}
	}
}

func TestStreamAddressesWithAnAtSignStay(t *testing.T) {
	for _, in := range []string{
		"http://s.example.org/live@128.mp3", "url=http://s.example.org/live@128.mp3 slot=2",
		"http://s.example.org/live@128.mp3...", "http://s.example.org/a@2x.png4",
	} {
		if got := ScrubPII(in); got != in {
			t.Errorf("%q became %q", in, got)
		}
	}
	got := ScrubPII("kim@example.com,jo@example.org kim@example.com.1")
	if strings.Contains(got, "example") {
		t.Errorf("an address survived: %q", got)
	}
}

// One long line must cost time in proportion to its length: a speaker does
// this on a slow processor.
func TestALongLineIsReadInLinearTime(t *testing.T) {
	esc, _ := json.Marshal(strings.Repeat("Dec 30 A B:INFO email x\n", 2000))
	for name, unit := range map[string]string{
		"attributes": "email=a birthday=b ", "elements": "<email>a", "closed elements": "<a></a><email>a<b>",
		"fields": `{"email":1}`, "open fields": `"email":[],`, "callbacks": "UserInfoCB(x)(1) ",
		"callback documents": `UserInfoCB(x)({"a":[]} `, "prefixes": "A:INFO email ",
	} {
		run := func(n int) time.Duration {
			s := strings.Repeat(unit, n/len(unit))
			best := time.Hour
			for i := 0; i < 2; i++ {
				start := time.Now()
				scrubUserInfo(s)
				best = min(best, time.Since(start))
			}
			return best
		}
		small, big := run(16<<10), run(128<<10)
		t.Logf("%s: %v, %v", name, small, big)
		// 8 times the text; quadratic would be 64 times the time.
		if big > 30*small && big > 500*time.Millisecond {
			t.Errorf("%s: 16 KB took %v, 128 KB took %v", name, small, big)
		}
	}
	start := time.Now()
	scrubUserInfo(string(esc))
	t.Logf("escaped log: %v", time.Since(start))
}

// A marker the 8 KB limit cuts through made the pass run past its own end.
func TestNoTextMakesThePassPanic(t *testing.T) {
	for n := maxDocument - 40; n <= maxDocument+40; n++ {
		in := "Dec 30 lisa A:INFO " + strings.Repeat("x", n) + ":INFO rest"
		if got := scrubUserInfo(in); got != in {
			t.Fatalf("%d: an ordinary line changed", n)
		}
		maskAll(in)
	}
	parts := []string{
		":INFO ", ":INFO]", "UserInfoCB(x)(", "{", "}", `"`, `\"`, `\\\"`, "&quot;", `\u0026quot;`, `\u0022`, "\\", "n", "\n",
		`"email":`, `\"birthday\":\"`, "&quot;name&quot;:", `","firstname":"`, "firstName=", "email: ", "<email>", "</email>",
		"&lt;pwd&gt;", "kim@example.com", "a%40b", "@", "...", "//", "://", "images/user/", "run/user/", "DEEZER(", ")", ",", ":", "98765", " ", "\xff", "\u00fc",
	}
	rnd := rand.New(rand.NewPCG(2829, 2940))
	for i := 0; i < 3000; i++ {
		var b strings.Builder
		for j := rnd.IntN(25); j >= 0; j-- {
			b.WriteString(parts[rnd.IntN(len(parts))])
			if i%50 == 0 && rnd.IntN(4) == 0 { // markers near the limits
				b.WriteString(strings.Repeat("x", []int{maxValue, maxDocument}[rnd.IntN(2)]-rnd.IntN(40)))
			}
		}
		maskAll(b.String())
	}
}

// maskAll runs the passes without the net that catches a panic.
func maskAll(s string) {
	scrubPIIUnguarded(s)
	maskAccountDetailsUnguarded(s)
}

// Text whose masking fails is withheld, never handed out as it was.
func TestALineThatCannotBeMaskedIsWithheld(t *testing.T) {
	fail := func(s string) string {
		if strings.Contains(s, "Marigold") {
			panic("test")
		}
		return strings.ToUpper(s)
	}
	if got := guarded("first\nMarigold\nlast", fail); got != "FIRST\n"+withheldMark+"\nLAST" {
		t.Errorf("got %q", got)
	}
	if got := guarded("Marigold", fail); got != withheldMark {
		t.Errorf("got %q", got)
	}
}

func TestAccountNumbersInBracketsAndHarmlessValues(t *testing.T) {
	for _, in := range []string{"DEEZER(98765432)", "DEEZER(98765432) is active", "DEEZER(98765432) >> x"} {
		checkClean(t, "brackets", in, ScrubPII(in), []string{"98765432"})
	}
	for _, in := range []string{
		"SPOTIFY(idle) >> x", "TUNEIN(3)", "agent user/5.0", "GET /profile/1/desc.xml", `{"pass":12,"fail":0}`,
		`{"pwd":"/mnt/nv/streborn"}`, `B A:INFO "PLAY_STATE"`, `B A:INFO "PLAY_STATE","STOP_STATE"`, `B A:INFO : "PLAY_STATE"`,
	} {
		if got := ScrubPII(in); got != in {
			t.Errorf("%q became %q", in, got)
		}
	}
}

// Wi-Fi keys and PINs are often nothing but digits.
func TestAPasswordOfDigitsIsMasked(t *testing.T) {
	for _, key := range []string{"pass", "pwd", "password", "passwd"} {
		for _, v := range []string{"123", "4711", "98765432"} {
			for _, in := range []string{
				`{"` + key + `":"` + v + `"}`, `{"log":"{\"` + key + `\":\"` + v + `\"}"}`,
				`<a><` + key + `>` + v + `</` + key + `></a>`,
				key + "=" + v, key + `="` + v + `" next=1`, `{"log":"` + key + `=\"` + v + `\" x"}`,
			} {
				checkClean(t, "digits", in, ScrubPII(in), []string{v})
			}
		}
		for _, v := range []string{"4711", "98765432"} {
			in := `{"` + key + `":` + v + `}`
			checkClean(t, "number", in, ScrubPII(in), []string{v})
		}
	}
	for _, in := range []string{`{"pass":3,"fail":0}`, `{"pass":123}`, `{"pwd":"/mnt"}`, "<a><pwd>/mnt/nv</pwd></a>", "pass=/mnt/nv", "bypass=12 password_length=37"} {
		if got := ScrubPII(in); got != in {
			t.Errorf("%q became %q", in, got)
		}
	}
}
