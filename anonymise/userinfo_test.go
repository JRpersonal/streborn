package anonymise

import (
	"encoding/json"
	"strings"
	"testing"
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
