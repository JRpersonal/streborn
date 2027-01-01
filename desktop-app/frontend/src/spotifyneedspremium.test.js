// A Spotify key that needs Premium (discussion #1587, ST10, v1.22.0).
//
// The speaker was logged in with a free account; key 4 was saved under an
// account with no login on the speaker, so it plays with the free one and
// stays silent. The desktop app said "Needs Spotify Premium" on the key only
// after a press, and the phone remote said nothing. Now both mark such a key
// from what the speaker reports in /spotify/info (the key's account listed as
// noLogin, the logged-in one as a free blocked account): "Needs Premium",
// with a tooltip on what to do. The press's own "Needs Spotify Premium" line
// carries the same tooltip, and the "pick the speaker once" line names the
// (STR) entry, which people missed beside the speaker's own entry.
import { describe, it, expect } from 'vitest';
import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { blockInfoFromReply, keyBlock, keyBlockBadgeHTML, keyBlockTip, keyBlockWord, keySaveNotice, presetErrorTip } from './spotifykeyblock.js';
import { isKeyChrome } from './utils.js';
import { setLocale, t } from './i18n/index.js';
import { srcOf } from './test/source.js';

setLocale('en');

const here = dirname(fileURLToPath(import.meta.url));
const LANGS = ['ar', 'de', 'en', 'es', 'fr', 'it', 'ja', 'lt', 'lv', 'nl', 'pl', 'cs', 'tr', 'uk', 'zh-Hant', 'zh-Hans', 'pt-BR', 'sv', 'da', 'nb', 'fi'];
const bundle = (l) => JSON.parse(readFileSync(join(here, 'i18n', 'bundles', `${l}.json`), 'utf8'));
const page = readFileSync(join(here, '..', '..', '..', 'internal', 'webui', 'assets', 'index.html'), 'utf8');

// Placeholder ids.
const FREE = 'free-account-id';
const GONE = 'no-login-account-id';
const OTHER = 'other-account-id';
const LIST = 'spotify:playlist:37i9dQZF1DXcBWIGoYBM5M';
const LIKED = 'spotify:playlist:37i9dQZF1F5p3rmiWPIYgZ';
const key = (slot, account, uri = LIST) => ({ slot, type: 'spotify', name: `Key ${slot}`, uri, account });
const reply = (blocked, account = FREE) => ({ account, canRecall: true, blockedAccounts: blocked });
const FREE_BLOCKED = { account: FREE, kind: 'refused', free: true };

