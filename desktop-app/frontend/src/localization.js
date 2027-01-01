// localization.js: country code helpers, genre canonicalisation, and
// translation tables for radio-browser tags.
//
// radio-browser.info emits country and tag strings in English (or a
// techie short form). Display labels live in the i18n bundles under
// the prefixes "country.<lowercased name>" and "genre.<canonical
// tag>". This module is locale-agnostic: it canonicalises the input
// and hands the canonical key to tLookup, so a single bundle swap in
// i18n flips every country and genre label.

import { t, tLookup, getLocale } from './i18n/index.js';

// regionName localizes a country to the active app language using the
// platform's Intl.DisplayNames (the Wails webview is Chromium, which
// supports it). This localizes the country dropdown for EVERY app
// language without hand-translated tables. Falls back to the i18n
// country table, then the raw key. Cached per locale.
let _regionDN = null;
let _regionDNLocale = null;
function regionName(cc, fallbackKey) {
  if (cc) {
    try {
      const loc = getLocale();
      if (_regionDNLocale !== loc) {
        _regionDN = new Intl.DisplayNames([loc], { type: 'region' });
        _regionDNLocale = loc;
      }
      const n = _regionDN.of(cc.toUpperCase());
      if (n && n.toUpperCase() !== cc.toUpperCase()) return n;
    } catch (_) {
      // Intl.DisplayNames unavailable / bad code: fall through.
    }
  }
  return translateCountry(fallbackKey);
}

// SKIP_TAGS: tags that are meaningless / are languages / are countries
// / regions / proper nouns. Filtered out before chip rendering or
// per-station tag pills. Language and country already have dedicated
// dropdowns, so duplicating them as tags is noise.
const SKIP_TAGS = new Set([
  // generic noise
  'music', 'música', 'musica', 'musik', 'sound', 'sounds',
  'radio', 'radios', 'radyo', 'station', 'estación', 'estacion',
  'fm', 'am', 'ukw',
  'live', 'online', 'internet', 'internet radio', 'streaming',
  '24/7', '24 7', '24h', 'free', 'best', 'good', 'good music', 'best music',
  'mp3', 'aac', 'flac',
  // languages
  'español', 'spanish', 'espanol',
  'deutsch', 'german', 'germany',
  'english', 'englisch',
  'français', 'francais', 'french',
  'italiano', 'italian',
  'português', 'portuguese',
  // countries / regions / continents
  'mexico', 'méxico', 'brazil', 'brasil', 'argentina', 'chile', 'colombia',
  'peru', 'venezuela', 'usa', 'canada', 'kanada',
  'norteamérica', 'norteamerica', 'sudamérica', 'sudamerica',
  'latinoamérica', 'latinoamerica', 'latin america',
  'américa', 'america', 'europa', 'europe', 'asia', 'africa', 'oceania',
  // known junk encountered in real samples
  'moi merino',
]);

// GENRE_ALIAS: canonicalise common duplicates onto one value.
const GENRE_ALIAS = {
  'pop music': 'pop',
  'pop musik': 'pop',
  'rock music': 'rock',
  'rock musik': 'rock',
  'classic': 'classical',
  'classic music': 'classical',
  'classical music': 'classical',
  'classic rock': 'classic rock', // keep separate, do NOT collapse into rock
  'klassik': 'classical',
  'klassische musik': 'classical',
  'dance music': 'dance',
  'electronic music': 'electronic',
  'electro music': 'electro',
  '80s80s': '80s',
  '90s90s': '90s',
  '2000s': '00s',
  '2010s': '10s',
  'top40': 'top 40',
  'r&b': 'rnb',
  'r and b': 'rnb',
  'rhythm and blues': 'rnb',
  'hip-hop': 'hip hop',
  'hiphop': 'hip hop',
  'heavy-metal': 'heavy metal',
  'oeffentlich rechtlich': 'public radio',
  'oeffentlich-rechtlich': 'public radio',
  'news talk': 'news',
  'news radio': 'news',
  'nachrichten': 'news',
  'sport': 'sports',
  'electronica': 'electronic',
};

