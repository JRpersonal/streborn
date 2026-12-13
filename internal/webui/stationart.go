package webui

import (
	"context"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/JRpersonal/streborn/stationhost"
	"github.com/JRpersonal/streborn/stationicon"
)

// Station logo chains on saved keys (#1467).
//
// The desktop app saves a radio key with its whole logo chain (logos.js
// stationLogoCandidates): the station's own https favicon first, then the
// DuckDuckGo icon of every station host and its root domain, then an http-only
// favicon last. The phone page saved the one radio-browser favicon it had, often
// an http URL or nothing at all, so the same station held from the phone ended
// up with no artwork where the app's save had a logo. Completing the chain here,
// where every client's save passes, gives a key the same art whichever client
// saved it.

// ddgIconPrefix is the DuckDuckGo icon service the desktop chain uses, the only
// external favicon service STR asks (logos.js iconServicesFor).
const ddgIconPrefix = "https://icons.duckduckgo.com/ip3/"

// completeStationArt returns art as the desktop app's stationLogoCandidates
// would have built it for a station with this homepage and stream: https
// candidates first, then the homepage's own /favicon.ico, then the DuckDuckGo
// icon of each public station host (host, then root domain, homepage before
// stream), then everything else in its original order. A chain that already
// carries a DuckDuckGo entry was built by a client that knows the rule and
// comes back as it was, as does a station with no public host to look up. The
// icon the homepage declares goes in front of all of it at save time
// (withHomepageIcon).
//
// A DuckDuckGo entry for a shared or dynamic-DNS host (stationhost.Shared) is
// dropped from the chain first, whoever built it: an older app saved one, and
// it shows the provider's icon instead of the station's (#1773). So is one for
// a host off the homepage's site: older apps also looked a logo up by the
// stream host, and a stream hosting company's icon is not the station's
// (stationhost.StreamHostOfStation).
func completeStationArt(art, homepage, stream string) string {
	var cands []string
	dropped := false
	homeHost := logoURLHost(homepage)
	for _, c := range strings.Split(art, "|") {
		c = strings.TrimSpace(c)
		if ddgSharedHostIcon(c) || ddgOffSiteIcon(c, homeHost) {
			dropped = true
			continue
		}
		if c != "" && !containsString(cands, c) {
			cands = append(cands, c)
		}
	}
	if dropped {
		art = strings.Join(cands, "|")
	}
	for _, c := range cands {
		if strings.HasPrefix(c, ddgIconPrefix) {
			return art
		}
	}
	hosts := stationLogoHosts(homepage, stream)
	if len(hosts) == 0 {
		return art
	}
	out := make([]string, 0, len(cands)+len(hosts)+1)
	push := func(c string) {
		if !containsString(out, c) {
			out = append(out, c)
		}
	}
	for _, c := range cands {
		if strings.HasPrefix(strings.ToLower(c), "https://") {
			push(c)
		}
	}
	// The homepage's own favicon is still the station's picture, so it goes
	// ahead of the icon service (Jens, 2026-12-10).
	if brand := stationicon.HostOf(homepage); brand != "" {
		push("https://" + brand + "/favicon.ico")
	}
	for _, h := range hosts {
		push(ddgIconPrefix + h + ".ico")
	}
	for _, c := range cands {
		push(c)
	}
	return strings.Join(out, "|")
}

// homeIconCache remembers, per station homepage host, the large icon the page
// declares (stationicon). A settled answer stands for a day, one that got no
// reply for two minutes; at most two homepages are read at once, so the
// speaker's memory is not spent on a burst of page heads.
var homeIconCache = stationicon.NewCache(func(ctx context.Context, host string) (string, bool) {
	// artFetchClient: the public-only dialer, so a homepage name that resolves
	// into the user's network is never fetched (see publicOnlyControl).
	return stationicon.Find(ctx, artFetchClient, host, "STReborn")
}, 24*time.Hour, 2*time.Minute, 2)

// homepageIconLookup returns the icon the homepage at host declares, or "".
// Tests replace it, so a save never reaches the network from a test.
var homepageIconLookup = func(ctx context.Context, host string) string {
	icon, _ := homeIconCache.Lookup(ctx, host)
	return icon
}

// homepageIconSaveTimeout bounds the homepage lookup a save waits for. Short:
// a hold on a key must not feel stuck, and a key saved without the icon still
// gets it on the phone page (/art?home=) and in the desktop app on its next
// draw. A lookup cut short is asked again after the cache's retry window.
const homepageIconSaveTimeout = 5 * time.Second

// homepageIconServeTimeout bounds the lookup behind /art?home=, where the
// phone page waits for the image anyway.
const homepageIconServeTimeout = 8 * time.Second

