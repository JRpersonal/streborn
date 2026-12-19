// shell2/sidetools.js: the sidebar's own speaker action, "Search speakers
// again" at the end of the logo's row, over the speaker list.
//
// The sidebar used to carry "Update all speakers" under the list as well. It
// was the third copy of an action the Speakers area already offers (its head
// and the foot of All speakers, updateall.js) next to the speaker update card
// at the top and the Update badge on every speaker row, and the big blue
// button dominated the sidebar (discussion #1587, 2026-12-13). It is gone.
//
// Search speakers again used to be the round arrow next to the Radio title
// (views/music/markup.js #refreshBtn, still there in the classic layout).
// It searches for speakers, so it belongs with the speakers (Jens,
// 2026-12-06: "nicht im Radio-Bereich, sondern in der linken Menüleiste").
// It sits in the logo's row, which has room to spare, so the speaker list
// loses no height to it. It is the Search again of the empty states
// (state.js stateSearchAgain): one search at a time, the same busy state on
// every copy, and the start and the result said once in words ("Searching
// for speakers...", "Speakers found: 4."). Like the old arrow, it also asks
// again whether a newer app exists (discussion #597).
//
// The animation: the arrow turns while the search runs, one eased turn after
// the other, and when the search ends it finishes the turn it is in instead
// of snapping back (stopSpin). The search shows for at least RESCAN_MIN_MS, so
// a fast answer does not flash. With reduced motion the arrow stands still on
// a tinted disc (shell2.css).
//
// It lives outside the repainted lists (morph.js), so a poll never touches
// it; mount.js paints it on every speaker repaint.

import { t } from '../i18n/index.js';
import { escapeAttr } from '../utils.js';
import { stateSearchAgain, stateSearchBusy } from './state.js';

// How long the searching state shows at the least.
export const RESCAN_MIN_MS = 600;
// The longest a running turn may take to finish once the search is over: one
// turn (shell2.css, 1.1 s) plus a margin; then the arrow stops regardless.
const STOP_WITHIN_MS = 1300;

const RESCAN_ICON = '<svg viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" stroke-width="2"'
  + ' stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" focusable="false">'
  + '<path d="M19.5 12a7.5 7.5 0 1 1-2.2-5.3"/><path d="M19.5 4.5v4.2h-4.2"/></svg>';

// rescanHTML is Search speakers again, once, in the logo's row (markup.js).
export function rescanHTML() {
  const name = t('topbar.refreshTitle');
  return `<button type="button" class="ui2-spk-rescan" id="ui2SpkRescan" aria-label="${escapeAttr(name)}" title="${escapeAttr(name)}">`
    + `<span class="ui2-spk-rescan-icon">${RESCAN_ICON}</span></button>`;
}

let env = {};
let root = null;
let spinning = false;
let stopTimer = 0;

// wireSideTools wires Search speakers again once. e:
//   checkAppUpdate()  main.js, asks again whether a newer app exists; a notice
//                     the user closed stays closed
//   lists()           the repainted lists (#ui2SpkLists), busy while searching
export function wireSideTools(frame, e = {}) {
  env = e;
  root = frame || null;
  const rescan = el('ui2SpkRescan');
  if (rescan) rescan.addEventListener('click', onRescan);
  paintSideTools();
}

function el(id) {
  return (root && root.querySelector(`#${id}`)) || (typeof document !== 'undefined' ? document.getElementById(id) : null);
}

function onRescan() {
  if (stateSearchBusy()) return;
  try { if (typeof env.checkAppUpdate === 'function') env.checkAppUpdate(); } catch (_) { /* the search runs anyway */ }
  return stateSearchAgain({ minMs: RESCAN_MIN_MS, announceStart: true });
}

// paintSideTools brings the busy state of Search again up to date.
export function paintSideTools() {
  const rescan = el('ui2SpkRescan');
  if (!rescan) return;
  const busy = stateSearchBusy();
  const lists = typeof env.lists === 'function' ? env.lists() : null;
  if (busy) {
    rescan.setAttribute('aria-busy', 'true');
    rescan.setAttribute('aria-disabled', 'true');
    if (lists) lists.setAttribute('aria-busy', 'true');
    startSpin(rescan);
  } else {
    rescan.removeAttribute('aria-busy');
    rescan.removeAttribute('aria-disabled');
    if (lists) lists.removeAttribute('aria-busy');
    stopSpin(rescan);
  }
}

function startSpin(btn) {
  clearTimeout(stopTimer);
  stopTimer = 0;
  btn.classList.remove('is-stopping');
  if (spinning) return;
  spinning = true;
  btn.classList.add('is-busy');
}

// stopSpin lets the turn in progress finish: each turn eases out to a stop
// at 360 degrees, so ending there is ending at rest. The class goes on the
// next animationiteration, at once with reduced motion (nothing turns), or
// after STOP_WITHIN_MS where no animation runs (a hidden window, a test
// without layout).
function stopSpin(btn) {
  if (!spinning || stopTimer) return;
  btn.classList.add('is-stopping');
  const icon = btn.querySelector('.ui2-spk-rescan-icon');
  const done = () => {
    if (!stopTimer) return;
    clearTimeout(stopTimer);
    stopTimer = 0;
    spinning = false;
    btn.classList.remove('is-busy', 'is-stopping');
    if (icon) icon.removeEventListener('animationiteration', done);
  };
  stopTimer = setTimeout(done, STOP_WITHIN_MS);
  if (reducedMotion()) { done(); return; }
  if (icon) icon.addEventListener('animationiteration', done);
}

function reducedMotion() {
  try {
    return typeof window !== 'undefined' && typeof window.matchMedia === 'function'
      && window.matchMedia('(prefers-reduced-motion: reduce)').matches;
  } catch (_) {
    return false;
  }
}

// resetSideTools is for the tests: no spin, nothing wired.
export function resetSideTools() {
  clearTimeout(stopTimer);
  spinning = false;
  stopTimer = 0;
  env = {};
  root = null;
}
