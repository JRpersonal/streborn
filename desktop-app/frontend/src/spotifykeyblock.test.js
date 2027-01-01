// The red "Blocked" badge on a Spotify key whose account Spotify blocks on the
// speaker (#2353): which key gets which badge, what its tooltip says, and that
// the speaker is asked no more often than the keys are drawn.
import { describe, it, expect, beforeEach } from 'vitest';
import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import {
  accountBoundURI, blockInfoFromReply, keyBlock, keyBlockBadgeHTML, keyBlockSignature, keyBlockTip, keyBlockWord, loginWaits,
} from './spotifykeyblock.js';
import {
  KEY_BLOCK_MAX_AGE_MS, KEY_LOGIN_WAIT_MS, askKeyBlocks, expireKeyBlocks, keyBlockOn, keyBlocksSigOn, noteSpotifyInfo,
  onKeyBlocksChange, resetKeyBlocks, speakerHasLogin,
} from './views/music/keyblocks.js';
import { placeTip } from './keyblocktip.js';
import { setLocale, t } from './i18n/index.js';

const here = dirname(fileURLToPath(import.meta.url));
const LANGS = ['ar', 'de', 'en', 'es', 'fr', 'it', 'ja', 'lt', 'lv', 'nl', 'pl', 'cs', 'tr', 'uk', 'zh-Hant', 'zh-Hans', 'pt-BR', 'sv', 'da', 'nb', 'fi'];
const bundle = (l) => JSON.parse(readFileSync(join(here, 'i18n', 'bundles', `${l}.json`), 'utf8'));
const KEYS = ['badge', 'refused', 'refusedStep', 'free', 'login', 'reassign'].map((k) => `preset.spotifyBlocked.${k}`);

// Opaque ids, the kind a modern Spotify account has: never printed.
const ANNA = 'a1b2c3d4e5f6a7b8c9d0e1f2a3';
const BEN = 'b9c8d7e6f5a4b3c2d1e0f9a8b7';
const CARL = 'c0ffee0c0ffee0c0ffee0c0ffe';
const LIST = 'spotify:playlist:37i9dQZF1DXcBWIGoYBM5M';
const LIKED = 'spotify:playlist:37i9dQZF1F5p3rmiWPIYgZ';

const key = (slot, account, uri = LIST) => ({ slot, type: 'spotify', name: `Key ${slot}`, uri, account });
const reply = (blocked, account = '') => ({ account, canRecall: true, blockedAccounts: blocked });

