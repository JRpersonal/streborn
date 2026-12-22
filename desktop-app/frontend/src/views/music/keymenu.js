// views/music/keymenu.js: one menu of actions per preset key (discussion #1587).
//
// A key's job is press to play; copying it to other speakers, renaming it and
// clearing it are rare. Three line icons on every key crowded the head, sat a
// misclick away from Clear and squeezed the key number (shorty310's analysis,
// 2026-12-21). Following her comparison with a companion app that keeps such
// actions in one menu on the key, each key now has ONE small "more" button in
// its head (Jens, 2026-12-22), shown while the pointer is over the key or the
// keyboard is inside it (style.css), and it opens this menu:
//
//   Copy to other keys...   the key share overview (keyshare/dialog.js)
//   Rename                  the tiles' rename dialog (presettiles.js)
//   ---
//   Clear key               the existing confirmation, in the danger colour
//
// One menu element for the whole page, outside the key grid: the tiles clip
// their content (overflow: hidden) and the grid is rebuilt on most status
// ticks (renderPresets), which would take a menu inside a tile down with it.
// The menu is positioned under its button (fixed), follows a rebuilt grid to
// the new button of the same key, and closes on scroll, resize, a press
// outside, Escape or Tab. Keyboard as the WAI-ARIA menu button: Enter, Space
// or Arrow Down on the button open it on the first item, Arrow Up on the last;
// arrows, Home and End move; Escape closes and gives focus back to the button.
//
// Runtime only: it touches the DOM when called, never at import.

const MORE_ICON = '<svg viewBox="0 0 24 24" width="16" height="16" aria-hidden="true" focusable="false">'
  + '<circle cx="5" cy="12" r="1.8" fill="currentColor"/><circle cx="12" cy="12" r="1.8" fill="currentColor"/>'
  + '<circle cx="19" cy="12" r="1.8" fill="currentColor"/></svg>';

// The icon in front of each entry (shorty310, #1077): it marks the row, the
// word beside it says what the entry does.
const ITEM_ICONS = {
  copy: '<svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" focusable="false"><rect x="9" y="9" width="11" height="11" rx="2"/><path d="M5 15V6a2 2 0 0 1 2-2h8"/></svg>',
  rename: '<svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" focusable="false"><path d="M4 20l1-4L16.5 4.5a2.1 2.1 0 0 1 3 3L8 19z"/></svg>',
  clear: '<svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" focusable="false"><path d="M4 7h16M9 7V4h6v3M6.5 7l1 13h9l1-13M10 11v5M14 11v5"/></svg>',
};

const esc = (s) => String(s == null ? '' : s)
  .replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;').replace(/'/g, '&#39;');

// keyMenuButtonHTML is the "more" button in a key's head. label is the
// button's name ("Actions for Key 3"), tip the short tooltip ("Actions"): the
// pointer is on the key, so the tooltip need not name it (#1587).
export function keyMenuButtonHTML(slot, label, tip) {
  return `<button type="button" class="key-more" data-slot="${esc(slot)}" aria-haspopup="menu" aria-expanded="false"`
    + ` aria-controls="keyMenu" aria-label="${esc(label)}" title="${esc(tip)}">${MORE_ICON}</button>`;
}

// keyMenuItems is the menu's content for one key: canCopy leaves "Copy to
// other keys" out where no other speaker could take the key.
export function keyMenuItems({ canCopy }, t) {
  const items = [];
  if (canCopy) items.push({ act: 'copy', label: t('keyMenu.copy') });
  items.push({ act: 'rename', label: t('keyMenu.rename') });
  items.push({ sep: true });
  items.push({ act: 'clear', label: t('keyMenu.clear'), danger: true });
  return items;
}

export function keyMenuHTML(items) {
  return items.map((it) => (it.sep
    ? '<div class="key-menu-sep" role="separator"></div>'
    : `<button type="button" role="menuitem" tabindex="-1" class="key-menu-item${it.danger ? ' is-danger' : ''}" data-act="${esc(it.act)}">${ITEM_ICONS[it.act] || ''}<span>${esc(it.label)}</span></button>`)).join('');
}

let menu = null;         // the one menu element
let openSlot = null;     // the key it is open for
let handlers = null;     // { copy, rename, clear, canCopy, t, grid }
let globalsWired = false;

function trigger() {
  if (openSlot == null || !handlers || !handlers.grid()) return null;
  return handlers.grid().querySelector(`.key-more[data-slot="${openSlot}"]`);
}

function items() {
  return menu ? [...menu.querySelectorAll('.key-menu-item')] : [];
}