// GENRE_CORE: 14 globally relevant pills, always rendered regardless
// of how many stations the current country actually has on each tag.
// Ordered roughly by mass-appeal so the visible row reads top-down.
// Curated from radio-browser's global tag stationcount distribution
// plus Statista/Nielsen radio-format share data.
export const GENRE_CORE = [
  'pop', 'rock', 'hits', 'oldies',
  'jazz', 'classical', 'chillout',
  'dance', 'electronic', 'house',
  'hip hop', 'latin',
  '80s', '90s',
  'news',
];

// GENRE_BY_COUNTRY: bubble these tags up as the "for your country"
// row, in front of the core pills. Max 2 per country to keep the
// visual budget tight. Country code matches state.searchCountry (ISO
// 3166 alpha-2, uppercase).
export const GENRE_BY_COUNTRY = {
  'DE': ['schlager', 'deutschrap'],
  'AT': ['schlager', 'volksmusik'],
  'CH': ['schlager', 'volksmusik'],
  'US': ['country', 'rnb'],
  'CA': ['country', 'rnb'],
  'AU': ['country', 'indie'],
  'GB': ['indie', 'rnb'],
  'IE': ['folk', 'indie'],
  'FR': ['chanson', 'variété'],
  'IT': ['italo', 'italian'],
  'ES': ['reggaeton', 'salsa'],
  'PT': ['fado', 'pimba'],
  'MX': ['reggaeton', 'salsa'],
  'AR': ['reggaeton', 'salsa'],
  'CO': ['reggaeton', 'salsa'],
  'CL': ['reggaeton', 'salsa'],
  'PE': ['reggaeton', 'salsa'],
  'VE': ['reggaeton', 'salsa'],
  'BR': ['sertanejo', 'samba'],
  'JP': ['j-pop', 'anime'],
  'KR': ['k-pop', 'kpop'],
  'IN': ['bollywood', 'bhangra'],
  'NL': ['levenslied', 'nederlandstalig'],
  'BE': ['chanson', 'levenslied'],
  'TR': ['turkish', 'halk'],
  'PL': ['disco polo', 'polski'],
  'CZ': ['folk', 'country'],
  'RU': ['russian', 'retro'],
  'UA': ['ukrainian', 'retro'],
  'GR': ['greek', 'laika'],
  'SE': ['svensk', 'nordic'],
  'NO': ['norsk', 'nordic'],
  'DK': ['dansk', 'nordic'],
  'FI': ['suomi', 'nordic'],
};

// translateCountry looks up the display name for a country emitted by
// radio-browser. The input arrives in mixed case English; the bundle
// keys are lowercased English. Unknown countries return the raw input.
export function translateCountry(name) {
  if (!name) return '';
  return tLookup('country', name) || name;
}

// canonGenre canonicalises a tag for filtering. Returns empty string
// if the tag is in SKIP_TAGS (i.e. should not be displayed at all).
export function canonGenre(t) {
  const key = (t || '').toLowerCase().trim();
  if (!key) return '';
  if (SKIP_TAGS.has(key)) return '';
  return GENRE_ALIAS[key] || key;
}