describe('keyBlock: which key gets a badge', () => {
  const info = blockInfoFromReply(reply([
    { account: ANNA, kind: 'refused' },
    { account: BEN, kind: 'refused', free: true },
    { account: CARL, kind: 'loginRejected' },
  ], BEN));

  it('badges a key by the reason its own account is blocked', () => {
    expect(keyBlock(key(1, ANNA), info)).toEqual({ kind: 'refused' });
    expect(keyBlock(key(2, BEN), info)).toEqual({ kind: 'free' });
    expect(keyBlock(key(3, CARL), info)).toEqual({ kind: 'login' });
  });

  it('leaves a key alone whose account is not blocked, and every non-Spotify key', () => {
    expect(keyBlock(key(1, 'someoneelse'), info)).toBeNull();
    expect(keyBlock({ slot: 1, type: 'radio', name: 'Radio', stream_url: 'http://x' }, info)).toBeNull();
    expect(keyBlock(null, info)).toBeNull();
  });

  it('leaves a key alone the speaker plays with another account (keysPlay)', () => {
    const i = blockInfoFromReply(reply([{ account: ANNA, kind: 'refused', keysPlay: true }], BEN));
    expect(keyBlock(key(1, ANNA), i)).toBeNull();
  });

  it('still badges a Liked Songs key, which never plays under another account', () => {
    const i = blockInfoFromReply(reply([{ account: ANNA, kind: 'refused', keysPlay: true }], BEN));
    expect(keyBlock(key(1, ANNA, LIKED), i)).toEqual({ kind: 'refused' });
    expect(keyBlock(key(1, ANNA, 'spotify:user:anna:collection'), i)).toEqual({ kind: 'refused' });
  });

  it('judges a key saved without an account by the account logged in now, which plays it', () => {
    // Its badge says the key has no account, never that Spotify blocks the
    // key's account (#2318): it has none, and saving it again from the (STR)
    // entry is the cure, not Spotify support.
    expect(keyBlock(key(4, ''), info)).toEqual({ kind: 'noAccount' });
    // The fallback is for keys that name their account: a key without one
    // plays with the logged-in account and nothing else.
    const i = blockInfoFromReply(reply([{ account: BEN, kind: 'refused', keysPlay: true }], BEN));
    expect(keyBlock(key(4, ''), i)).toEqual({ kind: 'noAccount' });
    const premium = blockInfoFromReply(reply([{ account: BEN, kind: 'refused', premium: true }], BEN));
    expect(keyBlock(key(4, ''), premium)).toEqual({ kind: 'noAccount' });
    // While the account logged in now plays, the key plays too: no badge.
    expect(keyBlock(key(4, ''), blockInfoFromReply(reply([{ account: ANNA, kind: 'refused' }], CARL)))).toBeNull();
  });

  it('does not guess for a key without an account while nobody is logged in', () => {
    const i = blockInfoFromReply(reply([{ account: ANNA, kind: 'refused' }, { account: BEN, kind: 'refused' }], ''));
    expect(keyBlock(key(4, ''), i)).toBeNull();
  });

  it('badges nothing without an answer, or from an agent without the list', () => {
    expect(keyBlock(key(1, ANNA), null)).toBeNull();
    expect(keyBlock(key(1, ANNA), blockInfoFromReply({ account: ANNA, canRecall: true }))).toBeNull();
    expect(blockInfoFromReply(null)).toBeNull();
  });

  it('skips entries it cannot read', () => {
    const i = blockInfoFromReply(reply([{ account: '', kind: 'refused' }, { account: ANNA, kind: 'new-kind' }, null]));
    expect(i.blocked).toEqual([]);
  });

  it('signs the badges of a key list, for a redraw only when one changes', () => {
    expect(keyBlockSignature([key(1, ANNA), key(2, 'x'), null, key(3, CARL)], info)).toBe('1:refused,3:login');
    expect(keyBlockSignature([key(2, 'x')], info)).toBe('');
  });

  it('mirrors the agent on which lists are the account\'s own', () => {
    expect(accountBoundURI(LIKED)).toBe(true);
    expect(accountBoundURI('spotify:collection')).toBe(true);
    expect(accountBoundURI('https://open.spotify.com/collection/tracks')).toBe(true);
    expect(accountBoundURI(LIST)).toBe(false);
    expect(accountBoundURI('')).toBe(false);
  });
});

