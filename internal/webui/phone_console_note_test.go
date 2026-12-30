package webui

import (
	"regexp"
	"strings"
	"testing"
)

// TestPhoneConsoleGroupHint pins the CineMate hint of the phone's group picker
// (#2755) in every locale. When it shows is exercised in
// desktop-app/frontend/src/consolehint.test.js.
func TestPhoneConsoleGroupHint(t *testing.T) {
	vals := regexp.MustCompile(`cmGrpHint:"([^"]*)"`).FindAllStringSubmatch(indexHTML, -1)
	if len(vals) != 20 {
		t.Fatalf("cmGrpHint in %d locales, want 20", len(vals))
	}
	seen := map[string]bool{}
	for _, v := range vals {
		if seen[v[1]] {
			t.Errorf("%q appears twice: an untranslated copy", v[1])
		}
		seen[v[1]] = true
		if !strings.Contains(v[1], "CineMate") || !strings.Contains(v[1], "DOWNLOAD") {
			t.Errorf("%q must name the CineMate and what its console shows", v[1])
		}
		if regexp.MustCompile(` - |[\x{2013}\x{2014}]`).MatchString(v[1]) {
			t.Errorf("%q uses a dash as punctuation", v[1])
		}
	}
	for _, id := range []string{"groupConsoleNote", "peersConsoleNote"} {
		if !strings.Contains(indexHTML, `<div class="msg" id="`+id+`" hidden></div>`) {
			t.Errorf("index.html lacks #%s", id)
		}
	}
	if !strings.Contains(indexHTML, "/"+consoleModelRE.String()+"/.test(") {
		t.Error("the page must know a console by consoleModelRE")
	}
}
