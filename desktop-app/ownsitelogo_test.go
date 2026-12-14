package main

import "testing"

func TestOwnSiteStationLogo(t *testing.T) {
	for _, c := range []struct {
		fav, home string
		want      bool
	}{
		{"https://www1.wdr.de/resources/img/wdr/logo/epgmodule/wdr2_logo_claim.svg", "www1.wdr.de", true},
		{"https://www1.wdr.de/radio/wdr4/wdrvier_logo104~_v-ARDAustauschformat.jpg", "www1.wdr.de", true},
		// The site's own icon: the homepage lookup stays first.
		{"https://www1.wdr.de/resources-v5.139.1/img/favicon/apple-touch-icon.png", "www1.wdr.de", false},
		// A logo on another site, or no homepage: nothing ties it to the station's site.
		{"https://upload.wikimedia.org/wikipedia/commons/thumb/f/fb/WDR_1LIVE_Logo_2016.svg/189px-WDR_1LIVE_Logo_2016.svg.png", "www1.wdr.de", false},
		{"https://www1.wdr.de/resources/img/wdr/logo/epgmodule/wdr2_logo_claim.svg", "", false},
		// A file that does not say logo, and plain http.
		{"https://www.example.de/images/station.png", "www.example.de", false},
		{"http://www1.wdr.de/resources/img/wdr/logo/epgmodule/wdr2_logo_claim.svg", "www1.wdr.de", false},
	} {
		if got := ownSiteStationLogo(c.fav, c.home); got != c.want {
			t.Errorf("ownSiteStationLogo(%q, %q) = %v, want %v", c.fav, c.home, got, c.want)
		}
	}
}
