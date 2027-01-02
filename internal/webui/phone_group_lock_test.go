package webui

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"
)

// The lock on the phone's group card, in every language. What it does is in
// desktop-app/frontend/e2e/specs/phone-group-lock.spec.mjs.
func TestPhoneGroupLockWords(t *testing.T) {
	for _, key := range []string{"lockKeep", "lockFree", "lockHint", "lockGuests", "lockOn", "lockOnOne", "lockOff"} {
		vals := regexp.MustCompile(`\b`+key+`:"([^"]*)"`).FindAllStringSubmatch(indexHTML, -1)
		if len(vals) != 21 {
			t.Fatalf("%s in %d languages, want 21", key, len(vals))
		}
		seen := map[string]bool{}
		for _, v := range vals {
			if seen[v[1]] && key != "lockKeep" { // Danish and Norwegian share that one
				t.Errorf("%s: %q appears twice: an untranslated copy", key, v[1])
			}
			seen[v[1]] = true
			if regexp.MustCompile(` - |[\x{2013}\x{2014}]`).MatchString(v[1]) {
				t.Errorf("%s: %q uses a dash as punctuation", key, v[1])
			}
			if ((key == "lockHint" || key == "lockGuests") && !strings.Contains(v[1], "{{master}}")) || (strings.HasPrefix(key, "lockOn") && !strings.Contains(v[1], "{{main}}")) {
				t.Errorf("%s: %q does not name the main speaker", key, v[1])
			}
			if strings.HasPrefix(key, "lockOn") && !strings.Contains(v[1], "{{members}}") {
				t.Errorf("%s: %q does not name the members", key, v[1])
			}
		}
	}
}

// App and phone page call a fixed group by the same words.
func TestPhoneFixedGroupWordMatchesTheApp(t *testing.T) {
	files := map[string]string{"zh": "zh-Hans", "pt": "pt-BR"}
	lines := regexp.MustCompile(`(?m)^  '?([a-zA-Z-]+)'?:\{.*\bpermGrp:"([^"]*)"`).FindAllStringSubmatch(indexHTML, -1)
	if len(lines) != 21 {
		t.Fatalf("permGrp in %d languages, want 21", len(lines))
	}
	for _, l := range lines {
		name := l[1]
		if f, ok := files[name]; ok {
			name = f
		}
		b, err := os.ReadFile("../../desktop-app/frontend/src/i18n/bundles/" + name + ".json")
		if err != nil {
			t.Fatal(err)
		}
		var bundle map[string]any
		if err := json.Unmarshal(b, &bundle); err != nil {
			t.Fatal(err)
		}
		if want := bundle["ui2.speakers.groups.pillFixed"]; l[2] != want {
			t.Errorf("%s: the phone page says %q, the app %q", l[1], l[2], want)
		}
	}
}
