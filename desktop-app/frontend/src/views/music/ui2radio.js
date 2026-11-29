// views/music/ui2radio.js: the Radio view of the UI 2.0 preview (#1286 phase 2,
// docs/UI-2.0.md).
//
// Not a second Radio: the preview reuses the Music view's own nodes, state and
// paths (the key tiles, the search box, playStation, the favourites store, the
// slot picker), and this module only adds what the preview shows on top of
// them:
//   - "Keys on <speaker>" over the six key tiles, and the tiles reachable by
//     keyboard with names that say key, speaker and station;
//   - Discover and Favorites as two tabs over the search box (Favorites is
//     the search box's own favourites mode);
//   - station rows whose actions name the station and the speaker, the
//     technical data in a details panel, and a row that reports what happened
//     to it (starting, playing, put on a key, did not play).
//
// Every export does nothing until the shell is mounted (state.ui2Shell), so the
// current layout is untouched. The shell can mount late (main.js retries on the
// first box-list refresh), so the chrome is built on the first call after that
// (ensureUi2Radio) rather than at a fixed point in the boot.

import { BrowserOpenURL, GetPresets } from '../../api.js';
import { t } from '../../i18n/index.js';
import { parsePresetConflict } from '../../presetmove.js';
import { keyLabel, keyNum } from '../../presetrows.js';
import { state } from '../../state.js';
import { speakerUnitName } from '../../unitname.js';
import { $, escapeHtml, friendlyErrorText, getBoxLabel } from '../../utils.js';
import { playVerdict, startingVerdict } from '../../shell2/feedback.js';
import { claimPlay, onPlayClaim, ownsPlay, playLine, playLineOutdated, playLinesToDrop } from '../../shell2/playclaim.js';
import { closeKeyCopyReview, keyCopyReviewSource } from '../../shell2/keycopyreview.js';
import { isFav, loadFavorites, loadFavStore, moveFavorite, toggleFav } from './favorites.js';
import { isPandoraFav, pandoraRowFromFav } from '../../pandorafav.js';
import { openPandoraPick, playPandoraRow } from './pandora.js';
import { putStationOnKey, showSlotPicker } from './picker.js';
import { doRefilter, openBoxWifiSetup, playStation, preferMp3SiblingForBox, renderSearchResults } from './search.js';
import { keyHoldsStation, stationKey, stationRowHTML, tabFor } from './ui2stations.js';
import { isKeyEditGesture, keyEditorSlot, openKeyEditor, syncKeyEditor } from './ui2keyedit.js';
import './ui2radio.css';
import { noSpeakersState, onStatesChange, speakersPhase } from '../../shell2/state.js';

// What each key tile reports in the preview (phase 5, rule 2 and 3): the last
// recall, save, rename, clear or pick of that key, per speaker and slot, in
// the tile's own status line. Kept across the tile rebuilds renderPresets
// does on every status change, so an answer stays until it was read. A done
// ("Key 4 on Kitchen saved") leaves after KEY_OK_FADE_MS: the key's own station
// and logo already say it, and a done that stayed for good read as a notice
// stuck on the key (discussion #2122). A warning or an error stays until the
// next action on that key replaces it.
const keyStatus = new Map();
const keyStatusId = (host, slot) => `${host}|${slot}`;
export const KEY_OK_FADE_MS = 6000;

let built = false;
// The list the rows were drawn from, for the delegated row handler.
let rows = [];
// The speaker the rows' actions were named for.
let rowsSpeaker = '';
// Per station (stationKey): what its row reports, and whether its details are
// open. Kept across repaints: a filter change or a star must not wipe a
// "did not play" the user has not read yet.
const status = new Map();
const open = new Set();
// The Discover mode to return to from Favorites (top list, search, Pandora).
let discoverMode = 'top';

const on = () => !!state.ui2Shell;
// speakerName names the speaker the keys belong to. Half of a live stereo pair
// is named as the pair, "Kitchen (stereo)", the way the sidebar names it
// (#1587, unitname.js); a pair name still being looked up repaints the keys
// when it lands.
const speakerName = (box = state.currentBox) => speakerUnitName(box, () => syncUi2Keys());

