package marge

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Placeholders only: example.com accounts and marker secrets the leak checks
// look for.
const (
	testKeptAccount = "listener@example.com"
	testPandoraKept = "pandora-kept-secret-value"
	testIHeartKept  = "iheart-kept-secret-value"
)

// A speaker's own Sources.xml with Pandora and iHeartRadio logins, next to
// entries the kept logins must leave alone: Deezer (its own store), Spotify
// (not a carried-over cloud service) and an Amazon entry without a secret.
var usSourcesXML = `<?xml version="1.0" encoding="UTF-8" ?><sources>` +
	`<source secret="" secretType=""><sourceKey type="LOCAL_INTERNET_RADIO" account=""/></source>` +
	`<source displayName="` + testKeptAccount + `" secret="` + testPandoraKept + `" secretType="token">` +
	`<sourceKey type="PANDORA" account="` + testKeptAccount + `"/></source>` +
	`<source displayName="iHeartRadio" secret="` + testIHeartKept + `">` +
	`<sourceKey type="IHEART" account="` + testKeptAccount + `"/></source>` +
	`<source displayName="Listener" secret="deezer-secret" secretType="token">` +
	`<sourceKey type="DEEZER" account="1111111111"/></source>` +
	`<source displayName="x" secret="spotify-secret" secretType="token_version_3">` +
	`<sourceKey type="SPOTIFY" account="` + testKeptAccount + `"/></source>` +
	`<source displayName="x" secret="" secretType="token"><sourceKey type="AMAZON" account="` + testKeptAccount + `"/></source>` +
	`</sources>`

const usReflect = `[{"source":"PANDORA","account":"` + testKeptAccount + `","name":"Pandora"},` +
	`{"source":"IHEART","account":"` + testKeptAccount + `","name":"iHeartRadio"}]`

type keptFixture struct {
	dir, sourcesPath, keptPath, reflectPath, pandoraStore string
	logs                                                  *bytes.Buffer
}

