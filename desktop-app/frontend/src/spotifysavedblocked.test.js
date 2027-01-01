// Discussion #2737 (ST10, v1.26.4): the one account that played was removed
// from the speaker. What stayed was the login of an account on Spotify Free,
// so nobody was signed in. The removed account's keys had no badge and the
// Music services tab read "Has an account".
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { blockInfoFromReply, keyBlock, keyBlockBadgeHTML, keyBlockTip, keyBlockWord, keySaveNotice } from './spotifykeyblock.js';
import { KEY_BLOCK_MAX_AGE_MS, KEY_LOGIN_WAIT_MS, askKeyBlocks, keyBlockOn, noteSpotifyInfo, onKeyBlocksChange, resetKeyBlocks, speakerHasLogin } from './views/music/keyblocks.js';
import { accountRow } from './views/spotifyui2model.js';
import { spotifyOwnRefusal, spotifyStateLine, spotifyTabStatus } from './views/musicservices.js';
import { setLocale, t } from './i18n/index.js';

vi.mock('./api.js', () => ({ BrowserOpenURL: vi.fn(), ClipboardSetText: vi.fn(), SpotifyNowPlaying: vi.fn() }));

const here = dirname(fileURLToPath(import.meta.url));
const LANGS = { ar: 'ar', de: 'de', en: 'en', es: 'es', fr: 'fr', it: 'it', ja: 'ja', lt: 'lt', lv: 'lv', nl: 'nl', pl: 'pl', cs: 'cs', tr: 'tr', uk: 'uk', 'zh-Hant': 'zh-Hant', 'zh-Hans': 'zh', 'pt-BR': 'pt', sv: 'sv', da: 'da', nb: 'nb', fi: 'fi' };
const BOX = { host: '192.0.2.10', port: 8888, kind: 'STR', name: 'Kitchen' };
// Placeholder ids: FREE kept its login, GONE was removed, PREM is refused.
const FREE = 'free-account-id';
const GONE = 'removed-account-id';
const PREM = 'premium-account-id';
const LIST = 'spotify:playlist:37i9dQZF1DXcBWIGoYBM5M';
const LIKED = 'spotify:playlist:37i9dQZF1F5p3rmiWPIYgZ';
const key = (slot, account, uri = LIST) => ({ slot, type: 'spotify', name: `Key ${slot}`, uri, account });
const REPLY = {
  account: '', canRecall: true, product: '', savedLoginBlocked: 'free',
  blockedAccounts: [
    { account: GONE, kind: 'noLogin' },
    { account: FREE, kind: 'refused', free: true },
    { account: PREM, kind: 'refused', premium: true },
  ],
};
const KEYS = [key(2, FREE), key(3, PREM), key(4, GONE), key(6, GONE), key(8, FREE, LIKED), key(9, GONE, LIKED)];

beforeEach(() => { setLocale('en'); resetKeyBlocks(); });

