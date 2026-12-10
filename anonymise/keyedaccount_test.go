package anonymise

import (
	"encoding/json"
	"strings"
	"testing"
)

// #2451: a bundle exported with "Anonymized: true" carried a Spotify username
// in clear, twice, in lines shaped exactly like the one below. The account was
// judged by its shape, and a legacy Spotify username (a short lower-case
// handle, no dot, no '@', not all digits) has the shape of a socket label.
// Account keys are now masked by the KEY. Every name in these tests is
// invented.
func TestShortLegacyUsernameOnAccountIsMasked_Regression2451(t *testing.T) {
	const line = `spotify preset save: stored host=192.0.2.30 slot=2 name="X" account=jdoe`
	got := ScrubPII(line)
	if strings.Contains(got, "jdoe") {
		t.Fatalf("the username survived:\n in: %s\nout: %s", line, got)
	}
	want := `account=` + MaskAccount("jdoe")
	if !strings.HasSuffix(got, want) {
		t.Errorf("expected the line to end in %q:\n%s", want, got)
	}
	// What the line is read for stays.
	for _, keep := range []string{"spotify preset save: stored", "slot=2", `name="X"`, "192.0.2.30"} {
		if !strings.Contains(got, keep) {
			t.Errorf("%q was lost:\n%s", keep, got)
		}
	}
}

// Short handles under every key the code uses for an account, in every form
// a log line writes them: slog text, quoted, JSON, a %+v struct, and the
// escaped form of a forwarded engine line.
func TestShortUsernamesAreMaskedUnderEveryAccountKey(t *testing.T) {
	names := []string{"jdoe", "mike77", "spotifyfan", "ab", "kim_r"}
	shapes := []string{
		`msg="x" account=%s`,
		`msg="x" account="%s" slot=1`,
		`msg="x" sourceAccount=%s`,
		`msg="x" user=%s`,
		`msg="x" username=%s`,
		`msg="x" wantAccount=%s sessionUser=%s`,
		`msg="x" keyAccount=%s playsAs=%s loggedIn=%s`,
		`msg="x" owner=%s`,
		`msg="x" spotifyUser=%s`,
		`{"account":"%s","slot":2}`,
		`{"username": "%s"}`,
		`{Slot:2 Name:X Account:%s}`,
		`line="msg=\"y\" account=\"%s\""`,
	}
	for _, n := range names {
		for _, shape := range shapes {
			in := strings.ReplaceAll(shape, "%s", n)
			got := ScrubPII(in)
			if containsWord(got, n) {
				t.Errorf("%q survived\n in: %s\nout: %s", n, in, got)
			}
			if !strings.Contains(got, MaskAccount(n)) {
				t.Errorf("expected the token %s\n in: %s\nout: %s", MaskAccount(n), in, got)
			}
		}
	}
}

// containsWord reports whether name appears in s as a whole token, so a
// two-letter name is not "found" inside a hash or a key.
func containsWord(s, name string) bool {
	for i := 0; ; {
		j := strings.Index(s[i:], name)
		if j < 0 {
			return false
		}
		j += i
		before := j == 0 || !isWordByte(s[j-1])
		after := j+len(name) == len(s) || !isWordByte(s[j+len(name)])
		if before && after {
			return true
		}
		i = j + 1
	}
}