func newKeptFixture(t *testing.T, sourcesXML, reflect string) keptFixture {
	t.Helper()
	dir := t.TempDir()
	f := keptFixture{
		dir:          dir,
		sourcesPath:  filepath.Join(dir, "BoseApp-Persistence", "1", "Sources.xml"),
		keptPath:     filepath.Join(dir, "streborn", "kept-logins.json"),
		reflectPath:  filepath.Join(dir, "streborn", "reflect-sources.json"),
		pandoraStore: filepath.Join(dir, "streborn", "pandora-source.json"),
		logs:         &bytes.Buffer{},
	}
	write := func(path, body string) {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if sourcesXML != "" {
		write(f.sourcesPath, sourcesXML)
	}
	if reflect != "" {
		write(f.reflectPath, reflect)
	}
	return f
}

func (f keptFixture) glob() string {
	return filepath.Join(f.dir, "BoseApp-Persistence", "*", "Sources.xml")
}

// server builds the stand-in. region "US" enables Pandora and iHeartRadio,
// "" leaves them off (a registration then goes to the generic handler and
// the carried-over entry stays in /full). withKept wires the kept logins.
func (f keptFixture) server(region string, withKept bool) *Server {
	opts := []Option{
		WithDeviceID("DEVICEID_PLACEHOLDER"),
		WithReflectSourcesPath(f.reflectPath),
		WithPandora(filepath.Join(f.dir, "streborn", "pandora-optin"), f.pandoraStore),
		WithIHeart(filepath.Join(f.dir, "streborn", "iheart-source.json")),
		WithRegion(func() string { return region }),
	}
	if withKept {
		opts = append(opts, WithKeptLogins(f.keptPath))
	}
	return New(slog.New(slog.NewTextHandler(f.logs, &slog.HandlerOptions{Level: slog.LevelDebug})), opts...)
}

func pandoraRegistration(secret string) string {
	return `<?xml version="1.0" encoding="UTF-8" ?><source>` +
		`<credential type="token">` + secret + `</credential>` +
		`<name>Pandora</name><sourceproviderid>1</sourceproviderid>` +
		`<sourcename>PANDORA</sourcename><username>` + testKeptAccount + `</username></source>`
}

func TestCaptureKeepsPandoraAndIHeartLogins(t *testing.T) {
	f := newKeptFixture(t, usSourcesXML, "")
	s := f.server("", true)
	if n := s.CaptureKeptLogins(f.glob()); n != 2 {
		t.Fatalf("kept %d logins, want 2", n)
	}
	kf := loadKeptLogins(f.keptPath)
	if len(kf.Logins) != 2 {
		t.Fatalf("store = %+v", kf.Logins)
	}
	want := map[string]string{"PANDORA": testPandoraKept, "IHEART": testIHeartKept}
	for _, k := range kf.Logins {
		if want[k.Type] != k.Secret || k.Account != testKeptAccount || k.From != "sources-file" {
			t.Fatalf("kept %+v", k)
		}
	}
	if runtime.GOOS != "windows" {
		fi, err := os.Stat(f.keptPath)
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != 0o600 {
			t.Fatalf("store mode %v, want 0600", fi.Mode().Perm())
		}
	}
	// A second start with the same logins writes nothing.
	before, _ := os.ReadFile(f.keptPath)
	s.CaptureKeptLogins(f.glob())
	after, _ := os.ReadFile(f.keptPath)
	if !bytes.Equal(before, after) {
		t.Fatal("unchanged logins were rewritten")
	}
}

func TestCaptureWithoutAServiceSecretWritesNothing(t *testing.T) {
	for name, xmlDoc := range map[string]string{
		"no file":        "",
		"deezer only":    `<sources><source secret="x" secretType="token"><sourceKey type="DEEZER" account="1"/></source></sources>`,
		"pandora, empty": `<sources><source secret="" secretType="token"><sourceKey type="PANDORA" account="` + testKeptAccount + `"/></source></sources>`,
		"no account":     `<sources><source secret="` + testPandoraKept + `"><sourceKey type="PANDORA" account=""/></source></sources>`,
	} {
		t.Run(name, func(t *testing.T) {
			f := newKeptFixture(t, xmlDoc, "")
			if n := f.server("", true).CaptureKeptLogins(f.glob()); n != 0 {
				t.Fatalf("kept %d", n)
			}
			if _, err := os.Stat(f.keptPath); !os.IsNotExist(err) {
				t.Fatalf("a file was written: %v", err)
			}
		})
	}
}

func TestCaptureKeepsAnEarlierLoginTheFirmwareDropped(t *testing.T) {
	f := newKeptFixture(t, usSourcesXML, "")
	s := f.server("", true)
	s.CaptureKeptLogins(f.glob())
	// The firmware rewrote its file without the Pandora secret.
	if err := os.WriteFile(f.sourcesPath, []byte(`<sources><source secret=""><sourceKey type="PANDORA" account="`+testKeptAccount+`"/></source></sources>`), 0o600); err != nil {
		t.Fatal(err)
	}
	if n := s.CaptureKeptLogins(f.glob()); n != 2 {
		t.Fatalf("kept %d after the firmware dropped a secret, want 2", n)
	}
}

func TestFullHandsKeptUSLoginsBackOnlyToTheSpeaker(t *testing.T) {
	f := newKeptFixture(t, usSourcesXML, usReflect)
	s := f.server("US", true)
	s.CaptureKeptLogins(f.glob())

	own := fullFrom(t, s, "127.0.0.1:4000")
	for _, want := range []string{
		`<credential type="token">` + testPandoraKept + `</credential><name>Pandora</name><sourceproviderid>1</sourceproviderid><sourcename>PANDORA</sourcename>`,
		// No secretType in Sources.xml: rendered as "token", like Deezer.
		`<credential type="token">` + testIHeartKept + `</credential><name>iHeartRadio</name><sourceproviderid>16</sourceproviderid><sourcename>IHEART</sourcename>`,
	} {
		if !strings.Contains(own, want) {
			t.Fatalf("speaker's /full lacks %s:\n%s", want, own)
		}
	}
	if strings.Count(own, testPandoraKept) != 1 || strings.Contains(own, "spotify-secret") || strings.Contains(own, "deezer-secret") {
		t.Fatalf("unexpected credentials in /full:\n%s", own)
	}

	lan := fullFrom(t, s, "192.0.2.10:4000")
	if strings.Contains(lan, testPandoraKept) || strings.Contains(lan, testIHeartKept) {
		t.Fatalf("a LAN client got a login:\n%s", lan)
	}
	if strings.Count(lan, `<credential type="token">***</credential>`) != 2 {
		t.Fatalf("LAN /full lacks the masked credentials:\n%s", lan)
	}
}

func TestKeptLoginNeedsTheCarriedOverEntry(t *testing.T) {
	// No reflect entry: a kept login adds no source by itself (an account
	// the owner disconnected stays gone).
	f := newKeptFixture(t, usSourcesXML, "")
	s := f.server("US", true)
	s.CaptureKeptLogins(f.glob())
	own := fullFrom(t, s, "127.0.0.1:4000")
	if strings.Contains(own, testPandoraKept) || strings.Contains(own, "<sourcename>PANDORA</sourcename>") {
		t.Fatalf("/full names Pandora without a carried-over entry:\n%s", own)
	}
	// Another account of the same service keeps the empty credential.
	g := newKeptFixture(t, usSourcesXML, `[{"source":"PANDORA","account":"other@example.com","name":"Pandora"}]`)
	sg := g.server("US", true)
	sg.CaptureKeptLogins(g.glob())
	own = fullFrom(t, sg, "127.0.0.1:4000")
	if strings.Contains(own, testPandoraKept) || !strings.Contains(own, `<credential type="token"></credential><name>Pandora</name>`) {
		t.Fatalf("another account got the kept login:\n%s", own)
	}
}

func TestWithoutKeptLoginsEveryDocumentIsUnchanged(t *testing.T) {
	// A speaker without a service secret in Sources.xml: wiring the store
	// changes no document by a byte.
	f := newKeptFixture(t, `<sources><source secret="" secretType="token"><sourceKey type="PANDORA" account="`+testKeptAccount+`"/></source></sources>`, usReflect)
	with, without := f.server("US", true), f.server("US", false)
	with.CaptureKeptLogins(f.glob())
	for _, path := range []string{
		"/streaming/account/stick@local/full",
		"/streaming/account/stick@local/sources",
		"/streaming/sourceproviders",
	} {
		for _, remote := range []string{"127.0.0.1:4000", "192.0.2.10:4000"} {
			a := serve(with, http.MethodGet, path, "", remote).Body.String()
			b := serve(without, http.MethodGet, path, "", remote).Body.String()
			if a != b {
				t.Fatalf("%s from %s differs:\nwith    %s\nwithout %s", path, remote, a, b)
			}
		}
	}
}

func checkFor(st KeptLoginsStatus, typ, basis string) (KeptLoginCheckInfo, bool) {
	for _, c := range st.Checks {
		if c.Type == typ && c.Basis == basis {
			return c, true
		}
	}
	return KeptLoginCheckInfo{}, false
}

func TestRegistrationCheckAgainstTheKeptLogin(t *testing.T) {
	for name, tc := range map[string]struct {
		sources  string
		posted   string
		checked  bool
		match    bool
		handBack bool
	}{
		"match":    {usSourcesXML, testPandoraKept, true, true, true},
		"mismatch": {usSourcesXML, "a-fresh-pandora-secret", true, false, false},
		"absent":   {"", testPandoraKept, false, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			f := newKeptFixture(t, tc.sources, usReflect)
			// Not a US speaker: the registration is only recorded, so the
			// carried-over entry stays in /full and shows the fallback.
			s := f.server("", true)
			s.CaptureKeptLogins(f.glob())
			if w := serve(s, http.MethodPost, "/streaming/account/stick@local/source", pandoraRegistration(tc.posted), "127.0.0.1:4000"); w.Code != http.StatusCreated {
				t.Fatalf("registration status %d", w.Code)
			}
			st := s.KeptLoginsSnapshot()
			c, ok := checkFor(st, "PANDORA", "registration")
			if ok != tc.checked || (ok && (c.Match != tc.match || !c.SameType)) {
				t.Fatalf("check = %+v, %v", c, ok)
			}
			logs := f.logs.String()
			if tc.checked != strings.Contains(logs, "compared the two") {
				t.Fatalf("check log line present=%v, want %v:\n%s", !tc.checked, tc.checked, logs)
			}
			if tc.checked && !strings.Contains(logs, "match="+map[bool]string{true: "true", false: "false"}[tc.match]) {
				t.Fatalf("log lacks the outcome:\n%s", logs)
			}
			own := fullFrom(t, s, "127.0.0.1:4000")
			if got := strings.Contains(own, testPandoraKept); got != tc.handBack {
				t.Fatalf("/full hands the kept login back = %v, want %v:\n%s", got, tc.handBack, own)
			}
			if !tc.handBack && !strings.Contains(own, `<credential type="token"></credential><name>Pandora</name>`) {
				t.Fatalf("fallback is not the empty credential:\n%s", own)
			}
			// iHeartRadio is untouched by a Pandora result.
			if tc.sources != "" && !strings.Contains(own, testIHeartKept) {
				t.Fatalf("iHeartRadio lost its kept login:\n%s", own)
			}
			// Logged once: the same registration again adds no line.
			n := strings.Count(f.logs.String(), "compared the two")
			serve(s, http.MethodPost, "/streaming/account/stick@local/source", pandoraRegistration(tc.posted), "127.0.0.1:4000")
			if strings.Count(f.logs.String(), "compared the two") != n {
				t.Fatal("the same outcome was logged twice")
			}
		})
	}
}

