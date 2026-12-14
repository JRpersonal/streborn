package radiobrowser

import (
	"testing"
	"time"
)

// The WDR entries as radio-browser returned them for "wdr" on 2026-12-14
// (names and favicons only, a selection).
const (
	wdrSite   = "https://www1.wdr.de/resources-v5.139.1/img/favicon/apple-touch-icon.png"
	wdrSiteV2 = "https://www1.wdr.de/resources-v5.122.3/img/favicon/apple-touch-icon.png"
	wdr2Logo  = "https://www1.wdr.de/resources/img/wdr/logo/epgmodule/wdr2_logo_claim.svg"
	wdr3Logo  = "https://www1.wdr.de/resources/img/wdr/logo/epgmodule/wdr3_logo_claim.svg"
	wdr5Logo  = "https://www1.wdr.de/resources/img/wdr/logo/epgmodule/wdr5_logo_claim.svg"
	eventLogo = "https://www1.wdr.de/resources/img/wdr/logo/epgmodule/wdr_event_logo_claim.svg"
	diggiIcon = "https://www1.wdr.de/radio/1live-diggi/resources-v5.122.3/img/favicon/apple-touch-icon.png"
)

func wdrFetch() []Station {
	return []Station{
		{Name: "WDR 2 Rheinland", Favicon: wdrSite},
		{Name: "WDR 3", Favicon: wdrSite},
		{Name: "WDR 1Live Diggi", Favicon: diggiIcon},
		{Name: "WDR 2 Münsterland", Favicon: wdrSiteV2},
		{Name: "WDR 3 HQ", Favicon: wdrSite},
		{Name: "WDR Event", Favicon: wdrSiteV2},
		{Name: "WDR 5 Nachrichten", Favicon: "https://www1.wdr.de/resources-v5.134.2/img/favicon/favicon.ico"},
		{Name: "WDR 5", Favicon: "https://www1.wdr.de/resources-v5.134.1/img/favicon/apple-touch-icon.png"},
		{Name: "WDR 3 Jazz", Favicon: "https://www1.wdr.de/apple-touch-icon.png"},
		{Name: "WDR 3 World", Favicon: "https://www1.wdr.de/apple-touch-icon.png"},
		{Name: "WDR 2 Bergisches Land", Favicon: wdrSiteV2},
		{Name: "WDR 2 Bergisches Land", Favicon: "https://www1.wdr.de/radio/startseite/symbolbilder/dummy-logo108~_v-gseagaleriexl.jpg"},
		{Name: "WDR2 Bergisches Land", Favicon: wdr2Logo},
		{Name: "WDR5", Favicon: wdr5Logo},
		{Name: "WDR2 Rheinland", Favicon: wdr2Logo},
		{Name: "WDR2 Muensterland", Favicon: wdr2Logo},
		{Name: "WDR3", Favicon: wdr3Logo},
		{Name: "WDR3-jazz", Favicon: "https://www1.wdr.de/app/wdr3/loopstream-jazz-100~_v-%%FORMAT%%.jpg"},
		{Name: "WDR Event", Favicon: eventLogo},
		{Name: "WDR", Favicon: "https://www1.wdr.de/resources/img/wdr/logo/wdr_logo.svg"},
		{Name: "WDR 1 LIVE", Favicon: "https://t2.gstatic.com/faviconV2?url=http%3A%2F%2Faddrad.io"},
	}
}

