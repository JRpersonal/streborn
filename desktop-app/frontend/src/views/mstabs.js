// views/mstabs.js: the row of service tabs at the top of the Music services
// view (views/spotify.js), in both layouts. One tab per service section
// (musicservices.js MUSIC_SERVICES, same order), each with the service's name,
// the section's Beta pill where it has one, and a word or two on where the
// service stands on the selected speaker; only the chosen service's section
// shows below. Before, Spotify filled the screen and Deezer and the others sat
// so far down that many never saw them (Jens, 2026-12-06).
//
// The ARIA tabs pattern: role tablist / tab / tabpanel, aria-selected,
// aria-controls, a roving tabindex, Left / Right / Home / End move and choose
// at once (the panels are already drawn). The tabs wrap at a narrow window.
//
// Which tab shows: the one the owner chose in this session (state.js
// musicServicesTab, also set by a link that leads to one service,
// musicservices.js openMusicService); without a choice, the first service the
// selected speaker uses, else the first that needs a look, else Spotify
// (musicservices.js defaultService), settled once per speaker from the reads
// the sections make for their heading lines anyway. Until those are in, the
// view keeps the tab it shows; once the owner works in a panel it never
// jumps away from it.

import { $, escapeHtml, escapeAttr } from '../utils.js';
import { t } from '../i18n/index.js';
import { state } from '../state.js';
import { tabIndexFor } from '../shell2/speakers/routes.js';
import { MUSIC_SERVICES, defaultService, isMusicService } from './musicservices.js';

export const tabId = (key) => `msTab-${key}`;
export const panelId = (key) => `msPanel-${key}`;

// The services whose status belongs to the selected speaker; SiriusXM's
// server is one for the whole app.
const PER_SPEAKER = Object.freeze(['spotify', 'deezer', 'us']);

let statuses = {};
let shown = 'spotify';
// The speaker the statuses were read for, and the one the default tab was
// settled for (null: not yet).
let statusFor = null;
let autoFor = null;

const boxKey = (b) => (b && b.host ? `${b.host}:${b.port || ''}` : '');

// shownService is the service whose tab is selected.
export function shownService() {
  return shown;
}

function stateHTML(key) {
  const st = statuses[key];
  const text = st && st.key ? t(st.key) : '';
  return `<span class="ms-tab-state" id="msTabState-${key}" data-tone="${escapeAttr((st && st.tone) || 'muted')}">${escapeHtml(text)}</span>`;
}

// serviceTabsMarkup is the tab row, drawn with the statuses already known.
export function serviceTabsMarkup() {
  const tabs = MUSIC_SERVICES.map((s) => {
    const on = s.key === shown;
    const beta = s.beta
      ? ` <span class="beta-pill" title="${escapeAttr(t('deezer.betaHint'))}">${escapeHtml(t('deezer.beta'))}</span>`
      : '';
    // Named by its two lines, joined with a space ("Spotify Logged in"), which
    // the flex column would not put between them on its own.
    return `<button type="button" role="tab" class="ms-tab" id="${tabId(s.key)}" data-service="${s.key}"`
      + ` aria-controls="${panelId(s.key)}" aria-selected="${on}" tabindex="${on ? 0 : -1}"`
      + ` aria-labelledby="msTabName-${s.key} msTabState-${s.key}">`
      + `<span class="ms-tab-name" id="msTabName-${s.key}">${escapeHtml(s.label)}${beta}</span>${stateHTML(s.key)}</button>`;
  }).join('');
  // Named by the view's title (spotify.js, #msTitle).
  return `<div class="ms-tabs" role="tablist" id="msTabs" aria-labelledby="msTitle">${tabs}</div>`;
}

// servicePanelOpen opens the panel that holds one service's section; the
// caller closes it with '</div>'.
export function servicePanelOpen(key) {
  const on = key === shown;
  return `<div class="ms-panel" role="tabpanel" id="${panelId(key)}" data-service="${key}" aria-labelledby="${tabId(key)}" tabindex="0"${on ? '' : ' hidden'}>`;
}

