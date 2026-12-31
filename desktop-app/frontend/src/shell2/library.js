// shell2/library.js: the Library view as the UI 2.0 preview draws it (#1286).
//
// Phase 2 of docs/UI-2.0.md: one level per step. The media servers, then a
// server's folders, then the next folder and so on down to the tracks; each
// level replaces the one before it, and a trail of crumbs above it (each one a
// button) plus Back lead up again. The view module stays views/library.js: the
// same state, the same browse, play, queue and key paths. This file only turns
// what that module knows into markup, so it is pure (data in, markup out) and
// can be tested without a DOM.
//
// The four rules, as this view keeps them:
//   - the speaker is named on every play and key action ("Play folder on
//     Kitchen"), because the sidebar chooses it and the view must say whom it
//     acts on; on the two folder buttons it is said in their accessible name
//     and tooltip only, the visible words stay short (#1587: the sidebar
//     already shows the speaker, the name again on the buttons was noise);
//   - honest feedback: a play reads "Starting on Kitchen" until the speaker
//     itself reports that it plays, never on the click;
//   - errors in place: a track that does not start says so in its own row, a
//     server that does not answer in the level it was asked for;
//   - nothing disappears: play a track or a folder, shuffle and repeat, a
//     track or a folder on a key, the folder filter, the search of one
//     server or all of them, adding a server by address, putting a server on the speakers and
//     the notes about servers that refuse or stay dark all have a place here.

import './library.css';
import { t } from '../i18n/index.js';
import { escapeAttr, escapeHtml } from '../utils.js';
import { PLUS_ICON, keyButtonHTML, keyButtonName } from './keybtn.js';
import { statusHTML } from './state.js';

// The feedback line and the empty, loading and error states moved to
// shell2/state.js (phase 5), shared by every view of the preview. Re-exported
// here unchanged: the views and the tests import them from this file.
export { loadingHTML, stateHTML, statusHTML } from './state.js';

// The depth the first crumb stands for: the list of media servers, one step
// above a server's own root (depth 0 of libState.stack).
export const SERVERS_DEPTH = -1;

const ICONS = {
  server: '<svg viewBox="0 0 24 24" width="20" height="20" aria-hidden="true" focusable="false"><rect x="4" y="3" width="16" height="7" rx="1.5" fill="none" stroke="currentColor" stroke-width="2"/><rect x="4" y="14" width="16" height="7" rx="1.5" fill="none" stroke="currentColor" stroke-width="2"/><circle cx="8" cy="6.5" r="1.2" fill="currentColor"/><circle cx="8" cy="17.5" r="1.2" fill="currentColor"/></svg>',
  folder: '<svg viewBox="0 0 24 24" width="20" height="20" aria-hidden="true" focusable="false"><path d="M3 6.5A1.5 1.5 0 0 1 4.5 5H9l2 2h8.5A1.5 1.5 0 0 1 21 8.5v9A1.5 1.5 0 0 1 19.5 19h-15A1.5 1.5 0 0 1 3 17.5z" fill="none" stroke="currentColor" stroke-width="2" stroke-linejoin="round"/></svg>',
  track: '<svg viewBox="0 0 24 24" width="20" height="20" aria-hidden="true" focusable="false"><path d="M9 17V5l10-2v12" fill="none" stroke="currentColor" stroke-width="2" stroke-linejoin="round"/><circle cx="6.5" cy="17.5" r="2.5" fill="none" stroke="currentColor" stroke-width="2"/><circle cx="16.5" cy="15.5" r="2.5" fill="none" stroke="currentColor" stroke-width="2"/></svg>',
  play: '<svg viewBox="0 0 24 24" width="18" height="18" aria-hidden="true" focusable="false"><path d="M8 5v14l11-7z" fill="currentColor"/></svg>',
  back: '<svg viewBox="0 0 24 24" width="18" height="18" aria-hidden="true" focusable="false"><path d="M15 5l-7 7 7 7" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"/></svg>',
  shuffle: '<svg viewBox="0 0 24 24" width="20" height="20" aria-hidden="true" focusable="false"><path d="M16 3h5v5M4 20 21 3M21 16v5h-5M15 15l6 6M4 4l5 5" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>',
  repeat: '<svg viewBox="0 0 24 24" width="20" height="20" aria-hidden="true" focusable="false"><path d="M17 2l4 4-4 4M3 11V9a3 3 0 0 1 3-3h15M7 22l-4-4 4-4M21 13v2a3 3 0 0 1-3 3H3" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>',
  repeatOne: '<svg viewBox="0 0 24 24" width="20" height="20" aria-hidden="true" focusable="false"><path d="M17 2l4 4-4 4M3 11V9a3 3 0 0 1 3-3h15M7 22l-4-4 4-4M21 13v2a3 3 0 0 1-3 3H3" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/><path d="M11 10.5l1.5-1v5" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"/></svg>',
};
const chevron = '<span class="lib2-chev" aria-hidden="true">&rsaquo;</span>';

