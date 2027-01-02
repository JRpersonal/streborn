// The second row of six keys (#1110): a hardware key pressed twice quickly
// plays slot 6+n. The app shows that key as two key caps (discussion #3042), and only
// on a speaker whose agent reports presetRows "2"; every other speaker keeps the one row it
// always had.
import { describe, it, expect } from 'vitest';
import { readFileSync, readdirSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import {
  ROW_SIZE,
  boxMaxSlot,
  boxPresetRows,
  clampRow,
  copyRowsNote,
  keyCapsHTML,
  keyIn,
  keyLabel,
  keyNum,
  keyNumText,
  keyNumHTML,
  keyTextHTML,
  keyTextOnKey,
  keyWords,
  markRow2Seen,
  nowKeySlot,
  nowKeyTitle,
  presetsWithin,
  row2Seen,
  row2TipClosed,
  closeRow2Tip,
  rowCount,
  rowSlot,
  rowSlots,
  showNewMarker,
  slotKey,
  slotRow,
} from './presetrows.js';
import { offerPresetMove, presetConflictNote } from './presetmove.js';
import { isStrOriginLocation, activeSlotFromLocation } from './utils.js';

const dir = fileURLToPath(new URL('./i18n/bundles/', import.meta.url));
const langs = readdirSync(dir).filter((f) => f.endsWith('.json')).map((f) => f.replace('.json', ''));
const bundle = (l) => JSON.parse(readFileSync(new URL(`./i18n/bundles/${l}.json`, import.meta.url), 'utf8'));
const translator = (l = 'en') => {
  const b = bundle(l);
  return (key, vals) => String(b[key] || key).replace(/\{\{(\w+)\}\}/g, (_, k) => (vals && vals[k] != null ? String(vals[k]) : ''));
};

describe('row mapping', () => {
  it('puts key n pressed twice on slot 6+n', () => {
    expect(ROW_SIZE).toBe(6);
    expect(rowSlot(1, 1)).toBe(1);
    expect(rowSlot(2, 1)).toBe(7);
    expect(rowSlot(2, 6)).toBe(12);
    expect(rowSlots(1)).toEqual([1, 2, 3, 4, 5, 6]);
    expect(rowSlots(2)).toEqual([7, 8, 9, 10, 11, 12]);
  });

  it('reads the row and the hardware key back from a slot', () => {
    for (let s = 1; s <= 12; s++) {
      expect(rowSlot(slotRow(s), slotKey(s))).toBe(s);
    }
    expect(slotRow(6)).toBe(1);
    expect(slotRow(7)).toBe(2);
    expect(slotKey(9)).toBe(3);
  });
});

describe('labels', () => {
  const t = translator('en');
  const esc = (x) => String(x).replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');

  it('names a slot an agent reports as a string, and keeps the fallback without one', () => {
    expect(['1', '6', '7', '11', 12].map((x) => keyNumText(x, t))).toEqual(['1', '6', '1 (twice)', '5 (twice)', '6 (twice)']);
    expect([keyNumText('', t), keyNumText(undefined, t), keyNumText('?', t, '?'), keyNumText('', t, '?')]).toEqual(['', '', '?', '?']);
  });

  it('names a key on its own, and a key pressed twice by the press', () => {
    expect([1, 6, 7, 12].map((n) => keyLabel(n, t))).toEqual(['Key 1', 'Key 6', 'Key 1, twice', 'Key 6, twice']);
    expect(keyLabel(7, translator('de'))).toBe('Taste 1, zweimal');
    expect(keyLabel('11', translator('zh-Hans'))).toBe('预设键 5，按两次');
    expect(t('alarms.keyEmpty', { key: keyLabel(11, t) })).toBe('Key 5, twice (empty)');
  });

  it('puts the press in brackets inside a sentence', () => {
    expect(keyNum(3, t)).toBe(3);
    expect(keyNum('8', t)).toBe('2 (twice)');
    expect(keyIn(2, t)).toBe('Key 2');
    expect(keyIn(8, t)).toBe('Key 2 (twice)');
    expect(t('preset.savedToKey', { n: keyNum(8, t), name: 'WDR 5' })).toBe('Saved to key 2 (twice): WDR 5');
    const de = translator('de');
    expect(de('preset.savedToKey', { n: keyNum(8, de), name: 'WDR 5' })).toBe('Auf Taste 2 (zweimal) gespeichert: WDR 5');
  });

  it('draws one cap for a key and two for a key pressed twice, left to right in every language', () => {
    expect(keyCapsHTML(3)).toBe('<span class="kcaps" dir="ltr" aria-hidden="true"><span>3</span></span>');
    expect(keyCapsHTML(9)).toBe('<span class="kcaps" dir="ltr" aria-hidden="true"><span>3</span><span>3</span></span>');
  });

  it('spells the press out in the tooltip of the caps and for a screen reader', () => {
    expect(keyNumHTML(2, t, esc)).toBe(`<span class="key-caps" title="Key 2">${keyCapsHTML(2)}</span><span class="visually-hidden">Key 2</span>`);
    expect(keyNumHTML(9, t, esc)).toBe(`<span class="key-caps" title="Key 3, press twice">${keyCapsHTML(9)}</span><span class="visually-hidden">Key 3, press twice</span>`);
    expect(keyWords(9, translator('de'))).toBe('Taste 3, zweimal drücken');
  });

  it('shows the caps in a sentence about a key pressed twice, and leaves the rest escaped text', () => {
    const line = (slot, name) => keyTextHTML(t('ui2.speakers.keyEditor.hintReplace', { n: keyNum(slot, t), current: name }), slot, t, esc);
    expect(line(3, 'A & B')).toBe('Key 3 holds A &amp; B. What you save to it replaces that.');
    expect(line(9, '<b>')).toBe(`Key ${keyCapsHTML(9)}<span class="visually-hidden">3 (twice)</span> holds &lt;b&gt;. What you save to it replaces that.`);
    // Another key in the sentence keeps its words.
    expect(keyTextHTML('key 2 (twice), key 3 (twice)', 8, t, esc)).toContain(', key 3 (twice)');
  });

  it('does not repeat the press on the key itself', () => {
    const on = (slot) => keyTextOnKey(t('ui2.radio.saved', { n: keyNum(slot, t), speaker: 'Kitchen' }), slot, t);
    expect(on(3)).toBe('On key 3 of Kitchen.');
    expect(on(9)).toBe('On key 3 of Kitchen.');
    expect(keyTextOnKey('', 9, t)).toBe('');
  });

  it('leaves the message of an older speaker that still says 11 as it is', () => {
    const old = 'This station is already on key 11.';
    for (const slot of [1, 7, 11]) {
      expect(keyTextOnKey(old, slot, t)).toBe(old);
      expect(keyTextHTML(old, slot, t, esc)).toBe(old);
    }
  });

  it('names the playing key on the now-playing line, either row, only for an STR key', () => {
    expect([2, 7, null, 13, 0].map(nowKeySlot)).toEqual([2, 7, 0, 0, 0]);
    expect(nowKeyTitle(2, t)).toBe('Playing from key 2 on the speaker');
    expect(nowKeyTitle(8, t)).toBe('Playing from key 2 on the speaker, pressed twice');
    expect(nowKeyTitle(13, t)).toBe('');
  });

  it('names the first bank by its keys and the second by the press, with both in words behind it', () => {
    const de = translator('de');
    expect(de('preset.row2.tabOnce')).toBe('1-6');
    expect(de('preset.row2.tabTwice')).toBe('2× drücken');
    expect(de('preset.row2.tabTwiceName', { speaker: 'Küche' })).toBe('Tasten 1 bis 6 auf Küche, zweimal gedrückt');
  });

  // #3042: no text calls a key 7 to 12, 11 to 66, "1 ×2" or "2×" any more, in
  // any language.
  it('has no old name of a key pressed twice in any bundle', () => {
    const num = (n) => new RegExp(`(?<![\\d.])${n}(?!\\d)`);
    for (const l of langs) {
      const b = bundle(l);
      expect(b['preset.row2.tabTwice'], l).toMatch(/2×|2回|两次|兩下|مرتين/);
      for (const [k, v] of Object.entries(b)) {
        // The tab names the press, not a key.
        if (k !== 'preset.row2.tabTwice') expect(String(v), `${l} ${k}`).not.toMatch(/[12]\s?×|×\s?2|(?<![\dA-Za-z])2x(?![\dA-Za-z])/i);
        if (/^preset\.|^presets\.|spotify|sticker|key/i.test(k)) {
          expect(num(7).test(v) && num(12).test(v), `${l} ${k} names keys 7 to 12: ${v}`).toBe(false);
          expect(num('(?:11|22|66)').test(v), `${l} ${k} names keys 11 to 66: ${v}`).toBe(false);
        }
      }
    }
  });

  // The number may come with brackets behind it, so nothing may be glued to it:
  // no ordinal point ("2. tuş"), no ending, and no second pair of brackets.
  it('leaves the key number of every sentence free of endings, in any bundle', () => {
    const en = bundle('en');
    const keyed = Object.keys(en).filter((k) => /\b[Kk]eys? \{\{(n|slot|key|keys|a|b|from)\}\}/.test(en[k]) && !/\.wh[A-Z]/.test(k));
    expect(keyed.length).toBeGreaterThan(40);
    for (const l of langs) {
      const b = bundle(l);
      for (const k of keyed) {
        expect(b[k], `${l} ${k}`).not.toMatch(/\{\{(n|slot|key|keys|a|b|from)\}\}(\.\s?\p{Ll}|['’-]?[\p{Script=Latin}\p{Script=Cyrillic}])/u);
        expect(b[k], `${l} ${k}`).not.toMatch(/[(（][^)）]*\{\{(n|slot|key|keys)\}\}[^(（]*[)）]/);
      }
    }
  });

  it('is translated in every bundle, with the same placeholders and no dashes', () => {
    const en = bundle('en');
    const keys = Object.keys(en).filter((k) => k.startsWith('preset.row2.')
      || /^settingsView\.copyPresets(HelpAll|Row1Only|Row1OnlyList)$/.test(k)
      || k === 'presets.transferReplacesBoth');
    expect(keys.length).toBe(21);
    const ph = (s) => (String(s).match(/\{\{\s*\w+\s*\}\}/g) || []).sort().join('|');
    for (const l of langs) {
      const b = bundle(l);
      for (const k of keys) {
        expect(b[k], `${l} ${k}`).toBeTruthy();
        expect(ph(b[k]), `${l} ${k}`).toBe(ph(en[k]));
        expect(b[k], `${l} ${k}`).not.toMatch(/[–—]| - /);
        if (l !== 'en' && k !== 'preset.row2.tabOnce') {
          expect(b[k], `${l} ${k} is still English`).not.toBe(en[k]);
        }
      }
    }
  });
});

describe('capability gate', () => {
  it('offers row 2 only when the agent reports presetRows "2"', () => {
    expect(boxPresetRows({ kind: 'str', presetRows: '2' })).toBe(2);
    expect(boxPresetRows({ kind: 'str' })).toBe(1);
    expect(boxPresetRows({ kind: 'str', presetRows: '1' })).toBe(1);
    expect(boxPresetRows(null)).toBe(1);
    expect(boxPresetRows({ kind: 'stock', presetRows: '2' })).toBe(1);
    expect(boxMaxSlot({ kind: 'str', presetRows: '2' })).toBe(12);
    expect(boxMaxSlot({ kind: 'str' })).toBe(6);
  });

  it('trusts a store that already holds a row-2 key', () => {
    expect(boxPresetRows({ kind: 'str' }, [{ slot: 9, name: 'X' }])).toBe(2);
    expect(boxPresetRows({ kind: 'str' }, [{ slot: 3, name: 'X' }])).toBe(1);
  });

  it('falls back to row 1 on a speaker without row 2', () => {
    expect(clampRow(2, 1)).toBe(1);
    expect(clampRow(2, 2)).toBe(2);
    expect(clampRow(undefined, 2)).toBe(1);
  });
});

describe('counts and the New marker', () => {
  const presets = [{ slot: 1, name: 'A' }, { slot: 7, name: 'B' }, { slot: 11, name: 'C' }, { slot: 8, name: '' }];
  it('counts the occupied keys of a row', () => {
    expect(rowCount(presets, 1)).toBe(1);
    expect(rowCount(presets, 2)).toBe(2);
    expect(rowCount([], 2)).toBe(0);
  });

  it('shows "New" only while row 2 is empty, supported and never opened', () => {
    expect(showNewMarker(2, 0, false)).toBe(true);
    expect(showNewMarker(2, 0, true)).toBe(false);
    expect(showNewMarker(2, 1, false)).toBe(false);
    expect(showNewMarker(1, 0, false)).toBe(false);
  });

  it('remembers the first visit and survives storage that throws', () => {
    const mem = new Map();
    const storage = { getItem: (k) => mem.get(k) ?? null, setItem: (k, v) => mem.set(k, v) };
    expect(row2Seen(storage)).toBe(false);
    markRow2Seen(storage);
    expect(row2Seen(storage)).toBe(true);
    const broken = { getItem: () => { throw new Error('blocked'); }, setItem: () => { throw new Error('blocked'); } };
    expect(row2Seen(broken)).toBe(false);
    expect(() => markRow2Seen(broken)).not.toThrow();
  });

  it('keeps the closed tip closed and survives storage that throws', () => {
    const mem = new Map();
    const storage = { getItem: (k) => mem.get(k) ?? null, setItem: (k, v) => mem.set(k, v) };
    expect(row2TipClosed(storage)).toBe(false);
    closeRow2Tip(storage);
    expect(row2TipClosed(storage)).toBe(true);
    // Who closed the tip about "11" sees the one about the two caps once.
    expect(row2TipClosed({ getItem: (k) => (k === 'str.presetRow2TipClosed.11' ? '1' : null) })).toBe(false);
    const broken = { getItem: () => { throw new Error('blocked'); }, setItem: () => { throw new Error('blocked'); } };
    expect(row2TipClosed(broken)).toBe(false);
    expect(() => closeRow2Tip(broken)).not.toThrow();
  });
});

describe('copying to other speakers', () => {
  const src = [{ slot: 1, name: 'A' }, { slot: 7, name: 'B' }, { slot: 13, name: 'never' }, { slot: 2, name: '' }];
  it('keeps both rows for a target with two rows and row 1 for one without', () => {
    expect(presetsWithin(src, 2).map((p) => p.slot)).toEqual([1, 7]);
    expect(presetsWithin(src, 1).map((p) => p.slot)).toEqual([1]);
  });

  it('says when the keys pressed twice stayed behind', () => {
    expect(copyRowsNote(src, { kind: 'str', presetRows: '2' })).toBe('both');
    expect(copyRowsNote(src, { kind: 'str' })).toBe('row1Only');
    expect(copyRowsNote([{ slot: 1, name: 'A' }], { kind: 'str' })).toBe('');
  });
});

describe('the move offer across rows', () => {
  const t = translator('en');
  it('names a row-2 key the way the grid does', () => {
    expect(presetConflictNote({ slot: 9, name: 'WDR 5' }, t)).toBe('"WDR 5" is already on key 3 (twice). Start the one you want on the speaker first, then save it.');
  });

  it('moves a station from row 1 to row 2', async () => {
    const calls = { confirms: [], moves: [], toasts: [] };
    const moved = await offerPresetMove({
      conflict: { slot: 2, name: 'WDR 5' },
      toSlot: 8,
      t,
      confirm: (title, body, opts) => { calls.confirms.push(opts.confirmLabel); return Promise.resolve(true); },
      move: (from, to) => { calls.moves.push([from, to]); return Promise.resolve(); },
      toast: (m) => calls.toasts.push(m),
      fail: () => {},
      done: () => Promise.resolve(),
    });
    expect(moved).toBe(true);
    expect(calls.moves).toEqual([[2, 8]]);
    expect(calls.confirms[0]).toBe('Move it to key 2 (twice)');
    expect(calls.toasts[0]).toBe('Now on key 2 (twice). Key 2 is free again.');
  });
});

describe('locations of row-2 keys', () => {
  it('reads slots 7 to 12 from the proxy forms', () => {
    expect(activeSlotFromLocation('http://127.0.0.1:8888/stream/9')).toBe(9);
    expect(activeSlotFromLocation('http://127.0.0.1:8888/spotify/stream-12.ogg')).toBe(12);
    expect(isStrOriginLocation('http://127.0.0.1:8888/stream/12')).toBe(true);
    expect(isStrOriginLocation('http://127.0.0.1:8888/spotify/stream-10.ogg')).toBe(true);
    expect(isStrOriginLocation('http://127.0.0.1:8888/stream/13')).toBe(false);
  });
});