func TestSiteIconEntriesBorrowTheStationLogo(t *testing.T) {
	got := map[string]string{}
	for _, s := range BorrowFamilyLogos(wdrFetch()) {
		if _, seen := got[s.Name]; !seen {
			got[s.Name] = s.Favicon
		}
	}
	want := map[string]string{
		"WDR 2 Rheinland":   wdr2Logo,  // same words as "WDR2 Rheinland"
		"WDR 3":             wdr3Logo,  // same words as "WDR3"
		"WDR 3 HQ":          wdr3Logo,  // the "WDR 3" family
		"WDR 2 Münsterland": wdr2Logo,  // umlaut spelled out on the sister
		"WDR Event":         eventLogo, // the sister with the same name
		"WDR 5 Nachrichten": wdr5Logo,  // favicon.ico is a site icon too
		"WDR 5":             wdr5Logo,
		"WDR 3 World":       wdr3Logo,
		// A sister's placeholder picture is no logo: the next sister's is.
		"WDR 2 Bergisches Land": wdr2Logo,
		// The jazz sister's logo is an unfilled template: the family's wins.
		"WDR 3 Jazz": wdr3Logo,
		// A station's own touch icon in its own folder is no site icon.
		"WDR 1Live Diggi": diggiIcon,
	}
	for name, w := range want {
		if got[name] != w {
			t.Errorf("%s: favicon %q, want %q", name, got[name], w)
		}
	}
}

// A site icon that only one station uses may well be that station's own, and
// a logo from another site is never borrowed.
func TestNoBorrowingWithoutASharedSiteIconOrAcrossSites(t *testing.T) {
	in := []Station{
		{Name: "Radio Eins", Favicon: "https://www.radioeins.de/favicon.ico"},
		{Name: "Radio Eins Live", Favicon: "https://cdn.example.org/radioeins.png"},
	}
	out := BorrowFamilyLogos(in)
	if out[0].Favicon != "https://www.radioeins.de/favicon.ico" {
		t.Errorf("an unshared site icon was replaced by %q", out[0].Favicon)
	}

	shared := []Station{
		{Name: "Alpha One", Favicon: "https://alpha.example/favicon.png"},
		{Name: "Alpha Two", Favicon: "https://alpha.example/favicon.png"},
		{Name: "Alpha One HD", Favicon: "https://other.example/alpha-one.png"},
	}
	if got := BorrowFamilyLogos(shared)[0].Favicon; got != "https://alpha.example/favicon.png" {
		t.Errorf("a logo from another site was borrowed: %q", got)
	}
}

// A bare brand name never lends its logo: it is as generic as the site icon.
func TestABareBrandDoesNotDonate(t *testing.T) {
	in := []Station{
		{Name: "WDR Lokalzeit Bonn", Favicon: wdrSite},
		{Name: "WDR 2 Rheinland", Favicon: wdrSite},
		{Name: "WDR", Favicon: "https://www1.wdr.de/resources/img/wdr/logo/wdr_logo.svg"},
	}
	if got := BorrowFamilyLogos(in)[0].Favicon; got != wdrSite {
		t.Errorf("Lokalzeit took %q from the bare brand", got)
	}
}

func TestNameTokens(t *testing.T) {
	for in, want := range map[string]string{
		"WDR2 Rheinland":           "wdr 2 rheinland",
		"WDR 2 - Rheinland":        "wdr 2 rheinland",
		"WDR 1Live Diggi":          "wdr 1 live diggi",
		"WDR 4 / Münsterland":      "wdr 4 muensterland",
		"WDR 2 Ostwestfalen-Lippe": "wdr 2 ostwestfalen lippe",
	} {
		got := ""
		for i, tk := range nameTokens(in) {
			if i > 0 {
				got += " "
			}
			got += tk
		}
		if got != want {
			t.Errorf("nameTokens(%q) = %q, want %q", in, got, want)
		}
	}
}

// A broadcaster's family is fetched once and then served from the cache; a
// failed fetch is not repeated at once either.
func TestFamilyCacheKeepsAndExpires(t *testing.T) {
	var f familyCache
	now := time.Now()
	if _, ok := f.get("wdr", now); ok {
		t.Fatal("an empty cache answered")
	}
	f.put("wdr", []Station{{Name: "WDR3", Favicon: wdr3Logo}}, familyTTL, now)
	if st, ok := f.get("wdr", now.Add(time.Hour)); !ok || len(st) != 1 {
		t.Fatalf("cached family missing after an hour: %v %v", st, ok)
	}
	if _, ok := f.get("wdr", now.Add(familyTTL+time.Minute)); ok {
		t.Fatal("a family older than a day was still served")
	}
	f.put("ndr", nil, familyFailTTL, now)
	if st, ok := f.get("ndr", now.Add(time.Minute)); !ok || st != nil {
		t.Fatal("a failed lookup was not remembered")
	}
}

