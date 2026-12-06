// tabrow.js: the row of tabs both layouts share. Each tab names its place in
// bold with a short status line under it ("Logged in", "Updates: 2"); the
// chosen one is underlined in the accent colour (style.css .tabrow*, the
// preview's tokens in shell2/shell2.css). Used by the Music services view
// (views/mstabs.js) and the UI 2.0 Speakers area (shell2/speakers/index.js),
// so the two rows look and behave the same (Jens, 2026-12-06).
//
// The ARIA tabs pattern: role tablist / tab, aria-selected, aria-controls, a
// roving tabindex (one Tab stop in the row), Left / Right / Home / End move
// and choose at once. The tabs wrap at a narrow window instead of scrolling.
//
// Pure markup and small DOM helpers: nothing touches the document at import,
// so vitest can import it.

import { escapeAttr, escapeHtml } from './utils.js';

// The tones a status line knows: muted (the default), ok and warn.
const TONES = Object.freeze(['muted', 'ok', 'warn']);
export const toneOf = (tone) => (TONES.includes(tone) ? tone : 'muted');

// tabIndexFor is where a key press moves the focus in a tab row of n tabs
// (WAI-ARIA tabs pattern: the arrows wrap, Home and End jump), or -1 for a key
// the row does not handle. rtl swaps the two arrows.
export function tabIndexFor(key, at, n, rtl = false) {
  if (n <= 0) return -1;
  const next = rtl ? 'ArrowLeft' : 'ArrowRight';
  const prev = rtl ? 'ArrowRight' : 'ArrowLeft';
  if (key === next) return (at + 1) % n;
  if (key === prev) return (at - 1 + n) % n;
  if (key === 'Home') return 0;
  if (key === 'End') return n - 1;
  return -1;
}

// tabRowHTML is the row around the tabs. cls is the row's own class (kept
// for the view's styles and tests), labelledBy the id of the heading that
// names it.
export function tabRowHTML({ id, cls = '', labelledBy = '', tabs = '' }) {
  const named = labelledBy ? ` aria-labelledby="${escapeAttr(labelledBy)}"` : '';
  return `<div class="${cls ? `${cls} ` : ''}tabrow" role="tablist" id="${escapeAttr(id)}"${named}>${tabs}</div>`;
}

// tabHTML is one tab: its name (nameHTML, already escaped, so a pill can sit
// next to the words) and its status line (text, escaped here). cls gives the
// view's own classes: cls, cls-name and cls-state next to the shared ones.
// The tab is named by both lines, joined with a space ("Spotify Logged in"):
// a space sits between the two spans too (the flex column does not draw it),
// so the visible text is part of the name, as axe's
// label-content-name-mismatch asks. attrs is extra markup for the button
// (data-* hooks), already escaped.
export function tabHTML({
  id, cls = '', nameId, stateId, nameHTML, state = '', tone = 'muted', title = '',
  selected = false, controls = '', attrs = '',
}) {
  const c = (part) => (cls ? `${cls}${part} ` : '');
  const ctl = controls ? ` aria-controls="${escapeAttr(controls)}"` : '';
  const tip = title ? ` title="${escapeAttr(title)}"` : '';
  return `<button type="button" role="tab" class="${c('')}tabrow-tab" id="${escapeAttr(id)}"${attrs ? ` ${attrs}` : ''}`
    + `${ctl} aria-selected="${selected ? 'true' : 'false'}" tabindex="${selected ? 0 : -1}"`
    + ` aria-labelledby="${escapeAttr(nameId)} ${escapeAttr(stateId)}">`
    + `<span class="${c('-name')}tabrow-name" id="${escapeAttr(nameId)}">${nameHTML}</span> `
    + `<span class="${c('-state')}tabrow-state" id="${escapeAttr(stateId)}" data-tone="${toneOf(tone)}"${tip}>${escapeHtml(state)}</span>`
    + '</button>';
}

// paintTabState writes a status line in place: its words, its tone and an
// optional longer explanation on hover. Untouched when nothing changed, so a
// screen reader does not hear the same words again.
export function paintTabState(el, { text = '', tone = 'muted', title = '' } = {}) {
  if (!el) return;
  if (el.textContent !== text) el.textContent = text;
  el.dataset.tone = toneOf(tone);
  if (title) el.setAttribute('title', title);
  else el.removeAttribute('title');
}

// markTabs selects the tabs isOn(tab) says yes to and gives them the Tab
// stop; focus also puts the keyboard on the (first) selected one.
export function markTabs(list, tabSel, isOn, { focus = false } = {}) {
  if (!list) return;
  let focused = false;
  list.querySelectorAll(tabSel).forEach((b) => {
    const on = !!isOn(b);
    b.setAttribute('aria-selected', String(on));
    b.tabIndex = on ? 0 : -1;
    if (on && focus && !focused) { b.focus(); focused = true; }
  });
}

// wireTabRow attaches the click and the arrow keys to a row (again on every
// draw is fine: it sets the handlers, it does not add to them). choose(tab,
// { key }) opens a tab's place; key is true when it came from the keyboard,
// and choose then also puts the focus on it.
export function wireTabRow(list, tabSel, choose) {
  if (!list) return;
  list.onclick = (e) => {
    const b = e.target && e.target.closest ? e.target.closest(tabSel) : null;
    if (b && list.contains(b)) choose(b, { key: false });
  };
  list.onkeydown = (e) => {
    const b = e.target && e.target.closest ? e.target.closest(tabSel) : null;
    if (!b) return;
    const tabs = [...list.querySelectorAll(tabSel)];
    const rtl = typeof getComputedStyle === 'function' && getComputedStyle(list).direction === 'rtl';
    const next = tabIndexFor(e.key, tabs.indexOf(b), tabs.length, rtl);
    if (next < 0) return;
    e.preventDefault();
    choose(tabs[next], { key: true });
  };
}
