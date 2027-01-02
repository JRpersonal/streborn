package webui

import (
	"regexp"
	"strings"
	"testing"
)

// The phone page's Spotify refused notice (#1671) says why and what to try,
// not only that it happened (GH #78, #1426, #1648, #1636, #973, discussion
// #311). A free account and a Premium account Spotify refuses on (STR) get
// different words, because the cure differs.

// spRefusedKeys are the strings the notice needs in every language the page
// speaks.
var spRefusedKeys = []string{
	"spRefused:", "spRefusedNamed:", "spRefusedFree:", "spRefusedFreeNamed:",
	"spRefusedMore:", "spRefusedWhy:", "spRefusedTry:", "spRefusedFreeWhy:", "spRefusedFreeTry:",
}

func TestPhoneSpotifyRefusedHelpIsTranslatedEverywhere(t *testing.T) {
	page := readIndexHTML(t)
	start := strings.Index(page, "var I18N2 = {")
	if start < 0 {
		t.Fatal("I18N2 dictionary not found")
	}
	end := strings.Index(page[start:], "\n};")
	lang := regexp.MustCompile(`^  '?([a-z]{2}(?:-Hant)?)'?:\{`)
	seen := 0
	for _, line := range strings.Split(page[start:start+end], "\n") {
		m := lang.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		seen++
		for _, k := range spRefusedKeys {
			if !strings.Contains(line, k) {
				t.Errorf("language %q has no %s", m[1], strings.TrimSuffix(k, ":"))
			}
		}
		// The named forms fill in the account; the page's fmt takes {account}.
		for _, k := range []string{"spRefusedNamed:", "spRefusedFreeNamed:"} {
			i := strings.Index(line, k)
			if i >= 0 && !strings.Contains(line[i:i+400], "{account}") {
				t.Errorf("language %q: %s does not name the account", m[1], strings.TrimSuffix(k, ":"))
			}
		}
	}
	if seen < 12 {
		t.Errorf("only %d languages in I18N2", seen)
	}
}

func TestPhoneSpotifyRefusedSaysWhyAndTheTest(t *testing.T) {
	page := readIndexHTML(t)
	en := regexp.MustCompile(`(?m)^  en:\{.*$`).FindAllString(page[strings.Index(page, "var I18N2 = {"):], 1)
	if len(en) == 0 {
		t.Fatal("English I18N2 line not found")
	}
	line := en[0]
	for _, want := range []string{
		// The Premium case: Spotify's rule, with no claim about the
		// account's age and no period, and what still plays: the speaker's
		// own entry, not the keys.
		`spRefusedWhy:"Even with Premium, Spotify only lets an account play on players like (STR) if it played on such players recently. It no longer enables accounts that are new to them. This is Spotify's rule, not a fault of your speaker."`,
		`spRefusedTry:"In the Spotify app, the speaker's own entry is the one with just its name, without (STR). Spotify keys on the speaker use the (STR) way, so they stay silent with this account."`,
		// The free case: Premium is the cure, and nothing about the speaker's
		// own entry, which is not known to play free accounts.
		`spRefusedFree:"Spotify won't stream this account on (STR) because it is a free account."`,
		`spRefusedFreeWhy:"Spotify on (STR) only plays with Spotify Premium."`,
	} {
		if !strings.Contains(line, want) {
			t.Errorf("English line lacks %q", want)
		}
	}
	free := regexp.MustCompile(`spRefusedFree(?:Named|Why|Try)?:"[^"]*"`).FindAllString(line, -1)
	for _, s := range free {
		if strings.Contains(s, "without (STR)") {
			t.Errorf("the free-account text promises the speaker's own entry: %s", s)
		}
	}
	for _, want := range []string{
		"function spFreePlan(info)",
		"free: spFreePlan(info)",
		"sum.innerHTML = foldHead(T.spRefusedMore);",
		"el.getAttribute('data-sig') === sig",
		`<div class="sp-refused" id="spRefused" role="status" hidden></div>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("page lacks %q", want)
		}
	}
}

// Spotify presets carry the account they were saved under and switch back to
// it before each recall, so the free-account cure "play once from a Premium
// account" only sticks once the Spotify presets are saved again. Every
// language must keep that step after the (STR) entry.
func TestPhoneSpotifyRefusedFreeCureSavesThePresetsAgain(t *testing.T) {
	page := readIndexHTML(t)
	start := strings.Index(page, "var I18N2 = {")
	if start < 0 {
		t.Fatal("I18N2 dictionary not found")
	}
	end := strings.Index(page[start:], "\n};")
	lang := regexp.MustCompile(`^  '?([a-z]{2}(?:-Hant)?)'?:\{`)
	try := regexp.MustCompile(`spRefusedFreeTry:"([^"]*)"`)
	for _, line := range strings.Split(page[start:start+end], "\n") {
		m := lang.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		tm := try.FindStringSubmatch(line)
		if tm == nil {
			t.Errorf("language %q has no spRefusedFreeTry", m[1])
			continue
		}
		after := tm[1][strings.Index(tm[1], "(STR)")+len("(STR)"):]
		if !strings.Contains(after, "Spotify") {
			t.Errorf("language %q: spRefusedFreeTry does not say to save the Spotify presets again: %q", m[1], tm[1])
		}
		if m[1] == "en" && !strings.Contains(tm[1], "then save your Spotify presets again.") {
			t.Errorf("English spRefusedFreeTry lost the re-save step: %q", tm[1])
		}
	}
}