func TestSourcesFileCheckAgainstTheRegisteredLogin(t *testing.T) {
	for name, tc := range map[string]struct {
		registered string
		match      bool
	}{
		"match":    {testPandoraKept, true},
		"mismatch": {"the-registered-secret", false},
	} {
		t.Run(name, func(t *testing.T) {
			f := newKeptFixture(t, usSourcesXML, usReflect)
			rec, _ := json.Marshal(nativeRecord{Username: testKeptAccount, CredentialType: "token", Credential: tc.registered})
			if err := os.WriteFile(f.pandoraStore, rec, 0o600); err != nil {
				t.Fatal(err)
			}
			s := f.server("", true)
			s.CaptureKeptLogins(f.glob())
			c, ok := checkFor(s.KeptLoginsSnapshot(), "PANDORA", "sources-file")
			if !ok || c.Match != tc.match || !c.SameType {
				t.Fatalf("check = %+v, %v", c, ok)
			}
			if _, ok := checkFor(s.KeptLoginsSnapshot(), "IHEART", "sources-file"); ok {
				t.Fatal("iHeartRadio checked without a registration")
			}
			own := fullFrom(t, s, "127.0.0.1:4000")
			if strings.Contains(own, testPandoraKept) != tc.match {
				t.Fatalf("hand-back = %v, want %v:\n%s", !tc.match, tc.match, own)
			}
			// The Sources.xml check outranks a registration check that
			// compared a fresh login with an older one.
			if tc.match {
				serve(s, http.MethodPost, "/streaming/account/stick@local/source", pandoraRegistration("a-fresh-pandora-secret"), "127.0.0.1:4000")
				if !strings.Contains(fullFrom(t, s, "127.0.0.1:4000"), testPandoraKept) {
					t.Fatal("a registration mismatch overrode the Sources.xml match")
				}
			}
		})
	}
}

