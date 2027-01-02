// savedsongs/view.js: the "Saved songs" tab inside Recently played (#2686).
//
// The list the remote's thumbs up key fills, with the how-to that says so:
// the empty list explains it in full with a drawing of the remote, and a list
// with songs keeps the same explanation one click away. Each song can be
// searched on Spotify, copied, removed (with a short undo) and, when it came
// from the music library, played again. The whole list (or the songs ticked)
// becomes a Spotify playlist through a paste site, or a CSV or text file.

import { state } from '../state.js';
import { $, escapeHtml, escapeAttr, confirmWarn, showError, friendlyErrorText } from '../utils.js';
import { t, getLocale } from '../i18n/index.js';
import { BrowserOpenURL, ClipboardSetText, ExportSavedSongsFile, PlayURL } from '../api.js';
import { remoteArtSVG } from './remoteart.js';
import { thumbText } from './thumb.js';
import { saved, loadSavedSongs, deleteSavedSongs, saveSong, clearSavedSongs, onSavedSongsChange } from './store.js';
import {
  exportText, exportCSV, exportLine, spotifySearchURL, fillState, PLAYLIST_SITE, PLAYLIST_SITE_ALT,
  PLAYLIST_SITE_NAME, PLAYLIST_SITE_ALT_NAME,
} from './model.js';
import { PLAY_ICON, TRASH_ICON } from '../glyphs.js';
import './savedsongs.css';

const selected = new Set();
let undoTimer = null;
let host = null;
let unsubscribe = null;

// howtoHTML is the explanation of how the list fills, with the drawing.
export function howtoHTML(open) {
  const body = `<div class="ss-howto-body">${remoteArtSVG(t('savedSongs.remoteAlt'), 80)}`
    + `<div class="ss-howto-text"><p>${thumbText(t('savedSongs.howto'))}</p>`
    + `<p class="ss-howto-old">${thumbText(t('savedSongs.howtoOld'))}</p></div></div>`;
  if (open) return `<div class="ss-howto ss-howto--empty">${body}</div>`;
  return `<details class="ss-howto"><summary>${escapeHtml(t('savedSongs.howtoTitle'))}</summary>${body}</details>`;
}

function songLabel(s) {
  return exportLine(s) || s.title || '';
}

function dateLabel(ts) {
  if (!ts) return '';
  try {
    return new Date(ts).toLocaleDateString(getLocale(), { day: 'numeric', month: 'short', year: 'numeric' });
  } catch {
    return new Date(ts).toDateString();
  }
}

function rowHTML(s, i) {
  const label = songLabel(s);
  const meta = [s.station, s.album && s.album !== s.station ? s.album : '', dateLabel(s.ts), s.speaker ? t('savedSongs.fromSpeaker', { speaker: s.speaker }) : '']
    .filter(Boolean).map(escapeHtml).join(' &middot; ');
  const play = s.source === 'library' && s.url
    ? `<button type="button" class="ss-act ss-play" data-act="play" data-i="${i}" title="${escapeAttr(t('savedSongs.play'))}" aria-label="${escapeAttr(t('savedSongs.play') + ': ' + label)}">${PLAY_ICON}</button>`
    : '';
  return `<li class="ss-row" data-id="${escapeAttr(s.id)}">`
    + `<input type="checkbox" class="ss-pick" data-i="${i}" aria-label="${escapeAttr(t('savedSongs.select', { song: label }))}"${selected.has(s.id) ? ' checked' : ''}>`
    + `<div class="ss-main"><span class="ss-lead">${escapeHtml(s.artist || s.title)}</span>`
    + (s.artist ? `<span class="ss-sub">${escapeHtml(s.title)}</span>` : '')
    + `<span class="ss-meta">${meta}</span></div>`
    + `<div class="ss-acts">${play}`
    + `<button type="button" class="ss-act" data-act="spotify" data-i="${i}" aria-label="${escapeAttr(t('savedSongs.searchSpotify') + ': ' + label)}">${escapeHtml(t('savedSongs.searchSpotify'))}</button>`
    + `<button type="button" class="ss-act" data-act="copy" data-i="${i}" aria-label="${escapeAttr(t('savedSongs.copy') + ': ' + label)}">${escapeHtml(t('savedSongs.copy'))}</button>`
    + `<button type="button" class="ss-act ss-remove" data-act="remove" data-i="${i}" aria-label="${escapeAttr(t('savedSongs.remove') + ': ' + label)}">${TRASH_ICON} ${escapeHtml(t('savedSongs.remove'))}</button>`
    + `</div></li>`;
}