function ensureMenu() {
  if (menu && menu.isConnected) return menu;
  menu = document.createElement('div');
  menu.id = 'keyMenu';
  menu.className = 'key-menu';
  menu.setAttribute('role', 'menu');
  menu.hidden = true;
  document.body.appendChild(menu);
  // Capture: the menu closes and the keyboard is back on the key's button
  // before the action runs, so a dialog it opens returns focus there.
  menu.addEventListener('click', (e) => {
    const it = e.target.closest('.key-menu-item');
    if (!it) return;
    e.preventDefault();
    e.stopPropagation();
    const slot = openSlot;
    const act = it.dataset.act;
    closeKeyMenu(true);
    const fn = handlers && handlers[act];
    if (typeof fn === 'function' && slot != null) fn(slot);
  });
  menu.addEventListener('keydown', (e) => {
    const list = items();
    const i = list.indexOf(document.activeElement);
    const go = (n) => { const el = list[(n + list.length) % list.length]; if (el) el.focus(); };
    if (e.key === 'ArrowDown') { e.preventDefault(); go(i + 1); }
    else if (e.key === 'ArrowUp') { e.preventDefault(); go(i < 0 ? list.length - 1 : i - 1); }
    else if (e.key === 'Home') { e.preventDefault(); go(0); }
    else if (e.key === 'End') { e.preventDefault(); go(list.length - 1); }
    else if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); closeKeyMenu(true); }
    else if (e.key === 'Tab') { e.preventDefault(); closeKeyMenu(true); }
  });
  return menu;
}

function wireGlobals() {
  if (globalsWired) return;
  globalsWired = true;
  document.addEventListener('mousedown', (e) => {
    if (openSlot == null) return;
    const tgt = e.target;
    if (menu && menu.contains(tgt)) return;
    if (tgt && tgt.closest && tgt.closest('.key-more')) return;
    closeKeyMenu(false);
  }, true);
  // A scroll or a resize would leave the menu floating away from its key.
  window.addEventListener('resize', () => closeKeyMenu(false));
  window.addEventListener('scroll', (e) => {
    if (menu && e.target instanceof Node && menu.contains(e.target)) return;
    closeKeyMenu(false);
  }, true);
}

function place(btn) {
  const r = btn.getBoundingClientRect();
  menu.style.visibility = 'hidden';
  menu.hidden = false;
  const w = menu.offsetWidth;
  const h = menu.offsetHeight;
  const vw = window.innerWidth;
  const vh = window.innerHeight;
  const rtl = getComputedStyle(btn).direction === 'rtl';
  let left = rtl ? r.left : r.right - w;
  left = Math.max(4, Math.min(left, vw - w - 4));
  let top = r.bottom + 4;
  if (top + h > vh - 4 && r.top - h - 4 >= 4) top = r.top - h - 4;
  menu.style.left = `${Math.round(left)}px`;
  menu.style.top = `${Math.round(top)}px`;
  menu.style.visibility = '';
}

export function openKeyMenu(slot, focusLast = false) {
  if (!handlers) return;
  ensureMenu();
  wireGlobals();
  if (openSlot != null && openSlot !== slot) closeKeyMenu(false);
  openSlot = slot;
  const btn = trigger();
  if (!btn) { openSlot = null; return; }
  menu.innerHTML = keyMenuHTML(keyMenuItems({ canCopy: handlers.canCopy(slot) }, handlers.t));
  menu.setAttribute('aria-label', btn.getAttribute('aria-label') || '');
  btn.setAttribute('aria-expanded', 'true');
  place(btn);
  const list = items();
  const el = focusLast ? list[list.length - 1] : list[0];
  if (el) el.focus();
}

export function closeKeyMenu(returnFocus) {
  if (openSlot == null) return;
  const btn = trigger();
  openSlot = null;
  if (menu) menu.hidden = true;
  if (btn) {
    btn.setAttribute('aria-expanded', 'false');
    if (returnFocus) btn.focus();
  }
}

export function keyMenuOpenFor() {
  return openSlot;
}

// wireKeyMenus gives the "more" buttons of a freshly rendered grid their
// behaviour. h: { grid: () => el, canCopy(slot), copy(slot), rename(slot),
// clear(slot), t }. A menu that was open stays open on the same key's new
// button, which takes aria-expanded.
export function wireKeyMenus(h) {
  handlers = h;
  const grid = h.grid();
  if (!grid) return;
  grid.querySelectorAll('.key-more').forEach((btn) => {
    const slot = parseInt(btn.dataset.slot, 10);
    btn.onclick = (e) => {
      e.preventDefault();
      e.stopPropagation();
      if (openSlot === slot) closeKeyMenu(true); else openKeyMenu(slot);
    };
    btn.onkeydown = (e) => {
      if (e.key === 'ArrowDown') { e.preventDefault(); e.stopPropagation(); openKeyMenu(slot); }
      else if (e.key === 'ArrowUp') { e.preventDefault(); e.stopPropagation(); openKeyMenu(slot, true); }
      else if (e.key === 'Escape' && openSlot === slot) { e.preventDefault(); closeKeyMenu(true); }
      else if (e.key === 'Enter' || e.key === ' ') e.stopPropagation();
    };
  });
  if (openSlot != null) {
    const btn = trigger();
    if (!btn) { closeKeyMenu(false); return; }
    btn.setAttribute('aria-expanded', 'true');
    place(btn);
  }
}
