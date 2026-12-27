package webui

import (
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// Discussion #2464: a tester pressed a Spotify key that Spotify refuses on
// (STR) and could not use the help the phone remote gave him.
//
//   - The two support buttons sat in the now-playing notice, which goes away
//     as soon as the speaker gives up on the stream (about twenty seconds).
//     The key's own note now carries them and stays until its cross.
//   - The copied message arrived in Spotify's support chat cut at 150
//     characters ("...Since Bose shut down t") and began with "my". It is now
//     one capitalised line that fits, with the error code the engine logs.
//   - The notice names the speaker's entries in the Spotify app.

// spSupportMessage is the text the page copies for Spotify support.
func spSupportMessage(t *testing.T, page string) string {
	t.Helper()
	m := regexp.MustCompile(`(?m)^var SP_SUPPORT_MESSAGE = ("(?:[^"\\]|\\.)*");$`).FindStringSubmatch(page)
	if m == nil {
		t.Fatal("SP_SUPPORT_MESSAGE not found")
	}
	msg, err := strconv.Unquote(m[1])
	if err != nil {
		t.Fatalf("SP_SUPPORT_MESSAGE is no plain string: %v", err)
	}
	return msg
}

func TestPhoneSpotifySupportMessageFitsTheChat(t *testing.T) {
	page := readIndexHTML(t)
	msg := spSupportMessage(t, page)
	if !strings.Contains(page, "var SP_SUPPORT_MESSAGE_MAX = 150;") {
		t.Error("the page lost the chat's limit")
	}
	if n := len([]rune(msg)); n > 150 {
		t.Errorf("the message has %d characters; Spotify's chat cuts at 150: %s", n, msg)
	}
	if strings.Contains(msg, "\n") {
		t.Error("the message must be one line")
	}
	if !regexp.MustCompile(`^[A-Z]`).MatchString(msg) {
		t.Errorf("the message must start with a capital: %q", msg)
	}
	if !strings.HasSuffix(msg, ".") {
		t.Errorf("the message must end with a whole sentence: %q", msg)
	}
	if !strings.Contains(msg, "error code 1") {
		t.Errorf("the message lacks the error code: %q", msg)
	}
}

func TestPhoneSpotifyRefusedNamesTheSpeakerEverywhere(t *testing.T) {
	page := readIndexHTML(t)
	start := strings.Index(page, "var I18N2 = {")
	if start < 0 {
		t.Fatal("I18N2 dictionary not found")
	}
	end := strings.Index(page[start:], "\n};")
	lang := regexp.MustCompile(`^  ([a-z]{2}):\{`)
	seen := 0
	for _, line := range strings.Split(page[start:start+end], "\n") {
		m := lang.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		seen++
		for _, k := range []string{"spRefusedAt", "spRefusedNamedAt"} {
			v := regexp.MustCompile(`[{,]` + k + `:"([^"]*)"`).FindStringSubmatch(line)
			if v == nil {
				t.Errorf("language %q has no %s", m[1], k)
				continue
			}
			if strings.Count(v[1], "{speaker}") != 2 || !strings.Contains(v[1], "{speaker} (STR)") {
				t.Errorf("language %q: %s must name both entries: %q", m[1], k, v[1])
			}
			if k == "spRefusedNamedAt" && !strings.Contains(v[1], "{account}") {
				t.Errorf("language %q: %s does not name the account: %q", m[1], k, v[1])
			}
			if regexp.MustCompile(`[\x{2013}\x{2014}]| - `).MatchString(v[1]) {
				t.Errorf("language %q: %s uses a dash: %q", m[1], k, v[1])
			}
		}
	}
	if seen < 12 {
		t.Errorf("only %d languages in I18N2", seen)
	}
	en := regexp.MustCompile(`(?m)^  en:\{.*$`).FindString(page[start:])
	for _, want := range []string{
		`spRefused:"Spotify won't stream this account on (STR). If the Spotify app also lists this speaker without (STR), that entry still plays it."`,
		`spRefusedAt:"Spotify won't stream this account on “{speaker} (STR)”. If the Spotify app also lists “{speaker}” without (STR), that one still plays it."`,
	} {
		if !strings.Contains(en, want) {
			t.Errorf("English line lacks %s", want)
		}
	}
	for _, want := range []string{
		// The name the engine advertises, without its " (STR)", else the
		// name the page shows (the pair's for a pair).
		"typeof st.advertise !== 'string'",
		"return spEntryName || ui2Name();",
		"fmt(T.spRefusedAt, { speaker: speaker })",
		"fmt(T.spRefusedNamedAt, { account: ref.name, speaker: speaker })",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("page lacks %q", want)
		}
	}
}

func TestPhoneKeyNoteKeepsTheSupportButtons(t *testing.T) {
	page := readIndexHTML(t)
	for _, want := range []string{
		// The refusal's note carries the two buttons, with ids of its own.
		"if (keyNoteSupport(n) && !n.keyFree) body.appendChild(spSupportBlock('knSupport' + n.slot));",
		"var ids = idPrefix || 'spRefusedSupport';",
		// Never for a key without an account (#2318) or a free account.
		"if (n.code !== 'spotify-refused' || keyNoteNoAccount(n) || keyNoteLoginGone(n)) return false;",
		"return !(spRefusal && spRefusal.free);",
		// It stays until its cross, also after the agent stopped sending it.
		"var keyNoteKept = {};",
		"if (keyNoteSupport(n)) keyNoteKept[key] = n; else delete keyNoteKept[key];",
		"delete keyNoteKept[n.slot + '|' + n.id];",
		// And the status poll does not rebuild it under a finger.
		"if (card.getAttribute('data-sig') === sig) return;",
		// iOS copies a read-only field only with a range.
		"ta.setSelectionRange(0, text.length);",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("page lacks %q", want)
		}
	}
}
