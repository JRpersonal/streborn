package webui

import (
	"regexp"
	"strings"
	"testing"
)

// TestPhoneRemoteKeysTransferIsInTheKeyActionsMenu: Transfer (copy the keys to
// other speakers, #1591) is the entry of the "More key actions" menu at the
// end of the keys' heading line, the way the desktop app keeps it (#1587),
// not a button of its own on that line.
func TestPhoneRemoteKeysTransferIsInTheKeyActionsMenu(t *testing.T) {
	head := indexHTML[strings.Index(indexHTML, `<div class="phead" id="presetHead">`):]
	head = head[:strings.Index(head, `<div class="card xfercard" id="xferCard"`)]
	for _, want := range []string{
		`id="btnKeyActs" aria-haspopup="menu" aria-expanded="false" aria-controls="keyActsMenu"`,
		`id="keyActsMenu" role="menu" aria-labelledby="btnKeyActs" hidden`,
		`id="btnXfer" role="menuitem" tabindex="-1"`,
	} {
		if !strings.Contains(head, want) {
			t.Errorf("the keys' heading line lacks %q", want)
		}
	}
	// Transfer sits inside the menu's list.
	list := head[strings.Index(head, `id="keyActsMenu"`):]
	if !strings.Contains(list, `id="btnXfer"`) {
		t.Error("Transfer is not an entry of the key actions menu")
	}
	// The menu shows while it has an entry, and Escape and a tap outside close it.
	for _, want := range []string{
		"  box.hidden = !any;\n",
		"if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); closeKeyActs(true); return; }",
		"document.addEventListener('pointerdown', keyActsOutside, true);",
		"  tools.hidden = (!sw || sw.hidden) && (!ka || ka.hidden);",
		"  b.hidden = !(offer || xferOpen);",
	} {
		if !strings.Contains(indexHTML, want) {
			t.Errorf("the key actions menu lost %q", want)
		}
	}
}

// TestPhoneRemoteKeysMenuNameInEveryLocale: the menu's name is in every
// locale of the transfer dictionary.
func TestPhoneRemoteKeysMenuNameInEveryLocale(t *testing.T) {
	start := strings.Index(indexHTML, "var I18N5 = {")
	if start < 0 {
		t.Fatal("the transfer dictionary I18N5 is missing")
	}
	dict := indexHTML[start : start+strings.Index(indexHTML[start:], "\n};")]
	locales := len(regexp.MustCompile(`(?m)^  (?:[a-z]{2}|'zh-Hant'):\{`).FindAllString(dict, -1))
	got := len(regexp.MustCompile(`[,{]keyActs:"[^"]+"`).FindAllString(dict, -1))
	if locales == 0 || got != locales {
		t.Errorf("keyActs: %d locales but %d names", locales, got)
	}
	if strings.ContainsAny(dict, "–—") {
		t.Error("the transfer dictionary uses an en or em dash")
	}
}

// TestPhoneRemoteUI2KeysHeadingSaysJustKeys: in the UI 2.0 preview the keys
// heading reads "Keys" like the desktop app's UI 2.0 (#1587); the speaker's
// name stays in the accessible name.
func TestPhoneRemoteUI2KeysHeadingSaysJustKeys(t *testing.T) {
	if strings.Contains(indexHTML, "set('lblPresets', fmt(T.keysOn") {
		t.Error("the preview writes the speaker's name into the visible keys heading again")
	}
	for _, want := range []string{
		"    kh.textContent = T.presets;\n",
		"    kh.setAttribute('aria-label', fmt(T.keysOn, { name: nm }));\n",
	} {
		if !strings.Contains(indexHTML, want) {
			t.Errorf("the preview's keys heading lacks %q", want)
		}
	}
}
