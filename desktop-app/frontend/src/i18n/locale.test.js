// The bundle registry and the locale picker, checked without a DOM.
//
// zh-Hant is the first bundle whose code is not a bare language tag, and the
// detection path cut navigator.language at the dash, so zh-TW resolved to "zh",
// matched no bundle, and a Taiwanese user silently got English.
import { describe, it, expect } from 'vitest';
import { AVAILABLE_LOCALES, t, setLocale, getLocale, localeForTag } from './index.js';
import en from './bundles/en.json';
import zhHant from './bundles/zh-Hant.json';
import zhHans from './bundles/zh-Hans.json';
import ptBR from './bundles/pt-BR.json';
import sv from './bundles/sv.json';
import da from './bundles/da.json';
import nb from './bundles/nb.json';
import fi from './bundles/fi.json';

describe('bundle registry', () => {
  it('offers Traditional Chinese under its own endonym', () => {
    const codes = AVAILABLE_LOCALES.map((l) => l.code);
    expect(codes).toContain('zh-Hant');
    const zh = AVAILABLE_LOCALES.find((l) => l.code === 'zh-Hant');
    expect(zh.label).toBe('繁體中文');
  });

  it('carries every English key, so nothing falls back silently', () => {
    const missing = Object.keys(en).filter((k) => !(k in zhHant));
    expect(missing).toEqual([]);
  });

  it('keeps every placeholder the English string declares', () => {
    const ph = (s) => (String(s).match(/\{\{\s*\w+\s*\}\}/g) || []).sort();
    const broken = Object.keys(en).filter(
      (k) => ph(en[k]).join('|') !== ph(zhHant[k]).join('|'),
    );
    expect(broken).toEqual([]);
  });

  it('leaves the product names alone', () => {
    expect(zhHant['locale.label']).toBe('繁體中文');
    for (const k of Object.keys(en)) {
      // Anywhere English says Bose or Spotify, so must the translation.
      for (const name of ['Bose', 'Spotify', 'SoundTouch', 'Wi-Fi']) {
        if (String(en[k]).includes(name)) {
          expect(String(zhHant[k])).toContain(name);
        }
      }
    }
  });
});

describe('setLocale', () => {
  it('switches to Traditional Chinese and translates', () => {
    const before = getLocale();
    expect(setLocale('zh-Hant')).toBe(true);
    expect(getLocale()).toBe('zh-Hant');
    expect(t('common.save')).toBe(zhHant['common.save']);
    expect(t('common.save')).not.toBe(en['common.save']);
    setLocale(before);
  });

  it('interpolates placeholders in the translated string', () => {
    setLocale('zh-Hant');
    const out = t('update.speakerUpdateAvailFor', { name: 'Küche' });
    expect(out).toContain('Küche');
    expect(out).not.toContain('{{name}}');
    setLocale('en');
  });

  it('refuses a code with no bundle', () => {
    expect(setLocale('zh')).toBe(false);
    expect(setLocale('pt-PT')).toBe(false);
    expect(setLocale('kl')).toBe(false);
  });

  it('switches to Simplified Chinese and Brazilian Portuguese', () => {
    const before = getLocale();
    expect(setLocale('zh-Hans')).toBe(true);
    expect(t('common.save')).toBe(zhHans['common.save']);
    expect(t('common.save')).not.toBe(zhHant['common.save']);
    expect(setLocale('pt-BR')).toBe(true);
    expect(t('common.save')).toBe(ptBR['common.save']);
    expect(t('common.save')).not.toBe(en['common.save']);
    setLocale(before);
  });

  it('switches to Swedish, Danish, Norwegian and Finnish', () => {
    const before = getLocale();
    for (const [code, b] of [['sv', sv], ['da', da], ['nb', nb], ['fi', fi]]) {
      expect(setLocale(code), code).toBe(true);
      expect(t('common.save'), code).toBe(b['common.save']);
      expect(t('common.save'), code).not.toBe(en['common.save']);
    }
    // The site's code for Norwegian is not a bundle.
    expect(setLocale('no')).toBe(false);
    setLocale(before);
  });
});

