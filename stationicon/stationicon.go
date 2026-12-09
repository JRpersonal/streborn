// Package stationicon finds the large icon a radio station's own homepage
// declares (an apple-touch-icon, a rel="icon" with a size of at least MinSize,
// or a web app manifest icon), for stations that ship no usable logo of their
// own.
//
// Why: without a logo of its own a station used to wear DuckDuckGo's favicon of
// its homepage. That service answers with a 48 x 48 picture, and a preset tile
// is larger than that, so the logo came out blurry (WDR 2 on an ST30,
// 2026-12-10). Most station sites declare a sharp 180 px icon for phones'
// home screens in their page head; that one is the station's own and draws
// crisply at tile size.
//
// The speaker's agent (internal/webui: the /art proxy and the preset save) and
// the desktop app (ResolveStationLogo) both use this package, so the two pick
// the same icon. It lives outside internal/ because the desktop app is its own
// Go module.
//
// Rules, the same on both sides:
//   - Only the station's homepage host is asked, never a stream host, and never
//     a shared or dynamic-DNS host or an IP literal (Eligible, stationhost).
//   - HTTPS only: the page is fetched over https, and an icon that is not an
//     https URL is skipped (the secure webview would block it as mixed
//     content).
//   - The page is read up to the end of its head, at most MaxPageBytes.
//   - An icon counts only if it really answers as an image, and a PNG or ICO
//     smaller than MinSize is turned down even when the page claims more.
//   - Lookups are cached (Cache), so a key costs one lookup, not one per draw.
package stationicon

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"encoding/json"
	"errors"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/JRpersonal/streborn/stationhost"
)

// MinSize is the smallest edge, in pixels, an icon must have to be worth more
// than the 48 px favicon the icon service hands out.
const MinSize = 120

// MaxPageBytes bounds how much of a homepage is read. The icons sit in the
// page head, which is far smaller; reading stops at </head> before this.
const MaxPageBytes = 256 << 10

// maxManifestBytes bounds a web app manifest.
const maxManifestBytes = 64 << 10

// maxVerify is how many declared icons are tried, largest first, before the
// page counts as having none.
const maxVerify = 3

// touchDefaultSize is the edge assumed for an apple-touch-icon without a sizes
// attribute: what current iOS asks for. The real size of a PNG is read when
// it is verified, so a small one is still turned down.
const touchDefaultSize = 180

// Icon is one icon a page or manifest declares.
type Icon struct {
	URL  string
	Size int // declared (or assumed) shorter edge in pixels
	// lowRank marks a manifest icon whose purpose is only "maskable": drawn
	// with a wide safe zone, so a plain icon of the same page goes first.
	lowRank bool
}

// lanSuffixes are home-network name suffixes; such a host has no public page.
var lanSuffixes = []string{".local", ".lan", ".home", ".internal", ".localdomain", ".home.arpa", ".fritz.box"}

// Eligible reports whether host, a station's homepage host, may be asked for
// the icon it declares: a public name with a dot, not a LAN name, not an IP
// literal and not under a shared or dynamic-DNS domain (stationhost.Shared,
// #1773).
func Eligible(host string) bool {
	h := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	if h == "" || !strings.Contains(h, ".") || strings.ContainsAny(h, "/:@?#[]\\ %") {
		return false
	}
	if stationhost.Shared(h) {
		return false
	}
	for _, sfx := range lanSuffixes {
		if strings.HasSuffix(h, sfx) {
			return false
		}
	}
	return true
}

// HostOf returns the homepage host of a station homepage URL, lower case, or
// "" when the URL is not http(s) or the host is not Eligible.
func HostOf(homepage string) string {
	u, err := url.Parse(strings.TrimSpace(homepage))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	h := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if !Eligible(h) {
		return ""
	}
	return h
}

