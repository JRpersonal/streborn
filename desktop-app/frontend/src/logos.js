// logos.js — station logo / icon resolution.
//
// STR always tries the station's own pictures first (Jens, 2026-12-10).
// The order, the same in the Go resolver (ResolveStationLogo), on the
// phone page and in a saved key's chain:
//   1. the large icon the station's homepage declares (apple-touch-icon,
//      a rel="icon" of 120 px or more, or its manifest icon), ONLY for a
//      station the user plays or keeps: a key, a Recently-played entry
//      (logoImgTag's allowHomepage; Jens, 2026-12-10, privacy). Search,
//      browse and favorites tiles skip this step. Finding it means reading
//      the page head, so only Go does that: the desktop's
//      ResolveStationLogo when such a tile is drawn, and the speaker's
//      agent when a key is saved (it puts the icon at the front of the
//      chain) and for the phone page's keys (/art?home=);
//   2. the station's HTTPS favicon from radio-browser;
//   3. the homepage's own /favicon.ico;
//   4. the DuckDuckGo icon service, per station host, a 48 px favicon;
//   5. an HTTP-only favicon as a late attempt, and finally a locally
//      generated monogram (a data: URI, no network).
// DuckDuckGo is the only external favicon service and is hit only when
// the station has no usable logo of its own; Google's was deliberately
// excluded (data mining).

import { escapeAttr, wellFormed } from './utils.js';

export function extractHost(u) {
  if (!u) return '';
  try { return new URL(u).hostname; } catch { return ''; }
}

// rootDomain strips the first subdomain. "stream.rockland-digital.de"
// → "rockland-digital.de", "icecast.wdr.de" → "wdr.de". The favicon
// services often hit even when the streaming host itself has no
// branded logo.
export function rootDomain(host) {
  if (!host) return '';
  const parts = host.split('.');
  if (parts.length < 3) return host;
  return parts.slice(1).join('.');
}

// SHARED_HOST_DOMAINS and SHARED_HOST_APEX_LABELS mirror the Go package
// stationhost (stationhost.SharedDomains, SharedApexLabels), the rule the
// agent and the desktop's ResolveStationLogo apply; stationhost_test.go fails
// when this copy drifts. Under a shared or dynamic-DNS domain neither the host
// nor its root domain is the station's, so no logo is looked up by it: a
// station streaming from a *.ddns.net host got ddns.net's favicon (#1773).
export const SHARED_HOST_DOMAINS = [
  'ddns.net', 'no-ip.com', 'no-ip.org', 'no-ip.biz', 'no-ip.info', 'noip.me',
  'hopto.org', 'zapto.org', 'sytes.net', 'myftp.org', 'myftp.biz',
  'servemp3.com', 'serveftp.com', 'redirectme.net',
  'homeip.net',
  'duckdns.org', 'freeddns.org', 'myddns.me', 'dynu.net', 'ddnsfree.com',
  'mooo.com', 'afraid.org', 'chickenkiller.com',
  'ngrok.io', 'trycloudflare.com',
];
export const SHARED_HOST_APEX_LABELS = ['dyndns', 'dnsalias'];

// sharedLogoHost reports whether a station host is an IP literal or sits
// under a shared or dynamic-DNS domain, so it must not be used, nor its root
// domain, to look up a logo. Same rule as stationhost.Shared.
export function sharedLogoHost(host) {
  const h = String(host || '').trim().toLowerCase().replace(/^\[|\]$/g, '').replace(/\.$/, '');
  if (!h) return false;
  if (/^\d{1,3}(\.\d{1,3}){3}$/.test(h) || h.includes(':')) return true;
  if (SHARED_HOST_DOMAINS.some((d) => h === d || h.endsWith('.' + d))) return true;
  const labels = h.split('.');
  return labels.length >= 2 && SHARED_HOST_APEX_LABELS.includes(labels[labels.length - 2]);
}

// SITE_SECOND_LEVEL_LABELS mirror stationhost's secondLevelLabels: under a
// two-letter country code they form a public suffix of their own (co.uk,
// com.au, or.at), so a site there is three labels long.
export const SITE_SECOND_LEVEL_LABELS = ['co', 'com', 'net', 'org', 'ac', 'gov', 'edu', 'or', 'ne', 'go', 'gv', 'gob', 'mil', 'nom', 'ltd', 'plc', 'sch'];