// "We" in each language, as a whole word. The app speaks as its one
// maintainer, in the first person singular.
const WE = {
  'zh-Hans': /我们|咱们/,
  'pt-BR': /(^|[^\p{L}])(nós|nosso|nossa|nossos|nossas|vamos|a gente)(?=[^\p{L}]|$)/iu,
  sv: /(^|[^\p{L}])(vi|vår|vårt|våra|oss)(?=[^\p{L}]|$)/iu,
  da: /(^|[^\p{L}])(vi|vores)(?=[^\p{L}]|$)/iu,
  nb: /(^|[^\p{L}])(vi|vår|vårt|våre|oss)(?=[^\p{L}]|$)/iu,
  fi: /(^|[^\p{L}])(me|meidän|meille|meitä|meillä|meiltä|meistä)(?=[^\p{L}]|$)/iu,
};

// Simplified Chinese (mainland China) and Brazilian Portuguese joined on
// 2026-12-15, Swedish, Danish, Norwegian (Bokmål) and Finnish right after.
// Every check the Traditional bundle passes holds for them too.
describe.each([
  ['zh-Hans', zhHans, '简体中文'],
  ['pt-BR', ptBR, 'Português (Brasil)'],
  ['sv', sv, 'Svenska'],
  ['da', da, 'Dansk'],
  ['nb', nb, 'Norsk bokmål'],
  ['fi', fi, 'Suomi'],
])('the %s bundle', (code, bundle, label) => {
  it('is offered in the picker under its own endonym', () => {
    const entry = AVAILABLE_LOCALES.find((l) => l.code === code);
    expect(entry && entry.label).toBe(label);
  });

  it('carries exactly the English keys, every one a non-empty string', () => {
    expect(Object.keys(bundle).filter((k) => !(k in en))).toEqual([]);
    expect(Object.keys(en).filter((k) => !(k in bundle))).toEqual([]);
    const empty = Object.keys(bundle).filter((k) => typeof bundle[k] !== 'string' || !bundle[k].trim());
    expect(empty).toEqual([]);
  });

  it('keeps every placeholder and HTML tag the English string declares', () => {
    const ph = (s) => (String(s).match(/\{\{\s*\w+\s*\}\}/g) || []).sort().join('|');
    const tags = (s) => (String(s).match(/<\/?[a-zA-Z][^>]*>/g) || []).sort().join('|');
    expect(Object.keys(en).filter((k) => ph(en[k]) !== ph(bundle[k]))).toEqual([]);
    expect(Object.keys(en).filter((k) => tags(en[k]) !== tags(bundle[k]))).toEqual([]);
  });

  it('leaves the product names alone', () => {
    const broken = [];
    for (const k of Object.keys(en)) {
      for (const name of ['Bose', 'Spotify', 'SoundTouch', 'ST Reborn', 'Wi-Fi']) {
        if (String(en[k]).includes(name) && !String(bundle[k]).includes(name)) broken.push(`${k}: ${name}`);
      }
    }
    expect(broken).toEqual([]);
  });

  it('uses no em or en dash as punctuation (house rule)', () => {
    const dashed = Object.keys(bundle).filter((k) => /[\u2013\u2014]/.test(bundle[k]) && !/[\u2013\u2014]/.test(en[k]));
    expect(dashed).toEqual([]);
  });

  it('speaks in the first person singular, never "we"', () => {
    const re = WE[code];
    expect(Object.keys(bundle).filter((k) => re.test(bundle[k]))).toEqual([]);
  });
});