// ensureUi2Radio builds the preview's additions to the Radio view once the
// shell is mounted. Safe to call from any render path.
export function ensureUi2Radio() {
  if (!on() || built) return;
  const view = $('view-box');
  const presets = $('presets');
  const search = view ? view.querySelector('.search') : null;
  const head = view ? view.querySelector('.topbar-head') : null;
  const results = $('searchResults');
  if (!view || !presets || !search || !head || !results) return;
  built = true;
  // A play on a speaker (from a row here or a Recently played card) ends the
  // play line of every other row about that speaker.
  onPlayClaim((host, owner) => {
    const keep = String(owner || '').startsWith('radio:') ? owner.slice(6) : null;
    for (const key of playLinesToDrop(status, host, keep)) setStatus(key, null);
  });

  const title = document.createElement('h1');
  title.className = 'ui2-radio-title';
  title.textContent = t('ui2.nav.radio');
  head.insertBefore(title, head.firstChild);
  // Phase 5: the state of the speakers under the title (no speaker, none
  // chosen, only Bose originals), filled by fillUi2RadioState.
  const stateSlot = document.createElement('div');
  stateSlot.id = 'ui2RadioState';
  stateSlot.hidden = true;
  head.parentNode.insertBefore(stateSlot, head.nextSibling);
  onStatesChange(fillUi2RadioState);
  fillUi2RadioState();

  // The hold hint is said once here, not on every tile (ui2radio.css hides
  // the tiles' own line), and Transfer sits at the end of the same row, so
  // the keys take two rows of tiles and one line.
  const keys = document.createElement('div');
  keys.className = 'ui2-keys-head';
  keys.innerHTML = '<h2 class="ui2-keys-title" id="ui2KeysTitle"></h2>'
    + `<span class="ui2-keys-hint" id="ui2KeysHint">${escapeHtml(t('ui2.radio.keysHint'))}<span class="ui2-keys-sep"> · </span>${escapeHtml(t('ui2.radio.keysEditHint'))}</span>`;
  // A speaker with the second row of keys (#1110) shows its Once | Twice tabs
  // in this same line, after the heading, so the second row costs no height;
  // the empty-row explainer stays between the line and the keys.
  const rowTabs = $('presetRowTabs');
  presets.parentNode.insertBefore(keys, rowTabs || presets);
  if (rowTabs) keys.insertBefore(rowTabs, keys.querySelector('.ui2-keys-hint'));
  presets.setAttribute('role', 'group');
  presets.setAttribute('aria-labelledby', 'ui2KeysTitle');
  presets.setAttribute('aria-describedby', 'ui2KeysHint');
  const copyRow = view.querySelector('.preset-copy-row');
  if (copyRow) keys.appendChild(copyRow);

  wrapFilters(search);

  const tabs = document.createElement('div');
  tabs.className = 'ui2-radio-tabs';
  tabs.setAttribute('role', 'tablist');
  tabs.setAttribute('aria-label', t('ui2.radio.tabs'));
  tabs.innerHTML = ['discover', 'favorites'].map((id) => `<button type="button" class="ui2-radio-tab" role="tab" id="ui2RadioTab-${id}" data-tab="${id}" aria-controls="ui2RadioPanel">`
    + `${escapeHtml(t(id === 'discover' ? 'ui2.radio.discover' : 'ui2.radio.favorites'))}</button>`).join('');
  // The search field sits on the tab row, right of Discover and Favorites and
  // directly over Stream source and Filters, so the whole query reads in one
  // place (#1587: next to the title it sat a screen's height away from its
  // filters). It is the Music view's own row, moved (field, Search, Top list
  // and the Pandora switch keep their ids and their handlers), and it stays
  // outside the tablist; ui2radio.css shows it exactly when the row showed
  // before: with a speaker chosen, on Discover.
  const bar = document.createElement('div');
  bar.className = 'ui2-radio-bar';
  search.parentNode.insertBefore(bar, search);
  bar.appendChild(tabs);
  const searchRow = search.querySelector('.search-input-row');
  if (searchRow) bar.appendChild(searchRow);
  search.id = 'ui2RadioPanel';
  search.setAttribute('role', 'tabpanel');
  wireTabs(tabs);
  wireRows(results);

  syncUi2Keys();
  syncUi2RadioTabs();
}

// wrapFilters folds the Discover filters (country, language, sort, bitrate,
// the two checkboxes) into one "Filters" disclosure, closed by default, whose
// summary line names what is set. The selects and checkboxes are the Music
// view's own, moved, so every handler and saved choice keeps working. Each
// select's words go into a span above it (the classic colon dropped), so the
// pairs line up as columns.
function wrapFilters(search) {
  const filters = search.querySelector('.search-filters');
  if (!filters || $('ui2Filters')) return;
  const box = document.createElement('details');
  box.className = 'ui2-filters';
  box.id = 'ui2Filters';
  box.innerHTML = '<summary class="ui2-filters-head">'
    + `<span class="ui2-filters-title">${escapeHtml(t('ui2.radio.filters'))}</span>`
    + '<span class="ui2-filters-sum" id="ui2FiltersSum"></span></summary>';
  filters.parentNode.insertBefore(box, filters);
  box.appendChild(filters);
  filters.querySelectorAll('label').forEach((lab) => {
    if (!lab.querySelector('select')) {
      lab.classList.add('ui2-filter-check');
      return;
    }
    lab.classList.add('ui2-filter-field');
    for (const node of [...lab.childNodes]) {
      if (node.nodeType !== 3) continue;
      const words = node.textContent.replace(/[:：]\s*$/, '').trim();
      if (!words) { node.remove(); continue; }
      const span = document.createElement('span');
      span.className = 'ui2-filter-name';
      span.textContent = words;
      lab.replaceChild(span, node);
    }
  });
  filters.addEventListener('change', syncFilterSummary);
  syncFilterSummary();
}

