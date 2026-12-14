package radiobrowser

import (
	"context"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/JRpersonal/streborn/stationhost"
)

// A station logo from a sister entry, for entries whose radio-browser favicon
// is only their broadcaster's site icon.
//
// Many public broadcasters' entries carry the icon of the whole website as
// their favicon. Most WDR entries point at
// www1.wdr.de/resources-v5.139.1/img/favicon/apple-touch-icon.png, the plain
// "WDR" mark, so "WDR 2 Rheinland", "WDR 3" and "WDR Event" all looked alike
// (Jens, 2026-12-14), while sister entries of the same stations ("WDR2
// Rheinland", "WDR3", the second "WDR Event") carry the station logos
// (epgmodule/wdr2_logo_claim.svg, wdr3_logo_claim.svg, wdr_event_logo_claim.svg).
// Each entry's logo is looked up on its own, so the better one was never seen.
//
// A favicon counts as a site icon when its file is a favicon or apple touch
// icon AND entries with different names take their icons from the same folder
// (version folders such as resources-v5.139.1 count as one). A station's own
// touch icon in its own folder (WDR's 1LIVE Diggi under
// /radio/1live-diggi/...) is used by that one station only and stays.
//
// The donor is a sister entry whose logo is not a site icon and whose name is
// the same station: the same words ("WDR 2 Rheinland" and "WDR2 Rheinland"),
// or, from the broadcaster's own site (wdr.de), the station family the name
// starts with, of at least two words ("WDR 3" for "WDR 3 HQ" and "WDR 3
// Jazz"). A logo from another site, which is where NDR's and Sveriges Radio's
// station logos are (phonostar.de, tunein, static-cdn.sr.se), counts only for
// the very same name in the same country. A bare brand ("WDR") never donates:
// its logo is as generic as the site icon. Pictures generated from the name
// or served by a favicon service are no logos (generatedLogoHost). The closest
// name wins, then the broadcaster's own site, then the entry radio-browser
// ranked first.
//
// The sister entries are rarely in the same answer: a search for "wdr" ranks
// "WDR3" and "WDR2 Rhein und Ruhr" far below the page, and "wdr 3" finds
// "WDR3" only through its spelling variant. So FamilyLogos asks radio-browser
// once for the broadcaster's whole family (every entry whose name contains the
// brand, the first word of the name) and keeps that for a day.

// BorrowFamilyLogos lends station logos within one list of entries.
func BorrowFamilyLogos(stations []Station) []Station {
	return borrowFamilyLogos(stations, nil)
}

// familyTTL is how long a broadcaster's family is kept. Logos on radio-browser
// change rarely, and one request a day per broadcaster is all this costs.
const familyTTL = 24 * time.Hour

// familyFailTTL keeps a failed family lookup from being repeated on every
// keystroke of a search.
const familyFailTTL = 10 * time.Minute

// familyLimit bounds one family lookup. WDR alone has about a hundred entries.
const familyLimit = 500

// maxFamiliesPerSearch bounds the lookups one search can start.
const maxFamiliesPerSearch = 2

type familyCache struct {
	mu      sync.Mutex
	entries map[string]familyEntry
}

type familyEntry struct {
	stations []Station
	until    time.Time
}

func (f *familyCache) get(brand string, now time.Time) ([]Station, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := f.entries[brand]
	if !ok || now.After(e.until) {
		return nil, false
	}
	return e.stations, true
}

func (f *familyCache) put(brand string, st []Station, ttl time.Duration, now time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.entries == nil {
		f.entries = map[string]familyEntry{}
	}
	f.entries[brand] = familyEntry{stations: st, until: now.Add(ttl)}
}

