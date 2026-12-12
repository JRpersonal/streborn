package webui

import (
	"regexp"
	"strings"
	"testing"
)

// Inside the ST Reborn store app (web view user agent ending in
// "STRebornApp/<version>") the phone page must not offer tip or donation
// link-outs: App Store guideline 3.1.1 and Google Play's Payments policy
// forbid them. The page marks that case with html.inapp; everywhere else (a
// browser, the home-screen web app, the desktop app) the donate card stays
// exactly as it is. The browser behaviour is covered by
// e2e/specs/phone-ui2-structure.spec.mjs.

// donationLink matches any link out to a tip or donation service.
var donationLink = regexp.MustCompile(`(?i)href="[^"]*(github\.com/sponsors|ko-fi\.com|paypal\.|buymeacoffee|liberapay|opencollective|patreon|donate)[^"]*"`)

// donateCardSpan returns the start and end offsets of the #donateCard element.
func donateCardSpan(t *testing.T) (int, int) {
	t.Helper()
	const open = `<div class="card" id="donateCard">`
	if n := strings.Count(indexHTML, open); n != 1 {
		t.Fatalf("%q appears %d times, want once", open, n)
	}
	start := strings.Index(indexHTML, open)
	depth := 0
	for i := start; i < len(indexHTML); {
		switch {
		case strings.HasPrefix(indexHTML[i:], "<div"):
			depth++
			i += 4
		case strings.HasPrefix(indexHTML[i:], "</div>"):
			depth--
			i += len("</div>")
			if depth == 0 {
				return start, i
			}
		default:
			i++
		}
	}
	t.Fatal("the donate card is never closed")
	return 0, 0
}

// TestPhoneInAppHidesEveryDonationLink: every donation link on the page sits
// inside #donateCard, and the html.inapp rule hides that card.
func TestPhoneInAppHidesEveryDonationLink(t *testing.T) {
	start, end := donateCardSpan(t)
	links := donationLink.FindAllStringIndex(indexHTML, -1)
	if len(links) < 3 {
		t.Fatalf("found %d donation links, want at least GitHub Sponsors, Ko-fi and PayPal", len(links))
	}
	for _, at := range links {
		if at[0] < start || at[1] > end {
			t.Errorf("donation link %s is outside #donateCard, so the store app would still show it", indexHTML[at[0]:at[1]])
		}
	}
	const rule = "html.inapp header img, html.inapp #lblTip, html.inapp #donateCard { display:none !important; }"
	if !strings.Contains(indexHTML, rule) {
		t.Errorf("the in-app rule must hide the donate card; want %q", rule)
	}
	// The marker is set from the store app's user agent, before first paint.
	head := indexHTML[:strings.Index(indexHTML, "</head>")]
	if !strings.Contains(head, `if (/\bSTRebornApp\//.test(navigator.userAgent)) document.documentElement.classList.add('inapp');`) {
		t.Error("the <head> script no longer marks the store app with html.inapp")
	}
}

// TestPhoneInAppRuleHidesNothingElse: html.inapp hides exactly the logo tile,
// the home-screen tip and the donate card, and nothing on the page hides the
// donate card outside the store app.
func TestPhoneInAppRuleHidesNothingElse(t *testing.T) {
	inapp := regexp.MustCompile(`(?m)^[^\n{]*\.inapp\b[^\n{]*\{[^}]*\}`)
	rules := inapp.FindAllString(indexHTML, -1)
	if len(rules) != 1 {
		t.Fatalf("found %d html.inapp rules, want exactly one (every in-app hide belongs in it): %q", len(rules), rules)
	}
	sel := strings.TrimSpace(rules[0][:strings.Index(rules[0], "{")])
	var got []string
	for _, s := range strings.Split(sel, ",") {
		got = append(got, strings.TrimSpace(s))
	}
	want := []string{"html.inapp header img", "html.inapp #lblTip", "html.inapp #donateCard"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("html.inapp hides %q, want exactly %q", got, want)
	}

	// Outside the app the card is visible: no hidden attribute, no inline
	// display:none, and no other rule or script that hides it or its buttons.
	start, end := donateCardSpan(t)
	card := indexHTML[start:end]
	if strings.Contains(card, " hidden") || strings.Contains(card, "display:none") {
		t.Errorf("the donate card is hidden in the markup itself:\n%s", card)
	}
	for _, re := range []*regexp.Regexp{
		regexp.MustCompile(`(?m)^[^{}\n]*(#donateCard|\.sponsors)[^{}\n]*\{[^}]*display\s*:\s*none`),
		regexp.MustCompile(`getElementById\('donateCard'\)`),
		regexp.MustCompile(`querySelector(All)?\('[^']*(#donateCard|\.sponsors)`),
	} {
		for _, m := range re.FindAllString(indexHTML, -1) {
			if strings.HasPrefix(strings.TrimSpace(m), "html.inapp ") {
				continue
			}
			t.Errorf("something outside the store app can hide the donate card: %q", m)
		}
	}
}
