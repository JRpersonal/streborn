import { describe, it, expect } from 'vitest';
import { readFileSync, readdirSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { localeForTag } from './i18n/index.js';
import { remoteLocalesOf } from './shareRegistry.js';

// The phone remote (internal/webui/assets/index.html) picks its dictionary from
// the phone's languages, the speaker's language and its own picker. It files
// Simplified Chinese under "zh" and Brazilian Portuguese under "pt", so a plain
// "cut at the dash" would hand the Simplified dictionary to a Taiwanese phone.
// phoneDictCode is lifted off the page and held to the desktop app's rule.

const here = dirname(fileURLToPath(import.meta.url));
const page = readFileSync(join(here, '..', '..', '..', 'internal', 'webui', 'assets', 'index.html'), 'utf8');

function lift(name) {
  const start = page.indexOf(`function ${name}(`);
  expect(start, `${name} missing from the phone page`).toBeGreaterThan(-1);
  const end = page.indexOf('\n}\n', start);
  return new Function(`${page.slice(start, end + 2)}; return ${name};`)();
}

const phoneDictCode = lift('phoneDictCode');

// The app bundle each phone dictionary stands for.
const APP_OF = { zh: 'zh-Hans', pt: 'pt-BR' };

describe('phone remote language detection', () => {
  it.each([
    ['zh-CN', 'zh'], ['zh-SG', 'zh'], ['zh', 'zh'], ['zh-Hans', 'zh'], ['zh-Hans-HK', 'zh'], ['zh_CN', 'zh'],
    ['zh-TW', 'zh-Hant'], ['zh-HK', 'zh-Hant'], ['zh-MO', 'zh-Hant'], ['zh-Hant', 'zh-Hant'], ['zh-Hant-TW', 'zh-Hant'],
    ['zh-hant', 'zh-Hant'], ['it-IT', 'it'], ['it-CH', 'it'],
    ['pt-BR', 'pt'], ['pt', 'pt'], ['pt-PT', 'pt'],
    ['nb', 'nb'], ['nb-NO', 'nb'], ['no', 'nb'], ['no-NO', 'nb'], ['nn', 'nb'], ['nn-NO', 'nb'], ['NO', 'nb'],
    ['sv-SE', 'sv'], ['sv-FI', 'sv'], ['da-DK', 'da'], ['fi-FI', 'fi'],
    ['de-AT', 'de'], ['en-US', 'en'], ['', ''],
  ])('%s -> %s', (tag, want) => {
    expect(phoneDictCode(tag)).toBe(want);
  });

  it('agrees with the desktop app wherever the phone has the language', () => {
    for (const tag of ['zh-CN', 'zh', 'zh-Hans-CN', 'zh-SG', 'pt-BR', 'pt', 'pt-PT', 'de-CH', 'ja-JP',
      'sv-SE', 'da-DK', 'fi-FI', 'nb-NO', 'no', 'nn-NO', 'it-IT', 'zh-TW', 'zh-HK', 'zh-Hant']) {
      const code = phoneDictCode(tag);
      expect(APP_OF[code] || code, tag).toBe(localeForTag(tag));
    }
  });

  it('carries both new dictionaries and names them in the picker', () => {
    expect(page).toMatch(/^ {2}zh:\{langAuto:/m);
    expect(page).toMatch(/^ {2}pt:\{langAuto:/m);
    expect(page).toContain("pt:'Português (Brasil)'");
    expect(page).toContain("zh:'简体中文'");
  });

  it('carries Swedish, Danish, Norwegian and Finnish and names them in the picker', () => {
    for (const code of ['sv', 'da', 'nb', 'fi']) expect(page).toMatch(new RegExp(`^ {2}${code}:\\{langAuto:`, 'm'));
    expect(page).toContain("sv:'Svenska', da:'Dansk', nb:'Norsk bokmål', fi:'Suomi'");
  });

  it('carries every language of the desktop app', () => {
    const appLocales = readdirSync(join(here, 'i18n', 'bundles')).map((f) => f.replace('.json', ''));
    const phone = remoteLocalesOf(page).map((c) => APP_OF[c] || c);
    expect(phone.sort()).toEqual(appLocales.sort());
    expect(page).toContain("'zh-Hant':'繁體中文', it:'Italiano'");
  });

  // The speaker reports Norwegian as "no" (Bose id 18); the dictionary is nb.
  it('hands a speaker set to Norwegian the Bokmål dictionary', () => {
    expect(page).toContain("18: 'no'");
    expect(phoneDictCode('no')).toBe('nb');
  });

  // The site keeps Norwegian under /no/ and Brazilian Portuguese under /pt-br/.
  it('links the website in the Nordic languages', () => {
    expect(page).toContain("var SITE_PATH_OF = { 'zh-Hant': 'zh-tw', 'zh-Hans': 'zh-cn', 'pt-BR': 'pt-br', nb: 'no' };");
    expect(page).toMatch(/'sv','no','da','fi','it','pt-br'\]\.indexOf\(siteL\)/);
  });

  it('keeps a speaker set to Traditional Chinese off the Simplified dictionary', () => {
    expect(phoneDictCode('zh-hant')).toBe('zh-Hant');
    expect(page).toContain("if (n === 11) boxLang = 'zh-hant';");
  });
});
