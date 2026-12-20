// views/music/ui2radio.js: the Radio view of the UI 2.0 preview (#1286 phase 2,
// docs/UI-2.0.md).
//
// Not a second Radio: the preview reuses the Music view's own nodes, state and
// paths (the key tiles, the search box, playStation, the favourites store, the
// slot picker), and this module only adds what the preview shows on top of
// them:
//   - "Keys" over the six key tiles, with Transfer and the "More key actions"
//     menu (Print stickers) at the end of that line, and the tiles reachable
//     by keyboard with names that say key, speaker and station;
//   - the search row moved over the list, with Favorites as a list button
//     after Top list, in the current layout's order (Favorites is the search
//     box's own favourites mode, discussion #2255), and the filter panel
//     (filterpanel.js) right under it (#1587);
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
import { DETAIL_SEP } from '../../presetdetails.js';
import { keyLabel, keyNum } from '../../presetrows.js';
import { state } from '../../state.js';
import { speakerUnitName } from '../../unitname.js';
import { $, escapeHtml, friendlyErrorText, getBoxLabel, rowsHTML } from '../../utils.js';
import { KEY_NOTE_FADE_MS, OK_FADE_MS, fadeOk, playVerdict, startingVerdict, verdictFromPlayState } from '../../shell2/feedback.js';
import { folderKeyFromPresets, isFolderKeyRefusal, isLibraryFav, libraryFavCard } from '../../libraryfav.js';
import { strBoxes } from '../../boxes.js';
import { replayLibraryCard } from '../recent.js';
import { nowPlayingSig, waitForPlayState } from '../library.js';
import { claimPlay, onPlayClaim, ownsPlay, playLine, playLineOutdated, playLinesToDrop } from '../../shell2/playclaim.js';
import { closeKeyCopyReview, keyCopyReviewSource } from '../../shell2/keycopyreview.js';
import { isFav, loadFavStore, moveFavoriteTo, toggleFav } from './favorites.js';
import { keyBlockOn } from './keyblocks.js';
import { isPandoraFav, pandoraRowFromFav } from '../../pandorafav.js';
import { openPandoraPick, playPandoraRow } from './pandora.js';
import { putStationOnKey, showSlotPicker } from './picker.js';
import { openBoxWifiSetup, playStation, preferMp3SiblingForBox, renderSearchResults } from './search.js';
import { clampShift, dragScrollSpeed, dropIndex, gapShift, keyHoldsStation, reorderKeyAction, reorderTarget, revealScroll, stationKey, stationRowHTML, tabFor, zoomFactor } from './ui2stations.js';
import { isKeyEditGesture, keyEditorSlot, openKeyEditor, syncKeyEditor } from './ui2keyedit.js';
import { KEY_ACTIONS_BOX, KEY_ACTIONS_MENU, TRANSFER_BTN, UI2_RADIO_TRANSFER_ITEM, radioTransferItemHTML } from './keysmenu.js';
import './ui2radio.css';
import { noSpeakersState, onStatesChange, speakersPhase } from '../../shell2/state.js';

// What each key tile reports in the preview (phase 5, rule 2 and 3): the last
// recall, save, rename, clear or pick of that key, per speaker and slot, in
// the tile's own status line. Kept across the tile rebuilds renderPresets
// does on every status change, so an answer stays until it was read. A done
// ("Key 4 on Kitchen saved") leaves after KEY_OK_FADE_MS, the app's one time
// for a success (feedback.js OK_FADE_MS, discussion #1587): the key's own station
// and logo already say it, and a done that stayed for good read as a notice
// stuck on the key (discussion #2122). A warning or an error leaves after
// KEY_NOTE_FADE_MS, long enough to read a key's notice: it is the answer
// to one action, not a state of the key. A warning that stayed for good was
// still on the key half an hour after a Spotify save (discussion #2434), next
// to the "Blocked" badge that does describe the key and stays while it is
// true (spotifykeyblock.js). Any answer also leaves the moment the key's
// content or its badge changes (keyContentSig): it was about what the key
// held then. Only "saving" stays, until its verdict replaces it.
const keyStatus = new Map();
const keyStatusId = (host, slot) => `${host}|${slot}`;
export const KEY_OK_FADE_MS = OK_FADE_MS;
export { KEY_NOTE_FADE_MS };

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
// The favourite the arrow keys move (stationKey; discussion #2278): picked by
// a click on its row or by its handle taking the keyboard, kept across the
// repaint every move does, so it stays selected where it went.
let selectedKey = '';

const on = () => !!state.ui2Shell;
// speakerName names the speaker the keys belong to. Half of a live stereo pair
// is named as the pair, "Kitchen (stereo)", the way the sidebar names it
// (#1587, unitname.js); a pair name still being looked up repaints the keys
// when it lands.
const speakerName = (box = state.currentBox) => speakerUnitName(box, () => syncUi2Keys());

// ui2KeysHeadHTML is the head line over the keys: the heading "Keys" and the
// keys' description for a screen reader. The "More key actions" menu
// (Transfer, Print stickers) joins it before the description and so ends the
// line (placeRadioKeyActions).
export function ui2KeysHeadHTML() {
  return '<h2 class="ui2-keys-title" id="ui2KeysTitle"></h2>'
    + `<span class="visually-hidden" id="ui2KeysHint"><span>${escapeHtml(t('ui2.radio.keysHint'))}</span> <span>${escapeHtml(t('ui2.radio.keysEditHint'))}</span></span>`;
}

