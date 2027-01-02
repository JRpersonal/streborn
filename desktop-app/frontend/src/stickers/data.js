// stickers/data.js: what goes on a speaker's sticker, read from its presets,
// and what this computer remembers about the stickers.
//
// No api.js and no DOM here: turning presets into keys, the fingerprint of a
// key assignment and the storage are unit-tested as they are. Reading the
// speakers is in collect.js.

import { extractHost, logoHostsFor } from '../logos.js';
import { ROW_SIZE, boxPresetRows } from '../presetrows.js';
import { stickerKind } from './layout.js';
import { appArtFromBoxArt, presetOwnArt } from '../utils.js';

// speakerId names a speaker in what is remembered: its device ID, or its
// address for a record that has none.
export function speakerId(box) {
  return String((box && (box.deviceID || box.host)) || '');
}

// presetKind: a key that plays a list of tracks (a Spotify playlist or album,
// a music-library album or folder) gets the list symbol, everything else is a
// station.
export function presetKind(p) {
  return p && (p.type === 'spotify' || p.type === 'queue') ? 'playlist' : 'station';
}

// stickerKeys turns a speaker's presets into the six keys of its sticker.
// Slots 1 to 6 are the keys pressed once; slot 6+n is key n pressed twice and
// only counts on a speaker that keeps the second row (presetrows.js). Every
// key is there, also an empty one: it still shows its number.
export function stickerKeys(box, presets) {
  const list = Array.isArray(presets) ? presets : [];
  const named = (slot) => list.find((p) => p && p.slot === slot && p.name) || null;
  const twoRows = boxPresetRows(box, list) >= 2;
  const keys = [];
  for (let n = 1; n <= ROW_SIZE; n++) {
    const once = named(n);
    const twice = twoRows ? named(ROW_SIZE + n) : null;
    keys.push({
      n,
      name: once ? String(once.name) : '',
      kind: once ? presetKind(once) : 'station',
      logo: null,
      logoRef: once ? logoRef(once) : '',
      preset: once,
      twice: twice ? { name: String(twice.name), kind: presetKind(twice) } : null,
    });
  }
  return keys;
}

