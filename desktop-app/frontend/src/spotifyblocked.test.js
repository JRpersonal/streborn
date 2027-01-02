// Which of the speaker's Spotify accounts Spotify blocks, named on the Spotify
// page with a badge and the request to tell Spotify support (Jens,
// 2026-12-07). The agent lists them in /spotify/info blockedAccounts by id;
// the id never goes on screen (#2318).
import { describe, it, expect } from 'vitest';
import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import {
  accountKeys, blockedAccountsFromReply, blockedHelpHTML, blockedListHTML, blockedName, blockedOthers, blockedPanelHTML, blockedReason,
  blockedReasonsFromReply, blockedReasonText, keysPlayText, keysSilentText, refusalFromReply,
} from './spotifyrefused.js';
import { accountRow, syncOptionLabel, syncSources, syncWarning } from './views/spotifyui2model.js';
import { blockInfoFromReply, keyBlock } from './spotifykeyblock.js';
import { srcOf } from './test/source.js';
import { t as appT } from './i18n/index.js';

const here = dirname(fileURLToPath(import.meta.url));
const LANGS = ['ar', 'de', 'en', 'es', 'fr', 'it', 'ja', 'lt', 'lv', 'nl', 'pl', 'cs', 'tr', 'uk', 'zh-Hant', 'zh-Hans', 'pt-BR', 'sv', 'da', 'nb', 'fi'];
const bundle = (l) => JSON.parse(readFileSync(join(here, 'i18n', 'bundles', `${l}.json`), 'utf8'));
const t = (key, p) => (key === 'preset.row2.num' ? `${p.n} (twice)` : p ? `${key}|${JSON.stringify(p)}` : key);
// What the app labels an account by when it knows no name for it: the first
// six characters of the id (spotifyaccountlabel.js spotifyAccountLabel), in
// the language the tests happen to run in.
const idLabel = (id) => appT('spotify.accountIdPrefix', { id: `${id.slice(0, 6)}\u2026` });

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
      { name: '', short: 'c0ffee\u2026', kind: 'refused', free: true, current: false },
    ]);
    const json = JSON.stringify(got);
    for (const id of [ANNA, BEN, NONAME]) expect(json).not.toContain(id);
  });

  it('skips entries it cannot read and lists an account once', () => {
    const got = blockedAccountsFromReply({
      blockedAccounts: [{ account: '', kind: 'refused' }, { account: BEN, kind: 'something-new' }, { account: ANNA, kind: 'refused' }, { account: ANNA, kind: 'refused' }],
    }, { [ANNA]: 'Anna' });
    expect(got).toEqual([{ name: 'Anna', kind: 'refused', free: false, current: false }]);
  });
});