// When Spotify blocks an account on (STR), the notice asks people to write to
// Spotify support, with Spotify's contact page and a ready English message to
// copy (Jens, 2026-12-06, reversing the 2026-11-23 "no support step" rule):
// only Spotify can enable the account, and people asking is the only pressure
// there is. Every refusal that is not a free account's gets it, an unknown
// plan and an older agent's ten-minute audioKeyRefused included; the desktop
// app's refusalSupportFor (spotifyrefused.js) holds the same rule. No text
// names a period: Spotify's own answers said one year and three months
// (discussion #2267), so any fixed number can be wrong or go stale.
var spSupportText = map[string]string{
	"en":      "Only Spotify can lift this. Tell Spotify support, and the more people report it, the likelier they act.",
	"de":      "Aufheben kann das nur Spotify. Sag es dem Spotify-Support, je mehr Leute es melden, desto eher handelt Spotify.",
	"nl":      "Alleen Spotify kan dit opheffen. Meld het bij Spotify-support: hoe meer mensen het melden, hoe eerder Spotify iets doet.",
	"fr":      "Seul Spotify peut lever ce blocage. Signale-le au support Spotify : plus il y a de signalements, plus Spotify a de chances d'agir.",
	"es":      "Solo Spotify puede levantar este bloqueo. Avisa al soporte de Spotify: cuantas más personas lo informen, más probable es que actúe.",
	"pl":      "Tylko Spotify może to odblokować. Zgłoś to pomocy technicznej Spotify: im więcej osób to zgłosi, tym większa szansa, że Spotify zareaguje.",
	"cs":      "Zrušit to může jen Spotify. Napište podpoře Spotify: čím víc lidí to nahlásí, tím spíš začne jednat.",
	"tr":      "Bunu yalnızca Spotify kaldırabilir. Spotify desteğine bildir; ne kadar çok kişi bildirirse Spotify'ın harekete geçme olasılığı o kadar artar.",
	"ar":      "لا يستطيع رفع هذا الحظر إلا Spotify. أبلغ دعم Spotify، فكلما زاد عدد من يبلغون عنه، زاد احتمال أن يتصرف Spotify.",
	"ja":      "これを解除できるのは Spotify だけです。Spotify サポートに伝えてください。報告する人が多いほど、Spotify が対応する可能性が高まります。",
	"lt":      "Tai panaikinti gali tik Spotify. Praneškite Spotify pagalbos tarnybai: kuo daugiau žmonių praneš, tuo didesnė tikimybė, kad Spotify imsis veiksmų.",
	"lv":      "To var atcelt tikai Spotify. Pastāsti par to Spotify atbalstam: jo vairāk cilvēku ziņo, jo lielāka iespēja, ka Spotify rīkosies.",
	"uk":      "Зняти це обмеження може лише Spotify. Повідомте службу підтримки Spotify: що більше людей повідомить, то більша ймовірність, що Spotify щось зробить.",
	"zh":      "只有 Spotify 能解除这个限制。请告诉 Spotify 客服，反馈的人越多，他们就越可能采取行动。",
	"pt":      "Só o Spotify pode resolver isso. Avise o suporte do Spotify: quanto mais pessoas relatarem, maior a chance de eles agirem.",
	"sv":      "Bara Spotify kan ändra på det här. Säg till Spotifys support, och ju fler som rapporterar det, desto troligare är det att de gör något.",
	"da":      "Kun Spotify kan ophæve dette. Sig det til Spotify-support, og jo flere der melder det, jo større er chancen for, at de gør noget.",
	"nb":      "Bare Spotify kan oppheve dette. Si fra til Spotify-kundestøtten, og jo flere som melder det, jo større sjanse er det for at de gjør noe.",
	"fi":      "Vain Spotify voi poistaa tämän esteen. Kerro siitä Spotifyn asiakastuelle: mitä useampi ilmoittaa, sitä todennäköisemmin Spotify toimii.",
	"it":      "Solo Spotify può togliere questo blocco. Scrivi all’assistenza Spotify: più persone lo segnalano, più è probabile che intervengano.",
	"zh-Hant": "只有 Spotify 能解除這個限制。請告訴 Spotify 客服，回報的人越多，Spotify 越有可能處理。",
}

