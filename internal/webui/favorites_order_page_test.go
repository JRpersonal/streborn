package webui

import (
	"regexp"
	"strings"
	"testing"
)

func pageSection(t *testing.T, from, to string) string {
	t.Helper()
	at := strings.Index(indexHTML, from)
	if at < 0 {
		t.Fatalf("could not find %q in the phone page", from)
	}
	rest := indexHTML[at:]
	if end := strings.Index(rest[len(from):], to); end >= 0 {
		return rest[:len(from)+end]
	}
	return rest
}

// Discussion #2476 on the phone: a favourite row moves by a drag handle (three
// lines) instead of the up and down buttons of #1519. Pointer events drive the
// drag, so a finger, a pen and the mouse do the same; only the handle takes no
// touch scrolling; the page scrolls along near the edges; a slot marks where
// the row lands; and a move goes to the order endpoint with every favourite's
// key, the way the desktop app and the agent name them.
func TestPhoneRemoteFavouritesMoveByHandle(t *testing.T) {
	row := pageSection(t, "function renderFavRow(", "function unstarButton(")
	for _, want := range []string{
		"if (favStations.length > 1) row.appendChild(favGripButton(st, i));",
		"function favGripButton(",
		"b.className = 'btn fav-grip'",
		"<rect x=\"0\" y=\"6\" width=\"20\" height=\"2\" rx=\"1\"/>",
		"T.favGrip",
		"T.favGripHint",
		"aria-describedby', 'favGripHint'",
		"box.addEventListener('pointerdown'",
		"box.addEventListener('pointermove'",
		"box.addEventListener('pointerup'",
		"box.addEventListener('pointercancel'",
		"g.setPointerCapture(e.pointerId)",
		"function favAutoScroll(",
		"window.scrollBy(0, speed)",
		"d.slot.className = 'fav-slot'",
		"var ids = next.map(favKey);",
		"api('/api/favorites/order', 'POST', { ids: ids })",
		"favAnnounce(favPosition(st, to + 1, next.length))",
	} {
		if !strings.Contains(row, want) {
			t.Errorf("the favourite row is missing %q", want)
		}
	}
	// The arrow buttons are gone.
	for _, gone := range []string{"favMoveButton", "fav-move", "T.favUp", "T.favDown"} {
		if strings.Contains(indexHTML, gone) {
			t.Errorf("the phone page still has %q", gone)
		}
	}
	// Only the handle starts a drag: it alone takes no touch scrolling, and
	// the pointerdown handler ignores everything that is not a handle.
	if !strings.Contains(indexHTML, ".row button.btn.fav-grip { flex:none; width:44px; min-height:44px;") ||
		!strings.Contains(indexHTML, "touch-action:none; -webkit-touch-callout:none;") {
		t.Error("the handle does not take the touch away from scrolling")
	}
	wire := pageSection(t, "function wireFavReorder(", "// favDragUpdate puts")
	if !strings.Contains(wire, "var g = gripOf(e);\n    if (!g || favDrag || e.button !== 0) return;") {
		t.Error("a press outside the handle may start a drag")
	}
	// A screen reader hears every move in a polite live region.
	if !strings.Contains(indexHTML, `<div class="vh" id="favLive" role="status" aria-live="polite"></div>`) {
		t.Error("the favourites have no live region")
	}
	// A re-read never paints over a row on its way.
	if !strings.Contains(indexHTML, "box.querySelector('.fav-confirm') || favDrag || favOrderBusy)) return;") {
		t.Error("a quiet re-read may repaint the list during a drag or a save")
	}
}

// The arrow keys on a focused handle move the row one place, Home and End to
// the ends, and Up on the first or Down on the last moves nothing and saves
// nothing (discussion #2476).
func TestPhoneRemoteFavouritesKeys(t *testing.T) {
	keys := pageSection(t, "function favReorderTarget(", "// favDropIndex is")
	for _, want := range []string{
		"if (key !== 'ArrowUp' && key !== 'ArrowDown' && key !== 'Home' && key !== 'End') return -2;",
		"var to = key === 'ArrowUp' ? i - 1 : key === 'ArrowDown' ? i + 1 : key === 'Home' ? 0 : n - 1;",
		"return to >= 0 && to < n && to !== i ? to : -1;",
	} {
		if !strings.Contains(keys, want) {
			t.Errorf("favReorderTarget is missing %q", want)
		}
	}
	wire := pageSection(t, "function wireFavReorder(", "// favDragUpdate puts")
	for _, want := range []string{
		"if (e.altKey || e.ctrlKey || e.metaKey || e.shiftKey) return;",
		"e.preventDefault();",
		"if (to < 0) { favAnnounce(favPosition(favStations[i], i + 1, favStations.length)); return; }",
		"favMoveTo(i, to);",
	} {
		if !strings.Contains(wire, want) {
			t.Errorf("the handle's keys are missing %q", want)
		}
	}
}

// Discussion #2478 on the phone: a favourite's name stays on one line with an
// ellipsis, so every row is as tall as its buttons, and the button keeps the
// whole name for a screen reader and in its title.
func TestPhoneRemoteFavouriteNamesStayOnOneLine(t *testing.T) {
	if !strings.Contains(indexHTML, ".row.fav-row .fav-name { display:block; min-width:0; max-width:100%; overflow:hidden; white-space:nowrap; text-overflow:ellipsis; }") {
		t.Error("a favourite's name may wrap")
	}
	row := pageSection(t, "function renderFavRow(", "// paintFavRows draws")
	for _, want := range []string{"nm.textContent = st.name || '?';", "b.title = st.name || '';"} {
		if !strings.Contains(row, want) {
			t.Errorf("the favourite row is missing %q", want)
		}
	}
}

// Every language table of the phone page names the handle, says how it
// works and says where a moved favourite went.
func TestPhoneRemoteFavouriteMoveStringsInEveryLanguage(t *testing.T) {
	block := pageSection(t, "var I18N8 = {", "\n};")
	langs := regexp.MustCompile(`(?m)^\s*([a-zA-Z-]+):\{`).FindAllStringSubmatchIndex(block, -1)
	if len(langs) < 12 {
		t.Fatalf("found %d language tables", len(langs))
	}
	for i, m := range langs {
		end := len(block)
		if i+1 < len(langs) {
			end = langs[i+1][0]
		}
		table := block[m[0]:end]
		lang := block[m[2]:m[3]]
		for _, key := range []string{"favGrip", "favGripHint", "favMoved"} {
			v := regexp.MustCompile(`\b` + key + `:"([^"]*)"`).FindStringSubmatch(table)
			if v == nil || v[1] == "" {
				t.Errorf("%s has no %s", lang, key)
				continue
			}
			if key != "favGripHint" && !strings.Contains(v[1], "{{name}}") {
				t.Errorf("%s: %s does not name the station: %q", lang, key, v[1])
			}
			if key == "favMoved" && (!strings.Contains(v[1], "{{n}}") || !strings.Contains(v[1], "{{total}}")) {
				t.Errorf("%s: favMoved does not say the position: %q", lang, v[1])
			}
		}
	}
}
