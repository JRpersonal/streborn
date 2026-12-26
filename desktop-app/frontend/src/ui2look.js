// ui2look.js: the one-time note that the app looks different after an update.
//
// UI 2.0 became the default layout. Somebody who used the app before and never
// picked a layout (uipreview.js) finds a new look after the update; the note
// says so, with one button back to the classic layout and one that keeps the
// new one. It stays until one of the two was pressed and never comes back.
//
// "Used the app before" is the cachedBoxes key: every version so far has
// written it on the first answer of the speaker search, even with no speaker
// found (state.js). It has to be read before this session writes it, so main.js
// asks at boot and once more right before the first save (settleUi2Look). A
// newcomer is marked as done there and gets no note on the second start.
//
// The element is #ui2LookBanner in index.html, next to the app update notice;
// the UI 2.0 mount moves it into the shell's banner region.
//
// No top-level access to localStorage or document: vitest imports this in Node.

import { t } from './i18n/index.js';
import { escapeHtml } from './utils.js';
import { canKeepUi2Preview, getUi2Preview, hasUi2Choice } from './uipreview.js';

export const UI2_FEEDBACK_URL = 'https://github.com/JRpersonal/streborn/discussions/1587';
export const LOOK_SEEN_KEY = 'str.ui2LookSeen';
const USED_KEY = 'cachedBoxes';

let settled = false;

// look reads the store: 'show', 'done' (picked a layout or answered the note),
// 'new' (no trace of an earlier use), or '' without a usable store.
function look() {
  if (!canKeepUi2Preview()) return '';
  try {
    if (hasUi2Choice() || localStorage.getItem(LOOK_SEEN_KEY) === '1') return 'done';
    return localStorage.getItem(USED_KEY) !== null ? 'show' : 'new';
  } catch (_) {
    return '';
  }
}

function markSeen() {
  try { localStorage.setItem(LOOK_SEEN_KEY, '1'); } catch (_) { /* nothing to keep it in */ }
}

// lookHtml is the note's markup, in the app update notice's shape.
export function lookHtml() {
  // The menu's own label, so the note names exactly what the Aa menu shows.
  const text = escapeHtml(t('ui2.look.text', { layout: t('ui2.preview.label') }));
  const btn = (act, cls) => `<button type="button" class="btn${cls}" data-ui2-look="${act}">${escapeHtml(t(`ui2.look.${act}`))}</button>`;
  return `<div class="app-update-text"><span class="app-update-icon" aria-hidden="true">&#10022;</span><span><b>${escapeHtml(t('ui2.look.title'))}</b> ${text} `
    + `<a href="#" class="footer-link" data-ui2-look="feedback">${escapeHtml(t('ui2.look.feedback'))}</a></span></div>`
    + `<div class="app-update-actions">${btn('keep', ' btn-primary')}${btn('classic', '')}</div>`;
}

// mountUi2Look shows the note in el when it is due, and reports whether it did.
//   onKeep():     store the new layout as the choice
//   onClassic():  switch to the classic layout (the caller reloads)
//   openUrl(url): open a link in the system browser
export function mountUi2Look(el, { onKeep, onClassic, openUrl }) {
  if (!el || !getUi2Preview() || look() !== 'show') return false;
  settled = true;
  el.setAttribute('role', 'region');
  el.setAttribute('aria-label', t('ui2.look.title'));
  el.innerHTML = lookHtml();
  el.classList.remove('hidden');
  el.onclick = (e) => {
    const b = e.target.closest('[data-ui2-look]');
    if (!b) return;
    e.preventDefault();
    const act = b.dataset.ui2Look;
    if (act === 'feedback') { openUrl(UI2_FEEDBACK_URL); return; }
    // The classic button may still be called off (a running setup asks first),
    // so the note is only over once the switch really happens.
    if (act === 'classic') { onClassic(markSeen); return; }
    markSeen();
    onKeep();
    el.classList.add('hidden');
    el.innerHTML = '';
  };
  return true;
}

// settleUi2Look is the second look, once per start, before the first speaker
// list is saved: show() for a store the WebView restored late, and the mark
// for a newcomer.
export function settleUi2Look(show) {
  if (settled) return;
  settled = true;
  const l = look();
  if (l === 'show') show();
  else if (l === 'new') markSeen();
}

// resetUi2Look is for the tests: a new start of the app.
export function resetUi2Look() { settled = false; }
