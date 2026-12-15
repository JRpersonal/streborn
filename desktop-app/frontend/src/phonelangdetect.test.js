import { describe, it, expect } from 'vitest';
import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { localeForTag } from './i18n/index.js';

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
    ['zh-TW', ''], ['zh-HK', ''], ['zh-MO', ''], ['zh-Hant', ''], ['zh-Hant-TW', ''], ['zh-hant', ''],
    ['pt-BR', 'pt'], ['pt', 'pt'], ['pt-PT', 'pt'],
    ['de-AT', 'de'], ['en-US', 'en'], ['', ''],
  ])('%s -> %s', (tag, want) => {
    expect(phoneDictCode(tag)).toBe(want);
  });

  it('agrees with the desktop app wherever the phone has the language', () => {
    for (const tag of ['zh-CN', 'zh', 'zh-Hans-CN', 'zh-SG', 'pt-BR', 'pt', 'pt-PT', 'de-CH', 'ja-JP']) {
      const code = phoneDictCode(tag);
      expect(APP_OF[code] || code, tag).toBe(localeForTag(tag));
    }
    // Traditional Chinese has an app bundle but no phone dictionary, so the
    // phone falls through to the next language instead of Simplified.
    for (const tag of ['zh-TW', 'zh-HK', 'zh-Hant']) {
      expect(localeForTag(tag)).toBe('zh-Hant');
      expect(phoneDictCode(tag)).toBe('');
    }
  });

  it('carries both new dictionaries and names them in the picker', () => {
    expect(page).toMatch(/^ {2}zh:\{langAuto:/m);
    expect(page).toMatch(/^ {2}pt:\{langAuto:/m);
    expect(page).toContain("pt:'Português (Brasil)'");
    expect(page).toContain("zh:'简体中文'");
  });

  it('keeps a speaker set to Traditional Chinese off the Simplified dictionary', () => {
    expect(page).toContain("if (n === 11) boxLang = 'zh-hant';");
  });
});
