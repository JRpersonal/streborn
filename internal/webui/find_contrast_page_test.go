package webui

import (
	"regexp"
	"strings"
	"testing"
)

// Discussion #2476, WCAG 2.1 AA on the Find tab: the placeholder of the
// search field reaches 4.5:1 on the field, and the edges of the controls 3:1
// on the card and on the button fill, in every theme. The colours are read
// from the page's own theme tokens. The field is filled with --card like the
// page's other fields and pickers (white in the light theme), not with the
// button grey --card2 it had first.
func TestPhoneRemoteFindContrast(t *testing.T) {
	theme := func(head string) map[string]string {
		t.Helper()
		blk := pageSection(t, head, "}")
		out := map[string]string{}
		for _, m := range regexp.MustCompile(`--([a-z0-9-]+):#([0-9a-fA-F]{6}|[0-9a-fA-F]{3})\b`).FindAllStringSubmatch(blk, -1) {
			h := m[2]
			if len(h) == 3 {
				h = string([]byte{h[0], h[0], h[1], h[1], h[2], h[2]})
			}
			out[m[1]] = "#" + h
		}
		return out
	}
	for _, th := range []struct{ name, head string }{
		{"dark", ":root {"},
		{"light", "html.a11y-light {"},
		{"contrast", "html.a11y-contrast {"},
	} {
		c := theme(th.head)
		for _, k := range []string{"card", "card2", "ph", "ctl-edge"} {
			if c[k] == "" {
				t.Fatalf("%s theme has no --%s", th.name, k)
			}
		}
		if r := contrastRatio(c["ph"], c["card"]); r < 4.5 {
			t.Errorf("%s: placeholder %s on the field %s is %.2f:1, want 4.5:1", th.name, c["ph"], c["card"], r)
		}
		for _, bg := range []string{"card", "card2"} {
			if r := contrastRatio(c["ctl-edge"], c[bg]); r < 3 {
				t.Errorf("%s: control edge %s on --%s %s is %.2f:1, want 3:1", th.name, c["ctl-edge"], bg, c[bg], r)
			}
		}
	}
	for _, want := range []string{
		".srch input[type=search]::placeholder { color:var(--ph); opacity:1; }",
		"padding:10px 12px; background:var(--card); color:var(--fg); border:1px solid var(--ctl-edge); border-radius:8px; font-family:inherit; font-size:15px; }",
		// #1587: the edge holds on every tab, not only on Find.
		`button.btn:not([aria-pressed="true"]):not(.active):not(.armed):not(.fav-grip):not(.joinbtn):not(.danger):not(.xfgo),`,
		`a.btn:not(.active), select, .xfercard .xfsel, .slotpick button { border-color:var(--ctl-edge); }`,
		`<select id="libField" style="min-width:0;min-height:44px;padding:6px 8px;font-size:15px;border-radius:8px;border:1px solid var(--ctl-edge);`,
		`<select id="browseSort" style="min-height:44px;padding:6px 8px;font-size:15px;border-radius:8px;border:1px solid var(--ctl-edge);`,
	} {
		if !strings.Contains(indexHTML, want) {
			t.Errorf("the Find tab is missing %q", want)
		}
	}
}