// placeRadioKeyActions moves the "More key actions" menu (#keyActions;
// keysmenu.js) from the classic row under the keys to the end of the keys'
// head line and puts Transfer into it as its first entry, before Print
// stickers. It is the one menu of the page, moved and not copied: its ids,
// its keyboard handling (wireKeyActionsMenu) and its out-of-date dot
// (stickers/dialog.js syncStickerEntry) stay one, and the key editor does not
// take it (it shows Transfer and Print stickers as buttons of their own).
// Transfer is an entry here, not a button: one menu at the end of the line
// keeps the page quiet, and the entry runs the same flow as Transfer on
// Speakers > Keys and alarms (presets.js startTransfer, wired by
// wirePresetTransferRow). A call that finds the menu there moves nothing, so
// a menu that has the keyboard keeps it.
export function placeRadioKeyActions() {
  const head = document.querySelector('#view-box .ui2-keys-head');
  const menu = $(KEY_ACTIONS_BOX);
  const list = $(KEY_ACTIONS_MENU);
  if (!head || !menu || !list) return;
  if (!$(UI2_RADIO_TRANSFER_ITEM)) list.insertAdjacentHTML('afterbegin', radioTransferItemHTML());
  if (menu.parentNode === head) return;
  const hint = $('ui2KeysHint');
  head.insertBefore(menu, hint && hint.parentNode === head ? hint : null);
}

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

  // One line over the keys: the heading, on a two-row speaker its Once |
  // Twice tabs, and the "More key actions" menu at its end, so the keys take
  // two rows of tiles and one line. The menu is the classic row's own, moved
  // here with Transfer added as its first entry, before Print stickers
  // (placeRadioKeyActions); the rest of that row stays hidden (ui2radio.css),
  // its Transfer button goes to the key editor (shell2/speakers/keyeditor.js
  // placeKeyActions, discussion #2350). How the keys work (what they are,
  // hold to save, right-click or Shift+Enter to change one) is onboarding: it
  // lives in Help and info (discussion #2272). The tiles keep it as their
  // description for a screen reader, out of sight; ui2radio.css hides the
  // tiles' own line too.
  const keys = document.createElement('div');
  keys.className = 'ui2-keys-head';
  keys.innerHTML = ui2KeysHeadHTML();
  // A speaker with the second row of keys (#1110) shows its Once | Twice tabs
  // in this same line, after the heading, so the second row costs no height;
  // the empty-row explainer stays between the line and the keys.
  const rowTabs = $('presetRowTabs');
  presets.parentNode.insertBefore(keys, rowTabs || presets);
  if (rowTabs) keys.insertBefore(rowTabs, keys.querySelector('#ui2KeysHint'));
  placeRadioKeyActions();
  presets.setAttribute('role', 'group');
  presets.setAttribute('aria-labelledby', 'ui2KeysTitle');
  presets.setAttribute('aria-describedby', 'ui2KeysHint');

  // The search row sits directly over the list, with the filter button right
  // of the field and the filter panel under it, so the whole query reads in
  // one place (#1587: next to the title it sat a screen's height away from
  // its filters). It is the Music view's own row, moved:
  // field, Search, Top list, Favorites and Pandora keep their ids, their
  // handlers and the current layout's order, so the lists that are not an
  // answer to the field sit together right of it (discussion #2255: Favorites
  // was a tab left of the field, apart from Top list and Pandora).
  // ui2radio.css shows the row exactly when it showed before: with a speaker
  // chosen.
  const bar = document.createElement('div');
  bar.className = 'ui2-radio-bar';
  search.parentNode.insertBefore(bar, search);
  const searchRow = search.querySelector('.search-input-row');
  if (searchRow) bar.appendChild(searchRow);
  placeFilterPanel(bar);
  search.id = 'ui2RadioPanel';
  // Favorites is there before the first star: its empty list says how to
  // keep a station (favorites.js updateFavModeBtn keeps it so).
  const fav = $('favModeBtn');
  if (fav) fav.classList.remove('hidden');
  // Where a moved favourite says its new place (wireReorder): outside the
  // list, which every move draws anew.
  const live = document.createElement('p');
  live.id = 'ui2FavLive';
  live.className = 'visually-hidden';
  live.setAttribute('aria-live', 'polite');
  results.parentNode.insertBefore(live, results.nextSibling);
  wireRows(results);

  syncUi2Keys();
  syncUi2RadioList();
}

// placeFilterPanel puts the filter panel (filterpanel.js: country, language,
// sort, bitrate, the two checkboxes and the genres, opened from the funnel
// button right of the field) into the bar, right under the search row, so it
// opens where the button is (#1587). The selects and checkboxes are the Music
// view's own, moved, so every handler and saved choice keeps working. Each
// select's words go into a span above it (the classic colon dropped), so the
// pairs line up as columns.
function placeFilterPanel(bar) {
  const panel = $('searchFilterPanel');
  if (!panel || panel.parentNode === bar) return;
  bar.appendChild(panel);
  const filters = panel.querySelector('.search-filters');
  if (!filters) return;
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
}