describe('the keys of a speaker whose kept logins cannot play', () => {
  it('every Spotify key has a badge, the removed account\'s own "Not logged in"', () => {
    const info = blockInfoFromReply(REPLY);
    expect(KEYS.map((k) => keyBlock(k, info).kind)).toEqual(['free', 'refused', 'noLogin', 'noLogin', 'free', 'noLogin']);
    expect(keyBlockWord({ kind: 'noLogin' }, t)).toBe('Not logged in');
    expect(keyBlockTip({ kind: 'noLogin' }, t)).toBe(
      'Its Spotify account is not on this speaker\nTo sign it in here, open the Spotify app with this account and tap this speaker\'s entry ending in (STR) once.',
    );
    expect(keyBlockBadgeHTML({ kind: 'noLogin' }, t, { slot: 4 })).toContain('data-kind="noLogin"');
  });

  it('no badge where a start could still play the key', () => {
    // A login nothing is known against is kept: the speaker tries it.
    const may = blockInfoFromReply({ account: '', canRecall: true, blockedAccounts: [{ account: GONE, kind: 'noLogin', keysPlay: true }] });
    expect(keyBlock(key(4, GONE), may)).toBeNull();
    expect(keyBlock(key(9, GONE, LIKED), may)).toEqual({ kind: 'noLogin' });
    // An older agent, and a moment in which the engine named nobody.
    const old = blockInfoFromReply({ account: '', canRecall: true, blockedAccounts: [{ account: GONE, kind: 'noLogin' }] });
    expect(keyBlock(key(4, GONE), old)).toBeNull();
    // Another account plays.
    const other = blockInfoFromReply({ account: 'x', canRecall: true, product: 'premium', blockedAccounts: [{ account: GONE, kind: 'noLogin', keysPlay: true }] });
    expect(keyBlock(key(4, GONE), other)).toBeNull();
    // An account the speaker says nothing about.
    expect(keyBlock(key(4, 'unlisted'), blockInfoFromReply(REPLY))).toBeNull();
  });

  it('the badge is drawn from the first answer, asks again soon, and goes once the account signs in', () => {
    const drawn = vi.fn();
    onKeyBlocksChange(drawn);
    noteSpotifyInfo('h', { ...REPLY, blockedAccounts: [REPLY.blockedAccounts[0]] }, 1000);
    expect(drawn).toHaveBeenCalledTimes(1);
    expect(keyBlockOn('h', key(4, GONE))).toEqual({ kind: 'noLogin' });
    expect(speakerHasLogin('h')).toBe(false);
    const ask = vi.fn().mockResolvedValue(null);
    expect(askKeyBlocks({ host: 'h', port: 1 }, KEYS, 1000 + KEY_LOGIN_WAIT_MS, ask)).toBe(true);
    noteSpotifyInfo('h', { account: GONE, canRecall: true, product: 'premium' }, 2000);
    expect(keyBlockOn('h', key(4, GONE))).toBeNull();
    expect(speakerHasLogin('h')).toBe(true);
  });

  it('a key saved without an account says that nobody is logged in', () => {
    expect(keyBlock(key(5, ''), blockInfoFromReply(REPLY))).toEqual({ kind: 'nobody' });
    expect(keyBlock(key(5, ''), blockInfoFromReply({ account: '', canRecall: true, savedLoginBlocked: 'refused' }))).toEqual({ kind: 'nobody' });
    // A kept login may still play it, or somebody is signed in.
    expect(keyBlock(key(5, ''), blockInfoFromReply({ ...REPLY, savedLoginBlocked: undefined }))).toBeNull();
    expect(keyBlock(key(5, ''), blockInfoFromReply({ ...REPLY, account: 'x' }))).toBeNull();
  });

  it('reads again soon only while nobody, or a blocked account, is signed in', () => {
    const ask = vi.fn().mockResolvedValue(null);
    const soon = (h, r) => {
      noteSpotifyInfo(h, r, 1000);
      return askKeyBlocks({ host: h, port: 1 }, [key(9, GONE, LIKED)], 1000 + KEY_LOGIN_WAIT_MS, ask);
    };
    const noLogin = { account: GONE, kind: 'noLogin', keysPlay: true };
    // A playing account signed in, and somebody else's Liked Songs on a key:
    // the mark stays, the short re-read does not.
    expect(soon('plays', { account: 'x', canRecall: true, product: 'premium', blockedAccounts: [noLogin] })).toBe(false);
    expect(keyBlockOn('plays', key(9, GONE, LIKED))).toEqual({ kind: 'noLogin' });
    expect(askKeyBlocks({ host: 'plays', port: 1 }, [key(9, GONE, LIKED)], 1000 + KEY_BLOCK_MAX_AGE_MS, ask)).toBe(true);
    expect(soon('blocked', { account: FREE, canRecall: true, blockedAccounts: [noLogin, { account: FREE, kind: 'refused', free: true }] })).toBe(true);
    expect(soon('nobody', REPLY)).toBe(true);
  });

  it('a rejected login is read again soon, also next to a working account (#2722)', () => {
    const ask = vi.fn().mockResolvedValue(null);
    noteSpotifyInfo('h', { account: 'x', canRecall: true, product: 'premium', blockedAccounts: [{ account: PREM, kind: 'loginRejected' }] }, 1000);
    expect(keyBlockOn('h', key(3, PREM))).toEqual({ kind: 'login' });
    expect(askKeyBlocks({ host: 'h', port: 1 }, [key(3, PREM)], 1000 + KEY_LOGIN_WAIT_MS, ask)).toBe(true);
  });

  it('a save on an older agent takes it for a missing login', () => {
    expect(keySaveNotice({ canRecall: true, info: blockInfoFromReply(REPLY), account: GONE, uri: LIST })).toBe('no-login');
    expect(keySaveNotice({ canRecall: true, info: blockInfoFromReply(REPLY), account: '', uri: LIST })).toBe('needs-login');
  });
});