// syncFilterSummary writes the active filters into the closed disclosure's
// line: a select that is not on its first choice ("all countries", "any")
// and each ticked checkbox, in the words the controls show.
export function syncFilterSummary() {
  if (!on()) return;
  const sum = $('ui2FiltersSum');
  if (!sum) return;
  const parts = [];
  for (const id of ['searchCountry', 'searchLang', 'searchOrder', 'searchBitrate']) {
    const el = $(id);
    if (!el || el.selectedIndex <= 0 || !el.options[el.selectedIndex]) continue;
    // "English (12000)": the station count is for choosing, not for the line.
    const words = el.options[el.selectedIndex].textContent.replace(/\s*\([\d.,\s]+\)\s*$/, '').trim();
    if (words) parts.push(words);
  }
  for (const id of ['searchOnlyOK', 'searchOnlyBose']) {
    const el = $(id);
    const lab = el && el.closest('label');
    if (el && el.checked && lab) parts.push(lab.textContent.trim());
  }
  sum.textContent = parts.join(' · ');
}

// syncUi2Keys names the speaker over the key tiles and makes the tiles work
// from the keyboard: the body of a tile with a station is a button (Enter or
// Space plays it, the same press the mouse does), its rename and clear icons
// are buttons too, and every name says which key on which speaker. The tile
// itself is a named group, so no button sits inside another. Called after
// every renderPresets.
export function syncUi2Keys() {
  if (!on()) return;
  ensureUi2Radio();
  const box = state.currentBox;
  const speaker = speakerName(box);
  // A review of a copy of keys belongs to the speaker it was opened for. Any
  // path that changed the chosen speaker (the sidebar, a speaker removed, the
  // setup flow) repaints the keys, so this is where a stale one goes.
  const reviewing = keyCopyReviewSource();
  if (reviewing && (!box || box.host !== reviewing)) closeKeyCopyReview();
  const title = $('ui2KeysTitle');
  if (title) title.textContent = speaker ? t('ui2.radio.keysOn', { name: speaker }) : '';
  const grid = $('presets');
  if (!grid) return;
  // The heading names the keys; on a two-row speaker the grid is the panel of
  // the Once | Twice tabs instead (presettiles.js), which name the speaker too.
  if (grid.getAttribute('role') !== 'tabpanel') {
    grid.setAttribute('role', 'group');
    grid.setAttribute('aria-labelledby', 'ui2KeysTitle');
  }
  grid.querySelectorAll('.preset').forEach((tile) => {
    // renderPresets builds new tiles each time; a tile already named here
    // only gets its labels refreshed below, never a second handler.
    const fresh = !tile.dataset.ui2Key;
    tile.dataset.ui2Key = '1';
    const slot = parseInt(tile.dataset.slot, 10);
    keyStatusLine(tile, box, slot);
    // "3" on the first row, "3 · 2×" on the second (#1110).
    const n = keyNum(slot, t);
    const body = tile.querySelector('.preset-body');
    if (fresh) wireKeyEdit(tile, slot);
    if (!body) {
      // An empty key has nothing to play: it is one button that opens its
      // choices (ui2keyedit.js), the panel it controls.
      tile.setAttribute('role', 'button');
      tile.setAttribute('aria-label', t('ui2.radio.keyEmpty', { n, speaker }));
      tile.setAttribute('aria-describedby', 'ui2KeysHint');
      tile.setAttribute('aria-controls', 'ui2KeyEdit');
      tile.setAttribute('aria-expanded', keyEditorSlot() === slot ? 'true' : 'false');
      tile.tabIndex = 0;
      if (fresh) {
        tile.addEventListener('keydown', (e) => {
          if (e.target !== tile || (e.key !== 'Enter' && e.key !== ' ')) return;
          e.preventDefault();
          openKeyEditor(slot);
        });
      }
      return;
    }
    tile.setAttribute('role', 'group');
    tile.setAttribute('aria-label', keyLabel(slot, t));
    // The logo only repeats the name.
    body.querySelectorAll('img').forEach((img) => { if (!img.hasAttribute('alt')) img.alt = ''; });
    // The button's name holds everything it shows (name, rate, state), so a
    // voice command that reads the tile finds it.
    const shown = body.textContent.replace(/\s+/g, ' ').trim();
    body.setAttribute('aria-label', t('ui2.radio.keyLabel', { n, speaker, name: shown }));
    if (!fresh) return;
    body.setAttribute('role', 'button');
    // The hint over the grid says how to change the key; it is read with
    // the key, not only on the way into the grid.
    body.setAttribute('aria-describedby', 'ui2KeysHint');
    body.setAttribute('aria-keyshortcuts', 'Shift+Enter');
    body.tabIndex = 0;
    // The tile is drawn before syncUi2Keys runs, and a speaker's own key has
    // no hold bar in its markup; the preview's hold fills one on every key.
    if (!tile.querySelector('.long-press-bar')) {
      const bar = document.createElement('div');
      bar.className = 'long-press-bar';
      tile.appendChild(bar);
    }
    body.addEventListener('keydown', (e) => {
      if (e.target !== body || (e.key !== 'Enter' && e.key !== ' ')) return;
      // Shift+Enter opens the key's choices (wireKeyEdit), never a play.
      if (e.shiftKey) return;
      e.preventDefault();
      // The tile's own press path (presettiles.js attachPresetHandlers): a
      // short press plays, a box-native key recalls, a lost key explains.
      body.dispatchEvent(new MouseEvent('mousedown', { bubbles: true, button: 0 }));
      body.dispatchEvent(new MouseEvent('mouseup', { bubbles: true, button: 0 }));
    });
    const chrome = [['.ren', 'ui2.radio.keyRename'], ['.del', 'ui2.radio.keyClear']];
    for (const [sel, key] of chrome) {
      const el = tile.querySelector(sel);
      if (!el) continue;
      const name = t(key, { n, speaker });
      el.setAttribute('role', 'button');
      el.setAttribute('aria-label', name);
      el.title = name;
      el.tabIndex = 0;
      el.addEventListener('keydown', (e) => {
        if (e.key !== 'Enter' && e.key !== ' ') return;
        e.preventDefault();
        e.stopPropagation();
        el.click();
      });
    }
  });
  // The choices of a key follow the rebuilt grid (another speaker closes them).
  syncKeyEditor();
  // A row that was sent but not yet playing turns "Playing" once the status
  // poll (which rebuilt these tiles) says the speaker plays it.
  upgradeSentRows();
  // Another speaker was chosen: the rows' actions name the new one.
  if (rows.length && speaker !== rowsSpeaker && state.searchLastMode !== 'pandora') renderSearchResults();
  // Discover starts with an empty list, as the current layout does: no list
  // is fetched on its own here. A top list that filled Radio at every start
  // read as the last search coming back after the app was closed
  // (discussion #1587); the search field and Top list are right above it.
}