// ParsePage returns the icons a page declares that are at least MinSize,
// largest first, resolved against base (or the page's own <base href>), and
// the https address of its web app manifest, if it names one. Only https icon
// URLs are returned; SVG icons are left out, since neither the speaker's
// display nor the phone page's proxy can show one.
func ParsePage(page []byte, base *url.URL) (icons []Icon, manifest string) {
	s := string(page)
	type decl struct {
		href, sizes, typ string
		touch            bool
	}
	var decls []decl
	manifestHref := ""
	for i := 0; i < len(s); {
		lt := strings.IndexByte(s[i:], '<')
		if lt < 0 {
			break
		}
		i += lt
		if strings.HasPrefix(s[i:], "<!--") {
			end := strings.Index(s[i+4:], "-->")
			if end < 0 {
				break
			}
			i += 4 + end + 3
			continue
		}
		name, rest := tagName(s[i+1:])
		if name == "" {
			i++
			continue
		}
		attrs, n := parseAttrs(rest)
		i += 1 + len(name) + n
		switch name {
		case "base":
			if href := attrs["href"]; href != "" && base != nil {
				if b, err := base.Parse(href); err == nil {
					base = b
				}
			}
		case "link":
			rels := strings.Fields(strings.ToLower(attrs["rel"]))
			href := strings.TrimSpace(attrs["href"])
			if href == "" {
				continue
			}
			for _, r := range rels {
				switch r {
				case "apple-touch-icon", "apple-touch-icon-precomposed":
					decls = append(decls, decl{href: href, sizes: attrs["sizes"], typ: attrs["type"], touch: true})
				case "icon":
					decls = append(decls, decl{href: href, sizes: attrs["sizes"], typ: attrs["type"]})
				case "manifest":
					if manifestHref == "" {
						manifestHref = href
					}
				default:
					continue
				}
				break
			}
		case "/head", "body":
			// The icons are declared in the head; nothing after it counts.
			i = len(s)
		}
	}
	if base == nil {
		return nil, ""
	}
	seen := map[string]bool{}
	for _, d := range decls {
		u := resolveHTTPS(base, d.href)
		if u == "" || seen[u] || isSVG(d.typ, u) {
			continue
		}
		size, anySize := parseSizes(d.sizes)
		if anySize && size == 0 {
			continue // "any" is a vector icon
		}
		if size == 0 && d.touch {
			size = touchDefaultSize
		}
		if size < MinSize {
			continue
		}
		seen[u] = true
		icons = append(icons, Icon{URL: u, Size: size})
	}
	sortIcons(icons)
	if manifestHref != "" {
		manifest = resolveHTTPS(base, manifestHref)
	}
	return icons, manifest
}

// ParseManifest returns the icons a web app manifest lists that are at least
// MinSize, largest first, plain icons ahead of maskable-only ones. Monochrome
// and SVG icons are left out; src is resolved against the manifest's address.
func ParseManifest(body []byte, base *url.URL) []Icon {
	var m struct {
		Icons []struct {
			Src     string `json:"src"`
			Sizes   string `json:"sizes"`
			Type    string `json:"type"`
			Purpose string `json:"purpose"`
		} `json:"icons"`
	}
	if base == nil || json.Unmarshal(body, &m) != nil {
		return nil
	}
	var out []Icon
	seen := map[string]bool{}
	for _, ic := range m.Icons {
		u := resolveHTTPS(base, ic.Src)
		if u == "" || seen[u] || isSVG(ic.Type, u) {
			continue
		}
		purposes := strings.Fields(strings.ToLower(ic.Purpose))
		plain := len(purposes) == 0
		maskable := false
		for _, p := range purposes {
			switch p {
			case "any":
				plain = true
			case "maskable":
				maskable = true
			}
		}
		if !plain && !maskable {
			continue // monochrome only: a silhouette, not the logo
		}
		size, _ := parseSizes(ic.Sizes)
		if size < MinSize {
			continue
		}
		seen[u] = true
		out = append(out, Icon{URL: u, Size: size, lowRank: !plain})
	}
	sortIcons(out)
	return out
}

func sortIcons(icons []Icon) {
	sort.SliceStable(icons, func(i, j int) bool {
		if icons[i].lowRank != icons[j].lowRank {
			return !icons[i].lowRank
		}
		return icons[i].Size > icons[j].Size
	})
}

// tagName reads an element name at the start of s ("link", "base", "/head"),
// lower case, and returns it with the rest of s after it. "" when s does not
// start a tag this package cares about.
func tagName(s string) (string, string) {
	n := 0
	if strings.HasPrefix(s, "/") {
		n = 1
	}
	for n < len(s) {
		c := s[n]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
			n++
			continue
		}
		break
	}
	name := strings.ToLower(s[:n])
	if n < len(s) {
		if c := s[n]; c != ' ' && c != '\t' && c != '\n' && c != '\r' && c != '\f' && c != '/' && c != '>' {
			return "", s
		}
	}
	switch name {
	case "link", "base", "/head", "body":
		return name, s[n:]
	}
	return "", s
}

