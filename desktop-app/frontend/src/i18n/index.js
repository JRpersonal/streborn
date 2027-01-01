// i18n: minimal vanilla translation layer. No external library.
//
// Bundles are plain JSON keyed by flat dotted paths (e.g.
// "settings.title"). Lookup falls back to English if the active
// locale lacks a key, and finally to the raw key so missing strings
// are visible during development.
//
// Active locale is persisted in localStorage under "locale". On first
// load it is derived from navigator.language with a hard fallback to
// English: the app ships worldwide, English is the safe default.
//
// Adding a new language: drop a bundle file under bundles/, register
// it in BUNDLES below. Bundles are statically imported so Vite ships
// them as part of the main chunk; for the 50 to 100 strings STR has,
// the size cost is negligible compared to lazy-loading complexity.

import en from './bundles/en.json';
import de from './bundles/de.json';
import fr from './bundles/fr.json';
import es from './bundles/es.json';
import it from './bundles/it.json';
import ja from './bundles/ja.json';
import uk from './bundles/uk.json';
import nl from './bundles/nl.json';
import pl from './bundles/pl.json';
import cs from './bundles/cs.json';
import lt from './bundles/lt.json';
import lv from './bundles/lv.json';
import tr from './bundles/tr.json';
import ar from './bundles/ar.json';
import zhHant from './bundles/zh-Hant.json';
import zhHans from './bundles/zh-Hans.json';
import ptBR from './bundles/pt-BR.json';
import sv from './bundles/sv.json';
import da from './bundles/da.json';
import nb from './bundles/nb.json';
import fi from './bundles/fi.json';
import { getUi2Preview } from '../uipreview.js';

// Each bundle covers the full UI chrome; missing keys fall back to
// English. The large country/genre/lang reference tables are not
// duplicated into fr/es/ja/uk, so those entries fall back to English
// via tLookup (radio metadata only). Note: Ukrainian is the app UI
// language; the Bose box sysLanguage enum has no Ukrainian, so a UA box
// display falls back to English (deliberately NOT Russian). See
// project_bose_language_enum.
const BUNDLES = {
  en, de, fr, es, it, ja, uk, nl, pl, cs, lt, lv, tr, ar,
  'zh-Hant': zhHant, 'zh-Hans': zhHans, 'pt-BR': ptBR,
  sv, da, nb, fi,
};

// RTL_LOCALES drive the document text direction. Arabic is right-to-left; every
// other shipped locale is left-to-right. applyDirection mirrors the whole UI by
// setting <html dir>, which flips flexbox rows, text alignment and logical
// margins for free, and sets <html lang> for correct shaping/hyphenation.
const RTL_LOCALES = new Set(['ar']);

function applyDirection(code) {
  try {
    const el = typeof document !== 'undefined' && document.documentElement;
    if (!el) return;
    el.dir = RTL_LOCALES.has(code) ? 'rtl' : 'ltr';
    el.lang = code;
  } catch (_) {
    // no document (SSR/test): nothing to mirror.
  }
}

// The language picker renders in this order: alphabetical by each
// language's own endonym (Čeština, Deutsch, English, ..., Latviešu, Lietuvių,
// ..., Türkçe, Українська, 日本語). localeCompare's default Unicode
// collation puts Latin first, then Cyrillic, then CJK, which matches.
export const AVAILABLE_LOCALES = Object.freeze(
  Object.keys(BUNDLES)
    .map((code) => ({ code, label: BUNDLES[code]['locale.label'] || code }))
    .sort((a, b) => a.label.localeCompare(b.label)),
);

// localeForTag maps a system or browser language tag (navigator.language) to a
// bundle code. The plain "cut at the dash" lookup is not enough for the bundles
// whose code is not a bare language:
//
//   Chinese comes in two scripts. zh-TW, zh-HK, zh-MO and any zh-Hant* tag are
//   Traditional (zh-Hant); zh-CN, zh-SG, zh-MY, any zh-Hans* tag and a bare
//   "zh" are Simplified (zh-Hans). An explicit script subtag wins over the
//   region, so zh-Hans-HK is Simplified and zh-Hant-CN is Traditional.
//   Portuguese has one bundle, Brazilian: pt-BR, a bare "pt" and every other
//   pt-* region land on it rather than on English (there is no pt-PT bundle).
//   Norwegian has one bundle, Bokmål (nb). A bare "no", Nynorsk (nn) and every
//   nb-*/no-*/nn-* region land on it: a Nynorsk reader reads Bokmål far more
//   easily than English.
//
// Anything else is cut at the dash ("de-AT" -> "de") and must name a bundle;
// an unknown tag returns '' so the caller can fall back.
const TRADITIONAL_REGIONS = new Set(['tw', 'hk', 'mo']);

