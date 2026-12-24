package webui

import (
	"regexp"
	"strings"
	"testing"
)

// Discussion #2318: the desktop app marks a Spotify key that stays silent
// (red "Blocked", amber "Sign in again") and the phone page did not. The page
// now marks the same keys by the same rule (its copies of the app's
// spotifykeyblock.js, checked against the originals by spotifykeyblock.test.js),
// with a small mark after the key's number and the words in the key's
// editor, from the /spotify/info answers it reads, without a poll of its own.
func TestPhoneRemoteMarksSilentSpotifyKeys(t *testing.T) {
	page := strings.ReplaceAll(indexHTML, "\r\n", "\n")
	for _, want := range []string{
		// The rule.
		"function spKeyBlock(preset, info) {",
		"if (own && entry.keysPlay && !spAccountBoundURI(preset.uri)) return null;",
		"if (entry.kind === 'login') return { kind: 'login' };",
		// Every answer the page reads feeds it; a failed read is no answer.
		"noteKeyBlocks(info);",
		"if (!np || typeof np !== 'object' || np.canRecall === null || np.canRecall === undefined) return;",
		// Asked at most every five minutes, or once right after a key note.
		"var SP_BLOCK_MAX_AGE_MS = 5 * 60 * 1000;",
		// Sooner while a key waits for a login made in the Spotify app (#2722).
		"if (!force && spBlockAt && Date.now() - spBlockAt < (waits ? 10000 : SP_BLOCK_MAX_AGE_MS)) return;",
		"if (block.kind === 'nobody') return [T.spNeedPick];",
		"if (fresh) askKeyBlocks(true);",
		// The mark on the tile, after the number, and the words in the editor.
		"keyNumHTML(i) + keyBlockMarkHTML(kb) +",
		`<span class="kb" data-kind="`,
		"why.className = 'kbwhy';",
		"wp.textContent = line;",
		// Red for a refusal, amber for a rejected login, in every theme.
		`.preset .kb[data-kind="login"], .preset .kb[data-kind="noAccount"] { color:var(--kbamber); }`,
		// A key saved without an account says so and how to fix it, never
		// "ask Spotify support" (#2318).
		"if (!own) return { kind: 'noAccount' };",
		"if (block.kind === 'noAccount') return [T.kbNoAccountWhy, T.kbNoAccountStep];",
		"html.a11y-light { --kbred:",
		"html.a11y-contrast { --kbred:",
		// The same red and amber as the desktop app's marks (shell2.css), and
		// the why and the step on the mark for a device that hovers (#1587).
		":root { --kbred:#FF7A6E; --kbamber:#E8B84A; }",
		"html.a11y-light { --kbred:#B3261E; --kbamber:#8A5A00; }",
		"html.a11y-contrast { --kbred:#FF8A80; --kbamber:#FFD54A; }",
		`aria-hidden="true" title="' + escapeHtml(keyBlockWhy(block).join(' ')) + '">'`,
		// A key saved again under another account repaints.
		"first, p.uri || '', p.account || ''].join(",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the phone page lost a part of the Spotify key mark: %q", want)
		}
	}

	// The mark is no button and no focus stop: the tile is the play button.
	start := strings.Index(page, "function keyBlockMarkHTML(")
	if start < 0 {
		t.Fatal("keyBlockMarkHTML not found")
	}
	end := strings.Index(page[start:], "\n}\n")
	mark := page[start : start+end]
	for _, bad := range []string{"<button", "tabindex", "role="} {
		if strings.Contains(mark, bad) {
			t.Errorf("the key mark must not be a control of its own (%s)", bad)
		}
	}
	if !strings.Contains(mark, "escapeHtml(word)") {
		t.Error("the screen reader word must be escaped")
	}

	// The editor's words are text only.
	start = strings.Index(page, "function startRename(")
	end = strings.Index(page[start:], "\n}\n")
	editor := page[start : start+end]
	if strings.Contains(editor, "why.innerHTML") {
		t.Error("the editor's reason must be filled with textContent only")
	}
}

// Every language of the page carries every word of the mark, translated, with
// no dash as punctuation, and the German speaks in du-form.
func TestPhoneRemoteKeyBlockStrings(t *testing.T) {
	page := strings.ReplaceAll(indexHTML, "\r\n", "\n")
	start := strings.Index(page, "var I18NK = {")
	if start < 0 {
		t.Fatal("I18NK dictionary not found")
	}
	end := strings.Index(page[start:], "\n};")
	lang := regexp.MustCompile(`^  ([a-z]{2}|'zh-Hant'):\{`)
	dash := regexp.MustCompile(`[\x{2013}\x{2014}]| - `)
	keys := []string{"kbBlocked", "kbSignIn", "kbRefused", "kbFree", "kbLogin", "kbLoginStep", "kbLapsed", "kbNoAccount", "kbNoAccountWhy", "kbNoAccountStep"}
	english := map[string]string{}
	seen := 0
	for _, line := range strings.Split(page[start:start+end], "\n") {
		m := lang.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		seen++
		for _, k := range keys {
			v := regexp.MustCompile(`\b` + k + `:"((?:[^"\\]|\\.)*)"`).FindStringSubmatch(line)
			if v == nil || v[1] == "" {
				t.Errorf("language %q: %s missing", m[1], k)
				continue
			}
			if dash.MatchString(v[1]) {
				t.Errorf("language %q: %s uses a dash as punctuation: %q", m[1], k, v[1])
			}
			if m[1] == "en" {
				english[k] = v[1]
			} else if v[1] == english[k] && k != "kbLapsed" {
				t.Errorf("language %q: %s is still English: %q", m[1], k, v[1])
			}
			if m[1] == "de" && regexp.MustCompile(`\b(Sie|Ihr|Ihre)\b`).MatchString(v[1]) {
				t.Errorf("German %s is not in du-form: %q", k, v[1])
			}
		}
	}
	if seen < 12 {
		t.Errorf("only %d languages in I18NK", seen)
	}
	if english["kbLapsed"] != "A Premium subscription that has run out shows up like this too, and then the account needs Premium again." {
		t.Errorf("the English lapsed-Premium sentence changed: %q", english["kbLapsed"])
	}
}