// FamilyLogos lends station logos to entries that carry only a site icon,
// from sister entries in the list itself and, where that is not enough, from
// the broadcaster's whole family on radio-browser (cached, see above). A
// failed lookup leaves the entries as they were.
func (c *Client) FamilyLogos(ctx context.Context, stations []Station) []Station {
	stations = borrowFamilyLogos(stations, nil)
	var brands []string
	for _, s := range stations {
		if siteIconKey(s.Favicon) == "" {
			continue
		}
		toks := nameTokens(s.Name)
		if len(toks) == 0 || len(toks[0]) < 2 || containsString(brands, toks[0]) {
			continue
		}
		brands = append(brands, toks[0])
		if len(brands) == maxFamiliesPerSearch {
			break
		}
	}
	var pool []Station
	now := time.Now()
	for _, b := range brands {
		fam, ok := c.families.get(b, now)
		if !ok {
			q := url.Values{}
			q.Set("name", b)
			q.Set("order", "votes")
			q.Set("reverse", "true")
			q.Set("limit", strconv.Itoa(familyLimit))
			var got []Station
			if err := c.fetchJSON(ctx, "/stations/search?"+q.Encode(), &got); err != nil {
				c.families.put(b, nil, familyFailTTL, now)
				continue
			}
			fam = got
			c.families.put(b, fam, familyTTL, now)
		}
		pool = append(pool, fam...)
	}
	if len(pool) == 0 {
		return stations
	}
	return borrowFamilyLogos(stations, pool)
}

func containsString(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// borrowFamilyLogos replaces the site-icon favicons in stations with a sister
// entry's station logo, taking the sisters from stations and pool together.
func borrowFamilyLogos(stations, pool []Station) []Station {
	all := make([]Station, 0, len(stations)+len(pool))
	all = append(all, stations...)
	all = append(all, pool...)
	if len(all) < 2 {
		return stations
	}
	// Which names take their icon from each site-icon folder.
	names := map[string]map[string]bool{}
	for _, s := range all {
		key := siteIconKey(s.Favicon)
		if key == "" {
			continue
		}
		if names[key] == nil {
			names[key] = map[string]bool{}
		}
		names[key][normalizeName(foldUmlauts(s.Name))] = true
	}
	type donor struct {
		tokens  []string
		logo    string
		site    string
		country string
	}
	var donors []donor
	for _, s := range all {
		logo := strings.TrimSpace(s.Favicon)
		if !usableDonorLogo(logo) || siteIconKey(logo) != "" {
			continue
		}
		toks := nameTokens(s.Name)
		if len(toks) < 2 {
			continue
		}
		donors = append(donors, donor{tokens: toks, logo: logo, site: logoSite(logo), country: strings.ToUpper(s.CountryCode)})
	}
	if len(donors) == 0 {
		return stations
	}
	for i := range stations {
		s := &stations[i]
		key := siteIconKey(s.Favicon)
		if key == "" || len(names[key]) < 2 {
			continue
		}
		site := logoSite(s.Favicon)
		country := strings.ToUpper(s.CountryCode)
		toks := nameTokens(s.Name)
		best, bestScore := "", 0
		for _, d := range donors {
			if len(d.tokens) > len(toks) || !tokensPrefix(d.tokens, toks) {
				continue
			}
			sameSite := d.site == site
			exact := len(d.tokens) == len(toks)
			// A logo from another site (a logo library such as phonostar.de
			// or tunein for NDR, Sveriges Radio's image CDN) only for the very
			// same name in the same country: "Radio 1" is a different station
			// in every country that has one.
			if !sameSite && (!exact || country == "" || d.country != country) {
				continue
			}
			// The closer name first; at the same name, the broadcaster's own
			// site before a library.
			score := len(d.tokens) * 2
			if sameSite {
				score++
			}
			if score > bestScore {
				best, bestScore = d.logo, score
			}
		}
		if best != "" {
			s.SiteFavicon = s.Favicon
			s.Favicon = best
		}
	}
	return stations
}

// IsSiteIconFile reports whether a logo URL's file is a website's own icon
// (favicon.ico, apple-touch-icon.png and their sized variants).
func IsSiteIconFile(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	return siteIconRe.MatchString(path.Base(strings.ToLower(u.EscapedPath())))
}

// siteIconRe matches the file names websites give their own icon.
var siteIconRe = regexp.MustCompile(`^(apple-touch-icon|favicon)([-_.][a-z0-9_.-]*)?\.(png|ico|jpe?g|gif|svg|webp)$`)

// versionSuffixRe matches the version part of a folder name such as
// resources-v5.139.1, so every release's copy of one icon counts as one file.
var versionSuffixRe = regexp.MustCompile(`-v?\d+(\.\d+)+$`)

// siteIconKey returns host and folder of a favicon whose file is a site icon,
// with version folders taken out, or "" for anything else. The folder, not the
// file: a site keeps its favicon.ico and its apple touch icon side by side
// (WDR 5 Nachrichten carries the one, the other WDR entries the other).
func siteIconKey(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return ""
	}
	p := strings.ToLower(u.EscapedPath())
	if !siteIconRe.MatchString(path.Base(p)) {
		return ""
	}
	segs := strings.Split(path.Dir(p), "/")
	for i, seg := range segs {
		segs[i] = versionSuffixRe.ReplaceAllString(seg, "")
	}
	return strings.ToLower(u.Host) + strings.Join(segs, "/")
}