export function localeForTag(tag) {
  const parts = String(tag || '').trim().toLowerCase().replace(/_/g, '-').split('-').filter(Boolean);
  if (parts.length === 0) return '';
  const lang = parts[0];
  if (lang === 'zh') {
    if (parts.includes('hant')) return 'zh-Hant';
    if (parts.includes('hans')) return 'zh-Hans';
    return parts.slice(1).some((p) => TRADITIONAL_REGIONS.has(p)) ? 'zh-Hant' : 'zh-Hans';
  }
  if (lang === 'pt') return 'pt-BR';
  if (lang === 'no' || lang === 'nn' || lang === 'nb') return 'nb';
  return Object.prototype.hasOwnProperty.call(BUNDLES, lang) ? lang : '';
}

const LS_KEY = 'locale';
const FALLBACK = 'en';

function detectInitialLocale() {
  try {
    const stored = localStorage.getItem(LS_KEY);
    if (stored && BUNDLES[stored]) return stored;
  } catch (_) {
    // localStorage may be unavailable (private mode, sandbox); fall
    // through to navigator detection.
  }
  const nav = (typeof navigator !== 'undefined' && navigator.language) || '';
  const code = localeForTag(nav);
  if (code && BUNDLES[code]) return code;
  return FALLBACK;
}

let currentLocale = detectInitialLocale();
applyDirection(currentLocale); // mirror the UI on first paint when the stored/detected locale is RTL
const listeners = new Set();

export function getLocale() {
  return currentLocale;
}

export function setLocale(code) {
  if (!BUNDLES[code]) return false;
  if (code === currentLocale) return true;
  currentLocale = code;
  applyDirection(code); // flip <html dir>/lang so switching to/from Arabic mirrors the UI
  try {
    localStorage.setItem(LS_KEY, code);
  } catch (_) {
    // ignore
  }
  for (const fn of listeners) {
    try {
      fn(code);
    } catch (_) {
      // listener errors must not break locale switching
    }
  }
  return true;
}

// onLocaleChange registers a callback fired after setLocale succeeds.
// Returns an unsubscribe function. View modules use it to rerender
// when the user picks a different language.
export function onLocaleChange(fn) {
  listeners.add(fn);
  return () => listeners.delete(fn);
}

// t(key, params) returns the translated string. params are interpolated
// as {{name}} placeholders. Missing keys fall back through English to
// the raw key so they show up obviously in the UI.
export function t(key, params) {
  return tIn(currentLocale, key, params);
}

// placeName fills {{musicTab}} and {{groupsTab}}, the two places a text sends
// people to that are named differently in the two layouts.
function placeName(locale, name) {
  const ui2 = getUi2Preview();
  if (name === 'musicTab') return tIn(locale, ui2 ? 'ui2.nav.radio' : 'nav.music');
  return ui2 ? `${tIn(locale, 'ui2.nav.speakers')} > ${tIn(locale, 'ui2.speakers.groups')}` : tIn(locale, 'nav.multiroom');
}

// tIn is t() for an explicit locale instead of the active one. The share
// targets need it: a registry entry can pin the language of its post title
// (Reddit is always English), whatever the UI language is.
export function tIn(locale, key, params) {
  let v = BUNDLES[locale] && BUNDLES[locale][key];
  if (v == null) v = BUNDLES[FALLBACK] && BUNDLES[FALLBACK][key];
  if (v == null) return key;
  if (typeof v === 'string' && v.includes('Tab}}')) {
    v = v.replace(/\{\{(musicTab|groupsTab)\}\}/g, (_, name) => placeName(locale, name));
  }
  if (params && typeof v === 'string') {
    return v.replace(/\{\{(\w+)\}\}/g, (_, name) =>
      params[name] != null ? String(params[name]) : '',
    );
  }
  return v;
}

// tLookup returns a nested table from the active bundle, e.g.
// tLookup('country', 'germany') -> "Deutschland" or "Germany".
// Tables live under prefixed keys (country.germany, genre.rock, ...).
// Missing entries fall back to English then return undefined so callers
// can decide on their own fallback (e.g. the raw radio-browser tag).
export function tLookup(prefix, key) {
  if (!key) return undefined;
  const k = `${prefix}.${String(key).toLowerCase()}`;
  let v = BUNDLES[currentLocale] && BUNDLES[currentLocale][k];
  if (v == null) v = BUNDLES[FALLBACK] && BUNDLES[FALLBACK][k];
  return v;
}
