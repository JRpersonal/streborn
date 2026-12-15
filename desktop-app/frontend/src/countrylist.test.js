// The search country dropdown is STR's own hardcoded list, not something
// radio-browser hands us. A Kosovar user reported (2026-08-23) that Kosovo
// could not be selected at all even though radio-browser carries 18 stations
// under XK; the whole Western Balkans neighbourhood was missing with it.
// These tests pin the six added entries and the translated bundle coverage
// behind them, so the gap cannot silently reopen.
import { describe, it, expect } from 'vitest';
import { COUNTRIES_TOP, getCountries, ownCountry } from './localization.js';
import { setLocale, getLocale } from './i18n/index.js';
import en from './i18n/bundles/en.json';
import de from './i18n/bundles/de.json';
import fr from './i18n/bundles/fr.json';
import es from './i18n/bundles/es.json';
import ja from './i18n/bundles/ja.json';
import uk from './i18n/bundles/uk.json';
import nl from './i18n/bundles/nl.json';
import pl from './i18n/bundles/pl.json';
import lt from './i18n/bundles/lt.json';
import lv from './i18n/bundles/lv.json';
import tr from './i18n/bundles/tr.json';
import ar from './i18n/bundles/ar.json';
import zhHant from './i18n/bundles/zh-Hant.json';
import zhHans from './i18n/bundles/zh-Hans.json';
import ptBR from './i18n/bundles/pt-BR.json';
import sv from './i18n/bundles/sv.json';
import da from './i18n/bundles/da.json';
import nb from './i18n/bundles/nb.json';
import fi from './i18n/bundles/fi.json';

const BUNDLES = { en, de, fr, es, ja, uk, nl, pl, lt, lv, tr, ar, 'zh-Hant': zhHant, 'zh-Hans': zhHans, 'pt-BR': ptBR, sv, da, nb, fi };

const BALKAN_KEYS = [
  'country.serbia',
  'country.albania',
  'country.bosnia and herzegovina',
  'country.north macedonia',
  'country.montenegro',
  'country.kosovo',
];

describe('Western Balkans in the country dropdown', () => {
  it('offers Kosovo and its neighbours', () => {
    const ccs = getCountries().map((c) => c.cc);
    for (const cc of ['XK', 'RS', 'AL', 'BA', 'MK', 'ME']) {
      expect(ccs).toContain(cc);
    }
  });

  it('labels Kosovo by name in English', () => {
    const before = getLocale();
    setLocale('en');
    const kosovo = getCountries().find((c) => c.cc === 'XK');
    setLocale(before);
    expect(kosovo).toBeTruthy();
    expect(kosovo.name).toBe('Kosovo');
  });

  it('carries the six country keys translated in every bundle', () => {
    for (const [loc, bundle] of Object.entries(BUNDLES)) {
      for (const key of BALKAN_KEYS) {
        expect(bundle[key], `${loc} ${key}`).toBeTruthy();
      }
    }
    // Spot checks that the entries are translations, not English copies.
    expect(de['country.serbia']).toBe('Serbien');
    expect(zhHant['country.kosovo']).toBe('科索沃');
  });
});

describe('language and region placeholder wording', () => {
  it('says the value was not reported yet, not that nothing answered', () => {
    // The old label said "no response" even when the speaker answered fine
    // and simply had no region saved yet, which read as a connection
    // failure (sweep 2026-08-24, fix 7).
    expect(en['settingsView.langUnreachable']).toBe('not reported yet');
    for (const [loc, bundle] of Object.entries(BUNDLES)) {
      expect(bundle['settingsView.langUnreachable'], loc).toBeTruthy();
    }
    expect(de['settingsView.langUnreachable']).toBe('noch nicht gemeldet');
  });
});

// The head of the dropdown (discussion #1587): the user's own country first,
// then the countries with the most STR users as the website's user map ranks
// them. The old hardcoded DE/AT/CH had Switzerland ahead of the Netherlands.
describe('the pinned countries at the top of the dropdown', () => {
  const head = (lang) => getCountries(lang).slice(0, 6).map((c) => c.cc);

  it('follows the user map ranking: Germany, the Netherlands, Austria, Belgium', () => {
    expect(COUNTRIES_TOP).toEqual(['DE', 'NL', 'AT', 'BE']);
    expect(head('')).toEqual(['', 'DE', 'NL', 'AT', 'BE', expect.any(String)]);
  });

  it('puts the country of the system language first, once', () => {
    expect(head('fr-CH').slice(0, 6)).toEqual(['', 'CH', 'DE', 'NL', 'AT', 'BE']);
    expect(head('nl-NL').slice(0, 5)).toEqual(['', 'NL', 'DE', 'AT', 'BE']);
    expect(head('de-DE').slice(0, 5)).toEqual(['', 'DE', 'NL', 'AT', 'BE']);
    expect(head('en-US').slice(0, 6)).toEqual(['', 'US', 'DE', 'NL', 'AT', 'BE']);
    for (const lang of ['fr-CH', 'nl-NL', 'en-US', '']) {
      const ccs = getCountries(lang).map((c) => c.cc);
      expect(new Set(ccs).size, lang).toBe(ccs.length);
    }
  });

  it('reads the region of a language tag, and only an offered one', () => {
    expect(ownCountry('nl-BE')).toBe('BE');
    expect(ownCountry('de_AT')).toBe('AT');
    expect(ownCountry('zh-Hant-TW')).toBe('TW');
    // A bare language names no country; "en" is not the United States.
    expect(ownCountry('de')).toBe('');
    expect(ownCountry('en')).toBe('');
    // A region the dropdown does not offer, or none at all.
    expect(ownCountry('es-419')).toBe('');
    expect(ownCountry('xx-ZZ')).toBe('');
    expect(ownCountry(undefined)).toBe('');
  });

  it('sorts everything after the pinned ones by name', () => {
    const before = getLocale();
    setLocale('en');
    const rest = getCountries('').slice(1 + COUNTRIES_TOP.length).map((c) => c.name);
    setLocale(before);
    expect(rest).toEqual([...rest].sort((a, b) => a.localeCompare(b)));
    expect(rest).not.toContain('Germany');
  });
});
