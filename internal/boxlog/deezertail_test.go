package boxlog

import (
	"strings"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/anonymise"
)

// Invented line shapes: nobody has seen the firmware log a Deezer login yet
// (docs/streaming/deezer.md, A2). The placeholders are the repo's own.
const (
	lineDeezerLogin  = `Nov 21 20:01:02 taigan local0.info BoseApp[1959]: [(002011):MusicServiceAccount:INFO]setMusicServiceAccount source=DEEZER user=user@example.com`
	lineDeezerClient = `Nov 21 20:01:03 taigan local0.err BoseApp[1959]: [(002011):DeezerClient:ERROR]login failed access_token=abc123secret expires=0`
	lineDeezerPass   = `Nov 21 20:01:03 taigan local0.info BoseApp[1959]: [(002011):Sources:INFO]DEEZER credentials pass=hunter2 accepted`
)

// The Deezer tail keeps every Deezer or account-call line, apart from the raw
// tail, and only allocates once one arrives.
func TestDeezerTailKeepsTheLoginLines(t *testing.T) {
	f := newForensics()
	now := time.Date(2026, 11, 21, 20, 1, 2, 0, time.UTC)
	f.observe(lineBadURL, now)
	if f.deezer != nil {
		t.Fatal("the Deezer tail was allocated without a Deezer line")
	}
	if got := f.deezerSnapshot(); got["seen"].(uint64) != 0 || len(got["lines"].([]string)) != 0 {
		t.Fatalf("empty snapshot = %v", got)
	}
	f.observe(lineDeezerLogin, now)
	f.observe(lineDeezerClient, now)
	f.observe(lineDeezerPass, now)
	snap := f.deezerSnapshot()
	lines := snap["lines"].([]string)
	if len(lines) != 3 || snap["seen"].(uint64) != 3 {
		t.Fatalf("Deezer tail = %v", snap)
	}
	joined := strings.Join(lines, "\n")
	for _, secret := range []string{"user@example.com", "abc123secret", "hunter2"} {
		if strings.Contains(joined, secret) {
			t.Errorf("the Deezer tail carries %q: %s", secret, joined)
		}
	}
	if !strings.Contains(joined, anonymise.MaskAccount("user@example.com")) || strings.Contains(joined, "example.com") {
		t.Errorf("the account is not one token without its domain: %s", joined)
	}
	// The raw tail redacts the same way.
	if raw := strings.Join(f.tailSnapshot(), "\n"); strings.Contains(raw, "hunter2") || strings.Contains(raw, "user@example.com") {
		t.Errorf("the raw tail carries a secret: %s", raw)
	}
}

func TestDeezerTailIsBounded(t *testing.T) {
	f := newForensics()
	now := time.Now()
	for i := 0; i < deezerRingLen+25; i++ {
		f.observe(lineDeezerLogin, now)
	}
	snap := f.deezerSnapshot()
	if n := len(snap["lines"].([]string)); n != deezerRingLen {
		t.Fatalf("Deezer tail holds %d lines, want %d", n, deezerRingLen)
	}
	if snap["seen"].(uint64) != uint64(deezerRingLen+25) {
		t.Fatalf("seen = %v", snap["seen"])
	}
}

func TestRedactMasksAccountsAndTokens(t *testing.T) {
	jane := anonymise.MaskAccount("jane.doe@example.com")
	for in, want := range map[string]string{
		"login for jane.doe@example.com ok": "login for " + jane + " ok",
		"a@example.com":                     anonymise.MaskAccount("a@example.com"),
		"Authorization token: eyJhbGciOi":   "Authorization token: <secret-redacted>",
		"refresh_token=xyz rest":            "refresh_token=<secret-redacted>",
		"arl=0123456789abcdef":              "arl=<secret-redacted>",
		// BoseApp's own music-service login line (#2040).
		`STSServiceProxy::SendCreateAccountRequest(usr:jane.doe@example.com, pw:hunter2*DEEZER), resp:<proto{ user: "x"`: "STSServiceProxy::SendCreateAccountRequest(usr:" + jane + ", pw:<secret-redacted>",
		"pwd=hunter2":           "pwd=<secret-redacted>",
		"secretType=token kept": "secretType=token kept",
		"no account here":       "no account here",
	} {
		if got := Redact(in); got != want {
			t.Errorf("Redact(%q) = %q, want %q", in, got, want)
		}
	}
}