// syncUi2Keys heads the key tiles and makes the tiles work from the keyboard:
// the body of a tile with a station is a button (Enter or
// Space plays it, the same press the mouse does), its rename and clear icons
// are buttons too, and every name says which key on which speaker. The tile
// itself is a named group, so no button sits inside another. Called after
// every renderPresets.
export function syncUi2Keys() {
  if (!on()) return;
  ensureUi2Radio();
  placeRadioKeyActions();
  const box = state.currentBox;
  const speaker = speakerName(box);
  // A review of a copy of keys belongs to the speaker it was opened for. Any
  // path that changed the chosen speaker (the sidebar, a speaker removed, the
  // setup flow) repaints the keys, so this is where a stale one goes.
  const reviewing = keyCopyReviewSource();
  if (reviewing && (!box || box.host !== reviewing)) closeKeyCopyReview();
  // The heading is the section's name alone, "Keys": the sidebar already
  // marks the speaker you control, and the name a second time over the keys
  // only made the page busier (discussion #2272). Every key still names the
  // speaker for a screen reader (the labels below), and so do the Once |
  // Twice tabs.
  const title = $('ui2KeysTitle');
  if (title) title.textContent = speaker ? t('ui2.radio.keysTitle') : '';
  const grid = $('presets');
  if (!grid) return;
  // The heading names the keys; on a two-row speaker the grid is the panel of
  // the Once | Twice tabs instead (presettiles.js).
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
    // "3" on the first row, "7 (2× 1)" on the second (#1110, #1077).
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
    // The details the key keeps for a screen reader (bitrate, where it plays
    // from, Spotify account, discussion #1587) come after what it shows, so
    // the words on the key stay one piece of its name (WCAG 2.5.3).
    const shown = keyShownText(body);
    const detailsEl = body.querySelector('.preset-details');
    const details = detailsEl ? detailsEl.textContent.trim() : '';
    body.setAttribute('aria-label', t('ui2.radio.keyLabel', { n, speaker, name: details ? shown + DETAIL_SEP + details : shown }));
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
    const chrome = [['.share', 'keyShare.btnTitle'], ['.ren', 'ui2.radio.keyRename'], ['.del', 'ui2.radio.keyClear']];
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
  // Radio starts with an empty list, as the current layout does: no list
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
  const part = a.classList.contains('ren') ? 'ren' : a.classList.contains('del') ? 'del' : a.classList.contains('share') ? 'share' : 'body';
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
  const sel = mark.part === 'ren' ? '.ren' : mark.part === 'del' ? '.del' : mark.part === 'share' ? '.share' : '.preset-body[role="button"]';
  let el = tile.querySelector(sel) || tile.querySelector('.preset-body[role="button"]');
  // An empty key is a button of its own in the Tab order; any other tile
  // without a control only takes the focus back.
  if (!el && tile.getAttribute('role') === 'button') el = tile;
  if (!el) { tile.tabIndex = -1; el = tile; }
  try { el.focus({ preventScroll: true }); } catch { el.focus(); }
}

// keyStatusLine gives a tile its status line (role=status), filled with what
// that key of that speaker last reported. Each rebuilt tile gets a new line;
// the words in it are the kept ones, so nothing is read out twice. Exported
// for the checks.
export function keyStatusLine(tile, box, slot) {
  let line = tile.querySelector('.ui2-key-status');
  if (!line) {
    line = document.createElement('p');
    line.setAttribute('role', 'status');
    tile.appendChild(line);
  }
  const id = box ? keyStatusId(box.host, slot) : '';
  let st = box ? keyStatus.get(id) : null;
  // An answer is about what the key held when it came: it takes the key's
  // content and badge with it on its first draw, and leaves when they differ
  // (a poll brought a new station, another app saved the key, a badge came or
  // went). "Saving" waits for its verdict, which is drawn with the new key.
  if (st && st.kind !== 'busy') {
    const sig = keyContentSig(box.host, slot);
    if (st.sig === undefined) st.sig = sig;
    else if (st.sig !== sig) {
      keyStatus.delete(id);
      st = null;
    }
  }
  line.className = `ui2-key-status${st && st.kind ? ` is-${st.kind}` : ''}`;
  line.textContent = (st && st.text) || '';
  // The line stops after two lines (ui2radio.css, discussion #2434); the
  // whole of a longer one is its tooltip, and a screen reader reads all of
  // it. A note with a full text of its own (the steps behind a short note,
  // keyReport's third argument) shows that as the tooltip and reads it out
  // after the short words, from a part only a screen reader sees: a tooltip
  // alone is hover-only.
  const full = (st && st.text && st.full) || '';
  if (full) {
    const more = document.createElement('span');
    more.className = 'u-sr-only';
    more.textContent = ` ${full}`;
    line.appendChild(more);
  }
  if (st && st.text) line.title = full || st.text; else line.removeAttribute('title');
}

// keyShownText is the words a key's body shows, without its line for screen
// readers only (.preset-details): what the eye reads on the key, in order.
export function keyShownText(body) {
  let out = '';
  const walk = (node) => {
    for (const c of node.childNodes) {
      if (c.nodeType === 3) out += c.textContent;
      else if (c.nodeType === 1 && !c.classList.contains('preset-details')) walk(c);
    }
  };
  walk(body);
  return out.replace(/\s+/g, ' ').trim();
}

