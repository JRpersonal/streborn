import { describe, it, expect } from 'vitest';
import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { noteSpotifyAccounts, spotifyAccountName, spotifyAccountIdPrefix, spotifyAccountLabel, looksOpaque, ID_PREFIX_LEN } from './spotifyaccountlabel.js';
import en from './i18n/bundles/en.json';
import { tIn } from './i18n/index.js';

// The English translator, whatever language the machine running the tests uses.
const enT = (key, p) => tIn('en', key, p);

// Synthetic ids, shaped like the real thing and belonging to nobody.
//
// They used to be two REAL account ids, copied out of a reporter's diagnostic
// into this file by the very commit that was written to keep that identifier off
// the screen (6793ed39, 2026-10-01). So the fix published the thing it was
// protecting, in a public repository, where it is harder to take back than the
// screenshot ever was. Found 2026-10-02.
//
// A test about the SHAPE of an identifier never needs a real one. The first is
// 25 characters, the second 28 and starting with digits, which is the pattern
// Spotify's canonical ids come in and all this code reasons about.
const OPAQUE_ID = 'qm4xvp7z2bnkd6rt1ys8hgwj3';
const OPAQUE_ID_LONG = '48qpzlmxtreb9vkd2yhsn6wc3gfu';

describe('looksOpaque', () => {
  it('recognises Spotify canonical user ids', () => {
    expect(looksOpaque(OPAQUE_ID)).toBe(true);
    expect(looksOpaque(OPAQUE_ID_LONG)).toBe(true);
  });

  it('leaves names people chose alone', () => {
    // Capitals, separators and short handles are all names, not ids.
    expect(looksOpaque('SpotifyConnectUserName')).toBe(false);
    expect(looksOpaque('alex.example')).toBe(false);
    expect(looksOpaque('alex_e')).toBe(false);
    expect(looksOpaque('jens-r')).toBe(false);
    expect(looksOpaque('bob')).toBe(false);
    expect(looksOpaque('')).toBe(false);
  });
});

describe('spotifyAccountName', () => {
  it('prints the remembered display name for an account', () => {
    expect(spotifyAccountName(OPAQUE_ID, { [OPAQUE_ID]: 'Alex' })).toBe('Alex');
  });

  it('prints NOTHING for an account it knows no name for', () => {
    // The whole point. A four-character tail of an opaque id is not a name
    // either, which is what the reporter said when the first attempt shipped
    // one, and the full id is a personal identifier that resolves to a public
    // profile page.
    expect(spotifyAccountName(OPAQUE_ID, {})).toBe('');
    expect(spotifyAccountName(OPAQUE_ID, null)).toBe('');
    expect(spotifyAccountName(OPAQUE_ID_LONG, { somebodyElse: 'Alex' })).toBe('');
  });

  it('never leaks any part of the id', () => {
    for (const names of [{}, null, undefined, { other: 'x' }]) {
      const out = spotifyAccountName(OPAQUE_ID, names);
      expect(out).toBe('');
      expect(OPAQUE_ID.includes(out) && out.length > 0).toBe(false);
    }
  });

  it('still shows an old-style username, which is a name somebody chose', () => {
    // This is the case the line was added for, and it is still worth showing
    // when no display name has been remembered yet.
    expect(spotifyAccountName('alex.example', {})).toBe('alex.example');
    expect(spotifyAccountName('alex.example', { 'alex.example': 'Alex E' })).toBe('Alex E');
  });

  it('shows nothing at all when there is no account', () => {
    expect(spotifyAccountName('', { x: 'y' })).toBe('');
    expect(spotifyAccountName(null, {})).toBe('');
    expect(spotifyAccountName(undefined, {})).toBe('');
  });
});

describe('spotifyAccountIdPrefix', () => {
  it('is the first six characters of an opaque id and an ellipsis', () => {
    expect(ID_PREFIX_LEN).toBe(6);
    expect(spotifyAccountIdPrefix(OPAQUE_ID)).toBe('qm4xvp\u2026');
    expect(spotifyAccountIdPrefix(OPAQUE_ID_LONG)).toBe('48qpzl\u2026');
    expect(spotifyAccountIdPrefix(`  ${OPAQUE_ID}  `)).toBe('qm4xvp\u2026');
  });

  it('is nothing for a name or no account', () => {
    for (const a of ['alex.example', 'Sam', 'bob', '', null, undefined]) {
      expect(spotifyAccountIdPrefix(a), String(a)).toBe('');
    }
  });
});