describe('the Music services tab of that speaker', () => {
  const tab = (r) => spotifyTabStatus(r, BOX, spotifyOwnRefusal(r));

  it('says "Needs Premium" for the free account it keeps, and the line names the plan', () => {
    // With the stored account known (UI 2.0) and without (classic).
    for (const stored of [FREE, '']) {
      const r = accountRow(BOX, REPLY, { [FREE]: 'Anna' }, stored, KEYS);
      expect(r.state).toBe('saved');
      expect(tab(r)).toEqual({ key: 'musicServices.tab.needsPremium', level: 'use', tone: 'warn' });
      expect(spotifyStateLine(r, BOX, t)).toBe(`Kitchen: ${stored ? 'Anna' : 'Has an account'} · Free`);
    }
  });

  it('says "Account refused" when the account it names is a refused one, never Free', () => {
    const r = accountRow(BOX, REPLY, {}, PREM, KEYS);
    expect(tab(r).key).toBe('musicServices.tab.refused');
    expect(r.plan).toBe('');
  });

  it('keeps "Has an account" when nothing is known against the login', () => {
    const r = accountRow(BOX, { account: '', canRecall: true, product: '' }, {}, FREE);
    expect(tab(r).key).toBe('ui2.spotify.acct.pillSaved');
    expect(r.plan).toBe('');
  });

  it('reads as logged in once the renewed account is back', () => {
    const r = accountRow(BOX, { account: FREE, canRecall: true, product: 'premium' }, {}, FREE);
    expect(tab(r).key).toBe('ui2.spotify.acct.pillIn');
  });
});

describe('the badge\'s colour', () => {
  it('is the amber of "Not logged in" wherever that one is', () => {
    for (const f of ['style.css', 'views/music/ui2radio.css', 'shell2/speakers/keyeditor.css']) {
      const css = readFileSync(join(here, f), 'utf8');
      const rules = (kind) => css.split(`.key-blocked[data-kind="${kind}"]`).length - 1;
      expect(rules('noLogin'), f).toBe(rules('nobody'));
    }
  });
});

describe('the phone remote', () => {
  it('has the app\'s words for the mark, in every language', () => {
    const page = readFileSync(join(here, '..', '..', '..', 'internal', 'webui', 'assets', 'index.html'), 'utf8');
    const start = page.indexOf('var I18NK = {');
    const lines = page.slice(start, page.indexOf('\n};', start)).split('\n').slice(1);
    for (const [lang, short] of Object.entries(LANGS)) {
      const line = lines.find((l) => new RegExp(`^ {2}'?${short}'?:\\{`).test(l));
      const b = JSON.parse(readFileSync(join(here, 'i18n', 'bundles', `${lang}.json`), 'utf8'));
      const said = JSON.parse((line.match(/kbNoLogin:("(?:[^"\\]|\\.)*")/) || [])[1]);
      expect(said.startsWith(b['play.errSpotifyKeyAccountNoLogin']), lang).toBe(true);
      expect(said.endsWith(b['spotify.blocked.loginFix']), lang).toBe(true);
    }
  });
});