// keyContentSig is what key slot of the chosen speaker (host) holds and
// shows, as one string: STR's key (name, kind, stream, Spotify list and
// account) or the speaker's own preset on it, and the key's badge. Not the
// Playing / Buffering line or the logo: those change while the key stays the
// same.
export function keyContentSig(host, slot, presets = state.presets, boxPresets = state.boxPresets) {
  const p = (presets || []).find((x) => x && x.slot === slot) || null;
  if (p) {
    const b = keyBlockOn(host, p);
    return JSON.stringify(['str', p.type || '', p.name || '', p.stream_url || '', p.uri || '', p.account || '', b ? `${b.kind}${b.premium ? '+premium' : ''}` : '']);
  }
  const bp = (boxPresets || []).find((x) => x && x.slot === slot) || null;
  return bp ? JSON.stringify(['box', bp.name || '', bp.source || '', bp.location || '']) : 'empty';
}

// keyReport is the report hook a key action takes in the preview: report(text,
// kind, full) writes the answer into that key's status line (kind busy, ok,
// warn or error; a null text clears it). full, when given, is the whole of a
// note whose text is only its short form: the tooltip and what a screen
// reader reads after it. A fourth argument (whole) is for report hooks of
// lines that are no tile (the key editor's): the note said in full there; a
// tile has its tooltip instead. The line belongs to the speaker the action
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
  return (text, kind = 'ok', full = '') => {
    const entry = text ? (full ? { kind, text, full } : { kind, text }) : null;
    if (entry) keyStatus.set(id, entry); else keyStatus.delete(id);
    paint();
    // Only this answer leaves: a newer answer on the key has replaced the
    // entry and keeps its own time. "Saving" has no time of its own.
    if (entry && kind !== 'busy') {
      setTimeout(() => {
        if (keyStatus.get(id) !== entry) return;
        keyStatus.delete(id);
        paint();
      }, kind === 'ok' ? KEY_OK_FADE_MS : KEY_NOTE_FADE_MS);
    }
  };
}

// keyStatusOf is what a key's status line says now ({ kind, text }), for the
// checks.
export function keyStatusOf(slot, box = state.currentBox) {
  return box ? keyStatus.get(keyStatusId(box.host, slot)) || null : null;
}

// transferRow is the row a Transfer button sits in, the place its result line
// and its review go under: the keys' heading on Speakers > Keys and alarms
// (#2350), the keys' head line on Radio, the classic row under the keys.
export function transferRow(btn) {
  if (!btn || typeof btn.closest !== 'function') return btn || null;
  return btn.closest('.kae-keys-head') || btn.closest('.ui2-keys-head') || btn.closest('.preset-copy-row') || btn;
}

// transferReport is the report hook of a Transfer button in the preview
// (origin: the button pressed, Transfer on Speakers > Keys and alarms when
// none is given): report(text, kind) writes the result into a line of its own
// (role=status) right under the row that button sits in, instead of a toast
// or the error dialog, so the answer shows on the page the copy started from.
// One line: a copy started from the other page takes it along. Null without
// the shell.
export function transferReport(origin = null) {
  if (!on()) return null;
  const btn = origin || $(TRANSFER_BTN);
  if (!btn) return null;
  const row = transferRow(btn);
  let line = $('ui2XferStatus');
  if (!line) {
    line = document.createElement('p');
    line.id = 'ui2XferStatus';
    line.setAttribute('role', 'status');
    line.className = 'ui2-xfer-status';
  }
  if (line.previousElementSibling !== row) {
    line.textContent = '';
    row.insertAdjacentElement('afterend', line);
  }
  return (text, kind = 'ok') => {
    line.className = `ui2-xfer-status${kind ? ` is-${kind}` : ''}`;
    line.textContent = text || '';
  };
}

// syncUi2RadioList tells the panel which kind of list it shows (tabFor:
// 'favorites' or 'discover', in data-ui2-tab), so it hides what only a
// directory list has (stream source, add a station, load more; the filter
// panel closes on its own, filterpanel.js). Called from renderSearchResults.
export function syncUi2RadioList() {
  if (!on()) return;
  ensureUi2Radio();
  const panel = $('ui2RadioPanel');
  if (!panel) return;
  panel.dataset.ui2Tab = tabFor(state.searchLastMode);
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
  // The Favorites tab moves its rows by their handles (#1519, #2278). A list
  // of one has nothing to reorder.
  const favTab = state.searchLastMode === 'favorites' && list.length > 1;
  if (!favTab) selectedKey = '';
  // A repaint leaves the page where it was: WebKit (the macOS app) threw the
  // pane back to its top when the rows under the eye were replaced
  // (discussion #2278). Elsewhere this changes nothing.
  const box = scrollBoxOf(res);
  const kept = box ? box.scrollTop : 0;
  res.innerHTML = `${hintHtml}<ul class="ui2-st-list">${rowsHTML(list, (s, i) => {
    const key = stationKey(s);
    return stationRowHTML(s, i, { speaker, fav: isFav(s), open: open.has(key), status: status.get(key) || null, move: favTab, selected: !!selectedKey && key === selectedKey });
  })}</ul>`;
  res.querySelectorAll('.ui2-st').forEach((li) => rowFix(li, status.get(li.dataset.key) || null));
  if (box && box.scrollTop !== kept) box.scrollTop = kept;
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
// so focus and the open details stay where they are. A success ("Playing on
// Kitchen", a station on a key) leaves on its own after a few seconds
// (feedback.js fadeOk, discussion #1587): the player says what plays. A newer
// line on the row keeps its own time.
function setStatus(key, st) {
  if (st) status.set(key, st);
  else status.delete(key);
  if (st) fadeOk(st.kind, () => status.get(key) === st, () => setStatus(key, null));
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
    if (!btn || !res.contains(btn)) { rowBodyClick(res, e); return; }
    const s = rows[parseInt(btn.dataset.i, 10)];
    if (!s) return;
    e.preventDefault();
    e.stopPropagation();
    const act = btn.dataset.act;
    if (act === 'play') playRow(s);
    else if (act === 'fav') favRow(s, btn);
    else if (act === 'key') putOnKey(s);
    else if (act === 'details') toggleDetails(s, btn);
    else if (act === 'site' && /^https?:\/\//i.test(s.homepage || '')) BrowserOpenURL(s.homepage);
    else if (act === 'wifi') openBoxWifiSetup((state.boxes || []).find((b) => b && b.host === btn.dataset.host));
  });
  wireReorder(res);
}