// siteDomain returns the registered domain a host belongs to, as
// stationhost.SiteDomain: "bestofrockfm.stream.vip" -> "stream.vip",
// "www.bbc.co.uk" -> "bbc.co.uk".
export function siteDomain(host) {
  const h = String(host || '').trim().toLowerCase().replace(/^\[|\]$/g, '').replace(/\.$/, '');
  if (!h || /^\d{1,3}(\.\d{1,3}){3}$/.test(h) || h.includes(':')) return h;
  const l = h.split('.');
  const n = l.length;
  if (n < 3) return h;
  if (l[n - 1].length === 2 && SITE_SECOND_LEVEL_LABELS.includes(l[n - 2])) return l.slice(n - 3).join('.');
  return l.slice(n - 2).join('.');
}

// streamHostOfStation reports whether a stream host may be used to look up the
// station's logo, as stationhost.StreamHostOfStation: only on the homepage's
// site. A stream hosting company's icon is the company's: every "Best Of
// Rock.FM" station streams from bestofrockfm.stream.vip and wore stream.vip's
// thin black icon, invisible on the dark theme (2026-12-13).
export function streamHostOfStation(streamHost, homepageHost) {
  const s = siteDomain(streamHost);
  const h = siteDomain(homepageHost);
  return !!s && !!h && s === h && !sharedLogoHost(streamHost);
}

// iconServicesFor yields favicon-service URLs for a host. We only
// query DuckDuckGo's privacy-friendly icon service. The Google
// equivalent (www.google.com/s2/favicons) used to live in this list
// too but was removed on user request — it is a data-mining service
// and the few extra logos it might resolve are not worth handing
// every browse session to Google.
export function iconServicesFor(host) {
  if (!host) return [];
  return [
    `https://icons.duckduckgo.com/ip3/${host}.ico`,
  ];
}

// monogramDataUri builds a self-contained SVG tile from a station's
// name: its first character on a colour derived from the name. It is a
// data: URI, so it renders instantly with NO network request and leaks
// nothing to anyone. This is the terminal fallback, replacing the old
// idea of a third-party "always returns an image" service (icon.horse),
// which in practice returned HTTP 504 for obscure stations after a
// ~15 s hang, the very stations that have no logo to begin with.
function monogramColor(seed) {
  let h = 0;
  for (let i = 0; i < seed.length; i++) h = (h * 31 + seed.charCodeAt(i)) >>> 0;
  return `hsl(${h % 360} 40% 38%)`;
}
// LOGO_FIT_RATIO is how far from square a logo may be before its tile stops
// cropping it. A station tile is square and crops to fill it (object-fit:
// cover), which suits a square icon. Many broadcasters' own logos are wide
// wordmarks instead: WDR's per-station logos are 170 x 75 or 256 x 144, and
// cropped to a square every one of them read "DR" or "/DR" (Jens, 2026-12-14).
export const LOGO_FIT_RATIO = 1.2;

// isOffSquareLogo reports whether an image of w x h pixels is wide or tall
// enough that the tile draws it whole (main.js adds the logo-fit class) rather
// than cropping it. Unknown sizes count as square.
export function isOffSquareLogo(w, h) {
  if (!(w > 0) || !(h > 0)) return false;
  const r = w / h;
  return r > LOGO_FIT_RATIO || r < 1 / LOGO_FIT_RATIO;
}

// logoFitOnLoad sets or clears the logo-fit class on a logo tile that just
// finished loading. Only station logo tiles (data-logo-mono or data-fallbacks)
// are touched; a square image, such as the monogram a failed logo falls back
// to, takes the class off again. An album cover (data-logo-cover, the Spotify
// keys) always fills its square: a key's picture is cropped to one framed size
// whatever the cover's shape (#2229).
export function logoFitOnLoad(e) {
  const img = e && e.target;
  if (!img || img.tagName !== 'IMG' || !img.hasAttribute) return;
  if (!img.hasAttribute('data-logo-mono') && !img.hasAttribute('data-fallbacks')) return;
  if (img.hasAttribute('data-logo-cover')) return;
  img.classList.toggle('logo-fit', isOffSquareLogo(img.naturalWidth, img.naturalHeight));
}