// libraryTrail is the crumb list for where the view is: the media servers,
// then every step of the open server's stack. While the search shows its
// results, they are one more step at the end, so the trail still says where Back leads. The last crumb is the current level and is not
// a link.
//
//   stack     libState.stack ([{ id, title }], the server root first)
//   opts.serverName   the open server's name (the root's own title may be '')
//   opts.inServer     a server is open (libState.currentUDN)
//   opts.searchQuery  set while the search results stand in for the level
export function libraryTrail(stack, { serverName = '', inServer = false, searchQuery = null } = {}) {
  const crumbs = [{ depth: SERVERS_DEPTH, label: t('ui2.library.servers') }];
  if (inServer) {
    (stack || []).forEach((s, i) => {
      const label = (s && s.title) || (i === 0 ? serverName : '') || t('library.root');
      crumbs.push({ depth: i, label });
    });
  }
  if (searchQuery != null) crumbs.push({ depth: null, label: t('ui2.library.results', { q: searchQuery }) });
  return crumbs.map((c, i) => ({ ...c, current: i === crumbs.length - 1 }));
}

// trailParent is the crumb Back leads to: the one before the current level,
// or null at the top (the server list has nothing above it).
export function trailParent(crumbs) {
  return crumbs && crumbs.length > 1 ? crumbs[crumbs.length - 2] : null;
}

// repeatLabelKey names the repeat button for the mode it is in. Three modes
// do not fit a pressed / not pressed toggle, so the name carries the state.
export function repeatLabelKey(mode) {
  if (mode === 'all') return 'ui2.library.repeatAll';
  if (mode === 'one') return 'ui2.library.repeatOne';
  return 'ui2.library.repeatOff';
}

// Shuffle and repeat are drawn as the glyphs every music app uses, as the
// phone page and the classic layout do (discussion #1587); the words stay as
// the button's name and tooltip, like Stop and power in the player. Repeat
// shows its mode by the glyph (a 1 for one track) and is marked while on.

// shuffleButtonHTML is the shuffle toggle of the folder bar.
export function shuffleButtonHTML(on) {
  const name = t('controls.shuffle');
  return `<button type="button" class="u-btn u-btn--secondary u-btn--icon lib2-shuffle" aria-pressed="${on ? 'true' : 'false'}" aria-label="${escapeAttr(name)}" title="${escapeAttr(name)}">${ICONS.shuffle}</button>`;
}

// repeatButtonHTML is the repeat button of the folder bar in mode.
export function repeatButtonHTML(mode) {
  const name = escapeAttr(t(repeatLabelKey(mode)));
  return `<button type="button" class="u-btn u-btn--secondary u-btn--icon lib2-repeat" data-mode="${repeatMode(mode)}" aria-label="${name}" title="${name}">${repeatGlyph(mode)}</button>`;
}

// setRepeatButton brings an existing repeat button to mode after a press.
export function setRepeatButton(btn, mode) {
  const name = t(repeatLabelKey(mode));
  btn.dataset.mode = repeatMode(mode);
  btn.setAttribute('aria-label', name);
  btn.title = name;
  btn.innerHTML = repeatGlyph(mode);
}