// rowBodyClick selects a favourite by a click on its row (discussion #2278):
// anywhere on the row's own line that is not one of its controls. The row is
// marked as selected and the keyboard goes to its handle, so the arrow keys
// move it from there; the click plays nothing (Play stays the row's play
// button). A click in the details panel, or one that ends a text selection
// (a name to copy), selects nothing. Only the Favorites tab has a handle, so
// only its rows are selected.
function rowBodyClick(res, e) {
  const li = e.target && e.target.closest ? e.target.closest('.ui2-st') : null;
  if (!li || !res.contains(li)) return;
  const grip = li.querySelector('.ui2-st-grip');
  if (!grip || !e.target.closest('.ui2-st-main')) return;
  // A control of the row (or one inside it) keeps its click. Only within the
  // row: the page around it has a focusable main region.
  const control = e.target.closest('a, button, input, select, textarea, label, [contenteditable="true"], [tabindex]');
  if (control && li.contains(control)) return;
  const sel = window.getSelection ? window.getSelection() : null;
  if (sel && !sel.isCollapsed && String(sel).trim()) return;
  // The handle taking the keyboard selects its row (wireReorder, focusin).
  focusQuiet(grip);
  selectRow(res, li);
}

// selectRow marks li as the selected favourite (null: none) in place, without
// a repaint, and remembers it for the next one.
function selectRow(res, li) {
  selectedKey = li ? li.dataset.key || '' : '';
  res.querySelectorAll('.ui2-st.is-selected').forEach((el) => {
    if (el === li) return;
    el.classList.remove('is-selected');
    el.removeAttribute('aria-current');
  });
  if (li) {
    li.classList.add('is-selected');
    li.setAttribute('aria-current', 'true');
  }
}

// rowTops is where every row of the list is on screen now, by station, for
// slideRows to start from after a repaint.
function rowTops(res) {
  const tops = new Map();
  if (res) res.querySelectorAll('.ui2-st').forEach((li) => tops.set(li.dataset.key, li.getBoundingClientRect().top));
  return tops;
}

const reducedMotion = () => !!(window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches);

// slideRows lets the rows a move repainted glide from where they were (tops,
// from rowTops before the repaint) to their new places, so the neighbours of
// a moved favourite visibly make room (discussion #2278). The list itself is
// already in its new order; this is only the picture. With less motion asked
// for, the rows simply stand in their new places.
function slideRows(res, tops) {
  if (!res || !tops || reducedMotion()) return;
  const moved = [];
  const zoom = zoomOf(res);
  res.querySelectorAll('.ui2-st').forEach((li) => {
    const was = tops.get(li.dataset.key);
    if (typeof was !== 'number') return;
    const dy = was - li.getBoundingClientRect().top;
    if (Math.abs(dy) < 1) return;
    li.style.transition = 'none';
    // On screen to the row's own pixels: the text size zooms the body.
    li.style.transform = `translateY(${dy / zoom}px)`;
    moved.push(li);
  });
  if (!moved.length) return;
  // One layout with the rows at their old places, then the transition in
  // ui2radio.css carries them home.
  void res.offsetHeight;
  moved.forEach((li) => {
    li.style.transition = '';
    li.style.transform = '';
  });
}