// installLogoFitListener registers logoFitOnLoad as ONE capture-phase 'load'
// listener on root, which must be the document. 'load' does not bubble, and
// unlike 'error' an element's 'load' event never reaches window at all (the
// DOM spec cuts the event path at the document for 'load'), so a listener on
// window never fires: the first version of this fix did exactly that and
// changed nothing on screen (2026-12-14).
export function installLogoFitListener(root) {
  root.addEventListener('load', logoFitOnLoad, true);
}

// monogramLetter is the character a monogram shows: the name's first letter or
// digit, taken whole. It used to be charAt(0), the first UTF-16 code unit, so
// "\u{1F4FA} RFI Monde" gave half of the emoji's surrogate pair; encodeURIComponent
// threw on it, and because every search result draws its monogram, that one
// station turned the whole Find stations list into "String contained an
// illegal UTF-16 sequence" (#2640). A leading emoji or symbol is skipped (the
// tile says "R" for that station); a name with no letter or digit at all shows
// its first whole character.
export function monogramLetter(name) {
  const chars = Array.from(wellFormed(name).trim());
  const pick = chars.find((c) => /[\p{L}\p{N}]/u.test(c)) || chars[0] || '?';
  return pick.toUpperCase();
}

// MONOGRAM_FALLBACK is the plain "?" tile, drawn should a name still defeat
// the encoder: a station's picture never takes its row down with it.
const MONOGRAM_FALLBACK = 'data:image/svg+xml;utf8,' + encodeURIComponent(
  '<svg xmlns="http://www.w3.org/2000/svg" width="160" height="160">' +
  '<rect width="160" height="160" rx="14" fill="hsl(0 0% 38%)"/></svg>');

export function monogramDataUri(name) {
  const raw = wellFormed(name || '?').trim();
  const ch = monogramLetter(raw)
    .replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');
  const bg = monogramColor(raw || '?');
  const svg =
    `<svg xmlns="http://www.w3.org/2000/svg" width="160" height="160">` +
    `<rect width="160" height="160" rx="14" fill="${bg}"/>` +
    `<text x="80" y="108" font-family="Segoe UI,Arial,sans-serif" font-size="84" ` +
    `font-weight="700" fill="#ffffff" text-anchor="middle">${ch}</text></svg>`;
  try {
    return 'data:image/svg+xml;utf8,' + encodeURIComponent(svg);
  } catch {
    return MONOGRAM_FALLBACK;
  }
}