// spPeriodWords catches a year or month count in any of the languages, so the
// rule text cannot drift back to a fixed period.
const spPeriodWords = `(?i)year|month|Jahr|Monat|jaar|maand|année|mois|año|meses?\b|\banno\b|\bmesi\b|rok|miesi|měsíc|yıl|ay\b|العام|سنة|شهر|年|月|metai|metus|mėnes|gad[aiu]|mēneš|рік|року|місяц|(?:^|\s)år\b|månad|måned|kuukau|vuosi|vuode`

func TestPhoneSpotifySupportIsTranslatedEverywhere(t *testing.T) {
	page := readIndexHTML(t)
	start := strings.Index(page, "var I18N2 = {")
	if start < 0 {
		t.Fatal("I18N2 dictionary not found")
	}
	end := strings.Index(page[start:], "\n};")
	lang := regexp.MustCompile(`^  '?([a-z]{2}(?:-Hant)?)'?:\{`)
	value := regexp.MustCompile(`spRefusedSupport:"((?:[^"\\]|\\.)*)"`)
	dash := regexp.MustCompile(`[–—]| - `)
	period := regexp.MustCompile(spPeriodWords)
	seen := 0
	for _, line := range strings.Split(page[start:start+end], "\n") {
		m := lang.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		seen++
		want, ok := spSupportText[m[1]]
		if !ok {
			t.Errorf("language %q has no agreed text for the support request", m[1])
		}
		v := value.FindStringSubmatch(line)
		switch {
		case v == nil:
			t.Errorf("language %q has no spRefusedSupport", m[1])
		case ok && v[1] != want:
			t.Errorf("language %q: spRefusedSupport = %q, want %q", m[1], v[1], want)
		case dash.MatchString(v[1]):
			t.Errorf("language %q: spRefusedSupport has a dash: %q", m[1], v[1])
		case period.MatchString(v[1]):
			t.Errorf("language %q: spRefusedSupport names a period: %q", m[1], v[1])
		}
		for _, k := range []string{"spRefusedSupportOpen:", "spRefusedSupportCopy:", "spRefusedSupportCopied:"} {
			if !strings.Contains(line, k) {
				t.Errorf("language %q has no %s", m[1], strings.TrimSuffix(k, ":"))
			}
		}
		// The message for Spotify is English, one constant, not per language.
		if strings.Contains(line, "spRefusedSupportMessage:") {
			t.Errorf("language %q carries its own message for Spotify", m[1])
		}
	}
	if seen < 12 {
		t.Errorf("only %d languages in I18N2", seen)
	}
}

func TestPhoneSpotifySupportForEveryNonFreeRefusal(t *testing.T) {
	page := readIndexHTML(t)
	for _, want := range []string{
		"free: spFreePlan(info),",
		"return !!ref && !ref.free;",
		// The render signature carries it, so the notice is rebuilt when it
		// comes or goes, and left alone (toggle open) otherwise.
		"var support = spSupportFor(ref);",
		"[lead].concat(help, [support ? 'support' : '']).join('|')",
		"if (spSupportFor(ref)) more.appendChild(spSupportBlock(idPrefix));",
		// The request, the contact page in a new tab, the message to copy.
		"line.textContent = T.spRefusedSupport;",
		"var SP_SUPPORT_URL = 'https://support.spotify.com/contact-spotify-support/';",
		"open.href = SP_SUPPORT_URL;",
		"open.rel = 'noopener';",
		"await shareCopy(SP_SUPPORT_MESSAGE)",
		"copy.textContent = T.spRefusedSupportCopied;",
		".sp-refused .sp-refused-actions",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	msg := spSupportMessage(t, page)
	for _, want := range []string{"Spotify Connect", "librespot", "error code 1", "Please enable it."} {
		if !strings.Contains(msg, want) {
			t.Errorf("the message for Spotify lacks %q", want)
		}
	}
	// English only, so the English words: the net above also catches the
	// Turkish "ay" in "play" and "May".
	if regexp.MustCompile(`(?i)\byears?\b|\bmonths?\b`).MatchString(msg) {
		t.Errorf("the message for Spotify names a period: %s", msg)
	}
}