// wireReorder moves a favourite by its handle (discussion #2278): dragged
// with the mouse, a pen or a finger (pointer events; the handle takes no
// touch scrolling, ui2radio.css), or with the keyboard on the handle (after a
// click on the row's body, too): up and down one place, Home and End to the
// top and the bottom. While a row is carried, the rows between its old place
// and the one under the pointer slide aside, so a gap as tall as the row
// opens where it will land. Escape drops a drag where it started, or else
// clears the selection. Delegated, like the row buttons, so a repaint never
// loses it.
function wireReorder(res) {
  let drag = null;
  const gripOf = (e) => {
    const g = e.target && e.target.closest ? e.target.closest('.ui2-st-grip') : null;
    return g && res.contains(g) ? g : null;
  };
  const endDrag = (commit) => {
    const d = drag;
    drag = null;
    if (!d) return;
    if (d.raf) cancelAnimationFrame(d.raf);
    // A repaint during the drag (a star, a status) drew new rows: the
    // indexes taken at the start no longer name them.
    const move = commit && d.to !== d.from && d.li.isConnected;
    // Where the rows stand now (the carried one under the pointer, the
    // others aside), so the repaint glides from there.
    const tops = move ? rowTops(res) : null;
    d.li.classList.remove('is-dragging');
    d.items.forEach((el) => { el.style.transform = ''; });
    res.classList.remove('is-reordering');
    delete d.list.dataset.dropAt;
    try { d.grip.releasePointerCapture(d.id); } catch { /* already released */ }
    if (move) moveFavRow(d.from, d.to, tops);
  };
  // The handle that takes the keyboard selects its row: a click on it, a
  // drag, Tab, or a click on the row's body (rowBodyClick).
  res.addEventListener('focusin', (e) => {
    const grip = gripOf(e);
    if (grip) selectRow(res, grip.closest('.ui2-st'));
  });
  // The keyboard leaving the list (Tab past its last row, Shift+Tab to the
  // search row) ends the selection. A move redraws the rows, so the handle
  // that had the keyboard is gone with no new owner (relatedTarget null):
  // that is not leaving.
  res.addEventListener('focusout', (e) => {
    const next = e.relatedTarget;
    if (selectedKey && next && !(next.closest && next.closest('.ui2-st-list'))) selectRow(res, null);
  });
  // A press anywhere outside the list ends the selection.
  document.addEventListener('pointerdown', (e) => {
    if (!selectedKey) return;
    const list = e.target && e.target.closest ? e.target.closest('.ui2-st-list') : null;
    if (!list || !res.contains(list)) selectRow(res, null);
  }, true);
  res.addEventListener('keydown', (e) => {
    const grip = gripOf(e);
    if (!grip) return;
    const act = reorderKeyAction(e, !!drag, !!selectedKey);
    if (!act) return;
    // The key is the list's: the page under it must not scroll as well
    // (WebKit scrolled the whole pane on an arrow, discussion #2278).
    e.preventDefault();
    e.stopPropagation();
    if (act === 'drop') { endDrag(false); return; }
    if (act === 'deselect') { selectRow(res, null); return; }
    if (drag) endDrag(false);
    const i = parseInt(grip.dataset.i, 10);
    const to = reorderTarget(e.key, i, rows.length);
    // -1 (Up on the first, Down on the last, Home on the first, End on the
    // last): the key is ignored (discussion #2278). Nothing is redrawn,
    // focused or scrolled; a screen reader only hears where the row is.
    if (to < 0) {
      const s = rows[i];
      if (s) announce(t('ui2.radio.reorderMoved', { name: s.name || t('search.unnamed'), n: i + 1, total: rows.length }));
      return;
    }
    moveFavRow(i, to);
  });
  res.addEventListener('pointerdown', (e) => {
    const grip = gripOf(e);
    if (!grip || e.button !== 0 || drag) return;
    const li = grip.closest('.ui2-st');
    const list = li ? li.parentElement : null;
    const items = [...res.querySelectorAll('.ui2-st')];
    const from = parseInt(grip.dataset.i, 10);
    if (!li || !list || items[from] !== li) return;
    // No text selection and no scroll while the row is carried; the handle
    // keeps the keyboard, so the arrows go on from where the drag left it.
    e.preventDefault();
    focusQuiet(grip);
    try { grip.setPointerCapture(e.pointerId); } catch { /* a synthetic event */ }
    // The rows' middles and the carried row's height, taken once against the
    // list's top: the rows that slide aside must not move the targets, and
    // the page may scroll under a long drag.
    const top = list.getBoundingClientRect().top;
    const rects = items.map((el) => el.getBoundingClientRect());
    const mids = rects.map((r, i) => (i === from ? null : r.top - top + r.height / 2));
    const h = rects[from].height;
    drag = {
      grip, li, list, items, mids, h, top, from, to: from, startY: e.clientY, y: e.clientY, id: e.pointerId, live: false,
      // The carried row and the list's first and last row, against the
      // list's top: the row is held between the two (dragUpdate).
      rowTop: rects[from].top - top, rowH: h,
      listTop: rects[0].top - top, listBottom: rects[rects.length - 1].bottom - top,
      // All of the above is on screen; a translateY is in the row's own
      // pixels, which the Large and Extra large text sizes zoom (dragUpdate).
      zoom: zoomOf(li),
      box: scrollBoxOf(list), raf: 0,
    };
  });
  // A mouse that leaves the list while it carries a row goes on carrying it
  // (discussion #2476): the row stays at the first or the last place, the
  // list scrolls along at the edges, and letting go drops it there. So the
  // moves, the release and the cancel are heard on the whole window, not on
  // the list: with the pointer captured by the handle they reach the window
  // through it, and where the capture was lost they still arrive from
  // whatever is under the pointer (the phone page does the same).
  window.addEventListener('pointermove', (e) => {
    const d = drag;
    if (!d || e.pointerId !== d.id) return;
    // A mouse let go outside the window sends no pointerup: the first move
    // without the button pressed ends the drag where the row is.
    if (e.pointerType === 'mouse' && !(e.buttons & 1)) { endDrag(true); return; }
    d.y = e.clientY;
    // A press on the handle that does not move (a click to select the row)
    // lifts nothing.
    if (!d.live) {
      if (Math.abs(e.clientY - d.startY) < 3) return;
      d.live = true;
      showSlot(d);
      d.li.classList.add('is-dragging');
      res.classList.add('is-reordering');
    }
    dragUpdate(d);
    autoScroll(d);
  });
  window.addEventListener('pointerup', (e) => { if (drag && e.pointerId === drag.id) endDrag(true); });
  window.addEventListener('pointercancel', (e) => { if (drag && e.pointerId === drag.id) endDrag(false); });
  // A capture that ends while the button is still down is no reason to drop
  // the row: the window listeners above go on. Only a row a repaint took
  // away cannot be carried on.
  res.addEventListener('lostpointercapture', (e) => {
    if (drag && e.pointerId === drag.id && !drag.li.isConnected) endDrag(false);
  });
  // autoScroll scrolls the list's pane while the carried row is near or past
  // its top or bottom edge, a little every frame, and stops at the pane's
  // end, at the list's end (dragScrollSpeed) or once the row leaves the edge.
  const speedOf = (d) => {
    const top = d.list.getBoundingClientRect().top;
    return dragScrollSpeed(d.y, viewBand(d.box), top + d.listTop, top + d.listBottom);
  };
  const autoScroll = (d) => {
    if (d.raf || !d.box) return;
    const step = () => {
      d.raf = 0;
      if (drag !== d || !d.live) return;
      const speed = speedOf(d);
      if (!speed) return;
      const before = d.box.scrollTop;
      d.box.scrollTop = before + speed;
      if (d.box.scrollTop === before) return;
      dragUpdate(d);
      d.raf = requestAnimationFrame(step);
    };
    if (speedOf(d)) d.raf = requestAnimationFrame(step);
  };
}