// savedViewHTML is the whole tab for the list as it stands.
export function savedViewHTML(st = saved) {
  if (st.supported === false) {
    return `<div class="ss-view"><p class="ss-note">${escapeHtml(t('savedSongs.needsUpdate'))}</p>${howtoHTML(true)}</div>`;
  }
  const songs = st.songs || [];
  if (!songs.length) {
    return `<div class="ss-view"><h3 class="ss-empty-title">${escapeHtml(t('savedSongs.emptyTitle'))}</h3>${howtoHTML(true)}`
      + (st.unanswered && st.unanswered.length ? `<p class="ss-note">${escapeHtml(t('savedSongs.unanswered', { speakers: st.unanswered.join(', ') }))}</p>` : '')
      + `</div>`;
  }
  const fill = fillState(songs.length, st.warnAt, st.max);
  const fillNote = fill === 'ok' ? ''
    : `<p class="ss-note ss-fill-${fill}" role="status">${escapeHtml(fill === 'full'
      ? t('savedSongs.full', { max: st.max })
      : t('savedSongs.nearlyFull', { count: songs.length, max: st.max }))}</p>`;
  const nSel = songs.filter((s) => selected.has(s.id)).length;
  const playlistLabel = playlistButtonLabel(nSel, PLAYLIST_SITE_NAME);
  return `<div class="ss-view">${howtoHTML(false)}${fillNote}`
    + (st.unanswered && st.unanswered.length ? `<p class="ss-note">${escapeHtml(t('savedSongs.unanswered', { speakers: st.unanswered.join(', ') }))}</p>` : '')
    + `<div class="ss-tools">`
    + `<button type="button" class="u-btn u-btn--primary btn ss-tool" id="ssPlaylist">${escapeHtml(playlistLabel)}</button>`
    + `<button type="button" class="u-btn u-btn--secondary btn ss-tool" id="ssPlaylistAlt">${escapeHtml(playlistButtonLabel(nSel, PLAYLIST_SITE_ALT_NAME))}</button>`
    + `<button type="button" class="u-btn u-btn--secondary btn ss-tool" id="ssCSV">${escapeHtml(t('savedSongs.exportCSV'))}</button>`
    + `<button type="button" class="u-btn u-btn--secondary btn ss-tool" id="ssText">${escapeHtml(t('savedSongs.exportText'))}</button>`
    + `<button type="button" class="u-btn u-btn--secondary btn ss-tool ss-danger" id="ssClear">${escapeHtml(t('savedSongs.deleteAll'))}</button>`
    + `</div>`
    + `<div class="ss-status" id="ssStatus" role="status" aria-live="polite"></div>`
    + `<p class="ss-count muted">${escapeHtml(t('savedSongs.count', { count: songs.length }))}</p>`
    + `<ul class="ss-list" id="ssList">${songs.map(rowHTML).join('')}</ul></div>`;
}

function chosenSongs() {
  const pick = saved.songs.filter((s) => selected.has(s.id));
  return pick.length ? pick : saved.songs;
}

// ok marks a confirmation (copied, removed), which is green; a hint or a
// failure keeps the text colour.
function showSsStatus(html, ok = false) {
  const el = $('ssStatus');
  if (!el) return;
  el.innerHTML = html;
  el.classList.toggle('is-ok', ok);
}

async function copyText(text) {
  try {
    await ClipboardSetText(text);
    return true;
  } catch {
    try { await navigator.clipboard.writeText(text); return true; } catch { return false; }
  }
}

// playlistButtonLabel names the site a playlist button opens, so the two
// buttons say which is which ("Other service" did not, Jens 2026-12-21).
function playlistButtonLabel(nSel, site) {
  return nSel ? t('savedSongs.playlistSelected', { count: nSel, site }) : t('savedSongs.playlist', { site });
}

async function makePlaylist(site) {
  const songs = chosenSongs();
  await copyText(exportText(songs));
  showSsStatus(escapeHtml(t('savedSongs.playlistHint', { count: songs.length })));
  try { BrowserOpenURL(site); } catch { /* the hint still says what to do */ }
}

async function exportFile(kind) {
  const songs = chosenSongs();
  const csv = kind === 'csv';
  const content = csv ? exportCSV(songs) : exportText(songs) + '\n';
  try {
    await ExportSavedSongsFile(csv ? 'saved-songs.csv' : 'saved-songs.txt', content);
  } catch (err) {
    showError(err);
  }
}

