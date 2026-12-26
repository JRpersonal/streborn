package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
)

func TestReleaseVersionShape(t *testing.T) {
	for _, v := range []string{"v1.16.1", "v0.9.20", "v1.0.19-preview.1", "v10.200.3000"} {
		if !validReleaseVersion(v) {
			t.Errorf("%q refused, want accepted", v)
		}
	}
	for _, v := range []string{
		"", "1.16.1", "V1.16.1", "v1.16", "v1.16.1.2", "v1.16.1-rc.1", "v1.16.1-preview",
		"v1.16.1/../../evil", "v1.16.1/", "v1.16.1?x=1", "v1.16.1#x", " v1.16.1", "v1.16.1\n",
		"../v1.16.1", "v1.16.1%2f..",
	} {
		if validReleaseVersion(v) {
			t.Errorf("%q accepted, want refused", v)
		}
	}
}

func testManifest(version, url, filename string) releaseManifest {
	m := releaseManifest{Version: version, Artifacts: map[string]struct {
		URL      string `json:"url"`
		SHA256   string `json:"sha256"`
		Filename string `json:"filename"`
	}{}}
	a := m.Artifacts["desktop_windows"]
	a.URL, a.SHA256, a.Filename = url, "ABCDEF", filename
	m.Artifacts["desktop_windows"] = a
	return m
}

const goodURL = "https://github.com/JRpersonal/streborn/releases/download/v1.16.1/STR-Windows.exe"

func TestANormalReleaseIsAccepted(t *testing.T) {
	got, err := pickReleaseAsset(testManifest("v1.16.1", goodURL, "STR-Windows.exe"), "v1.16.1", []string{"desktop_windows"})
	if err != nil {
		t.Fatal(err)
	}
	if got.URL != goodURL || got.Filename != "STR-Windows.exe" || got.SHA256 != "abcdef" || got.Version != "v1.16.1" {
		t.Fatalf("asset %+v", got)
	}
	// An artifact without a filename is fine: the staged name comes from the
	// version.
	if _, err := pickReleaseAsset(testManifest("v1.16.1", goodURL, ""), "v1.16.1", []string{"desktop_windows"}); err != nil {
		t.Fatalf("no filename: %v", err)
	}
}

func TestUpdateRefusesFilesThatAreNotTheReleasesOwn(t *testing.T) {
	keys := []string{"desktop_windows"}
	cases := []struct {
		name string
		m    releaseManifest
		ver  string
	}{
		{"manifest of another version", testManifest("v1.16.2", strings.Replace(goodURL, "v1.16.1", "v1.16.2", 1), "STR-Windows.exe"), "v1.16.1"},
		{"older manifest", testManifest("v1.15.0", strings.Replace(goodURL, "v1.16.1", "v1.15.0", 1), "STR-Windows.exe"), "v1.16.1"},
		{"foreign host", testManifest("v1.16.1", "https://example.org/STR-Windows.exe", "STR-Windows.exe"), "v1.16.1"},
		{"another repository", testManifest("v1.16.1", "https://github.com/someone/streborn/releases/download/v1.16.1/STR-Windows.exe", "STR-Windows.exe"), "v1.16.1"},
		{"look-alike host", testManifest("v1.16.1", "https://github.com.example.org/JRpersonal/streborn/releases/download/v1.16.1/STR-Windows.exe", "STR-Windows.exe"), "v1.16.1"},
		{"plain http", testManifest("v1.16.1", strings.Replace(goodURL, "https://", "http://", 1), "STR-Windows.exe"), "v1.16.1"},
		{"another release's file", testManifest("v1.16.1", strings.Replace(goodURL, "/v1.16.1/", "/v1.0.0/", 1), "STR-Windows.exe"), "v1.16.1"},
		{"subfolder", testManifest("v1.16.1", strings.Replace(goodURL, "STR-Windows.exe", "x/STR-Windows.exe", 1), "STR-Windows.exe"), "v1.16.1"},
		{"climbing URL", testManifest("v1.16.1", strings.Replace(goodURL, "STR-Windows.exe", "../v1.0.0/STR-Windows.exe", 1), "STR-Windows.exe"), "v1.16.1"},
		{"encoded URL", testManifest("v1.16.1", strings.Replace(goodURL, "STR-Windows.exe", "..%2fx.exe", 1), "STR-Windows.exe"), "v1.16.1"},
		{"query", testManifest("v1.16.1", goodURL+"?redirect=https://example.org", "STR-Windows.exe"), "v1.16.1"},
		{"path filename", testManifest("v1.16.1", goodURL, "../../Startup/STR-Windows.exe"), "v1.16.1"},
		{"backslash filename", testManifest("v1.16.1", goodURL, `..\..\evil.exe`), "v1.16.1"},
		{"absolute filename", testManifest("v1.16.1", goodURL, "/etc/evil"), "v1.16.1"},
		{"drive filename", testManifest("v1.16.1", goodURL, "C:evil.exe"), "v1.16.1"},
		{"dot-dot filename", testManifest("v1.16.1", goodURL, ".."), "v1.16.1"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got, err := pickReleaseAsset(c.m, c.ver, keys); err == nil {
				t.Fatalf("accepted %+v", got)
			}
		})
	}
}