const repeatMode = (mode) => (mode === 'all' || mode === 'one' ? mode : 'off');
const repeatGlyph = (mode) => (mode === 'one' ? ICONS.repeatOne : ICONS.repeat);

// countLine is the line under a level's heading: how many folders and tracks
// it holds, each part only when there is one.
export function countLine(nFolders, nTracks) {
  const parts = [];
  if (nFolders > 0) parts.push(t('ui2.library.countFolders', { n: nFolders }));
  if (nTracks > 0) parts.push(t('ui2.library.countTracks', { n: nTracks }));
  return parts.join(' · ');
}

// headerHTML is the top of the view on every level: the title, which speaker
// plays what is started here, and the search. searchLabel names what the field
// searches (one server or all), searchScope says it in a line under the row.
export function headerHTML({ speaker = '', search = null, fields = [], searchLabel = '', searchScope = '' } = {}) {
  const target = speaker
    ? `<p class="lib2-target">${escapeHtml(t('ui2.library.playsOn', { name: speaker }))}</p>`
    : `<p class="lib2-target lib2-target--none">${escapeHtml(t('ui2.library.noSpeaker'))}</p>`;
  let searchRow = '';
  if (search) {
    const opts = fields.map(([v, k]) =>
      `<option value="${escapeAttr(v)}"${search.field === v ? ' selected' : ''}>${escapeHtml(t(k))}</option>`).join('');
    searchRow = `
      <div class="lib2-search" role="search">
        <label class="u-sr-only" for="libWholeQ">${escapeHtml(searchLabel || t('ui2.library.searchLabel'))}</label>
        <input type="search" class="lib2-input" id="libWholeQ" placeholder="${escapeAttr(t('library.wholeSearchPlaceholder'))}" value="${escapeAttr(search.query || '')}">
        <label class="lib2-search-in" for="libWholeField">${escapeHtml(t('library.searchIn'))}</label>
        <select class="lib2-select" id="libWholeField">${opts}</select>
        <button type="button" class="u-btn u-btn--secondary" id="libWholeBtn">${escapeHtml(t('library.wholeSearchBtn'))}</button>
      </div>${searchScope ? `
      <p class="lib2-note lib2-search-scope">${escapeHtml(searchScope)}</p>` : ''}`;
  }
  return `
    <div class="lib2-head">
      <h2 class="lib2-title">${escapeHtml(t('library.title'))}</h2>
      ${target}
      ${searchRow}
    </div>`;
}

// trailHTML is Back plus the crumbs. Back names where it leads; every crumb but
// the current one is a button, so the whole trail is reachable by keyboard.
export function trailHTML(crumbs) {
  const parent = trailParent(crumbs);
  const back = parent
    ? `<button type="button" class="u-btn u-btn--secondary lib2-back" data-depth="${parent.depth}" aria-label="${escapeAttr(t('ui2.library.backTo', { name: parent.label }))}">${ICONS.back}<span>${escapeHtml(t('ui2.library.back'))}</span></button>`
    : '';
  const items = crumbs.map((c) => (c.current
    ? `<li><span class="lib2-crumb lib2-crumb--current" aria-current="location">${escapeHtml(c.label)}</span></li>`
    : `<li><button type="button" class="lib2-crumb" data-depth="${c.depth}">${escapeHtml(c.label)}</button></li>`)).join('');
  return `
    <nav class="lib2-trail" aria-label="${escapeAttr(t('ui2.library.trailLabel'))}">
      ${back}
      <ol class="lib2-crumbs">${items}</ol>
    </nav>`;
}

// levelHeadHTML is a level's own heading (focused after a step, so a screen
// reader says where it landed) and its count line.
export function levelHeadHTML(title, sub = '') {
  return `
    <div class="lib2-level-head">
      <h3 class="lib2-level-title lib2-focus-target" id="lib2LevelTitle" tabindex="-1">${escapeHtml(title)}</h3>
      ${sub ? `<p class="lib2-level-sub">${escapeHtml(sub)}</p>` : ''}
    </div>`;
}