// parseAttrs reads the attributes of a tag up to its closing '>' and returns
// them (names lower case, values unescaped) with the number of bytes read.
func parseAttrs(s string) (map[string]string, int) {
	attrs := map[string]string{}
	i := 0
	isSpace := func(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' }
	for i < len(s) {
		for i < len(s) && (isSpace(s[i]) || s[i] == '/') {
			i++
		}
		if i >= len(s) {
			break
		}
		if s[i] == '>' {
			return attrs, i + 1
		}
		start := i
		for i < len(s) && !isSpace(s[i]) && s[i] != '=' && s[i] != '>' && s[i] != '/' {
			i++
		}
		name := strings.ToLower(s[start:i])
		for i < len(s) && isSpace(s[i]) {
			i++
		}
		val := ""
		if i < len(s) && s[i] == '=' {
			i++
			for i < len(s) && isSpace(s[i]) {
				i++
			}
			if i < len(s) && (s[i] == '"' || s[i] == '\'') {
				q := s[i]
				end := strings.IndexByte(s[i+1:], q)
				if end < 0 {
					return attrs, len(s)
				}
				val = s[i+1 : i+1+end]
				i += end + 2
			} else {
				vs := i
				for i < len(s) && !isSpace(s[i]) && s[i] != '>' {
					i++
				}
				val = s[vs:i]
			}
		}
		if name == "" {
			if i < len(s) && s[i] != '>' {
				i++ // a stray character, step over it
			}
			continue
		}
		if _, dup := attrs[name]; !dup {
			attrs[name] = html.UnescapeString(val)
		}
	}
	return attrs, i
}

// parseSizes returns the largest shorter edge in a sizes attribute ("180x180",
// "32x32 192x192") and whether it named "any".
func parseSizes(sizes string) (int, bool) {
	best, anySize := 0, false
	for _, tok := range strings.Fields(strings.ToLower(sizes)) {
		if tok == "any" {
			anySize = true
			continue
		}
		w, h, ok := strings.Cut(tok, "x")
		if !ok {
			continue
		}
		wi, err1 := strconv.Atoi(w)
		hi, err2 := strconv.Atoi(h)
		if err1 != nil || err2 != nil || wi <= 0 || hi <= 0 {
			continue
		}
		if hi < wi {
			wi = hi
		}
		if wi > best {
			best = wi
		}
	}
	return best, anySize
}

// resolveHTTPS resolves href against base and returns it when it is an https
// URL with a host, else "".
func resolveHTTPS(base *url.URL, href string) string {
	href = strings.TrimSpace(href)
	if href == "" || strings.HasPrefix(strings.ToLower(href), "data:") {
		return ""
	}
	u, err := base.Parse(href)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return ""
	}
	u.Fragment = ""
	return u.String()
}

func isSVG(typ, u string) bool {
	if strings.Contains(strings.ToLower(typ), "svg") {
		return true
	}
	p := strings.ToLower(u)
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}
	return strings.HasSuffix(p, ".svg") || strings.HasSuffix(p, ".svgz")
}

// Find fetches https://host/ and returns the address of the largest icon of at
// least MinSize the page (or, failing that, its web app manifest) declares that
// really answers as an image, or "" when there is none.
//
// answered is false when the lookup could not be settled (a timeout, or the
// site answered with a server error): the caller should not remember that
// miss for long. A site that is not reachable over https at all is a settled
// "none".
func Find(ctx context.Context, client *http.Client, host, userAgent string) (icon string, answered bool) {
	if !Eligible(host) {
		return "", true
	}
	host = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	page, final, status, err := fetch(ctx, client, "https://"+host+"/", userAgent, "text/html,application/xhtml+xml", MaxPageBytes, true)
	if err != nil {
		return "", !transient(err)
	}
	if status >= 500 {
		return "", false
	}
	if status != http.StatusOK || page == nil {
		return "", true
	}
	icons, manifest := ParsePage(page, final)
	answered = true
	try := func(list []Icon) string {
		for i, ic := range list {
			if i >= maxVerify {
				break
			}
			ok, settled := verify(ctx, client, ic.URL, userAgent)
			if !settled {
				answered = false
			}
			if ok {
				return ic.URL
			}
		}
		return ""
	}
	if u := try(icons); u != "" {
		return u, true
	}
	if manifest != "" {
		body, mfinal, mstatus, err := fetch(ctx, client, manifest, userAgent, "application/manifest+json,application/json", maxManifestBytes, false)
		switch {
		case err != nil:
			if transient(err) {
				answered = false
			}
		case mstatus >= 500:
			answered = false
		case mstatus == http.StatusOK && body != nil:
			if u := try(ParseManifest(body, mfinal)); u != "" {
				return u, true
			}
		}
	}
	return "", answered
}