func TestResolveUpdateAssetRefusesABadVersionBeforeFetching(t *testing.T) {
	a := &App{}
	for _, v := range []string{"", "1.16.1", "v1.16.1/../../x", "latest"} {
		if _, err := a.ResolveUpdateAsset(v); err == nil || !strings.Contains(err.Error(), "not a release version") {
			t.Errorf("%q: err = %v, want refused as not a release version", v, err)
		}
	}
}

// The update check shows a banner only for a release tag.
func TestCheckAppUpdateIgnoresAVersionThatIsNotAReleaseTag(t *testing.T) {
	var version string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"version": version, "downloadUrl": "https://st-reborn.de/#download"})
	}))
	defer srv.Close()
	t.Setenv("STR_NO_UPDATE_CHECK", "")
	t.Setenv("STR_UPDATE_MANIFEST_URL", srv.URL)
	a := &App{}
	for _, v := range []string{"v999.0.0/../../x", "999.0.0", "v999.0.0-evil"} {
		version = v
		m, err := a.CheckAppUpdate()
		if err != nil {
			t.Fatalf("%q: %v", v, err)
		}
		if len(m) != 0 {
			t.Errorf("%q offered as an update: %v", v, m)
		}
	}
	version = "v999.0.0"
	m, err := a.CheckAppUpdate()
	if err != nil {
		t.Fatal(err)
	}
	if m["version"] != "v999.0.0" {
		t.Fatalf("a newer release tag was not offered: %v", m)
	}
}

// A finished app update is reported once with the new version and the way it
// came, and says nothing the update check does not already say. The opt-out of
// the update check silences it too.
func TestReportUpdateDownload(t *testing.T) {
	var got []url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		got = append(got, r.URL.Query())
	}))
	defer srv.Close()
	t.Setenv("STR_UPDATE_MANIFEST_URL", srv.URL)
	a := &App{}

	t.Setenv("STR_NO_UPDATE_CHECK", "1")
	a.reportUpdateDownload("v1.24.0", updateViaApp)
	if len(got) != 0 {
		t.Fatalf("reported in spite of the opt-out: %v", got)
	}

	t.Setenv("STR_NO_UPDATE_CHECK", "")
	a.reportUpdateDownload("v1.24.0", updateViaApp)
	if len(got) != 1 {
		t.Fatalf("got %d reports, want 1", len(got))
	}
	q := got[0]
	if q.Get("ev") != "update-download" || q.Get("to") != "v1.24.0" || q.Get("via") != "app" {
		t.Errorf("report names the wrong update: %v", q)
	}
	for k := range q {
		if !slices.Contains([]string{"v", "b", "os", "arch", "lang", "ev", "to", "via"}, k) {
			t.Errorf("report sends %q, which the privacy text does not name", k)
		}
	}
}
