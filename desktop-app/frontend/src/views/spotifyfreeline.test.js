// The plan line of an account row on the Spotify screen describes the account
// logged in right now, not the speaker's keys: "Free account: keys need
// Premium" read as if every key of the speaker were affected (#2318, Q3).
//
// Discussion #2737 (ST10, v1.22.0): the logged-in account lapsed to Free, and
// the two other key accounts were not signed in on the speaker at all. The
// line said "Keys saved with a Premium account still play", which was false:
// such a key plays with the account signed in here, the free one, and stays
// silent. The line now says keys still play only when another account
// signed in on this speaker can play them, and the Music services tab says
// "Needs Premium" for a free account instead of "Account refused".
import { describe, it, expect, vi } from 'vitest';
import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { accountRow, freePlanKey } from './spotifyui2model.js';
import { spotifyOwnRefusal, spotifyTabStatus } from './musicservices.js';
import { srcOf } from '../test/source.js';

vi.mock('../api.js', () => ({ BrowserOpenURL: vi.fn(), ClipboardSetText: vi.fn() }));

const here = dirname(fileURLToPath(import.meta.url));
const LANGS = ['ar', 'de', 'en', 'es', 'fr', 'it', 'ja', 'lt', 'lv', 'nl', 'pl', 'tr', 'uk', 'zh-Hant', 'zh-Hans', 'pt-BR', 'sv', 'da', 'nb', 'fi'];
const bundle = (l) => JSON.parse(readFileSync(join(here, '..', 'i18n', 'bundles', `${l}.json`), 'utf8'));

const BOX = { host: '192.0.2.10', port: 8888, kind: 'STR', name: 'Kitchen' };
// Placeholder account ids: FREE is logged in and lapsed to Free, PREM and
// MORE saved keys and are Premium.
const FREE = 'free-account-id';
const PREM = 'premium-account-id';
const MORE = 'other-account-id';
const sp = (slot, account) => ({ slot, type: 'spotify', name: `Mix ${slot}`, uri: 'spotify:playlist:37i9dQZF1DXcBWIGoYBM5M', account });
const KEYS = [sp(2, FREE), sp(3, MORE), sp(4, PREM), sp(6, FREE)];
const reply = (blocked) => ({ account: FREE, canRecall: true, product: 'free', premiumRequired: true, blockedAccounts: blocked });
const freeBlocked = { account: FREE, kind: 'refused', free: true };
const noLogin = (account) => ({ account, kind: 'noLogin' });
const held = (...ids) => ids.map((account) => ({ account, active: account === FREE }));