// fetch GETs u and returns at most limit bytes of its body, the final URL
// after redirects and the status. With page set, a response that is not HTML
// yields a nil body, and reading stops at the end of the page head.
func fetch(ctx context.Context, client *http.Client, u, userAgent, accept string, limit int, page bool) ([]byte, *url.URL, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, nil, 0, err
	}
	if userAgent != "" {
		req.Header.Set("User-Agent", userAgent)
	}
	req.Header.Set("Accept", accept)
	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, 0, err
	}
	defer resp.Body.Close()
	final := req.URL
	if resp.Request != nil && resp.Request.URL != nil {
		final = resp.Request.URL
	}
	if resp.StatusCode != http.StatusOK {
		return nil, final, resp.StatusCode, nil
	}
	if page {
		ct := strings.ToLower(resp.Header.Get("Content-Type"))
		if ct != "" && !strings.HasPrefix(ct, "text/html") && !strings.HasPrefix(ct, "application/xhtml") {
			return nil, final, resp.StatusCode, nil
		}
	}
	body, err := readHead(resp.Body, limit, page)
	if err != nil && len(body) == 0 {
		return nil, final, 0, err
	}
	return body, final, resp.StatusCode, nil
}

// readHead reads r up to limit bytes; with stopAtHead set it stops once the
// page head has been closed, so a large page is not read for nothing.
func readHead(r io.Reader, limit int, stopAtHead bool) ([]byte, error) {
	var buf bytes.Buffer
	chunk := make([]byte, 16<<10)
	for buf.Len() < limit {
		want := len(chunk)
		if rem := limit - buf.Len(); rem < want {
			want = rem
		}
		n, err := r.Read(chunk[:want])
		if n > 0 {
			from := buf.Len() - 7
			if from < 0 {
				from = 0
			}
			buf.Write(chunk[:n])
			if stopAtHead && headClosed(buf.Bytes()[from:]) {
				break
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return buf.Bytes(), err
		}
	}
	return buf.Bytes(), nil
}

func headClosed(b []byte) bool {
	return bytes.Contains(b, []byte("</head")) || bytes.Contains(b, []byte("</HEAD")) || bytes.Contains(b, []byte("</Head"))
}

// verify fetches the start of an icon and reports whether it is an image at
// least MinSize across, and whether the check was settled (false: no answer
// or a server error, so the outcome says nothing for good).
func verify(ctx context.Context, client *http.Client, u, userAgent string) (ok, settled bool) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return false, true
	}
	if userAgent != "" {
		req.Header.Set("User-Agent", userAgent)
	}
	resp, err := client.Do(req)
	if err != nil {
		return false, !transient(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 500 {
		return false, false
	}
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(ct, "image/") || strings.Contains(ct, "svg") {
		return false, true
	}
	head := make([]byte, 6+16*8)
	n, _ := io.ReadFull(resp.Body, head)
	if edge, known := ImageEdge(head[:n]); known && edge < MinSize {
		return false, true
	}
	return true, true
}

// ImageEdge returns the shorter edge of a PNG (from its header) or the largest
// entry of an ICO (from its directory), and false for any other format or a
// header too short to tell.
func ImageEdge(b []byte) (int, bool) {
	if len(b) >= 24 && string(b[:8]) == "\x89PNG\r\n\x1a\n" && string(b[12:16]) == "IHDR" {
		w := int(binary.BigEndian.Uint32(b[16:20]))
		h := int(binary.BigEndian.Uint32(b[20:24]))
		if h < w {
			w = h
		}
		return w, true
	}
	if len(b) >= 6 && b[0] == 0 && b[1] == 0 && b[2] == 1 && b[3] == 0 {
		count := int(b[4]) | int(b[5])<<8
		best := 0
		for i := 0; i < count && 6+16*(i+1) <= len(b); i++ {
			e := b[6+16*i:]
			w, h := int(e[0]), int(e[1])
			if w == 0 {
				w = 256
			}
			if h == 0 {
				h = 256
			}
			if h < w {
				w = h
			}
			if w > best {
				best = w
			}
		}
		if best > 0 {
			return best, true
		}
	}
	return 0, false
}

// transient reports whether err leaves the lookup open (a timeout, the
// network down, a refused connection), as opposed to a site that definitely
// cannot be read over https: a name that does not exist, or a TLS handshake
// that failed on the certificate or met a plain-http server.
func transient(err error) bool {
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) && dnsErr.IsNotFound {
		return false
	}
	var certErr *tls.CertificateVerificationError
	var hostErr x509.HostnameError
	var authErr x509.UnknownAuthorityError
	var invalidErr x509.CertificateInvalidError
	var recErr tls.RecordHeaderError
	if errors.As(err, &certErr) || errors.As(err, &hostErr) || errors.As(err, &authErr) ||
		errors.As(err, &invalidErr) || errors.As(err, &recErr) {
		return false
	}
	return true
}