// logoRequest is where a key's picture can come from, in the terms the
// resolvers take. It follows the preset tile (views/music/presettiles.js): the
// art the key carries, unwrapped from the speaker's own art proxy, and for a
// station the hosts its logo can be looked up by.
//   inline  a data: URI the key already carries, usable as it is
//   direct  the first real image address
//   lookup  { fav, brand, hosts, allowHomepage } for ResolveStationLogo (a
//           sticker shows a key, so the homepage may be asked), null for a Spotify
//           key (its cover is the only candidate, as on the tile)
export function logoRequest(p) {
  if (!p) return { inline: '', direct: '', lookup: null };
  const spotify = p.type === 'spotify';
  const cands = appArtFromBoxArt(spotify ? p.art : presetOwnArt(p)).split('|').map((c) => c.trim()).filter(Boolean);
  const inline = cands.find((c) => /^data:image\//i.test(c)) || '';
  const direct = cands.find((c) => /^https?:\/\//i.test(c) && !c.startsWith('https://icons.duckduckgo.com/')) || '';
  if (spotify) return { inline, direct, lookup: null };
  const station = { homepage: p.homepage || '', url: p.stream_url || '', url_resolved: p.stream_url || '' };
  return { inline, direct, lookup: { fav: direct, brand: extractHost(station.homepage), hosts: logoHostsFor(station), allowHomepage: true } };
}

// logoRef names where a key's picture comes from (logoRequest), as a short
// string, without asking anyone: '' when there is nothing to look up, and the
// tile then is the list symbol or the letter for sure. Two keys with the same
// reference get the same picture from the same lookup.
export function logoRef(p) {
  const r = logoRequest(p);
  if (!r.inline && !r.direct && !r.lookup) return '';
  const text = JSON.stringify([r.inline, r.direct, r.lookup]);
  return `${text.length}:${fnv1a(text)}`;
}

// keysFingerprint is the key assignment as one short string: equal for two
// readings that would print the same names on the same keys. Logos and the
// housing colour are not part of it.
export function keysFingerprint(keys) {
  return fnv1a(JSON.stringify((keys || []).map((k) => [k.n, k.name, k.kind, k.twice ? k.twice.name : '', k.twice ? k.twice.kind : ''])));
}

// fnv1a: FNV-1a, 32 bit, as 8 hex digits: a fingerprint to compare, not a
// secret.
function fnv1a(text) {
  let h = 0x811c9dc5;
  for (let i = 0; i < text.length; i++) {
    h ^= text.charCodeAt(i);
    h = Math.imul(h, 0x01000193);
  }
  return (h >>> 0).toString(16).padStart(8, '0');
}

// keyLook is what one key's cell shows on the printed sticker, as plain data
// that can be kept and compared: [name, tile, pressed-twice name, pressed-twice
// symbol]. The tile is what draw.js paints on it: the logo (kept as its
// length and fingerprint, not the picture), else the list symbol for a
// playlist, else the first letter of the name, which the name already says.
// The number is the key's place in the list. drawn(src) tells whether a logo
// was really painted: one that did not decode prints as the letter tile.
export function keyLook(key, drawn) {
  const k = key || {};
  const name = String(k.name || '');
  const tile = k.logo && drawn(k.logo) ? logoTile(k.logo) : plainTile(k);
  const twice = k.twice && k.twice.name ? k.twice : null;
  return [name, tile, twice ? String(twice.name) : '', twice && twice.kind === 'playlist' ? 'list' : ''];
}

const logoTile = (src) => `logo:${String(src).length}:${fnv1a(String(src))}`;
const plainTile = (k) => (k.name && k.kind === 'playlist' ? 'list' : 'letter');

// What the dialog last saw on the tile of each logo reference (logoRef), for
// the out-of-date marker, which reads the keys without their pictures.
// Learned when the dialog has loaded the logos (checkSheet); a reference
// whose picture could not be loaded then is forgotten again.
const tiles = new Map();

// tileNow is what a key's tile shows now, or null when that is not known.
// With drawn (the dialog, logos loaded): the logo when it was painted, the
// list symbol or letter for a key with nothing to look up, and null for a
// key whose logo could not be loaded at this check: a network or lookup
// hiccup says nothing about the picture, so such a tile is not compared and
// never makes a key count as changed. Without drawn (the keys view, no
// logos): what the dialog last saw for this reference, else null.
function tileNow(k, drawn) {
  if (drawn) {
    if (k.logo && drawn(k.logo)) return logoTile(k.logo);
    return k.logoRef ? null : plainTile(k);
  }
  if (!k.logoRef) return plainTile(k);
  return tiles.has(k.logoRef) ? tiles.get(k.logoRef) : null;
}

// lookNow is keyLook for the check against the last sheet: the tile may be
// null, not known (tileNow).
function lookNow(key, drawn) {
  const k = key || {};
  const twice = k.twice && k.twice.name ? k.twice : null;
  return [String(k.name || ''), tileNow(k, drawn), twice ? String(twice.name) : '', twice && twice.kind === 'playlist' ? 'list' : ''];
}

// keyLooks is keyLook for keys 1 to 6 of a speaker, in that order.
export function keyLooks(keys, drawn) {
  const list = Array.isArray(keys) ? keys : [];
  const out = [];
  for (let n = 1; n <= ROW_SIZE; n++) out.push(keyLook(list.find((k) => k && k.n === n), drawn));
  return out;
}

// printedRecord is what is remembered about a saved sheet, by speaker: the
// fingerprint the out-of-date marker compares, and what every key's cell
// showed. drawn(src) tells which logos were really painted.
export function printedRecord(sheet, drawn) {
  const fingerprints = {};
  const looks = {};
  for (const sp of sheet || []) {
    if (!sp || !sp.id) continue;
    const fp = keysFingerprint(sp.keys);
    fingerprints[sp.id] = fp;
    looks[sp.id] = { v: 1, fp, keys: keyLooks(sp.keys, drawn) };
  }
  return { fingerprints, looks };
}

// ---------- remembered on this computer ----------

const HOUSING_KEY = 'str.stickerHousing';
const PRINTED_KEY = 'str.stickerPrinted';
// What every key's cell showed on the last saved sheet, by speaker. Kept
// apart from PRINTED_KEY, whose values stay plain fingerprints for the
// versions that only know those.
const PRINTED_LOOKS_KEY = 'str.stickerPrintedKeys';
const HINT_KEY = 'str.stickerHint';
const LARGE_KEY = 'str.stickerLarge';
const LEFT_OUT_KEY = 'str.stickerLeftOut';

const store = (storage) => (storage === undefined ? globalThis.localStorage : storage);

function readMap(key, storage) {
  try {
    const v = JSON.parse(store(storage).getItem(key) || '{}');
    return v && typeof v === 'object' && !Array.isArray(v) ? v : {};
  } catch {
    return {};
  }
}

function writeMap(key, map, storage) {
  try { store(storage).setItem(key, JSON.stringify(map)); } catch { /* blocked storage: asked again next time */ }
}

// The housing colour cannot be read from a speaker, so the user's choice per
// speaker is kept. Until chosen it is white, and dark for the Portable, whose
// sticker is only made in its grey.
export function housingOf(id, storage, model = '') {
  const chosen = readMap(HOUSING_KEY, storage)[id];
  if (chosen === 'white' || chosen === 'dark') return chosen;
  return stickerKind(model) === 'portable' ? 'dark' : 'white';
}

export function setHousing(id, housing, storage) {
  const map = readMap(HOUSING_KEY, storage);
  map[id] = housing === 'white' ? 'white' : 'dark';
  writeMap(HOUSING_KEY, map, storage);
}

// The user can leave a speaker off the sheet, its own sticker and its remote
// sticker both. Like the housing colour that choice is kept per speaker; what
// is remembered is the speakers left off, so a speaker never seen before is
// on the sheet.
export function stickerChosen(id, storage) {
  return readMap(LEFT_OUT_KEY, storage)[id] !== true;
}

export function setStickerChosen(id, chosen, storage) {
  const map = readMap(LEFT_OUT_KEY, storage);
  if (chosen) delete map[id];
  else map[id] = true;
  writeMap(LEFT_OUT_KEY, map, storage);
}

// chosenSpeakers is what goes on the sheet: the speakers of the list in their
// order, without those left off (chosen false).
export function chosenSpeakers(speakers) {
  return (speakers || []).filter((sp) => sp && sp.chosen !== false);
}

// sheetHasTwice tells whether a speaker on the sheet has something on a key
// pressed twice. Those keys print on the same sticker, as the line with two key caps under
// the key's name, never on a sticker or page of their own; the dialog then
// says where they are, so nobody looks for those keys on a second page
// (#2560).
export function sheetHasTwice(speakers) {
  return chosenSpeakers(speakers).some((sp) => (sp.keys || []).some((k) => k && k.twice && k.twice.name));
}

// Large text is one choice for the whole sheet, not per speaker: whoever
// needs it needs it on every sticker. On until unticked, and kept on this
// computer: only a stored "off" turns it off, so storage that cannot be read
// means on.
export function largeTextOn(storage) {
  try { return store(storage).getItem(LARGE_KEY) !== '0'; } catch { return true; }
}

export function setLargeText(on, storage) {
  try { store(storage).setItem(LARGE_KEY, on ? '1' : '0'); } catch { /* blocked storage: on again next time */ }
}

// printedFingerprints is what was on each speaker's keys when the stickers
// were last saved as a PDF, by speaker.
export function printedFingerprints(storage) {
  return readMap(PRINTED_KEY, storage);
}

// rememberPrinted records a saved sheet: the fingerprints, and with looks
// (printedRecord) what each key showed. Speakers that were not on it keep
// what was remembered for them.
export function rememberPrinted(fingerprints, storage, looks = null) {
  writeMap(PRINTED_KEY, { ...readMap(PRINTED_KEY, storage), ...fingerprints }, storage);
  if (looks) writeMap(PRINTED_LOOKS_KEY, { ...readMap(PRINTED_LOOKS_KEY, storage), ...looks }, storage);
}

const isLook = (l) => Array.isArray(l) && l.length === 4 && l.every((v) => typeof v === 'string');

// printedLooks is what each key of speaker id showed on its last saved
// sheet, or null when that is not known for sure: never saved, saved by a
// version that kept only the fingerprint, or saved again since by such a
// version (the fingerprint kept beside the looks no longer matches the one
// the out-of-date marker uses).
export function printedLooks(id, storage) {
  const rec = readMap(PRINTED_LOOKS_KEY, storage)[id];
  if (!rec || rec.v !== 1 || !Array.isArray(rec.keys) || rec.keys.length !== ROW_SIZE || !rec.keys.every(isLook)) return null;
  const fp = printedFingerprints(storage)[id];
  if (!fp || rec.fp !== fp) return null;
  return rec.keys;
}

// changedKeys is the numbers of the keys of a speaker whose cell would print
// differently from its last saved sheet, or null when that sheet is not known
// key by key (printedLooks). A tile that is not known now (tileNow) is not
// compared. drawn(src) tells which logos the dialog could paint; without it
// the tiles come from what the dialog last saw (the keys view).
export function changedKeys(sp, drawn, storage) {
  const before = sp && sp.id ? printedLooks(sp.id, storage) : null;
  if (!before) return null;
  const list = Array.isArray(sp.keys) ? sp.keys : [];
  const now = [];
  for (let n = 1; n <= ROW_SIZE; n++) now.push(lookNow(list.find((k) => k && k.n === n), drawn));
  const out = [];
  now.forEach((look, i) => {
    if (look.some((v, j) => v !== null && v !== before[i][j])) out.push(i + 1);
  });
  return { keys: out, before, now };
}

// isStale tells whether a speaker's printed sticker is out of date. With a
// sheet known key by key it is exactly when a key changed (changedKeys), the
// same check the "changed only" button makes; otherwise, for a sheet saved by
// a version that kept only the fingerprint, when the fingerprint differs.
function isStale(id, keys, drawn, storage) {
  const ch = changedKeys({ id, keys }, drawn, storage);
  if (ch) return ch.keys.length > 0;
  const printed = printedFingerprints(storage)[id];
  return !!printed && printed !== keysFingerprint(keys);
}

// checkSheet is the dialog's check once the logos of the chosen speakers are
// loaded: it learns their tiles for the out-of-date marker, brings the marker
// of each of them in line with the same comparison, and returns changedPlan.
// Speakers left off the sheet had no logos loaded and keep their marker.
export function checkSheet(speakers, drawn, storage) {
  for (const sp of chosenSpeakers(speakers)) {
    if (!sp.id) continue;
    for (const k of sp.keys || []) {
      if (!k || !k.logoRef) continue;
      const tile = tileNow(k, drawn);
      if (tile === null) tiles.delete(k.logoRef);
      else tiles.set(k.logoRef, tile);
    }
    if (isStale(sp.id, sp.keys, drawn, storage)) stale.add(sp.id);
    else stale.delete(sp.id);
  }
  return changedPlan(speakers, drawn, storage);
}

// changedPlan is the sheet of only what changed since the last saved sheet,
// for the chosen speakers: every speaker with a changed key, with its key
// sticker, and its remote sticker only when that changed as well (the remote
// sticker shows each key's names, no logos or symbols). A speaker whose last
// sheet is not known key by key is never on it. count is the number of
// changed keys; offered is false when there is nothing to print.
export function changedPlan(speakers, drawn, storage) {
  const sheet = [];
  let count = 0;
  for (const sp of chosenSpeakers(speakers)) {
    const ch = changedKeys(sp, drawn, storage);
    if (!ch || !ch.keys.length) continue;
    count += ch.keys.length;
    const remote = ch.keys.some((n) => ch.now[n - 1][0] !== ch.before[n - 1][0] || ch.now[n - 1][2] !== ch.before[n - 1][2]);
    sheet.push({ ...sp, keysOnly: true, remote, changed: ch.keys });
  }
  return { offered: sheet.length > 0, count, sheet };
}

// The stale set: speakers whose keys were seen to differ from their printed
// sticker since the app started. A speaker enters and leaves it whenever its
// presets are read for the keys view, so no speaker is asked just for this.
const stale = new Set();
// What each speaker's slots played at the last reading, to notice a save.
const lastSeen = new Map();

// slotSources is what every filled slot plays, without its name: a rename
// leaves it as it is, another station or playlist on the key does not.
function slotSources(presets) {
  const out = new Map();
  for (const p of Array.isArray(presets) ? presets : []) {
    if (!p || !p.name) continue;
    out.set(p.slot, JSON.stringify([p.type || '', p.stream_url || '', p.uri || '', p.native || null, p.folder || null, p.track || null, p.items || null]));
  }
  return out;
}

// noteSpeakerKeys takes every fresh reading of a speaker's presets for the
// keys view and does two things with it. It compares the keys with what was
// printed for that speaker (isStale; one that was never printed is never
// stale). It has no logos: a tile counts as the dialog last saw it. And
// it notices a save: every way of putting something on a key (the search, a
// hold, the library, Spotify, the phone) ends in such a reading, so a slot
// that was empty at the reading before, or played something else, is a key
// that was just saved, and that offers the one-time hint. A rename or a
// cleared key does not.
export function noteSpeakerKeys(box, presets, storage) {
  const id = speakerId(box);
  if (!id) return;
  const keys = stickerKeys(box, presets);
  const now = slotSources(presets);
  const before = lastSeen.get(id);
  lastSeen.set(id, now);
  if (before && [...now].some(([slot, src]) => before.get(slot) !== src)) offerHint(storage);
  if (isStale(id, keys, undefined, storage)) stale.add(id);
  else stale.delete(id);
}

export function stickersStale() {
  return stale.size > 0;
}

export function clearStale(ids) {
  for (const id of ids || [...stale]) stale.delete(id);
}

// forgetReadings drops what noteSpeakerKeys has seen, for the tests.
export function forgetReadings() {
  stale.clear();
  lastSeen.clear();
  tiles.clear();
}

// The one-time hint: 'show' from the first preset saved since the feature
// exists until the user closes it or opens the stickers, then 'done' for good.
export function hintState(storage) {
  try { return store(storage).getItem(HINT_KEY) || ''; } catch { return 'done'; }
}

// offerHint is called when a key was saved (noteSpeakerKeys).
export function offerHint(storage) {
  try {
    const s = store(storage);
    if (!s.getItem(HINT_KEY)) s.setItem(HINT_KEY, 'show');
  } catch { /* nowhere to remember it: then no hint, rather than one that returns */ }
}

export function finishHint(storage) {
  try { store(storage).setItem(HINT_KEY, 'done'); } catch { /* see offerHint */ }
}