// selectService shows one service's panel and gives its tab the Tab stop.
// chosen: the owner (or a link) picked it, so it is kept for the session.
export function selectService(key, { focus = false, chosen = false } = {}) {
  if (!isMusicService(key)) return;
  shown = key;
  if (chosen) state.musicServicesTab = key;
  const list = $('msTabs');
  if (!list) return;
  list.querySelectorAll('.ms-tab').forEach((b) => {
    const on = b.dataset.service === key;
    b.setAttribute('aria-selected', String(on));
    b.tabIndex = on ? 0 : -1;
    if (on && focus) b.focus();
  });
  MUSIC_SERVICES.forEach((s) => {
    const p = $(panelId(s.key));
    if (p) p.hidden = s.key !== key;
  });
}

// wireServiceTabs attaches the click and arrow keys after the view was drawn.
export function wireServiceTabs() {
  const list = $('msTabs');
  if (!list) return;
  list.onclick = (e) => {
    const b = e.target.closest('.ms-tab');
    if (b) selectService(b.dataset.service, { chosen: true });
  };
  list.onkeydown = (e) => {
    const b = e.target.closest('.ms-tab');
    if (!b) return;
    const tabs = [...list.querySelectorAll('.ms-tab')];
    const rtl = getComputedStyle(list).direction === 'rtl';
    const next = tabIndexFor(e.key, tabs.indexOf(b), tabs.length, rtl);
    if (next < 0) return;
    e.preventDefault();
    selectService(tabs[next].dataset.service, { focus: true, chosen: true });
  };
}

// syncServiceSpeaker drops the per-speaker statuses when the selected speaker
// is not the one they were read for (a pick in the sidebar, or one made while
// the view was closed), so the default tab waits for the new speaker's reads.
// Called before the sections read again.
export function syncServiceSpeaker() {
  const k = boxKey(state.currentBox);
  if (k === statusFor) return;
  statusFor = k;
  for (const key of PER_SPEAKER) {
    delete statuses[key];
    paintStatus(key);
  }
}

// applyServiceTab shows the tab the view opens on: the owner's choice, else
// the default once it is settled (it may be already).
export function applyServiceTab() {
  if (state.musicServicesTab) { selectService(state.musicServicesTab); return; }
  selectService(shown);
  settleDefault();
}

function paintStatus(key) {
  const el = $(`msTabState-${key}`);
  if (!el) return;
  const st = statuses[key];
  const text = st && st.key ? t(st.key) : '';
  if (el.textContent !== text) el.textContent = text;
  el.dataset.tone = (st && st.tone) || 'muted';
}

// setServiceStatus takes a section's status for its tab (musicservices.js
// spotifyTabStatus and the like) and paints it.
export function setServiceStatus(key, st) {
  if (!isMusicService(key) || !st) return;
  statuses[key] = st;
  paintStatus(key);
  settleDefault();
}

// settleDefault opens the default tab once its answer is in, once per
// speaker, and only while the owner has not chosen one. Keyboard focus inside
// the open panel means the owner is working there: the tab stays.
function settleDefault() {
  if (state.musicServicesTab) return;
  const k = boxKey(state.currentBox);
  if (autoFor === k) return;
  const levels = {};
  for (const s of MUSIC_SERVICES) if (statuses[s.key]) levels[s.key] = statuses[s.key].level;
  const pick = defaultService(levels);
  if (!pick) return;
  autoFor = k;
  if (pick === shown) return;
  const open = $(panelId(shown));
  const active = typeof document !== 'undefined' ? document.activeElement : null;
  if (open && active && open.contains(active)) return;
  selectService(pick);
}

// resetServiceTabs forgets everything (tests).
export function resetServiceTabs() {
  statuses = {};
  shown = 'spotify';
  statusFor = null;
  autoFor = null;
}