// wireKeyEdit gives a key tile the keyboard's way to its choices
// (ui2keyedit.js): Shift+Enter, the context-menu key or Shift+F10. A right
// click or a long touch (the browser's context menu) is the tile's press
// path's own (presettiles.js attachPresetHandlers), because it has to end the
// press it interrupts or the release would also play the key.
function wireKeyEdit(tile, slot) {
  tile.addEventListener('keydown', (e) => {
    if (!isKeyEditGesture(e)) return;
    e.preventDefault();
    e.stopPropagation();
    openKeyEditor(slot);
  });
}

// keyFocusMark notes which control of the key tiles has the keyboard before
// renderPresets rebuilds them (the grid starts with innerHTML = ''): the slot
// and whether it was the tile body, its rename or its clear icon.
export function keyFocusMark() {
  if (!on() || typeof document === 'undefined') return null;
  const grid = $('presets');
  const a = document.activeElement;
  if (!grid || !a || !grid.contains(a)) return null;
  const tile = a.closest('.preset');
  if (!tile) return null;
  const part = a.classList.contains('ren') ? 'ren' : a.classList.contains('del') ? 'del' : 'body';
  return { slot: tile.dataset.slot, part };
}

// restoreKeyFocus puts the keyboard back on the same control of the rebuilt
// tile, after syncUi2Keys made it focusable. A tile that lost the control (a
// key cleared meanwhile) takes the focus itself.
export function restoreKeyFocus(mark) {
  if (!mark || !on()) return;
  const grid = $('presets');
  if (!grid) return;
  const tile = [...grid.querySelectorAll('.preset')].find((el) => el.dataset.slot === mark.slot);
  if (!tile) return;
  const sel = mark.part === 'ren' ? '.ren' : mark.part === 'del' ? '.del' : '.preset-body[role="button"]';
  let el = tile.querySelector(sel) || tile.querySelector('.preset-body[role="button"]');
  // An empty key is a button of its own in the Tab order; any other tile
  // without a control only takes the focus back.
  if (!el && tile.getAttribute('role') === 'button') el = tile;
  if (!el) { tile.tabIndex = -1; el = tile; }
  try { el.focus({ preventScroll: true }); } catch { el.focus(); }
}

// keyStatusLine gives a tile its status line (role=status), filled with what
// that key of that speaker last reported. Each rebuilt tile gets a new line;
// the words in it are the kept ones, so nothing is read out twice.
function keyStatusLine(tile, box, slot) {
  let line = tile.querySelector('.ui2-key-status');
  if (!line) {
    line = document.createElement('p');
    line.setAttribute('role', 'status');
    tile.appendChild(line);
  }
  const st = box ? keyStatus.get(keyStatusId(box.host, slot)) : null;
  line.className = `ui2-key-status${st && st.kind ? ` is-${st.kind}` : ''}`;
  line.textContent = (st && st.text) || '';
}