// FindFunc is the lookup a Cache runs for a host it has no answer for.
type FindFunc func(ctx context.Context, host string) (icon string, answered bool)

// Cache remembers Find's answers per host: a settled answer (an icon or none)
// for HitTTL, an unsettled one for RetryTTL. Concurrent lookups of one host
// share a single request, and at most a few hosts are looked up at once.
type Cache struct {
	find     FindFunc
	hitTTL   time.Duration
	retryTTL time.Duration
	sem      chan struct{}

	mu       sync.Mutex
	m        map[string]cacheEntry
	inflight map[string]*call
}

type cacheEntry struct {
	icon     string
	answered bool
	until    time.Time
}

type call struct {
	done     chan struct{}
	icon     string
	answered bool
}

// maxEntries bounds the cache; when full it starts over.
const maxEntries = 512

// NewCache returns a cache around find. A settled answer is kept for hitTTL,
// an unsettled one for retryTTL; at most maxParallel lookups run at once.
func NewCache(find FindFunc, hitTTL, retryTTL time.Duration, maxParallel int) *Cache {
	if maxParallel < 1 {
		maxParallel = 1
	}
	return &Cache{find: find, hitTTL: hitTTL, retryTTL: retryTTL, sem: make(chan struct{}, maxParallel),
		m: map[string]cacheEntry{}, inflight: map[string]*call{}}
}

// Lookup returns the icon host declares, from the cache when it can.
func (c *Cache) Lookup(ctx context.Context, host string) (icon string, answered bool) {
	host = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	if !Eligible(host) {
		return "", true
	}
	c.mu.Lock()
	if e, ok := c.m[host]; ok && time.Now().Before(e.until) {
		c.mu.Unlock()
		return e.icon, e.answered
	}
	if cl, ok := c.inflight[host]; ok {
		c.mu.Unlock()
		select {
		case <-cl.done:
			return cl.icon, cl.answered
		case <-ctx.Done():
			return "", false
		}
	}
	cl := &call{done: make(chan struct{})}
	c.inflight[host] = cl
	c.mu.Unlock()

	select {
	case c.sem <- struct{}{}:
		cl.icon, cl.answered = c.find(ctx, host)
		<-c.sem
	case <-ctx.Done():
		cl.icon, cl.answered = "", false
	}

	ttl := c.hitTTL
	if !cl.answered {
		ttl = c.retryTTL
	}
	c.mu.Lock()
	delete(c.inflight, host)
	if len(c.m) >= maxEntries {
		c.m = map[string]cacheEntry{}
	}
	c.m[host] = cacheEntry{icon: cl.icon, answered: cl.answered, until: time.Now().Add(ttl)}
	c.mu.Unlock()
	close(cl.done)
	return cl.icon, cl.answered
}
