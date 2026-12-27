// The UI 2.0 Spotify view (#1286): what plays from Spotify, the login of
// every speaker, and the strings and gates around them.
import { describe, it, expect } from 'vitest';
import { readdirSync, readFileSync } from 'node:fs';
import { accountRow, spotifyContextKind, spotifyPlaying, syncAllSummary, syncOptionLabel, syncSources } from './spotifyui2model.js';
import { fileSource, srcOf } from '../test/source.js';
import { t as appT } from '../i18n/index.js';

// What the app labels an account by when it knows no name for it: the first
// six characters of the id (spotifyaccountlabel.js spotifyAccountLabel), in
// the language the tests happen to run in. The full id never goes on screen.
const idLabel = (id) => appT('spotify.accountIdPrefix', { id: `${id.slice(0, 6)}\u2026` });

const PLAYLIST = 'spotify:playlist:37i9dQZF1DXcBWIGoYBM5M';
const container = (uri) => `/playback/container/${Buffer.from(uri).toString('base64')}`;

describe('spotifyContextKind', () => {
  it('names what a context URI points at', () => {
    expect(spotifyContextKind(PLAYLIST)).toBe('playlist');
    expect(spotifyContextKind('spotify:album:abc')).toBe('album');
    expect(spotifyContextKind('spotify:user:someone:playlist:abc')).toBe('playlist');
    expect(spotifyContextKind('spotify:station:abc')).toBe('');
    expect(spotifyContextKind('')).toBe('');
    expect(spotifyContextKind('http://x/playlist:abc')).toBe('');
  });
});

describe('spotifyPlaying', () => {
  it('reads the native Spotify entry from the speaker location', () => {
    const r = spotifyPlaying({ nowLocation: container(PLAYLIST), nowSource: 'SPOTIFY', nowPlayState: 'PLAY_STATE', nowName: ' Discover Weekly ' });
    expect(r).toEqual({ playing: true, name: 'Discover Weekly', uri: PLAYLIST, kind: 'playlist', url: 'https://open.spotify.com/playlist/37i9dQZF1DXcBWIGoYBM5M' });
  });

  it('takes the engine context for STR\'s own Spotify stream', () => {
    const r = spotifyPlaying({
      nowLocation: 'http://127.0.0.1:8888/spotify/stream.ogg', nowSource: 'UPNP', nowPlayState: 'PLAY_STATE',
      nowName: 'Jazz', spotifyNow: { context: 'spotify:album:xyz' },
    });
    expect(r.playing).toBe(true);
    expect(r.uri).toBe('spotify:album:xyz');
    expect(r.kind).toBe('album');
  });

  it('counts a paused playlist, but not standby or a stopped speaker', () => {
    const base = { nowLocation: container(PLAYLIST), nowSource: 'SPOTIFY' };
    expect(spotifyPlaying({ ...base, nowPlayState: 'PAUSE_STATE' }).playing).toBe(true);
    expect(spotifyPlaying({ ...base, nowPlayState: 'STANDBY' }).playing).toBe(false);
    expect(spotifyPlaying({ ...base, nowPlayState: 'STOP_STATE' }).playing).toBe(false);
    expect(spotifyPlaying({ ...base, nowPlayState: '' }).playing).toBe(false);
  });

  it('is not Spotify for a radio stream', () => {
    expect(spotifyPlaying({ nowLocation: 'http://demobox.local:8888/stream/2', nowPlayState: 'PLAY_STATE' }).playing).toBe(false);
    expect(spotifyPlaying(null).playing).toBe(false);
  });

  it('plays with an unknown context when the speaker has not told it yet', () => {
    const r = spotifyPlaying({ nowLocation: 'http://127.0.0.1:8888/spotify/stream.ogg', nowSource: 'UPNP', nowPlayState: 'PLAY_STATE' });
    expect(r).toMatchObject({ playing: true, uri: '', kind: '' });
  });
});