// zoomOf is the text-size zoom on el (zoomFactor): style.css zooms the body
// at the Large and Extra large sizes.
function zoomOf(el) {
  const zooms = [];
  for (let p = el; p && p.nodeType === 1; p = p.parentElement) zooms.push(getComputedStyle(p).zoom);
  return zoomFactor(zooms);
}

// viewBand is the part of the window box (the pane that scrolls the list, or
// the page) shows, top and bottom on screen.
function viewBand(box) {
  if (!box || box === document.scrollingElement) return { top: 0, bottom: window.innerHeight };
  const r = box.getBoundingClientRect();
  return { top: Math.max(r.top, 0), bottom: Math.min(r.bottom, window.innerHeight) };
}

// dragUpdate puts the carried row d under the pointer, works out where it
// would land and slides the rows between aside to open the gap there. The
// row never leaves the list (discussion #2476): it stops at the first and the
// last row's place, and where the list runs past the pane's edge, at that
// edge, so it never covers the search row above the list. Everything is
// worked out on screen and set in the row's own pixels (d.zoom): at a larger
// text size a shift set as is carried the row past the list's end.
function dragUpdate(d) {
  const top = d.list.getBoundingClientRect().top;
  const v = viewBand(d.box);
  let lo = Math.max(d.listTop, v.top - top);
  let hi = Math.min(d.listBottom, v.bottom - top);
  if (hi - lo < d.rowH) { lo = d.listTop; hi = d.listBottom; }
  const shift = clampShift(d.y - d.startY - (top - d.top), d.rowTop, d.rowH, lo, hi);
  d.li.style.transform = `translateY(${shift / d.zoom}px)`;
  const to = dropIndex(d.mids, d.y - top, d.from);
  if (to === d.to) return;
  d.to = to;
  // The rows between the old place and the new one close up the old place,
  // which opens the gap where the row will land.
  d.items.forEach((el, i) => {
    if (i === d.from) return;
    const dy = gapShift(i, d.from, to, d.h);
    el.style.transform = dy ? `translateY(${dy / d.zoom}px)` : '';
  });
  showSlot(d);
}

// showSlot names the place a carried row will land on the list
// (data-drop-at, for the tests). The gap the other rows open is the only
// picture of it: no outline (discussion #2278, the dashed frame read as a
// rendering fault in the macOS app).
function showSlot(d) {
  d.list.dataset.dropAt = String(d.to);
}

// moveFavRow moves the favourite shown at index from to index to, through the
// same store and push the up and down buttons used (favorites.js), redraws the
// list with the rows gliding to their new places (tops: where they stood, by
// default where they are now), keeps the row selected and the keyboard on its
// handle, and says where it went. A row that cannot go further (to -1) stays
// and says where it is; the keys never get here with -1 (wireReorder ignores
// them), only a drag that ends where it started does not either.
//
// The page stays where it was (discussion #2278): the repaint replaces the
// handle that had the keyboard, and WebKit (the macOS app) moved the whole
// pane when the new handle took it. So the scroll position is kept by hand,
// the handle takes the keyboard without scrolling, and the list then scrolls
// only as far as it must to show the moved row whole.
function moveFavRow(from, to, tops) {
  const s = rows[from];
  if (!s) return;
  const res = $('searchResults');
  const name = s.name || t('search.unnamed');
  const before = tops || rowTops(res);
  const box = scrollBoxOf(res);
  const kept = box ? box.scrollTop : 0;
  selectedKey = stationKey(s);
  const next = to >= 0 && to < rows.length && to !== from ? moveFavoriteTo(rows, from, to) : null;
  if (next) {
    state.searchResults = next;
    renderSearchResults();
  }
  const at = rows.findIndex((r) => stationKey(r) === stationKey(s));
  const grip = document.querySelector(`#searchResults .ui2-st-grip[data-i="${at}"]`);
  if (grip) focusQuiet(grip);
  if (box && box.scrollTop !== kept) box.scrollTop = kept;
  // Shown whole before the rows glide: they start from where the eye saw
  // them, after this scroll.
  const li = grip ? grip.closest('.ui2-st') : null;
  if (box && li) revealIn(box, li);
  if (next) slideRows(res, before);
  announce(t('ui2.radio.reorderMoved', { name, n: at + 1, total: rows.length }));
}

