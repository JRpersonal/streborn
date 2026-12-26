package webui

import (
	"regexp"
	"strings"
	"testing"
)

// The phone page's Restart speaker card (#1893): asks the agent what a press
// does, confirms once, and has its words in every language the page speaks.
func TestPhoneRestartCard(t *testing.T) {
	page := readIndexHTML(t)
	for _, want := range []string{
		`id="rsCard" hidden`,
		`id="btnRs"`,
		`var base8 = I18N8.en, sel8 = I18N8[code] || base8;`,
		`api('/api/box/restart').then(`,
		`apiDetail('/api/box/restart', 'POST', null, 10000)`,
		`window.confirm(agent ? T.rsAskAgent : T.rsAsk)`,
		`'identCard', 'svCard', 'mvCard', 'dispCard', 'rsCard'`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("index.html misses %s", want)
		}
	}
	start := strings.Index(page, "function rsPaint(")
	if start < 0 {
		t.Fatal("rsPaint not found")
	}
	end := strings.Index(page[start:], "\n})();\n")
	if end < 0 || strings.Contains(page[start:start+end], "innerHTML") {
		t.Error("the restart card must be filled with textContent only")
	}

	start = strings.Index(page, "var I18N8 = {")
	if start < 0 {
		t.Fatal("I18N8 dictionary not found")
	}
	end = strings.Index(page[start:], "\n};")
	lang := regexp.MustCompile(`^  ([a-z]{2}|'zh-Hant'):\{`)
	dash := regexp.MustCompile(`[\x{2013}\x{2014}]| - `)
	keys := []string{"rsHead", "rsSum", "rsSumAgent", "rsSumAgentBatt", "rsBtn", "rsAsk", "rsAskAgent", "rsDone", "rsDoneAgent", "rsBusy", "rsFail"}
	seen := map[string]bool{}
	for _, line := range strings.Split(page[start:start+end], "\n") {
		m := lang.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		seen[m[1]] = true
		for _, k := range keys {
			v := regexp.MustCompile(`\b` + k + `:"([^"]*)"`).FindStringSubmatch(line)
			if v == nil || v[1] == "" {
				t.Errorf("language %q: %s missing", m[1], k)
				continue
			}
			if dash.MatchString(v[1]) {
				t.Errorf("language %q: %s uses a dash as punctuation: %q", m[1], k, v[1])
			}
			if (k == "rsSumAgent" || k == "rsSumAgentBatt" || k == "rsAskAgent" || k == "rsDoneAgent") && !strings.Contains(v[1], "ST Reborn") {
				t.Errorf("language %q: %s does not say that only ST Reborn restarts: %q", m[1], k, v[1])
			}
		}
	}
	// Every language of the first dictionary has the restart words too.
	main := page[strings.Index(page, "var I18N = {"):]
	main = main[:strings.Index(main, "\n};")]
	for _, line := range strings.Split(main, "\n") {
		if m := lang.FindStringSubmatch(line); m != nil && !seen[m[1]] {
			t.Errorf("language %q has no restart words", m[1])
		}
	}
	if len(seen) < 12 {
		t.Errorf("only %d languages in I18N8", len(seen))
	}
}

// The phone page's name repair on a speaker a software restart can leave
// dark: the agent answers status "unplug" and the card says how to finish by
// hand, in every language, the Portable's way on a battery speaker.
func TestPhoneNameRepairAsksToUnplug(t *testing.T) {
	page := readIndexHTML(t)
	for _, want := range []string{
		`if (r && r.name && r.status === 'unplug') {`,
		`(r.battery ? T.badNameUnplugBatt : T.badNameUnplug).replace('{name}', r.name)`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("index.html misses %s", want)
		}
	}
	start := strings.Index(page, "var I18N8 = {")
	end := strings.Index(page[start:], "\n};")
	lang := regexp.MustCompile(`^  ([a-z]{2}|'zh-Hant'):\{`)
	dash := regexp.MustCompile(`[\x{2013}\x{2014}]| - `)
	n := 0
	for _, line := range strings.Split(page[start:start+end], "\n") {
		m := lang.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		n++
		for _, k := range []string{"badNameUnplug", "badNameUnplugBatt"} {
			v := regexp.MustCompile(`\b` + k + `:"([^"]*)"`).FindStringSubmatch(line)
			if v == nil || !strings.Contains(v[1], "{name}") {
				t.Errorf("language %q: %s missing or without {name}", m[1], k)
				continue
			}
			if dash.MatchString(v[1]) {
				t.Errorf("language %q: %s uses a dash as punctuation: %q", m[1], k, v[1])
			}
			if k == "badNameUnplugBatt" && !strings.Contains(v[1], "AUX") {
				t.Errorf("language %q: %s does not name AUX: %q", m[1], k, v[1])
			}
		}
	}
	if n < 12 {
		t.Errorf("only %d languages in I18N8", n)
	}
}