describe('accountRow', () => {
  const box = { host: '192.0.2.50', port: 8888, name: 'Living Room' };
  const opaque = 'a1b2c3d4e5f6a7b8c9d0e1f2a3';

  it('says offline without asking', () => {
    expect(accountRow({ ...box, offline: true }, null, {}).state).toBe('offline');
  });

  it('says unknown when the speaker gave no usable answer', () => {
    expect(accountRow(box, null, {}).state).toBe('unknown');
    // The zero answer the app gets for an unreachable speaker or an old agent.
    expect(accountRow(box, { account: '', canRecall: null, product: '' }, {}).state).toBe('unknown');
  });

  it('names the logged-in account and never prints its id', () => {
    const r = accountRow(box, { account: opaque, canRecall: true, product: 'premium', accountNames: { [opaque]: 'Anna' } }, {});
    expect(r).toMatchObject({ state: 'in', account: 'Anna', plan: 'premium' });
    const nameless = accountRow(box, { account: opaque, canRecall: true }, {});
    expect(nameless.state).toBe('in');
    // No known name: the start of the id tells it apart (2026-12-16).
    expect(nameless.account).toBe(idLabel(opaque));
    expect(nameless.account).toContain('a1b2c3\u2026');
    expect(JSON.stringify(nameless)).not.toContain(opaque.slice(0, 7));
  });

  it('uses names another speaker taught the app', () => {
    expect(accountRow(box, { account: opaque, canRecall: true }, { [opaque]: 'Ben' }).account).toBe('Ben');
  });

  it('tells a saved login from none at all', () => {
    expect(accountRow(box, { account: '', canRecall: true }, {}).state).toBe('saved');
    expect(accountRow(box, { account: '', canRecall: false }, {}).state).toBe('none');
  });

  it('names whose login is saved, from the stored login the app read', () => {
    const r = accountRow(box, { account: '', canRecall: true }, { [opaque]: 'Anna' }, opaque);
    expect(r).toMatchObject({ state: 'saved', account: 'Anna' });
    expect(JSON.stringify(r)).not.toContain(opaque);
    // A readable id is its own name; an opaque one without a name shows only
    // its first six characters.
    expect(accountRow(box, { account: '', canRecall: true }, {}, 'anna').account).toBe('anna');
    expect(accountRow(box, { account: '', canRecall: true }, {}, opaque).account).toBe(idLabel(opaque));
    expect(accountRow(box, null, {}, opaque)).toMatchObject({ state: 'saved', account: idLabel(opaque) });
    // A stored login is a saved one, whatever else the speaker said or did not say.
    expect(accountRow(box, { account: '', canRecall: false }, {}, 'anna').state).toBe('saved');
    expect(accountRow(box, null, {}, 'anna')).toMatchObject({ state: 'saved', account: 'anna' });
    expect(accountRow({ ...box, offline: true }, null, {}, 'anna').state).toBe('offline');
  });

  it('reads the plan, and stays silent when the speaker could not find out', () => {
    expect(accountRow(box, { account: 'anna', canRecall: true, product: 'free' }, {}).plan).toBe('free');
    expect(accountRow(box, { account: 'anna', canRecall: true, product: 'open' }, {}).plan).toBe('free');
    expect(accountRow(box, { account: 'anna', canRecall: true, premiumRequired: true }, {}).plan).toBe('free');
    expect(accountRow(box, { account: 'anna', canRecall: true, product: '' }, {}).plan).toBe('');
  });

});

describe('UI 2.0 Spotify strings', () => {
  const dir = new URL('../i18n/bundles/', import.meta.url);
  const bundles = Object.fromEntries(readdirSync(dir).filter((f) => f.endsWith('.json'))
    .map((f) => [f.replace(/\.json$/, ''), JSON.parse(readFileSync(new URL(f, dir), 'utf8'))]));
  const code = fileSource('views/spotifyui2.js');
  const keys = new Set([...code.matchAll(/'(ui2\.spotify\.[a-zA-Z.]+)'/g)].map((m) => m[1]));
  for (const k of ['playlist', 'album', 'artist', 'track', 'show', 'episode', 'other']) keys.add(`ui2.spotify.kind.${k}`);
  const placeholders = (s) => [...String(s).matchAll(/\{\{(\w+)\}\}/g)].map((m) => m[1]).sort();

  it('finds the keys in the code', () => {
    expect(keys.size).toBeGreaterThan(30);
  });

  for (const [lang, b] of Object.entries(bundles)) {
    it(`${lang} has every string with the English placeholders and no dash`, () => {
      for (const k of keys) {
        expect(typeof b[k] === 'string' && b[k].trim().length > 0, `${lang}: ${k}`).toBe(true);
        expect(placeholders(b[k]), `${lang}: ${k}`).toEqual(placeholders(bundles.en[k]));
        expect(b[k], `${lang}: ${k}`).not.toMatch(/[–—]/);
      }
    });
  }

  it('translates instead of copying English', () => {
    for (const [lang, b] of Object.entries(bundles)) {
      if (lang === 'en') continue;
      expect(b['ui2.spotify.howTitle'], lang).not.toBe(bundles.en['ui2.spotify.howTitle']);
      expect(b['ui2.spotify.acct.intro'], lang).not.toBe(bundles.en['ui2.spotify.acct.intro']);
    }
    expect(bundles.de['ui2.spotify.acct.noLogin']).toContain('Wähle');
  });
});