// keyReport is the report hook a key action takes in the preview: report(text,
// kind) writes the answer into that key's status line (kind busy, ok, warn or
// error; a null text clears it). The line belongs to the speaker the action
// was for, so an answer that arrives after another speaker was chosen waits
// for that speaker's tiles. Null without the shell: every key action then
// keeps its toasts and dialogs exactly as before.
export function keyReport(slot, box = state.currentBox) {
  if (!on() || !box || !(slot > 0)) return null;
  const id = keyStatusId(box.host, slot);
  const host = box.host;
  const paint = () => {
    if (!state.currentBox || state.currentBox.host !== host) return;
    const tile = [...document.querySelectorAll('#presets .preset')].find((el) => parseInt(el.dataset.slot, 10) === slot);
    if (tile) keyStatusLine(tile, state.currentBox, slot);
  };
  return (text, kind = 'ok') => {
    const entry = text ? { kind, text } : null;
    if (entry) keyStatus.set(id, entry); else keyStatus.delete(id);
    paint();
    // Only this done leaves: a newer answer on the key has replaced the entry
    // and keeps its own time.
    if (entry && kind === 'ok') {
      setTimeout(() => {
        if (keyStatus.get(id) !== entry) return;
        keyStatus.delete(id);
        paint();
      }, KEY_OK_FADE_MS);
    }
  };
}

// keyStatusOf is what a key's status line says now ({ kind, text }), for the
// checks.
export function keyStatusOf(slot, box = state.currentBox) {
  return box ? keyStatus.get(keyStatusId(box.host, slot)) || null : null;
}

// transferReport is the report hook of the Transfer button in the preview:
// report(text, kind) writes the result into the line under the button
// (role=status) instead of a toast or the error dialog. Null without the
// shell.
export function transferReport() {
  if (!on()) return null;
  const btn = $('presetTransferBtn');
  if (!btn) return null;
  return (text, kind = 'ok') => {
    let line = $('ui2XferStatus');
    if (!line) {
      line = document.createElement('p');
      line.id = 'ui2XferStatus';
      line.setAttribute('role', 'status');
      btn.insertAdjacentElement('afterend', line);
    }
    line.className = `ui2-xfer-status${kind ? ` is-${kind}` : ''}`;
    line.textContent = text || '';
  };
}

// syncUi2RadioTabs marks the tab that matches what the search box shows
// (tabFor) and lets the panel hide what only Discover has (the search field,
// the filters, the genres). Called from renderSearchResults.
export function syncUi2RadioTabs() {
  if (!on()) return;
  ensureUi2Radio();
  const panel = $('ui2RadioPanel');
  if (!panel) return;
  const cur = tabFor(state.searchLastMode);
  if (cur === 'discover' && state.searchLastMode) discoverMode = state.searchLastMode;
  document.querySelectorAll('.ui2-radio-tab').forEach((tab) => {
    const sel = tab.dataset.tab === cur;
    tab.setAttribute('aria-selected', sel ? 'true' : 'false');
    tab.tabIndex = sel ? 0 : -1;
    tab.classList.toggle('is-active', sel);
  });
  panel.dataset.ui2Tab = cur;
  panel.setAttribute('aria-labelledby', `ui2RadioTab-${cur}`);
  // A saved country or language arrives with the first list.
  syncFilterSummary();
}

// openUi2RadioTab opens Discover or Favorites as a click on the tab does (the
// empty Favorites list's "Open Discover"), and puts the keyboard on the tab.
export function openUi2RadioTab(id) {
  if (!on()) return;
  openTab(id);
  const tab = $(`ui2RadioTab-${id}`);
  if (tab) tab.focus();
}

function openTab(id) {
  if (tabFor(state.searchLastMode) === id) return;
  if (id === 'favorites') {
    loadFavorites();
  } else {
    state.searchLastMode = discoverMode || 'top';
    const pandora = $('pandoraModeBtn');
    if (state.searchLastMode === 'pandora' && pandora) pandora.click();
    else doRefilter();
  }
  syncUi2RadioTabs();
}

// wireTabs: a click or Enter opens a tab; the arrow keys, Home and End move
// between the two and open the one they land on (automatic activation).
function wireTabs(list) {
  list.addEventListener('click', (e) => {
    const tab = e.target.closest('.ui2-radio-tab');
    if (tab) openTab(tab.dataset.tab);
  });
  list.addEventListener('keydown', (e) => {
    const tabs = [...list.querySelectorAll('.ui2-radio-tab')];
    const at = tabs.indexOf(e.target.closest('.ui2-radio-tab'));
    if (at < 0) return;
    const rtl = getComputedStyle(list).direction === 'rtl';
    let next = -1;
    if (e.key === (rtl ? 'ArrowLeft' : 'ArrowRight')) next = (at + 1) % tabs.length;
    else if (e.key === (rtl ? 'ArrowRight' : 'ArrowLeft')) next = (at - 1 + tabs.length) % tabs.length;
    else if (e.key === 'Home') next = 0;
    else if (e.key === 'End') next = tabs.length - 1;
    if (next < 0) return;
    e.preventDefault();
    tabs[next].focus();
    openTab(tabs[next].dataset.tab);
  });
}

