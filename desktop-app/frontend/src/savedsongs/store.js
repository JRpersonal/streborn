// savedsongs/store.js: the app's view of the household's saved songs (#2686).
//
// One list for the whole household. The speakers keep it; SavedSongs (Go)
// reads every speaker, merges and pushes the result back. This module keeps
// the merged list for the views (the Saved songs tab, the thumbs up buttons in
// Recently played and in the player) and runs the saves and deletions.

import { state } from '../state.js';
import { strBoxes } from '../boxes.js';
import { getBoxLabel } from '../utils.js';
import { SavedSongs, SaveSong, SaveCurrentSong, DeleteSavedSong, ClearSavedSongs, isMissingBinding } from '../api.js';
import { savedIdsFor } from './model.js';

const listeners = new Set();

export const saved = {
  songs: [],
  max: 1000,
  warnAt: 900,
  // supported: some speaker's agent keeps the list. null until the first read.
  supported: null,
  unanswered: [],
  loadedAt: 0,
  loading: null,
};

// onSavedSongsChange registers a repaint for every change of the list.
export function onSavedSongsChange(fn) {
  listeners.add(fn);
  return () => listeners.delete(fn);
}

function changed() {
  for (const fn of listeners) {
    try { fn(saved); } catch { /* a view's repaint must not stop the others */ }
  }
}

function savedBoxes() {
  return strBoxes(state.boxes || []).filter((b) => b && b.host)
    .map((b) => ({ host: b.host, port: b.port || 0, name: getBoxLabel(b) }));
}

// actingBox is the speaker a save or a deletion is sent to; it hands the
// change on to the others. The speaker you control, else the first one.
function actingBox(prefer) {
  if (prefer && prefer.host) return prefer;
  if (state.currentBox && state.currentBox.host) return state.currentBox;
  return savedBoxes()[0] || null;
}

// loadSavedSongs reads the list, at most every maxAgeMs unless forced.
export function loadSavedSongs({ force = false, maxAgeMs = 20000 } = {}) {
  if (!force && saved.loadedAt && Date.now() - saved.loadedAt < maxAgeMs) return Promise.resolve(saved);
  if (saved.loading) return saved.loading;
  saved.loading = (async () => {
    try {
      const r = await SavedSongs(savedBoxes());
      saved.songs = Array.isArray(r && r.songs) ? r.songs : [];
      saved.max = (r && r.max) || 1000;
      saved.warnAt = (r && r.warnAt) || 900;
      saved.supported = !!(r && r.supported > 0);
      saved.unanswered = Array.isArray(r && r.unanswered) ? r.unanswered : [];
      saved.loadedAt = Date.now();
    } catch (err) {
      if (isMissingBinding(err)) saved.supported = false;
    } finally {
      saved.loading = null;
    }
    changed();
    return saved;
  })();
  return saved.loading;
}

function putSong(song) {
  if (!song || !song.id) return;
  saved.songs = [song, ...saved.songs.filter((s) => s.id !== song.id)];
  changed();
}

function dropIds(ids) {
  const gone = new Set(ids);
  saved.songs = saved.songs.filter((s) => !gone.has(s.id));
  changed();
}

// saveSong saves one song from a row; resolves with the stored entry.
export async function saveSong(song, box) {
  const b = actingBox(box);
  if (!b) throw new Error('no-speaker');
  const stored = await SaveSong(b.host, b.port, JSON.stringify(song));
  putSong(stored);
  return stored;
}

// saveCurrentSong saves what the speaker plays now; rejects with
// "no-song-info", "spotify" or "unsupported-source" when there is nothing.
export async function saveCurrentSong(box) {
  const b = actingBox(box);
  if (!b) throw new Error('no-speaker');
  const stored = await SaveCurrentSong(b.host, b.port);
  putSong(stored);
  return stored;
}

// deleteSavedSongs deletes entries by id.
export async function deleteSavedSongs(ids, box) {
  const b = actingBox(box);
  if (!b || !ids.length) return;
  dropIds(ids);
  for (const id of ids) {
    await DeleteSavedSong(b.host, b.port, id);
  }
}

// unsaveSong deletes every saved entry of that song (the thumbs up toggle).
export async function unsaveSong(artist, title, box) {
  const ids = savedIdsFor(saved.songs, artist, title);
  await deleteSavedSongs(ids, box);
  return ids.length;
}

// clearSavedSongs deletes the whole list.
export async function clearSavedSongs(box) {
  const b = actingBox(box);
  if (!b) return;
  saved.songs = [];
  changed();
  await ClearSavedSongs(b.host, b.port);
}

// _resetSavedForTests clears the module state between unit tests.
export function _resetSavedForTests() {
  Object.assign(saved, { songs: [], max: 1000, warnAt: 900, supported: null, unanswered: [], loadedAt: 0, loading: null });
  listeners.clear();
}