describe('a key whose account has no login, while the logged-in account is free', () => {
  const info = blockInfoFromReply(reply([{ account: GONE, kind: 'noLogin' }, FREE_BLOCKED]));

  it('is marked "Needs Premium"', () => {
    expect(keyBlock(key(4, GONE), info)).toEqual({ kind: 'needsPremium' });
    expect(keyBlockWord({ kind: 'needsPremium' }, t)).toBe('Needs Premium');
  });

  it('is not marked when the speaker plays it with another account or with a working login', () => {
    expect(keyBlock(key(4, GONE), blockInfoFromReply(reply([{ account: GONE, kind: 'noLogin', keysPlay: true }, FREE_BLOCKED])))).toBeNull();
    // The logged-in account plays (not listed).
    expect(keyBlock(key(4, GONE), blockInfoFromReply(reply([{ account: GONE, kind: 'noLogin' }])))).toBeNull();
    // An account the speaker does not list at all.
    expect(keyBlock(key(4, OTHER), info)).toBeNull();
  });

  it('waits for its own account when Premium is not what is missing (#2737)', () => {
    // Its own Liked Songs, which never play with another account, and a
    // logged-in Premium account Spotify refuses.
    expect(keyBlock(key(4, GONE, LIKED), info)).toEqual({ kind: 'noLogin' });
    expect(keyBlock(key(4, GONE), blockInfoFromReply(reply([{ account: GONE, kind: 'noLogin' }, { account: FREE, kind: 'refused', premium: true }])))).toEqual({ kind: 'noLogin' });
  });

  it('keeps the older marks as they were, and blockInfoFromReply as it was without noLogin', () => {
    expect(keyBlock(key(2, FREE), info)).toEqual({ kind: 'free' });
    expect(keyBlock(key(3, ''), info)).toEqual({ kind: 'noAccount' });
    expect(blockInfoFromReply(reply([FREE_BLOCKED]))).toEqual({ account: FREE, blocked: [{ account: FREE, kind: 'refused', free: true, keysPlay: false }] });
    expect(info.noLogin).toEqual([{ account: GONE, keysPlay: false }]);
  });

  it('the tooltip says to sign in a Premium account on the (STR) entry, and the badge is a focusable button', () => {
    const tip = keyBlockTip({ kind: 'needsPremium' }, t);
    expect(tip).toContain(t('preset.spotifyNeedsPremium.tip'));
    expect(t('preset.spotifyNeedsPremium.tip')).toContain('(STR)');
    const html = keyBlockBadgeHTML({ kind: 'needsPremium' }, t, { slot: 4, scope: 'tiles' });
    expect(html).toContain('data-kind="needsPremium"');
    expect(html).toContain('tabindex="0"');
    expect(html).toContain('Needs Premium');
  });

  it('a save of such a key on an older agent says it needs Premium', () => {
    expect(keySaveNotice({ canRecall: true, info, account: GONE, uri: LIST })).toBe('needs-premium');
  });

  it('the phone remote has the same words for its mark', () => {
    expect(page).toContain("block.kind === 'needsPremium' ? T.kbPremium");
    expect(page).toContain("if (block.kind === 'needsPremium') return [T.kbPremiumWhy];");
    const dict = page.slice(page.indexOf('var I18NK = {'), page.indexOf('\n};', page.indexOf('var I18NK = {')));
    const lines = dict.split('\n').slice(1);
    expect(lines).toHaveLength(21);
    for (const l of lines) {
      expect(l, l.slice(0, 6)).toMatch(/kbPremium:"[^"]*Premium[^"]*"/);
      expect(l, l.slice(0, 6)).toMatch(/kbPremiumWhy:"[^"]*\(STR\)[^"]*"/);
    }
    expect(dict).toContain(`kbPremiumWhy:${JSON.stringify(bundle('en')['preset.spotifyNeedsPremium.tip'])}`);
    expect(dict).toContain(`kbPremiumWhy:${JSON.stringify(bundle('de')['preset.spotifyNeedsPremium.tip'])}`);
  });
});

describe('the press error lines of a Spotify key', () => {
  it('"Needs Spotify Premium" and the (STR) line carry a tooltip; other short errors do not', () => {
    expect(presetErrorTip(t('play.errSpotifyPremium'), t)).toBe(t('preset.spotifyNeedsPremium.tip'));
    expect(presetErrorTip(t('play.errSpotifyLogin'), t)).toBe(t('play.errSpotifyLoginHelp'));
    expect(presetErrorTip(t('play.errSpeakerTimeout'), t)).toBe('');
    expect(presetErrorTip('', t)).toBe('');
  });

  it('an error too long for the two lines a key shows carries itself as the tooltip (#2694)', () => {
    for (const k of ['play.errBoxStarting', 'keyNote.engineMissing']) expect(presetErrorTip(t(k), t), k).toBe(t(k));
  });

  it('the line is a focusable tooltip owner, and a press on it never plays the key', () => {
    const src = srcOf('presetStateLabel');
    expect(src).toContain('class="key-err-tip" role="button" tabindex="0"');
    expect(src).toContain('data-key-tip=');
    const span = { closest: (sel) => (sel.split(',').map((s) => s.trim()).includes('.key-err-tip') ? {} : null) };
    expect(isKeyChrome(span)).toBe(true);
  });

  it('"pick the speaker once" names the entry ending in (STR), in every language', () => {
    expect(bundle('en')['play.errSpotifyLogin']).toBe("In Spotify, tap this speaker's entry ending in (STR) once");
    expect(bundle('de')['play.errSpotifyLogin']).toBe('Tippe in Spotify einmal auf den Eintrag dieses Lautsprechers mit (STR) am Ende');
    for (const l of LANGS) {
      const b = bundle(l);
      expect(b['play.errSpotifyLogin'], l).toContain('(STR)');
      expect(b['preset.spotifyNeedsPremium.tip'], l).toContain('(STR)');
      expect(b['preset.spotifyNeedsPremium.tip'], l).toContain('Premium');
      for (const k of ['play.errSpotifyLogin', 'preset.spotifyNeedsPremium.tip']) {
        expect(b[k], `${l} ${k}`).not.toMatch(/[–—!]| - /);
        if (l !== 'en') expect(b[k], `${l} ${k}`).not.toBe(bundle('en')[k]);
      }
    }
  });
});