// renderUi2Stations draws the station list of the preview into the results
// box (search.js renderSearchResults hands over here when the shell is on).
export function renderUi2Stations(res, list, hintHtml) {
  // The same station twice (the same entry, or a list that holds it twice)
  // is one row: two rows would share one status line and both say "Playing".
  list = uniqueStations(list);
  rows = list;
  const speaker = speakerName();
  rowsSpeaker = speaker;
  // The Favorites tab moves its rows up and down (#1519).
  const favTab = state.searchLastMode === 'favorites';
  res.innerHTML = `${hintHtml}<ul class="ui2-st-list">${list.map((s, i) => {
    const key = stationKey(s);
    const move = favTab ? { up: i > 0, down: i < list.length - 1 } : null;
    return stationRowHTML(s, i, { speaker, fav: isFav(s), open: open.has(key), status: status.get(key) || null, move });
  }).join('')}</ul>`;
  res.querySelectorAll('.ui2-st').forEach((li) => rowFix(li, status.get(li.dataset.key) || null));
}

// uniqueStations drops every later row of a station already in the list
// (same stationKey), keeping the order.
export function uniqueStations(list) {
  const seen = new Set();
  return (list || []).filter((s) => {
    const key = stationKey(s);
    if (!key) return true;
    if (seen.has(key)) return false;
    seen.add(key);
    return true;
  });
}

// rowOwner is a row's name in the play claims (shell2/playclaim.js).
const rowOwner = (key) => `radio:${key}`;

// setStatus records what a station's row reports and repaints only that line,
// so focus and the open details stay where they are.
function setStatus(key, st) {
  if (st) status.set(key, st);
  else status.delete(key);
  const li = [...document.querySelectorAll('#searchResults .ui2-st')].find((el) => el.dataset.key === key);
  const line = li && li.querySelector('.ui2-st-status');
  if (!line) return;
  // The same element, only its class and text: a live region that is
  // replaced arrives already holding its words, and is not read out.
  line.className = `ui2-st-status${st && st.kind ? ` is-${st.kind}` : ''}`;
  line.textContent = (st && st.text) || '';
  rowFix(li, st);
}

// rowFix puts the way out of a row's problem next to its status line: for a
// speaker without internet, a button to that speaker's Wi-Fi. Every other
// status has none, and a row whose status changed loses the button.
function rowFix(li, st) {
  const old = li.querySelector('.ui2-st-fix');
  const box = st && st.wifiHost ? (state.boxes || []).find((b) => b && b.host === st.wifiHost) : null;
  if (!box) { if (old) old.remove(); return; }
  if (old && old.dataset.host === box.host) return;
  if (old) old.remove();
  const line = li.querySelector('.ui2-st-status');
  if (!line) return;
  const btn = document.createElement('button');
  btn.type = 'button';
  btn.className = 'u-btn u-btn--secondary ui2-st-fix';
  btn.dataset.act = 'wifi';
  btn.dataset.host = box.host;
  const play = li.querySelector('[data-act="play"]');
  if (play) btn.dataset.i = play.dataset.i;
  btn.textContent = t('ui2.feedback.wifiOf', { speaker: getBoxLabel(box) });
  line.insertAdjacentElement('afterend', btn);
}

// upgradeSentRows turns a row that says "Sent to Kitchen. It has not started
// yet." into "Playing on Kitchen" once the speaker reports that it plays that
// station, and only then (rule 2).
// A "Playing" line whose station the speaker no longer plays (another
// controller or a key switched it) is dropped on the same poll, so only the
// row of what the speaker plays says "Playing".
function upgradeSentRows() {
  const box = state.currentBox;
  if (!box || state.nowPlayState !== 'PLAY_STATE' || !state.nowLocation) return;
  const now = { host: box.host, playState: state.nowPlayState, location: state.nowLocation, name: state.nowName };
  for (const [key, st] of [...status]) {
    if (playLineOutdated(st, now)) { setStatus(key, null); continue; }
    const p = st && st.pending;
    if (!p || p.host !== box.host) continue;
    if (state.nowLocation === p.url || state.nowName === p.name) {
      if (!ownsPlay(p.host, rowOwner(key))) { setStatus(key, null); continue; }
      setStatus(key, playLine(playVerdict(p.speaker, true), p.host, p));
    }
  }
}