// titleWords capitalises the first letter of every word. Unicode-aware on
// purpose: the ASCII \b\w pattern treats letters like ñ or é as word
// breaks, which turned radio-browser's "español" into "EspañOl".
export function titleWords(s) {
  return String(s || '').replace(/(^|[^\p{L}\p{M}\p{N}'])(\p{L})/gu, (_, pre, c) => pre + c.toUpperCase());
}

// translateGenre canonicalises a tag and translates it for display.
export function translateGenre(tag) {
  const key = canonGenre(tag);
  if (!key) return '';
  const localized = tLookup('genre', key);
  if (localized) return localized;
  // Acronyms (BBC, WDR, ORF, ...) stay verbatim.
  if (/^[A-Z0-9]{2,5}$/.test(tag)) return tag;
  return titleWords(key);
}

export function translateTags(tagsCsv) {
  if (!tagsCsv) return [];
  const seen = new Set();
  const out = [];
  for (const raw of tagsCsv.split(',')) {
    const tag = translateGenre(raw);
    if (tag && !seen.has(tag.toLowerCase())) {
      seen.add(tag.toLowerCase());
      out.push(tag);
    }
  }
  return out;
}

// ---------- Country code → flag emoji ----------
// ISO 3166-1 alpha-2 to regional indicator symbol (Unicode flag).
// Whether these draw as a flag depends on the FONTS on the machine, not on the
// operating system: Microsoft's Segoe UI Emoji ships no regional indicators, so
// a stock Windows shows two letters, while a Windows with a flag-capable emoji
// font installed shows the flag like macOS and most Linux desktops do. The
// dropdowns therefore measure instead of guessing (flagsRenderNatively); the
// language picker sidesteps the question entirely with inline SVG, which is why
// it shows flags everywhere including on a stock Windows.
export const IS_WINDOWS = typeof navigator !== 'undefined' && /Windows/i.test(navigator.userAgent || '');

// flagsSupportedFromWidths decides, from two text measurements, whether the
// font actually draws country flags.
//
// A font that has them composes the two regional indicators into ONE glyph, so
// the pair is about as wide as a single indicator. A font that does not draws
// two separate letter boxes, so the pair is about twice as wide. Measuring beats
// asking the platform: the same Windows 11 build shows flags on one machine and
// letters on another depending on which fonts are installed, and a user report
// of exactly that pair (2026-08-12) is what retired the user-agent check.
export function flagsSupportedFromWidths(pairWidth, singleWidth) {
  if (!(pairWidth > 0) || !(singleWidth > 0)) return false;
  return pairWidth < singleWidth * 1.5;
}

// flagsRenderNatively measures once per session whether emoji flags are drawn.
// Falls back to "no" whenever it cannot measure (no DOM, no canvas), which is
// the safe direction: a missing flag costs a little colour, a broken one looks
// like a bug in the app.
let flagSupportCache = null;
export function flagsRenderNatively() {
  if (flagSupportCache !== null) return flagSupportCache;
  flagSupportCache = false;
  try {
    if (typeof document === 'undefined') return flagSupportCache;
    const ctx = document.createElement('canvas').getContext('2d');
    if (!ctx) return flagSupportCache;
    ctx.font = '16px sans-serif';
    const pair = ctx.measureText('\u{1F1E9}\u{1F1EA}').width;
    const single = ctx.measureText('\u{1F1E9}').width;
    flagSupportCache = flagsSupportedFromWidths(pair, single);
  } catch { /* keep the safe default */ }
  return flagSupportCache;
}

// optFlag returns the emoji flag plus a trailing space for use in a
// <select> <option>, or '' where the font would draw two letters instead.
// A native <option> cannot host the inline SVG the language picker uses, so
// this is emoji or nothing.
export function optFlag(cc) {
  if (!flagsRenderNatively()) return '';
  const f = flagFromCC(cc);
  return f ? f + ' ' : '';
}

// FLAGLESS_CODES: codes whose regional indicator pair composes into a
// flag in NO mainstream emoji font. Kosovo (XK) is a user assigned ISO
// code and its flag emoji was never added to Unicode, so even a flag
// capable font draws two dotted letter boxes where every neighbouring
// country shows a flag. Returning no flag on purpose keeps the entry
// clean instead of decorated with glyph debris.
const FLAGLESS_CODES = new Set(['XK']);

export function flagFromCC(cc) {
  if (!cc || cc.length !== 2) return '';
  if (FLAGLESS_CODES.has(cc.toUpperCase())) return '';
  const A = 0x1F1E6;
  const c0 = cc.toUpperCase().charCodeAt(0) - 65;
  const c1 = cc.toUpperCase().charCodeAt(1) - 65;
  if (c0 < 0 || c0 > 25 || c1 < 0 || c1 > 25) return '';
  return String.fromCodePoint(A + c0) + String.fromCodePoint(A + c1);
}

// flagSvg returns an inline SVG flag for the small, fixed set of UI
// locales (the language picker), or '' for anything else. Unicode flag
// emoji do NOT render on Windows: Microsoft's "Segoe UI Emoji" ships no
// regional-indicator (country flag) glyphs by design, and no other
// Windows system font does either, so flagFromCC shows two letters on
// Windows while macOS (Apple Color Emoji) shows a real flag. Inline SVG
// renders identically on every platform. Only the picker's handful of
// flags use this; the long country <select> dropdowns keep emoji
// (native <option> cannot host inline SVG anyway).
const LOCALE_FLAG_SVG = {
  GB: '<svg class="loc-flag-svg" viewBox="0 0 60 30" width="22" height="13" aria-hidden="true"><rect width="60" height="30" fill="#012169"/><path d="M0,0 L60,30 M60,0 L0,30" stroke="#fff" stroke-width="6"/><path d="M0,0 L60,30 M60,0 L0,30" stroke="#C8102E" stroke-width="3"/><rect x="25" width="10" height="30" fill="#fff"/><rect y="10" width="60" height="10" fill="#fff"/><rect x="27" width="6" height="30" fill="#C8102E"/><rect y="12" width="60" height="6" fill="#C8102E"/></svg>',
  DE: '<svg class="loc-flag-svg" viewBox="0 0 5 3" width="21" height="13" aria-hidden="true"><rect width="5" height="3" fill="#000"/><rect y="1" width="5" height="1" fill="#D00"/><rect y="2" width="5" height="1" fill="#FFCE00"/></svg>',
  FR: '<svg class="loc-flag-svg" viewBox="0 0 3 2" width="20" height="13" aria-hidden="true"><rect width="3" height="2" fill="#fff"/><rect width="1" height="2" fill="#0055A4"/><rect x="2" width="1" height="2" fill="#EF4135"/></svg>',
  ES: '<svg class="loc-flag-svg" viewBox="0 0 3 2" width="20" height="13" aria-hidden="true"><rect width="3" height="2" fill="#AA151B"/><rect y="0.5" width="3" height="1" fill="#F1BF00"/></svg>',
  IT: '<svg class="loc-flag-svg" viewBox="0 0 3 2" width="20" height="13" aria-hidden="true"><rect width="3" height="2" fill="#fff"/><rect width="1" height="2" fill="#009246"/><rect x="2" width="1" height="2" fill="#CE2B37"/></svg>',
  JP: '<svg class="loc-flag-svg" viewBox="0 0 3 2" width="20" height="13" aria-hidden="true"><rect width="3" height="2" fill="#fff"/><circle cx="1.5" cy="1" r="0.6" fill="#BC002D"/></svg>',
  UA: '<svg class="loc-flag-svg" viewBox="0 0 3 2" width="20" height="13" aria-hidden="true"><rect width="3" height="2" fill="#FFD700"/><rect width="3" height="1" fill="#0057B7"/></svg>',
  NL: '<svg class="loc-flag-svg" viewBox="0 0 3 2" width="20" height="13" aria-hidden="true"><rect width="3" height="2" fill="#21468B"/><rect width="3" height="1.333" fill="#fff"/><rect width="3" height="0.667" fill="#AE1C28"/></svg>',
  PL: '<svg class="loc-flag-svg" viewBox="0 0 8 5" width="20" height="13" aria-hidden="true"><rect width="8" height="5" fill="#fff"/><rect y="2.5" width="8" height="2.5" fill="#DC143C"/></svg>',
  CZ: '<svg class="loc-flag-svg" viewBox="0 0 6 4" width="20" height="13" aria-hidden="true"><rect width="6" height="4" fill="#11457E"/><polygon points="0,0 6,0 6,2 3,2" fill="#fff"/><polygon points="0,4 6,4 6,2 3,2" fill="#D7141A"/></svg>',
  LT: '<svg class="loc-flag-svg" viewBox="0 0 3 3" width="20" height="13" aria-hidden="true"><rect width="3" height="3" fill="#FDB913"/><rect y="1" width="3" height="1" fill="#006A44"/><rect y="2" width="3" height="1" fill="#C1272D"/></svg>',
  LV: '<svg class="loc-flag-svg" viewBox="0 0 3 2" width="20" height="13" aria-hidden="true"><rect width="3" height="2" fill="#9E3039"/><rect y="0.8" width="3" height="0.4" fill="#fff"/></svg>',
  BR: '<svg class="loc-flag-svg" viewBox="0 0 20 14" width="20" height="13" aria-hidden="true"><rect width="20" height="14" fill="#009C3B"/><polygon points="10,1.7 18.3,7 10,12.3 1.7,7" fill="#FFDF00"/><circle cx="10" cy="7" r="3.5" fill="#002776"/></svg>',
  SE: '<svg class="loc-flag-svg" viewBox="0 0 16 10" width="20" height="13" aria-hidden="true"><rect width="16" height="10" fill="#006AA7"/><rect x="5" width="2" height="10" fill="#FECC02"/><rect y="4" width="16" height="2" fill="#FECC02"/></svg>',
  DK: '<svg class="loc-flag-svg" viewBox="0 0 37 28" width="20" height="13" aria-hidden="true"><rect width="37" height="28" fill="#C8102E"/><rect x="12" width="4" height="28" fill="#fff"/><rect y="12" width="37" height="4" fill="#fff"/></svg>',
  NO: '<svg class="loc-flag-svg" viewBox="0 0 22 16" width="20" height="13" aria-hidden="true"><rect width="22" height="16" fill="#BA0C2F"/><rect x="6" width="4" height="16" fill="#fff"/><rect y="6" width="22" height="4" fill="#fff"/><rect x="7" width="2" height="16" fill="#00205B"/><rect y="7" width="22" height="2" fill="#00205B"/></svg>',
  FI: '<svg class="loc-flag-svg" viewBox="0 0 18 11" width="20" height="13" aria-hidden="true"><rect width="18" height="11" fill="#fff"/><rect x="5" width="3" height="11" fill="#002F6C"/><rect y="4" width="18" height="3" fill="#002F6C"/></svg>',
  TR: '<svg class="loc-flag-svg" viewBox="0 0 30 20" width="20" height="13" aria-hidden="true"><rect width="30" height="20" fill="#E30A17"/><circle cx="11" cy="10" r="5" fill="#fff"/><circle cx="12.5" cy="10" r="4" fill="#E30A17"/><polygon points="19.5,7.4 20.3,9.6 22.6,9.6 20.8,11.0 21.5,13.2 19.5,11.9 17.5,13.2 18.2,11.0 16.4,9.6 18.7,9.6" fill="#fff"/></svg>',
};

// LOCALE_MARK_SVG is for the locales that have no country. Arabic is spoken
// across two dozen states and Traditional Chinese is used in Taiwan, Hong Kong
// and Macau, so any single flag would be a claim rather than a label. They get
// a mark in their own script at the size and weight of the flags beside them.
//
// Without this both were blank in the picker on Windows: ar fell through to
// "AR" and drew Argentina (an emoji Segoe UI Emoji cannot render anyway), and
// zh-Hant is not two letters so flagFromCC returned nothing at all.
//
// Simplified Chinese gets the same treatment with its own script mark: it is
// written in mainland China, Singapore and Malaysia, so no flag either.
const LOCALE_MARK_SVG = {
  ar: '<svg class="loc-flag-svg loc-mark-svg" viewBox="0 0 20 13" width="20" height="13" aria-hidden="true"><rect width="20" height="13" rx="2" fill="currentColor" opacity=".12"/><text x="10" y="10" text-anchor="middle" font-size="10" font-weight="600" fill="currentColor">ع</text></svg>',
  'zh-Hant': '<svg class="loc-flag-svg loc-mark-svg" viewBox="0 0 20 13" width="20" height="13" aria-hidden="true"><rect width="20" height="13" rx="2" fill="currentColor" opacity=".12"/><text x="10" y="10" text-anchor="middle" font-size="9" font-weight="600" fill="currentColor">繁</text></svg>',
  'zh-Hans': '<svg class="loc-flag-svg loc-mark-svg" viewBox="0 0 20 13" width="20" height="13" aria-hidden="true"><rect width="20" height="13" rx="2" fill="currentColor" opacity=".12"/><text x="10" y="10" text-anchor="middle" font-size="9" font-weight="600" fill="currentColor">简</text></svg>',
};

export function flagSvg(cc) {
  if (!cc) return '';
  return LOCALE_FLAG_SVG[cc.toUpperCase()] || '';
}

// localeFlagSvg is what the language picker should ask: it answers for every
// locale the app ships, by country flag where there is one and by script mark
// where there is not. Returns '' for an unknown locale so the caller can still
// fall back to an emoji.
export function localeFlagSvg(locale, cc) {
  if (locale && LOCALE_MARK_SVG[locale]) return LOCALE_MARK_SVG[locale];
  return flagSvg(cc);
}

// Country dropdown source. Each entry has a stable English lookup key
// (used for tLookup) and the ISO code; the display name comes from
// the active locale at render time so a language switch reflects
// immediately.
const COUNTRIES_RAW = [
  { cc: 'DE', key: 'germany' },
  { cc: 'AT', key: 'austria' },
  { cc: 'CH', key: 'switzerland' },
  { cc: 'NL', key: 'netherlands' },
  { cc: 'BE', key: 'belgium' },
  { cc: 'LU', key: 'luxembourg' },
  { cc: 'FR', key: 'france' },
  { cc: 'IT', key: 'italy' },
  { cc: 'ES', key: 'spain' },
  { cc: 'PT', key: 'portugal' },
  { cc: 'GB', key: 'united kingdom' },
  { cc: 'IE', key: 'ireland' },
  { cc: 'DK', key: 'denmark' },
  { cc: 'SE', key: 'sweden' },
  { cc: 'NO', key: 'norway' },
  { cc: 'FI', key: 'finland' },
  { cc: 'IS', key: 'iceland' },
  { cc: 'LV', key: 'latvia' },
  { cc: 'LT', key: 'lithuania' },
  { cc: 'PL', key: 'poland' },
  { cc: 'CZ', key: 'czech republic' },
  { cc: 'SK', key: 'slovakia' },
  { cc: 'HU', key: 'hungary' },
  { cc: 'RO', key: 'romania' },
  { cc: 'BG', key: 'bulgaria' },
  { cc: 'GR', key: 'greece' },
  { cc: 'HR', key: 'croatia' },
  { cc: 'SI', key: 'slovenia' },
  // Western Balkans: reported missing by a Kosovar user (2026-08-23).
  // Kosovo was absent entirely although radio-browser carries 18
  // stations under XK, and the neighbours were missing with it.
  { cc: 'RS', key: 'serbia' },
  { cc: 'AL', key: 'albania' },
  { cc: 'BA', key: 'bosnia and herzegovina' },
  { cc: 'MK', key: 'north macedonia' },
  { cc: 'ME', key: 'montenegro' },
  { cc: 'XK', key: 'kosovo' },
  { cc: 'TR', key: 'turkey' },
  { cc: 'RU', key: 'russia' },
  { cc: 'UA', key: 'ukraine' },
  { cc: 'US', key: 'united states' },
  { cc: 'CA', key: 'canada' },
  { cc: 'MX', key: 'mexico' },
  { cc: 'BR', key: 'brazil' },
  { cc: 'AR', key: 'argentina' },
  { cc: 'CL', key: 'chile' },
  { cc: 'CO', key: 'colombia' },
  { cc: 'PE', key: 'peru' },
  { cc: 'JP', key: 'japan' },
  { cc: 'CN', key: 'china' },
  { cc: 'TW', key: 'taiwan' },
  { cc: 'HK', key: 'hong kong' },
  { cc: 'KR', key: 'south korea' },
  { cc: 'IN', key: 'india' },
  { cc: 'TH', key: 'thailand' },
  { cc: 'VN', key: 'vietnam' },
  { cc: 'ID', key: 'indonesia' },
  { cc: 'PH', key: 'philippines' },
  { cc: 'MY', key: 'malaysia' },
  { cc: 'SG', key: 'singapore' },
  { cc: 'IL', key: 'israel' },
  { cc: 'AE', key: 'united arab emirates' },
  { cc: 'SA', key: 'saudi arabia' },
  { cc: 'EG', key: 'egypt' },
  { cc: 'MA', key: 'morocco' },
  { cc: 'AU', key: 'australia' },
  { cc: 'NZ', key: 'new zealand' },
  { cc: 'ZA', key: 'south africa' },
];

// COUNTRIES_TOP pin to the head of the dropdown: the countries with the most
// STR users, in the order of the user map's country ranking on st-reborn.de
// (speakers pinned per country; snapshot 2026-12-12: DE 3744, NL 468, AT 387,
// BE 376, then CH 254 and FR 249). The old DE/AT/CH guess had Switzerland
// ahead of the Netherlands and Belgium (discussion #1587). Everything else is
// sorted alphabetically by display name in the active locale.
export const COUNTRIES_TOP = ['DE', 'NL', 'AT', 'BE'];

// ownCountry is the country of the system's language setting (the region of
// navigator.language, "nl-BE" -> "BE"), or '' when it names none ("de") or
// one the dropdown does not offer. A bare language is not stretched to a
// country: "en" would say US for everyone who reads English.
export function ownCountry(lang) {
  const tag = typeof lang === 'string' ? lang.trim() : '';
  if (!tag) return '';
  let region = '';
  try { region = new Intl.Locale(tag).region || ''; } catch {
    const m = tag.match(/[-_]([A-Za-z]{2})(?:[-_]|$)/);
    region = m ? m[1] : '';
  }
  region = region.toUpperCase();
  return COUNTRIES_RAW.some((c) => c.cc === region) ? region : '';
}

const systemLanguage = () => (typeof navigator !== 'undefined' && navigator.language) || '';

// getCountries returns the dropdown content for the active locale: "all
// countries", then the user's own country (ownCountry of lang, by default the
// system's language), then the top countries above, then the rest.
// Recomputed on every call so a locale switch reflects immediately.
export function getCountries(lang = systemLanguage()) {
  const enriched = COUNTRIES_RAW.map(c => ({ cc: c.cc, name: regionName(c.cc, c.key) }));
  const own = ownCountry(lang);
  const pinned = [...new Set([own, ...COUNTRIES_TOP].filter(Boolean))];
  const top = pinned
    .map(cc => enriched.find(c => c.cc === cc))
    .filter(Boolean);
  const rest = enriched
    .filter(c => !pinned.includes(c.cc))
    .sort((a, b) => a.name.localeCompare(b.name));
  return [{ cc: '', name: t('common.allCountries') }, ...top, ...rest];
}

// COUNTRIES is the canonical export consumed by main.js. Stays a
// getter-style array so call sites don't need to know it's recomputed.
// Snapshot once at module load: main.js currently reads it eagerly
// for dropdown render; locale switches trigger a full reload, so the
// stale snapshot is replaced on the next page lifecycle.
export const COUNTRIES = getCountries();

export const ORDERS = [
  { v: 'votes',      label: t('order.votes') },
  { v: 'clickcount', label: t('order.clickcount') },
  { v: 'clicktrend', label: t('order.clicktrend') },
  { v: 'name',       label: t('order.name') },
];
