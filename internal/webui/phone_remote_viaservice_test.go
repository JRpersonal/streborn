package webui

import (
	"regexp"
	"strings"
	"testing"
)

// Discussion #1077, issue 47: "Spotify" under the playlist in Now playing read
// like one more name. It is a phrase of its own in every language, in a
// greyer tone than the playlist that still meets WCAG AA in every theme.
func TestPhoneRemoteNowPlayingServiceReadsAsTheSource(t *testing.T) {
	page := strings.ReplaceAll(readIndexHTML(t), "\r\n", "\n")
	if !strings.Contains(page, ".nowcard .st.src { color:var(--ph); }") {
		t.Error("the service line has the playlist's colour again")
	}
	i := strings.Index(page, "var I18NKS = {")
	if i < 0 {
		t.Fatal("no I18NKS dictionary")
	}
	lines := strings.Split(page[i:i+strings.Index(page[i:], "\n};")], "\n")[1:]
	if len(lines) != 20 {
		t.Errorf("%d languages, want 20", len(lines))
	}
	phrase := regexp.MustCompile(`viaService:"([^"]*)"`)
	for _, l := range lines {
		m := phrase.FindStringSubmatch(l)
		if m == nil || !strings.Contains(m[1], "{{service}}") || strings.TrimSpace(m[1]) == "{{service}}" {
			t.Errorf("no phrase around the service name: %s", l)
		}
	}
	for _, theme := range []string{":root {", "html.a11y-light {", "html.a11y-contrast {"} {
		j := strings.Index(page, "\n"+theme)
		if j < 0 {
			t.Fatalf("no %s block", theme)
		}
		tok := map[string]string{}
		for _, m := range regexp.MustCompile(`--([a-z0-9]+):#([0-9a-fA-F]{6}|[0-9a-fA-F]{3});`).FindAllStringSubmatch(page[j:j+strings.Index(page[j:], "}")], -1) {
			h := m[2]
			if len(h) == 3 {
				h = string([]byte{h[0], h[0], h[1], h[1], h[2], h[2]})
			}
			tok[m[1]] = "#" + h
		}
		for _, bg := range []string{"nowgrad1", "nowgrad2"} {
			if tok["ph"] == "" || tok["muted"] == "" || tok[bg] == "" {
				t.Fatalf("%s a token is missing", theme)
			}
			src, list := contrastRatio(tok["ph"], tok[bg]), contrastRatio(tok["muted"], tok[bg])
			if src < 4.5 || src >= list {
				t.Errorf("%s service %.2f:1 on --%s, playlist %.2f:1: want at least 4.5:1 and less than the playlist", theme, src, bg, list)
			}
		}
	}
}
