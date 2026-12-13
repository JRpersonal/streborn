package marge

import (
	"flag"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// updateGolden rewrites the testdata/golden files from the current output.
// Run `go test ./internal/marge/ -run TestMargeXMLGolden -update` only when a
// response format change is intended, and review the diff.
var updateGolden = flag.Bool("update", false, "rewrite the marge XML golden files")

// The golden files pin the exact bytes the four list/account answers send to
// the firmware. They were captured from the original text/template renderer,
// so the hand-written renderers are proven byte-for-byte identical, including
// the verbatim (unescaped) insertion of field values: the Preset escaping
// contract puts escaping on the caller, and the box saw raw values before.
func TestMargeXMLGolden(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	tricky := `Rock & Roll <"Live"> 'n' Bl&uuml;es`
	presets := []Preset{
		{ID: 1, CreatedOn: 1700000000, UpdatedOn: 1700000001, Source: "TUNEIN",
			Type: "stationurl", Location: "/v1/playback/station/s12345",
			SourceAccount: "", ItemName: "Radio One", ContainerArt: "https://example.com/a.png?x=1&y=2"},
		{ID: 6, CreatedOn: -5, UpdatedOn: 0, Source: "LOCAL_INTERNET_RADIO",
			Type: "stationurl", Location: "http://192.0.2.1:8888/station?u=a&b=<c>",
			SourceAccount: "user@example.com", ItemName: tricky, ContainerArt: ""},
		{ID: 12, Source: "SPOTIFY", Type: "uri", Location: "spotify:playlist:xyz",
			SourceAccount: "acct&amp;", ItemName: "Morning", ContainerArt: "https://example.com/art.png"},
	}
	sources := []SourceItem{
		{Source: "AUX", Status: "READY", IsLocal: true, MultiroomAllowed: true, DisplayName: "AUX IN"},
		{Source: "SPOTIFY", Account: "user@example.com", Status: "UNAVAILABLE", IsLocal: false, MultiroomAllowed: true, DisplayName: tricky},
		{Source: "INTERNET_RADIO", Account: "", Status: "READY", IsLocal: false, MultiroomAllowed: false, DisplayName: ""},
	}
	account := &AccountInfo{
		AccountUUID:  "1234567",
		AccountEmail: "user@example.com",
		AuthToken:    `tok&<"en">`,
		CreatedAt:    "2026-01-01T00:00:00Z",
	}

	cases := []struct {
		name   string
		render func() string
	}{
		{"presets", func() string {
			s := New(logger, WithDeviceID("device-id-here"))
			s.SetPresets(presets)
			rec := httptest.NewRecorder()
			s.respondPresets(rec)
			return rec.Body.String()
		}},
		{"presets_empty", func() string {
			s := New(logger, WithDeviceID("device-id-here"))
			rec := httptest.NewRecorder()
			s.respondPresets(rec)
			return rec.Body.String()
		}},
		{"service_availability", func() string {
			s := New(logger, WithDeviceID("device-id-here"))
			rec := httptest.NewRecorder()
			s.respondServiceAvailability(rec)
			return rec.Body.String()
		}},
		{"service_availability_custom", func() string {
			saved := DefaultServices
			defer func() { DefaultServices = saved }()
			DefaultServices = []ServiceAvailability{
				{Type: "PANDORA", Available: false, Reason: `GEO & <"X">`},
				{Type: "SPOTIFY", Available: true},
				{Type: "", Available: false, Reason: ""},
			}
			s := New(logger, WithDeviceID("device-id-here"))
			rec := httptest.NewRecorder()
			s.respondServiceAvailability(rec)
			return rec.Body.String()
		}},
		{"sources", func() string {
			s := New(logger, WithDeviceID(`dev&<"id">`), WithSources(sources))
			rec := httptest.NewRecorder()
			s.respondSources(rec)
			return rec.Body.String()
		}},
		{"sources_empty", func() string {
			s := New(logger, WithDeviceID("device-id-here"), WithSources(nil))
			s.mu.Lock()
			s.sources = nil
			s.mu.Unlock()
			rec := httptest.NewRecorder()
			s.respondSources(rec)
			return rec.Body.String()
		}},
		{"account", func() string {
			s := New(logger, WithDeviceID("device-id-here"))
			s.SetAccount(account)
			rec := httptest.NewRecorder()
			s.respondAccount(rec)
			return rec.Body.String()
		}},
		{"account_unconfigured", func() string {
			s := New(logger, WithDeviceID("device-id-here"))
			s.SetAccount(nil)
			rec := httptest.NewRecorder()
			s.respondAccount(rec)
			return rec.Body.String()
		}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.render()
			path := filepath.Join("testdata", "golden", tc.name+".xml")
			if *updateGolden {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read golden (run with -update to create): %v", err)
			}
			if got != string(want) {
				t.Fatalf("%s output differs from golden %s\n--- got ---\n%q\n--- want ---\n%q", tc.name, path, got, want)
			}
		})
	}
}
