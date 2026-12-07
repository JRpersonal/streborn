// Which of the speaker's Spotify accounts Spotify blocks, named on the Spotify
// page with a badge and the request to tell Spotify support (Jens,
// 2026-12-07). The agent lists them in /spotify/info blockedAccounts by id;
// the id never goes on screen (#2318).
import { describe, it, expect } from 'vitest';
import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import {
  blockedAccountIds, blockedAccountsFromReply, blockedHelpHTML, blockedListHTML, blockedOthers, blockedPanelHTML, refusalFromReply,
} from './spotifyrefused.js';
import { accountRow } from './views/spotifyui2model.js';
import { srcOf } from './test/source.js';

const here = dirname(fileURLToPath(import.meta.url));
const LANGS = ['ar', 'de', 'en', 'es', 'fr', 'it', 'ja', 'lt', 'lv', 'nl', 'pl', 'tr', 'uk', 'zh-Hant'];
const bundle = (l) => JSON.parse(readFileSync(join(here, 'i18n', 'bundles', `${l}.json`), 'utf8'));
const t = (key, p) => (p ? `${key}|${JSON.stringify(p)}` : key);

// Opaque ids, the kind a modern Spotify account has: never printed.
const ANNA = 'a1b2c3d4e5f6a7b8c9d0e1f2a3';
const BEN = 'b9c8d7e6f5a4b3c2d1e0f9a8b7';
const NONAME = 'c0ffee0c0ffee0c0ffee0c0ffe';

describe('blockedAccountsFromReply', () => {
  it('reads nothing from an older agent or an empty list', () => {
    expect(blockedAccountsFromReply(null)).toEqual([]);
    expect(blockedAccountsFromReply({ account: ANNA })).toEqual([]);
    expect(blockedAccountsFromReply({ blockedAccounts: [] })).toEqual([]);
  });

  it('names each account, marks the one logged in, and keeps the id out', () => {
    const np = {
      account: ANNA,
      accountNames: { [ANNA]: 'Anna' },
      blockedAccounts: [
        { account: BEN, kind: 'loginRejected' },
        { account: ANNA, kind: 'refused' },
        { account: NONAME, kind: 'refused', free: true },
      ],
    };
    const got = blockedAccountsFromReply(np, { [BEN]: 'Ben' });
    expect(got).toEqual([
      { name: 'Ben', kind: 'login', free: false, current: false },
      { name: 'Anna', kind: 'refused', free: false, current: true },
      { name: '', kind: 'refused', free: true, current: false },
    ]);
    const json = JSON.stringify(got);
    for (const id of [ANNA, BEN, NONAME]) expect(json).not.toContain(id);
    expect([...blockedAccountIds(np)]).toEqual([BEN, ANNA, NONAME]);
  });

  it('skips entries it cannot read and lists an account once', () => {
    const got = blockedAccountsFromReply({
      blockedAccounts: [{ account: '', kind: 'refused' }, { account: BEN, kind: 'something-new' }, { account: ANNA, kind: 'refused' }, { account: ANNA, kind: 'refused' }],
    }, { [ANNA]: 'Anna' });
    expect(got).toEqual([{ name: 'Anna', kind: 'refused', free: false, current: false }]);
  });
});

describe('the list and its help', () => {
  const list = [
    { name: 'Ben', kind: 'login', free: false, current: false },
    { name: '', kind: 'refused', free: false, current: false },
    { name: '<b>Eve</b>', kind: 'refused', free: true, current: false },
  ];

  it('draws a name and a badge per account, a nameless one in words, escaped', () => {
    const html = blockedListHTML(list, t);
    expect(html).toContain('Ben</span> <span class="spotify-blocked-badge">spotify.blocked.login<');
    expect(html).toContain('spotify.blocked.nameless</span> <span class="spotify-blocked-badge">spotify.blocked.refused<');
    expect(html).toContain('&lt;b&gt;Eve&lt;/b&gt;</span> <span class="spotify-blocked-badge">spotify.blocked.free<');
    expect(blockedListHTML([], t)).toBe('');
  });

  it('says the login step, Spotify\'s rule with the support step, and the Premium words once each', () => {
    const html = blockedHelpHTML(list, t);
    expect(html.split('spotify.blocked.loginStep').length).toBe(2);
    expect(html.split('spotify.refusedWhy').length).toBe(2);
    expect(html.split('spotify.refusedFreeWhy').length).toBe(2);
    expect(html).toContain('spotify.refusedSupport');
    expect(html).toContain('data-str-refusal="open"');
    expect(html).toContain('data-str-refusal="copy"');
  });

  it('asks nobody to write to Spotify about a login or a free account alone', () => {
    const html = blockedHelpHTML([list[0], list[2]], t);
    expect(html).not.toContain('data-str-refusal');
    expect(html).toContain('spotify.blocked.loginStep');
  });

  it('does not repeat what the notice about the logged-in account already says', () => {
    const covered = refusalFromReply({ accountRefused: true, product: 'premium' });
    const html = blockedHelpHTML([list[1]], t, covered);
    expect(html).toBe('');
  });
});

