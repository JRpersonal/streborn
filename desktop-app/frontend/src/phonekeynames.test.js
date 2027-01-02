// The phone page draws a key as a small key cap, and as two of them for a key
// pressed twice (discussion #3042). In a sentence it says so in words, with the
// grammar of each language around the number; no text calls a key 11 to 66.
import { describe, it, expect } from 'vitest';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

const page = readFileSync(fileURLToPath(new URL('../../../internal/webui/assets/index.html', import.meta.url)), 'utf8');
// Strings of the page's language tables: key:"text".
const texts = [...page.matchAll(/\b(\w+):"((?:[^"\\]|\\.)*)"/g)];
const all = (key) => texts.filter((m) => m[1] === key).map((m) => m[2]);
const LANGS = ['en', 'de', 'nl', 'fr', 'es', 'cs', 'pl', 'tr', 'ar', 'ja', 'lt', 'lv', 'uk', 'zh', 'pt', 'sv', 'da', 'nb', 'fi', 'it', 'zh-Hant'];

const src = (name) => {
  const at = page.indexOf(`function ${name}(`);
  const line = page.slice(at, page.indexOf('\n', at));
  return line.endsWith('}') ? line : page.slice(at, page.indexOf('\n}', at) + 2);
};
const say = new Function('T', 'escapeHtml', `${['fmt', 'keyOf', 'keyCapsHTML', 'keySR', 'keyNumHTML', 'fmtKey', 'keyHintHTML', 'presetName'].map(src).join('\n')}
  return { fmtKey, keySR, keyNumHTML, keyHintHTML, presetName };`);
const page_ = (i) => {
  const T = {};
  for (const k of ['keyTwEnd', 'keyTwIn', 'knKey', 'row2Empty', 'presetWord']) T[k] = all(k)[i];
  return say(T, (s) => s);
};

describe('the keys on the phone page', () => {
  it('have every text in every language', () => {
    for (const k of ['keyTwEnd', 'keyTwIn', 'knKey', 'row2Empty', 'saved', 'mvSwapped', 'alarmKeyEmpty', 'alarmKeyEmptyFail', 'staleKeyTitle', 'xfConflict']) {
      expect(all(k), k).toHaveLength(LANGS.length);
    }
  });

  it('are one cap, and two for a key pressed twice', () => {
    const en = page_(0);
    expect(en.keyNumHTML(3)).toBe('<span class="kcaps" dir="ltr" role="img" aria-label="Key 3"><i>3</i></span>');
    expect(en.keyNumHTML(9)).toBe('<span class="kcaps" dir="ltr" role="img" aria-label="Key 3, twice"><i>3</i><i>3</i></span>');
    expect(page_(1).keySR(7)).toBe('Taste 1, zweimal');
  });

  it('name a preset without a name by its own key', () => {
    expect(page_(0).presetName(1)).toBe('Preset 1');
    expect(page_(0).presetName(7)).toBe('Preset 1, twice');
    expect(page_(1).presetName(12)).toBe('Voreinstellung 6, zweimal');
    LANGS.forEach((lang, i) => expect(page_(i).presetName(7), lang).not.toBe(page_(i).presetName(1)));
    // Both places that show a preset use it, no other one is left.
    expect(page.match(/T\.presetWord/g)).toHaveLength(1);
  });

  it('read well at the end and inside a sentence', () => {
    const at = (lang, key, slots) => page_(LANGS.indexOf(lang)).fmtKey(all(key)[LANGS.indexOf(lang)], slots);
    expect(at('en', 'saved', { n: 3 })).toBe('Saved to key 3');
    expect(at('en', 'saved', { n: 9 })).toBe('Saved to key 3, twice');
    expect(at('en', 'alarmKeyEmptyFail', { n: 7 })).toMatch(/^Key 1 \(twice\) is empty, /);
    expect(at('en', 'alarmKeyEmpty', { n: 7 })).toBe('Key 1, twice (empty)');
    expect(at('en', 'mvDone', { n: 2, from: 8 })).toBe('Moved to key 2. Key 2 (twice) is free again.');
    expect(at('de', 'saved', { n: 7 })).toBe('Auf Taste 1 (zweimal) gelegt');
    expect(at('de', 'mvSwapped', { a: 7, b: 2 })).toBe('Taste 1 (zweimal) und Taste 2 haben die Plätze getauscht.');
    expect(at('tr', 'saved', { n: 7 })).toBe('İki kez basılan 1 numaralı tuşa kaydedildi');
    expect(at('tr', 'mvDone', { n: 7, from: 8 })).toBe('İki kez basılan 1 numaralı tuşa taşındı. İki kez basılan 2 numaralı tuş yeniden boş.');
    expect(at('ja', 'saved', { n: 7 })).toBe('キー 1 の2回押しに登録しました');
    expect(at('zh', 'alarmKeyEmpty', { n: 7 })).toBe('预设键 1（按两次）：空');
    expect(at('ar', 'mvKeep', { from: 7 })).toBe('اتركها على الزر 1، مرتين');
  });

  it('are never called 11 to 66, 2x or 7 to 12', () => {
    expect(texts.length).toBeGreaterThan(1000);
    const keyTexts = ['saved', 'mvSwapped', 'mvNote', 'mvBtn', 'mvKeep', 'mvDone', 'alarmKeyEmpty', 'alarmKeyEmptyFail', 'staleKeyTitle', 'xfConflict', 'knKey', 'row2Empty', 'row2Save'];
    for (const [, key, text] of texts) {
      // rowTwiceTab is the switch itself: it says how to press, and names no key.
      if (key !== 'rowTwiceTab') expect(text, key).not.toMatch(/[12]\s?×|×\s?2/);
      if (keyTexts.includes(key)) expect(text, key).not.toMatch(/\d\d/);
    }
    LANGS.forEach((lang, i) => {
      const p = page_(i);
      for (const key of keyTexts.slice(0, 11)) {
        const text = all(key)[i];
        const slots = Object.fromEntries([...text.matchAll(/\{(n|from|key|a|b)\}/g)].map((m) => [m[1], 12]));
        const out = p.fmtKey(text, slots);
        expect(out, `${lang}.${key}`).not.toMatch(/\{(n|from|key|a|b)\}|1\d|66|undefined/);
        expect(out, `${lang}.${key}`).toContain('6');
      }
    });
  });

  it('are explained on the row itself by the two caps, in every language', () => {
    all('row2Empty').forEach((h, i) => {
      expect(h, LANGS[i]).toMatch(/\{keys\} = .*1/);
      expect(page_(i).keyHintHTML(), LANGS[i]).toMatch(/<i>1<\/i><i>1<\/i><\/span> =<\/span> /);
    });
  });
});