// stationLogoCandidates returns an ordered list of icon URLs to try
// for a station. The browser's onerror cascade walks the list and
// keeps the first one that loads.
//
// Ordering rationale (the homepage's declared icon, which goes ahead of
// all of these, is looked up in Go, see the header of this file):
//   1. The station's own radio-browser `favicon`, but ONLY when it is
//      HTTPS. That is the authentic, often highest-quality logo, so it
//      goes first when it can actually load. The reason it was not
//      first historically is that many of these URLs are unreliable:
//      HTTP-only ones are blocked as mixed content in the secure
//      webview, and some return 402/403 (e.g. REYFM behind a Cloudflare
//      paywall). Gating on HTTPS removes the most common failure (mixed
//      content) so the true logo wins whenever it is servable.
//   2. The homepage's own /favicon.ico: still the station's picture, so
//      ahead of any third party. Never for a shared or dynamic-DNS host.
//   3. DuckDuckGo's privacy-friendly icon service, derived from the
//      station's hostnames. Reliable clean 200/404 and a normalised
//      square favicon, but only 48 px, so it comes after everything the
//      station serves itself.
//   4. An HTTP-only radio-browser favicon as a late attempt (blocked
//      today, harmless to keep for non-secure contexts).
//   (The terminal fallback, a locally generated monogram, is appended
//    in logoImgTag, not here, see monogramDataUri.)
//
// Privacy is the tie-breaker for this order. The onerror cascade fires
// sequentially: only the candidates up to the first success are ever
// requested. Putting the station's own favicon first means a station
// with a working logo costs ZERO third-party requests: DuckDuckGo never
// learns the user is looking at it. DuckDuckGo (the only external
// favicon service) is reached solely when the station provides no usable
// logo of its own, and each request leaks nothing but that station's
// public domain. When even that misses, the fallback is a local
// monogram, no network at all. Google's favicon service is deliberately
// excluded (data mining), and icon.horse was dropped after it returned
// HTTP 504 (a ~15 s hang) for exactly the obscure stations it was meant
// to cover.
export function stationLogoCandidates(s) {
  const out = [];
  const push = (u) => { if (u && !out.includes(u)) out.push(u); };

  const hosts = [];
  const homeHost = extractHost(s.homepage);
  for (const u of [s.homepage, s.url, s.url_resolved]) {
    const h = extractHost(u);
    // Not by a shared or dynamic-DNS host, nor its root domain (#1773), and a
    // stream host only on the homepage's site (streamHostOfStation).
    if (sharedLogoHost(h)) continue;
    if (u !== s.homepage && !streamHostOfStation(h, homeHost)) continue;
    if (h && !hosts.includes(h)) hosts.push(h);
    const r = rootDomain(h);
    if (r && !hosts.includes(r)) hosts.push(r);
  }

  // 1. The station's own favicon, first, but only if HTTPS.
  const faviconHttps = s.favicon && /^https:/i.test(s.favicon);
  if (faviconHttps) push(s.favicon);
  // 1b. The broadcaster's site icon the favicon replaced (radiobrowser
  //     familylogo.go): the station logo is often an SVG the speaker display
  //     cannot draw, and the agent hands the display the first raster entry.
  if (s.site_favicon && /^https:/i.test(s.site_favicon)) push(s.site_favicon);

  // 2. The homepage's own /favicon.ico, never for a shared host (#1773).
  const brand = extractHost(s.homepage).toLowerCase();
  if (brand && brand.includes('.') && !sharedLogoHost(brand)) push(`https://${brand}/favicon.ico`);

  // 3. DuckDuckGo icon service per host.
  for (const h of hosts) {
    for (const svc of iconServicesFor(h)) push(svc);
  }

  // 4. An HTTP-only radio-browser favicon, deferred to the end.
  if (s.favicon && !faviconHttps) push(s.favicon);

  // Note: the local monogram terminal fallback is appended only in the
  // live <img> cascade (logoImgTag), not here, so persisted preset art
  // and UPnP albumArtURI stay real http(s) URLs the speaker can fetch.
  return out;
}

// logoHostsFor derives the candidate hostnames (homepage / stream /
// resolved URL plus their root domains) used to look up a station logo.
export function logoHostsFor(s) {
  const hosts = [];
  if (!s) return hosts;
  const push = (h) => { if (h && !hosts.includes(h)) hosts.push(h); };
  const homeHost = extractHost(s.homepage);
  for (const u of [s.homepage, s.url, s.url_resolved]) {
    const h = extractHost(u);
    // Not by a shared or dynamic-DNS host, nor its root domain (#1773), and a
    // stream host only on the homepage's site (streamHostOfStation).
    if (!h || sharedLogoHost(h)) continue;
    if (u !== s.homepage && !streamHostOfStation(h, homeHost)) continue;
    push(h);
    push(rootDomain(h));
    // Try the www. and apex variants too: DuckDuckGo's icon service knows some
    // domains only under www. (e.g. www.rts.ch returns an icon while rts.ch
    // 404s) and others only at the apex, so emitting both widens the hit rate
    // for stations whose homepage is the bare apex. Extra misses are cheap
    // 404 HEADs the resolver discards.
    if (h.startsWith('www.')) push(h.slice(4));
    else if (h.split('.').length === 2) push('www.' + h);
    const r = rootDomain(h);
    if (r && r.split('.').length === 2) push('www.' + r);
  }
  return hosts;
}

