package main

import (
	"net/url"
	"path"
	"strings"

	"github.com/JRpersonal/streborn/radiobrowser"
	"github.com/JRpersonal/streborn/stationhost"
)

// ownSiteStationLogo reports whether a station's favicon is its own logo file
// on its own broadcaster's site: an https image under the homepage's site
// whose file name says logo and is not the site's icon
// (www1.wdr.de/.../epgmodule/wdr2_logo_claim.svg for WDR 2, homepage
// www1.wdr.de). The homepage then declares only the broadcaster's site icon,
// the same plain "WDR" for every station, so the homepage lookup must not win
// over it (2026-12-14). Any other favicon leaves the homepage icon first, as
// it was: a sharp 180 px icon beats a small radio-browser favicon.
func ownSiteStationLogo(favicon, brandHost string) bool {
	u, err := url.Parse(strings.TrimSpace(favicon))
	if err != nil || !strings.EqualFold(u.Scheme, "https") || brandHost == "" {
		return false
	}
	if !strings.Contains(strings.ToLower(path.Base(u.Path)), "logo") || radiobrowser.IsSiteIconFile(favicon) {
		return false
	}
	return stationhost.SiteDomain(u.Hostname()) == stationhost.SiteDomain(brandHost)
}