describe('spotifyAccountLabel', () => {
  const tr = (key, p) => `${key}|${JSON.stringify(p || {})}`;

  it('prints the known name, never the id start, when there is one', () => {
    expect(spotifyAccountLabel(OPAQUE_ID, { [OPAQUE_ID]: 'Alex' }, tr)).toBe('Alex');
    expect(spotifyAccountLabel('alex.example', {}, tr)).toBe('alex.example');
  });

  it('names an account without a known name by the start of its id (2026-12-16)', () => {
    // Spotify answers the name lookup with 429 for long stretches, so many
    // accounts have no name and a household could not tell its accounts apart.
    expect(spotifyAccountLabel(OPAQUE_ID, {}, tr)).toBe('spotify.accountIdPrefix|{"id":"qm4xvp\u2026"}');
    expect(spotifyAccountLabel(OPAQUE_ID_LONG, null, tr)).toBe('spotify.accountIdPrefix|{"id":"48qpzl\u2026"}');
  });

  it('reads "Account qm4xvp…" in English', () => {
    expect(en['spotify.accountIdPrefix']).toBe('Account {{id}}');
    expect(spotifyAccountLabel(OPAQUE_ID, {}, enT)).toBe('Account qm4xvp\u2026');
  });

  it('never puts more than six characters of the id on screen', () => {
    for (const names of [{}, null, undefined, { other: 'x' }]) {
      const out = spotifyAccountLabel(OPAQUE_ID, names);
      expect(out).not.toContain(OPAQUE_ID.slice(0, ID_PREFIX_LEN + 1));
      expect(out).toContain(OPAQUE_ID.slice(0, ID_PREFIX_LEN));
    }
  });

  it('prints nothing for no account', () => {
    expect(spotifyAccountLabel('', {}, tr)).toBe('');
    expect(spotifyAccountLabel(null, {}, tr)).toBe('');
  });
});