// logoImgTag renders the station tile. The local monogram (a data: URI)
// is the immediate src, so a tile shows instantly with no network and no
// blank or placeholder flash. The real logo, if any, is resolved
// asynchronously by the Go backend (ResolveStationLogo, driven by the
// MutationObserver in main.js) and swapped in. data-logo-brand is the
// homepage host. Go reads the icon the homepage declares (step 1 of the
// order) ONLY when the caller passes { allowHomepage: true }, which marks
// the tile with data-logo-home="1": a station the user plays or keeps (a
// preset key, a Recently-played entry). The station learns the user's
// address anyway once its stream plays. A search result, a browse list or a
// favorites list leaves it off (Jens, 2026-12-10, privacy), so a station the
// user never played is not asked; its tile keeps the order without that step. Resolution must run in Go
// because DuckDuckGo serves its "no icon" 404 as a grey chevron image
// that the webview would otherwise display; only Go can read the HTTP
// status to reject it. The data- attributes carry what Go needs.
export function logoImgTag(s, cssClass, { allowHomepage = false } = {}) {
  const mono = monogramDataUri(s && s.name);
  const fav = (s && typeof s.favicon === 'string') ? s.favicon : '';
  const brand = extractHost(s && s.homepage);
  const hosts = logoHostsFor(s).join('|');
  return `<img class="${cssClass}"
            src="${escapeAttr(mono)}"
            data-logo-mono="${escapeAttr(mono)}"
            data-logo-fav="${escapeAttr(fav)}"
            data-logo-brand="${escapeAttr(brand)}"${allowHomepage ? `
            data-logo-home="1"` : ''}
            data-logo-hosts="${escapeAttr(hosts)}"/>`;
}

// bestLogoForStation returns the best available logo URL for a
// station. Used when saving to a preset slot so the preset button
// and the box both have a logo to show.
export function bestLogoForStation(s) {
  return stationLogoCandidates(s)[0] || '';
}

// stationLogoChain returns all logo candidates as a pipe-separated
// string. Persisted into preset.art so the frontend can keep
// cascading through fallbacks even after an app restart. The stick
// agent splits the pipe-separated art at PlayURL time and uses only
// the first entry as the UPnP albumArtURI.
export function stationLogoChain(s) {
  return stationLogoCandidates(s).join('|');
}

// SPOTIFY_LOGO is a self-contained green Spotify glyph (SVG data URI), shown on
// a Spotify preset key and a Spotify Recently-played card until (or instead of,
// when it has none or it fails) the stored cover loads.
export const SPOTIFY_LOGO = "data:image/svg+xml,%3Csvg%20xmlns='http://www.w3.org/2000/svg'%20viewBox='0%200%20168%20168'%3E%3Ccircle%20cx='84'%20cy='84'%20r='84'%20fill='%231ED760'/%3E%3Cpath%20fill='none'%20stroke='%23000'%20stroke-width='13'%20stroke-linecap='round'%20d='M37%2099c30-9%2065-7%2092%209M35%2075c34-10%2076-7%20105%2011M33%2050c38-11%2086-7%20118%2012'/%3E%3C/svg%3E";

// spotifyCoverImgTag renders a Spotify key's tile image: the playlist or album
// cover the agent stored on the preset (Spotify's own picture of the playlist
// from the save, or, for a playlist Spotify's lookup does not name, the album
// cover of a song the key played, #1870; stored once and then left alone, so
// unlike the live now-playing art it neither changes nor lags), with the
// Spotify glyph as the immediate
// src and as the fallback. It rides the same Go-validated hydration as
// logoImgTag (data-logo-mono is the glyph, data-logo-fav the cover; no hosts
// and no brand, so the DuckDuckGo and brand-favicon lookups never run for it):
// the cover replaces the glyph only once ResolveStationLogo has seen it answer
// with an image, and a cover that still fails to draw drops back to the glyph.
// Only an http(s) cover is handed over; anything else (empty, a data: URI, a
// box-local path) keeps the plain glyph, which is what a key saved before the
// cover was filled shows.
export function spotifyCoverImgTag(art, cssClass) {
  const first = String(art || '').split('|').map((c) => c.trim()).find(Boolean) || '';
  const cover = /^https?:\/\//i.test(first) ? first : '';
  if (!cover) {
    return `<img class="${cssClass}" alt="" src="${escapeAttr(SPOTIFY_LOGO)}"/>`;
  }
  return `<img class="${cssClass}" alt=""
            src="${escapeAttr(SPOTIFY_LOGO)}"
            data-logo-cover="1"
            data-logo-mono="${escapeAttr(SPOTIFY_LOGO)}"
            data-logo-fav="${escapeAttr(cover)}"
            data-logo-brand=""
            data-logo-hosts=""/>`;
}
