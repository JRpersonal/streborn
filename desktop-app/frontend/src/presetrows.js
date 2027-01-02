// presetrows.js: the second row of six keys (#1110).
//
// A speaker whose agent reports presetRows "2" in /api/agent/version keeps
// twelve keys: slots 1 to 6 are the hardware keys pressed once, slots 7 to 12
// are the same keys pressed twice quickly (slot 6+n is key n pressed twice).
// On screen a key is a small key cap with its number, a row-2 key two of them
// side by side: [3] and [3][3] (keyCapsHTML). In words it is "Key 3" and
// "Key 3, twice" (keyLabel, keyNum, discussion #3042).
// An older agent reports nothing and keeps exactly the one row it always had.
//
// Pure (no DOM, no api.js), so the mapping and the gate are unit-tested.

export const ROW_SIZE = 6;

// boxPresetRows is how many rows of keys the speaker offers: 2 when its agent
// says so, 1 for everything else (an older agent, a stock speaker, no speaker).
// presets is the store the app just read: a store that already holds a row-2
// key proves the agent keeps them, even before discovery has re-read the
// version (right after an update to a supporting agent).
export function boxPresetRows(box, presets) {
  if (!box || box.kind === 'stock') return 1;
  if (String(box.presetRows || '') === '2') return 2;
  if (Array.isArray(presets) && presets.some((p) => p && p.slot > ROW_SIZE && p.slot <= 2 * ROW_SIZE)) return 2;
  return 1;
}

// boxMaxSlot is the highest slot the speaker accepts.
export function boxMaxSlot(box, presets) {
  return boxPresetRows(box, presets) * ROW_SIZE;
}

// slotRow is 1 for slots 1..6 and 2 for 7..12.
export function slotRow(slot) {
  return Number(slot) > ROW_SIZE ? 2 : 1;
}

// slotKey is the hardware key a slot sits on, 1..6 for either row.
export function slotKey(slot) {
  const n = Number(slot);
  return n > ROW_SIZE ? n - ROW_SIZE : n;
}

// rowSlot is the slot of hardware key `key` (1..6) in row `row` (1|2).
export function rowSlot(row, key) {
  return (row === 2 ? ROW_SIZE : 0) + Number(key);
}

// rowSlots lists the six slots of a row.
export function rowSlots(row) {
  const out = [];
  for (let k = 1; k <= ROW_SIZE; k++) out.push(rowSlot(row, k));
  return out;
}

// keyNum is what stands for {{n}} in a sentence that says "key {{n}}": 3 for
// key 3, "3 (twice)" for key 3 pressed twice. In brackets, because a sentence
// goes on after it ("Saved to key 3, twice" reads as saved twice) and because
// brackets need no case or agreement in any language. Where the name stands
// alone it is keyLabel, and where there is room for markup keyCapsHTML. Slot
// numbers stay 1..12 in the API and in files.
export function keyNum(slot, t) {
  return slotRow(slot) === 2 ? t('preset.row2.num', { n: slotKey(slot) }) : Number(slot);
}

// keyNumText is keyNum for a slot as an agent reports it, a string that may be
// empty or missing; fallback is what stands there then.
export function keyNumText(slot, t, fallback = '') {
  const n = Number(slot);
  return Number.isInteger(n) && n > 0 ? String(keyNum(n, t)) : fallback;
}

// keyLabel is the name of a key on its own, in a drop-down, a list or before a
// colon: "Key 1", or "Key 1, twice".
export function keyLabel(slot, t) {
  return t(slotRow(slot) === 2 ? 'preset.row2.key' : 'preset.key', { n: slotKey(slot) });
}

// keyIn is that name inside a sentence: "Key 1", or "Key 1 (twice)".
export function keyIn(slot, t) {
  return t('preset.key', { n: keyNum(slot, t) });
}

// keyWords is the tooltip of a key's caps and what a screen reader says for
// them: "Key 1", or "Key 1, press twice".
export function keyWords(slot, t) {
  return slotRow(slot) === 2 ? t('preset.row2.keyPress', { n: slotKey(slot) }) : keyLabel(slot, t);
}

// keyCapsHTML draws a key as the speaker's display does: one small flat key cap
// with its number, two of them close together for a key pressed twice. The one
// shape of a key everywhere in the app (.kcaps in style.css, no variants); the
// phone page has the same. It is a picture: the words go beside it.
export function keyCapsHTML(slot) {
  const cap = `<span>${slotKey(slot)}</span>`;
  return `<span class="kcaps" dir="ltr" aria-hidden="true">${slotRow(slot) === 2 ? cap + cap : cap}</span>`;
}

// keyNumHTML is the number of a key tile, key button or list row as markup: the
// caps, with the press in words as their tooltip and for assistive technology
// (keyWords). esc escapes text for HTML.
export function keyNumHTML(slot, t, esc) {
  const words = esc(keyWords(slot, t));
  return `<span class="key-caps" title="${words}">${keyCapsHTML(slot)}</span><span class="visually-hidden">${words}</span>`;
}