describe('the classic layout is untouched', () => {
  it('draws the cards and calls into them only with the shell mounted', () => {
    const view = srcOf('renderSpotifyAlpha');
    expect(view).toContain("shell2Mounted() ? spotifyUi2Markup() : ''");
    const calls = [...view.matchAll(/renderSpotifyUi2\(/g)].length;
    const gated = [...view.matchAll(/if \(shell2Mounted\(\)\) renderSpotifyUi2\(/g)].length;
    expect(calls).toBeGreaterThan(0);
    expect(gated).toBe(calls);
  });

  it('keeps every rule of the cards under html.ui2', () => {
    const all = readFileSync(new URL('../shell2/shell2.css', import.meta.url), 'utf8');
    const css = all.slice(all.indexOf('/* ---------- Spotify (phase 2)')).replace(/\/\*[\s\S]*?\*\//g, '');
    const selectors = [...css.matchAll(/([^{}]+)\{/g)].map((m) => m[1].trim()).filter(Boolean);
    expect(selectors.length).toBeGreaterThan(10);
    for (const sel of selectors) {
      for (const part of sel.split(',')) expect(part.trim(), sel).toMatch(/^html\.ui2 #view-spotify /);
    }
  });

  it('names the keys pressed twice, in the classic steps and in the card', () => {
    const dir = new URL('../i18n/bundles/', import.meta.url);
    const bundles = Object.fromEntries(readdirSync(dir).filter((f) => f.endsWith('.json'))
      .map((f) => [f.replace(/\.json$/, ''), JSON.parse(readFileSync(new URL(f, dir), 'utf8'))]));
    expect(Object.keys(bundles)).toHaveLength(20);
    for (const [lang, b] of Object.entries(bundles)) {
      expect(b['spotify.presetsTwice'], lang).toContain('{{twice}}');
      expect(b['ui2.spotify.howTwice'], lang).toContain('{{twice}}');
    }
    expect(srcOf('renderSpotifyAlpha')).toContain("t('spotify.presetsTwice', { twice: t('preset.row2.tabTwice') })");
  });

});

describe('syncSources', () => {
  const rows = [
    { host: 'a', name: 'Bath', state: 'in', account: 'Anna' },
    { host: 'b', name: 'Kitchen', state: 'saved', account: 'Anna' },
    { host: 'c', name: 'Office', state: 'saved', account: '' },
    { host: 'd', name: 'Hall', state: 'none', account: '' },
    { host: 'e', name: 'Loft', state: 'offline', account: '' },
  ];

  // Opaque ids, as modern Spotify accounts have them: never drawn.
  const ANNA = 'annaannaannaannaanna1';
  const BEN = 'benbenbenbenbenbenben2';
  const CLEO = 'cleocleocleocleocleo3';
  const names = { [ANNA]: 'Anna' };

  it('offers one login per account, on the first speaker that holds it', () => {
    const got = syncSources(rows, { a: ANNA, b: ANNA, c: BEN, d: BEN, e: CLEO }, names);
    expect(got).toEqual([
      { host: 'a', speaker: 'Bath', account: 'Anna' },
      { host: 'c', speaker: 'Office', account: idLabel(BEN) },
    ]);
    expect(JSON.stringify(got)).not.toMatch(/anna1|ben2|cleo3|benbenb/);
  });

  it('names the login it copies, not the account the speaker plays under now', () => {
    // Bath plays as Anna, but the login it keeps belongs to Ben, whose name
    // nobody learned: the entry must not read "Anna".
    expect(syncSources([{ host: 'a', name: 'Bath', state: 'in', account: 'Anna' }], { a: BEN }, names))
      .toEqual([{ host: 'a', speaker: 'Bath', account: idLabel(BEN) }]);
    // An old-style username is a name of its own.
    expect(syncSources([{ host: 'a', name: 'Bath', state: 'in', account: '' }], { a: 'jens_k' }, {}))
      .toEqual([{ host: 'a', speaker: 'Bath', account: 'jens_k' }]);
  });

  it('offers nothing while no stored login is known', () => {
    expect(syncSources(rows, {})).toEqual([]);
    expect(syncSources(null, null)).toEqual([]);
  });
});

describe('syncOptionLabel', () => {
  const t = (k, p) => `${k}|${JSON.stringify(p || {})}`;
  const en = JSON.parse(readFileSync(new URL('../i18n/bundles/en.json', import.meta.url), 'utf8'));

  it('names the account and the speaker it is copied from', () => {
    expect(syncOptionLabel({ host: 'a', speaker: 'Bath', account: 'Anna' }, t))
      .toBe('ui2.spotify.sync.option|{"account":"Anna","speaker":"Bath"}');
  });

  it('says in words that the account of a nameless login is not known yet', () => {
    expect(syncOptionLabel({ host: 'b', speaker: 'Living Room', account: '' }, t))
      .toBe('ui2.spotify.sync.optionNameless|{"speaker":"Living Room"}');
    expect(en['ui2.spotify.sync.optionNameless']).toMatch(/not known yet/);
    expect(en['ui2.spotify.sync.optionNameless']).not.toMatch(/^Login on/);
  });

  it('two speakers holding the same account give one entry, named or not', () => {
    const rows = [
      { host: 'a', name: 'Bath', state: 'in', account: '' },
      { host: 'b', name: 'Living Room', state: 'saved', account: '' },
    ];
    const id = 'xxxxxxxxxxxxxxxxxxxxxx9';
    expect(syncSources(rows, { a: id, b: id })).toEqual([{ host: 'a', speaker: 'Bath', account: idLabel(id) }]);
    expect(syncSources(rows, { a: id, b: id }, { [id]: 'Xena' })).toEqual([{ host: 'a', speaker: 'Bath', account: 'Xena' }]);
  });
});

// Discussion #1077 (issue 30): the help for saving a Spotify stream to a key
// said "choose {{name}} as the speaker", and the Spotify app lists two
// entries for a speaker. Only the one ending in (STR) is STR's engine: its
// stream shows up for saving and the key keeps the login of whoever played
// it. The native entry shows nothing here and saves nobody's login.
describe('the Spotify help names the (STR) entry (#1077)', () => {
  const all = Object.fromEntries(readdirSync(new URL('../i18n/bundles/', import.meta.url))
    .map((f) => [f.replace(/\.json$/, ''), JSON.parse(readFileSync(new URL(`../i18n/bundles/${f}`, import.meta.url), 'utf8'))]));

  it('says which entry to pick, in every language', () => {
    for (const [l, b] of Object.entries(all)) {
      expect(b['ui2.spotify.howStart'], l).toContain('{{name}} (STR)');
      expect(b['ui2.spotify.acct.noLogin'], l).toContain('(STR)');
      expect(b['spotify.nativeIntro'], l).toContain('(STR)');
    }
  });

});

describe('syncAllSummary', () => {
  const t = (k, p) => `${k}|${JSON.stringify(p || {})}`;
  const ben = 'b9c8d7e6f5a4b3c2d1e0f9a8b7';

  it('counts the logins and speakers when everything arrived', () => {
    const s = syncAllSummary({ copies: 3, synced: ['Kitchen', 'Hall'], targets: [], failed: {} }, {}, t);
    expect(s).toEqual({ text: 'spotify.syncAllDone|{"copies":3,"n":2}', tone: 'ok' });
  });

  it('says so when every speaker already had every login', () => {
    expect(syncAllSummary({ copies: 0, synced: [], targets: [], failed: {} }, {}, t).text).toBe('spotify.syncAllAlready|{}');
  });

  it('names a refused login, an older speaker and a silent one, and warns', () => {
    const s = syncAllSummary({
      copies: 1,
      synced: ['Kitchen'],
      targets: [
        { speaker: 'Kitchen', results: [{ account: ben, result: 'refused' }] },
        { speaker: 'Hall', tooOld: true, results: [{ account: 'x', name: 'Anna', result: 'copied' }] },
        { speaker: 'Bath', tooOld: true, results: [] },
      ],
      failed: { Garage: 'timeout' },
    }, { [ben]: 'Ben' }, t);
    expect(s.tone).toBe('warn');
    expect(s.text).toContain('spotify.syncAllRefused|{"speaker":"Kitchen","account":"Ben"}');
    expect(s.text).toContain('spotify.syncAllTooOld|{"speaker":"Hall","account":"Anna"}');
    expect(s.text).toContain('spotify.syncAllTooOldNone|{"speaker":"Bath"}');
    expect(s.text).toContain('spotify.syncAllFailed|{"speaker":"Garage"}');
  });

  it('has its strings in every language with the English placeholders', () => {
    const dir = new URL('../i18n/bundles/', import.meta.url);
    const en = JSON.parse(readFileSync(new URL('en.json', dir), 'utf8'));
    const ph = (x) => [...String(x).matchAll(/\{\{(\w+)\}\}/g)].map((m) => m[1]).sort();
    const keys = ['spotify.syncBtnAll', 'spotify.syncDescAll', 'spotify.syncAllDone', 'spotify.syncAllAlready', 'spotify.syncAllRefused',
      'spotify.syncAllTooOld', 'spotify.syncAllTooOldNone', 'spotify.syncAllFailed', 'ui2.spotify.sync.benefit'];
    for (const f of readdirSync(dir).filter((x) => x.endsWith('.json'))) {
      const b = JSON.parse(readFileSync(new URL(f, dir), 'utf8'));
      for (const k of keys) {
        expect(typeof b[k] === 'string' && b[k].length > 0, `${f}: ${k}`).toBe(true);
        expect(ph(b[k]), `${f}: ${k}`).toEqual(ph(en[k]));
        expect(b[k], `${f}: ${k}`).not.toMatch(/[–—]| - /);
      }
    }
  });
});
