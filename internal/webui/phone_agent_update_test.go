package webui

import (
	"regexp"
	"strings"
	"testing"
)

// The phone remote offers a reload once the speaker's ST Reborn was updated
// while the page stayed open (#2478). Its bar must speak every language the
// page speaks, and I18NU must be merged into T, or the bar shows English.
// The behaviour itself is covered by desktop-app/frontend/src/
// phoneagentupdate.test.js.
func TestPhoneAgentUpdatedBarIsTranslated(t *testing.T) {
	page := readIndexHTML(t)
	for _, want := range []string{
		`var baseU = I18NU.en, selU = I18NU[code] || baseU;`,
		`id="agentUpdated" role="status" hidden`,
		`id="agentUpdatedBtn" onclick="reloadForAgentUpdate()"`,
		`set('agentUpdatedBtn', T.agentUpdated);`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("index.html misses %s", want)
		}
	}

	start := strings.Index(page, "var I18NU = {")
	if start < 0 {
		t.Fatal("I18NU dictionary not found")
	}
	end := strings.Index(page[start:], "\n};")
	lang := regexp.MustCompile(`^  ([a-z]{2}|'zh-Hant'):\{`)
	val := regexp.MustCompile(`agentUpdated:"([^"]*)"`)
	dash := regexp.MustCompile(`[\x{2013}\x{2014}]| - `)
	seen := map[string]bool{}
	for _, line := range strings.Split(page[start:start+end], "\n") {
		m := lang.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		seen[m[1]] = true
		v := val.FindStringSubmatch(line)
		if v == nil || !strings.Contains(v[1], "ST Reborn") {
			t.Errorf("language %q: agentUpdated missing or does not name ST Reborn", m[1])
			continue
		}
		if dash.MatchString(v[1]) {
			t.Errorf("language %q: agentUpdated uses a dash as punctuation: %q", m[1], v[1])
		}
	}

	// Every locale of the page's first dictionary gets the bar in its own words.
	first := page[strings.Index(page, "var I18N = {"):]
	first = first[:strings.Index(first, "\n};")]
	for _, line := range strings.Split(first, "\n") {
		if m := lang.FindStringSubmatch(line); m != nil && !seen[m[1]] {
			t.Errorf("language %q has no agentUpdated in I18NU", m[1])
		}
	}
	if !strings.Contains(page, `de:{agentUpdated:"ST Reborn auf diesem Lautsprecher wurde aktualisiert. Tippe hier, um die neue Version dieser Seite zu laden."}`) {
		t.Error("the German text is missing or changed")
	}
}