// keyInHTML is keyNum for a sentence written as markup: a key pressed twice
// shows its caps, so "twice" is not repeated in every line about that key, and
// a screen reader still hears it.
export function keyInHTML(slot, t, esc) {
  const num = esc(String(keyNum(slot, t)));
  return slotRow(slot) === 2 ? `${keyCapsHTML(slot)}<span class="visually-hidden">${num}</span>` : num;
}

// keyTextHTML is a finished sentence about the key on slot as markup, with
// keyInHTML where the sentence names that key.
export function keyTextHTML(text, slot, t, esc) {
  const html = esc(String(text || ''));
  return slotRow(slot) === 2 ? html.split(esc(keyNum(slot, t))).join(keyInHTML(slot, t, esc)) : html;
}

// keyTextOnKey is that sentence for the status line inside the key's own tile,
// whose caps already say which key it is: just the number there.
export function keyTextOnKey(text, slot, t) {
  const s = String(text || '');
  return slotRow(slot) === 2 ? s.split(keyNum(slot, t)).join(String(slotKey(slot))) : s;
}

// nowKeySlot is the key the now-playing line names, 0 when no key of the store
// plays.
export function nowKeySlot(activeSlot) {
  const n = Number(activeSlot);
  return Number.isInteger(n) && n >= 1 && n <= 2 * ROW_SIZE ? n : 0;
}

// nowKeyTitle is the tooltip of those caps in plain words: "Playing from key 2
// on the speaker", for the second row "..., pressed twice". '' when no key of
// the store plays.
export function nowKeyTitle(activeSlot, t) {
  const n = nowKeySlot(activeSlot);
  return n ? t(slotRow(n) === 2 ? 'preset.row2.nowKeyTitle' : 'preset.nowKeyTitle', { n: slotKey(n) }) : '';
}

// rowCountTitle is the tooltip of the count on the "Press 2×" tab: how many keys
// have something saved for a double press. Two keys, one for a single key
// and one for the rest (the bundles' .one / .many pattern).
export function rowCountTitle(count, t) {
  const n = Number(count) || 0;
  if (n < 1) return '';
  return n === 1 ? t('preset.row2.countTitle.one') : t('preset.row2.countTitle.many', { n });
}

// rowCount is how many keys of a row hold something.
export function rowCount(presets, row) {
  const slots = new Set(rowSlots(row));
  return (presets || []).filter((p) => p && slots.has(p.slot) && p.name).length;
}

// clampRow keeps a remembered row choice valid for a speaker: row 2 only where
// the speaker has one.
export function clampRow(row, rows) {
  return row === 2 && rows >= 2 ? 2 : 1;
}

// presetsWithin keeps the presets a speaker with `rows` rows can hold, named
// and on a valid slot. The copy and the restore send nothing else.
export function presetsWithin(presets, rows) {
  const max = (rows >= 2 ? 2 : 1) * ROW_SIZE;
  return (presets || []).filter((p) => p && p.slot >= 1 && p.slot <= max && p.name);
}

// copyRowsNote tells the copy result what happened to row 2. 'both' when the
// target keeps both rows, 'row1Only' when the source has row-2 keys the target
// cannot take (so the result has to say they stayed behind), '' otherwise.
export function copyRowsNote(sourcePresets, targetBox) {
  const hasRow2 = (sourcePresets || []).some((p) => p && p.slot > ROW_SIZE && p.slot <= 2 * ROW_SIZE && p.name);
  if (!hasRow2) return '';
  return boxPresetRows(targetBox) >= 2 ? 'both' : 'row1Only';
}

// SEEN_KEY remembers that the user opened the "Press 2×" tab once, so the "New"
// marker stops showing. Per app, not per speaker.
const SEEN_KEY = 'str.presetRow2Seen';

export function row2Seen(storage) {
  try {
    const s = storage === undefined ? globalThis.localStorage : storage;
    return !!(s && s.getItem(SEEN_KEY) === '1');
  } catch {
    return false;
  }
}

export function markRow2Seen(storage) {
  try {
    const s = storage === undefined ? globalThis.localStorage : storage;
    if (s) s.setItem(SEEN_KEY, '1');
  } catch { /* private window or blocked storage: the marker just stays */ }
}

// TIP_KEY remembers that the user closed the tip on how the keys pressed twice
// work on the speaker itself. Per app, for good. The name changes with the look
// of the keys: who closed the tip about "11" has not read yet what two key caps
// mean.
const TIP_KEY = 'str.presetRow2TipClosed.caps';

export function row2TipClosed(storage) {
  try {
    const s = storage === undefined ? globalThis.localStorage : storage;
    return !!(s && s.getItem(TIP_KEY) === '1');
  } catch {
    return false;
  }
}

export function closeRow2Tip(storage) {
  try {
    const s = storage === undefined ? globalThis.localStorage : storage;
    if (s) s.setItem(TIP_KEY, '1');
  } catch { /* blocked storage: the tip comes back with the next start */ }
}

// showNewMarker: the "Press 2×" tab wears "New" while the speaker supports row 2,
// nothing is on it yet, and the user has never opened it.
export function showNewMarker(rows, row2Count, seen) {
  return rows >= 2 && row2Count === 0 && !seen;
}
