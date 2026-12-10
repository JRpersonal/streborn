// views/music/keysmenu.js: Transfer and the "More key actions" menu next to
// the keys.
//
// Where the keys have room, Transfer (copy this speaker's keys to other
// speakers) is a button of its own beside the menu: people looked for it and
// did not find it in a menu. Where space is tight the menu holds the key
// actions (the two used to be buttons under the keys and made the Radio page
// busier, discussion #2272):
//   - the current layout: Transfer as a button and the menu (Print stickers)
//     under the keys;
//   - Radio in the UI 2.0 preview: this menu, moved to the end of the keys'
//     head line, with two entries, Transfer (#ui2KeysTransferItem, the same
//     flow, presets.js startTransfer) and Print stickers (ui2radio.js
//     placeRadioKeyActions);
//   - Speakers > Keys and alarms in the preview has room, so no menu there:
//     Transfer (moved, shell2/speakers/keyeditor.js placeKeyActions, #2350)
//     and a Print stickers button of its own (stickers/dialog.js).
//
// Transfer and Print stickers keep their ids (#presetTransferBtn,
// #stickerPrintBtn) and their own handlers (presets.js, stickers/dialog.js).
// The menu:
//   - a menu button (aria-haspopup="menu", aria-expanded) opens a role=menu
//     list of role=menuitem entries;
//   - Enter, Space and Arrow Down open it on the first entry, Arrow Up on the
//     last; in it the arrows move (wrapping), Home and End jump, Escape closes
//     it and puts the keyboard back on the button, Tab closes it and moves on;
//   - a click outside closes it;
//   - an entry that cannot be used stays in the list for the keyboard, marked
//     aria-disabled, and does nothing when chosen.
// Choosing an entry closes the menu first and puts the keyboard on the menu
// button, so a dialog the entry opens gives the keyboard back there.
// The Transfer button and Radio's Transfer entry are switched off the same way
// (aria-disabled), so the keyboard still reaches them and their tooltip says
// why they are off.

import { t } from '../../i18n/index.js';
import { escapeAttr, escapeHtml } from '../../utils.js';

const $ = (id) => (typeof document === 'undefined' ? null : document.getElementById(id));

// The menu's box (button and list), its button and its list. There is one
// menu in the page: the UI 2.0 Radio head line takes this very box and adds
// its Transfer entry to it (ui2radio.js placeRadioKeyActions), so ids,
// handlers and the out-of-date dot stay one.
export const KEY_ACTIONS_BOX = 'keyActions';
export const KEY_ACTIONS_BTN = 'keyActionsBtn';
export const KEY_ACTIONS_MENU = 'keyActionsMenu';

export const TRANSFER_BTN = 'presetTransferBtn';
// Radio's Transfer entry in the "More key actions" menu of the UI 2.0 preview
// (radioTransferItemHTML, added by ui2radio.js placeRadioKeyActions).
export const UI2_RADIO_TRANSFER_ITEM = 'ui2KeysTransferItem';

// TRANSFER_ICON is the Transfer buttons' icon: a box with an arrow out of it.
export const TRANSFER_ICON = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" width="15" height="15" aria-hidden="true"><path d="M4 12v7a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-7"></path><polyline points="16 6 12 2 8 6"></polyline><line x1="12" y1="2" x2="12" y2="15"></line></svg>';

// transferButtonHTML is Transfer, a small button of its own next to the menu.
// It starts off (aria-disabled) until presets.js updatePresetTransferRow
// knows there is another speaker to copy to; the words are its name, its
// tooltip (set there) says what it does or why it is off.
export function transferButtonHTML() {
  return `<button type="button" class="btn btn-mini preset-transfer-btn" id="${TRANSFER_BTN}" title="" aria-disabled="true">${TRANSFER_ICON} <span class="preset-transfer-label" id="presetTransferLabel">${escapeHtml(t('presets.transferBtn'))}</span></button>`;
}

// radioTransferItemHTML is Transfer as an entry of the "More key actions" menu,
// on Radio in the UI 2.0 preview, before Print stickers. Like the button it
// starts off (aria-disabled) until presets.js updatePresetTransferRow knows a
// speaker to copy to, and stays in the list for the keyboard while off; its
// tooltip says what it does or why it is off.
export function radioTransferItemHTML() {
  return `<button type="button" class="key-actions-item preset-transfer-item" id="${UI2_RADIO_TRANSFER_ITEM}" role="menuitem" tabindex="-1" title="" aria-disabled="true">${TRANSFER_ICON} <span class="key-actions-label preset-transfer-label">${escapeHtml(t('presets.transferBtn'))}</span></button>`;
}

// keyActionsMenuHTML is the menu button and its (closed) list around the
// entries' own markup.
export function keyActionsMenuHTML(itemsHTML) {
  const name = t('presets.keyActions');
  return `<div class="key-actions" id="${KEY_ACTIONS_BOX}">`
    + `<button type="button" class="btn btn-mini key-actions-btn" id="${KEY_ACTIONS_BTN}" aria-haspopup="menu" aria-expanded="false" aria-controls="${KEY_ACTIONS_MENU}" aria-label="${escapeAttr(name)}" title="${escapeAttr(name)}">`
    + '<svg viewBox="0 0 24 24" fill="currentColor" width="18" height="18" aria-hidden="true"><circle cx="5" cy="12" r="2"></circle><circle cx="12" cy="12" r="2"></circle><circle cx="19" cy="12" r="2"></circle></svg>'
    + '<span class="sticker-stale-dot key-actions-dot hidden" id="keyActionsStaleDot" aria-hidden="true"></span>'
    + '</button>'
    + `<div class="key-actions-menu" id="${KEY_ACTIONS_MENU}" role="menu" aria-labelledby="${KEY_ACTIONS_BTN}" hidden>${itemsHTML}</div>`
    + '</div>';
}

