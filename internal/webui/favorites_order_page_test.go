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

// Discussion #2476 on the phone: a favourite row moves by a drag handle (the
// desktop app's six dots) instead of the up and down buttons of #1519.
// Pointer events drive the drag, so a finger, a pen and the mouse do the same;
// only the handle takes no touch scrolling; the page scrolls along near the
// edges; the rows open a gap where the row lands, with no frame drawn around
// it; and a move goes to the order endpoint with every favourite's key, the
// way the desktop app and the agent name them.
func TestPhoneRemoteFavouritesMoveByHandle(t *testing.T) {
	row := pageSection(t, "function renderFavRow(", "function unstarButton(")
	for _, want := range []string{
		"if (favEdit) row.appendChild(favGripButton(st, i));",
		"function favGripButton(",
		"b.className = 'btn fav-grip'",
		"<circle cx=\"3\" cy=\"10\" r=\"1.6\"/><circle cx=\"9\" cy=\"10\" r=\"1.6\"/>",
		"T.favGrip",
		"T.favGripHint",
		"aria-describedby', 'favGripHint'",
		"box.addEventListener('pointerdown'",
		"window.addEventListener('pointermove'",
		"window.addEventListener('pointerup'",
		"window.addEventListener('pointercancel'",
		"g.setPointerCapture(e.pointerId)",
		"function favAutoScroll(",
		"window.scrollBy(0, speed)",
		"favMarkDrop(d);",
		"var ids = next.map(favKey);",
		"api('/api/favorites/order', 'POST', { ids: ids })",
		"favAnnounce(favPosition(st, to + 1, next.length))",
	} {
		if !strings.Contains(row, want) {
			t.Errorf("the favourite row is missing %q", want)
		}
	}
	// The always-on arrow buttons of #1519 are gone, and so is the framed
	// slot: its accent border was the orange outline drawn over a carried row.
	for _, gone := range []string{"favMoveButton", "fav-move", "fav-slot", "<rect x=\"0\" y=\"6\""} {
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

// Discussion #2476 (shorty310, v1.20.0): a finger that drifts out of the list
// while it carries a row does not drop or cancel the drag, the way a list on
// an iPhone behaves. The row stays inside the list, at the first or the last
// place and never under the header or the tab bar; the page scrolls along at
// the edges only as far as the list goes; a lost capture alone ends nothing;
// and a touch on a handle never scrolls the page (the iPad scrolled it, which
// cancelled the drag before the row moved).
func TestPhoneRemoteFavouriteDragLeavesTheList(t *testing.T) {
	wire := pageSection(t, "function wireFavReorder(", "// favDragUpdate puts")
	for _, want := range []string{
		"window.addEventListener('pointermove'",
		"window.addEventListener('pointerup'",
		"window.addEventListener('pointercancel'",
		"if (e.pointerType === 'mouse' && !(e.buttons & 1)) { favEndDrag(true); return; }",
		"if (favDrag && e.pointerId === favDrag.id && !favDrag.li.isConnected) favEndDrag(false);",
		"if ((favDrag || gripOf(e)) && e.cancelable) e.preventDefault();",
		"box.addEventListener('touchstart', holdTouch, { passive: false });",
		"box.addEventListener('touchmove', holdTouch, { passive: false });",
		"listTop: rects[0].top - top, listBottom: rects[rects.length - 1].bottom - top,",
	} {
		if !strings.Contains(wire, want) {
			t.Errorf("the drag is missing %q", want)
		}
	}
	for _, gone := range []string{"box.addEventListener('pointermove'", "box.addEventListener('pointerup'", "box.addEventListener('pointercancel'"} {
		if strings.Contains(wire, gone) {
			t.Errorf("the drag still listens on the list only: %q", gone)
		}
	}
	upd := pageSection(t, "function favDragUpdate(", "// favMarkDrop names")
	for _, want := range []string{
		"var lo = Math.max(d.listTop, v.top - top), hi = Math.min(d.listBottom, v.bottom - top);",
		"var shift = favClampShift(d.y - d.startY - (top - d.top), d.rowTop, d.rowH, lo, hi);",
		// Worked out on screen, set in the row's own pixels: the text size
		// zooms both (discussion #2476, 18 Dec).
		"d.li.style.transform = 'translateY(' + (shift / d.zoom) + 'px)';",
		"el.style.transform = dy ? 'translateY(' + (dy / d.zoom) + 'px)' : '';",
	} {
		if !strings.Contains(upd, want) {
			t.Errorf("favDragUpdate is missing %q", want)
		}
	}
	// The zoom comes from the zoom itself, not from a row's rounded
	// offsetHeight, whose error carried the row past a long list's end.
	if !strings.Contains(wire, "var zoom = favZoomOf(li);") {
		t.Error("the drag does not take the text-size zoom from favZoomOf")
	}
	if strings.Contains(wire, "rects[from].height / li.offsetHeight") {
		t.Error("the drag still derives the zoom from the row's rounded offsetHeight")
	}
	zoom := pageSection(t, "function favZoomOf(", "// favView is")
	if !strings.Contains(zoom, "parseFloat(getComputedStyle(p).zoom)") || !strings.Contains(zoom, "p = p.parentElement") {
		t.Error("favZoomOf does not multiply the zoom of the row and every element above it")
	}
	scroll := pageSection(t, "function favScrollSpeed(", "// favEndDrag ends")
	for _, want := range []string{
		"if (speed < 0 && top + d.listTop >= v.top) return 0;",
		"if (speed > 0 && top + d.listBottom <= v.bottom) return 0;",
		"if (favScrollSpeed(d)) d.raf = requestAnimationFrame(step);",
	} {
		if !strings.Contains(scroll, want) {
			t.Errorf("the edge scroll is missing %q", want)
		}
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
		"favMoveTo(i, to, false, p ? 'play' : '');",
	} {
		if !strings.Contains(wire, want) {
			t.Errorf("the handle's keys are missing %q", want)
		}
	}
}

// Discussion #2478 on the phone: where a pointer can hover a favourite's name
// stays on one line with an ellipsis, so every row is as tall as its buttons,
// and the button keeps the whole name for a screen reader and in its title.
// A phone or a tablet cannot hover, so the title tooltip could never show the
// cut name there: on a touch screen the name wraps instead.
func TestPhoneRemoteFavouriteNamesStayOnOneLine(t *testing.T) {
	if !strings.Contains(indexHTML, "@media (hover:hover) { .row.fav-row .fav-name { overflow:hidden; white-space:nowrap; text-overflow:ellipsis; } }") {
		t.Error("a favourite's name may wrap where a pointer can hover")
	}
	base := ".row.fav-row .fav-name { display:block; min-width:0; max-width:100%; overflow-wrap:break-word; }"
	if !strings.Contains(indexHTML, base) {
		t.Error("a favourite's name does not wrap on a touch screen")
	}
	// The one-line cut lives only inside the hover query: no rule outside it
	// cuts the name, or a phone would never show it whole.
	outside := strings.ReplaceAll(indexHTML, "@media (hover:hover) { .row.fav-row .fav-name {", "")
	for _, m := range regexp.MustCompile(`\.fav-name \{[^}]*\}`).FindAllString(outside, -1) {
		if strings.Contains(m, "nowrap") || strings.Contains(m, "ellipsis") {
			t.Errorf("a rule outside the hover query cuts the name: %s", m)
		}
	}
	// Discussion #2478, an 11-inch iPad: hover:hover follows the pointer in
	// use, so an iPad matched it while a trackpad or a Mac's cursor was on it
	// and cut the same list it wrapped a moment later. Every device with a
	// touch screen wraps, after the hover rule so it wins there.
	touch := "@media (any-pointer:coarse) { .row.fav-row .fav-name { overflow:visible; white-space:normal; text-overflow:clip; } }"
	hoverAt := strings.Index(indexHTML, "@media (hover:hover) { .row.fav-row .fav-name {")
	touchAt := strings.Index(indexHTML, touch)
	if touchAt < 0 {
		t.Error("a favourite's name may be cut on a touch screen that also has a pointer")
	} else if touchAt < hoverAt {
		t.Error("the touch-screen rule comes before the hover rule and loses to it")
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

// Discussion #2476: a handle the pointer took draws no focus ring, while the
// keyboard keeps it. The pointer marks the handle is-quiet; the first key on
// it and the focus leaving it take the mark away again, and a move by a drag
// hands the mark on to the moved row's new handle.
func TestPhoneRemoteFavouriteGripNoRingForThePointer(t *testing.T) {
	if !strings.Contains(indexHTML, "#favResults .fav-grip.is-quiet:focus-visible { outline:none; }") {
		t.Error("a handle taken by the pointer still draws the focus ring")
	}
	// The ring for the keyboard is the page's own :focus-visible rule; no rule
	// may take it off a handle that is not marked.
	if regexp.MustCompile(`\.fav-grip:focus-visible\s*\{[^}]*outline:\s*none`).MatchString(indexHTML) {
		t.Error("the handle's focus ring is gone for the keyboard as well")
	}
	wire := pageSection(t, "function wireFavReorder(", "// favDragUpdate puts")
	for _, want := range []string{
		"g.classList.add('is-quiet');\n    try { g.focus({ preventScroll: true }); }",
		"if (g) g.classList.remove('is-quiet');\n    if (e.key === 'Escape' && favDrag)",
		"box.addEventListener('focusout'",
	} {
		if !strings.Contains(wire, want) {
			t.Errorf("wireFavReorder is missing %q", want)
		}
	}
	if !strings.Contains(indexHTML, "favMoveTo(d.from, d.to, true);") ||
		!strings.Contains(indexHTML, "if (quiet) g.classList.add('is-quiet');") {
		t.Error("the handle of a row moved by a drag draws the focus ring")
	}
}

// Discussion #2476: the handle's tooltip says both ways to move a favourite,
// in the words the desktop app uses, and the arrows on the entry itself do
// what it says.
func TestPhoneRemoteFavouriteGripTooltip(t *testing.T) {
	const hint = "Drag handle to reorder, or click entry and use ↑ / ↓ arrows"
	for _, want := range []string{
		`<div class="vh" id="favGripHint">` + hint + `</div>`,
		`favGripHint:"` + hint + `"`,
		"b.title = T.favGripHint || '" + hint + "';",
		"b.setAttribute('aria-describedby', 'favGripHint');",
	} {
		if !strings.Contains(indexHTML, want) {
			t.Errorf("the phone page is missing %q", want)
		}
	}
	// Every language says it with the two arrows.
	block := pageSection(t, "var I18N8 = {", "\n};")
	for _, m := range regexp.MustCompile(`favGripHint:"([^"]*)"`).FindAllStringSubmatch(block, -1) {
		if !strings.Contains(m[1], "↑ / ↓") {
			t.Errorf("favGripHint without the arrows: %q", m[1])
		}
	}
	wire := pageSection(t, "function wireFavReorder(", "// favDragUpdate puts")
	if !strings.Contains(wire, "if (!g && !(p && (e.key === 'ArrowUp' || e.key === 'ArrowDown'))) return;") ||
		!strings.Contains(wire, "favMoveTo(i, to, false, p ? 'play' : '');") {
		t.Error("the arrows on a clicked entry do not move it")
	}
}

// Discussion #2476: the Find tab's section headings read as headings: the
// sentence case the strings are written in, larger and bolder than the
// buttons, no caption spacing. Since #1587 every card heading looks like
// that, and a section heading only gets more room under it.
func TestPhoneRemoteFindSectionHeadings(t *testing.T) {
	if !strings.Contains(indexHTML, ".label { font-size:16px; font-weight:600; line-height:1.2; color:var(--fg);") ||
		!strings.Contains(indexHTML, ".label.sec { line-height:1.3; margin-bottom:10px; }") {
		t.Error("the section heading style is missing")
	}
	if css := pageSection(t, ".label {", "}"); strings.Contains(css, "uppercase") || strings.Contains(css, "letter-spacing") {
		t.Errorf("the card heading is still a caption: %s", css)
	}
	for _, id := range []string{"lblFavSec", "lblPandoraSec", "lblLibSec", "lblBrowseHead"} {
		if !strings.Contains(indexHTML, `<div class="label sec" id="`+id+`"`) {
			t.Errorf("%s is no section heading", id)
		}
	}
	if !strings.Contains(indexHTML, `favSec:"Your favourites"`) {
		t.Error("the English favourites heading is not in sentence case")
	}
}

// Discussion #2476, tester's report on v1.18.0: a tap on a favourite plays it,
// so on the phone there was no way to pick one to move without playing it.
// Outside Edit mode a tap plays and there is no handle and no move; in Edit
// mode (Edit beside the heading, Done to leave) the handles show, a tap
// selects the row without playing, and the selected row carries up and down
// arrow buttons that save the order through the same call as a drag.
func TestPhoneRemoteFavouritesEditMode(t *testing.T) {
	if !strings.Contains(indexHTML, `<div class="fav-head" id="favHead" hidden><div class="label sec" id="lblFavSec" hidden></div><button class="btn" id="favEdit" type="button" hidden>Edit</button></div>`) {
		t.Error("the favourites heading has no Edit button")
	}
	row := pageSection(t, "function renderFavRow(", "// paintFavRows draws")
	for _, want := range []string{
		"if (favEdit) row.appendChild(favGripButton(st, i));",
		"b.addEventListener('click', function () { if (favEdit) favSelect(st, i); else startLock(favKey(st), function () { return playFavorite(i, b); }); });",
		"b.setAttribute('aria-pressed', sel ? 'true' : 'false');",
		"if (sel) { row.appendChild(favArrowButton(st, i, -1)); row.appendChild(favArrowButton(st, i, 1)); return; }",
	} {
		if !strings.Contains(row, want) {
			t.Errorf("the favourite row is missing %q", want)
		}
	}
	// The arrow keys on an entry move it only in Edit mode: data-i is set
	// there alone, and the key handler looks for it.
	if strings.Count(row, "b.dataset.i = String(i);") != 1 || !strings.Contains(row, "if (favEdit) {\n      b.dataset.i = String(i);") {
		t.Error("an entry outside Edit mode may move by the arrow keys")
	}
	arrow := pageSection(t, "function favArrowButton(", "// The handle's six dots")
	for _, want := range []string{
		"if (to < 0 || to >= favStations.length) b.setAttribute('aria-disabled', 'true');",
		"favMoveTo(i, to, false, dir < 0 ? 'up' : 'down');",
		"T.favUp", "T.favDown",
	} {
		if !strings.Contains(arrow, want) {
			t.Errorf("favArrowButton is missing %q", want)
		}
	}
	move := pageSection(t, "function favMoveTo(", "// favReveal scrolls")
	for _, want := range []string{"favSel = favKey(st);", "(keep ? '.fav-' + keep : '.fav-grip')", "api('/api/favorites/order', 'POST', { ids: ids })"} {
		if !strings.Contains(move, want) {
			t.Errorf("favMoveTo is missing %q", want)
		}
	}
	paint := pageSection(t, "function favEditPaint(", "// renderFavRow paints")
	for _, want := range []string{"if (n < 2) favEdit = false;", "T.favDone || 'Done'", "T.favEdit || 'Edit'", "h.className = favEdit ? 'msg' : 'vh';"} {
		if !strings.Contains(paint, want) {
			t.Errorf("Edit mode is missing %q", want)
		}
	}
	block := pageSection(t, "var I18N8 = {", "\n};")
	for _, key := range []string{"favEdit", "favDone", "favUp", "favDown"} {
		if n := len(regexp.MustCompile(`\b`+key+`:"[^"]+"`).FindAllString(block, -1)); n < 12 {
			t.Errorf("%s is in %d language tables, want every one", key, n)
		}
	}
}
