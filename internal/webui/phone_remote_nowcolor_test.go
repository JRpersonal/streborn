package webui

import (
	"strings"
	"testing"
)

// Discussion #1587: the station name in Now Playing, and the playing track's
// row in a library folder, were drawn in the red accent, which reads as an
// error. Both use the normal text colour (each theme's --fg) and stay bold;
// red is kept for buttons, selection and sliders. The UI 2.0 phone layout
// (html.ui2) reuses the same Now Playing card, so these rules cover it too.
func TestPhoneRemoteNowPlayingNameIsNotRed(t *testing.T) {
	html := strings.ReplaceAll(indexHTML, "\r\n", "\n")
	for _, want := range []string{
		".nowcard .now { display:block; color:var(--fg); font-weight:600;",
		".station.now .sname { color:var(--fg); font-weight:600; }",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("the phone page lost the plain colour of a now-playing name: %q", want)
		}
	}
	for _, bad := range []string{
		".nowcard .now { display:block; color:var(--accent)",
		".station.now .sname { color:var(--accent)",
		"html.ui2 #statusCard .now { color:var(--accent)",
	} {
		if strings.Contains(html, bad) {
			t.Errorf("a now-playing name is drawn in the red accent again: %q", bad)
		}
	}
}