describe('the Spotify section panel', () => {
  it('names every blocked account of the selected speaker, with the support step', () => {
    const blocked = blockedAccountsFromReply({ account: ANNA, blockedAccounts: [{ account: BEN, kind: 'refused' }] }, { [BEN]: 'Ben' });
    const html = blockedPanelHTML(null, blocked, t);
    expect(html).toContain('spotify.blocked.title<');
    expect(html).toContain('Ben</span>');
    expect(html).toContain('spotify.refusedWhy');
    expect(html).toContain('data-str-refusal="copy"');
  });

  it('leaves the logged-in account to its own notice and lists the others under "also"', () => {
    const np = {
      account: ANNA, accountRefused: true, accountRefusedName: 'Anna', product: 'premium',
      blockedAccounts: [{ account: ANNA, kind: 'refused' }, { account: BEN, kind: 'refused' }],
      accountNames: { [ANNA]: 'Anna', [BEN]: 'Ben' },
    };
    const ref = refusalFromReply(np);
    const blocked = blockedAccountsFromReply(np);
    expect(blockedOthers(blocked, ref).map((b) => b.name)).toEqual(['Ben']);
    const html = blockedPanelHTML(ref, blocked, t);
    expect(html).toContain('spotify.accountRefusedNamed');
    expect(html).toContain('spotify.blocked.titleAlso');
    // One support step for the whole panel.
    expect(html.split('data-str-refusal="copy"').length).toBe(2);
    expect(html).not.toContain('Anna</span> <span class="spotify-blocked-badge">');
  });

  it('is empty when Spotify blocks nothing', () => {
    expect(blockedPanelHTML(null, [], t)).toBe('');
  });

  it('is what the Music services view draws', () => {
    expect(srcOf('showRefusal')).toContain('blockedPanelHTML(ref, blocked, t)');
  });
});

describe('UI 2.0 accounts row', () => {
  const box = { host: '192.0.2.50', port: 8888, name: 'Living Room' };

  it('carries the blocked accounts and leaves them out of "also saved here"', () => {
    const r = accountRow(box, {
      account: ANNA, canRecall: true, product: 'premium',
      accountNames: { [ANNA]: 'Anna', [BEN]: 'Ben', [NONAME]: 'Cleo' },
      blockedAccounts: [{ account: BEN, kind: 'refused' }],
    }, {});
    expect(r.blocked).toEqual([{ name: 'Ben', kind: 'refused', free: false, current: false }]);
    expect(r.others).toEqual(['Cleo']);
    expect(JSON.stringify(r)).not.toContain(BEN);
  });

  it('carries nothing from an older agent', () => {
    expect(accountRow(box, { account: ANNA, canRecall: true }, {}).blocked).toEqual([]);
    expect(accountRow({ ...box, offline: true }, null, {}).blocked).toEqual([]);
  });

  it('draws the list in the row and wires the support buttons', () => {
    const src = srcOf('paintAccounts');
    expect(src).toContain('blockedListHTML(blocked, t)');
    expect(src).toContain('r.blocked && r.blocked.length');
  });
});

describe('the words, in every language', () => {
  const keys = ['title', 'titleAlso', 'refused', 'free', 'login', 'loginStep', 'nameless'].map((k) => `spotify.blocked.${k}`);

  it('has every key in all 14 bundles, Spotify and (STR) kept, no dash', () => {
    for (const l of LANGS) {
      const b = bundle(l);
      for (const k of keys) {
        expect(typeof b[k], `${l} ${k}`).toBe('string');
        expect(b[k].trim(), `${l} ${k}`).not.toBe('');
        expect(b[k], `${l} ${k}`).not.toMatch(/[–—]| - /);
        if (k !== 'spotify.blocked.nameless') expect(b[k], `${l} ${k}`).toContain('Spotify');
      }
      for (const k of ['refused', 'free', 'loginStep']) expect(b[`spotify.blocked.${k}`], `${l} ${k}`).toContain('(STR)');
      expect(b['spotify.blocked.free'], l).toContain('Premium');
    }
  });

  it('says it in English and German as agreed', () => {
    const en = bundle('en');
    expect(en['spotify.blocked.refused']).toBe('Spotify blocks this account on (STR) speakers');
    expect(en['spotify.blocked.login']).toBe("Spotify rejected this account's login");
    expect(en['spotify.blocked.loginStep']).toContain('tap the speaker\'s entry ending in (STR) once');
    const de = bundle('de');
    expect(de['spotify.blocked.refused']).toBe('Spotify sperrt dieses Konto auf (STR)-Lautsprechern');
    // du, never Sie.
    expect(de['spotify.blocked.loginStep']).toMatch(/öffne .* tippe/);
    expect(de['spotify.blocked.loginStep']).not.toMatch(/\bSie\b|\bIhr/);
  });
});