// serverRowsHTML lists the media servers, one button each. One that the last
// scan only knew from memory says so in words, in a pill.
export function serverRowsHTML(servers) {
  return (servers || []).map((s) => {
    const name = s.friendlyName || s.address || '';
    const sub = [s.modelName, s.address].filter(Boolean).join(' · ');
    const pill = s.notAnswering
      ? `<span class="u-pill u-pill--warn lib2-pill"><span class="u-pill-dot" aria-hidden="true"></span>${escapeHtml(t('library.serverNotAnswering'))}</span>`
      : '';
    return `
      <li class="lib2-item">
        <button type="button" class="lib2-row lib2-server" data-udn="${escapeAttr(s.udn)}">
          <span class="lib2-icon">${ICONS.server}</span>
          <span class="lib2-text"><span class="lib2-name">${escapeHtml(name)}</span>${sub ? `<span class="lib2-sub">${escapeHtml(sub)}</span>` : ''}</span>
          ${pill}
          ${chevron}
        </button>
      </li>`;
  }).join('');
}

// folderRowHTML is one sub-folder: a single button that opens it. The
// library-row-folder class is kept so the checks that look for "the Library
// has loaded" find a row in both layouts.
export function folderRowHTML(c) {
  const n = c.childCount > 0
    ? `<span class="lib2-meta"><span class="u-sr-only">${escapeHtml(t('ui2.library.entries'))} </span>${c.childCount}</span>`
    : '';
  return `
      <li class="lib2-item">
        <button type="button" class="lib2-row lib2-folder library-row-folder" data-cid="${escapeAttr(c.id)}">
          <span class="lib2-icon">${ICONS.folder}</span>
          <span class="lib2-text"><span class="lib2-name">${escapeHtml(c.title)}</span></span>
          ${n}
          ${chevron}
        </button>
      </li>`;
}

// trackRowHTML is one track: what it is, its own feedback line, and its two
// actions, each named with the track and the speaker.
//
//   opts.key       the status key of this row (statusKey in views/library.js)
//   opts.attr      'iid' (a folder track, by id) or 'idx' (a search hit)
//   opts.value     that id or index
//   opts.speaker   the speaker that plays (its name), '' with none chosen
//   opts.meta      the line under the title
//   opts.duration  the formatted length, '' when not known
//   opts.status    the row's current feedback
//   opts.playing   this track plays right now: the row is drawn in the
//                  playing colour with moving bars in place of its icon
//                  (#1874, library.css), and carries aria-current
export function trackRowHTML(it, { key, attr, value, speaker = '', meta = '', duration = '', status = null, playing = false } = {}) {
  const title = it.title || it.streamURL || '';
  const playName = speaker
    ? t('ui2.library.playTrackOn', { title, name: speaker })
    : t('ui2.library.playTrack', { title });
  const data = `data-${attr}="${escapeAttr(String(value))}"`;
  return `
      <li class="lib2-item lib2-track library-row-track${playing ? ' is-now' : ''}" data-skey="${escapeAttr(key || '')}"${playing ? ' aria-current="true"' : ''}>
        <span class="lib2-icon">${ICONS.track}</span>
        <span class="lib2-text">
          <span class="lib2-name">${escapeHtml(title)}</span>
          ${meta ? `<span class="lib2-sub">${escapeHtml(meta)}</span>` : ''}
          ${statusHTML(key, status)}
        </span>
        ${duration ? `<span class="lib2-dur">${escapeHtml(duration)}</span>` : ''}
        <span class="lib2-acts">
          <button type="button" class="u-btn u-btn--icon lib2-play" ${data} aria-label="${escapeAttr(playName)}" title="${escapeAttr(playName)}">${ICONS.play}</button>
          ${keyButtonHTML({ cls: 'lib2-key', attrs: data, name: title, speaker })}
        </span>
      </li>`;
}

