// savedsongs/thumb.js: the 👍 buttons that save a song (#2686), next to each
// song in Recently played and in the player.
//
// The same symbol as the key on the remote, named "Save song". It is a
// toggle: a song already in the saved songs shows the button pressed, and
// pressing it then takes the song out again.

import { THUMB_DOWN_ICON, THUMB_ICON, sized } from '../glyphs.js';
import { state } from '../state.js';
import { $, escapeAttr, escapeHtml, showToast, friendlyErrorText } from '../utils.js';
import { t } from '../i18n/index.js';
import { splitStreamTitle } from '../titleswap.js';
import { saved, saveSong, saveCurrentSong, unsaveSong } from './store.js';
import { isSongSaved, exportLine } from './model.js';

// The button's drawing (glyphs.js) at its size.
export const THUMB_GLYPH = sized(THUMB_ICON, 18);

// thumbText is a text that names the thumbs, with the button's own drawing in
// place of the emoji the translations carry (discussion #2796). The text is
// escaped first and only the two emoji are replaced, so a string can never
// bring markup. A screen reader skips the drawing and reads the emoji.
export function thumbText(text) {
  return escapeHtml(text).replace(/[\u{1F44D}\u{1F44E}]/gu, (c) => `<span class="ss-ico">${c === '\u{1F44E}' ? THUMB_DOWN_ICON : THUMB_ICON}<span class="visually-hidden">${c}</span></span>`);
}

// thumbButtonHTML is one 👍 button; extra is more attributes (data-*).
export function thumbButtonHTML(pressed, extra = '', cls = '') {
  const label = t('savedSongs.save');
  return `<button type="button" class="ss-thumb${cls ? ' ' + cls : ''}" aria-pressed="${pressed ? 'true' : 'false'}" `
    + `aria-label="${escapeAttr(label)}" title="${escapeAttr(pressed ? t('savedSongs.unsave') : label)}"${extra}>${THUMB_GLYPH}</button>`;
}

// setThumbPressed brings one button up to date.
export function setThumbPressed(btn, pressed) {
  if (!btn) return;
  btn.setAttribute('aria-pressed', pressed ? 'true' : 'false');
  btn.title = pressed ? t('savedSongs.unsave') : t('savedSongs.save');
}

function reasonText(err) {
  const msg = String(err && err.message ? err.message : err);
  if (msg.includes('no-song-info')) return t('savedSongs.noSongInfo');
  if (msg.includes('unsupported-source')) return t('savedSongs.unsupportedSource');
  if (msg.includes('saved-songs-unsupported')) return t('savedSongs.needsUpdate');
  return t('savedSongs.failed', { error: friendlyErrorText(err) });
}

// toggleRowSong saves or takes back the song of a Recently played row.
export async function toggleRowSong(btn, song, box) {
  const pressed = btn.getAttribute('aria-pressed') === 'true';
  btn.disabled = true;
  try {
    if (pressed) {
      await unsaveSong(song.artist, song.title, box);
      setThumbPressed(btn, false);
      showToast(t('savedSongs.removedToast', { song: exportLine(song) }));
    } else {
      await saveSong(song, box);
      setThumbPressed(btn, true);
      showToast(t('savedSongs.savedToast', { song: exportLine(song) }));
    }
  } catch (err) {
    showToast(reasonText(err));
  } finally {
    btn.disabled = false;
  }
}

// playerSong is the song the player shows now, as far as the app knows it:
// the live radio title, the music library track, or for every other source
// that names its song (Spotify, Pandora, iHeartRadio, ...) what the speaker
// reports, possibly empty: the speaker decides the song when the 👍 saves it.
// null on AUX, the TV input and while nothing plays.
export function playerSong(st = state) {
  const loc = st.nowLocation || '';
  const src = String(st.nowSource || '').toUpperCase();
  const playing = ['PLAY_STATE', 'BUFFERING_STATE', 'PAUSE_STATE'].includes(st.nowPlayState || '');
  if (!playing) return null;
  if (/\/spotify\//.test(loc)) return { radio: false, artist: '', title: '' };
  if (/\/stream\//.test(loc)) {
    const title = String(st.nowTitle || '').trim();
    if (!title) return { radio: true, artist: '', title: '' };
    const { artist, track } = splitStreamTitle(title);
    return { radio: true, artist, title: track };
  }
  if (src === 'UPNP' && loc) {
    const lib = st.lastLibraryPlay || {};
    return { radio: false, artist: lib.artist || '', title: lib.name || st.nowName || '' };
  }
  // Not on the speaker's own radio client either: its <track> only repeats
  // the station, so there is no song to save.
  if (!src || ['AUX', 'PRODUCT', 'STANDBY', 'INVALID_SOURCE', 'UPNP', 'LOCAL_INTERNET_RADIO', 'INTERNET_RADIO', 'TUNEIN', 'RADIO'].includes(src)) return null;
  const box = st.nowBoxSong || st.nowBoxSpotify || null;
  return { radio: false, artist: (box && box.artist) || '', title: (box && box.track) || '' };
}

// paintPlayerThumb shows the player's 👍 for every song the speaker names,
// pressed when the song is saved.
export function paintPlayerThumb() {
  const btn = $('saveSongBtn');
  if (!btn) return;
  const song = playerSong();
  const show = !!song && saved.supported !== false;
  btn.classList.toggle('hidden', !show);
  if (show) setThumbPressed(btn, !!song.title && isSongSaved(saved.songs, song.artist, song.title));
}

// pressPlayerThumb saves what plays (the speaker decides the song) or takes
// it back when it is saved already.
export async function pressPlayerThumb() {
  const btn = $('saveSongBtn');
  const box = state.currentBox;
  if (!btn || !box) return;
  const song = playerSong();
  const pressed = btn.getAttribute('aria-pressed') === 'true';
  btn.disabled = true;
  try {
    if (pressed && song && song.title) {
      await unsaveSong(song.artist, song.title, box);
      showToast(t('savedSongs.removedToast', { song: exportLine(song) }));
    } else {
      const stored = await saveCurrentSong(box);
      showToast(t('savedSongs.savedToast', { song: exportLine(stored) }));
    }
  } catch (err) {
    showToast(reasonText(err));
  } finally {
    btn.disabled = false;
    paintPlayerThumb();
  }
}
