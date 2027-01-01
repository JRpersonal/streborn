import { describe, it, expect } from 'vitest';
import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { boxLanguageVerdict, saveBoxLanguage, LANG_SETTLE_MS } from './boxlanguage.js';

// A speaker stand-in: `revertTo` makes it behave like the Wave SoundTouch,
// which takes the write and is back on English (3) before anyone looks.
function fakeSpeaker({ start = '3', revertTo = null, readFails = false, writeFails = false } = {}) {
  const calls = [];
  let lang = start;
  return {
    calls,
    set: async (host, value) => {
      calls.push(['set', host, value]);
      if (writeFails) throw new Error('speaker did not answer');
      lang = String(value);
      if (revertTo != null) lang = String(revertTo);
    },
    get: async (host) => {
      calls.push(['get', host]);
      if (readFails) throw new Error('timeout');
      return lang;
    },
    sleep: async (ms) => { calls.push(['sleep', ms]); },
  };
}

describe('boxLanguageVerdict', () => {
  it('reads a matching answer as kept, numbers and strings alike', () => {
    expect(boxLanguageVerdict(2, '2')).toBe('kept');
    expect(boxLanguageVerdict('19', 19)).toBe('kept');
  });
  it('reads a different language as reverted', () => {
    expect(boxLanguageVerdict(2, '3')).toBe('reverted');
  });
  it('says nothing for an empty, unset or unreadable answer', () => {
    expect(boxLanguageVerdict(2, '')).toBe('unknown');
    expect(boxLanguageVerdict(2, '0')).toBe('unknown');
    expect(boxLanguageVerdict(2, 'n/a')).toBe('unknown');
    expect(boxLanguageVerdict(2, undefined)).toBe('unknown');
  });
});

describe('saveBoxLanguage', () => {
  it('reports kept when the speaker holds the new language', async () => {
    const sp = fakeSpeaker();
    const res = await saveBoxLanguage({ host: 'h', value: 2, set: sp.set, get: sp.get, sleep: sp.sleep });
    expect(res).toEqual({ verdict: 'kept', reported: '2' });
  });

  it('catches the Wave setting itself back to English', async () => {
    const sp = fakeSpeaker({ revertTo: 3 });
    const res = await saveBoxLanguage({ host: 'h', value: 2, set: sp.set, get: sp.get, sleep: sp.sleep });
    expect(res).toEqual({ verdict: 'reverted', reported: '3' });
  });

  it('writes, waits, then reads back exactly once (no polling)', async () => {
    const sp = fakeSpeaker();
    await saveBoxLanguage({ host: 'h', value: 2, set: sp.set, get: sp.get, sleep: sp.sleep });
    expect(sp.calls).toEqual([['set', 'h', 2], ['sleep', LANG_SETTLE_MS], ['get', 'h']]);
  });

  it('waits longer than the Wave takes to revert', () => {
    // Field captures put the revert 26 to 183 ms after the write.
    expect(LANG_SETTLE_MS).toBeGreaterThanOrEqual(500);
    expect(LANG_SETTLE_MS).toBeLessThanOrEqual(3000);
  });

  it('lets a failed write throw, as the Save button always did', async () => {
    const sp = fakeSpeaker({ writeFails: true });
    await expect(saveBoxLanguage({ host: 'h', value: 2, set: sp.set, get: sp.get, sleep: sp.sleep }))
      .rejects.toThrow('speaker did not answer');
    expect(sp.calls.some((c) => c[0] === 'get')).toBe(false);
  });

  it('treats a read-back that fails as unknown, not as an error', async () => {
    const sp = fakeSpeaker({ readFails: true });
    const res = await saveBoxLanguage({ host: 'h', value: 2, set: sp.set, get: sp.get, sleep: sp.sleep });
    expect(res).toEqual({ verdict: 'unknown', reported: '' });
  });
});

// The settings view must use the checked save, and the warning it shows must
// exist in every bundle with both placeholders.
describe('Speaker settings language save', () => {
  const here = dirname(fileURLToPath(import.meta.url));
  const basics = readFileSync(join(here, 'views', 'settings', 'basics.js'), 'utf8');

  it('goes through saveBoxLanguage and warns on a revert', () => {
    expect(basics).toMatch(/saveBoxLanguage\(\{/);
    expect(basics).toMatch(/verdict === 'reverted'/);
    expect(basics).toMatch(/settingsView\.langNotKept/);
  });

  it('carries the warning in every bundle', () => {
    const dir = join(here, 'i18n', 'bundles');
    const locales = ['ar', 'de', 'en', 'es', 'fr', 'it', 'ja', 'lt', 'lv', 'nl', 'pl', 'cs', 'tr', 'uk', 'zh-Hant', 'zh-Hans', 'pt-BR', 'sv', 'da', 'nb', 'fi'];
    for (const loc of locales) {
      const b = JSON.parse(readFileSync(join(dir, `${loc}.json`), 'utf8'));
      const s = b['settingsView.langNotKept'];
      expect(s, loc).toBeTruthy();
      expect(s, loc).toContain('{{name}}');
      expect(s, loc).toContain('{{v}}');
    }
  });
});