// folderActionsHTML is the bar above a folder that holds tracks: play it all
// as a queue, put it on a key, shuffle and repeat, and the feedback line of
// the two folder actions. A folder of folders (#1682) gets the same bar with
// hint, what the actions do there, and note, the line that says when the
// tracks collected below it were not all of them.
//
// The two buttons read "Play folder" and "Save to key", with the "+" every
// other "Save to key" control wears (shell2/keybtn.js): short, as in the
// classic layout (#1587). The speaker, and for the key the folder, go into the
// accessible name and the tooltip, which start with the visible words.
export function folderActionsHTML({ speaker = '', folder = '', shuffle = false, repeat = 'off', status = null, hint = '', note = null } = {}) {
  const play = t('controls.playFolder');
  const playName = speaker ? t('ui2.library.playFolderOn', { name: speaker }) : '';
  const key = t('ui2.radio.putOnKey');
  const keyName = folder ? keyButtonName(folder, speaker) : (speaker ? t('ui2.library.keyFolderOn', { name: speaker }) : '');
  const named = (name) => (name ? ` aria-label="${escapeAttr(name)}" title="${escapeAttr(name)}"` : '');
  return `
      <div class="lib2-folder-acts">
        <div class="lib2-folder-btns">
          <div class="lib2-folder-main">
            <button type="button" class="u-btn u-btn--primary lib2-play-folder"${named(playName)}>${ICONS.play}<span>${escapeHtml(play)}</span></button>
            <button type="button" class="u-btn u-btn--secondary lib2-key-folder"${named(keyName)}>${PLUS_ICON}<span>${escapeHtml(key)}</span></button>
          </div>
          <div class="lib2-folder-modes">
            ${shuffleButtonHTML(shuffle)}
            ${repeatButtonHTML(repeat)}
          </div>
        </div>
        ${statusHTML('folder', status)}
        ${hint ? `${statusHTML('folderCut', note)}<p class="lib2-hint">${escapeHtml(hint)}</p>` : ''}
      </div>`;
}

// filterRowHTML is the filter over the open folder (client side, over what is
// loaded), with its visible label and the count it narrows. sort is the order
// picker (#1257), drawn by views/library.js, which owns the choice.
export function filterRowHTML(filter, count, sort = '') {
  return `
      <div class="lib2-filter">
        <label class="lib2-filter-label" for="libSearch">${escapeHtml(t('ui2.library.filterLabel'))}</label>
        <input type="search" class="lib2-input" id="libSearch" placeholder="${escapeAttr(t('library.searchPlaceholder'))}" value="${escapeAttr(filter || '')}">
        <span class="lib2-count" id="libCount" role="status">${escapeHtml(countText(count))}</span>
        ${sort}
      </div>`;
}

// countText is the count after the folder filter with its word in front
// ("Entries: 3", "Entries: 1 / 3" while a filter narrows it), so the number
// says what it counts on screen and for a screen reader.
export function countText(count) {
  return `${t('ui2.library.entries')} ${count}`;
}

// manualAddHTML is adding a server by its address, for the servers the
// network search cannot see (#341). The error of a failed add stays under the
// field it belongs to.
export function manualAddHTML({ open = false, error = '' } = {}) {
  return `
    <details class="lib2-manual"${open || error ? ' open' : ''}>
      <summary>${escapeHtml(t('library.addServerManual'))}</summary>
      <div class="lib2-manual-row">
        <label class="u-sr-only" for="libManualUrl">${escapeHtml(t('ui2.library.addServerLabel'))}</label>
        <input type="text" class="lib2-input" id="libManualUrl" placeholder="${escapeAttr(t('library.addServerPlaceholder'))}">
        <button type="button" class="u-btn u-btn--secondary" id="libManualAddBtn">${escapeHtml(t('library.addServerBtn'))}</button>
      </div>
      ${error ? `<p class="lib2-inline-error" role="alert">${escapeHtml(error)}</p>` : ''}
    </details>`;
}