// focusQuiet gives el the keyboard without scrolling anything. A webview
// that ignores preventScroll (WebKit before Safari 15) would scroll it into
// view, so every scroll box around el gets its position back.
function focusQuiet(el) {
  const kept = [];
  for (let p = el.parentElement; p; p = p.parentElement) kept.push([p, p.scrollTop]);
  const doc = document.scrollingElement;
  const docTop = doc ? doc.scrollTop : 0;
  try { el.focus({ preventScroll: true }); } catch { el.focus(); }
  kept.forEach(([p, top]) => { if (p.scrollTop !== top) p.scrollTop = top; });
  if (doc && doc.scrollTop !== docTop) doc.scrollTop = docTop;
}

// scrollBoxOf is the box that scrolls el (in the new layout the main pane,
// #ui2Main), or the page itself.
function scrollBoxOf(el) {
  for (let p = el ? el.parentElement : null; p; p = p.parentElement) {
    const y = getComputedStyle(p).overflowY;
    if ((y === 'auto' || y === 'scroll') && p.scrollHeight > p.clientHeight) return p;
  }
  return document.scrollingElement || null;
}

// revealIn scrolls box only as far as it takes to show li whole, with a
// little room at the edge it was going past (revealScroll).
function revealIn(box, li) {
  const isPage = box === document.scrollingElement;
  const r = isPage ? { top: 0, bottom: window.innerHeight } : box.getBoundingClientRect();
  const view = { top: Math.max(r.top, 0), bottom: Math.min(r.bottom, window.innerHeight) };
  const dy = revealScroll(li.getBoundingClientRect(), view, 8);
  if (dy) box.scrollTop += dy;
}

// announce says a reorder's outcome in the polite live region under the list.
// Emptied first, so the same words a second time are read out again.
function announce(text) {
  const live = $('ui2FavLive');
  if (!live) return;
  live.textContent = '';
  setTimeout(() => { live.textContent = text; }, 50);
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
  if (isLibraryFav(s)) { playLibraryFavRow(s, key, box, speaker); return; }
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

// playLibraryFavRow starts a music-library favourite the way its
// Recently-played card does (#1605): a folder or playlist as the whole queue,
// a track with its format and length. The preview played it as a radio
// station instead: a playlist played its first track only, the speaker filed
// it under Radio, and the stream proxy carried a finite file (discussion
// #2332). A folder starred from a key that the selected speaker's key does not
// hold is started from the folder that key was saved from, when a speaker's
// key list names it; otherwise the row says why it did not play.
async function playLibraryFavRow(s, key, box, speaker) {
  const host = box ? box.host : '';
  const what = { url: s.url_resolved || s.url || '', name: s.name };
  const owner = rowOwner(key);
  setStatus(key, playLine(startingVerdict(speaker), host, what));
  claimPlay(host, owner);
  const before = box ? await nowPlayingSig(box) : '';
  const replay = async (card) => {
    let refused = null;
    const quiet = { ...card, ui2Quiet: true, ui2OnError: (err) => { refused = err; } };
    try { await replayLibraryCard(quiet, box); } catch (err) { refused = err; }
    return refused;
  };
  const card = libraryFavCard(s);
  let refused = await replay(card);
  if (refused && isFolderKeyRefusal(refused)) {
    const folderKey = folderKeyFromPresets(card.cardKey, s.name, await speakerKeyLists(box));
    if (folderKey) refused = await replay({ ...card, cardKey: folderKey });
  }
  // Another row took the speaker over meanwhile: its line is the one.
  if (!ownsPlay(host, owner)) return;
  if (refused) {
    const reason = friendlyErrorText(String(refused && refused.message ? refused.message : refused));
    setStatus(key, { kind: 'error', text: t('ui2.radio.playFailed', { speaker, reason }) });
    return;
  }
  if (!box) { setStatus(key, null); return; }
  const verdict = await waitForPlayState(box, Date.now() + 26000, { before, url: what.url, name: s.name || '' });
  if (!ownsPlay(host, owner)) return;
  setStatus(key, playLine(verdictFromPlayState(speaker, verdict), host, what));
}

// speakerKeyLists reads the key lists of the speakers running STR, the
// selected one first: the folder a key was saved from may sit on any of them.
// A speaker that does not answer is left out.
async function speakerKeyLists(box) {
  const boxes = strBoxes(state.boxes).filter((b) => b && !b.offline);
  boxes.sort((a, b) => (a.host === (box && box.host) ? -1 : 0) - (b.host === (box && box.host) ? -1 : 0));
  const lists = await Promise.all(boxes.map((b) => GetPresets(b.host, b.port).catch(() => [])));
  return lists.filter(Array.isArray);
}

function favRow(s, btn) {
  const nowFav = toggleFav(s);
  if (state.searchLastMode === 'favorites' && !nowFav) {
    // Unstarred on the Favorites list: the row leaves the list. Focus goes to
    // the star of the row that took its place, or to the Favorites button.
    const at = parseInt(btn.dataset.i, 10);
    state.searchResults = loadFavStore();
    renderSearchResults();
    const next = document.querySelectorAll('#searchResults .ui2-st-fav');
    const target = next[Math.min(at, next.length - 1)] || $('favModeBtn');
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