// wireRows handles the row buttons, delegated, so a repaint never loses one.
// Rows of the current layout and the Pandora list keep their own handlers.
function wireRows(res) {
  res.addEventListener('click', (e) => {
    const btn = e.target.closest('.ui2-st [data-act]');
    if (!btn || !res.contains(btn)) return;
    const s = rows[parseInt(btn.dataset.i, 10)];
    if (!s) return;
    e.preventDefault();
    e.stopPropagation();
    const act = btn.dataset.act;
    if (act === 'play') playRow(s);
    else if (act === 'fav') favRow(s, btn);
    else if (act === 'key') putOnKey(s);
    else if (act === 'details') toggleDetails(s, btn);
    else if (act === 'move') moveRow(btn);
    else if (act === 'site' && /^https?:\/\//i.test(s.homepage || '')) BrowserOpenURL(s.homepage);
    else if (act === 'wifi') openBoxWifiSetup((state.boxes || []).find((b) => b && b.host === btn.dataset.host));
  });
}

// playRow plays through the Music view's own playStation (its fallbacks to
// another entry of the same station included) and tells the row what came of
// it. "Playing" only once the speaker reports it; a station that did not play
// says why, in its row.
async function playRow(s) {
  const key = stationKey(s);
  const box = state.currentBox;
  const speaker = speakerName();
  if (isPandoraFav(s)) { playPandoraFavRow(s, key, box, speaker); return; }
  const url = s.url_resolved || s.url;
  const host = box ? box.host : '';
  const what = { url, name: s.name };
  const owner = rowOwner(key);
  setStatus(key, playLine(startingVerdict(speaker), host, what));
  claimPlay(host, owner);
  let failed = false;
  const ok = await playStation(s, {
    report: (msg, kind, onBox) => {
      // Another row took the speaker over meanwhile: its line is the one.
      if (!ownsPlay(host, owner)) return;
      if (kind === 'info') { setStatus(key, playLine({ kind: 'busy', text: msg }, host, what)); return; }
      failed = true;
      // The speaker has no internet: the row says so, with its Wi-Fi as the
      // way out (no modal, rule 3).
      if (kind === 'nointernet') { setStatus(key, { kind: 'error', text: msg, wifiHost: onBox ? onBox.host : '' }); return; }
      setStatus(key, { kind: 'error', text: t('ui2.radio.playFailed', { speaker, reason: msg }) });
    },
  });
  if (failed) return;
  // Not ok without a report: the speaker was switched meanwhile, nothing to
  // say. Nor when another row started a play on this speaker meanwhile.
  if (!ok || !ownsPlay(host, owner)) { setStatus(key, null); return; }
  const playing = state.nowPlayState === 'PLAY_STATE' && !!state.nowLocation
    && (state.nowLocation === url || state.nowName === s.name);
  // Sent is not playing: the speaker took the station but does not report it
  // yet. The status poll upgrades the line once it does (upgradeSentRows).
  const verdict = playLine(playVerdict(speaker, playing), host, what);
  if (!playing && box) verdict.pending = { host: box.host, url, name: s.name, speaker };
  setStatus(key, verdict);
}

// playPandoraFavRow starts a Pandora favourite (#1663) the way the Pandora list
// does, on the speaker's own Pandora client, and tells the row what came of it.
async function playPandoraFavRow(s, key, box, speaker) {
  const host = box ? box.host : '';
  const what = { url: '', name: s.name };
  const owner = rowOwner(key);
  setStatus(key, playLine(startingVerdict(speaker), host, what));
  claimPlay(host, owner);
  let failed = false;
  const ok = await playPandoraRow(pandoraRowFromFav(s), (msg) => {
    if (!ownsPlay(host, owner)) return;
    failed = true;
    setStatus(key, { kind: 'error', text: t('ui2.radio.playFailed', { speaker, reason: msg }) });
  });
  if (failed) return;
  if (!ok || !ownsPlay(host, owner)) { setStatus(key, null); return; }
  const verdict = playLine(playVerdict(speaker, false), host, what);
  if (box) verdict.pending = { host: box.host, url: '', name: s.name, speaker };
  setStatus(key, verdict);
}

// moveRow moves a favourite one place up or down (#1519) and keeps the
// keyboard on the same button of the moved row, so the next press moves it
// on. A button at the end of the list does nothing.
function moveRow(btn) {
  if (btn.getAttribute('aria-disabled') === 'true') return;
  const i = parseInt(btn.dataset.i, 10);
  const dir = parseInt(btn.dataset.dir, 10);
  const next = moveFavorite(rows, i, dir);
  if (!next) return;
  state.searchResults = next;
  renderSearchResults();
  const sel = (n, d) => `#searchResults .ui2-st-move[data-i="${n}"][data-dir="${d}"]`;
  let target = document.querySelector(sel(i + dir, dir));
  if (target && target.getAttribute('aria-disabled') === 'true') target = document.querySelector(sel(i + dir, -dir)) || target;
  if (target) target.focus();
}

function favRow(s, btn) {
  const nowFav = toggleFav(s);
  if (state.searchLastMode === 'favorites' && !nowFav) {
    // Unstarred on the Favorites tab: the row leaves the list. Focus goes to
    // the star of the row that took its place, or to the tab.
    const at = parseInt(btn.dataset.i, 10);
    state.searchResults = loadFavStore();
    renderSearchResults();
    const next = document.querySelectorAll('#searchResults .ui2-st-fav');
    const target = next[Math.min(at, next.length - 1)] || $('ui2RadioTab-favorites');
    if (target) target.focus();
    return;
  }
  const name = s.name || t('search.unnamed');
  const label = t(nowFav ? 'ui2.radio.favRemove' : 'ui2.radio.favAdd', { name });
  btn.classList.toggle('is-fav', nowFav);
  btn.setAttribute('aria-pressed', nowFav ? 'true' : 'false');
  btn.setAttribute('aria-label', label);
  btn.title = label;
  btn.innerHTML = `<span aria-hidden="true">${nowFav ? '&#9733;' : '&#9734;'}</span>`;
}

function toggleDetails(s, btn) {
  const key = stationKey(s);
  const panel = document.getElementById(btn.getAttribute('aria-controls'));
  const show = btn.getAttribute('aria-expanded') !== 'true';
  if (show) open.add(key); else open.delete(key);
  btn.setAttribute('aria-expanded', show ? 'true' : 'false');
  if (panel) panel.hidden = !show;
  const li = btn.closest('.ui2-st');
  if (li) li.classList.toggle('is-open', show);
}

// putOnKey opens the shared slot picker for the selected speaker, named in its
// title and on every key, and writes the station the way openPick does. The
// row says "done" only after the preset list read back from the speaker holds
// the station on that key. A key already holding the station elsewhere is
// the picker's own move offer (the error goes back to showSlotPicker); any
// other refusal stays in the row.
function putOnKey(s) {
  const box = state.currentBox;
  if (!box) return;
  // A Pandora favourite goes on a key the way its Pandora list row does.
  if (isPandoraFav(s)) { openPandoraPick(pandoraRowFromFav(s)); return; }
  const speaker = speakerName(box);
  const key = stationKey(s);
  const name = s.name || t('search.unnamed');
  const station = preferMp3SiblingForBox(s, state.searchResults);
  showSlotPicker({
    title: t('ui2.radio.putOnKeyLabel', { name, speaker }),
    subtitle: t('ui2.radio.pickSub', { speaker }),
    box,
    onPick: async (n) => {
      const url = station.url_resolved || station.url;
      setStatus(key, { kind: 'busy', text: t('ui2.radio.saving', { n, speaker }) });
      lockPicker(true);
      try {
        await putStationOnKey(box, n, station);
      } catch (err) {
        lockPicker(false);
        if (parsePresetConflict(err)) { setStatus(key, null); throw err; }
        setStatus(key, { kind: 'error', text: t('ui2.radio.saveFailed', { n, speaker, error: friendlyErrorText(String((err && err.message) || err || '')) }) });
        return;
      }
      lockPicker(false);
      let fresh = null;
      try { fresh = await GetPresets(box.host, box.port); } catch { fresh = null; }
      setStatus(key, keyHoldsStation(fresh, n, station, url)
        ? { kind: 'ok', text: t('ui2.radio.saved', { n, speaker }) }
        : { kind: 'warn', text: t('ui2.radio.notConfirmed', { n, speaker }) });
    },
  });
  nameSlots(speaker);
}

// nameSlots gives each key in the open picker a name with the speaker in it.
function nameSlots(speaker) {
  const grid = $('pickGrid');
  if (!grid) return;
  grid.querySelectorAll('.pick-slot').forEach((b, i) => {
    const n = i + 1;
    const p = (state.presets || []).find((x) => x.slot === n);
    b.type = 'button';
    b.setAttribute('aria-label', p
      ? t('ui2.radio.pickSlot', { n, speaker, name: p.name || '' })
      : t('ui2.radio.pickSlotEmpty', { n, speaker }));
  });
}

// lockPicker keeps a second key from being pressed while the first one is on
// its way to the speaker.
function lockPicker(lock) {
  const grid = $('pickGrid');
  if (!grid) return;
  grid.setAttribute('aria-busy', lock ? 'true' : 'false');
  // aria-disabled, not disabled: a disabled key would drop the focus to the
  // page. The picker ignores a press on a key marked so.
  grid.querySelectorAll('.pick-slot').forEach((b) => {
    if (lock) b.setAttribute('aria-disabled', 'true'); else b.removeAttribute('aria-disabled');
  });
}

// fillUi2RadioState is the Radio view without a speaker to play on (phase 5,
// no dead ends): no speaker yet (searching, none found, the search failed),
// every speaker unreachable, speakers but none chosen (Go to the speaker
// list), or only Bose originals (Set up STR). Empty and hidden while a
// speaker is chosen. Repainted when the speakers change (state.js
// onStatesChange), only when what it says changed.
function fillUi2RadioState() {
  const slot = $('ui2RadioState');
  if (!slot || !on()) return;
  const boxes = (state.boxes || []).filter((b) => b && b.host);
  let html = '';
  if (boxes.length && boxes.every((b) => b.kind === 'stock')) {
    html = noSpeakersState('none', {
      id: 'ui2RadioStateCard', title: t('speaker.stockConfirmTitle'), body: t('speaker.stockTooltip'), actions: ['setup'], level: 2,
    });
  } else {
    const p = speakersPhase({ boxes, currentBox: state.currentBox, discovery: state.discovery });
    if (p.phase) html = noSpeakersState(p.phase, { id: 'ui2RadioStateCard', error: p.error, level: 2 });
  }
  slot.hidden = !html;
  if (slot.dataset.sig === html) return;
  if (slot.querySelector('.u-connect-input') && slot.querySelector('.u-connect-input').value) return;
  slot.dataset.sig = html;
  slot.innerHTML = html;
}
