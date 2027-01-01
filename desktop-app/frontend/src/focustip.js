// focustip.js: the tooltips for the keyboard (discussion #1587).
//
// A browser shows an element's title to the mouse only. Somebody who moves
// through the app with Tab never saw what a button that is only an icon does.
// One shared tooltip shows the title of the control that has the keyboard
// focus; Escape closes it and leaves the focus where it is (WCAG 1.4.13).
//
// Only for the keyboard (:focus-visible): a click shows nothing new, there the
// browser's own tooltip is on screen. A text field is left out, it counts as
// keyboard focus on every click. A title that only repeats the words on the
// button is left out too. A key's "Blocked" badge has its own tooltip
// (keyblocktip.js).
//
// A mark that is only a drawing (data-tap-tip, the crown of a main speaker)
// shows its title on a tap too: a finger has no hover (#2796). The mark is no
// button, so the tap does what it does anywhere else on that spot.
//
// The box is aria-hidden: a screen reader reads the title from the control.
//
// Runtime only: wireFocusTips touches the DOM when called, once.

import { placeTip } from './keyblocktip.js';

const TIP_ID = 'focusTip';
const FIELDS = 'input:not([type="checkbox"], [type="radio"], [type="range"], [type="button"]), textarea, select';

const plain = (s) => String(s || '').replace(/\s+/g, ' ').trim();

// tipText is what the tooltip says for a control: its title, or '' when there
// is none or the control already shows the same words.
export function tipText(title, shown) {
  const text = plain(title);
  if (!text || plain(shown).toLowerCase().includes(text.toLowerCase())) return '';
  return String(title).trim();
}

let wired = false;
let shownFor = null;

export function hideFocusTip() {
  const el = document.getElementById(TIP_ID);
  if (el) el.hidden = true;
  shownFor = null;
}

function showFocusTip(target) {
  const text = tipText(target.getAttribute('title'), target.innerText);
  if (!text) return;
  let el = document.getElementById(TIP_ID);
  if (!el) {
    el = document.createElement('div');
    el.id = TIP_ID;
    el.className = 'focus-tip';
    el.setAttribute('aria-hidden', 'true');
  }
  // An open dialog is drawn above everything else: the tooltip goes into it.
  const home = target.closest('dialog') || document.body;
  if (el.parentNode !== home) home.appendChild(el);
  el.textContent = text;
  el.dir = document.documentElement.dir || 'auto';
  el.hidden = false;
  const pos = placeTip(target.getBoundingClientRect(), el.offsetWidth, el.offsetHeight, window.innerWidth, window.innerHeight);
  el.style.top = `${pos.top}px`;
  el.style.left = `${pos.left}px`;
  shownFor = target;
}

export function wireFocusTips() {
  if (wired || typeof document === 'undefined') return;
  wired = true;
  document.addEventListener('focusin', (e) => {
    hideFocusTip();
    const el = e.target;
    if (!el || typeof el.matches !== 'function' || !el.hasAttribute('title')) return;
    if (el.matches(FIELDS) || el.hasAttribute('data-key-tip') || !el.matches(':focus-visible')) return;
    showFocusTip(el);
  });
  document.addEventListener('focusout', () => { if (shownFor) hideFocusTip(); });
  document.addEventListener('keydown', (e) => { if (e.key === 'Escape' && shownFor) hideFocusTip(); }, true);
  document.addEventListener('pointerdown', () => { if (shownFor) hideFocusTip(); }, true);
  // A mouse has the browser's own tooltip on the mark.
  document.addEventListener('click', (e) => {
    const mark = e.pointerType !== 'mouse' && e.target && typeof e.target.closest === 'function' ? e.target.closest('[data-tap-tip]') : null;
    if (mark) showFocusTip(mark);
  });
  // Tab scrolls the control into view first and focuses it after, so a scroll
  // that moves the control away from its tooltip closes it.
  window.addEventListener('scroll', () => {
    if (!shownFor) return;
    if (shownFor.isConnected) showFocusTip(shownFor); else hideFocusTip();
  }, true);
  window.addEventListener('resize', () => { if (shownFor) hideFocusTip(); });
}
