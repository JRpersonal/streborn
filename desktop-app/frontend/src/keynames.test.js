// The keys pressed twice are called 11, 22, 33, 44, 55 and 66 wherever a person
// reads them (discussion #3042). The app and the phone page have one helper
// each for the name; this holds the two together and keeps the old names
// ("Key 7", "1 ×2", "2×") out of the phone page. The app's bundles are checked
// in presetrows.test.js.
import { describe, it, expect } from 'vitest';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { keyNum } from './presetrows.js';

const page = readFileSync(fileURLToPath(new URL('../../../internal/webui/assets/index.html', import.meta.url)), 'utf8');
const phoneKeyName = new Function(`${/^function keyName\(n\).*$/m.exec(page)[0]} return keyName;`)();
// Strings of the page's language tables: key:"text".
const texts = [...page.matchAll(/\b(\w+):"((?:[^"\\]|\\.)*)"/g)];

describe('names of the keys pressed twice', () => {
  it('are the same on the phone page and in the app', () => {
    for (let slot = 1; slot <= 12; slot++) expect(phoneKeyName(slot)).toBe(String(keyNum(slot)));
    expect([7, 8, 9, 10, 11, 12].map(phoneKeyName)).toEqual(['11', '22', '33', '44', '55', '66']);
  });

  it('have no old form in any text of the phone page', () => {
    expect(texts.length).toBeGreaterThan(1000);
    // rowTwiceTab is the switch itself: it says how to press, and names no key.
    for (const [, key, text] of texts.filter((m) => m[1] !== 'rowTwiceTab')) expect(text, key).not.toMatch(/[12]\s?×|×\s?2/);
  });

  it('are explained on the row itself, in every language', () => {
    const hints = texts.filter(([, key]) => key === 'row2Empty').map((m) => m[2]);
    expect(hints).toHaveLength(21);
    for (const h of hints) expect(h).toMatch(/11 = .*1/);
  });
});
