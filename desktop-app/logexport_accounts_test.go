package main

import (
	"archive/zip"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/JRpersonal/streborn/anonymise"
)

// Invented account names in the shapes the field produces. The short
// lower-case handles are the ones #2451 was about: no dot, no '@', not all
// digits, which a value-shape judgement cannot tell from a socket label.
var bundleTestAccounts = []string{"jdoe", "mike77", "spotifyfan", "kim.doe@example.com", "1234567890"}

// The desktop app's own log, as the export reads it: app.log and the previous
// sessions. The first two lines are the exact shape of the #2451 leak.
const bundleTestAppLog = `time=2026-12-09T20:01:02Z level=INFO msg="spotify preset save: stored" host=192.0.2.30 slot=2 name="X" uri=spotify:playlist:abc account=jdoe
time=2026-12-09T20:01:09Z level=INFO msg="spotify preset save: stored" host=192.0.2.31 slot=4 name="Y" uri=spotify:album:def account=mike77
time=2026-12-09T20:02:00Z level=INFO msg="spotify: recall start" wantAccount=spotifyfan sessionUser=jdoe loggedIn=true
time=2026-12-09T20:03:00Z level=INFO msg="deezer: linked" account=1234567890 user=kim.doe@example.com
`

// TestExportedBundleCarriesNoRawAccountNames runs the real export over an app
// log holding the leaked line shape and reads the zip back.
func TestExportedBundleCarriesNoRawAccountNames(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("LOCALAPPDATA", dir)
	t.Setenv("XDG_DATA_HOME", dir)
	t.Setenv("XDG_CACHE_HOME", dir)
	t.Setenv("HOME", dir)
	logPath := LogFilePath()
	if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(logPath, []byte(bundleTestAppLog), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(logPath+".1", []byte(bundleTestAppLog), 0o644); err != nil {
		t.Fatal(err)
	}
	prevJournal := otaJournalDir
	otaJournalDir = dir
	t.Cleanup(func() { otaJournalDir = prevJournal })

	a := &App{logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	out := filepath.Join(dir, "bundle.zip")
	if _, err := a.ExportDiagnosticLogs(LogExportRequest{SavePath: out, Anonymize: true}); err != nil {
		t.Fatal(err)
	}

	zr, err := zip.OpenReader(out)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	seen := map[string]bool{}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(rc)
		rc.Close()
		seen[f.Name] = true
		for _, name := range bundleTestAccounts {
			if containsAccountName(string(b), name) {
				t.Errorf("%s carries the raw account %q:\n%s", f.Name, name, b)
			}
		}
	}
	for _, want := range []string{"app.log", "app.prev.log"} {
		if !seen[want] {
			t.Errorf("the bundle has no %s, so the test checked nothing there", want)
		}
	}
}

// containsAccountName finds name as a whole token, so "jdoe" is not "found"
// inside a hash.
func containsAccountName(s, name string) bool {
	for i := 0; ; {
		j := strings.Index(s[i:], name)
		if j < 0 {
			return false
		}
		j += i
		isWord := func(b byte) bool {
			return b == '_' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
		}
		if (j == 0 || !isWord(s[j-1])) && (j+len(name) == len(s) || !isWord(s[j+len(name)])) {
			return true
		}
		i = j + 1
	}
}

// The box side of the same bundle: box-<n>.json as the export writes it, with
// the accounts in every place a speaker hands them over (its agent log inside
// debugState, the preset list, the native-service section, /sources and the
// pre-takeover snapshot). None may survive, the document must still be valid
// JSON, and one account must carry ONE token wherever it appears.
func TestAnonymizedBoxSnapshotCarriesNoRawAccountNames(t *testing.T) {
	snap := boxSnapshot{
		Host: "192.0.2.30",
		BoseSources: `<sources deviceID="0000000000C3">` +
			`<sourceItem source="SPOTIFY" sourceAccount="jdoe" status="READY" isLocal="false">jdoe</sourceItem>` +
			`<sourceItem source="DEEZER" sourceAccount="1234567890" status="READY" isLocal="false">DeezerListener</sourceItem>` +
			`<sourceItem source="AUX" sourceAccount="AUX" status="READY" isLocal="true">AUX IN</sourceItem>` +
			`<sourceItem source="SPOTIFY" sourceAccount="SpotifyConnectUserName" status="UNAVAILABLE" isLocal="false" />` +
			`</sources>`,
		BoxSnapshot: `{"capturedAt":1750000000,"presets":[{"slot":2,"source":"SPOTIFY","sourceAccount":"mike77","name":"Morning Mix"}],` +
			`"sources":[{"source":"SPOTIFY","sourceAccount":"mike77","status":"READY","displayName":"mike77"}]}`,
		STRStatus: `{"spotify":{"account":"spotifyfan","loggedIn":true}}`,
		DebugState: map[string]any{
			"agent_log_tail": `level=INFO msg="spotify: recall start" wantAccount=jdoe sessionUser=jdoe loggedIn=true` + "\n" +
				`level=INFO msg="preset save: Spotify key about to be stored" slot=2 account=mike77`,
			"presets":    []any{`slot 2: type=spotify name="Morning Mix" codec="" stream="" uri="spotify:playlist:x" account="jdoe" items=0`},
			"usServices": map[string]any{"PANDORA": map[string]any{"status": "READY", "displayName": "kim.doe@example.com", "hasAccount": "true"}},
			"blocked":    []any{map[string]any{"account": "spotifyfan", "kind": "refused"}},
		},
		SSHFallback: &sshFallback{AgentLogNAND: `level=INFO msg="spotify preset recalled" slot=2 name="Morning Mix" account=jdoe`},
	}
	got := anonymizeSnapshot(snap)
	b, err := json.MarshalIndent(got, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	doc := string(b)
	for _, name := range bundleTestAccounts {
		if containsAccountName(doc, name) {
			t.Errorf("box-<n>.json carries the raw account %q:\n%s", name, doc)
		}
	}
	if strings.Contains(doc, "DeezerListener") {
		t.Errorf("the nickname of a linked account survived:\n%s", doc)
	}
	for _, keep := range []string{"Morning Mix", "AUX IN", `sourceAccount=\"AUX\"`, "SpotifyConnectUserName", "DEEZER"} {
		if !strings.Contains(doc, keep) {
			t.Errorf("%q was lost, and it is what the bundle is read for:\n%s", keep, doc)
		}
	}
	// The pre-takeover snapshot is re-encoded JSON inside the bundle; it must
	// still parse.
	var v any
	if err := json.Unmarshal([]byte(got.BoxSnapshot), &v); err != nil {
		t.Errorf("the snapshot is no longer JSON: %v\n%s", err, got.BoxSnapshot)
	}
	// One account, one token: jdoe in /sources (attribute and display name),
	// in the agent log and in the preset section.
	tok := anonymise.MaskAccount("jdoe")
	if n := strings.Count(doc, tok); n < 6 {
		t.Errorf("expected %s in all six places jdoe appeared, found %d:\n%s", tok, n, doc)
	}
	if n := strings.Count(doc, anonymise.MaskAccount("mike77")); n < 4 {
		t.Errorf("expected one token for mike77 in all four places, found %d:\n%s", n, doc)
	}
}