describe('the Free line names the account logged in now', () => {
  it('free, no other key account signed in: Spotify keys stay silent', () => {
    // The #2737 speaker: the other key accounts have no login here.
    const r = accountRow(BOX, reply([noLogin(PREM), noLogin(MORE), freeBlocked]), {}, FREE, KEYS, held(FREE));
    expect(r.plan).toBe('free');
    expect(r.othersPlay).toBe(false);
    expect(freePlanKey(r)).toBe('ui2.spotify.acct.freeSilent');
  });

  it('free, another key account signed in and not blocked: its keys still play', () => {
    const r = accountRow(BOX, reply([noLogin(MORE), freeBlocked]), {}, FREE, KEYS, held(FREE, PREM));
    expect(r.othersPlay).toBe(true);
    expect(freePlanKey(r)).toBe('ui2.spotify.acct.freeOthersPlay');
  });

  it('another login that is itself refused, or holds no key here, does not count', () => {
    const refusedPrem = { account: PREM, kind: 'refused', premium: true };
    expect(freePlanKey(accountRow(BOX, reply([refusedPrem, freeBlocked]), {}, FREE, KEYS, held(FREE, PREM)))).toBe('ui2.spotify.acct.freeSilent');
    expect(freePlanKey(accountRow(BOX, reply([freeBlocked]), {}, FREE, KEYS, held(FREE, 'keyless-account-id')))).toBe('ui2.spotify.acct.freeSilent');
    // Without the speaker's keys or logins at hand nothing is claimed.
    expect(freePlanKey(accountRow(BOX, reply([freeBlocked]), {}, FREE, undefined, held(FREE, PREM)))).toBe('ui2.spotify.acct.freeSilent');
    expect(freePlanKey(accountRow(BOX, reply([freeBlocked]), {}, FREE, KEYS))).toBe('ui2.spotify.acct.freeSilent');
  });

  it('the speaker saying the free account\'s keys play with another account counts', () => {
    const r = accountRow(BOX, reply([{ ...freeBlocked, keysPlay: true }]), {}, FREE, KEYS, held(FREE));
    expect(freePlanKey(r)).toBe('ui2.spotify.acct.freeOthersPlay');
  });

  it('the accounts list asks freePlanKey, never the old fixed line', () => {
    const src = srcOf('paintAccounts');
    expect(src).toContain('t(freePlanKey(r))');
    expect(src).not.toContain("'ui2.spotify.acct.free'");
  });

  it('the words, in every language', () => {
    expect(bundle('en')['ui2.spotify.acct.freeSilent']).toBe('The account logged in right now is Free. Spotify keys stay silent until a Premium account is signed in on this speaker.');
    expect(bundle('en')['ui2.spotify.acct.freeOthersPlay']).toBe('The account logged in right now is Free. Keys saved with another account signed in on this speaker still play.');
    expect(bundle('de')['ui2.spotify.acct.freeSilent']).toBe('Das gerade angemeldete Konto ist kostenlos. Spotify-Tasten bleiben stumm, bis auf diesem Lautsprecher ein Premium-Konto angemeldet ist.');
    expect(bundle('de')['musicServices.tab.needsPremium']).toBe('Braucht Premium');
    for (const l of LANGS) {
      const b = bundle(l);
      expect(b['ui2.spotify.acct.free'], l).toBeUndefined();
      for (const k of ['ui2.spotify.acct.freeSilent', 'ui2.spotify.acct.freeOthersPlay', 'musicServices.tab.needsPremium']) {
        const v = b[k];
        expect(typeof v, `${l} ${k}`).toBe('string');
        expect(v, `${l} ${k}`).not.toMatch(/[–—!]| - /);
        if (l !== 'en') expect(v, `${l} ${k}`).not.toBe(bundle('en')[k]);
      }
      expect(b['ui2.spotify.acct.freeSilent'], l).toContain('Premium');
      expect(b['musicServices.tab.needsPremium'], l).toContain('Premium');
    }
  });
});

describe('the Music services tab: "Needs Premium" for a free account, "Account refused" for Spotify\'s refusal', () => {
  it('a free logged-in account the speaker lists as blocked', () => {
    const r = accountRow(BOX, reply([freeBlocked]), {}, FREE, KEYS, held(FREE));
    expect(spotifyOwnRefusal(r)).toBe('free');
    expect(spotifyTabStatus(r, BOX, spotifyOwnRefusal(r))).toEqual({ key: 'musicServices.tab.needsPremium', level: 'use', tone: 'warn' });
  });

  it('a free account refused by the speaker\'s record, too', () => {
    const r = accountRow(BOX, { account: FREE, canRecall: true, product: 'free', accountRefused: true }, {});
    expect(spotifyOwnRefusal(r)).toBe('free');
    expect(spotifyTabStatus(r, BOX, spotifyOwnRefusal(r)).key).toBe('musicServices.tab.needsPremium');
  });

  it('a Premium account Spotify refuses (PlayPlay) keeps "Account refused"', () => {
    const r = accountRow(BOX, { account: PREM, canRecall: true, product: 'premium', accountRefused: true }, {});
    expect(spotifyOwnRefusal(r)).toBe('refused');
    expect(spotifyTabStatus(r, BOX, spotifyOwnRefusal(r))).toEqual({ key: 'musicServices.tab.refused', level: 'use', tone: 'warn' });
    const listed = accountRow(BOX, { account: PREM, canRecall: true, product: 'premium', blockedAccounts: [{ account: PREM, kind: 'refused', premium: true }] }, {});
    expect(spotifyTabStatus(listed, BOX, spotifyOwnRefusal(listed)).key).toBe('musicServices.tab.refused');
    // A fresh refusal passed in goes first.
    expect(spotifyOwnRefusal(listed, { free: true })).toBe('free');
  });

  it('a playing account: no refusal, the login\'s own words', () => {
    const r = accountRow(BOX, { account: PREM, canRecall: true, product: 'premium' }, {});
    expect(spotifyOwnRefusal(r)).toBe('');
    expect(spotifyTabStatus(r, BOX, spotifyOwnRefusal(r)).key).toBe('ui2.spotify.acct.pillIn');
  });

  it('both places that set the tab\'s status pass the kind of refusal', () => {
    expect(srcOf('spotifyStateFromRows')).toContain('spotifyOwnRefusal(row)');
    expect(srcOf('refreshSpotifyState')).toContain('spotifyOwnRefusal(row, refusal)');
  });
});
