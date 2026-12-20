package main

import (
	"encoding/json"
	"os"
	"testing"
)

func TestOSUpdateDecision(t *testing.T) {
	cases := []struct {
		name            string
		stored, current string
		known           int
		pending, record bool
	}{
		{"version unreadable", "macOS 27.2", "", 3, false, false},
		{"first install", "", "macOS 27.3", 0, false, true},
		{"first start with the feature, speakers known", "", "macOS 27.3", 2, false, true},
		{"unchanged", "macOS 27.3", "macOS 27.3", 2, false, false},
		{"updated, never a speaker", "macOS 27.2", "macOS 27.3", 0, false, true},
		{"updated with speakers known", "macOS 27.2", "macOS 27.3", 2, true, false},
		{"windows cumulative update", "Windows 10.0.26100.4061", "Windows 10.0.26100.4202", 1, true, false},
	}
	for _, c := range cases {
		p, r := osUpdateDecision(c.stored, c.current, c.known)
		if p != c.pending || r != c.record {
			t.Errorf("%s: got pending=%v record=%v, want %v %v", c.name, p, r, c.pending, c.record)
		}
	}
}

func withOSHintSeams(t *testing.T, current string, known int) string {
	t.Helper()
	path := withUIPrefsAt(t)
	oldV, oldK := currentOSVersionFn, knownSpeakerCountFn
	currentOSVersionFn = func() string { return current }
	knownSpeakerCountFn = func() int { return known }
	t.Cleanup(func() { currentOSVersionFn, knownSpeakerCountFn = oldV, oldK })
	return path
}

func storedOSVersion(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	s, _ := m[prefOSVersion].(string)
	return s
}

func TestOSUpdateHintFirstInstallRecordsQuietly(t *testing.T) {
	path := withOSHintSeams(t, "macOS 27.3", 0)
	h := (&App{}).GetOSUpdateHint()
	if h.Pending {
		t.Fatal("a first install must not show the hint")
	}
	if got := storedOSVersion(t, path); got != "macOS 27.3" {
		t.Fatalf("stored = %q, want the current version", got)
	}
}

func TestOSUpdateHintPendingUntilASpeakerAnswers(t *testing.T) {
	path := withOSHintSeams(t, "macOS 27.3", 2)
	uiPrefsMu.Lock()
	if err := setUIPrefLocked(prefOSVersion, "macOS 27.2"); err != nil {
		t.Fatal(err)
	}
	uiPrefsMu.Unlock()
	a := &App{}
	h := a.GetOSUpdateHint()
	if !h.Pending || h.Previous != "macOS 27.2" || h.Current != "macOS 27.3" || h.Platform == "" {
		t.Fatalf("hint = %+v, want pending from 27.2 to 27.3", h)
	}
	// Still unresolved: the old version stays stored, so the next start asks again.
	if got := storedOSVersion(t, path); got != "macOS 27.2" {
		t.Fatalf("stored before a speaker answered = %q, want the old version", got)
	}
	// A second start that still reaches nothing shows it again.
	if !(&App{}).GetOSUpdateHint().Pending {
		t.Fatal("the hint must come back on the next start until a speaker answers")
	}
	a.ResolveOSUpdateHint("reached")
	if a.GetOSUpdateHint().Pending {
		t.Fatal("resolved hint still pending")
	}
	if got := storedOSVersion(t, path); got != "macOS 27.3" {
		t.Fatalf("stored after a speaker answered = %q, want the new version", got)
	}
	if (&App{}).GetOSUpdateHint().Pending {
		t.Fatal("after a speaker answered, the next start must not show the hint")
	}
}

func TestOSUpdateHintDismissStoresVersion(t *testing.T) {
	path := withOSHintSeams(t, "Windows 10.0.26200.1", 1)
	uiPrefsMu.Lock()
	_ = setUIPrefLocked(prefOSVersion, "Windows 10.0.26100.9")
	uiPrefsMu.Unlock()
	a := &App{}
	if !a.GetOSUpdateHint().Pending {
		t.Fatal("want pending")
	}
	a.ResolveOSUpdateHint("dismissed")
	if got := storedOSVersion(t, path); got != "Windows 10.0.26200.1" {
		t.Fatalf("stored = %q", got)
	}
}

func TestOSUpdateHintKeepsOtherPrefs(t *testing.T) {
	withOSHintSeams(t, "macOS 27.3", 0)
	a := &App{}
	if err := a.SetDonateCard("cup"); err != nil {
		t.Fatal(err)
	}
	a.GetOSUpdateHint()
	if got := a.GetDonateCard(); got != "cup" {
		t.Fatalf("donate card look lost: %q", got)
	}
}

func TestCurrentOSVersionReadsSomething(t *testing.T) {
	if v := currentOSVersion(); v == "" {
		t.Skip("system version unreadable on this runner")
	} else {
		t.Logf("current OS version: %s", v)
	}
}