// The phone remote carries its own copy of this rule, because the speaker
// serves that page with no bundler (internal/webui/assets/index.html). It
// printed the raw account id in its Recently-played list for a day after the
// app stopped doing so (#1077). This runs the phone's copy against the
// original, so a change to one that misses the other fails here.
describe('phone remote copy of spotifyAccountName', () => {
  const here = dirname(fileURLToPath(import.meta.url));
  const page = readFileSync(join(here, '..', '..', '..', 'internal', 'webui', 'assets', 'index.html'), 'utf8');
  const extract = (name) => {
    const start = page.indexOf(`function ${name}(`);
    expect(start, `${name} missing from the phone page`).toBeGreaterThan(-1);
    const end = page.indexOf('\n}', start);
    return page.slice(start, end + 2);
  };
  // eslint-disable-next-line no-new-func
  const phoneName = new Function(`${extract('spotifyAccountName')}; return spotifyAccountName;`)();
  // eslint-disable-next-line no-new-func
  const phoneSlot = new Function(`${extract('spotifyPresetSlot')}; return spotifyPresetSlot;`)();

  const names = { [OPAQUE_ID]: 'Sam', 'sam.example': 'Sam E' };
  const cases = ['', null, undefined, OPAQUE_ID, OPAQUE_ID_LONG, 'sam.example', 'sam_e', 'Sam', '  ' + OPAQUE_ID + '  '];

  it('answers exactly like the app for every account shape', () => {
    for (const a of cases) {
      expect(phoneName(a, names), String(a)).toBe(spotifyAccountName(a, names));
      expect(phoneName(a, {}), String(a)).toBe(spotifyAccountName(a, {}));
      expect(phoneName(a, null), String(a)).toBe(spotifyAccountName(a, null));
    }
  });

  it('never prints an opaque id, named or not', () => {
    expect(phoneName(OPAQUE_ID_LONG, {})).toBe('');
    expect(phoneName(OPAQUE_ID, names)).toBe('Sam');
  });

  const phonePrefix = new Function(`${extract('spotifyAccountIdPrefix')}; return spotifyAccountIdPrefix;`)();
  const fmtSrc = extract('fmt');
  const phoneLabel = new Function('T', `${fmtSrc}; ${extract('spotifyAccountName')}; ${extract('spotifyAccountIdPrefix')}; ${extract('spotifyAccountLabel')}; return spotifyAccountLabel;`)({ spAcctId: 'Account {id}' });

  it('cuts an opaque id to the same start as the app', () => {
    for (const a of cases) {
      expect(phonePrefix(a), String(a)).toBe(spotifyAccountIdPrefix(a));
    }
  });

  it('labels an account like the app does', () => {
    for (const a of cases) {
      expect(phoneLabel(a, names), String(a)).toBe(spotifyAccountLabel(a, names, enT));
      expect(phoneLabel(a, {}), String(a)).toBe(spotifyAccountLabel(a, {}, enT));
    }
    expect(phoneLabel(OPAQUE_ID_LONG, {})).toBe('Account 48qpzl\u2026');
  });

  it('carries the label in every phone language', () => {
    const start = page.indexOf('var I18N8 = {');
    const end = page.indexOf('\n};', start);
    const lines = page.slice(start, end).split('\n').slice(1);
    expect(lines.length).toBeGreaterThan(10);
    for (const l of lines) expect(l, l.slice(0, 6)).toMatch(/spAcctId:"[^"]*\{id\}[^"]*"/);
  });

  it('finds the key a Spotify card can be replayed from, like the app', () => {
    const list = [
      { slot: 1, type: 'spotify', uri: 'spotify:playlist:abc' },
      { slot: 3, type: 'radio', stream_url: 'http://example/stream' },
      { slot: 5, type: 'spotify', uri: 'spotify:track:xyz' },
    ];
    expect(phoneSlot({ source: 'spotify', cardKey: 'spotify:playlist:abc' }, list)).toBe(1);
    expect(phoneSlot({ source: 'spotify', cardKey: 'spotify:track:xyz' }, list)).toBe(5);
    expect(phoneSlot({ source: 'spotify', cardKey: 'spotify:album:none' }, list)).toBe(0);
    expect(phoneSlot({ source: 'radio', cardKey: 'spotify:playlist:abc' }, list)).toBe(0);
    expect(phoneSlot({ source: 'spotify', cardKey: 'spotify:playlist:abc' }, null)).toBe(0);
  });
});
// Every place that labels an account on screen goes through the label, so an
// account without a known name reads "Account 316r7m…" everywhere and not
// blank in one place and labelled in another (2026-12-16). The blocked list
// keeps the name and the id start apart (spotifyrefused.js blockedName), so
// its keys can follow the id start.
describe('places that label a Spotify account', () => {
  const here = dirname(fileURLToPath(import.meta.url));
  const read = (...p) => readFileSync(join(here, ...p), 'utf8');

  it('use spotifyAccountLabel in the app', () => {
    for (const f of [['presetdetails.js'], ['views', 'recent.js'], ['views', 'spotifyui2model.js']]) {
      const src = read(...f);
      expect(src, f.join('/')).toContain('spotifyAccountLabel(');
      expect(src, f.join('/')).not.toContain('spotifyAccountName(');
    }
    expect(read('spotifyrefused.js')).toContain('spotifyAccountIdPrefix(id)');
  });

  it('use it on the phone page', () => {
    const page = read('..', '..', '..', 'internal', 'webui', 'assets', 'index.html');
    expect(page).toContain("spotifyAccountLabel(e.account, spotifyAccountNames)");
    expect(page).not.toContain("spotifyAccountName(e.account, spotifyAccountNames)");
  });
});

// Last in the file: the accounts noted here stay noted.
describe('two accounts whose ids start the same (#1587)', () => {
  it('get as much of the end of the id as tells them apart, the others none', () => {
    const [a, b, c] = ['twinsaaaaaaaaaaaaaaaax1k2', 'twinsaaaaaaaaaaaaaaaay9k2', 'twinsaaaaaaaaaaaaaaaaz4w7'];
    expect(spotifyAccountIdPrefix(a)).toBe('twinsa\u2026');
    noteSpotifyAccounts([a, a, OPAQUE_ID, 'twinsa', null]);
    expect(spotifyAccountIdPrefix(a)).toBe('twinsa\u2026');
    noteSpotifyAccounts([b, c]);
    expect([a, b, c].map(spotifyAccountIdPrefix)).toEqual(['twinsa\u20261k2', 'twinsa\u20269k2', 'twinsa\u2026w7']);
    expect(spotifyAccountIdPrefix(OPAQUE_ID)).toBe('qm4xvp\u2026');
  });
});