// Sisters that only the family lookup brings still lend their logo.
func TestPoolSistersLend(t *testing.T) {
	page := []Station{
		{Name: "WDR 3", Favicon: wdrSite},
		{Name: "WDR 2 Rhein und Ruhr", Favicon: wdrSite},
	}
	pool := []Station{{Name: "WDR3", Favicon: wdr3Logo}, {Name: "WDR2 Rhein und Ruhr", Favicon: wdr2Logo}}
	out := borrowFamilyLogos(page, pool)
	if out[0].Favicon != wdr3Logo || out[1].Favicon != wdr2Logo {
		t.Fatalf("got %q and %q", out[0].Favicon, out[1].Favicon)
	}
	if len(out) != 2 {
		t.Fatalf("the pool leaked into the page: %d entries", len(out))
	}
}

// NDR's station logos sit in logo libraries, not on ndr.de: those count for the
// very same name in the same country only, and generated initials never.
func TestLibraryLogosForTheSameNameAndCountryOnly(t *testing.T) {
	ndrSite := "https://www.ndr.de/apple-touch-icon-120x120.png"
	in := []Station{
		{Name: "NDR 1 Niedersachsen", Favicon: ndrSite, CountryCode: "DE"},
		{Name: "NDR Info", Favicon: ndrSite, CountryCode: "DE"},
		{Name: "NDR 2", Favicon: ndrSite, CountryCode: "DE"},
		{Name: "NDR1 Niedersachsen", Favicon: "https://www.phonostar.de/images/auto_created/NDR1_Niedersachsen2184x184.png", CountryCode: "DE"},
		{Name: "NDR Info", Favicon: "https://ui-avatars.com/api/?name=NDR+Info", CountryCode: "DE"},
		{Name: "NDR 2", Favicon: "https://cdn.example.com/ndr2.png", CountryCode: "AT"},
		{Name: "NDR 2 Hamburg", Favicon: "https://www.phonostar.de/images/auto_created/NDR22184x184.png", CountryCode: "DE"},
	}
	out := BorrowFamilyLogos(in)
	if want := "https://www.phonostar.de/images/auto_created/NDR1_Niedersachsen2184x184.png"; out[0].Favicon != want {
		t.Errorf("NDR 1 Niedersachsen: %q, want the library logo of the same name", out[0].Favicon)
	}
	if out[1].Favicon != ndrSite {
		t.Errorf("NDR Info took generated initials: %q", out[1].Favicon)
	}
	// Same name in another country, and a longer name from a library: neither.
	if out[2].Favicon != ndrSite {
		t.Errorf("NDR 2 took %q", out[2].Favicon)
	}
}

// The broadcaster's own site wins over a library at the same name.
func TestOwnSiteBeatsALibrary(t *testing.T) {
	in := []Station{
		{Name: "WDR 2 Rheinland", Favicon: wdrSite, CountryCode: "DE"},
		{Name: "WDR 3", Favicon: wdrSite, CountryCode: "DE"},
		{Name: "WDR2 Rheinland", Favicon: "https://www.phonostar.de/images/wdr2.png", CountryCode: "DE"},
		{Name: "WDR2 Rheinland", Favicon: wdr2Logo, CountryCode: "DE"},
	}
	if got := BorrowFamilyLogos(in)[0].Favicon; got != wdr2Logo {
		t.Errorf("got %q, want the logo from wdr.de", got)
	}
}