func isWordByte(b byte) bool {
	return b == '_' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

// The shapes the old value judgement already caught stay caught, and come out
// as the same token whichever key or form carried them.
func TestMailAndNumericAccountsAreMasked(t *testing.T) {
	for _, id := range []string{"kim.doe@example.com", "1234567890", "listener@example.com"} {
		ins := []string{
			`msg="x" account=` + id,
			`msg="x" user=` + id,
			`{"account":"` + id + `"}`,
		}
		if strings.Contains(id, "@") {
			// An address is recognised anywhere; a bare number only under a key.
			ins = append(ins, `mail `+id+` in free text`)
		}
		for _, in := range ins {
			got := ScrubPII(in)
			if strings.Contains(got, id) {
				t.Errorf("%q survived\n in: %s\nout: %s", id, in, got)
			}
			if !strings.Contains(got, MaskAccount(id)) && !strings.Contains(id, "@") {
				t.Errorf("expected %s\n in: %s\nout: %s", MaskAccount(id), in, got)
			}
		}
	}
	// A mail address gets one token in free text and under a key.
	free := ScrubPII(`mail kim.doe@example.com here`)
	keyed := ScrubPII(`account=kim.doe@example.com`)
	tok := MaskAccount("kim.doe@example.com")
	if !strings.Contains(free, tok) || !strings.Contains(keyed, tok) {
		t.Errorf("one address, two tokens:\nfree:  %s\nkeyed: %s\nwant:  %s", free, keyed, tok)
	}
}

// Masking by key must not cost the values that name nobody: socket labels,
// firmware placeholders, the shape and origin words STR logs instead of an
// account, a component's two-letter partial mask, booleans, and prose.
func TestImpersonalValuesUnderAccountKeysStayReadable(t *testing.T) {
	keep := []string{
		`msg="source changed" account=AUX`,
		`msg="source changed" account=AUX1`,
		`msg="source changed" account=TV`,
		`msg="source changed" account=CBL-Sat`,
		`msg="source changed" account=HDMI_1`,
		`sourceAccount="SpotifyConnectUserName" status="UNAVAILABLE"`,
		`msg="us-services: removed" account=email secretType=token`,
		`msg="us-services: removed" account=digits`,
		`msg="us-services: account removed" account=carried-over sent=true`,
		`msg="us-services: account removed" account=registration`,
		`msg="pandora: station list read" account=li*** status=200`,
		`msg="spotify: recall start" loggedIn=true`,
		`msg="marge group" canonical=false`,
		`msg="x" account=""`,
		`msg="the speaker has no account: it was never linked"`,
		`{"account":12345.5e`, // not JSON at all, must not crash or grow
	}
	for _, in := range keep[:len(keep)-1] {
		if got := ScrubPII(in); got != in {
			t.Errorf("an impersonal value was changed\n in: %s\nout: %s", in, got)
		}
	}
	_ = ScrubPII(keep[len(keep)-1])
}

// A number under an account key in encoded JSON is masked and written back as
// a string, so the document still parses.
func TestNumericAccountInEncodedJSONKeepsTheDocumentValid(t *testing.T) {
	in := `{"account":1234567890,"slot":2,"user":{"x":1},"loggedIn":true,"owner":null}`
	got := ScrubPII(in)
	var v map[string]any
	if err := json.Unmarshal([]byte(got), &v); err != nil {
		t.Fatalf("the scrub broke the JSON: %v\n%s", err, got)
	}
	if v["account"] != MaskAccount("1234567890") {
		t.Errorf("account = %v, want %s", v["account"], MaskAccount("1234567890"))
	}
	if v["loggedIn"] != true || v["owner"] != nil || v["slot"] != float64(2) {
		t.Errorf("a non-account literal was changed: %s", got)
	}
}

// The structured walker (the speaker's phone diagnostic and the desktop
// bundle's debugState) masks account fields by key as well, with the token
// the text pass writes, and takes the displayName of a linked account with it.
func TestDebugStateMasksAccountFieldsByKey(t *testing.T) {
	in := map[string]any{
		"presets": []any{
			map[string]any{"slot": float64(2), "name": "Morning Mix", "account": "jdoe"},
			map[string]any{"slot": float64(3), "name": "Kitchen Radio", "account": ""},
		},
		"usServices": map[string]any{
			"PANDORA": map[string]any{"status": "READY", "displayName": "Kim Doe", "hasAccount": "true"},
			"AMAZON":  map[string]any{"status": "UNAVAILABLE", "displayName": "Amazon Music", "hasAccount": "false"},
		},
		"blocked":   []any{map[string]any{"account": "mike77", "kind": "refused"}},
		"deezer":    map[string]any{"account": float64(1234567890), "secretType": "token"},
		"aux":       map[string]any{"sourceAccount": "AUX", "displayName": "AUX IN"},
		"agent_log": `level=INFO msg="spotify preset recalled" slot=2 name="Morning Mix" account=jdoe`,
	}
	out := DebugState(in)
	b, _ := json.Marshal(out)
	got := string(b)
	for _, leak := range []string{"jdoe", "mike77", "Kim Doe", "1234567890"} {
		if strings.Contains(got, leak) {
			t.Errorf("%q survived:\n%s", leak, got)
		}
	}
	for _, keep := range []string{"Morning Mix", "Kitchen Radio", "Amazon Music", `"AUX"`, "AUX IN", "refused", "READY"} {
		if !strings.Contains(got, keep) {
			t.Errorf("%q was lost:\n%s", keep, got)
		}
	}
	// One account, one token, in the JSON field and in the log line beside it.
	tok := MaskAccount("jdoe")
	if strings.Count(got, tok) != 2 {
		t.Errorf("expected %s twice (field and log line):\n%s", tok, got)
	}
}

// One account carries one token in a bundle, whichever field or form names
// it: a log attribute, a JSON field, a Spotify URI, a differently cased copy,
// and a value that went through two passes.
func TestOneAccountOneTokenAcrossFields(t *testing.T) {
	tok := MaskAccount("jdoe")
	forms := map[string]string{
		"log attribute":    ScrubPII(`account=jdoe`),
		"user attribute":   ScrubPII(`user=JDoe`),
		"spotify uri":      ScrubPII(`uri=spotify:user:jdoe:playlist:x`),
		"json field":       ScrubPII(`{"account":"jdoe"}`),
		"second pass":      ScrubPII(ScrubPII(`wantAccount=jdoe`)),
		"firmware getter":  ScrubPII(`SpGetCanonicalUsername [returned value: jdoe]`),
		"already masked":   MaskAccount(MaskAccount("jdoe")),
		"structured field": DebugState(map[string]any{"account": "jdoe"})["account"].(string),
	}
	for where, got := range forms {
		if !strings.Contains(got, tok) {
			t.Errorf("%s: expected %s, got %s", where, tok, got)
		}
	}
}

func TestAccountValueIsPersonal(t *testing.T) {
	cases := []struct {
		key, val string
		want     bool
	}{
		{"account", "jdoe", true},
		{"account", "AUX", false},
		{"account", "aux", true}, // labels are upper case; a lower-case handle is a person
		{"sourceAccount", "UPnPUserName", false},
		{"sourceAccount", "UUID#0123abcd/0", false},
		{"user", "mike77", true},
		{"user", "true", false},
		{"username", "ACCT#0123abcd", true},
		{"displayName", "Kitchen", false}, // not an account key: shape judgement
		{"displayName", "kim.doe", true},
	}
	for _, c := range cases {
		if got := AccountValueIsPersonal(c.key, c.val); got != c.want {
			t.Errorf("AccountValueIsPersonal(%q, %q) = %v, want %v", c.key, c.val, got, c.want)
		}
	}
}
