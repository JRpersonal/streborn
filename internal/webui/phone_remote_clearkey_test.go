package webui

import (
	"regexp"
	"strings"
	"testing"
)

// The phone remote can empty a key (#1949): the choice sits in the key's
// rename editor, asks once, and sends the DELETE the desktop app sends, read
// by its status because the agent answers 204 without a body.
func TestPhoneRemoteCanClearAPresetKey(t *testing.T) {
	for _, want := range []string{
		"clr.className = 'btn renclr'; clr.textContent = T.keyClear;",
		"clr.addEventListener('click', askClear);",
		"q.textContent = T.keyClearAsk;",
		"yes.textContent = T.keyClearYes;",
		"var done = await clearPresetSlot(slot);",
		"else { keyWriteFail(w); setNow(T.keyClearFail, ''); }",
		"fetch('/api/presets/' + slot, { method: 'DELETE' })",
		"return r.ok;",
		".preset .renclr {",
	} {
		if !strings.Contains(indexHTML, want) {
			t.Errorf("clear key: %q is gone", want)
		}
	}
	// The question comes first: the DELETE only runs from the yes button.
	ask := strings.Index(indexHTML, "var askClear = function () {")
	del := strings.Index(indexHTML, "var done = await clearPresetSlot(slot);")
	if ask < 0 || del < ask {
		t.Error("the key must be emptied only after the one-step question")
	}
}

func TestPhoneRemoteLocalesCarryTheClearKeyStrings(t *testing.T) {
	bundles := strings.Count(indexHTML, "tPlay:\"")
	if bundles == 0 {
		t.Fatal("could not find any locale bundle in indexHTML")
	}
	for _, key := range []string{"keyClear", "keyClearAsk", "keyClearYes", "keyClearFail"} {
		got := len(regexp.MustCompile(`[{,]`+key+`:"`).FindAllString(indexHTML, -1))
		if got != bundles {
			t.Errorf("%s: %d locale bundles but %d keys", key, bundles, got)
		}
	}
}