describe('the tooltip and the badge', () => {
  beforeEach(() => setLocale('en'));

  it('says why, what helps, and that the key can hold something else (EN)', () => {
    expect(keyBlockTip({ kind: 'refused' }, t)).toBe(
      'This key stays silent: Spotify blocks its account on (STR) speakers. '
      + 'Only Spotify can lift this, so ask Spotify support: in Music services, "Copy a message for Spotify" gives you a message to send. '
      + 'You can also put something else on this key.',
    );
    expect(keyBlockTip({ kind: 'login' }, t)).toBe(
      'This key stays silent: Spotify rejected the login of its account. '
      + 'To log it in again, open the Spotify app with this account and tap the speaker\'s entry ending in (STR) once. '
      + 'You can also put something else on this key.',
    );
    expect(keyBlockTip({ kind: 'free' }, t)).toBe(
      'This key stays silent: its account is a free account, and Spotify on (STR) needs Premium. '
      + 'You can also put something else on this key.',
    );
    expect(keyBlockTip(null, t)).toBe('');
  });

  it('tells how to give a key without an account one, and never sends to Spotify support (#2318)', () => {
    const tip = keyBlockTip({ kind: 'noAccount' }, t);
    expect(tip).toBe(
      'This key was saved without a Spotify account, so it plays with the account logged in on the speaker right now, and that account does not play here. '
      + 'To fix it, play the playlist once from the Spotify app on the speaker\'s entry ending in (STR), then save the key again. '
      + 'You can also put something else on this key.',
    );
    expect(tip).not.toMatch(/support/i);
    expect(keyBlockWord({ kind: 'noAccount' }, t)).toBe('No account');
    const html = keyBlockBadgeHTML({ kind: 'noAccount' }, t, { slot: 4, scope: 'tiles' });
    expect(html).toContain('data-kind="noAccount"');
    expect(html).toContain('<span class="key-blocked-word">No account</span>');
    setLocale('de');
    expect(keyBlockWord({ kind: 'noAccount' }, t)).toBe('Ohne Konto');
    expect(keyBlockTip({ kind: 'noAccount' }, t)).not.toMatch(/\b(Sie|Ihr|Ihre)\b|Support/);
    setLocale('en');
    for (const l of LANGS) {
      const b = bundle(l);
      for (const k of ['badge', 'why', 'step'].map((s) => `preset.spotifyNoAccount.${s}`)) {
        expect(typeof b[k], `${l} ${k}`).toBe('string');
        expect(b[k].trim(), `${l} ${k}`).not.toBe('');
        expect(b[k], `${l} ${k}`).not.toMatch(/[–—!]| - /);
        if (l !== 'en') expect(b[k], `${l} ${k}`).not.toBe(bundle('en')[k]);
      }
      expect(b['preset.spotifyNoAccount.step'], l).toContain('(STR)');
    }
  });

  it('speaks German in du-form', () => {
    setLocale('de');
    const tip = keyBlockTip({ kind: 'refused' }, t);
    expect(tip).toContain('Diese Taste bleibt stumm');
    expect(tip).toContain('„Nachricht für Spotify kopieren“');
    expect(tip).toContain('Du kannst auch etwas anderes auf diese Taste legen.');
    expect(tip).not.toMatch(/\bSie\b/);
  });

  it('draws a word, an icon and names the button with the whole tip, escaped', () => {
    const html = keyBlockBadgeHTML({ kind: 'refused' }, t, { slot: 3, scope: 'tiles' });
    expect(html).toContain('class="key-blocked"');
    expect(html).toContain('tabindex="0"');
    expect(html).toContain('data-slot="3" data-scope="tiles"');
    expect(html).toContain('<span class="key-blocked-word">Blocked</span>');
    expect(html).toContain('role="button"');
    expect(html).toContain('aria-label="Blocked: This key stays silent');
    expect(html).toContain('&quot;Copy a message for Spotify&quot;');
    expect(html).not.toContain('"Copy a message');
    expect(keyBlockBadgeHTML(null, t)).toBe('');
  });

  it('has no focus stop of its own inside a key button', () => {
    const html = keyBlockBadgeHTML({ kind: 'login' }, t, { slot: 2, scope: 'editor', inButton: true });
    expect(html).not.toContain('tabindex');
    expect(html).not.toContain('aria-label');
    expect(html).toContain('Sign in again');
    expect(html).toContain('data-key-tip="This key stays silent');
  });

  it('says "Sign in again" for a rejected login and "Blocked" for a refused account (#2318)', () => {
    expect(keyBlockWord({ kind: 'login' }, t)).toBe('Sign in again');
    expect(keyBlockWord({ kind: 'refused' }, t)).toBe('Blocked');
    expect(keyBlockWord({ kind: 'free' }, t)).toBe('Blocked');
    expect(keyBlockWord(null, t)).toBe('');
    const html = keyBlockBadgeHTML({ kind: 'login' }, t, { slot: 5, scope: 'tiles' });
    expect(html).toContain('data-kind="login"');
    expect(html).toContain('<span class="key-blocked-word">Sign in again</span>');
    expect(html).toContain('aria-label="Sign in again: This key stays silent');
    setLocale('de');
    expect(keyBlockWord({ kind: 'login' }, t)).toBe('Neu anmelden');
    expect(keyBlockWord({ kind: 'refused' }, t)).toBe('Gesperrt');
    setLocale('en');
  });

  it('draws a rejected login in the warning colour and a refused account in red', () => {
    const css = ['style.css', 'views/music/ui2radio.css', 'shell2/speakers/keyeditor.css']
      .map((f) => readFileSync(join(here, f), 'utf8')).join('\n');
    expect(css).toMatch(/\.key-blocked\[data-kind="login"\] \{[^}]*color: var\(--signal-yellow\)/);
    expect(css).toMatch(/#view-box \.preset \.key-blocked\[data-kind="login"\] \{[^}]*color: var\(--u-warn\)/);
    expect(css).toMatch(/#ui2KeyEditor \.key-blocked\[data-kind="login"\] \{[^}]*color: var\(--u-warn\)/);
    // A key without an account is fixed by the user, like a rejected login:
    // the same warning colour, never the red of a refusal (#2318).
    expect(css).toMatch(/\.key-blocked\[data-kind="noAccount"\],\s*\.key-blocked\[data-kind="login"\] \{[^}]*color: var\(--signal-yellow\)/);
    expect(css).toMatch(/#view-box \.preset \.key-blocked\[data-kind="noAccount"\],\s*html\.ui2 #view-box \.preset \.key-blocked\[data-kind="login"\] \{[^}]*color: var\(--u-warn\)/);
    expect(css).toMatch(/#ui2KeyEditor \.key-blocked\[data-kind="noAccount"\],\s*html\.ui2 #ui2KeyEditor \.key-blocked\[data-kind="login"\] \{[^}]*color: var\(--u-warn\)/);
  });

  it('is worded in every bundle, without em dashes or exclamation marks', () => {
    for (const l of LANGS) {
      const b = bundle(l);
      for (const k of KEYS) {
        expect(typeof b[k], `${l} ${k}`).toBe('string');
        expect(b[k].trim(), `${l} ${k}`).not.toBe('');
        expect(b[k], `${l} ${k}`).not.toContain('—');
        expect(b[k], `${l} ${k}`).not.toContain('!');
      }
      expect(b['preset.spotifyBlocked.refusedStep'], l).toContain('{{copy}}');
      expect(b['preset.spotifyBlocked.refusedStep'], l).toContain('{{services}}');
    }
  });
});

// A refused account whose stored plan reads Premium may have lapsed to free
// while another account was logged in: the speaker reads a plan only while
// its account is logged in. The tooltip says a lapsed Premium looks the same
// (#2318).
describe('a refused account whose stored plan reads Premium', () => {
  beforeEach(() => setLocale('en'));
  const info = blockInfoFromReply(reply([
    { account: ANNA, kind: 'refused', premium: true },
    { account: BEN, kind: 'refused', free: true, premium: true },
    { account: CARL, kind: 'loginRejected', premium: true },
  ], ''));

  it('carries the plan on a refused key only', () => {
    expect(keyBlock(key(1, ANNA), info)).toEqual({ kind: 'refused', premium: true });
    expect(keyBlock(key(2, BEN), info)).toEqual({ kind: 'free' });
    expect(keyBlock(key(3, CARL), info)).toEqual({ kind: 'login' });
    expect(keyBlockSignature([key(1, ANNA), key(2, BEN)], info)).toBe('1:refused+premium,2:free');
  });

  it('adds one sentence to the tooltip, after the support step', () => {
    const tip = keyBlockTip({ kind: 'refused', premium: true }, t);
    expect(tip).toContain('"Copy a message for Spotify" gives you a message to send. '
      + 'A Premium subscription that has run out shows up like this too, and then the account needs Premium again. '
      + 'You can also put something else on this key.');
    expect(keyBlockTip({ kind: 'refused' }, t)).not.toContain('run out');
    setLocale('de');
    expect(keyBlockTip({ kind: 'refused', premium: true }, t)).toContain('Ein abgelaufenes Premium-Abo zeigt sich genauso, dann braucht das Konto wieder Premium.');
    setLocale('en');
  });

  it('is one plain sentence in every bundle', () => {
    for (const l of LANGS) {
      const v = bundle(l)['spotify.blocked.premiumLapsed'];
      expect(typeof v, l).toBe('string');
      expect(v.trim(), l).not.toBe('');
      expect(v, l).not.toMatch(/[–—]| - /);
      expect(v, l).toContain('Premium');
      if (l !== 'en') expect(v, l).not.toBe(bundle('en')['spotify.blocked.premiumLapsed']);
    }
    expect(bundle('de')['spotify.blocked.premiumLapsed']).not.toMatch(/\b(Sie|Ihr)\b/);
  });
});

// The phone remote marks the same keys by the same rule (#2318). The speaker
// serves that page without a bundler, so it carries copies of
// accountBoundURI, blockInfoFromReply and keyBlock; these run the copies
// against the originals, so one cannot change without the other.
describe('phone remote copy of the key rule', () => {
  const page = readFileSync(join(here, '..', '..', '..', 'internal', 'webui', 'assets', 'index.html'), 'utf8');
  const extract = (name) => {
    const start = page.indexOf(`function ${name}(`);
    expect(start, `${name} missing from the phone page`).toBeGreaterThan(-1);
    const end = page.indexOf('\n}', start);
    return page.slice(start, end + 2);
  };
  const phone = new Function(`var SP_LIKED_SONGS = '37i9dQZF1F5p3rmiWPIYgZ';
    ${extract('spAccountBoundURI')}
    ${extract('spBlockInfoFromReply')}
    ${extract('spKeyBlock')}
    ${extract('spAccountBlock')}
    ${extract('spLoginWaits')}
    return { bound: spAccountBoundURI, info: spBlockInfoFromReply, block: spKeyBlock, waits: spLoginWaits };`)();

  const replies = [
    null,
    { account: ANNA, canRecall: true },
    // #2722: no login on the speaker at all, alone and next to a refused account.
    { account: '', canRecall: false },
    { account: '', canRecall: false, blockedAccounts: [{ account: ANNA, kind: 'refused', free: true }, { account: BEN, kind: 'refused', keysPlay: true }] },
    reply([]),
    reply([{ account: ANNA, kind: 'refused' }, { account: BEN, kind: 'refused', free: true }, { account: CARL, kind: 'loginRejected' }], BEN),
    reply([{ account: ANNA, kind: 'refused', keysPlay: true }, { account: BEN, kind: 'refused', keysPlay: true }], BEN),
    reply([{ account: ANNA, kind: 'refused', premium: true }, { account: BEN, kind: 'refused', free: true, premium: true }], ''),
    reply([{ account: ANNA, kind: 'refused' }, { account: BEN, kind: 'refused' }], ''),
    reply([{ account: '', kind: 'refused' }, { account: ANNA, kind: 'new-kind' }, null], ANNA),
    // #1587: keys of accounts without a login here, a free account logged in.
    reply([{ account: ANNA, kind: 'noLogin' }, { account: CARL, kind: 'noLogin', keysPlay: true }, { account: BEN, kind: 'refused', free: true }], BEN),
    reply([{ account: ANNA, kind: 'noLogin' }, { account: BEN, kind: 'refused', premium: true }], BEN),
    reply([{ account: ANNA, kind: 'noLogin' }], BEN),
    // #2722: a rejected login next to a working account.
    reply([{ account: ANNA, kind: 'loginRejected' }], BEN),
    // #2737: nobody signed in, and what the logins kept there can do.
    { ...reply([{ account: ANNA, kind: 'noLogin' }, { account: BEN, kind: 'refused', free: true }]), savedLoginBlocked: 'free' },
    { ...reply([{ account: ANNA, kind: 'noLogin' }]), savedLoginBlocked: 'refused' },
    reply([{ account: ANNA, kind: 'noLogin', keysPlay: true }]),
    reply([{ account: ANNA, kind: 'noLogin' }]),
    { ...reply([{ account: ANNA, kind: 'noLogin' }], BEN), savedLoginBlocked: 'free' },
  ];
  const keys = [
    null, key(1, ANNA), key(2, BEN), key(3, CARL), key(4, ''), key(5, 'someoneelse'),
    key(6, ANNA, LIKED), key(7, ANNA, 'spotify:user:anna:collection'), key(8, BEN, 'https://open.spotify.com/collection/tracks'),
    { slot: 9, type: 'radio', name: 'Radio', stream_url: 'http://example.com/x', account: ANNA },
  ];

  it('reads every reply like the app', () => {
    for (const r of replies) expect(phone.info(r), JSON.stringify(r)).toEqual(blockInfoFromReply(r));
  });

  it('marks exactly the keys the app badges, with the same kind', () => {
    for (const r of replies) {
      for (const k of keys) {
        expect(phone.block(k, phone.info(r)), `${JSON.stringify(k)} on ${JSON.stringify(r)}`).toEqual(keyBlock(k, blockInfoFromReply(r)));
      }
    }
  });

  it('reads again soon for exactly the keys the app does', () => {
    for (const r of replies) {
      for (const k of keys) {
        expect(phone.waits([k], phone.info(r)), `${JSON.stringify(k)} on ${JSON.stringify(r)}`).toBe(loginWaits([k], blockInfoFromReply(r)));
      }
    }
    expect(extract('askKeyBlocks')).toContain('var waits = spLoginWaits(lastPresetList, spBlockInfo);');
  });

  it('knows the same account-bound lists', () => {
    for (const u of [LIKED, LIST, 'spotify:collection', 'https://open.spotify.com/collection/tracks', '', null]) {
      expect(phone.bound(u), String(u)).toBe(accountBoundURI(u));
    }
  });
});

describe('a speaker without any Spotify login (#2722)', () => {
  const none = blockInfoFromReply({ account: '', canRecall: false, blockedAccounts: [{ account: ANNA, kind: 'refused', free: true }] });

  it('badges every Spotify key before the first press, in amber, and keeps the more specific badge', () => {
    expect(keyBlock(key(1, BEN), none)).toEqual({ kind: 'nobody' });
    expect(keyBlock(key(2, ''), none)).toEqual({ kind: 'nobody' });
    expect(keyBlock(key(3, ANNA), none)).toEqual({ kind: 'free' });
    expect(keyBlock({ slot: 4, type: 'radio' }, none)).toBeNull();
    setLocale('en');
    expect(keyBlockWord({ kind: 'nobody' }, t)).toBe('Not logged in');
    expect(keyBlockTip({ kind: 'nobody' }, t)).toBe(t('play.errSpotifyLoginHelp'));
    expect(readFileSync(join(here, 'style.css'), 'utf8')).toMatch(/\.key-blocked\[data-kind="nobody"\],/);
  });

  it('is no badge for a saved login that is not active yet, or for an agent that does not say', () => {
    expect(keyBlock(key(1, BEN), blockInfoFromReply({ account: '', canRecall: true }))).toBeNull();
    expect(keyBlock(key(1, BEN), blockInfoFromReply({ account: '' }))).toBeNull();
  });
});

describe('keyblocks: what each speaker said, and when it is asked', () => {
  const BOX = { host: '192.0.2.10', port: 8888 };
  beforeEach(() => resetKeyBlocks());

  it('asks again soon while a key waits for a login, and drops the mark once somebody logged in', async () => {
    const seen = [];
    onKeyBlocksChange((h) => seen.push(h));
    noteSpotifyInfo(BOX.host, { account: '', canRecall: false }, 0);
    expect(keyBlockOn(BOX.host, key(1, BEN))).toEqual({ kind: 'nobody' });
    expect(speakerHasLogin(BOX.host)).toBe(false);
    const ask = async () => ({ account: BEN, canRecall: true });
    expect(askKeyBlocks(BOX, [key(1, BEN)], KEY_LOGIN_WAIT_MS - 1, ask)).toBe(false);
    expect(askKeyBlocks(BOX, [key(1, BEN)], KEY_LOGIN_WAIT_MS + 1, ask)).toBe(true);
    await new Promise((r) => setTimeout(r, 0));
    expect(keyBlockOn(BOX.host, key(1, BEN))).toBeNull();
    expect(speakerHasLogin(BOX.host)).toBe(true);
    expect(seen).toEqual([BOX.host, BOX.host]);
  });

  it('asks at once after a press the speaker refused for want of a login', () => {
    noteSpotifyInfo(BOX.host, reply([], ANNA), Date.now());
    const ask = async () => ({ account: '', canRecall: false });
    expect(askKeyBlocks(BOX, [key(1, ANNA)], Date.now(), ask)).toBe(false);
    expireKeyBlocks(BOX.host);
    expect(askKeyBlocks(BOX, [key(1, ANNA)], Date.now(), ask)).toBe(true);
  });

  it('asks a speaker with a Spotify key once, and not again while its answer is fresh', async () => {
    const asked = [];
    const ask = async (host) => { asked.push(host); return reply([{ account: ANNA, kind: 'refused' }]); };
    expect(askKeyBlocks(BOX, [key(1, ANNA)], Date.now(), ask)).toBe(true);
    expect(askKeyBlocks(BOX, [key(1, ANNA)], Date.now(), ask)).toBe(false); // in flight
    await new Promise((r) => setTimeout(r, 0));
    expect(asked).toEqual([BOX.host]);
    expect(keyBlockOn(BOX.host, key(1, ANNA))).toEqual({ kind: 'refused' });
    expect(askKeyBlocks(BOX, [key(1, ANNA)], Date.now(), ask)).toBe(false);
    expect(askKeyBlocks(BOX, [key(1, ANNA)], Date.now() + KEY_BLOCK_MAX_AGE_MS + 1, ask)).toBe(true);
  });

  it('never asks for a speaker without a Spotify key, or an offline one', () => {
    const ask = () => { throw new Error('asked'); };
    expect(askKeyBlocks(BOX, [{ slot: 1, type: 'radio' }], Date.now(), ask)).toBe(false);
    expect(askKeyBlocks({ ...BOX, offline: true }, [key(1, ANNA)], Date.now(), ask)).toBe(false);
    expect(askKeyBlocks(null, [key(1, ANNA)], Date.now(), ask)).toBe(false);
  });

  it('keeps the badges through an unreachable speaker, and does not ask it on every draw', async () => {
    noteSpotifyInfo(BOX.host, reply([{ account: ANNA, kind: 'refused' }]), 0);
    let n = 0;
    const ask = async () => { n++; return { account: '', canRecall: null }; }; // the app's empty reply
    expect(askKeyBlocks(BOX, [key(1, ANNA)], KEY_BLOCK_MAX_AGE_MS + 1, ask)).toBe(true);
    await new Promise((r) => setTimeout(r, 0));
    expect(n).toBe(1);
    expect(keyBlockOn(BOX.host, key(1, ANNA))).toEqual({ kind: 'refused' });
    expect(askKeyBlocks(BOX, [key(1, ANNA)], Date.now(), ask)).toBe(false);
  });

  it('tells the listeners only when what a speaker said changed', () => {
    const heard = [];
    onKeyBlocksChange((h) => heard.push(h));
    noteSpotifyInfo(BOX.host, reply([]));
    expect(heard).toEqual([]); // first answer, nothing blocked: nothing to draw
    noteSpotifyInfo(BOX.host, reply([{ account: ANNA, kind: 'refused' }]));
    noteSpotifyInfo(BOX.host, reply([{ account: ANNA, kind: 'refused' }]));
    expect(heard).toEqual([BOX.host]);
    noteSpotifyInfo(BOX.host, reply([]));
    expect(heard).toEqual([BOX.host, BOX.host]);
    expect(keyBlocksSigOn(BOX.host, [key(1, ANNA)])).toBe('');
    expect(keyBlocksSigOn('192.0.2.99', [key(1, ANNA)])).toBe('');
  });
});

describe('placeTip', () => {
  const rect = { left: 100, right: 160, top: 50, bottom: 66, width: 60, height: 16 };

  it('centres the tooltip under the badge', () => {
    expect(placeTip(rect, 200, 80, 1200, 800)).toEqual({ top: 72, left: 30 });
  });

  it('stays inside the window at either edge, so right to left works the same', () => {
    expect(placeTip({ ...rect, left: 0, right: 60 }, 200, 80, 1200, 800).left).toBe(8);
    expect(placeTip({ ...rect, left: 1150, right: 1210 }, 200, 80, 1200, 800).left).toBe(992);
  });

  it('opens above the badge when there is no room below', () => {
    expect(placeTip({ ...rect, top: 700, bottom: 716 }, 200, 120, 1200, 800).top).toBe(574);
  });
});
