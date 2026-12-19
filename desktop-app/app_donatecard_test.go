package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func withUIPrefsAt(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ST Reborn", "ui-prefs.json")
	old := uiPrefsPathFn
	uiPrefsPathFn = func() (string, error) { return path, nil }
	t.Cleanup(func() { uiPrefsPathFn = old })
	return path
}

func TestDonateCardNeverStoredIsEmpty(t *testing.T) {
	withUIPrefsAt(t)
	if got := (&App{}).GetDonateCard(); got != "" {
		t.Fatalf("GetDonateCard on a fresh install = %q, want \"\"", got)
	}
}

func TestDonateCardRoundTripsEveryLook(t *testing.T) {
	withUIPrefsAt(t)
	a := &App{}
	for _, look := range []string{"cup", "card", "cup"} {
		if err := a.SetDonateCard(look); err != nil {
			t.Fatalf("SetDonateCard(%q): %v", look, err)
		}
		if got := a.GetDonateCard(); got != look {
			t.Fatalf("after SetDonateCard(%q), GetDonateCard = %q", look, got)
		}
	}
}

func TestDonateCardRefusesUnknownLooks(t *testing.T) {
	path := withUIPrefsAt(t)
	a := &App{}
	for _, bad := range []string{"", "Card", "hidden", "1", "line"} {
		if err := a.SetDonateCard(bad); err == nil {
			t.Errorf("SetDonateCard(%q) = nil, want an error", bad)
		}
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("a refused look wrote the file (stat err %v)", err)
	}
}

func TestDonateCardKeepsOtherPrefsAndIgnoresJunk(t *testing.T) {
	path := withUIPrefsAt(t)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"other": 3, "donateCard": "sideways"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	a := &App{}
	if got := a.GetDonateCard(); got != "" {
		t.Fatalf("an unknown stored look = %q, want \"\"", got)
	}
	if err := a.SetDonateCard("cup"); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if m["other"] != float64(3) || m["donateCard"] != "cup" {
		t.Fatalf("file after SetDonateCard = %s", b)
	}

	if err := os.WriteFile(path, []byte("not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := a.GetDonateCard(); got != "" {
		t.Fatalf("a broken file = %q, want \"\"", got)
	}
	if err := a.SetDonateCard("cup"); err != nil {
		t.Fatalf("SetDonateCard over a broken file: %v", err)
	}
	if got := a.GetDonateCard(); got != "cup" {
		t.Fatalf("after rewriting a broken file, GetDonateCard = %q", got)
	}
}

// An earlier build (v1.20.x) had a third look, the quiet line, between the
// card and the cup. A card folded that far stays folded: "line" reads as "cup".
func TestDonateCardReadsTheOldLineAsTheCup(t *testing.T) {
	path := withUIPrefsAt(t)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"donateCard": "line"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := (&App{}).GetDonateCard(); got != "cup" {
		t.Fatalf("a stored \"line\" = %q, want \"cup\"", got)
	}
}