// A tester read "An account without a known name" as his own accounts, which
// played fine (#2318). With the speaker's keys at hand, a nameless account is
// named by the keys that play with it, or as used by no key there.
describe('a blocked account by its keys', () => {
  const sp = (slot, account) => ({ slot, type: 'spotify', name: `Key ${slot}`, uri: 'spotify:playlist:x', account });
  const KEYS = [
    sp(12, NONAME), sp(8, NONAME), { slot: 1, type: 'radio', name: 'Station' }, sp(10, NONAME), sp(3, ANNA), sp(4, ''),
  ];
  const np = {
    account: ANNA,
    accountNames: { [ANNA]: 'Anna' },
    blockedAccounts: [{ account: NONAME, kind: 'refused' }, { account: BEN, kind: 'refused' }],
  };

  it('lists the keys of each account, in order; a key without one is the logged-in account\'s', () => {
    expect(accountKeys(KEYS, NONAME, ANNA)).toEqual([8, 10, 12]);
    expect(accountKeys(KEYS, BEN, ANNA)).toEqual([]);
    expect(accountKeys(KEYS, ANNA, ANNA)).toEqual([3, 4]);
    expect(accountKeys(KEYS, ANNA, '')).toEqual([3]);
    expect(accountKeys(null, ANNA, ANNA)).toEqual([]);
  });

  it('carries the keys only when the speaker\'s keys were given', () => {
    expect(blockedAccountsFromReply(np, {}, KEYS)).toEqual([
      { name: '', short: 'c0ffee\u2026', kind: 'refused', free: false, current: false, keys: [8, 10, 12] },
      { name: '', short: 'b9c8d7\u2026', kind: 'refused', free: false, current: false, keys: [] },
    ]);
    expect(blockedAccountsFromReply(np, {})[0]).not.toHaveProperty('keys');
    expect(accountRow({ host: '192.0.2.10', port: 8888 }, { ...np, canRecall: true }, {}, '', KEYS).blocked[0].keys).toEqual([8, 10, 12]);
  });

  it('names a nameless account by its keys, as used by no key, or in words without the keys', () => {
    expect(blockedName({ name: 'Ben', keys: [] }, t)).toBe('Ben');
    expect(blockedName({ name: '', keys: [8, 10, 12] }, t)).toBe('spotify.blocked.namelessKeys|{"keys":"2 (twice), 4 (twice), 6 (twice)"}');
    expect(blockedName({ name: '', keys: [5] }, t)).toBe('spotify.blocked.namelessKey|{"key":5}');
    expect(blockedName({ name: '', keys: [] }, t)).toBe('spotify.blocked.namelessNoKey');
    expect(blockedName({ name: '' }, t)).toBe('spotify.blocked.nameless');
  });

  // Jens, 2026-12-16: an account without a known name also carries the start
  // of its id, so a household can tell its accounts apart; its keys follow.
  it('names a nameless account by the start of its id, with its keys after it', () => {
    const short = 'c0ffee\u2026';
    expect(blockedName({ name: 'Ben', short, keys: [1] }, t)).toBe('Ben');
    expect(blockedName({ name: '', short, keys: [8, 10, 12] }, t)).toBe('spotify.blocked.idKeys|{"id":"c0ffee\u2026","keys":"2 (twice), 4 (twice), 6 (twice)"}');
    expect(blockedName({ name: '', short, keys: [5] }, t)).toBe('spotify.blocked.idKey|{"id":"c0ffee\u2026","key":5}');
    expect(blockedName({ name: '', short, keys: [] }, t)).toBe('spotify.blocked.idNoKey|{"id":"c0ffee\u2026"}');
    expect(blockedName({ name: '', short }, t)).toBe('spotify.accountIdPrefix|{"id":"c0ffee\u2026"}');
    expect(blockedName({ name: '', short, kind: 'login', keys: [] }, t)).toBe('spotify.accountIdPrefix|{"id":"c0ffee\u2026"}');
    const html = blockedListHTML(blockedAccountsFromReply(np, {}, KEYS), t);
    expect(html).toContain('spotify.blocked.idKeys|{&quot;id&quot;:&quot;c0ffee\u2026&quot;,&quot;keys&quot;:&quot;2 (twice), 4 (twice), 6 (twice)&quot;}</span>');
    expect(html).toContain('spotify.blocked.idNoKey|{&quot;id&quot;:&quot;b9c8d7\u2026&quot;}</span>');
    expect(html).not.toContain(NONAME.slice(0, 7));
    expect(html).not.toContain(BEN.slice(0, 7));
  });

  it('says the id start in every language, with its placeholders', () => {
    expect(bundle('en')['spotify.accountIdPrefix']).toBe('Account {{id}}');
    expect(bundle('en')['spotify.blocked.idKeys']).toBe('Account {{id}}, keys {{keys}}');
    expect(bundle('de')['spotify.accountIdPrefix']).toBe('Konto {{id}}');
    expect(bundle('de')['spotify.blocked.idKeys']).toBe('Konto {{id}}, Tasten {{keys}}');
    for (const l of LANGS) {
      const b = bundle(l);
      for (const k of ['spotify.accountIdPrefix', 'spotify.blocked.idKey', 'spotify.blocked.idKeys', 'spotify.blocked.idNoKey']) {
        expect(b[k], `${l} ${k}`).toContain('{{id}}');
      }
      expect(b['spotify.blocked.idKey'], l).toContain('{{key}}');
      expect(b['spotify.blocked.idKeys'], l).toContain('{{keys}}');
    }
  });

  it('reads the keys of the selected speaker, and of every other speaker the accounts list read', () => {
    const src = srcOf('keysKnownFor');
    expect(src).toContain('state.presets.length');
    expect(src).toContain('keysByHost.get(box.host)');
    const refresh = srcOf('refreshAccounts');
    expect(refresh).toContain('keysKnownFor(b)');
    // Read once per read of the list, before the rows are made, and only for
    // the speakers that report a blocked account (#2318).
    expect(refresh).toContain('readSpeakerKeys(speakersNeedingKeys(boxes, replies), GetPresets)');
    expect(refresh.indexOf('readSpeakerKeys(')).toBeLessThan(refresh.indexOf('accounts.rows = '));
    expect(srcOf('refreshSpotifyState')).toContain('keysKnownFor(box)');
  });

  it('says it in English and German', () => {
    expect(bundle('en')['spotify.blocked.namelessKeys']).toBe('Account of keys {{keys}}');
    expect(bundle('en')['spotify.blocked.namelessNoKey']).toBe('An account that no key on this speaker uses');
    expect(bundle('de')['spotify.blocked.namelessKeys']).toBe('Konto der Tasten {{keys}}');
    expect(bundle('de')['spotify.blocked.namelessNoKey']).toBe('Ein Konto, das keine Taste dieses Lautsprechers nutzt');
    for (const l of LANGS) {
      expect(bundle(l)['spotify.blocked.namelessKey'], l).toContain('{{key}}');
      expect(bundle(l)['spotify.blocked.namelessKeys'], l).toContain('{{keys}}');
    }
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
    expect(html).toContain('Ben</span> <span class="spotify-blocked-badge">spotify.blocked.loginOld<');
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

  it('says once that a lapsed Premium looks the same, for a refused account whose plan reads Premium (#2318)', () => {
    const premium = { name: 'Dora', kind: 'refused', free: false, premium: true, current: false };
    const html = blockedHelpHTML([premium, { ...premium, name: 'Finn' }], t);
    expect(html.split('spotify.blocked.premiumLapsed').length).toBe(2);
    expect(blockedHelpHTML(list, t)).not.toContain('spotify.blocked.premiumLapsed');
    // Also when the notice about the logged-in account covers the why.
    const covered = refusalFromReply({ accountRefused: true, product: 'premium' });
    expect(blockedHelpHTML([premium], t, covered)).toContain('spotify.blocked.premiumLapsed');
    const got = blockedAccountsFromReply({ blockedAccounts: [
      { account: ANNA, kind: 'refused', premium: true },
      { account: BEN, kind: 'refused', free: true, premium: true },
    ] }, { [ANNA]: 'Anna', [BEN]: 'Ben' });
    expect(got).toEqual([
      { name: 'Anna', kind: 'refused', free: false, premium: true, current: false },
      { name: 'Ben', kind: 'refused', free: true, current: false },
    ]);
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

  it('calls a set-aside login no key uses "another account", signed out rather than blocked (Wohnzimmer, 2026-12-09)', () => {
    const blocked = [{ account: BEN, kind: 'login', keys: [] }];
    const html = blockedPanelHTML(null, blocked, t);
    expect(html).toContain('spotify.blocked.titleLogin');
    expect(html).not.toContain('spotify.blocked.title<');
    expect(html).toContain('spotify.blocked.otherAccount</span>');
    expect(html).toContain('spotify.blocked.loginOld');
    expect(html).not.toContain('spotify.blocked.namelessNoKey');
    expect(html).toContain('spotify.blocked.loginStep');
  });

  it('keeps "Blocked by Spotify" as soon as one account in the list is really refused', () => {
    const blocked = [{ account: BEN, kind: 'login', keys: [] }, { account: ANNA, kind: 'refused', keys: [3] }];
    const html = blockedPanelHTML(null, blocked, t);
    expect(html).toContain('spotify.blocked.title<');
    expect(html).not.toContain('spotify.blocked.titleLogin');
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

  it('carries the blocked accounts, never by id', () => {
    const r = accountRow(box, {
      account: ANNA, canRecall: true, product: 'premium',
      accountNames: { [ANNA]: 'Anna', [BEN]: 'Ben', [NONAME]: 'Cleo' },
      blockedAccounts: [{ account: BEN, kind: 'refused' }],
    }, {});
    expect(r.blocked).toEqual([{ name: 'Ben', kind: 'refused', free: false, current: false }]);
    expect(JSON.stringify(r)).not.toContain(BEN);
  });

  it('carries nothing from an older agent', () => {
    expect(accountRow(box, { account: ANNA, canRecall: true }, {}).blocked).toEqual([]);
    expect(accountRow({ ...box, offline: true }, null, {}).blocked).toEqual([]);
  });

});

// #2516 (ST10 "Grace left", v1.17.1): Key 1 is saved under an account the
// speaker has in refused.json, the account logged in plays the key instead
// (keysPlay), the key carries no badge and plays. #2516 then left such an
// account out of the list, which made the notice come and go with the account
// logged in (discussion #1077, issue 31): while the refused account was logged
// in the panel asked its owner to write to Spotify, one press of Key 1 played
// with another account and the notice was gone, although Spotify still
// refused the account. It now stays listed, with a line saying its keys play
// anyway; the key itself still carries no badge.
describe('a refused account whose keys play anyway (#2516, #1077)', () => {
  const box = { host: '192.0.2.239', port: 8888, name: 'Bose (Grace left)' };
  const LOGGED = 'd00dd00dd00dd00dd00dd00dd0';
  const KEY1 = 'a6873ed0a6873ed0a6873ed0a6';
  const sp = (slot, account, uri = 'spotify:playlist:7kHQB3AmJfrtQhXIICdJzX') => ({ slot, type: 'spotify', name: `Key ${slot}`, uri, account });
  const keys = [sp(1, KEY1), sp(3, LOGGED), { slot: 2, type: 'radio', name: 'Station' }];
  const reply = (blocked, account = LOGGED, extra = {}) => ({
    account, canRecall: true, product: 'premium', accountNames: {},
    blockedAccounts: blocked, ...extra,
  });
  const field = reply([{ account: KEY1, kind: 'refused', premium: true, keysPlay: true }]);

  it('keeps the key free of the badge and lists the account, saying its keys play', () => {
    const info = blockInfoFromReply(field);
    expect(keys.map((p) => keyBlock(p, info))).toEqual([null, null, null]);
    expect(blockedAccountsFromReply(field, {}, keys)).toEqual([
      { name: '', short: 'a6873e\u2026', kind: 'refused', free: false, premium: true, current: false, keys: [1], keysPlay: true },
    ]);
    expect(blockedAccountsFromReply(field, {})).toEqual([
      { name: '', short: 'a6873e\u2026', kind: 'refused', free: false, premium: true, current: false, keysPlay: true },
    ]);
    const html = blockedListHTML(blockedAccountsFromReply(field, {}, keys), t);
    expect(html).toContain('spotify.blocked.idKey|{&quot;id&quot;:&quot;a6873e\u2026&quot;,&quot;key&quot;:1}');
    expect(html).toContain('spotify.blocked.refused');
    expect(html).toContain('<span class="spotify-blocked-plays">spotify.blocked.keysPlayKey|{&quot;key&quot;:1}</span>');
  });

  // The two bundles of issue 31: before Key 1, the refused account itself
  // logged in; after Key 1, the account the key played with logged in.
  it('asks for Spotify support before and after a press of the key alike (#1077)', () => {
    const before = reply([{ account: KEY1, kind: 'refused', premium: true, keysPlay: true }], KEY1, { accountRefused: true });
    const after = field;
    const panel = (np) => {
      const row = accountRow(box, np, {}, np.account, keys);
      return blockedPanelHTML(row.refused ? row.refusal : null, row.blocked, t);
    };
    for (const np of [before, after]) {
      const html = panel(np);
      expect(html).toContain('spotify.refusedWhy');
      expect(html).toContain('spotify-refused-support');
    }
    expect(panel(after)).toContain('spotify.blocked.keysPlayKey');
  });

  it('says nothing about keys for an account no key here uses', () => {
    const none = blockedAccountsFromReply(field, {}, [sp(3, LOGGED)]);
    expect(none).toEqual([{ name: '', short: 'a6873e\u2026', kind: 'refused', free: false, premium: true, current: false, keys: [] }]);
  });

  // Discussion #1077: one Liked Songs key took the "plays anyway" line off the
  // whole account, so the list read as if its other keys were blocked too,
  // while their cards carried no badge.
  it('names the keys that play and the Liked Songs key that stays silent, as the badges do', () => {
    const liked = [sp(1, KEY1), sp(4, KEY1, 'spotify:playlist:37i9dQZF1F5p3rmiWPIYgZ')];
    const info = blockInfoFromReply(field);
    expect(keyBlock(liked[1], info)).toEqual({ kind: 'refused', premium: true });
    expect(blockedAccountsFromReply(field, {}, liked)).toEqual([
      { name: '', short: 'a6873e\u2026', kind: 'refused', free: false, premium: true, current: false, keys: [1, 4], keysPlay: true, silentKeys: [4] },
    ]);
    const html = blockedListHTML(blockedAccountsFromReply(field, {}, liked), t);
    expect(html).toContain('<span class="spotify-blocked-plays">spotify.blocked.keysPlayKey|{&quot;key&quot;:1}</span>'
      + '<span class="spotify-blocked-silent">spotify.blocked.keysSilentKey|{&quot;key&quot;:4}</span>');
    // The general "they stay silent" would contradict the keys that play.
    expect(blockedHelpHTML(blockedAccountsFromReply(field, {}, liked), t)).not.toContain('spotify.refusedTry');
    // Several of each, whatever order the speaker lists them in.
    const many = [sp(8, KEY1, 'spotify:user:x:collection'), sp(7, KEY1), sp(4, KEY1, liked[1].uri), sp(2, KEY1), sp(3, LOGGED)];
    const [b] = blockedAccountsFromReply(field, {}, many);
    expect(keysPlayText(b, t)).toBe('spotify.blocked.keysPlayKeys|{"keys":"2, 1 (twice)"}');
    expect(keysSilentText(b, t)).toBe('spotify.blocked.keysSilentKeys|{"keys":"4, 2 (twice)"}');
    expect(b.silentKeys).toEqual(many.filter((p) => keyBlock(p, info)).map((p) => p.slot).sort());
  });

  it('marks no keys line on an account whose only key here is its Liked Songs', () => {
    const only = blockedAccountsFromReply(field, {}, [sp(4, KEY1, 'spotify:playlist:37i9dQZF1F5p3rmiWPIYgZ')]);
    expect(only).toEqual([
      { name: '', short: 'a6873e\u2026', kind: 'refused', free: false, premium: true, current: false, keys: [4] },
    ]);
    expect(blockedHelpHTML(only, t)).toContain('spotify.refusedTry');
  });

  it('marks no keys line on a refused account whose keys stay silent, nor on the account logged in now', () => {
    const silent = reply([{ account: KEY1, kind: 'refused' }]);
    expect(keyBlock(keys[0], blockInfoFromReply(silent))).toEqual({ kind: 'refused' });
    expect(blockedAccountsFromReply(silent, {}, keys)).toEqual([
      { name: '', short: 'a6873e\u2026', kind: 'refused', free: false, current: false, keys: [1] },
    ]);
    const self = { ...reply([{ account: LOGGED, kind: 'refused', keysPlay: true }]), accountRefused: true };
    expect(blockedAccountsFromReply(self, {}, keys)).toEqual([
      { name: '', short: 'd00dd0\u2026', kind: 'refused', free: false, current: true, keys: [3] },
    ]);
  });

  it('leaves a rejected login listed: "sign in again" is a step, not a block', () => {
    const login = reply([{ account: KEY1, kind: 'loginRejected', keysPlay: true }]);
    expect(blockedAccountsFromReply(login, {}, keys).map((b) => b.kind)).toEqual(['login']);
  });
});

// Discussion #1077, after #2555: an account whose keys play anyway read like
// one whose keys stay silent. The "plays anyway" line was small and grey under
// the warning badge, and the help under the list still ended in "so they stay
// silent with this account". The line now comes first, in green, naming the
// keys, and the help leaves that sentence out while no listed account has a
// key that stays silent.
describe('a refused account whose keys play anyway says so first (#1077)', () => {
  const plays = { name: 'Grace', kind: 'refused', free: false, premium: true, current: false, keys: [1, 4], keysPlay: true };
  const silent = { name: 'Finn', kind: 'refused', free: false, current: false, keys: [2] };

  it('leads with the line naming the keys, before the name and the badge', () => {
    const html = blockedListHTML([plays], t);
    const line = html.indexOf('<span class="spotify-blocked-plays">spotify.blocked.keysPlayKeys|{&quot;keys&quot;:&quot;1, 4&quot;}</span>');
    expect(line).toBeGreaterThan(-1);
    expect(line).toBeLessThan(html.indexOf('spotify-blocked-name'));
    expect(line).toBeLessThan(html.indexOf('spotify-blocked-badge'));
  });

  it('names one key, or none when the speaker\'s keys are not at hand', () => {
    expect(keysPlayText({ ...plays, keys: [3] }, t)).toBe('spotify.blocked.keysPlayKey|{"key":3}');
    // Slot 11 is key 5 pressed twice (#3042); the entry keeps slots.
    expect(keysPlayText({ ...plays, keys: [11] }, t)).toBe('spotify.blocked.keysPlayKey|{"key":"5 (twice)"}');
    expect(keysSilentText({ silentKeys: [11] }, t)).toBe('spotify.blocked.keysSilentKey|{"key":"5 (twice)"}');
    expect(blockedName({ name: '', keys: [11] }, t)).toBe('spotify.blocked.namelessKey|{"key":"5 (twice)"}');
    expect(blockedName({ name: '', short: 'ab\u2026', keys: [11] }, t)).toBe('spotify.blocked.idKey|{"id":"ab\u2026","key":"5 (twice)"}');
    expect(accountKeys([{ slot: 11, type: 'spotify', account: 'a' }], 'a', '')).toEqual([11]);
    expect(keysPlayText({ ...plays, keys: [1, 4] }, t)).toBe('spotify.blocked.keysPlayKeys|{"keys":"1, 4"}');
    const { keys, ...nokeys } = plays;
    expect(keys).toEqual([1, 4]);
    expect(keysPlayText(nokeys, t)).toBe('spotify.blocked.keysPlay');
  });

  it('draws no such line for an account whose keys stay silent', () => {
    const html = blockedListHTML([silent], t);
    expect(html).not.toContain('spotify-blocked-plays');
    expect(html).toContain('Finn</span> <span class="spotify-blocked-badge">spotify.blocked.refused<');
  });

  it('leaves out "they stay silent" when every listed account\'s keys play, keeps the why and the support step', () => {
    const html = blockedHelpHTML([plays], t);
    expect(html).not.toContain('spotify.refusedTry');
    expect(html).not.toContain('spotify-refused-try');
    expect(html).toContain('spotify.refusedWhy');
    expect(html).toContain('data-str-refusal="copy"');
    expect(html).toContain('spotify.blocked.premiumLapsed');
    // The whole panel says the same.
    const panel = blockedPanelHTML(null, [plays], t);
    expect(panel).not.toContain('spotify.refusedTry');
    expect(panel).toContain('spotify.blocked.keysPlayKeys');
  });

  it('keeps "they stay silent" while one listed account has a key that stays silent', () => {
    expect(blockedHelpHTML([silent], t)).toContain('<p class="spotify-refused-try">spotify.refusedTry</p>');
    expect(blockedHelpHTML([plays, silent], t)).toContain('spotify.refusedTry');
    // Without the speaker's keys at hand nobody can say the keys play.
    const { keys, ...unknown } = silent;
    expect(keys).toEqual([2]);
    expect(blockedHelpHTML([unknown], t)).toContain('spotify.refusedTry');
  });

  it('leaves the free account\'s words alone', () => {
    const free = { name: 'Eve', kind: 'refused', free: true, current: false, keys: [5] };
    const html = blockedHelpHTML([plays, free], t);
    expect(html).toContain('spotify.refusedFreeTry');
    expect(html).not.toContain('spotify.refusedTry<');
  });

  it('draws the line in the themes\' "fine" green, not muted grey', () => {
    const css = (rel) => readFileSync(join(here, rel), 'utf8').replace(/\r\n/g, '\n');
    const classic = css('style.css').match(/\n\.spotify-blocked-plays \{[^}]*\}/)[0];
    expect(classic).toContain('var(--signal-green)');
    expect(classic).not.toContain('--c-muted');
    const ui2 = css('shell2/shell2.css').match(/#view-spotify \.spotify-blocked-plays \{[^}]*\}/)[0];
    expect(ui2).toContain('var(--u-ok)');
    expect(ui2).not.toContain('--u-muted');
  });
});

describe('the words, in every language', () => {
  const keys = ['title', 'titleAlso', 'refused', 'free', 'login', 'loginStep', 'nameless', 'namelessKey', 'namelessKeys', 'namelessNoKey', 'keysPlay', 'keysPlayKey', 'keysPlayKeys'].map((k) => `spotify.blocked.${k}`);

  it('has every key in all 14 bundles, Spotify and (STR) kept, no dash', () => {
    for (const l of LANGS) {
      const b = bundle(l);
      for (const k of keys) {
        expect(typeof b[k], `${l} ${k}`).toBe('string');
        expect(b[k].trim(), `${l} ${k}`).not.toBe('');
        expect(b[k], `${l} ${k}`).not.toMatch(/[–—]| - /);
        if (!k.startsWith('spotify.blocked.nameless')) expect(b[k], `${l} ${k}`).toContain('Spotify');
      }
      for (const k of ['refused', 'free', 'loginStep']) expect(b[`spotify.blocked.${k}`], `${l} ${k}`).toContain('(STR)');
      expect(b['spotify.blocked.free'], l).toContain('Premium');
    }
  });

  it('names the keys in every language', () => {
    for (const l of LANGS) {
      const b = bundle(l);
      expect(b['spotify.blocked.keysPlayKey'], l).toContain('{{key}}');
      expect(b['spotify.blocked.keysPlayKeys'], l).toContain('{{keys}}');
      expect(b['spotify.blocked.keysSilentKey'], l).toContain('{{key}}');
      expect(b['spotify.blocked.keysSilentKeys'], l).toContain('{{keys}}');
      for (const k of ['keysSilentKey', 'keysSilentKeys']) expect(b[`spotify.blocked.${k}`], `${l} ${k}`).not.toMatch(/[–—]| - /);
    }
    expect(bundle('en')['spotify.blocked.keysPlayKey']).toBe('Key {{key}} plays anyway, with another Spotify account this speaker holds.');
    expect(bundle('de')['spotify.blocked.keysPlayKeys']).toBe('Tasten {{keys}} spielen trotzdem, mit einem anderen Spotify-Konto dieses Lautsprechers.');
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

// The "Account to copy" selector of the copy-login tool (Jens, 2026-12-07):
// an account Spotify blocks stays selectable, says why at the end of its
// entry, and while it is chosen a line by the button says copying it will
// not make it play on the other speakers.
describe('copy-login selector', () => {
  const row = (host, name) => ({ host, name, state: 'in' });
  const names = { [ANNA]: 'Anna', [BEN]: 'Ben' };

  it('reads why each account is blocked, by id, and nothing from an older agent', () => {
    expect(blockedReasonsFromReply(null)).toEqual({});
    expect(blockedReasonsFromReply({ account: ANNA })).toEqual({});
    expect(blockedReasonsFromReply({
      blockedAccounts: [
        { account: ANNA, kind: 'refused' }, { account: BEN, kind: 'loginRejected' }, { account: NONAME, kind: 'refused', free: true },
        { account: '', kind: 'refused' }, { account: 'x', kind: 'something-new' }, { account: ANNA, kind: 'loginRejected' },
      ],
    })).toEqual({ [ANNA]: 'refused', [BEN]: 'login', [NONAME]: 'free' });
  });

  it('keeps the ids out of the rows: the reasons are read beside them, by host', () => {
    expect(srcOf('refreshAccounts')).toContain('blockedReasonsFromReply(');
    expect(srcOf('paintSyncPick')).toContain('accounts.blocked');
  });

  it('names a reason in the badge words', () => {
    expect(blockedReasonText('refused', t)).toBe('spotify.blocked.refused');
    expect(blockedReasonText('free', t)).toBe('spotify.blocked.free');
    expect(blockedReasonText('login', t)).toBe('spotify.blocked.login');
    expect(blockedReasonText('', t)).toBe('');
    expect(blockedReason({ kind: 'refused', free: true })).toBe('free');
    expect(blockedReason({ kind: 'loginRejected' })).toBe('login');
    expect(blockedReason({ kind: 'nope' })).toBe('');
  });

  it('marks a refused account whichever speaker reports it, a rejected login only on its own speaker', () => {
    const rows = [row('a', 'Bath'), row('b', 'Kitchen'), row('c', 'Hall')];
    const blocked = {
      // Bath keeps Anna's login and says nothing against it, but the Kitchen
      // reports Spotify refuses Anna: copying Anna's login does not help.
      a: {},
      // The Kitchen keeps Ben's login, which Spotify rejected there.
      b: blockedReasonsFromReply({ blockedAccounts: [{ account: BEN, kind: 'loginRejected' }, { account: ANNA, kind: 'refused' }] }),
      // The Hall keeps a free account's login whose name nobody learned.
      c: blockedReasonsFromReply({ blockedAccounts: [{ account: NONAME, kind: 'refused', free: true }] }),
    };
    const got = syncSources(rows, { a: ANNA, b: BEN, c: NONAME }, names, blocked);
    expect(got).toEqual([
      { host: 'a', speaker: 'Bath', account: 'Anna', blocked: 'refused' },
      { host: 'b', speaker: 'Kitchen', account: 'Ben', blocked: 'login' },
      { host: 'c', speaker: 'Hall', account: idLabel(NONAME), blocked: 'free' },
    ]);
    expect(JSON.stringify(got)).not.toMatch(new RegExp(`${ANNA}|${BEN}|${NONAME}`));
  });

  it('leaves an account unmarked when only another speaker rejected its login: copying is the cure there', () => {
    const rows = [row('a', 'Bath'), row('b', 'Kitchen')];
    const blocked = { b: { [BEN]: 'login' } };
    expect(syncSources(rows, { a: BEN, b: ANNA }, names, blocked)).toEqual([
      { host: 'a', speaker: 'Bath', account: 'Ben' },
      { host: 'b', speaker: 'Kitchen', account: 'Anna' },
    ]);
  });

  it('ends a blocked entry with why, in a few words', () => {
    const s = { host: 'a', speaker: 'Bath', account: 'Anna' };
    expect(syncOptionLabel(s, t)).toBe('ui2.spotify.sync.option|{"account":"Anna","speaker":"Bath"}');
    expect(syncOptionLabel({ ...s, blocked: 'refused' }, t)).toBe('ui2.spotify.sync.option|{"account":"Anna","speaker":"Bath"} ui2.spotify.sync.markRefused');
    expect(syncOptionLabel({ ...s, blocked: 'free' }, t)).toMatch(/ ui2\.spotify\.sync\.markFree$/);
    expect(syncOptionLabel({ ...s, account: '', blocked: 'login' }, t)).toBe('ui2.spotify.sync.optionNameless|{"speaker":"Bath"} ui2.spotify.sync.markLogin');
  });

  it('warns while a blocked account is chosen, with the login step for a rejected login', () => {
    const s = { host: 'a', speaker: 'Bath', account: 'Anna' };
    expect(syncWarning(s, t)).toBe('');
    expect(syncWarning(undefined, t)).toBe('');
    expect(syncWarning({ ...s, blocked: 'refused' }, t)).toBe('ui2.spotify.sync.warn|{"why":"spotify.blocked.refused"}');
    expect(syncWarning({ ...s, blocked: 'free' }, t)).toBe('ui2.spotify.sync.warn|{"why":"spotify.blocked.free"}');
    expect(syncWarning({ ...s, blocked: 'login' }, t)).toBe('ui2.spotify.sync.warn|{"why":"spotify.blocked.login"} spotify.blocked.loginStep');
  });

  it('reads in English and German as agreed', () => {
    const tr = (b) => (k, p) => String(b[k]).replace(/\{\{(\w+)\}\}/g, (_, n) => p[n]);
    const en = bundle('en');
    const de = bundle('de');
    expect(syncOptionLabel({ speaker: 'Bath', account: 'Anna', blocked: 'refused' }, tr(en))).toBe('Anna (from Bath) (blocked by Spotify)');
    expect(syncWarning({ blocked: 'refused' }, tr(en))).toBe('Spotify blocks this account on (STR) speakers. Copying it will not make it play on the other speakers.');
    expect(syncWarning({ blocked: 'refused' }, tr(de))).toBe('Spotify sperrt dieses Konto auf (STR)-Lautsprechern. Kopierst du es, spielt es auf den anderen Lautsprechern trotzdem nicht.');
    expect(de['ui2.spotify.sync.warn']).not.toMatch(/\bSie\b|\bIhr/);
  });

  it('has the new words in all 14 bundles, the reason kept, no dash', () => {
    const keys = ['markRefused', 'markFree', 'markLogin', 'warn'].map((k) => `ui2.spotify.sync.${k}`);
    for (const l of LANGS) {
      const b = bundle(l);
      for (const k of keys) {
        expect(typeof b[k], `${l} ${k}`).toBe('string');
        expect(b[k].trim(), `${l} ${k}`).not.toBe('');
        expect(b[k], `${l} ${k}`).not.toMatch(/[–—]| - /);
      }
      expect(b['ui2.spotify.sync.warn'], l).toContain('{{why}}');
      expect(b['ui2.spotify.sync.markRefused'], l).toContain('Spotify');
    }
  });

  it('is what the selector draws, with the warning as a live region it names', () => {
    const src = srcOf('paintSyncPick');
    expect(src).toContain('syncOptionLabel(s, t)');
    expect(src).toContain('syncWarning(');
    expect(src).toContain('aria-live="polite"');
    expect(src).toContain('aria-describedby="sp2SyncWarn"');
  });
});
// Discussion #1077 (ST10, v1.20.3): keys 5, 7, 11 and 12 were saved under an
// account whose login Spotify had just ended. Music services named only the
// account Spotify refuses on (STR) (key 1); the account whose login was gone
// appeared nowhere, and key 5 fell silent with no word. The agent now lists
// every key's account without a login (kind noLogin) beside the one login
// Spotify ended (loginRejected), and the list names the key, says what
// happened and gives the one tap that brings the account back.
describe('a key whose account has no login on the speaker (#1077)', () => {
  const box = { host: '192.0.2.60', port: 8888, name: 'Bose (Kitchen)' };
  const LOGGED = 'd00dd00dd00dd00dd00dd00dd0';
  const GRACE = '8818cb1d8818cb1d8818cb1d88';
  const SAM = '5a305a305a305a305a305a305a';
  const sp = (slot, account) => ({ slot, type: 'spotify', name: `Key ${slot}`, uri: 'spotify:playlist:6IIrc9Z46FQybADtN3PUlY', account });
  const keys = [sp(4, LOGGED), sp(5, GRACE), sp(7, GRACE), sp(9, SAM)];
  const reply = (blocked) => ({
    account: LOGGED, canRecall: true, product: 'premium', accountNames: { [GRACE]: 'Grace' },
    blockedAccounts: blocked,
  });

  it('reads the new kind, and an older app skips it', () => {
    const got = blockedAccountsFromReply(reply([{ account: SAM, kind: 'noLogin', keysPlay: true }]), {}, keys);
    expect(got).toEqual([{ name: '', short: '5a305a\u2026', kind: 'nologin', free: false, current: false, keys: [9] }]);
    expect(blockedReason({ kind: 'noLogin' })).toBe('nologin');
    expect(blockedReasonText('nologin', t)).toBe('spotify.blocked.noLogin');
    // The key badge's own reading leaves it alone: no badge from this list.
    expect(blockInfoFromReply(reply([{ account: SAM, kind: 'noLogin' }])).blocked).toEqual([]);
  });

  it('names the key, says Spotify ended the login, and gives the tap on the same line', () => {
    const list = blockedAccountsFromReply(reply([
      { account: GRACE, kind: 'loginRejected', keysPlay: true },
      { account: SAM, kind: 'noLogin', keysPlay: true },
    ]), {}, keys);
    const html = blockedListHTML(list, t);
    expect(html).toContain('Grace</span> <span class="spotify-blocked-badge">spotify.blocked.loginEnded</span>'
      + '<span class="spotify-blocked-fix">spotify.blocked.loginFix</span>');
    expect(html).toContain('spotify.blocked.idKey|{&quot;id&quot;:&quot;5a305a\u2026&quot;,&quot;key&quot;:&quot;3 (twice)&quot;}</span> '
      + '<span class="spotify-blocked-badge">spotify.blocked.noLogin</span><span class="spotify-blocked-fix">spotify.blocked.loginFix</span>');
    expect(html).not.toContain('spotify-blocked-plays');
    expect(html).not.toContain(GRACE);
    expect(html).not.toContain(SAM);
    // The tap is said on the lines; the folded help has nothing left to add.
    expect(blockedHelpHTML(list, t)).toBe('');
    const panel = blockedPanelHTML(null, list, t);
    expect(panel).toContain('spotify.blocked.titleLogin');
    expect(panel.split('spotify.blocked.loginFix').length).toBe(3);
  });

  it('keeps the older words for a set-aside login no key uses', () => {
    const list = blockedAccountsFromReply(reply([{ account: SAM, kind: 'loginRejected' }]), {}, [sp(4, LOGGED)]);
    const html = blockedListHTML(list, t);
    expect(html).toContain('spotify.blocked.loginOld');
    expect(html).not.toContain('spotify-blocked-fix');
    expect(blockedHelpHTML(list, t)).toContain('spotify.blocked.loginStep');
  });

  it('stands in the UI 2.0 row beside the account Spotify refuses', () => {
    const KEY1 = 'a6873ed0a6873ed0a6873ed0a6';
    const r = accountRow(box, reply([
      { account: GRACE, kind: 'loginRejected', keysPlay: true },
      { account: KEY1, kind: 'refused', premium: true, keysPlay: true },
    ]), {}, '', [...keys, sp(1, KEY1)]);
    expect(r.blocked.map((b) => [b.name || b.short, b.kind, b.keys])).toEqual([
      ['Grace', 'login', [5, 7]],
      ['a6873e\u2026', 'refused', [1]],
    ]);
    const html = blockedListHTML(r.blocked, t);
    expect(html).toContain('spotify.blocked.loginEnded');
    expect(html).toContain('spotify.blocked.loginFix');
    expect(html).toContain('spotify.blocked.keysPlayKey|{&quot;key&quot;:1}');
  });

  it('says it in every language, German with du and real umlauts', () => {
    expect(bundle('en')['spotify.blocked.loginEnded']).toBe('Spotify ended this login');
    expect(bundle('en')['spotify.blocked.noLogin']).toBe('Not signed in on this speaker');
    expect(bundle('de')['spotify.blocked.loginEnded']).toBe('Spotify hat diese Anmeldung beendet');
    expect(bundle('de')['spotify.blocked.loginFix']).toContain('öffne die Spotify-App');
    for (const l of LANGS) {
      const b = bundle(l);
      for (const k of ['spotify.blocked.loginEnded', 'spotify.blocked.noLogin', 'spotify.blocked.loginFix']) {
        expect(b[k], `${l} ${k}`).toBeTruthy();
        expect(b[k], `${l} ${k}`).not.toMatch(/[\u2013\u2014]| - /);
      }
      expect(b['spotify.blocked.loginFix'], l).toContain('(STR)');
    }
  });
});