// withHomepageIcon puts the large icon the station's homepage declares (an
// apple-touch-icon, a rel="icon" of 120 px or more, or its manifest icon) at
// the front of a radio key's logo chain. STR tries the station's own logos
// first (Jens, 2026-12-10): a key that fell back to DuckDuckGo's 48 px favicon
// looked blurry on the tile (WDR 2 on an ST30), while the station's site
// declares a sharp 180 px icon. Only the homepage host is asked, never a
// stream host nor a shared or dynamic-DNS one (stationicon.HostOf); the icon
// is https and checked to be an image of at least 120 px. With no homepage,
// or nothing declared, art comes back as it was. Called on a preset save only:
// a key is a station the user keeps, the one case besides playing it where
// STR may read the station's homepage (Jens, 2026-12-10, privacy).
func withHomepageIcon(ctx context.Context, art, homepage string) string {
	host := stationicon.HostOf(homepage)
	if host == "" {
		return art
	}
	ctx, cancel := context.WithTimeout(ctx, homepageIconSaveTimeout)
	defer cancel()
	icon := homepageIconLookup(ctx, host)
	if icon == "" {
		return art
	}
	out := []string{icon}
	for _, c := range strings.Split(art, "|") {
		c = strings.TrimSpace(c)
		if c != "" && !containsString(out, c) {
			out = append(out, c)
		}
	}
	return strings.Join(out, "|")
}

// stationLogoHosts lists the hosts a station logo is looked up by: each URL's
// host, then its root domain (logos.js extractHost + rootDomain), the
// homepage's first. A LAN host (an IP literal, a single label, .local and the
// other home suffixes) is left out: it has no public icon, and asking a third
// party about it would hand over a private address for nothing. So is a host
// under a shared or dynamic-DNS domain, with its root domain
// (stationhost.Shared, #1773): its icon is the provider's, never the
// station's. A stream host counts only when it sits on the homepage's site
// (stationhost.StreamHostOfStation): a stream hosting company's icon is the
// company's.
func stationLogoHosts(homepage string, streams ...string) []string {
	var hosts []string
	push := func(h string) {
		if h != "" && !containsString(hosts, h) {
			hosts = append(hosts, h)
		}
	}
	homeHost := logoURLHost(homepage)
	add := func(h string) {
		if !publicLogoHost(h) || stationhost.Shared(h) {
			return
		}
		push(h)
		push(logoRootDomain(h))
	}
	add(homeHost)
	for _, raw := range streams {
		if h := logoURLHost(raw); stationhost.StreamHostOfStation(h, homeHost) {
			add(h)
		}
	}
	return hosts
}

// logoURLHost returns the lower-case host of an http(s) URL, or "".
func logoURLHost(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	return strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
}

// ddgOffSiteIcon reports whether u is a DuckDuckGo icon URL for a host that is
// not on the site of the station's homepage host (all of them when the station
// has no homepage): an older app looked logos up by the stream host too.
func ddgOffSiteIcon(u, homeHost string) bool {
	if !strings.HasPrefix(u, ddgIconPrefix) {
		return false
	}
	host := strings.TrimSuffix(strings.TrimPrefix(u, ddgIconPrefix), ".ico")
	return homeHost == "" || stationhost.SiteDomain(host) != stationhost.SiteDomain(homeHost)
}

// ddgSharedHostIcon reports whether u is a DuckDuckGo icon URL for a host
// stationhost.Shared rules out. The /art proxy refuses those as well, so a
// chain saved before the rule (or the phone page's own candidates) cannot
// bring the provider's icon back.
func ddgSharedHostIcon(u string) bool {
	if !strings.HasPrefix(u, ddgIconPrefix) {
		return false
	}
	host := strings.TrimSuffix(strings.TrimPrefix(u, ddgIconPrefix), ".ico")
	return stationhost.Shared(host)
}

// publicLogoHost reports whether h names a public host worth an icon lookup.
func publicLogoHost(h string) bool {
	if h == "" || net.ParseIP(h) != nil || !strings.Contains(h, ".") {
		return false
	}
	for _, sfx := range []string{".local", ".lan", ".home", ".internal", ".localdomain", ".home.arpa", ".fritz.box"} {
		if strings.HasSuffix(h, sfx) {
			return false
		}
	}
	return true
}

// logoRootDomain strips the first label of a host with three or more labels
// ("stream.example.de" becomes "example.de"), the desktop's rootDomain.
func logoRootDomain(h string) string {
	parts := strings.Split(h, ".")
	if len(parts) < 3 {
		return h
	}
	return strings.Join(parts[1:], ".")
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