func TestKeptLoginsNeverLeak(t *testing.T) {
	f := newKeptFixture(t, usSourcesXML, usReflect)
	rec, _ := json.Marshal(nativeRecord{Username: testKeptAccount, CredentialType: "token", Credential: "registered-secret-marker"})
	if err := os.WriteFile(f.pandoraStore, rec, 0o600); err != nil {
		t.Fatal(err)
	}
	s := f.server("", true)
	s.CaptureKeptLogins(f.glob())
	serve(s, http.MethodPost, "/streaming/account/stick@local/source", pandoraRegistration(testPandoraKept), "127.0.0.1:4000")
	fullFrom(t, s, "127.0.0.1:4000")

	secrets := []string{testPandoraKept, testIHeartKept, "registered-secret-marker"}
	for _, leak := range append(secrets, testKeptAccount) {
		if strings.Contains(f.logs.String(), leak) {
			t.Fatalf("log carries %q:\n%s", leak, f.logs.String())
		}
	}
	spy := serve(s, http.MethodGet, "/__spy/log", "", "192.0.2.10:4000").Body.String()
	for _, line := range append(s.RecentRequestLines(0), spy) {
		for _, leak := range secrets {
			if strings.Contains(line, leak) {
				t.Fatalf("request trail carries %q: %s", leak, line)
			}
		}
	}
	// The debug section reaches the diagnostic bundle: no login, no hash,
	// the account only masked.
	st := s.KeptLoginsSnapshot()
	js, _ := json.Marshal(st)
	for _, leak := range append(secrets, testKeptAccount) {
		if strings.Contains(string(js), leak) {
			t.Fatalf("debug section carries %q: %s", leak, js)
		}
	}
	if !st.Configured || len(st.Logins) != 2 || len(st.Checks) != 2 {
		t.Fatalf("snapshot = %s", js)
	}
	for _, l := range st.Logins {
		if l.Account != "li***@example.com" {
			t.Fatalf("account not masked: %s", js)
		}
	}
}

func TestDisconnectForgetsTheKeptLogin(t *testing.T) {
	f := newKeptFixture(t, usSourcesXML, usReflect)
	s := f.server("US", true)
	s.CaptureKeptLogins(f.glob())
	if err := s.ClearNative("PANDORA"); err != nil {
		t.Fatal(err)
	}
	kf := loadKeptLogins(f.keptPath)
	if len(kf.Logins) != 1 || kf.Logins[0].Type != "IHEART" {
		t.Fatalf("after Disconnect the store holds %+v", kf.Logins)
	}
	own := fullFrom(t, s, "127.0.0.1:4000")
	if strings.Contains(own, testPandoraKept) || strings.Contains(own, "<sourcename>PANDORA</sourcename>") {
		t.Fatalf("/full still names Pandora:\n%s", own)
	}
	if !strings.Contains(own, testIHeartKept) {
		t.Fatalf("iHeartRadio lost its kept login:\n%s", own)
	}
}

func TestUnreadableSourcesFileKeepsLoginsQuiet(t *testing.T) {
	f := newKeptFixture(t, `<sources><source secret="`+testPandoraKept+`"><sourceKey type="PANDORA"`, "")
	f.server("", true).CaptureKeptLogins(f.glob())
	if strings.Contains(f.logs.String(), testPandoraKept) {
		t.Fatalf("log carries the login:\n%s", f.logs.String())
	}
}