// showUndo offers to bring a removed song back for a few seconds.
function showUndo(song) {
  if (undoTimer) clearTimeout(undoTimer);
  showSsStatus(`${escapeHtml(t('savedSongs.removedToast', { song: songLabel(song) }))} `
    + `<button type="button" class="u-btn u-btn--secondary btn btn-mini ss-undo" id="ssUndo">${escapeHtml(t('savedSongs.undo'))}</button>`, true);
  const btn = $('ssUndo');
  if (btn) btn.onclick = async () => {
    showSsStatus('');
    try {
      const { id, ts, speaker, ...again } = song;
      await saveSong(again);
    } catch (err) {
      showSsStatus(escapeHtml(t('savedSongs.failed', { error: friendlyErrorText(err) })));
    }
  };
  undoTimer = setTimeout(() => showSsStatus(''), 8000);
}

async function onRowAction(act, song) {
  if (act === 'spotify') {
    BrowserOpenURL(spotifySearchURL(song));
  } else if (act === 'copy') {
    if (await copyText(songLabel(song))) showSsStatus(escapeHtml(t('savedSongs.copied')), true);
  } else if (act === 'remove') {
    selected.delete(song.id);
    try {
      await deleteSavedSongs([song.id]);
      showUndo(song);
    } catch (err) {
      showSsStatus(escapeHtml(t('savedSongs.failed', { error: friendlyErrorText(err) })));
    }
  } else if (act === 'play') {
    const box = state.currentBox;
    if (!box) return;
    try {
      await PlayURL(box.host, box.port, song.url, song.title || '', song.art || '', '', song.mime || '', '', '',
        song.durationSec > 0 ? Math.round(song.durationSec) : 0, song.artist || '', song.album || '');
    } catch (err) {
      showError(err);
    }
  }
}

function wire(root) {
  const on = (id, fn) => { const el = root.querySelector('#' + id); if (el) el.onclick = fn; };
  on('ssPlaylist', () => makePlaylist(PLAYLIST_SITE));
  on('ssPlaylistAlt', () => makePlaylist(PLAYLIST_SITE_ALT));
  on('ssCSV', () => exportFile('csv'));
  on('ssText', () => exportFile('text'));
  on('ssClear', async () => {
    const ok = await confirmWarn(t('savedSongs.deleteAllTitle'), escapeHtml(t('savedSongs.deleteAllBody')));
    if (!ok) return;
    selected.clear();
    try { await clearSavedSongs(); } catch (err) { showError(err); }
  });
  const list = root.querySelector('#ssList');
  if (list) {
    list.onclick = (e) => {
      const btn = e.target.closest('button[data-act]');
      if (!btn) return;
      const song = saved.songs[Number(btn.dataset.i)];
      if (song) onRowAction(btn.dataset.act, song);
    };
    list.onchange = (e) => {
      const box = e.target.closest('input.ss-pick');
      if (!box) return;
      const song = saved.songs[Number(box.dataset.i)];
      if (!song) return;
      if (box.checked) selected.add(song.id); else selected.delete(song.id);
      const btn = root.querySelector('#ssPlaylist');
      const n = saved.songs.filter((s) => selected.has(s.id)).length;
      if (btn) btn.textContent = playlistButtonLabel(n, PLAYLIST_SITE_NAME);
      const alt = root.querySelector('#ssPlaylistAlt');
      if (alt) alt.textContent = playlistButtonLabel(n, PLAYLIST_SITE_ALT_NAME);
    };
  }
}

function paint() {
  if (!host || !host.isConnected) return;
  const old = $('ssStatus');
  const keepStatus = old ? old.innerHTML : '';
  const keepOk = !!old && old.classList.contains('is-ok');
  const openHowto = !!host.querySelector('details.ss-howto[open]');
  host.innerHTML = savedViewHTML(saved);
  if (openHowto) { const d = host.querySelector('details.ss-howto'); if (d) d.open = true; }
  if (keepStatus) showSsStatus(keepStatus, keepOk);
  wire(host);
}

// renderSavedSongs paints the tab into container and keeps it current.
export async function renderSavedSongs(container) {
  host = container;
  if (unsubscribe) unsubscribe();
  unsubscribe = onSavedSongsChange(() => paint());
  if (saved.loadedAt) paint();
  else if (host) host.innerHTML = `<div class="ss-view"><p class="muted">${escapeHtml(t('recent.loading'))}</p></div>`;
  await loadSavedSongs({ force: true });
}