// usableDonorLogo reports whether a favicon can stand in for another entry's:
// an https URL with no unfilled template in it (one WDR entry carries
// "...~_v-%%FORMAT%%.jpg") and no placeholder picture (another carries WDR's
// "symbolbilder/dummy-logo108~...jpg").
func usableDonorLogo(raw string) bool {
	low := strings.ToLower(raw)
	if !strings.HasPrefix(low, "https://") {
		return false
	}
	if strings.Contains(low, "dummy") || strings.Contains(low, "placeholder") {
		return false
	}
	if u, err := url.Parse(raw); err == nil && generatedLogoHost(u.Hostname()) {
		return false
	}
	return !strings.Contains(raw, "%%") && !strings.ContainsAny(raw, "{}")
}

// generatedLogoHosts serve pictures made from a name or a website's favicon,
// not a station's logo: initials on a coloured disc (ui-avatars.com, one NDR
// sister carries those), favicon services, a domain parking page's logo.
var generatedLogoHosts = []string{
	"ui-avatars.com", "gstatic.com", "google.com", "googleusercontent.com",
	"duckduckgo.com", "sedoparking.com", "faviconkit.com", "besticon-demo.herokuapp.com",
}

func generatedLogoHost(host string) bool {
	h := strings.ToLower(host)
	for _, g := range generatedLogoHosts {
		if h == g || strings.HasSuffix(h, "."+g) {
			return true
		}
	}
	return false
}

// logoSite is the site a logo URL belongs to (www1.wdr.de -> wdr.de).
func logoSite(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	return stationhost.SiteDomain(u.Hostname())
}

// nameTokens splits a station name into lower-case words, with a change
// between letters and digits starting a new word, so "WDR2 Rheinland",
// "WDR 2 Rheinland" and "WDR 2 - Rheinland" all read wdr 2 rheinland.
func nameTokens(name string) []string {
	var out []string
	var cur []rune
	kind := 0 // 1 letter, 2 digit
	flush := func() {
		if len(cur) > 0 {
			out = append(out, string(cur))
			cur = cur[:0]
		}
	}
	for _, r := range foldUmlauts(strings.ToLower(name)) {
		k := 0
		switch {
		case unicode.IsLetter(r):
			k = 1
		case unicode.IsDigit(r):
			k = 2
		}
		if k == 0 || (k != kind && kind != 0) {
			flush()
		}
		kind = k
		if k != 0 {
			cur = append(cur, r)
		}
	}
	flush()
	return out
}

// foldUmlauts spells German umlauts out, as radio-browser names do as often as
// not ("Münsterland", "Muensterland").
var umlautFolder = strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss", "Ä", "Ae", "Ö", "Oe", "Ü", "Ue")

func foldUmlauts(s string) string { return umlautFolder.Replace(s) }

// tokensPrefix reports whether prefix is the start of toks.
func tokensPrefix(prefix, toks []string) bool {
	for i, t := range prefix {
		if toks[i] != t {
			return false
		}
	}
	return true
}
