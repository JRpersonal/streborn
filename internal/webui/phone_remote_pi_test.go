package webui

import (
	"strings"
	"testing"
)

// TestPhoneRemoteHidesKeysOnPiSpeaker: the STR Raspberry Pi speaker answers
// piSpeaker "true" on /api/agent/version. A Pi has no hardware keys and keeps
// no saved songs, so the phone remote hides them: the keys heading, the grid,
// the row-2 hint, the key-only cards, the "Save to key" buttons of the search
// results and the saved-songs card and thumbs up buttons. The rest of the page
// stays the ordinary phone remote.
func TestPhoneRemoteHidesKeysOnPiSpeaker(t *testing.T) {
	// The CSS keyed on html.pi-no-keys hides the key controls and the saved
	// songs controls.
	css := indexHTML[strings.Index(indexHTML, "<style>"):strings.Index(indexHTML, "</style>")]
	for _, sel := range []string{
		"#presetHead", "#presets", "#row2Hint", "#moveCard", "#holdNote",
		"#keyNoteCard", "#staleKeyCard", "#xferCard",
		"#savedSongsCard", "#ssNow", ".ss-thumb", ".station .btn.fill",
		"#suCard", "#btnSuEngine", "#groupCard", "#scopeGroup", "#scopePair",
		"#rememberCard", "#savedGroupsCard",
	} {
		if !strings.Contains(css, "html.pi-no-keys "+sel) {
			t.Errorf("the page CSS does not hide %s for a Pi speaker", sel)
		}
	}
	// notePiSpeaker reads the flag and marks the document.
	for _, want := range []string{
		"function notePiSpeaker(av) {\n",
		"String(av.piSpeaker || '') === 'true'",
		"'pi-no-keys', String(av.piSpeaker || '') === 'true'",
	} {
		if !strings.Contains(indexHTML, want) {
			t.Errorf("the Pi handling lacks %q", want)
		}
	}
	// The software-update card and the Spotify engine button stay hidden on a
	// Pi; the render code and the click handlers also refuse them.
	for _, want := range []string{
		"function isPiSpeakerPage() {",
		"if (isPiSpeakerPage()) { engNote = ''; if (be) be.style.display = 'none'; }",
		"if (isPiSpeakerPage()) return;\n    if (!st || !st.available) { dropFinishedRun(); await check(); return; }",
		"if (isPiSpeakerPage()) return;\n    var r = await api(SU, 'POST', { action: 'engine' });",
	} {
		if !strings.Contains(indexHTML, want) {
			t.Errorf("the Pi handling lacks %q", want)
		}
	}
	// Both /api/agent/version readers (refreshWedge and loadVersion) note it.
	for _, call := range []string{"notePiSpeaker(av);", "notePiSpeaker(v);"} {
		if !strings.Contains(indexHTML, call) {
			t.Errorf("an /api/agent/version reader does not call notePiSpeaker (%q)", call)
		}
	}
}

// TestPhoneRemoteNeverJoinsAPiSpeaker: a Pi peer carries piSpeaker in
// /api/peers, so the join control is never offered, and the click-time guard
// refuses it too.
func TestPhoneRemoteNeverJoinsAPiSpeaker(t *testing.T) {
	for _, want := range []string{
		"if (p.piSpeaker) return false;",
		"if (p && p.piSpeaker) return;",
	} {
		if !strings.Contains(indexHTML, want) {
			t.Errorf("the Pi group handling lacks %q", want)
		}
	}
}