// The firmware's Deezer relogin retry names why it cannot log in: 3351 (no
// token) and 3330 (Deezer refused the token). The last code is kept for the
// deezer_login debug section and the Deezer card.
func TestDeezerRetryCodeIsRead(t *testing.T) {
	f := newForensics()
	now := time.Date(2026, 11, 22, 1, 46, 51, 0, time.UTC)
	if _, _, ok := f.deezerLastRetry(); ok {
		t.Fatal("a retry code before any line")
	}
	f.observe(`Nov 22 01:46:51 taigan local0.info STSCertified[1959]: [(002011):CDeezerStateLoggedOut:INFO]UserInfoRecreateFailureCB '3351', retry relogin timer`, now)
	if code, at, ok := f.deezerLastRetry(); !ok || code != "3351" || !at.Equal(now) {
		t.Fatalf("after 3351: %q %v %v", code, at, ok)
	}
	later := now.Add(15 * time.Second)
	f.observe(`Nov 22 01:47:06 taigan local0.info STSCertified[1959]: [(002011):CDeezerStateLoggedOut:INFO]UserInfoRecreateFailureCB '3330', retry relogin timer`, later)
	code, _, _ := f.deezerLastRetry()
	if code != "3330" {
		t.Fatalf("after 3330: %q", code)
	}
	if snap := f.deezerSnapshot(); snap["lastRetryCode"] != "3330" {
		t.Fatalf("snapshot = %v", snap)
	}
}

// The firmware logs the whole user document after a Deezer login. None of it
// may reach a section, wherever the line is cut or continued (#2829).
func TestAUserDocumentIsNeverStored(t *testing.T) {
	const head = `Dec 30 10:00:00 lisa local0.info STSCertified[1959]: [(002011):DeezerClient:INFO]`
	const call = `void CDeezerClient::UserLoginInfoCB(const char*, const Callback<Deezer::UserInfo>&, Deezer::UserInfo&, const Http::HSMResponse&)(`
	doc := `{"id":987650001,"name":"quillfeather","lastname":"Zebedee","firstname":"Marigold","email":"mari.zeb@post.example.com","status":2,"birthday":"1971-02-03","country":"XK"})`
	leaks := []string{"98765", "quill", "feather", "Zebe", "edee", "Marig", "gold", "mari", "example", "1971", "02-03"}
	f := newForensics()
	for cut := 0; cut <= len(doc); cut += 3 {
		f.observe(head+call+doc[:cut], time.Now())
	}
	// Continued on a second line from the first person field on.
	for cut := strings.Index(doc, `","firstname`); cut <= strings.Index(doc, `","country`); cut++ {
		f.observe(head+call+doc[:cut], time.Now())
		f.observe(head+doc[cut:], time.Now())
	}
	out := strings.Join(append(f.tailSnapshot(), f.deezerSnapshot()["lines"].([]string)...), "\n")
	for _, l := range leaks {
		if strings.Contains(out, l) {
			t.Errorf("%q is in the stored lines", l)
		}
	}
	if got := Redact(call + doc); !strings.Contains(got, `"status":2`) {
		t.Errorf("the status is gone: %s", got)
	}
}

// Every line of the ring passes the guard, the account pass only some.
func BenchmarkRedactPlainLine(b *testing.B) {
	for i := 0; i < b.N; i++ {
		Redact(`HandleAudioStatus BMXStateLiveRadio - status = urlid: 9 error: NONE state: PLAYING reason: NOTAPPLICABLE isEndOfTrack: false timeIntoTrack: 99 bytesIntoTrack: 9999999`)
	}
}

func BenchmarkRedactUserDocument(b *testing.B) {
	for i := 0; i < b.N; i++ {
		Redact(`{"id":987650001,"name":"quillfeather","lastname":"Zebedee","email":"mari.zeb@post.example.com","status":2,"country":"XK"})`)
	}
}