// isItemDisabled: an entry marked aria-disabled (or a native disabled one).
export const isItemDisabled = (el) => !!el && (el.getAttribute('aria-disabled') === 'true' || el.disabled === true);

// setItemDisabled switches an entry on or off the menu's way: aria-disabled,
// never the disabled attribute, so the keyboard still reaches it in the list.
export function setItemDisabled(el, off) {
  if (!el) return;
  if (off) el.setAttribute('aria-disabled', 'true');
  else el.removeAttribute('aria-disabled');
}

// nextIndex is where an arrow key moves in a list of n entries from i: Down
// and Up wrap, Home and End jump. -1 for any other key.
export function nextIndex(key, i, n) {
  if (!n) return -1;
  if (key === 'ArrowDown') return i < 0 ? 0 : (i + 1) % n;
  if (key === 'ArrowUp') return i < 0 ? n - 1 : (i - 1 + n) % n;
  if (key === 'Home') return 0;
  if (key === 'End') return n - 1;
  return -1;
}

const items = (menu) => [...menu.querySelectorAll('[role="menuitem"]')].filter((el) => !el.hidden);

function focusItem(el) {
  if (!el) return;
  try { el.focus({ preventScroll: true }); } catch { el.focus(); }
}

// keyActionsOpen reports whether the menu is open.
export function keyActionsOpen() {
  const btn = $(KEY_ACTIONS_BTN);
  return !!btn && btn.getAttribute('aria-expanded') === 'true';
}

let outside = null;

// closeKeyActions closes the menu; focusButton puts the keyboard back on the
// menu button.
export function closeKeyActions(focusButton = false) {
  const btn = $(KEY_ACTIONS_BTN);
  const menu = $(KEY_ACTIONS_MENU);
  if (!btn || !menu) return;
  menu.hidden = true;
  btn.setAttribute('aria-expanded', 'false');
  if (outside) {
    document.removeEventListener('pointerdown', outside, true);
    outside = null;
  }
  if (focusButton) focusItem(btn);
}

// openKeyActions opens the menu with the keyboard on the first entry ('first'),
// the last ('last'), or on none (a mouse click: the list only shows).
export function openKeyActions(where = 'first') {
  const btn = $(KEY_ACTIONS_BTN);
  const menu = $(KEY_ACTIONS_MENU);
  if (!btn || !menu) return;
  menu.hidden = false;
  btn.setAttribute('aria-expanded', 'true');
  const list = items(menu);
  if (where === 'first') focusItem(list[0]);
  else if (where === 'last') focusItem(list[list.length - 1]);
  if (!outside) {
    outside = (e) => {
      const box = $(KEY_ACTIONS_BOX);
      if (box && box.contains(e.target)) return;
      closeKeyActions(false);
    };
    document.addEventListener('pointerdown', outside, true);
  }
}

// wireKeyActionsMenu attaches the menu's handlers once. Safe to call on every
// render of the keys.
export function wireKeyActionsMenu() {
  const btn = $(KEY_ACTIONS_BTN);
  const menu = $(KEY_ACTIONS_MENU);
  if (!btn || !menu || btn.dataset.wired) return;
  btn.dataset.wired = '1';
  btn.addEventListener('click', (e) => {
    e.preventDefault();
    if (keyActionsOpen()) { closeKeyActions(true); return; }
    // A click made with the keyboard (Enter or Space on the button) has no
    // pointer position: the keyboard goes into the list, as the arrows do.
    openKeyActions(e.detail === 0 ? 'first' : 'none');
  });
  btn.addEventListener('keydown', (e) => {
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      openKeyActions(e.key === 'ArrowUp' ? 'last' : 'first');
    } else if (e.key === 'Escape' && keyActionsOpen()) {
      e.preventDefault();
      closeKeyActions(true);
    }
  });
  menu.addEventListener('keydown', (e) => {
    const list = items(menu);
    if (e.key === 'Escape') {
      e.preventDefault();
      e.stopPropagation();
      closeKeyActions(true);
      return;
    }
    if (e.key === 'Tab') { closeKeyActions(false); return; }
    const next = nextIndex(e.key, list.indexOf(document.activeElement), list.length);
    if (next < 0) return;
    e.preventDefault();
    focusItem(list[next]);
  });
  // Capture: the menu closes before the entry's own handler runs, so a dialog
  // it opens takes the keyboard from the menu button and gives it back there.
  // An entry that cannot be used does nothing and the menu stays open.
  menu.addEventListener('click', (e) => {
    const item = e.target.closest('[role="menuitem"]');
    if (!item || !menu.contains(item)) return;
    if (isItemDisabled(item)) {
      e.preventDefault();
      e.stopImmediatePropagation();
      return;
    }
    closeKeyActions(true);
  }, true);
}
