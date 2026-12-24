// Every bundle has every key, so an English text copied into another language
// as a placeholder passes the coverage check and stays there. This one finds
// it: a text of three words or more that reads exactly like English.
import { describe, expect, it } from 'vitest';
import { readdirSync, readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

const dir = fileURLToPath(new URL('./bundles/', import.meta.url));
const load = (f) => JSON.parse(readFileSync(dir + f, 'utf8'));
const en = load('en.json');

// Same words in that language too.
const SAME = {
  'search.headingSub': true, // "via radio-browser.info"
  'ui2.player.levelsTitle': ['nl'], // "Volume per speaker"
};

const words = (s) => (s.replace(/\{\{?[^}]*\}\}?|<[^>]*>|https?:\S+/g, '').match(/[A-Za-z]{3,}/g) || []).length;

describe('no English text left in a translated bundle', () => {
  for (const file of readdirSync(dir).filter((f) => f.endsWith('.json') && f !== 'en.json')) {
    const code = file.replace('.json', '');
    it(code, () => {
      const bundle = load(file);
      const left = Object.keys(en).filter((k) =>
        bundle[k] === en[k] && words(en[k]) >= 3 && SAME[k] !== true && !SAME[k]?.includes(code));
      expect(left).toEqual([]);
    });
  }
});