describe('the Simplified bundle is not Traditional', () => {
  it('carries no Traditional-only characters', () => {
    // Characters that exist only in the Traditional script; a mechanical
    // conversion left over from zh-Hant would show here first.
    const trad = /[們這個說對會為與從還過裡點開關機電視時間網絡設資體軟喇]/;
    expect(Object.keys(zhHans).filter((k) => trad.test(zhHans[k]))).toEqual([]);
  });

  it('calls the speaker 音箱 and the Brazilian one caixa de som', () => {
    expect(zhHans['locale.label']).toBe('简体中文');
    expect(Object.keys(zhHans).filter((k) => /喇叭/.test(zhHans[k]))).toEqual([]);
    expect(Object.keys(ptBR).filter((k) => /alto-falante|altifalante|telemóvel|ecrã/i.test(ptBR[k]))).toEqual([]);
  });
});

// localeForTag is how a system or browser language becomes a bundle on first
// start. Chinese splits by script (explicit subtag first, region second) and
// every Portuguese lands on the Brazilian bundle.
// One word for the speaker per language, and none of the near misses a
// translation drifts into: the English word left behind, Nynorsk's spelling in
// the Bokmål bundle, or the misspelt Danish one.
describe('the Nordic bundles name the speaker one way', () => {
  it.each([
    ['sv', sv, /högtalar/i, /(^|[^\p{L}])speakers?(?=[^\p{L}]|$)/iu],
    ['da', da, /højttaler/i, /(^|[^\p{L}])speakers?(?=[^\p{L}]|$)|højtaler/iu],
    ['nb', nb, /høyttaler/i, /(^|[^\p{L}])speakers?(?=[^\p{L}]|$)|høgtalar|høytaler/iu],
    ['fi', fi, /kaiutin|kaiuttim/i, /(^|[^\p{L}])speakers?(?=[^\p{L}]|$)/iu],
  ])('%s', (code, bundle, word, wrong) => {
    expect(bundle['locale.label']).toBeTruthy();
    expect(word.test(bundle['ui2.nav.speakers'])).toBe(true);
    // Placeholders and the Bose app's own English button ("Add speaker"),
    // quoted next to the translation, are not prose.
    const text = (k) => bundle[k].replace(/\{\{\w+\}\}/g, '').replace(/Add speaker/g, '');
    expect(Object.keys(bundle).filter((k) => wrong.test(text(k)))).toEqual([]);
  });
});

describe('localeForTag', () => {
  it.each([
    ['zh-CN', 'zh-Hans'], ['zh-SG', 'zh-Hans'], ['zh-MY', 'zh-Hans'], ['zh', 'zh-Hans'],
    ['zh-Hans', 'zh-Hans'], ['zh-Hans-CN', 'zh-Hans'], ['zh-Hans-HK', 'zh-Hans'], ['zh_CN', 'zh-Hans'],
    ['zh-TW', 'zh-Hant'], ['zh-HK', 'zh-Hant'], ['zh-MO', 'zh-Hant'], ['zh-Hant', 'zh-Hant'],
    ['zh-Hant-TW', 'zh-Hant'], ['zh-Hant-CN', 'zh-Hant'], ['ZH-tw', 'zh-Hant'],
    ['pt-BR', 'pt-BR'], ['pt', 'pt-BR'], ['pt-PT', 'pt-BR'], ['pt_BR', 'pt-BR'],
    ['sv', 'sv'], ['sv-SE', 'sv'], ['sv-FI', 'sv'], ['da', 'da'], ['da-DK', 'da'],
    ['fi', 'fi'], ['fi-FI', 'fi'],
    ['nb', 'nb'], ['nb-NO', 'nb'], ['no', 'nb'], ['no-NO', 'nb'], ['nn', 'nb'], ['nn-NO', 'nb'], ['NB_no', 'nb'],
    ['de-AT', 'de'], ['en-US', 'en'], ['ar-EG', 'ar'], ['it', 'it'],
    ['kl', ''], ['', ''], [undefined, ''],
  ])('%s -> %s', (tag, want) => {
    expect(localeForTag(tag)).toBe(want);
  });
});
