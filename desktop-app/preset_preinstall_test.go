package main

import (
	"errors"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"
)

const testPresetsXML = `<?xml version="1.0" encoding="UTF-8" ?><presets>` +
	`<preset id="1"><ContentItem source="DEEZER" type="tracklisturl" location="/playlist/1" sourceAccount="user@example.com" isPresetable="true"><itemName>Flow</itemName></ContentItem></preset>` +
	`<preset id="2"><ContentItem source="DEEZER" type="tracklisturl" location="/radio/2" sourceAccount="user@example.com" isPresetable="true"><itemName>Jazz</itemName></ContentItem></preset>` +
	`</presets>`

type fakePreinstall struct {
	http    map[string]string // path -> body; missing = error
	ssh     string            // what the SSH read answers
	reply   string            // what the SSH write answers
	written map[string]string // speaker path -> doc
	dir     string
}

func newFakePreinstall(t *testing.T) *fakePreinstall {
	t.Helper()
	f := &fakePreinstall{http: map[string]string{}, reply: "STR_PREINSTALL_WRITTEN\n", written: map[string]string{}, dir: t.TempDir()}
	oldGet, oldRead, oldWrite, oldDir := preinstallHTTPGet, preinstallSSHRead, preinstallSSHWrite, preinstallDirFn
	preinstallHTTPGet = func(host, path string) ([]byte, error) {
		if b, ok := f.http[path]; ok {
			return []byte(b), nil
		}
		return nil, errors.New("unreachable")
	}
	preinstallSSHRead = func(host, cmd string, timeout time.Duration) (string, error) { return f.ssh, nil }
	preinstallSSHWrite = func(host, cmd string, in io.Reader, timeout time.Duration) (string, error) {
		if !strings.Contains(cmd, `[ -s "$F" ]`) {
			t.Errorf("write command %q does not keep an existing copy", cmd)
		}
		b, _ := io.ReadAll(in)
		path := strings.TrimPrefix(strings.SplitN(cmd, ";", 2)[0], "F=")
		f.written[path] = string(b)
		return f.reply, nil
	}
	preinstallDirFn = func() (string, error) { return f.dir, nil }
	t.Cleanup(func() {
		preinstallHTTPGet, preinstallSSHRead, preinstallSSHWrite, preinstallDirFn = oldGet, oldRead, oldWrite, oldDir
	})
	return f
}

func preinstallTestApp() *App { return &App{logger: slog.New(slog.NewTextHandler(io.Discard, nil))} }

// #2124: the speaker's presets and sources are kept on this computer and left
// on the speaker for the agent before the install writes anything.
func TestPreserveBoxPresetsKeepsAndSeeds(t *testing.T) {
	f := newFakePreinstall(t)
	f.http["/presets"] = testPresetsXML
	f.http["/sources"] = `<sources deviceID="AABBCCDDEEFF"><sourceItem source="DEEZER" sourceAccount="user@example.com" status="READY">x</sourceItem></sources>`
	if n := preinstallTestApp().preserveBoxPresets("192.0.2.1"); n != 2 {
		t.Fatalf("counted %d presets, want 2", n)
	}
	if f.written[boxPreinstallPresetsPath] != testPresetsXML {
		t.Errorf("presets on the speaker = %q", f.written[boxPreinstallPresetsPath])
	}
	if !strings.Contains(f.written[boxPreinstallSourcesPath], "<sources") {
		t.Errorf("sources on the speaker = %q", f.written[boxPreinstallSourcesPath])
	}
	entries, _ := os.ReadDir(f.dir)
	if len(entries) != 1 {
		t.Fatalf("%d copies on this computer, want 1", len(entries))
	}
	// The same list again is kept once.
	preinstallTestApp().preserveBoxPresets("192.0.2.1")
	if entries, _ := os.ReadDir(f.dir); len(entries) != 1 {
		t.Errorf("%d copies after a second run, want 1", len(entries))
	}
}

// A computer that cannot reach :8090 reads the list on the speaker itself.
func TestPreserveBoxPresetsFallsBackToSSH(t *testing.T) {
	f := newFakePreinstall(t)
	f.ssh = "banner\n" + testPresetsXML
	if n := preinstallTestApp().preserveBoxPresets("192.0.2.1"); n != 2 {
		t.Fatalf("counted %d presets, want 2", n)
	}
	if !strings.HasPrefix(f.written[boxPreinstallPresetsPath], "<presets>") && !strings.HasPrefix(f.written[boxPreinstallPresetsPath], "<presets") {
		t.Errorf("speaker copy not cut at the document: %q", f.written[boxPreinstallPresetsPath])
	}
}

// An empty list writes nothing anywhere.
func TestPreserveBoxPresetsEmptyListWritesNothing(t *testing.T) {
	f := newFakePreinstall(t)
	f.http["/presets"] = `<presets />`
	if n := preinstallTestApp().preserveBoxPresets("192.0.2.1"); n != 0 {
		t.Fatalf("counted %d, want 0", n)
	}
	if len(f.written) != 0 {
		t.Errorf("wrote %v for an empty list", f.written)
	}
	if entries, _ := os.ReadDir(f.dir); len(entries) != 0 {
		t.Errorf("%d copies for an empty list", len(entries))
	}
}

// Both install paths keep the presets right after the Deezer login, before
// the first write.
func TestInstallPathsPreserveBoxPresets(t *testing.T) {
	for _, file := range []string{"install_repair.go", "install_str.go"} {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		s := string(b)
		d := strings.Index(s, "a.preserveDeezerLogin(host)")
		p := strings.Index(s, "a.preserveBoxPresets(host)")
		if d < 0 || p < 0 || p < d {
			t.Errorf("%s: preserveBoxPresets missing or before the Deezer step", file)
		}
	}
}
