package webui

import (
	"regexp"
	"strings"
	"testing"
)

// The phone remote says what a Spotify key press ended with in the background
// (keyoutcome.go, #2318) in its notice area, for every code the agent records,
// in every language the page speaks, as text only.
func TestPhoneRemoteKeyNoteCard(t *testing.T) {
	page := readIndexHTML(t)
	for _, want := range []string{
		`id="keyNoteCard"`,
		`paintKeyNotes(t);`,
		`var baseK = I18NK.en, selK = I18NK[code] || baseK;`,
		`/<strKeyNote\b[^>]*\/>/g`,
		`case '` + KeyOutcomeNoLogin + `': return T.knNoLogin;`,
		`case '` + KeyOutcomeNotReachable + `': return T.knNotReachable;`,
		// #2694: a speaker without its Spotify engine says so.
		`case '` + KeyOutcomeEngineMissing + `': return T.knEngineMissing;`,
		`case '` + KeyOutcomeAccountRefusedPlayedCurrent + `': return n.account ? fmt(T.knRefusedNamed, { account: n.account }) : T.knRefused;`,
		// The PlayPlay refusal keeps the words of the refusal notice (#2306),
		// with the speaker's entry by name (#2464); a key saved without an
		// account gets its own cure instead (#2318).
		`case '` + KeyOutcomeSpotifyRefused + `':`,
		`return spRefusedLead({ name: '', free: false });`,
		`if (keyNoteNoAccount(n)) return T.kbNoAccountWhy + ' ' + T.kbNoAccountStep;`,
		// A refused press of a key whose own login Spotify rejected says what
		// the key's "Sign in again" mark says, with no support buttons (#1587).
		`if (keyNoteLoginGone(n)) return T.kbLogin + ' ' + T.kbLoginStep;`,
		`if (n.code !== 'spotify-refused' || keyNoteNoAccount(n) || keyNoteLoginGone(n)) return false;`,
		// Discussion #1077: the key's account has no login here and the one
		// logged in cannot open its list.
		`case '` + KeyOutcomeKeyLoginMissing + `': return n.account ? fmt(T.knLoginMissingNamed, { account: n.account }) : T.knLoginMissing;`,
		`var KEY_NOTE_MAX_AGE_SEC = 120;`,
		`keyNoteSeen[k] === 'done'`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("index.html misses %s", want)
		}
	}
	start := strings.Index(page, "function paintKeyNotes(")
	if start < 0 {
		t.Fatal("paintKeyNotes not found")
	}
	end := strings.Index(page[start:], "\n}\n")
	if strings.Contains(page[start:start+end], "innerHTML") {
		t.Error("the key note card must be filled with textContent only")
	}
	if got := int(keyOutcomeFresh.Seconds()); got != 120 {
		t.Errorf("the agent's window is %d s, the page's 120 s", got)
	}

	start = strings.Index(page, "var I18NK = {")
	if start < 0 {
		t.Fatal("I18NK dictionary not found")
	}
	end = strings.Index(page[start:], "\n};")
	lang := regexp.MustCompile(`^  ([a-z]{2}|'zh-Hant'):\{`)
	dash := regexp.MustCompile(`[\x{2013}\x{2014}]| - `)
	seen := 0
	for _, line := range strings.Split(page[start:start+end], "\n") {
		m := lang.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		seen++
		for _, k := range []string{"knKey", "knNoLogin", "knNotReachable", "knEngineMissing", "knRefusedNamed", "knRefused", "knDismiss", "knLoginMissingNamed", "knLoginMissing"} {
			v := regexp.MustCompile(k + `:"([^"]*)"`).FindStringSubmatch(line)
			if v == nil || v[1] == "" {
				t.Errorf("language %q: %s missing", m[1], k)
				continue
			}
			if dash.MatchString(v[1]) {
				t.Errorf("language %q: %s uses a dash as punctuation: %q", m[1], k, v[1])
			}
			if (k == "knRefusedNamed" || k == "knLoginMissingNamed") && strings.Count(v[1], "{account}") != 2 {
				t.Errorf("language %q: %s must name the account twice: %q", m[1], k, v[1])
			}
			if (k == "knNoLogin" || strings.HasPrefix(k, "knRefused") || strings.HasPrefix(k, "knLoginMissing")) && !strings.Contains(v[1], "(STR)") {
				t.Errorf("language %q: %s does not name the (STR) entry: %q", m[1], k, v[1])
			}
		}
	}
	if seen < 12 {
		t.Errorf("only %d languages in I18NK", seen)
	}
	if !strings.Contains(page, `knNotReachable:"Spotify war nicht erreichbar, deshalb hat die Taste nicht gespielt. Drück sie gleich noch einmal."`) {
		t.Error("the German not-reachable words are missing or changed")
	}
	if !strings.Contains(page, `knEngineMissing:"Auf diesem Lautsprecher fehlt die Spotify-Engine, deshalb können Spotify-Tasten nicht spielen. Starte das Lautsprecher-Update noch einmal (Alle Lautsprecher aktualisieren), dann ist sie wieder da."`) {
		t.Error("the German engine-missing words are missing or changed")
	}
}
