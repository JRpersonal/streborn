// keyshare/model.js: the overview rows, the choice of target keys (one per
// speaker, whole columns), the Spotify login warning and the review and
// result wording, plus every keyShare string in every bundle.
import { describe, it, expect } from 'vitest';
import { readdirSync, readFileSync } from 'node:fs';
import {
  ROW_OFFLINE, ROW_OK, ROW_SOURCE, ROW_STOCK, ROW_UNREADABLE, columnChosen, keyShareKeys, moveTarget, resultLine,
  reviewLine, serviceNote, shareRows, spotifyLoginMissing, targets, toggleCell, toggleColumn, writesSomething,
} from './model.js';
import en from '../i18n/bundles/en.json';

const t = (k, v = {}) => `${k}${Object.keys(v).length ? JSON.stringify(v) : ''}`;

const radio = (slot, name) => ({ slot, name, type: 'radio', stream_url: `http://x/${name}` });
const BOXES = [
  { host: 'a', port: 8888, friendlyName: 'Living Room', model: 'SoundTouch 20' },
  { host: 'b', port: 17008, friendlyName: 'Bedroom', model: 'SoundTouch 10', presetRows: '2' },
  { host: 'c', port: 8888, friendlyName: 'Office', offline: true },
  { host: 'd', port: 8090, friendlyName: 'Kitchen', kind: 'stock' },
  { host: 'e', port: 8888, friendlyName: 'Hall' },
  { host: 'f', port: 8888, friendlyName: 'Garden' },
];
const ANSWERS = { a: [radio(1, 'BBC'), radio(2, 'FIP')], b: [radio(3, 'NPR'), radio(8, 'KEXP')], e: [], f: new Error('x') };

describe('shareRows', () => {
  const rows = shareRows(BOXES, ANSWERS, 'b');

  it('puts the source first and marks every row that cannot take a key', () => {
    expect(rows.map((r) => [r.host, r.state])).toEqual([
      ['b', ROW_SOURCE], ['a', ROW_OK], ['c', ROW_OFFLINE], ['d', ROW_STOCK], ['e', ROW_OK], ['f', ROW_UNREADABLE],
    ]);
  });

  it('gives a speaker with the keys pressed twice twelve cells, every other one six', () => {
    expect(rows[0].keys.map((k) => k.slot)).toEqual([1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12]);
    expect(rows[1].keys).toHaveLength(6);
    expect(rows[1].keys[0]).toMatchObject({ slot: 1, name: 'BBC' });
    expect(rows[1].keys[2]).toMatchObject({ slot: 3, empty: true });
    expect(rows[0].keys[7]).toMatchObject({ slot: 8, name: 'KEXP' });
    expect(rows[1].name).toBe('Living Room');
  });
});

describe('the choice of target keys', () => {
  const moving = shareRows([{ host: 'src', friendlyName: 'Bath' }, ...BOXES], { ...ANSWERS, src: [radio(4, 'WDR'), radio(2, 'SWR')] }, 'src', undefined, 4);
  const rows = shareRows(BOXES, ANSWERS, 'b');

  it('takes one key per speaker: another key in the row moves the choice', () => {
    let sel = toggleCell(new Map(), rows, 'a', 2);
    sel = toggleCell(sel, rows, 'e', 5);
    sel = toggleCell(sel, rows, 'a', 4);
    expect([...sel]).toEqual([['a', 4], ['e', 5]]);
    sel = toggleCell(sel, rows, 'a', 4);
    expect([...sel]).toEqual([['e', 5]]);
  });

  it('never takes the key itself, or a key on an offline, a Bose or an unreadable speaker, or a key it lacks', () => {
    let sel = new Map();
    for (const [h, s] of [['c', 1], ['d', 1], ['f', 1], ['a', 8]]) sel = toggleCell(sel, rows, h, s);
    expect(sel.size).toBe(0);
    expect(toggleCell(sel, moving, 'src', 4).size).toBe(0);
  });

  it('another key on the own speaker is a move, never part of a column or of the copies', () => {
    let sel = toggleCell(new Map(), moving, 'src', 2);
    expect(moveTarget(sel, moving)).toMatchObject({ host: 'src', slot: 2 });
    expect(targets(sel, moving)).toEqual([]);
    sel = toggleColumn(sel, moving, 3);
    expect(sel.get('src')).toBe(2);
    expect(targets(sel, moving).map((x) => x.host)).toEqual(['a', 'b', 'e']);
    expect(moveTarget(new Map(), moving)).toBe(null);
  });

  it('a column takes that key on every speaker that has it, and a full column lets go', () => {
    let sel = toggleCell(new Map(), rows, 'a', 1);
    sel = toggleColumn(sel, rows, 3);
    expect([...sel]).toEqual([['a', 3], ['e', 3]]);
    expect(columnChosen(sel, rows, 3)).toBe(true);
    sel = toggleColumn(sel, rows, 3);
    expect(sel.size).toBe(0);
    expect(columnChosen(sel, rows, 8)).toBe(false);
  });

  it('lists the targets in the overview order with port and name', () => {
    const sel = new Map([['e', 2], ['a', 6]]);
    expect(targets(sel, rows)).toEqual([
      { host: 'a', port: 8888, slot: 6, name: 'Living Room' },
      { host: 'e', port: 8888, slot: 2, name: 'Hall' },
    ]);
  });
});

