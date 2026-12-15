// The plan line of an account row on the Spotify screen describes the account
// logged in right now, not the speaker's keys: "Free account: keys need
// Premium" read as if every key of the speaker were affected, while keys
// saved with a Premium account still play (#2318, Q3).
import { describe, it, expect } from 'vitest';
import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const here = dirname(fileURLToPath(import.meta.url));
const LANGS = ['ar', 'de', 'en', 'es', 'fr', 'it', 'ja', 'lt', 'lv', 'nl', 'pl', 'tr', 'uk', 'zh-Hant', 'zh-Hans', 'pt-BR', 'sv', 'da', 'nb', 'fi'];
const bundle = (l) => JSON.parse(readFileSync(join(here, '..', 'i18n', 'bundles', `${l}.json`), 'utf8'));

describe('the Free line names the account logged in now', () => {
  it('says the account logged in right now is Free and that Premium keys still play', () => {
    expect(bundle('en')['ui2.spotify.acct.free']).toBe('The account logged in right now is Free. Keys saved with a Premium account still play.');
    expect(bundle('de')['ui2.spotify.acct.free']).toBe('Das gerade angemeldete Konto ist kostenlos. Tasten, die mit einem Premium-Konto gespeichert wurden, spielen trotzdem.');
    for (const l of LANGS) {
      const v = bundle(l)['ui2.spotify.acct.free'];
      expect(typeof v, l).toBe('string');
      expect(v, l).toContain('Premium');
      expect(v, l).not.toMatch(/[–—!]| - /);
      if (l !== 'en') expect(v, l).not.toBe(bundle('en')['ui2.spotify.acct.free']);
    }
    expect(bundle('en')['ui2.spotify.acct.free']).not.toMatch(/keys need Premium/i);
  });
});
