// ui2invite.js: a one-time note about the UI 2.0 preview (discussion #2219).
//
// The preview is switched on in the "Aa" menu, under Layout (uipreview.js),
// and most people never open that menu: few knew the new layout existed, so
// few could say what they think of it. shorty310 asked for a banner on the
// next start that says how to switch it on and how to go back, with a way to
// give feedback, and that does not come back once it was closed.
//
// Two notes, each shown until it is closed once:
//   - invite: in the current layout. "Try it now" switches and reloads, the
//     same as the Layout button. Somebody who is already in the preview has
//     found it, so the invite is marked as seen there too.
//   - back:   in the preview. Where the switch back is now (the Aa button
//     moves to the foot of the side bar there).
// Both link to the UI 2.0 discussion for feedback. A computer that does not
// let the app keep the choice (canKeepUi2Preview) gets neither: it could not
// switch, and it could not remember that a note was closed.
//
// The element is #ui2InviteBanner in index.html, next to the app update
// notice, with that notice's classes, so both layouts draw it like their other
// banners; the UI 2.0 mount moves it into the shell's banner region.
//
// No top-level access to localStorage or document: vitest imports this in Node.

import { t } from './i18n/index.js';
import { escapeHtml, escapeAttr } from './utils.js';

export const UI2_FEEDBACK_URL = 'https://github.com/JRpersonal/streborn/discussions/1587';

export const INVITE_SEEN_KEY = 'str.ui2InviteSeen';
export const BACK_SEEN_KEY = 'str.ui2BackSeen';

function store() {
  try {
    return typeof localStorage === 'undefined' ? null : localStorage;
  } catch (_) {
    return null;
  }
}

// seen reports whether a note was closed. A store that cannot be read counts
// as seen: a note that could never be closed for good would come back on
// every start.
function seen(key) {
  const s = store();
  if (!s) return true;
  try {
    return s.getItem(key) === '1';
  } catch (_) {
    return true;
  }
}

function markSeen(key) {
  const s = store();
  if (!s) return;
  try { s.setItem(key, '1'); } catch (_) { /* nothing to keep it in */ }
}

// inviteKind decides which note shows: 'invite', 'back' or '' for none.
export function inviteKind({ preview, canKeep, inviteSeen, backSeen }) {
  if (!canKeep) return '';
  if (preview) return backSeen ? '' : 'back';
  return inviteSeen ? '' : 'invite';
}

// inviteHtml is the note's markup, in the app update notice's shape.
export function inviteHtml(kind) {
  if (kind !== 'invite' && kind !== 'back') return '';
  const title = escapeHtml(t(kind === 'invite' ? 'ui2.invite.title' : 'ui2.invite.backTitle'));
  // The menu's own labels, so the note names exactly what the Aa menu shows.
  const labels = { layout: t('ui2.preview.label'), current: t('ui2.preview.current') };
  const text = escapeHtml(t(kind === 'invite' ? 'ui2.invite.text' : 'ui2.invite.backText', labels));
  const feedback = `<a href="#" class="footer-link" data-ui2-invite="feedback">${escapeHtml(t('ui2.invite.feedback'))}</a>`;
  const tryBtn = kind === 'invite'
    ? `<button type="button" class="btn btn-primary app-update-btn" data-ui2-invite="try">${escapeHtml(t('ui2.invite.try'))}</button>`
    : '';
  return `<div class="app-update-text"><span class="app-update-icon" aria-hidden="true">&#10022;</span><span><b>${title}</b> ${text} ${feedback}</span></div>`
    + tryBtn
    + `<button type="button" class="banner-close" data-ui2-invite="close" aria-label="${escapeAttr(t('banner.dismiss'))}" title="${escapeAttr(t('banner.dismiss'))}">&times;</button>`;
}

// mountUi2Invite shows the note that applies, if any, in el.
//   preview, canKeep: the layout now and whether a choice can be kept
//   onTry():          switch to the preview (the caller reloads)
//   openUrl(url):     open a link in the system browser
export function mountUi2Invite(el, { preview, canKeep, onTry, openUrl }) {
  if (!el) return '';
  if (preview && canKeep) markSeen(INVITE_SEEN_KEY);
  const kind = inviteKind({
    preview,
    canKeep,
    inviteSeen: seen(INVITE_SEEN_KEY),
    backSeen: seen(BACK_SEEN_KEY),
  });
  if (!kind) return '';
  el.setAttribute('role', 'region');
  el.setAttribute('aria-label', t(kind === 'invite' ? 'ui2.invite.title' : 'ui2.invite.backTitle'));
  el.innerHTML = inviteHtml(kind);
  el.classList.remove('hidden');
  el.onclick = (e) => {
    const b = e.target.closest('[data-ui2-invite]');
    if (!b) return;
    e.preventDefault();
    const act = b.dataset.ui2Invite;
    if (act === 'feedback') {
      openUrl(UI2_FEEDBACK_URL);
      return;
    }
    markSeen(kind === 'invite' ? INVITE_SEEN_KEY : BACK_SEEN_KEY);
    if (act === 'try') {
      onTry();
      return;
    }
    el.classList.add('hidden');
    el.innerHTML = '';
  };
  return kind;
}