describe('spotifyLoginMissing', () => {
  const key = { type: 'spotify', uri: 'spotify:playlist:1', account: 'Anna' };
  it('is fine when the source or the target keeps the key account', () => {
    expect(spotifyLoginMissing(key, 'anna', '')).toBe(false);
    expect(spotifyLoginMissing(key, 'bob', 'ANNA')).toBe(false);
  });
  it('warns when neither does', () => {
    expect(spotifyLoginMissing(key, 'bob', '')).toBe(true);
  });
  it('a key without an account lacks a login only when no speaker keeps one', () => {
    const bare = { ...key, account: '' };
    expect(spotifyLoginMissing(bare, '', '')).toBe(true);
    expect(spotifyLoginMissing(bare, 'bob', '')).toBe(false);
  });
  it('never warns on an unknown answer or a key that is not Spotify', () => {
    expect(spotifyLoginMissing(key, null, '')).toBe(false);
    expect(spotifyLoginMissing(radio(1, 'x'), '', '')).toBe(false);
  });
});

describe('the review and the results', () => {
  it('uses the copy review wording per action and says when a target could not be checked', () => {
    expect(reviewLine({ slot: 2, name: 'FIP', action: 'replace', replaces: 'NPR' }, t))
      .toEqual({ text: 'ui2.keyReview.replace{"key":"preset.key{\\"n\\":2}","name":"FIP","old":"NPR","n":""}', kind: 'replace' });
    expect(reviewLine({ slot: 1, action: 'onOtherKey', onSlot: 4 }, t).kind).toBe('skip');
    expect(reviewLine({ slot: 1, error: 'timeout' }, t)).toEqual({ text: 'ui2.keyReview.unchecked{"reason":"timeout"}', kind: 'unknown' });
  });

  it('has something to share only when a key changes or could not be checked', () => {
    expect(writesSomething([{ action: 'same' }, { action: 'onOtherKey' }])).toBe(false);
    expect(writesSomething([{ action: 'same' }, { action: 'copy' }])).toBe(true);
    expect(writesSomething([{ error: 'x' }])).toBe(true);
  });

  it('says per target what it answered', () => {
    const tg = { name: 'Hall', slot: 5 };
    expect(resultLine(tg, { copied: [5] }, null, t).kind).toBe('ok');
    expect(resultLine(tg, { same: [5] }, null, t).text).toContain('presets.keyCopySame');
    expect(resultLine(tg, { skipped: [{ slot: 5, name: 'FIP', onSlot: 2 }] }, null, t).text).toContain('presets.keyCopyOnOtherKey');
    expect(resultLine(tg, { skipped: [{ slot: 5, reason: 'no' }] }, null, t).kind).toBe('error');
    expect(resultLine(tg, { notKept: [5] }, null, t).kind).toBe('skip');
    expect(resultLine(tg, null, 'gone', t)).toEqual({ text: 'presets.keyCopyFailed{"target":"Hall","reason":"gone"}', kind: 'error' });
  });

  it('names the service a native key needs, and nothing for a station', () => {
    expect(serviceNote({ type: 'native', native: { source: 'DEEZER' } }, t)).toBe('keyShare.serviceNote{"service":"Deezer"}');
    expect(serviceNote(radio(1, 'x'), t)).toBe('');
  });
});

describe('the keyShare strings', () => {
  const dir = new URL('../i18n/bundles/', import.meta.url);
  const files = readdirSync(dir).filter((f) => f.endsWith('.json'));

  it('are in every bundle, with the placeholders of the English text', () => {
    const holes = (s) => [...String(s).matchAll(/\{\{(\w+)\}\}/g)].map((m) => m[1]).sort();
    expect(files.length).toBe(20);
    for (const f of files) {
      const b = JSON.parse(readFileSync(new URL(f, dir), 'utf8'));
      for (const k of keyShareKeys()) {
        expect(b[k], `${f} ${k}`).toBeTruthy();
        expect(holes(b[k]), `${f} ${k}`).toEqual(holes(en[k]));
      }
    }
  });

  it('use no dash as punctuation in English and German', () => {
    const de = JSON.parse(readFileSync(new URL('de.json', dir), 'utf8'));
    for (const k of keyShareKeys()) {
      expect(en[k]).not.toMatch(/ - |–|—/);
      expect(de[k]).not.toMatch(/ - |–|—/);
    }
  });
});
