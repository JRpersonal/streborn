// shell2/sidetools.js: the foot of the sidebar's speaker section, under the
// list: "Update all speakers" while speakers are due one (updateall.js), and
// "Search speakers again".
//
// Search speakers again used to be the round arrow next to the Radio title
// (views/music/markup.js #refreshBtn, still there in the classic layout).
// It searches for speakers, so it belongs with the speakers (Jens,
// 2026-12-06: "nicht im Radio-Bereich, sondern in der linken Menüleiste").
// It is the Search again of the empty states (state.js stateSearchAgain): one
// search at a time, the same busy state on every copy, and the result said
// once in words ("Speakers found: 4."). Like the old arrow, it also asks again
// whether a newer app exists (discussion #597).
//
// The animation: the arrow turns while the search runs, one eased turn after
// the other, and when the search ends it finishes the turn it is in instead
// of snapping back (stopSpin). The search shows for at least RESCAN_MIN_MS, so
// a fast answer does not flash. With reduced motion the arrow stands still,
// dimmed, and the words say "Searching for speakers..." (shell2.css).
//
// Both live outside the repainted lists (morph.js), so a poll never touches
// them; mount.js paints them on every speaker repaint.

import { t } from '../i18n/index.js';
import { escapeAttr, escapeHtml } from '../utils.js';
import { stateSearchAgain, stateSearchBusy } from './state.js';
import { paintUpdateAll } from './updateall.js';

// How long the searching state shows at the least, and how long the result
// stays in the button's words before they go back to "Search speakers again".
export const RESCAN_MIN_MS = 600;
export const RESCAN_RESULT_MS = 3000;
// The longest a running turn may take to finish once the search is over: one
// turn (shell2.css, 1.1 s) plus a margin; then the arrow stops regardless.
const STOP_WITHIN_MS = 1300;

const RESCAN_ICON = '<svg viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" stroke-width="2"'
  + ' stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" focusable="false">'
  + '<path d="M19.5 12a7.5 7.5 0 1 1-2.2-5.3"/><path d="M19.5 4.5v4.2h-4.2"/></svg>';

// sideToolsHTML is the foot's markup, once, in the frame (markup.js).
export function sideToolsHTML() {
  const name = t('topbar.refreshTitle');
  return '<div class="ui2-spk-tools" id="ui2SpkTools">'
    + '<div class="ui2-side-upd" id="ui2SideUpdAll" hidden>'
    + '<button type="button" class="btn btn-mini btn-primary ui2-upd-all" id="ui2SideUpdAllBtn">'
    + '<span class="ui2-upd-all-act"></span><span class="ui2-upd-all-due"></span></button>'
    + '</div>'
    + `<button type="button" class="ui2-spk-rescan" id="ui2SpkRescan" aria-label="${escapeAttr(name)}" title="${escapeAttr(name)}">`
    + `<span class="ui2-spk-rescan-icon">${RESCAN_ICON}</span>`
    + `<span class="ui2-spk-rescan-text" aria-hidden="true">${escapeHtml(name)}</span>`
    + '</button>'
    + '</div>';
}

// rescanText is what the button's words say: the result of the search this
// button started, while it is fresh; "Searching for speakers..." while any
// search of the states runs; else its name.
export function rescanText({ busy, result }) {
  if (busy) return t('speaker.searching');
  if (result) return result;
  return t('topbar.refreshTitle');
}

// resultText is a finished search in words, the same as the states announce.
export function resultText(r) {
  if (!r) return '';
  if (r.failed) return t('ui2.state.searchFailed');
  return r.n ? t('ui2.state.foundN', { n: r.n }) : t('ui2.state.foundNone');
}

let env = {};
let root = null;
let result = '';
let resultTimer = 0;
let spinning = false;
let stopTimer = 0;

// wireSideTools wires the foot once. e:
//   updateAll()       update/all.js updateAllBoxes
//   checkAppUpdate()  main.js, clears a "not now" and asks again (#597)
//   updateCount()     speakers due an update (updateall.js updateAllCount)
//   updateRunning()   an update runs now
//   lists()           the repainted lists (#ui2SpkLists), busy while searching
export function wireSideTools(frame, e = {}) {
  env = e;
  root = frame || null;
  const rescan = el('ui2SpkRescan');
  if (rescan) rescan.addEventListener('click', onRescan);
  const upd = el('ui2SideUpdAllBtn');
  if (upd) {
    upd.addEventListener('click', () => {
      if (upd.getAttribute('aria-disabled') === 'true') return;
      if (typeof env.updateAll === 'function') env.updateAll();
    });
  }
  paintSideTools();
}

function el(id) {
  return (root && root.querySelector(`#${id}`)) || (typeof document !== 'undefined' ? document.getElementById(id) : null);
}

async function onRescan() {
  if (stateSearchBusy()) return;
  clearTimeout(resultTimer);
  result = '';
  try { if (typeof env.checkAppUpdate === 'function') env.checkAppUpdate(); } catch (_) { /* the search runs anyway */ }
  const r = await stateSearchAgain({ minMs: RESCAN_MIN_MS, announceStart: true });
  if (!r) return;
  result = resultText(r);
  paintSideTools();
  resultTimer = setTimeout(() => { result = ''; paintSideTools(); }, RESCAN_RESULT_MS);
}

// paintSideTools brings both up to date: the count on Update all, the
// busy state and the words of Search again.
export function paintSideTools() {
  const n = typeof env.updateCount === 'function' ? env.updateCount() : 0;
  const running = typeof env.updateRunning === 'function' ? !!env.updateRunning() : false;
  const wrap = el('ui2SideUpdAll');
  const btn = el('ui2SideUpdAllBtn');
  paintUpdateAll({
    wrap, btn, act: btn && btn.querySelector('.ui2-upd-all-act'), due: btn && btn.querySelector('.ui2-upd-all-due'),
  }, n, running);

  const rescan = el('ui2SpkRescan');
  if (!rescan) return;
  const busy = stateSearchBusy();
  const text = rescanText({ busy, result });
  const words = rescan.querySelector('.ui2-spk-rescan-text');
  if (words && words.textContent !== text) words.textContent = text;
  rescan.classList.toggle('has-result', !busy && !!result);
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
// next animationiteration, or after STOP_WITHIN_MS where no animation runs
// (reduced motion, a hidden window, a test without layout).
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
  // Nothing turns with reduced motion: stop now.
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

// resetSideTools is for the tests: no search result, no spin.
export function resetSideTools() {
  clearTimeout(resultTimer);
  clearTimeout(stopTimer);
  result = '';
  spinning = false;
  stopTimer = 0;
  env = {};
  root = null;
}
